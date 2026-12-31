package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/patrol"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const (
	fioRuntimeFault = "FioRuntimeFault"   // 事件类型不再默认内置（2026-12-31 收口）——实例 opt-in 时在 scheme 声明；发射侧已由 WorkflowInstalled 门控
	fioFaultSubject = "WorkService/global/cored"
	fioHTTPPanic    = "http-handler-panic"
)

// Keep the server's panic behavior and send only a stable error class to the workflow.
func observeHTTPPanics(next http.Handler, publisher *eventpub.Publisher) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if failure := recover(); failure != nil {
				if failure != http.ErrAbortHandler && publisher != nil &&
					publisher.Sch.WorkflowInstalled("cored-bug-report", false) {
					_, _ = publisher.PublishAs(eventpub.Request{
						Type: fioRuntimeFault, Involved: fioFaultSubject, Note: fioHTTPPanic,
						DedupKey: "fio-runtime-fault:" + fioHTTPPanic,
					}, eventpub.SourceSystem)
				}
				panic(failure)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func judgeSelfBug(_ context.Context, _ string, input json.RawMessage) (json.RawMessage, error) {
	var params struct {
		Trigger struct{ Type, Source, Involved, DedupKey, Note string }
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return nil, fmt.Errorf("Fio self-report requires an archived trigger")
	}
	t := params.Trigger
	verifiedPanic := t.Type == fioRuntimeFault && t.Source == eventpub.SourceSystem &&
		t.Involved == fioFaultSubject && t.Note == fioHTTPPanic
	verifiedMetric := t.Type == schemelib.EventTypeMetricThreshold && t.Source == "metrics" &&
		t.Involved == fioFaultSubject && strings.HasPrefix(t.DedupKey, "events."+fioRuntimeFault+":")
	// chat 缺陷反馈入口（2026-12-17 用户裁定「chat 可以触发提交 bug」）：BugReport 事件
	// （task 模式派单/人工显式形态）——note 携带用户描述的缺陷摘要，直接 report。
	verifiedChat := t.Type == schemelib.EventTypeBugReport && (t.Source == "human" || t.Source == "agent" || t.Source == eventpub.SourceSystem)
	if verifiedChat {
		payload, err := json.Marshal(map[string]any{
			"decision": "report",
			"result":   map[string]string{"class": "chat-bug-report", "summary": strings.TrimSpace(t.Note)},
		})
		if err != nil {
			return nil, err
		}
		return json.RawMessage(payload), nil
	}
	if !verifiedPanic && !verifiedMetric {
		return json.RawMessage(`{"decision":"ignore","result":{"reason":"no Fio defect in the allowlisted evidence"}}`), nil
	}
	return json.RawMessage(`{"decision":"report","result":{"class":"http-handler-panic"}}`), nil
}

func reportSelfBug() func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	var lock sync.Mutex
	return func(ctx context.Context, _ string, input json.RawMessage) (json.RawMessage, error) {
		var params struct {
			Owner, Repo string
			Result      struct{ Class, Summary string }
		}
		if json.Unmarshal(input, &params) != nil || (params.Result.Class != fioHTTPPanic && params.Result.Class != "chat-bug-report") {
			return nil, fmt.Errorf("Fio issue publication requires a confirmed fault class")
		}
		if params.Owner == "" || params.Repo == "" {
			return nil, fmt.Errorf("Fio GitHub repository is missing from workflow parameters")
		}
		conn, ok := connectors.LookupOpsConnector("connectops-gh")
		if !ok || !connectors.HasOp(conn, "issue-list") || !connectors.HasOp(conn, "issue-create") {
			return nil, fmt.Errorf("Fio GitHub connector is missing issue-list or issue-create")
		}
		chatReport := params.Result.Class == "chat-bug-report"
		title := "[Fio runtime] HTTP handler panic"
		if chatReport {
			summary := strings.TrimSpace(params.Result.Summary)
			if len(summary) > 80 {
				summary = summary[:80] + "…"
			}
			title = "[Fio bug] " + summary
			if title == "[Fio bug] " {
				title = "[Fio bug] user-reported defect"
			}
		}
		lock.Lock()
		defer lock.Unlock()
		query, err := json.Marshal(map[string]string{"owner": params.Owner, "repo": params.Repo, "state": "open"})
		if err != nil {
			return nil, err
		}
		raw, err := conn.Invoke(ctx, "issue-list", query)
		if err != nil {
			return nil, fmt.Errorf("Fio GitHub issue lookup failed")
		}
		type openIssue struct {
			Title  string
			Number int64
		}
		var issues []openIssue
		if err := json.Unmarshal(raw, &issues); err != nil {
			var list struct{ Items []openIssue }
			if json.Unmarshal(raw, &list) != nil || list.Items == nil {
				return nil, fmt.Errorf("Fio GitHub issue list response is invalid")
			}
			issues = list.Items
		}
		for _, item := range issues {
			if item.Title == title && item.Number > 0 {
				return json.Marshal(map[string]any{"result": map[string]any{"issue": item.Number, "reused": true}})
			}
		}
		sink := patrol.OpsIssueSink{Connector: conn}
		body := "Fio's HTTP server recovered a panic in a request handler. Investigate the handler and add a regression test. This report contains only the fault class."
		if chatReport {
			body = "User-reported defect via chat bug-report workflow.\n\nSummary:\n" + strings.TrimSpace(params.Result.Summary) + "\n\n---\nReported by chat task dispatch (cored-bug-report)."
		}
		ref, err := sink.CreateIssue(ctx, patrol.IssueDraft{
			Owner: params.Owner, Repo: params.Repo, Title: title,
			Body:   body,
			Labels: []string{},
		})
		if err != nil {
			return nil, fmt.Errorf("Fio GitHub issue publication failed")
		}
		return json.Marshal(map[string]any{"result": map[string]any{"issue": ref.Number}})
	}
}
