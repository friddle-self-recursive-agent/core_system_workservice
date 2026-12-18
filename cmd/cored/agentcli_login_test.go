package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestAgentCLIBridgeLoginAndResume(t *testing.T) {
	for _, method := range []string{"OAuth", "stdin", "unconfirmed"} {
		t.Run(method, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(`#!/bin/sh
[ "$#" = 2 ] && [ "$1" = login ] || exit 2
if [ "$2" = status ]; then test -s "$CODEX_HOME/auth.json"; exit $?; fi
[ "$2" = --with-api-key ] || exit 3
read -r key
[ "$key" = fixture-value ] || exit 4
echo fixture > "$CODEX_HOME/auth.json"
`), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			home := make(chan string, 2)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" {
					w.WriteHeader(200)
					return
				}
				var req struct{ CodexHome string }
				_ = json.NewDecoder(r.Body).Decode(&req)
				home <- req.CodexHome
				if method == "unconfirmed" {
					req.CodexHome = bin
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": "test-session", "loginRequired": true,
					"loginUrl": "https://auth.openai.com/device", "codexHome": req.CodexHome})
			}))
			defer srv.Close()
			b := newAgentCLIBridge(workflow.NewAgentCLISpawnLog(nil), nil, srv.URL, nil)
			r := newAgentCLIBridgeTestRun(t, b)
			b.runs = r
			r.StartRun(workflow.TriggerRecord{Seq: 1, Type: "GhIssueEvent", DedupKey: "isolated-" + method, ReceivedAt: time.Now(), Route: "workflows/cli-wf", Owner: "core"}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "cli-wf"})
			r.Advance()
			run := r.State().Runs[0]
			b.SpawnAgentCLI(run, workflow.NodeView{Name: "cli-agent", Phase: "Analyzing", Unit: "agent", Provider: workflow.ProviderOpenAICLI})
			var dir string
			select {
			case dir = <-home:
			case <-time.After(3 * time.Second):
				t.Fatal("no host request")
			}
			if dir == "" {
				t.Fatal("no disposable profile")
			}
			defer b.endLogin(run.Run, "cli-agent")
			for limit := time.Now().Add(3 * time.Second); time.Now().Before(limit); {
				run, _ = r.RunOf(run.Run)
				if run.SessionID == "test-session" {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			link, key := b.LoginChallenge(run)
			if link == "" || key != (method != "unconfirmed") {
				t.Fatalf("missing challenge: key=%t", key)
			}
			switch method {
			case "unconfirmed":
				if b.LoginWithKey(context.Background(), run, "fixture-value") == nil {
					t.Fatal("untrusted host profile used")
				}
				return
			case "OAuth":
				if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
				for limit := time.Now().Add(6 * time.Second); time.Now().Before(limit); {
					if url, _ := b.LoginChallenge(run); url == "" {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
			case "stdin":
				if err := b.LoginWithKey(context.Background(), run, "bad"); err == nil {
					t.Fatal("accepted bad login")
				}
				if err := b.LoginWithKey(context.Background(), run, "fixture-value"); err != nil {
					t.Fatal(err)
				}
				if err := b.LoginWithKey(context.Background(), run, "fixture-value"); err == nil {
					t.Fatal("replay accepted")
				}
			}
			if url, key := b.LoginChallenge(run); url != "" || key {
				t.Fatal("stale login action")
			}
			if state, _ := r.RunOf(run.Run); state.Status != workflow.RunSuspended {
				t.Fatal("login completed the task prematurely")
			}
			b.AgentCLISignal(workflow.TriggerRecord{Type: workflow.SignalAgentCLIDone, Involved: "Workflow/global/cli-wf", Level: "info", TargetRun: run.Run}, "test-session")
			if state, _ := r.RunOf(run.Run); state.Status != workflow.RunRunning {
				t.Fatal("not resumed")
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("profile not removed")
			}
		})
	}
}
