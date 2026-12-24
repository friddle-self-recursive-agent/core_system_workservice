// stale_reap_face.go —— AwaitingApproval 僵尸 run 批量回收写面（issue #33 优化建议 2）：
// POST /v1/workflows/runs/reap?fail=true 走同一 run 投影判定链（workflow.RunLog.ReapStale
// 单一真相），审批状态由 approval_log + 对象现值组装，NeedsHuman 事件经既有 Publisher 发布
// （窗口去重/订阅派发/event_log 归档零旁路）——批量终态化全程留痕，慎重可回滚（fail=false
// 只读报告）。写面与 POST /v1/events 同门控（--allow-apply 未开启=405）。
package apiserver

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// registerStaleReapRoute 僵尸 run 批量回收路由（旧构建无 RunReaperFace=405 代际判别器）。
func registerStaleReapRoute(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/workflows/runs/reap", func(w http.ResponseWriter, r *http.Request) {
		if d.publisher == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "僵尸 run 批量回收为写面（需 cored --allow-apply 事件发布链）；缺省只读"})
			return
		}
		reaper, ok := d.runs.(RunReaperFace)
		if !ok || reaper == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "run 投影面不具备批量回收能力（旧构建代际判别器）"})
			return
		}
		// fail=false=只读报告（慎重面）；fail=true=落终态/上报标记。
		fail := r.URL.Query().Get("fail") == "true"
		rep := reaper.ReapStale(time.Now(), staleApprovalLookupOf(d), workflow.DefaultStaleThresholds(), fail)
		// 事件留痕（锁外、逐 Applied 行走同一发布链）：need-human=已上报行；fail=终态化
		// 审计行——两者均发 NeedsHuman（已注册类型）并带 run 序号锚，dedupKey 防重复放重复。
		// 发布失败不翻转回收结果（与 approval_log 账面非权威同口径），如实列 eventsFailed。
		var events []string
		var eventsFailed []string
		sub := subjectFrom(r, nil)
		for _, dec := range rep.Decisions {
			if !dec.Applied {
				continue
			}
			involved := dec.Involved
			if involved == "" {
				involved = "Workflow/builtin/" + dec.Workflow
			}
			ev, err := d.publisher.Publish(eventpub.Request{
				Type: schemelib.EventTypeNeedsHuman, Involved: involved,
				DedupKey: "stale-reap:" + strconv.FormatInt(dec.Run, 10) + ":" + dec.Action,
			}, sub)
			if err != nil {
				eventsFailed = append(eventsFailed, strconv.FormatInt(dec.Run, 10)+": "+err.Error())
				continue
			}
			events = append(events, ev.ID)
		}
		writeJSON(w, http.StatusOK, staleReapPayload(rep, fail, events, eventsFailed))
	})
}

// staleApprovalLookupOf 组装修面判定回调：approval_log 最近判定优先（rv/时刻降序）+ 对象
// 现值兜底（等待对象已删除=invalid）。查询失败一律回传 error（引擎保守按无记录处理——
// 不误杀实际审批）。
func staleApprovalLookupOf(d *deps) workflow.StaleApprovalLookup {
	return func(involved string) (workflow.ApprovalState, error) {
		if d.o != nil && d.o.approval != nil {
			rows, err := d.o.approval.QueryApprovals(opslog.ApprovalQuery{Obj: involved})
			if err != nil {
				return workflow.ApprovalNone, err
			}
			if len(rows) > 0 {
				switch rows[0].Decision {
				case opslog.DecisionRejected:
					return workflow.ApprovalRejected, nil
				case opslog.DecisionGranted:
					return workflow.ApprovalGranted, nil
				}
			}
		}
		segs := strings.Split(involved, "/")
		if d.objects != nil && len(segs) >= 3 && segs[0] != "" && segs[1] != "" && segs[2] != "" {
			if _, err := d.objects.Get(context.Background(), segs[0], segs[1], segs[2]); err != nil {
				if errors.Is(err, repository.ErrNotFound) {
					return workflow.ApprovalInvalid, nil // 等待对象已删除/失效
				}
				return workflow.ApprovalNone, err // 其他读失败=保守不终态
			}
		}
		return workflow.ApprovalNone, nil // 无判定、对象仍在=无记录（待 NeedsHuman 人工裁决）
	}
}

// staleReapPayload 批量面回执（报告逐条判定 + 事件留痕回执 + 失败清单；阈值随行明示）。
func staleReapPayload(rep workflow.StaleReapReport, fail bool, events, eventsFailed []string) map[string]any {
	decisions := make([]map[string]any, 0, len(rep.Decisions))
	for _, d := range rep.Decisions {
		decisions = append(decisions, map[string]any{
			"run": d.Run, "workflow": d.Workflow, "involved": d.Involved, "phase": d.Phase,
			"ageNs": d.Age.Nanoseconds(), "approval": d.Approval, "action": d.Action,
			"reason": d.Reason, "applied": d.Applied,
		})
	}
	if events == nil {
		events = []string{}
	}
	if eventsFailed == nil {
		eventsFailed = []string{}
	}
	return map[string]any{
		"applied": fail, "scanned": rep.Scanned, "failed": rep.Failed,
		"needHuman": rep.NeedHuman, "kept": rep.Kept,
		"thresholds": map[string]any{
			"rejectAfterNs":    workflow.StaleRejectAfter.Nanoseconds(),
			"needHumanAfterNs": workflow.StaleNeedHumanAfter.Nanoseconds(),
		},
		"decisions": decisions, "events": events, "eventsFailed": eventsFailed,
	}
}
