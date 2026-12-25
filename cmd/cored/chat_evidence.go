package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Return complete JSON even when the model's transcript limit is smaller
// than the requested page. Keep newest entries and indicate omitted rows.
func chatRows[T any](key string, rows []T, out map[string]any) string {
	if out == nil {
		out = map[string]any{}
	}
	for {
		out[key], out["count"] = rows, len(rows)
		raw, err := json.Marshal(out)
		if err != nil {
			return `{"error":"查询结果编码失败"}`
		}
		if utf8.RuneCount(raw) <= sessionchat.ChatToolResultClip {
			return string(raw)
		}
		if len(rows) == 0 {
			return `{"error":"单条记录过长，请缩小范围"}`
		}
		rows = rows[:len(rows)-1]
		out["truncated"] = true
	}
}

// A connector error may contain a response, signed URL or login challenge.
// Drop credential-bearing lines before clipping and never copy opaque blobs.
const chatCredentialPattern = `(?i)(authorization|cookie|bearer\s|(?:api[_-]?key|token|password|passwd|secret|private[_ -]?key)["']?\s*[:=]|-----BEGIN .*KEY)`

var chatSensitive = regexp.MustCompile(chatCredentialPattern + `|https?://`)

func chatText(s string) string {
	if s == "" {
		return ""
	}
	if chatSensitive.MatchString(s) {
		return "[敏感内容已省略]"
	}
	s = workflow.RedactSecrets(s)
	if !repository.SanitizeContentClean([]byte(s)) {
		return "[内部地址或身份信息已省略]"
	}
	if r := []rune(s); len(r) > 360 {
		return string(r[:360]) + "…"
	}
	return s
}

func chatRunID(args map[string]any) (int64, error) {
	v, present := args["run"]
	if !present {
		return 0, nil
	}
	n, ok := v.(float64)
	if !ok || n < 1 || n > 1<<53-1 || math.Trunc(n) != n {
		return 0, fmt.Errorf("run 必须是正整数")
	}
	return int64(n), nil
}

func chatSubject(ref, query string) bool {
	return ref == query || query != "" && !strings.Contains(query, "/") && strings.HasSuffix(ref, "/"+query)
}

func chatSystem(r workflow.RunRecord) string {
	if r.RunRequest != nil && r.RunRequest.System != "" {
		return r.RunRequest.System
	}
	if strings.Count(r.Involved, "/") >= 2 {
		return lifecycle.SystemOf(r.Involved)
	}
	return r.WorkflowScope
}

// Filter before taking the page. A bare object name is only a search hint
// for SQL, never a substring match or a grant to see a different run.
func (t *coredChatTools) matchingRuns(ctx context.Context, args map[string]any, projection runtimestore.RunQuery, limit int) ([]workflow.RunRecord, bool, error) {
	id, err := chatRunID(args)
	if err != nil {
		return nil, false, err
	}
	allowed := sessionchat.RunGrants(ctx)
	subject, system := stringOf(args["involved"]), stringOf(args["system"])
	q := runtimestore.RunQuery{Run: id, Workflow: stringOf(args["workflow"]), Service: stringOf(args["service"]), Before: math.MaxInt64, Slim: projection.Slim, EvidenceOnly: !projection.ResultOnly, ResultOnly: projection.ResultOnly, Limit: 32}
	if id > 0 {
		q.Workflow = ""
		q.Limit = 1
		if allowed != nil && !allowed[id] {
			return nil, false, nil
		}
	}
	if strings.Contains(subject, "/") {
		q.Involved = subject
	} else {
		q.Q = subject
	}
	if id == 0 && q.Workflow == "" && subject == "" && system == "" && q.Service == "" {
		q.StartedFrom = time.Now().Add(-48 * time.Hour).UTC()
	}
	var runs []workflow.RunRecord
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		page, err := t.runs.ListRunsQuery(q)
		if err != nil {
			return nil, false, fmt.Errorf("运行记录读取失败")
		}
		for _, row := range page {
			if allowed != nil && !allowed[row.Run] || subject != "" && !chatSubject(row.Involved, subject) {
				continue
			}
			r := workflow.RunRecordFromRow(row)
			if system != "" && chatSystem(r) != system {
				continue
			}
			if len(runs) == limit {
				return runs, true, nil
			}
			runs = append(runs, r)
		}
		if len(page) < q.Limit || id > 0 {
			return runs, false, nil
		}
		q.Before = page[len(page)-1].Run
	}
}

func (t *coredChatTools) eventRead(ctx context.Context, args map[string]any) (string, error) {
	id, err := chatRunID(args)
	if err != nil {
		return "", err
	}
	subject := stringOf(args["involved"])
	limit := min(50, chatArgInt(args, "limit", 10))
	q := opslog.EventQuery{Run: id, Type: stringOf(args[schemelib.TriggerFieldType]), EventID: stringOf(args["eventId"]), DedupKey: stringOf(args["dedupKey"]), Limit: limit + 1}
	out := map[string]any{"source": "event_log"}
	linked := map[int64]bool{}
	if (subject != "" || id != 0) && t.runs != nil {
		runs, more, err := t.matchingRuns(ctx, args, runtimestore.RunQuery{Slim: true}, 50)
		if err != nil {
			return "", err
		}
		var ids []int64
		for _, r := range runs {
			linked[r.Run] = true
			ids = append(ids, r.Run)
		}
		if len(ids) > 0 {
			out["relatedRuns"] = ids
		}
		if more {
			out["relatedRunsTruncated"] = true
		}
	}
	grants, refs := sessionchat.RunGrants(ctx), sessionchat.SearchGrants(ctx)
	rows, err := t.events.QueryEventsMatching(q, func(e opslog.EventLog) bool {
		if e.Run > 0 {
			if grants != nil && !grants[e.Run] {
				return false
			}
		} else if refs != nil && !refs[e.Involved] {
			return false
		}
		return subject == "" || chatSubject(e.Involved, subject) || linked[e.Run]
	})
	if err != nil {
		return "", fmt.Errorf("事件归档读取失败")
	}
	if len(rows) > limit {
		out["truncated"] = true
		rows = rows[:limit]
	}
	events := make([]map[string]any, 0, len(rows))
	for _, e := range rows {
		row := map[string]any{"eventId": e.EventID, "type": e.Type, "level": e.Severity, "involved": e.Involved, "at": e.Ts.Format(time.RFC3339Nano), "dedupKey": chatText(e.DedupKey), "run": e.Run}
		if subject != "" {
			if chatSubject(e.Involved, subject) {
				row["matchedBy"] = "involved"
			} else {
				row["matchedBy"] = "run"
			}
		}
		if e.Note != "" {
			row["note"] = chatText(e.Note)
		}
		events = append(events, row)
	}
	if len(events) == 0 {
		out["note"] = "查询范围内没有匹配的归档事件，无法据此判断是否上报。"
		if len(linked) > 0 {
			out["note"] = "有可见运行，但没有匹配的归档事件。用 run_read 或 log_read 查运行回执，不能据此判断是否上报。"
		}
	}
	return chatRows("events", events, out), nil
}

// These are control-plane receipts, not a copy of any worker's session.
type chatLog struct {
	LimitKind string `json:"limitKind,omitempty"`
	Run       int64  `json:"run"`
	Source    string `json:"source"`
	At        string `json:"at,omitempty"`
	Phase     string `json:"phase,omitempty"`
	To        string `json:"to,omitempty"`
	Node      string `json:"node,omitempty"`
	Service   string `json:"service,omitempty"`
	Op        string `json:"op,omitempty"`
	Status    string `json:"status,omitempty"`
	Edge      string `json:"edge,omitempty"`
	Note      string `json:"note,omitempty"`
	Error     string `json:"error,omitempty"`
}

// A phase may have more than one node. Never attribute a transition to
// one of them unless the archived definition identifies it unambiguously.
func chatPhaseNode(r workflow.RunRecord, phase string) workflow.NodeView {
	var match workflow.NodeView
	for _, n := range r.TraceNodes {
		if n.Phase == phase {
			if match.Name != "" {
				return workflow.NodeView{}
			}
			match = n
		}
	}
	return match
}

// Only project known diagnostic fields. NodeResult can contain arbitrary
// connector input, and agent session receipts can contain login material.
func chatArtifact(a workflow.NodeArtifact) string {
	switch a.Kind {
	case schemelib.ArtifactKindAgentSession, schemelib.ArtifactKindAgentSessionReceipt, schemelib.KindSessionLog:
		return ""
	case schemelib.ArtifactKindNodeResult:
		var info struct{ Status, Summary, Error, Reason string }
		if json.Unmarshal([]byte(a.Summary), &info) != nil {
			return ""
		}
		return chatText(strings.TrimSpace(strings.Join([]string{info.Status, info.Summary, info.Error, info.Reason}, " ")))
	}
	return chatText(a.Summary)
}

func chatTrace(r workflow.RunRecord) []chatLog {
	var logs []chatLog
	for _, h := range slices.Backward(r.History) {
		n := chatPhaseNode(r, h.From)
		l := chatLog{Run: r.Run, Source: "history", At: h.At, Phase: h.From, To: h.To, Node: n.Name, Service: n.Service, Op: n.Op, Edge: h.On, Note: chatText(h.Note)}
		if h.Evidence != "" {
			var evidence struct{ Error, FailureEdge, Op string }
			if json.Unmarshal([]byte(h.Evidence), &evidence) == nil {
				l.Error = chatText(evidence.Error)
				if evidence.Op != "" {
					l.Op = chatText(evidence.Op)
				}
				if l.Error == "" {
					l.Error = chatText(evidence.FailureEdge)
				}
			}
		}
		logs = append(logs, l)
	}
	for _, a := range slices.Backward(r.NodeArtifacts) {
		l := chatLog{Run: r.Run, Source: a.Kind, At: a.At, Phase: a.Phase, Node: a.Node, Status: a.Role, Note: chatArtifact(a)}
		if r.Status == workflow.RunFailed && a.Kind == schemelib.ArtifactKindAgentReport && (a.Role == "report" || a.Role == "error") {
			if reason := modelFailureReason("", a.Summary); reason == "output-limit" || reason == "context-limit" {
				l.LimitKind = reason
			}
		}
		if a.Role == "error" {
			l.Error, l.Note = l.Note, ""
		}
		logs = append(logs, l)
	}
	for _, v := range slices.Backward(r.NodeVerdicts) {
		logs = append(logs, chatLog{Run: r.Run, Source: "verdict", At: v.At, Phase: v.Phase, Node: v.Node, Edge: v.Word, Note: chatText(v.Note)})
	}
	if v := r.Verify; v != nil {
		logs = append(logs, chatLog{Run: r.Run, Source: "verify", Status: fmt.Sprintf("ok=%t", v.OK), Note: chatText(v.Note)})
	}
	return logs
}

func (t *coredChatTools) readRuns(ctx context.Context, args map[string]any, logsOnly bool) (string, error) {
	id, err := chatRunID(args)
	if err != nil {
		return "", err
	}
	limit := min(20, chatArgInt(args, "limit", 5))
	if logsOnly {
		limit = 20
	}
	detail := logsOnly || id > 0
	view := stringOf(args["view"])
	if view != "" && (!logsOnly || view != "logs" && view != "result") {
		return "", fmt.Errorf("不支持的视图，请用 log_read 的 logs 或 result")
	}
	if _, ok := args["offset"]; ok && view != "result" {
		return "", fmt.Errorf("offset 仅用于 result 视图")
	}
	if view == "result" {
		if id == 0 || stringOf(args["service"]) != "" {
			return "", fmt.Errorf("读取正文请指定单个 run，可选 node，不支持 service 过滤")
		}
		found, _, err := t.matchingRuns(ctx, args, runtimestore.RunQuery{ResultOnly: true}, 1)
		if err != nil {
			return "", err
		}
		if len(found) == 0 || !chatResultVisible(ctx, found[0]) {
			return "", fmt.Errorf("当前会话没有可读的运行结果")
		}
		return chatRunResult(found[0], args)
	}
	runs, more, err := t.matchingRuns(ctx, args, runtimestore.RunQuery{Slim: !detail}, limit)
	if err != nil {
		return "", err
	}
	out := map[string]any{}
	if more {
		out["truncated"] = true
	}
	if id > 0 && len(runs) == 1 && chatResultVisible(ctx, runs[0]) {
		out["readResult"] = map[string]any{"tool": "log_read", "run": id, "view": "result"}
	}
	rows := make([]map[string]any, 0, len(runs))
	var ids []int64
	logs := []chatLog{}
	node, service := stringOf(args["node"]), stringOf(args["service"])
	for _, r := range runs {
		ids = append(ids, r.Run)
		row := map[string]any{"run": r.Run, "workflow": r.Workflow, "phase": r.Phase, "status": r.Status, "startedAt": r.StartedAt, "involved": r.Involved, "owner": r.Owner, "system": chatSystem(r)}
		if r.SuspendWhy != "" {
			row["suspendWhy"] = r.SuspendWhy
		}
		if r.RunRequest != nil && r.RunRequest.Stage != "" {
			row["stage"] = r.RunRequest.Stage
		}
		if detail {
			if n := chatPhaseNode(r, r.Phase); n.Name != "" {
				row["node"] = n.Name
			}
			if w := r.Worker; w != nil {
				row["worker"] = map[string]any{"node": w.Node, "process": w.Process, "workspaceLock": w.WorkspaceLock, "observedAt": w.ObservedAt, "launchFailure": w.LaunchFailure != nil, "sessionFailure": w.SessionFailure != nil}
			}
			if v := r.Verify; v != nil {
				row["verify"] = map[string]any{"ok": v.OK, "note": chatText(v.Note), "passChecks": v.PassChecks, "errorFindings": v.ErrorFindings, "unbound": v.Unbound}
			}
			for _, l := range chatTrace(r) {
				if (node == "" || l.Node == node) && (service == "" || l.Service == service) {
					logs = append(logs, l)
				}
			}
		}
		rows = append(rows, row)
	}
	if !detail {
		return chatRows("runs", rows, out), nil
	}
	if src, ok := t.runs.(runtimestore.ReceiptReader); ok && len(ids) > 0 {
		receipts, err := src.SpawnReceipts(ids, service, node, 51)
		if err != nil {
			return "", fmt.Errorf("启动回执读取失败")
		}
		for _, r := range receipts {
			logs = append(logs, chatLog{Run: r.Run, Source: r.Source, Node: r.Node, Phase: r.Phase, Service: r.Service, Op: r.Op, At: r.At, Status: r.Status, Edge: r.FailureEdge, Error: chatText(r.Error)})
		}
	}
	slices.SortStableFunc(logs, func(a, b chatLog) int {
		x, _ := time.Parse(time.RFC3339Nano, a.At)
		y, _ := time.Parse(time.RFC3339Nano, b.At)
		return y.Compare(x)
	})
	if logsOnly {
		limit = min(50, chatArgInt(args, "limit", 15))
		if len(logs) > limit {
			out["truncated"] = true
			logs = logs[:limit]
		}
		out["runsExamined"] = len(runs)
		if len(logs) == 0 {
			out["note"] = "所查运行范围内无匹配回执。"
		}
		return chatRows("logs", logs, out), nil
	}
	if len(rows) > 0 {
		row := rows[0]
		if r := runs[0]; r.Status == workflow.RunFailed {
			// A stale attempt or earlier phase may also have an error. Only
			// attribute a cause from the current phase and attempt.
			attempt, _ := time.Parse(time.RFC3339Nano, workflow.AttemptID(r))
			for _, l := range logs {
				at, _ := time.Parse(time.RFC3339Nano, l.At)
				if l.Phase != r.Phase || at.Before(attempt) {
					continue
				}
				if l.Error != "" && row["failureReason"] == nil {
					row["failureReason"] = l.Error
				}
				if l.LimitKind != "" {
					row["limitKind"] = l.LimitKind
					row["failureReason"] = cmp.Or(l.Error, l.Note)
					break
				}
			}
			if len(r.History) > 0 {
				h := r.History[len(r.History)-1]
				row["lastEdge"] = h.On
				if row["failureReason"] == nil && h.Note != "" {
					row["lastNote"] = chatText(h.Note)
				}
			}
		}
		if len(logs) > 30 {
			row["logsTruncated"] = true
			logs = logs[:30]
		}
		// Keep the run identity intact for the follow-up action in the chat.
		for {
			row["logs"] = logs
			raw, _ := json.Marshal(row)
			if len(logs) == 0 || utf8.RuneCount(raw) < sessionchat.ChatToolResultClip-100 {
				break
			}
			logs = logs[:len(logs)-1]
			row["logsTruncated"] = true
		}
	}
	return chatRows("runs", rows, out), nil
}
