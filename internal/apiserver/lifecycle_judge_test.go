package apiserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	aq "github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestLifecycleJudgeRejection(t *testing.T) {
	p := lc.Plan{Loop: &lc.SystemLoop{Mode: "auto", System: "unit", Pending: map[string]string{"design": "v2"}}, Stages: []lc.Stage{{Kind: "development", System: "unit", State: "Succeeded", Run: 7}, {Kind: "deployment", System: "unit", State: "Running", Run: 8}}}
	rejected := workflow.SystemExit{Blocked: true}
	if judgeExit(p, 1, rejected) != replan || judgeExit(p, 1, workflow.SystemExit{}) != "ask" {
		t.Fatal("decision")
	}
	if judgeExit(p, 1, workflow.SystemExit{Blocked: true, SessionReviewed: true}) != "ask" {
		t.Fatal("administrator review must not replan automatically")
	}
	p.Loop.ReworkOf = 5
	if judgeExit(p, 1, rejected) != "ask" {
		t.Fatal("unbounded repeat")
	}
	p.Loop.ReworkOf = 0
	p.Loop.Mode = "human"
	if judgeExit(p, 1, rejected) != "ask" {
		t.Fatal("human gate")
	}
	p.Loop.Mode = "auto"
	p.Loop.Pending = nil
	if judgeExit(p, 1, rejected) != "ask" {
		t.Fatal("retry without changed inputs")
	}
}

func TestLifecycleJudgeQuestionRoundTrip(t *testing.T) {
	now := time.Now()
	store := aq.New(t.TempDir())
	l := &systemLifecycle{deps: &deps{o: &options{agentQuestions: store}}}
	p := lc.Plan{Receipt: "ChangePlan/unit/a", Digest: strings.Repeat("b", 64), Loop: &lc.SystemLoop{System: "unit", Mode: "auto"}, Stages: []lc.Stage{{Kind: "deployment", Workflow: "Workflow/unit/release", System: "unit", State: "Running", Run: 8}}}
	row := workflow.RunRecord{Run: 8, Status: workflow.RunFailed, Phase: "Publish", Workflow: "release", WorkflowScope: "unit", Involved: p.Receipt, DedupKey: "change:" + p.Digest + ":0:0",
		Nodes:         []workflow.NodeView{{Phase: "Publish", Unit: "agent", Provider: workflow.ProviderOpenAICLI, Name: "ship"}},
		History:       []workflow.HistoryRow{{From: "Publish", To: "Publish", On: workflow.EdgeAgentCLISpawn, At: now.Add(-2 * time.Minute).Format(time.RFC3339Nano)}, {From: "Publish", To: "Publish", On: workflow.EdgeAgentCLIError, At: now.Format(time.RFC3339Nano)}},
		NodeArtifacts: []workflow.NodeArtifact{{Kind: "AgentSessionReceipt", Node: "ship", Phase: "Publish", At: now.Add(-time.Second).Format(time.RFC3339Nano), Summary: `{"status":"failed","sessionId":"sid"}`}}}
	wrong := row
	wrong.Involved = "ChangePlan/unit/other"
	if d, _ := l.judge(p, 0, wrong); d.action != "" {
		t.Fatal(d)
	}
	for i := 0; i < 2; i++ {
		d, e := l.judge(p, 0, row)
		if e != nil || d.action != "ask" {
			t.Fatal(d, e)
		}
	}
	qs := store.Pending(10)
	if len(qs) != 1 || qs[0].AgentSessionID != "sid" || qs[0].Run != 8 || qs[0].Node != "ship" || qs[0].Source != aq.SourceLifecycle {
		t.Fatal(qs)
	}
	if recoveryChoice(qs[0], []aq.AnswerItem{{ID: "recovery", Custom: "ok"}}) != "" {
		t.Fatal("free text")
	}
	if _, e := store.SettleBy(qs[0].CallID, []aq.AnswerItem{{ID: "recovery", Selected: []string{retryStage}}}, "admin"); e != nil {
		t.Fatal(e)
	}
	if d, e := l.judge(p, 0, row); e != nil || d.action != retryStage {
		t.Fatal(d, e)
	}
}
func TestLifecycleQuestionAdminOnly(t *testing.T) {
	handler, s := newQuestionFixture(t, "")
	q := &aq.Record{CallID: "recovery", Source: aq.SourceLifecycle, Questions: []aq.Question{{ID: "recovery", Options: []aq.QuestionOption{{Label: replan}}}}}
	if err := s.Put(q); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/agent-questions/recovery/answer", strings.NewReader(`{"answers":[{"id":"recovery","selected":["按最新资料重新派发"]}]}`)))
	if w.Code != 403 || s.Get(q.CallID).Settled() {
		t.Fatal(w.Code)
	}
}
