// w5drain_recover.go —— issue #82 重启后 lazy 全局恢复扫描（未终态 service 挂起 run 的收口面）。
//
// 恢复纪律（issue #82 作者回帖硬约束）：
//  1. 扫描对象=status=suspended ∧ suspendWhy=service 且有在途 service 启动投影的 run；
//  2. 会话锚可证活（pid:<n> 进程在）→ 只记 reattach 意图，、不改 run 状态
//  3. 锚不可证活 / 宿主通知 exitCode+signal 且 completed=false → 发**回执缺失事件**
//     （Escalate error，involved=Workflow/…），绝不发 ServiceSessionCompleted（disposed≠done）；
//  4. 每条动作按 kind+锚幂等留痕——重复扫描/重复重启不重复上报；真实完成回执由部署侧
//     原路注入，缺回执的 run 由 #79 service 超时闸收口，本面不伪造续行。
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// W5DrainCandidate 一条恢复候选（未终态 service 挂起 run + 其最新在途启动投影）。
type W5DrainCandidate struct {
	Run         int64
	Workflow    string
	Phase       string
	Node        string
	Session     string
	Involved    string
	SpawnSeq    int64
	SpawnStatus string
}

// CollectW5DrainCandidates 从运行态投影恢复面收集候选（纯函数，不写任何状态）。
// suspendWhy 存在 run 的 spec_json 侧车列（internal/workflow/persist.go 同形态）。
func CollectW5DrainCandidates(runs []runtimestore.RunRow, spawns []runtimestore.ServiceSpawnRow, now time.Time) []W5DrainCandidate {
	_ = now
	latest := map[int64]runtimestore.ServiceSpawnRow{}
	for _, s := range spawns {
		status := strings.ToLower(strings.TrimSpace(s.Status))
		if status != strings.ToLower(workflow.SpawnSpawned) && status != "" {
			continue
		}
		if cur, ok := latest[s.Run]; !ok || s.Seq > cur.Seq {
			latest[s.Run] = s
		}
	}
	out := []W5DrainCandidate{}
	for _, r := range runs {
		if !strings.EqualFold(strings.TrimSpace(r.Status), workflow.RunSuspended) {
			continue
		}
		var spec schemelib.RunRecordSpec
		_ = json.Unmarshal([]byte(r.SpecJSON), &spec)
		if !strings.EqualFold(spec.SuspendWhy, workflow.SuspendService) {
			continue
		}
		c := W5DrainCandidate{Run: r.Run, Workflow: r.Workflow, Phase: r.Phase, Involved: r.Involved, Session: strings.TrimSpace(r.SessionID)}
		if s, ok := latest[r.Run]; ok {
			c.Node = strings.TrimSpace(s.Node)
			if c.Node == "" {
				c.Node = c.Phase
			}
			if strings.TrimSpace(s.Session) != "" {
				c.Session = strings.TrimSpace(s.Session)
			}
			c.SpawnSeq = s.Seq
			c.SpawnStatus = s.Status
		} else {
			c.Node = c.Phase // 投影被挤出/缺席=诚实降级到相位锚，不编造节点名
			c.SpawnStatus = "missing"
		}
		out = append(out, c)
	}
	return out
}

// W5DrainRecoveryAction 一次恢复决策（reattach=只留意图；receipt-missing=可出站 attention 事件）。
type W5DrainRecoveryAction struct {
	Kind     string `json:"kind"` // reattach|receipt-missing
	Reason   string `json:"reason"`
	Run      int64  `json:"run"`
	Workflow string `json:"workflow"`
	Node     string `json:"node"`
	Session  string `json:"session,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Signal   string `json:"signal,omitempty"`
	Type     string `json:"type,omitempty"` // receipt-missing=Escalate（非 ServiceSessionCompleted）
	Level    string `json:"level,omitempty"`
	DedupKey string `json:"dedupKey,omitempty"`
	Involved string `json:"involved,omitempty"`
}

// W5DrainInvolved workflow 锚 → Workflow/<scope>/<name>（已带前缀则原样——不二次拼）。
func W5DrainInvolved(workflowName string) string {
	wf := strings.TrimSpace(workflowName)
	if wf == "" {
		return ""
	}
	if strings.HasPrefix(wf, "Workflow/") {
		return wf
	}
	return "Workflow/global/" + wf
}

// ScanW5DrainRecovery 恢复扫描主判定（纯函数 + 幂等账；alive 可注入）。
//
// 优先级：显式完成通知（completed=true）=已由部署侧正当回执，跳过（不重复上报）；
// 显式未完成通知（SIGTERM/disposed/exitCode≠0）→ receipt-missing（shutdown-no-completion）；
// 锚可证活 → reattach；锚不可证活 → receipt-missing（restart-orphan，opaque session id
// 无法机读活性，一律按不可证处理——宁报缺口）。
func ScanW5DrainRecovery(cands []W5DrainCandidate, ledger *W5DrainLedger,
	alive func(string) bool, now time.Time) ([]W5DrainRecoveryAction, error) {
	actions := []W5DrainRecoveryAction{}
	for _, c := range cands {
		wf, node := strings.TrimSpace(c.Workflow), strings.TrimSpace(c.Node)
		if wf == "" || node == "" {
			continue // 锚不全=不发明恢复动作
		}
		sess := strings.TrimSpace(c.Session)
		if n, ok := ledger.Find(W5DrainKindShutdown, wf, c.Run, node, sess); ok && n.Completed {
			continue // 真实完成已由部署侧回执，恢复面零翻转
		}
		var a W5DrainRecoveryAction
		if n, ok := ledger.Find(W5DrainKindShutdown, wf, c.Run, node, sess); ok && !n.Completed {
			a = W5DrainRecoveryAction{
				Kind: W5DrainKindReceiptMissing, Reason: "shutdown-no-completion",
				ExitCode: n.ExitCode, Signal: n.Signal,
			}
		} else if alive != nil && alive(sess) {
			a = W5DrainRecoveryAction{Kind: W5DrainKindReattach, Reason: "session-anchor-alive"}
		} else {
			a = W5DrainRecoveryAction{Kind: W5DrainKindReceiptMissing, Reason: "restart-orphan"}
		}
		a.Run, a.Workflow, a.Node, a.Session = c.Run, wf, node, sess
		if a.Kind == W5DrainKindReceiptMissing {
			a.Type = schemelib.EventTypeEscalate // Scheme 注册类型，attention 路由
			a.Level = "error"
			a.DedupKey = W5DrainNoticeKey(W5DrainKindReceiptMissing, wf, c.Run, node, "")
			a.Involved = c.Involved
			if a.Involved == "" {
				a.Involved = W5DrainInvolved(wf)
			}
		}
		rec := W5DrainNotice{
			Kind: a.Kind, Workflow: wf, Run: c.Run, Node: node, Session: sess,
			ExitCode: a.ExitCode, Signal: a.Signal, Reason: a.Reason,
			Type: a.Type, Level: a.Level, DedupKey: a.DedupKey, Involved: a.Involved,
			At: now.UTC().Format(time.RFC3339Nano),
		}
		rec.Key = W5DrainNoticeKey(a.Kind, wf, c.Run, node, sess)
		if ledger != nil {
			added, err := ledger.Add(rec)
			if err != nil {
				return nil, fmt.Errorf("w5drain 恢复留痕 %s: %w", rec.Key, err)
			}
			if !added {
				continue // 同 kind 同锚已处理——重复恢复幂等
			}
		}
		actions = append(actions, a)
	}
	return actions, nil
}

// W5DrainEventPayload 回执缺失事件注入载荷（POST /v1/events 同形；source 由服务端判定恒 human）。
type W5DrainEventPayload struct {
	Type     string `json:"type"`
	Involved string `json:"involved"`
	Level    string `json:"level"`
	DedupKey string `json:"dedupKey"`
	Reason   string `json:"reason,omitempty"`
	Run      int64  `json:"run,omitempty"`
}

// W5DrainPublishResult 一次出站结果（缺席 URL=queued 只留账；失败=显式 error，不静默吞）。
type W5DrainPublishResult struct {
	Kind   string `json:"kind"`
	Run    int64  `json:"run"`
	Status string `json:"status"` // sent|queued|failed
	Code   int    `json:"code,omitempty"`
	Error  string `json:"error,omitempty"`
}

// PublishW5DrainActions 仅对 receipt-missing 出站 Escalate；reattach 纯留痕零出站。
// 每条独立 POST（失败不阻断其余；幂等由 dedupKey + 事件总线窗口 + 账本键三重保证）。
func PublishW5DrainActions(actions []W5DrainRecoveryAction, eventURL string, hc *http.Client) []W5DrainPublishResult {
	out := []W5DrainPublishResult{}
	url := strings.TrimSpace(eventURL)
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	for _, a := range actions {
		if a.Kind != W5DrainKindReceiptMissing {
			continue
		}
		r := W5DrainPublishResult{Kind: a.Kind, Run: a.Run, Status: "queued"}
		if url == "" {
			r.Error = "CORE_SYSTEM_W5DRAIN_EVENT_URL 缺席（回执缺失只留账、未出站——缺口可见）"
			out = append(out, r)
			continue
		}
		payload, err := json.Marshal(W5DrainEventPayload{
			Type: a.Type, Involved: a.Involved, Level: a.Level, DedupKey: a.DedupKey,
			Reason: a.Reason + "（service 回执缺失，未谎称完成——disposed≠done）", Run: a.Run,
		})
		if err != nil {
			r.Status, r.Error = "failed", err.Error()
			out = append(out, r)
			continue
		}
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			r.Status, r.Error = "failed", err.Error()
			out = append(out, r)
			continue
		}
		req.Header.Set("content-type", "application/json")
		resp, err := hc.Do(req)
		if err != nil {
			r.Status, r.Error = "failed", err.Error()
			out = append(out, r)
			continue
		}
		defer func() { _ = resp.Body.Close() }()
		r.Code = resp.StatusCode
		if resp.StatusCode >= 300 {
			r.Status, r.Error = "failed", fmt.Sprintf("事件面 HTTP %d", resp.StatusCode)
		} else {
			r.Status = "sent"
		}
		out = append(out, r)
	}
	return out
}

// listW5DrainRuns / listW5DrainSpawns 分页读运行态投影（游标=末行 Cursor；不前进即停防热循环）。
func listW5DrainRuns(store runtimestore.Store) ([]runtimestore.RunRow, error) {
	out := []runtimestore.RunRow{}
	var since int64
	for {
		rows, err := store.ListRuns(500, since)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(rows) < 500 {
			break
		}
		next := rows[len(rows)-1].Cursor
		if next <= since {
			break
		}
		since = next
	}
	return out, nil
}

func listW5DrainSpawns(store runtimestore.Store) ([]runtimestore.ServiceSpawnRow, error) {
	out := []runtimestore.ServiceSpawnRow{}
	var since int64
	for {
		rows, err := store.ListServiceSpawns(500, since)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(rows) < 500 {
			break
		}
		next := rows[len(rows)-1].Cursor
		if next <= since {
			break
		}
		since = next
	}
	return out, nil
}

// w5drainRecoverHandler 恢复面：GET=预览（临时内存账，零写零出站）；POST=实际扫描实际留痕实际出站。
func w5drainRecoverHandler(commit bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		store, _, note, degraded := w5drainRT.sources(r)
		var runs []runtimestore.RunRow
		var spawns []runtimestore.ServiceSpawnRow
		if store != nil {
			var err error
			runs, err = listW5DrainRuns(store)
			if err != nil {
				writeW5DrainJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			spawns, err = listW5DrainSpawns(store)
			if err != nil {
				writeW5DrainJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
		ledgerPath := ""
		if commit {
			ledgerPath = w5drainLedgerPath()
		}
		ledger, err := w5drainRT.ledgerOf(ledgerPath)
		if err != nil {
			writeW5DrainJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		bootID := strings.TrimSpace(os.Getenv(W5DrainEnvBootID))
		already := false
		if commit && bootID != "" {
			if ledger.Has(W5DrainKindBoot, bootID, 0, "", "") {
				already = true
			}
		}
		cands := CollectW5DrainCandidates(runs, spawns, time.Now())
		actions := []W5DrainRecoveryAction{}
		published := []W5DrainPublishResult{}
		if !already {
			actions, err = ScanW5DrainRecovery(cands, ledger, W5DrainAnchorAlive, time.Now())
			if err != nil {
				writeW5DrainJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			if commit {
				eventURL := strings.TrimSpace(r.URL.Query().Get("eventUrl"))
				if eventURL == "" {
					eventURL = strings.TrimSpace(os.Getenv(W5DrainEnvEvent))
				}
				published = PublishW5DrainActions(actions, eventURL, nil)
				if bootID != "" {
					_, _ = ledger.Add(W5DrainNotice{
						Kind: W5DrainKindBoot, Workflow: bootID,
						Reason: "lazy-recovery-boot-marker", At: time.Now().UTC().Format(time.RFC3339Nano),
					})
				}
			}
		}
		writeW5DrainJSON(w, http.StatusOK, map[string]any{
			"ok": true, "commit": commit, "degraded": degraded, "note": note,
			"candidates": len(cands), "alreadyScanned": already,
			"actions": actions, "published": published,
			"redLine": "disposed≠done：未发 ServiceSessionCompleted，未改 run 状态",
		})
	}
}
