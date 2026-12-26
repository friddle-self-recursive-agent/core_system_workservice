package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
)

func TestChatEvidence(t *testing.T) {
	for _, driver := range []string{"memory", "sqlite"} {
		t.Run(driver, func(t *testing.T) {
			runs, err := runtimestore.Open(driver, "")
			if err != nil {
				t.Fatal(err)
			}
			defer runs.Close()
			events, err := opslog.OpenSQLite("")
			if err != nil {
				t.Fatal(err)
			}
			defer events.Close()
			tools := &coredChatTools{runs: runs, events: events}
			if !tools.Supports("log.read") || (&coredChatTools{}).Supports("log.read") {
				t.Fatal("log availability")
			}
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			now := time.Now().UTC()
			stamp := now.Format(time.RFC3339Nano)
			const plan = "ChangePlan/shop-ui/change-42"
			for i := 1; i <= 70; i++ {
				r := runtimestore.RunRow{Run: int64(i), Workflow: "build", Involved: "ChangePlan/shop-ui/change-420", StartedAt: stamp, Status: "failed", Phase: "Testing"}
				if i == 1 || i == 2 {
					r.Involved = plan
					r.SpecJSON = `{"workflowScope":"shared","runRequest":"{\"system\":\"shop-ui\",\"stage\":\"verification\"}","traceNodes":"[{\"name\":\"check\",\"phase\":\"Testing\"}]","worker":"{\"process\":\"exited\",\"workspaceLock\":\"released\",\"launchFailure\":{}}","nodeArtifacts":"[{\"node\":\"check\",\"role\":\"error\",\"kind\":\"AgentReport\",\"summary\":\"invalid route\"},{\"kind\":\"AgentSessionReceipt\",\"summary\":\"PRIVATE\"}]","llmSnapshots":"[{}]"}`
					r.VerifyJSON = `{"ok":false,"errorFindings":1,"note":"blocked"}`
					r.HistoryJSON = `[{"from":"Testing","to":"Testing","on":"failed","note":"bad gateway","evidence":"{\"error\":\"route conflict\",\"params\":\"PRIVATE\"}","sessionId":"PRIVATE"}]`
				}
				if i <= 2 && (!json.Valid([]byte(r.SpecJSON)) || !json.Valid([]byte(r.HistoryJSON))) {
					t.Fatal("invalid fixture")
				}
				check(runs.AppendRun(r))
			}
			check(runs.AppendServiceSpawn(runtimestore.ServiceSpawnRow{Seq: 1, Run: 1, Service: "sampler", Op: "collect", Node: "sample", Status: "spawn-error", FailureEdge: "timeout", Error: "dial timed out", Context: "PRIVATE", Session: "PRIVATE", At: stamp}))
			check(runs.AppendAgentCLISpawn(runtimestore.AgentCLISpawnRow{Seq: 2, Run: 1, Node: "check", Status: "failed", Error: "password=PRIVATE", LoginURL: "PRIVATE", Session: "PRIVATE", At: stamp}))
			for i, e := range []opslog.EventLog{
				{EventID: "linked", Run: 1, Involved: "Workflow/global/build", Note: "invalid route"},
				{EventID: "direct", Involved: plan, Note: "https://PRIVATE"},
				{EventID: "suffix", Run: 3, Involved: "ChangePlan/shop-ui/change-420"},
				{EventID: "hidden", Run: 2, Involved: plan, Note: "PRIVATE"},
			} {
				e.Ts = now.Add(time.Duration(i) * time.Second)
				e.Type = "Finished"
				check(events.AppendEvent(e))
			}
			ctx := sessionchat.References{Allowed: []string{plan}, AllowedRuns: map[int64]bool{1: true, 3: true}}.WithSearchGrants(t.Context())
			call := func(ctx context.Context, op, args string, want ...string) string {
				t.Helper()
				got, err := tools.Run(ctx, op, args)
				if err != nil || !json.Valid([]byte(got)) || strings.Contains(got, "PRIVATE") || utf8.RuneCountInString(got) > sessionchat.ChatToolResultClip {
					t.Fatalf("%s: %s %v", op, got, err)
				}
				for _, w := range want {
					if !strings.Contains(got, w) {
						t.Errorf("%s %s missing %s: %s", op, args, w, got)
					}
				}
				return got
			}
			call(ctx, "run.read", `{"run":1}`, `"node":"check"`, `"launchFailure":true`, "invalid route", "bad gateway", "route conflict", "errorFindings", "verification", "logs")
			call(ctx, "run.read", `{"workflow":"build","limit":1}`, `"run":3`, `"count":1`)
			call(ctx, "log.read", `{"service":"sampler"}`, "dial timed out", "collect", "timeout", `"count":1`)
			call(ctx, "log.read", `{"run":1,"node":"check"}`, "invalid route", "route conflict", `"source":"agent"`)
			for _, key := range []string{"change-42", plan} {
				got := call(ctx, "event.read", fmt.Sprintf(`{"involved":%q}`, key), `"count":2`, `"relatedRuns":[1]`, `"matchedBy":"involved"`, `"matchedBy":"run"`, "linked", "direct")
				if strings.Contains(got, "suffix") || strings.Contains(got, "hidden") {
					t.Fatal(got)
				}
			}
			call(ctx, "event.read", `{"run":1,"type":"Other"}`, `"count":0`, "有可见运行")
			call(ctx, "event.read", `{"involved":"absent"}`, `"count":0`, "无法据此判断")
			call(ctx, "event.read", `{"run":1}`, `"count":1`, "linked")
			for _, op := range []string{"run.read", "event.read", "log.read"} {
				call(ctx, op, `{"run":2}`, `"count":0`)
				if _, err := tools.Run(ctx, op, `{"run":0}`); err == nil {
					t.Fatal("invalid run became an unfiltered query")
				}
			}
			call(t.Context(), "run.read", `{"workflow":"build","limit":1}`, `"run":70`, `"count":1`)
			spec := `{"nodeArtifacts":"[{\"node\":\"build\",\"phase\":\"Developing\",\"role\":\"report\",\"kind\":\"AgentReport\",\"summary\":\"DSH max-tokens\"}]"}`
			check(runs.AppendRun(runtimestore.RunRow{Run: 71, Status: "failed", Phase: "Developing", SpecJSON: spec}))
			call(t.Context(), "run.read", `{"run":71}`, `"limitKind":"output-limit"`, `"failureReason":"DSH max-tokens"`)
			call(t.Context(), "log.read", `{"run":71}`, `"limitKind":"output-limit"`)
			large := strings.Repeat("诊断", 200)
			hist := "[" + strings.Repeat(`{"on":"started","note":"`+large+`"},`, 60) + `{"on":"failed","note":"most recent failure","at":"` + stamp + `"}]`
			check(runs.AppendRun(runtimestore.RunRow{Run: 72, Status: "failed", HistoryJSON: hist}))
			call(t.Context(), "run.read", `{"run":72}`, `"logsTruncated":true`, "most recent failure")
			call(t.Context(), "log.read", `{"run":72,"limit":50}`, `"truncated":true`, "most recent failure")
		})
	}
}

func TestChatEvidenceDesign(t *testing.T) {
	ix := contextidx.New(nil, nil)
	for i := range 50 {
		ix.PutDoc(&contextidx.Doc{Kind: "Agent", Scope: "global", Name: fmt.Sprint(i), Title: "shop ui", Keywords: []string{"shop", "ui"}})
	}
	for _, system := range []string{"shop-ui", "shop-api"} {
		for _, file := range []string{"design", "acceptance", "archive"} {
			ix.UpsertDesignDoc("specs", "systems/"+system+"/docs/"+file+".md", []byte("# Checkout\n\nVerify the cart total."))
		}
	}
	tools := &coredChatTools{index: ix}
	for _, q := range []string{"shop-ui", "SHOP-UI 需求与验收"} {
		got := tools.contextFind(map[string]any{"q": q, "k": float64(2)})
		if !strings.Contains(got, "DesignDoc/specs/systems/shop-ui/docs/design.md") || !strings.Contains(got, "acceptance.md") || !strings.Contains(got, "Verify the cart") || strings.Contains(got, "shop-api") {
			t.Error(got)
		}
	}
	got := tools.contextFindAllowed(context.Background(), map[string]any{"q": "shop-ui"}, map[string]bool{})
	if !strings.Contains(got, `"count":0`) {
		t.Fatal(got)
	}
}
