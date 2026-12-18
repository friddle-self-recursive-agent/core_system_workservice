package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/aliyunsystemone"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type developerJudgeConnector struct {
	connectors.OpsConnector
	invoke func([]byte) ([]byte, error)
}

func (c developerJudgeConnector) Invoke(_ context.Context, _ string, input []byte) ([]byte, error) {
	return c.invoke(input)
}

func TestDeveloperLoopJudgeDecision(t *testing.T) {
	const docEvent = `{"run":42,"replayOf":40,"repository":"owner/app","trigger":{"type":"DocApplied","involved":"DesignDoc/core/design"}}`
	const opsEvent = `{"run":42,"trigger":{"type":"DevOpsIncidentRequested","source":"connector","dedupKey":"inner-devops:test","note":"{\"id\":\"test\",\"eventType\":\"DevOpsIncidentRequested\",\"category\":\"ops\",\"group\":{\"fields\":{\"reason\":\"Unhealthy\"}}}"}}`
	repo := &fakeSpec291Repo{objs: map[string]*repository.Object{
		"WorkflowPlan/global/plan-run40": {Content: []byte(`spec:
  items:
    - {"key":"fix-doc","action":"fix","involved":"DesignDoc/core/design","repo":"owner/app","reason":"Fix the invalid input parser"}
`)},
	}}
	for _, tc := range []struct {
		name, event, candidate, response string
		providerError                    bool
	}{
		{"development from replay plan", docEvent, "development", "development", false},
		{"verified operations", opsEvent, "operations", "operations", false},
		{"百炼 closes matched plan", docEvent, "development", "close", false},
		{"no matching evidence", `{"run":42,"trigger":{"type":"DocApplied"}}`, "", "close", false},
		{"unavailable 百炼", docEvent, "development", "", true},
		{"百炼 cannot add a route", docEvent, "development", "operations", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			connector := developerJudgeConnector{invoke: func(input []byte) ([]byte, error) {
				calls++
				var req aliyunsystemone.Request
				if err := json.Unmarshal(input, &req); err != nil || len(req.Choices) != 2 || req.Choices[tc.candidate] == "" || req.Choices["close"] == "" {
					t.Fatalf("unexpected judge request: %s (%v)", input, err)
				}
				if tc.providerError {
					return nil, errors.New("百炼 unavailable")
				}
				return json.Marshal(aliyunsystemone.Verdict{Decision: tc.response, Confidence: 0.92, Model: "decision-model"})
			}}
			out, err := judgeDeveloperLoop(repo, connector, builtinDeps{})(t.Context(), "judge", json.RawMessage(tc.event))
			if (calls == 1) != (tc.candidate != "") || calls > 1 {
				t.Fatalf("unexpected number of 百炼 calls: %d", calls)
			}
			if tc.providerError || (tc.response != "close" && tc.response != tc.candidate) {
				if err == nil || len(out) != 0 {
					t.Fatalf("expected failure without a branch, got %s (%v)", out, err)
				}
				return
			}
			var receipt struct {
				Decision string
				Result   struct {
					PlanItem        *fanItem
					JudgeModel      string
					JudgeConfidence float64
				}
			}
			if err != nil || json.Unmarshal(out, &receipt) != nil || receipt.Decision != tc.response ||
				(receipt.Result.PlanItem != nil) != (tc.response == "development") ||
				(receipt.Result.JudgeModel == "decision-model") != (calls == 1) || (receipt.Result.JudgeConfidence == 0.92) != (calls == 1) {
				t.Fatalf("unexpected workflow receipt: %s (%v)", out, err)
			}
		})
	}
}
