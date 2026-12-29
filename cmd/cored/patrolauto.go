// patrolauto.go —— 预备器巡检闭环（issue #34）装配半边：把 cored 既有的 run 投影环与
// ops DB 事件归档喂给 patrol.Engine，按显式旗标挂定时任务，产出 [auto-audit] issue 草稿
// 与（可选）GhIssueEvent 预备批次事件。
//
// 保守默认（防误触发——issue #34 曾被 judge 判 defer 的根因）：interval=0 关断、dry-run
// 草稿、PublishEvents=false。实际发送+事件需部署侧显式双开；状态文件只落部署侧绝对路径。
// 只在本文件做装配，不改 workflow/approvaldiff/web 任何行为面。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/patrol"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// autoAuditRoundTimeout 单轮巡检上限（采集+提 issue 走 gh CLI 常规秒级；超时=显式失败，下一轮重试）。
const autoAuditRoundTimeout = 60 * time.Second

// autoAuditRunSampleCap 单轮纳入的 run 样本上限（只读当前环，防异常大环撑爆 body）。
const autoAuditRunSampleCap = 50

// autoAuditWatchdogTypes 看门狗/活性日志类型集（与 scheme.yaml eventTypes 行同源；
// 只汇总归档里真有的类型行，零编造）。
var autoAuditWatchdogTypes = map[string]bool{
	schemelib.EventTypeHeartbeatLost: true, schemelib.EventTypeSessionStalled: true, schemelib.EventTypeSessionHealed: true,
	schemelib.EventTypeLongTaskRunning: true, schemelib.EventTypeEscalate: true,
}

// autoAuditInboxClasses 收件箱积压类型集（人注意类事件归档；只计账上有的行）。
var autoAuditInboxClasses = map[string]bool{
	schemelib.EventTypeApprovalNeeded: true, schemelib.EventTypeNeedsHuman: true, schemelib.EventTypeEscalate: true,
}

// openIncubationIssues 经 connectops-gh issue-list op 读 open needs-triage issue 号码
// （升序可复现，客户端再按 state/labels 过滤一遍防连接器忽略筛选参数）。连接器/op 缺席、
// 调用或回执解析失败=显式 error，调用方只告警、本轮零补发（不因读失败伪造停滞）。
func openIncubationIssues(ctx context.Context, owner, repo string) ([]int64, error) {
	c, ok := connectors.LookupOpsConnector("connectops-gh")
	if !ok || !connectors.HasOp(c, "issue-list") {
		return nil, errors.New("connectops-gh issue-list 未装配")
	}
	payload, err := json.Marshal(map[string]any{
		"owner": owner, "repo": repo, "state": "open",
		"labels": []string{patrol.AutoAuditLabel}, "per_page": 100,
	})
	if err != nil {
		return nil, err
	}
	raw, err := c.Invoke(ctx, "issue-list", payload)
	if err != nil {
		return nil, fmt.Errorf("issue-list 调用失败: %w", err)
	}
	var res struct {
		Items []struct {
			Number int64    `json:"number"`
			State  string   `json:"state"`
			Labels []string `json:"labels"`
		} `json:"items"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("issue-list 回执不可解析: %w", err)
	}
	refs := make([]int64, 0, len(res.Items))
	for _, it := range res.Items {
		if it.Number <= 0 {
			continue
		}
		if it.State != "" && !strings.EqualFold(it.State, "open") {
			continue
		}
		labeled := false
		for _, l := range it.Labels {
			if strings.EqualFold(l, patrol.AutoAuditLabel) {
				labeled = true
				break
			}
		}
		if !labeled {
			continue
		}
		refs = append(refs, it.Number)
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i] < refs[j] })
	return refs, nil
}

// setupAutoAuditPatrol 装配预备器巡检作业；返回 stderr 装配锚形态。
// 参数均为 cored 既有装配件（bus/run 投影/ops DB/旗标桶）——零新 HTTP face、零新 store。
func setupAutoAuditPatrol(fl *coredFlags, bus *eventbus.Bus, store *opslog.SQLiteStore, runs *workflow.RunLog) string {
	interval := *fl.AutoAuditInterval
	if interval <= 0 {
		return "off"
	}
	seen, err := patrol.NewSeenStore(strings.TrimSpace(*fl.AutoAuditState))
	if err != nil {
		return "state-error(" + err.Error() + ")" // 路径不合法=显式缺口可见，不悄悄退化到别的落点
	}
	// 提交口：缺省草稿（零真实 HTTP/GitHub 写）；dry-run 显式关闭才取注册表里的 connectops-gh。
	sinkWord := "dry-run"
	var sink patrol.IssueSink = &patrol.DraftOnlySink{}
	if !*fl.AutoAuditDryRun {
		c, ok := connectors.LookupOpsConnector("connectops-gh")
		if !ok || !connectors.HasOp(c, "issue-create") {
			return "no-connector(connectops-gh/issue-create 未装配——实际发送不静默降级为草稿)"
		}
		sink = &patrol.OpsIssueSink{Connector: c}
		sinkWord = "gh-ops(issue-create)"
	}
	eventsWord := "off"
	if *fl.AutoAuditPublish && !*fl.AutoAuditDryRun {
		eventsWord = "on"
	}
	opts := patrol.AuditOptions{
		Owner:         strings.TrimSpace(*fl.AutoAuditOwner),
		Repo:          strings.TrimSpace(*fl.AutoAuditRepo),
		MaxPerRound:   *fl.AutoAuditMax,
		MinCount:      *fl.AutoAuditMinCount,
		DedupWindow:   *fl.AutoAuditDedup,
		StatePath:     seen.Path,
		Labels:        []string{patrol.AutoAuditLabel},
		PublishEvents: eventsWord == "on",
	}
	eng := &patrol.Engine{
		Opts: opts, Seen: seen, Sink: sink,
		Bus: bus, // dry-run/events=off 时 Engine.Round 内双重闸挡住发布
		Logf: func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: 预备巡检 "+f+"\n", a...)
		},
	}
	// 采集纯函数：run 投影环 + ops DB event_log 归档 → 快照（只读，零写面）；任何读失败
	// 只记可见 stderr 注记，样本降级为空——下一轮照常到点，不因单源缺口停摆。
	collect := func(now time.Time) patrol.AuditSnapshot {
		snap := patrol.AuditSnapshot{At: now}
		if runs != nil {
			st := runs.State()
			for i := len(st.Runs) - 1; i >= 0 && len(snap.Runs) < autoAuditRunSampleCap; i-- {
				r := st.Runs[i]
				if r.Status != schemelib.RunStatusFailed && r.Status != schemelib.RunStatusSuspended {
					continue
				}
				snap.Runs = append(snap.Runs, patrol.RunSample{
					Run: r.Run, Workflow: r.Workflow, Status: r.Status,
					Phase: r.Phase, Involved: r.Involved, SuspendWhy: r.SuspendWhy,
				})
			}
		}
		if store != nil {
			window := opts.DedupWindow
			if window <= 0 {
				window = patrol.AutoAuditDefaultDedup
			}
			logs, err := store.QueryEvents(opslog.EventQuery{Since: now.Add(-window), Limit: opslog.MaxEventLimit})
			if err != nil {
				fmt.Fprintf(os.Stderr, "cored: 预备巡检事件归档读取失败（watchdog/inbox 样本缺席，下一轮重试）: %v\n", err)
			} else {
				inboxCount := map[string]int{}
				for _, l := range logs {
					if autoAuditWatchdogTypes[l.Type] {
						snap.Watchdog = append(snap.Watchdog, patrol.WatchdogSample{
							Type: l.Type, Involved: l.Involved, DedupKey: l.DedupKey,
							Severity: l.Severity, At: l.Ts,
						})
					}
					if autoAuditInboxClasses[l.Type] {
						inboxCount[l.Type]++
					}
				}
				for class, n := range inboxCount {
					snap.Inbox = append(snap.Inbox, patrol.InboxSample{Class: class, Count: n})
				}
				if n, err := store.CountActiveDraftsExcept(draft.ChatFieldManager); err == nil && n > 0 {
					snap.Inbox = append(snap.Inbox, patrol.InboxSample{Class: "DocReview", Count: n})
				}
			}
		}
		return snap
	}
	// 第四方活性探针（issue #128）：显式开关才装配，缺省零外部调用零事件。
	probeWord := "off"
	var probe *patrol.IncubationProbe
	if fl.IncubatorLiveness != nil && *fl.IncubatorLiveness {
		probe = patrol.NewIncubationProbe(opts.Repo, 0, bus) // 0=缺省 2 轮停滞判据
		probeWord = "on"
	}
	// 巡检是常驻保险机制：cored 进程退出即止（与 patrol ticker 同款生命周期，零新退场面）。
	go func() {
		defer func() { _ = recover() }() // 任何 panic 不拖垮 cored，下一轮照常到点
		tk := time.NewTicker(interval)
		defer tk.Stop()
		for now := range tk.C {
			roundCtx, cancel := context.WithTimeout(context.Background(), autoAuditRoundTimeout)
			eng.Round(roundCtx, collect(now))
			cancel()
			if probe == nil {
				continue
			}
			// 活性判据：started 锚 + open needs-triage 计数。任一采集失败=本轮零补发，
			// 不因读缺口伪造停滞（缺口只记 stderr，下一轮照常到点）。
			started := int64(0)
			if runs != nil {
				started = runs.State().Started
			}
			refs, err := openIncubationIssues(context.Background(), opts.Owner, opts.Repo)
			if err != nil {
				fmt.Fprintf(os.Stderr, "cored: 预备活性探针 issue-list 读取失败（本轮零补发）: %v\n", err)
				refs = nil
			}
			res, err := probe.Observe(patrol.IncubationSnapshot{
				At: now, Started: started, OpenNeedsTriage: len(refs), IssueRefs: refs,
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "cored: 预备活性探针出站失败（缺口可见）: %v\n", err)
			}
			if res.Revived || res.Escalated {
				fmt.Fprintf(os.Stderr, "cored: 预备活性探针停滞补发：%s\n", res.Reason)
			}
		}
	}()
	return fmt.Sprintf("on(%s,max=%d,min=%d,dedup=%s,seen=%s,sink=%s,events=%s,incub=%s)",
		interval, opts.MaxPerRound, opts.MinCount, opts.DedupWindow, seen.Path, sinkWord, eventsWord, probeWord)
}
