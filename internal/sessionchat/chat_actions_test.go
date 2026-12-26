package sessionchat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type actionTaskPublisher struct {
	text string
}

func (*actionTaskPublisher) PublishChatTask(string, string) (string, bool) {
	return "evt-publish", true
}
func (p *actionTaskPublisher) SubmitModeTask(_ context.Context, _ string, text string, allowed []string) (TaskReceipt, error) {
	p.text = text
	if len(allowed) == 0 || allowed[0] != SimpleTaskWorkflow {
		return TaskReceipt{}, context.Canceled
	}
	return TaskReceipt{EventID: "evt-1", Workflow: "simple-task", Run: 9}, nil
}

func TestChatActionToolsCreateCardsAndReceipts(t *testing.T) {
	s := New(t.TempDir(), fakeObjects{content: "<unused>"}, nil)
	tasks := &actionTaskPublisher{}
	s.ChatTasks = tasks
	runs := &intentRuns{}
	s.ChatWorkflows = runs
	sess := &Session{ID: "sc-actions", Title: "actions"}
	s.sessions()[sess.ID] = sess

	call := func(name, args string) string {
		return s.runChatAction(context.Background(), sess, 1, chatToolCallRequest{ID: name, Name: name, WireName: strings.ReplaceAll(name, ".", "_"), Arguments: args}, "test-model")
	}
	out := call(ToolPresentCard, `{"cards":[{"kind":"doc","ref":"DesignDoc/demo/docs/design.md","title":"设计"},{"kind":"run","workflow":"simple-task","run":9,"title":"运行"}]}`)
	if !strings.Contains(out, `"count":2`) {
		t.Fatalf("cards not recorded: %s", out)
	}
	out = call(ToolTaskSubmit, `{"text":"修复一个长时间任务"}`)
	if !strings.Contains(out, `"run":9`) || tasks.text != "修复一个长时间任务" {
		t.Fatalf("task receipt: %s (%q)", out, tasks.text)
	}
	out = call(ToolWorkflowRun, `{"workflow":"release-check","request":"参数 A=1"}`)
	if !strings.Contains(out, `"run":53`) || runs.calls != 1 {
		t.Fatalf("workflow run receipt: %s", out)
	}
	var cards int
	var taskEvent, workflowEvent int
	for _, ev := range sess.Events {
		switch ev.Type {
		case "assistant/object":
			if list, ok := ev.Data["cards"].([]map[string]any); ok && len(list) == 2 {
				cards++
			}
		case "assistant/task":
			if raw, _ := json.Marshal(ev.Data); strings.Contains(string(raw), `"run":9`) {
				taskEvent++
			}
		case "assistant/workflow":
			if ev.Data["workflow"] == "release-check" {
				workflowEvent++
			}
		}
	}
	if cards != 1 || taskEvent != 1 || workflowEvent != 1 {
		t.Fatalf("missing receipt events cards=%d task=%d workflow=%d", cards, taskEvent, workflowEvent)
	}
}

func TestSanitizeCardsRejectsUnknownKinds(t *testing.T) {
	cards := sanitizeCards([]any{map[string]any{"kind": "evil", "title": "x"}, map[string]any{"kind": "service", "title": "svc"}})
	if len(cards) != 1 || cards[0]["kind"] != "service" {
		t.Fatalf("unexpected cards: %+v", cards)
	}
}
