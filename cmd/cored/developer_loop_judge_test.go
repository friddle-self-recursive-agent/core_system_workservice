package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/aliyunsystemone"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestDeveloperLoopRoutesOnlyConfirmedActions(t *testing.T) {
	const target = "friddle-self-recursive-agent/core_system_workservice"
	const involved = "DesignDoc/core/workflow-design/devops-respond.md"
	repo := &fakeSpec291Repo{objs: map[string]*repository.Object{
		"WorkflowPlan/global/plan-run793": {Content: []byte(`spec:
  items:
    - {"key":"fix","title":"Fix event reading","action":"fix","reason":"Verified repair target","involved":"` + involved + `","repo":"` + target + `"}
`)},
	}}
	judge := judgeDeveloperLoop(repo, developerJudgeConnector{invoke: func(input []byte) ([]byte, error) {
		var req aliyunsystemone.Request
		if err := json.Unmarshal(input, &req); err != nil {
			return nil, err
		}
		for choice := range req.Choices {
			if choice != "close" {
				return json.Marshal(aliyunsystemone.Verdict{Decision: choice, Confidence: 0.97, Model: "decision-model"})
			}
		}
		t.Fatal("judge request is missing the locally verified action")
		return nil, nil
	}}, builtinDeps{})

	run := func(t *testing.T, trigger map[string]any, replayOf int64, repoName, want string) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"run": 900, "replayOf": replayOf, "repository": repoName, "trigger": trigger})
		if err != nil {
			t.Fatal(err)
		}
		out, err := judge(context.Background(), "judge", raw)
		if err != nil {
			t.Fatal(err)
		}
		var decision struct {
			Decision string
			Result   struct{ PlanItem *fanItem }
		}
		if err := json.Unmarshal(out, &decision); err != nil {
			t.Fatal(err)
		}
		if decision.Decision != want || (decision.Result.PlanItem != nil) != (want == "development") {
			t.Fatalf("want %s, got %s", want, out)
		}
	}

	doc := map[string]any{"type": "DocApplied", "source": "apply", "involved": involved}
	run(t, doc, 793, target, "development")
	run(t, doc, 0, target, "close")
	run(t, doc, 793, "example/other", "close")
	ops := map[string]any{
		"type": "DevOpsIncidentRequested", "source": "connector", "dedupKey": "inner-devops:case1",
		"note": `{"id":"case1","category":"ops","eventType":"DevOpsIncidentRequested","group":{"fields":{"reason":"dependency-unavailable"}}}`,
	}
	run(t, ops, 0, target, "operations")
	ops["note"] = `{"id":"case1","category":"ops","eventType":"DevOpsIncidentRequested","group":{"fields":{"reason":"application-error"}}}`
	run(t, ops, 0, target, "close")
}
