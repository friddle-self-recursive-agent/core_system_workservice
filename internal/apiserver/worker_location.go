package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	aq "github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func registerWorkerReports(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/agent-questions/webhook/worker", func(w http.ResponseWriter, r *http.Request) {
		if d.o.agentQuestionsToken == "" || !webhookTokenOK(r, d.o.agentQuestionsToken) {
			writeJSON(w, 403, map[string]string{"error": "worker credential required"})
			return
		}
		observer, ok := d.runs.(interface {
			ObserveWorker(workflow.WorkerReport) error
		})
		if !ok {
			writeJSON(w, 503, map[string]string{"error": "worker reports unavailable"})
			return
		}
		var report workflow.WorkerReport
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&report) != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid worker observation"})
			return
		}
		if err := observer.ObserveWorker(report); err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
}

func runLocation(ctx context.Context, d *deps, run workflow.RunRecord) map[string]any {
	if !strings.HasPrefix(run.Involved, "ChangePlan/") {
		return nil
	}
	attempt := workflow.AttemptID(run)
	loc := map[string]any{"plan": run.Involved, "run": run.Run, "attempt": attempt, "phase": run.Phase}
	if a := run.Delivery; a != nil {
		loc["stage"] = a.Stage
		loc["unit"] = a.Unit.Name
	}
	for _, n := range run.Nodes {
		if n.Phase == run.Phase {
			loc["node"] = n.Name
			for _, name := range []string{n.AgentRef, n.ExecutorRef, n.Connector, n.Executor, run.Agent} {
				if name != "" {
					loc["executor"] = name
					break
				}
			}
			break
		}
	}
	state := ""
	if run.Status == workflow.RunSuspended && run.SuspendWhy == workflow.SuspendAgentCLI {
		state = "awaiting-receipt"
	}
	if w := run.Worker; w != nil {
		if w.Attempt == attempt || attempt == "" {
			loc["worker"] = w
		}
		if w.Attempt == attempt {
			state = w.Process
			if state == "running" && time.Since(w.ObservedAt) > 2*time.Minute {
				state = "awaiting-receipt"
			}
		}
	}
	if run.Phase == string(workflow.AwaitingApproval) && run.Status == workflow.RunSuspended {
		state = "awaiting-authorization"
	}
	if d.o.agentQuestions != nil {
		for _, q := range d.o.agentQuestions.Pending(0) {
			if q.Run == run.Run && q.Node == loc["node"] && (q.Attempt == attempt && attempt != "" || q.Attempt == "" && q.AskAt >= attemptMillis(attempt)) && (q.Preflight || q.Source == aq.SourceConnector && q.Action != "") {
				state = "awaiting-authorization"
				loc["callId"] = q.CallID
				break
			}
		}
	}
	if loc["stage"] == nil {
		loc["stage"] = stageForRun(ctx, d, run)
	}
	if state != "" {
		loc["state"] = state
	}
	return loc
}
func attemptMillis(attempt string) int64 {
	t, err := time.Parse(time.RFC3339Nano, attempt)
	if err != nil {
		return 1 << 62
	}
	return t.UnixMilli()
}
func bindQuestionOrigin(d *deps, rec *aq.Record) bool {
	if rec.Run <= 0 {
		return rec.Plan == "" && rec.Attempt == ""
	}
	run, ok := findRunForTrace(d.runs, d.o.runStore, rec.Run)
	if !ok {
		return rec.Attempt == "" && rec.Plan == ""
	}
	if rec.Source == aq.SourceConnector && run.HasReviewedInputs() && rec.Attempt == "" {
		return false
	}
	if rec.Source == aq.SourceConnector && rec.Attempt != "" && run.Status != workflow.RunSuspended || rec.Workflow != "" && rec.Workflow != run.Workflow || rec.Plan != "" && rec.Plan != run.Involved || rec.Attempt != "" && (rec.Attempt != workflow.AttemptID(run) || !nodeMatches(run, rec.Node)) {
		return false
	}
	rec.Workflow = run.Workflow
	if strings.HasPrefix(run.Involved, "ChangePlan/") {
		rec.Plan = run.Involved
	}
	if a := run.Delivery; a != nil {
		rec.Stage = a.Stage
	}
	if rec.Stage == "" {
		rec.Stage = stageForRun(context.Background(), d, run)
	}
	if nodeMatches(run, rec.Node) {
		if rec.Attempt == "" && run.Status == workflow.RunSuspended {
			rec.Attempt = workflow.AttemptID(run)
		}
		for _, n := range run.Nodes {
			if n.Name == rec.Node && n.Phase == run.Phase {
				rec.Executor = n.AgentRef
				if rec.Executor == "" {
					rec.Executor = n.Connector
				}
				break
			}
		}
		if w := run.Worker; w != nil && w.Attempt == rec.Attempt && w.Node == rec.Node {
			if rec.Pod != "" && w.Pod != "" && rec.Pod != w.Pod || rec.AgentSessionID != "" && w.Session != "" && rec.AgentSessionID != w.Session {
				return false
			}
			if rec.Pod == "" {
				rec.Pod = w.Pod
			}
			if rec.AgentSessionID == "" {
				rec.AgentSessionID = w.Session
			}
		}
	}
	if rec.Preflight && run.HasReviewedInputs() && (rec.Pod == "" && rec.AgentSessionID == "" || strings.TrimSpace(rec.Target) == "" || strings.TrimSpace(rec.Action) == "") {
		return false
	}
	return true
}
func nodeMatches(run workflow.RunRecord, name string) bool {
	for _, n := range run.Nodes {
		if n.Name == name && n.Phase == run.Phase {
			return true
		}
	}
	return false
}

func stageForRun(ctx context.Context, d *deps, run workflow.RunRecord) string {
	parts := strings.Split(run.Involved, "/")
	if d.objects == nil || len(parts) != 3 || parts[0] != schemelib.KindChangePlan {
		return ""
	}
	obj, err := d.objects.Get(ctx, parts[0], parts[1], parts[2])
	if err != nil || obj == nil {
		return ""
	}
	p, err := lc.ReadPlan(obj)
	if err != nil {
		return ""
	}
	for _, s := range p.Stages {
		if s.Run == run.Run && s.Workflow == "Workflow/"+run.WorkflowScope+"/"+run.Workflow {
			return s.Kind
		}
	}
	return ""
}
