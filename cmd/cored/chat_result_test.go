package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestChatReportRead(t *testing.T) {
	for _, driver := range []string{"memory", "sqlite"} {
		t.Run(driver, func(t *testing.T) {
			runs, err := runtimestore.Open(driver, "")
			if err != nil {
				t.Fatal(err)
			}
			defer runs.Close()
			tools := &coredChatTools{runs: runs}
			body := strings.Repeat("原文🙂", 3100) + " GET /example — routes.go:999 https://example.test/src/routes.go#L999"
			snaps, _ := json.Marshal([]workflow.LLMSnapshot{
				{Node: "task", Kind: "connector-agent", AgentReply: "old attempt"},
				{Node: "task", Kind: "service-session", Prompt: "PRIVATE", User: "PRIVATE", Response: "PRIVATE", AgentReply: body},
				{Node: "judge", Kind: "judge", Response: "PRIVATE"},
			})
			artifacts, _ := json.Marshal([]workflow.NodeArtifact{
				{Node: "inspect", Kind: "NodeResult", Summary: `{"input":"PRIVATE","evidence":{"lines":["a","b"]}}`},
				{Node: "task", Kind: "AgentReport", Role: "report", Summary: "abbreviated"},
				{Node: "task", Kind: "NodeResult", Summary: `{"resumeKey":"PRIVATE","sessionId":"PRIVATE"}`},
			})
			spec, _ := json.Marshal(map[string]string{"llmSnapshots": string(snaps), "nodeArtifacts": string(artifacts)})
			if err := runs.AppendRun(runtimestore.RunRow{Run: 17, Involved: sessionchat.ChatTaskInvolved("own"), SpecJSON: string(spec)}); err != nil {
				t.Fatal(err)
			}
			grants := sessionchat.References{AllowedRuns: map[int64]bool{17: true}}
			ctx := sessionchat.WithChatOrigin(grants.WithSearchGrants(t.Context()), "own")
			const args = `{"run":17,"view":"result"}`
			for _, op := range []string{"run.read", "log.read"} {
				got, err := tools.Run(ctx, op, `{"run":17}`)
				if err != nil || !strings.Contains(got, "readResult") || strings.Contains(got, "PRIVATE") || strings.Contains(got, "routes.go") {
					t.Fatalf("summary: %v %s", err, got)
				}
			}
			got, err := tools.Run(ctx, "log.read", args)
			var page struct {
				Text, Node, Source string
				Total              int
				Complete           bool
			}
			if err != nil || json.Unmarshal([]byte(got), &page) != nil || page.Text != body || page.Source != "agentReply" || !page.Complete || page.Total != utf8.RuneCountInString(body) || strings.Contains(got, "PRIVATE") {
				t.Fatalf("body len=%d err=%v", len(got), err)
			}
			got, err = tools.Run(ctx, "log.read", `{"run":17,"view":"result","node":"inspect"}`)
			if err != nil || json.Unmarshal([]byte(got), &page) != nil || page.Text != `{"lines":["a","b"]}` || page.Source != "nodeResult.evidence" || strings.Contains(got, "PRIVATE") {
				t.Fatalf("node %v %s", err, got)
			}
			for _, arg := range []string{`{"view":"result"}`, `{"view":"raw","run":17}`, `{"run":17,"view":"result","node":"missing"}`, `{"run":17,"offset":10}`, `{"view":"result","run":17,"offset":-1}`, `{"view":"result","run":17,"offset":1.5}`, `{"view":"result","run":17,"offset":98765}`} {
				if _, err := tools.Run(ctx, "log.read", arg); err == nil {
					t.Fatalf("accepted %s", arg)
				}
			}
			denied := sessionchat.References{AllowedRuns: map[int64]bool{}}.WithSearchGrants(ctx)
			if _, err := tools.Run(denied, "log.read", args); err == nil {
				t.Fatal("read without grant")
			}
			other := sessionchat.WithChatOrigin(ctx, "different")
			if _, err := tools.Run(other, "log.read", `{"view":"result","run":17,"session":"own","involved":"Session/cored/own"}`); err == nil {
				t.Fatal("cross-chat")
			}
		})
	}
}

func TestChatReportPages(t *testing.T) {
	text := strings.Repeat("中🙂<\\\"\n", 1800)
	r := workflow.RunRecord{Run: 8, LLMSnapshots: []workflow.LLMSnapshot{{Kind: "connector-agent", Node: "step", Response: text, ResponseTrunc: true}}}
	var full string
	for i := 0; ; i++ {
		pos := utf8.RuneCountInString(full)
		got, err := chatRunResult(r, map[string]any{"offset": float64(pos)})
		var page struct {
			Text                      string
			Offset, NextOffset, Total int
			Complete, SourceTruncated bool
		}
		if err != nil || json.Unmarshal([]byte(got), &page) != nil || utf8.RuneCountInString(got) > sessionchat.ChatReportPageClip || !page.SourceTruncated || page.Complete || page.Offset != pos || page.Total != utf8.RuneCountInString(text) {
			t.Fatalf("invalid page %d: %v", i, err)
		}
		full += page.Text
		if page.NextOffset == 0 {
			if i == 0 || full != text {
				t.Fatal("missing page")
			}
			break
		}
		if page.NextOffset <= pos || page.NextOffset != utf8.RuneCountInString(full) {
			t.Fatal("cursor")
		}
	}
}
func TestChatReportDoesNotSubstituteOldOrPrivateOutput(t *testing.T) {
	for i, s := range []workflow.LLMSnapshot{
		{Kind: "service-session", Response: "PRIVATE transcript"},
		{Kind: "connector-agent", ResponseAbsent: "no-output"},
		{Kind: "connector-agent", AgentReply: "header\nAuthorization: PRIVATE"},
		{Kind: "connector-agent", AgentReply: "https://name:PRIVATE@example.test/path"},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			r := workflow.RunRecord{LLMSnapshots: []workflow.LLMSnapshot{{Kind: "connector-agent", AgentReply: "old"}, s}}
			if reply, err := chatRunResult(r, nil); err == nil || reply != "" {
				t.Fatal("unexpected output")
			}
		})
	}
	r := workflow.RunRecord{LLMSnapshots: []workflow.LLMSnapshot{{Kind: "connector-agent", AgentReply: "old", At: "2025-01-01T01:00:00Z"}}, NodeArtifacts: []workflow.NodeArtifact{{Kind: "AgentReport", Role: "report", Summary: "new", Attempt: "2025-01-01T02:00:00Z"}}}
	reply, err := archivedChatReport(r, "")
	if err != nil || reply.Text != "new" || !reply.SourceTruncated {
		t.Fatal("old attempt or unmarked summary")
	}
}
