// bind_friddle_hook.go —— issue #345：bind-friddle 审批项批准/驳回后的执行闭环。
//
// 链路：
//  1. 审批中心批准/驳回 draft:Proposal/global/bind-friddle-... → POST /v1/apply fromDraft=true
//     入库 Proposal/global/bind-friddle-...（status=approved|rejected）→ 发布 SystemChannel 事件；
//  2. bindFriddleWatcher 订阅 SystemChannel×Proposal（bind-friddle-* 前缀精确过滤）：
//     - status=approved：取所选方案 selectedOption（缺省取首个可选项），通过 RunLog.StartRunOutcome
//     沿 gh-issue-trigger（或原 workflow）的 entry:sub:plan-item 切入派发修复子流程，并将含所选方案
//     的 fix planItem 绑定到 runMemo，同时向原 issue 回帖已按裁决派发修复；
//     - status=rejected：不派修复链，向原 issue 回帖驳回原因，结束 defer 空运行。
//  3. bindApprovalLookupFor 向 approvaldiff.Runner 提供 approval_log 查询面，确保直接
//     DELETE /v1/drafts 弃稿驳回也能被下一轮 judge 识别，不再重复产稿。
package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// bindFriddleWatcher 消费 bind-friddle Proposal 入库事件，闭环「批准→派修复 / 驳回→回帖原因」。
type bindFriddleWatcher struct {
	Repo         repository.Repository
	Runs         *workflow.RunLog
	Memo         *workflow.RunMemo
	IssueComment func(ctx context.Context, repo, key, body string) error
	Logf         func(format string, args ...any)

	mu      sync.Mutex
	handled map[string]bool // name:rv:status 幂等去重
}

func (w *bindFriddleWatcher) logf(format string, args ...any) {
	if w != nil && w.Logf != nil {
		w.Logf(format, args...)
	}
}

// Start 订阅 SystemChannel 热路径，精确过滤 Proposal/global/bind-friddle-*。
func (w *bindFriddleWatcher) Start(ctx context.Context, bus *eventbus.Bus) {
	if w == nil || bus == nil {
		return
	}
	ch, cancel := bus.Subscribe(schemelib.EventTypeSystemChannel)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-ch:
			kind, scope, name, ok := splitObjectKey(ev.Involved)
			if !ok || kind != schemelib.KindProposal || scope != "global" || !approvaldiff.IsBindFriddleProposalName(name) {
				continue
			}
			if action, err := w.handleProposal(ctx, name); err != nil {
				w.logf("bind-friddle 处理失败（Proposal/global/%s）: %v", name, err)
			} else if action != "" {
				w.logf("bind-friddle 裁决执行=%s（Proposal/global/%s）", action, name)
			}
		}
	}
}

// handleProposal 处理单条入库的 bind-friddle Proposal（可单测直调）。
func (w *bindFriddleWatcher) handleProposal(ctx context.Context, name string) (string, error) {
	if w == nil || w.Repo == nil {
		return "", nil
	}
	obj, err := w.Repo.Get(ctx, schemelib.KindProposal, "global", name)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return "", nil
		}
		return "", fmt.Errorf("读取 Proposal/global/%s: %w", name, err)
	}
	meta, ok := approvaldiff.ParseBindFriddleProposal(obj.Content)
	if !ok {
		return "", nil
	}
	if meta.Status != proposal.StatusApproved && meta.Status != proposal.StatusRejected {
		return "", nil
	}
	dedupKey := fmt.Sprintf("%s:rv%d:%s", name, obj.ResourceVersion, meta.Status)
	w.mu.Lock()
	if w.handled == nil {
		w.handled = map[string]bool{}
	}
	if w.handled[dedupKey] {
		w.mu.Unlock()
		return "", nil
	}
	w.handled[dedupKey] = true
	w.mu.Unlock()

	if meta.Status == proposal.StatusRejected {
		reason := strings.TrimSpace(meta.DecisionReason)
		if reason == "" {
			reason = "人工裁决驳回（未提供补充说明）"
		}
		if w.IssueComment != nil && meta.Repo != "" && meta.Issue != "" {
			body := fmt.Sprintf("【bind-friddle 人工裁决已驳回】裁决点：%s；驳回原因：%s；后续：自动化面停止下发与 defer 空运行（提案 Proposal/global/%s）。",
				meta.RulingPoint, reason, name)
			if cerr := w.IssueComment(ctx, meta.Repo, meta.Issue, body); cerr != nil {
				return "rejected-comment-failed", fmt.Errorf("驳回回帖失败（#%s）: %w", meta.Issue, cerr)
			}
		}
		return "rejected-commented", nil
	}

	// status == approved：按所选方案派修复链（entry:sub:plan-item）+ 回帖确认。
	choice := meta.EffectiveChoice()
	wf := strings.TrimSpace(meta.Workflow)
	if wf == "" {
		wf = "gh-issue-trigger"
	}
	involved := strings.TrimSpace(meta.Involved)
	if involved == "" && meta.Repo != "" && meta.Issue != "" {
		involved = "Repository/global/" + meta.Repo + "#" + meta.Issue
	}
	reasonText := fmt.Sprintf("bind-friddle 人工裁决已批准（所选方案：%s；提案 Proposal/global/%s）——按裁决执行修复", choice, name)
	if note := strings.TrimSpace(meta.DecisionReason); note != "" {
		reasonText += "；补充说明：" + note
	}
	var dispatchedRun int64
	if w.Runs != nil {
		execDedup := fmt.Sprintf("bind-friddle-exec:%s:rv%d", name, obj.ResourceVersion)
		rec := workflow.TriggerRecord{
			Type:       "sub:plan-item",
			DedupKey:   execDedup,
			ReceivedAt: time.Now().UTC(),
			Route:      "workflows/" + wf,
			Involved:   involved,
			ParentRun:  meta.Run,
		}
		out := w.Runs.StartRunOutcome(rec, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: wf})
		if out.Accepted {
			st := w.Runs.State()
			for i := len(st.Runs) - 1; i >= 0; i-- {
				if st.Runs[i].DedupKey == execDedup {
					dispatchedRun = st.Runs[i].Run
					break
				}
			}
			if dispatchedRun > 0 && w.Memo != nil {
				issueNum, _ := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(meta.Issue), "#"), 10, 64)
				itemMap := map[string]any{
					"key":          strings.TrimPrefix(strings.TrimSpace(meta.Issue), "#"),
					"title":        meta.Title,
					"action":       "fix",
					"reason":       reasonText,
					"risk":         "low",
					"involved":     involved,
					"repo":         meta.Repo,
					"bindProposal": "Proposal/global/" + name,
					"bindDecision": "approved",
					"bindChoice":   choice,
				}
				if issueNum > 0 {
					itemMap["number"] = issueNum
				}
				w.Memo.Set(dispatchedRun, "planItem", itemMap)
				w.Memo.Set(dispatchedRun, "planSummary", reasonText)
			}
		} else {
			w.logf("bind-friddle 批准派发未受理（Proposal/global/%s wf=%s reason=%s——下一轮 judge 将按已批提案兜底续派）", name, wf, out.Reason)
		}
	}
	if w.IssueComment != nil && meta.Repo != "" && meta.Issue != "" {
		runHint := "等待下一轮修复链消费"
		if dispatchedRun > 0 {
			runHint = fmt.Sprintf("已派发修复链 run #%d（workflow=%s）", dispatchedRun, wf)
		}
		body := fmt.Sprintf("【bind-friddle 人工裁决已批准】裁决点：%s；所选方案：%s；执行：%s（提案 Proposal/global/%s）。",
			meta.RulingPoint, choice, runHint, name)
		if cerr := w.IssueComment(ctx, meta.Repo, meta.Issue, body); cerr != nil {
			w.logf("bind-friddle 批准回帖失败（#%s，不影响修复派发）: %v", meta.Issue, cerr)
		}
	}
	if dispatchedRun > 0 {
		return fmt.Sprintf("approved-dispatched:run#%d", dispatchedRun), nil
	}
	return "approved-recorded", nil
}

// bindApprovalLookupFor opslog.SQLiteStore → approvaldiff.BindApprovalLookup 适配器。
func bindApprovalLookupFor(store *opslog.SQLiteStore) approvaldiff.BindApprovalLookup {
	if store == nil {
		return nil
	}
	return func(_ context.Context, objKey string) (string, string, bool) {
		rows, err := store.QueryApprovals(opslog.ApprovalQuery{Obj: objKey, Limit: 1})
		if err != nil || len(rows) == 0 {
			return "", "", false
		}
		return rows[0].Decision, rows[0].ReasonRef, true
	}
}
