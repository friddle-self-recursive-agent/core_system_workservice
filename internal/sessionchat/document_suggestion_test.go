package sessionchat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type suggestionTaskRecorder struct {
	published bool
}

func (r *suggestionTaskRecorder) PublishChatTask(string, string) (string, bool) {
	r.published = true
	return "unexpected-event", true
}

func TestDocumentSuggestionTreatsTaskAndWorkflowTextAsContent(t *testing.T) {
	svc, _ := objTestSvc(t, &fakeApplier{})
	content := strings.Replace(providerYAML, "%s", "https://model.example.invalid/v1", 1)
	svc.Objects = fakeObjects{content: content}
	svc.postChatHook = func(context.Context, resolvedCfg, map[string]any) (string, error) {
		return "文档建议全文", nil
	}
	tasks := &suggestionTaskRecorder{}
	svc.AttachChatTaskPublisher(tasks)
	mux := http.NewServeMux()
	svc.Register(mux)
	id := createSession(t, svc, "{}")["sessionId"].(string)

	for _, text := range []string{"创建一个工作流专门处理告警", "提交任务，修复这个问题"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+id+"/document-suggestions",
			strings.NewReader(`{"text":"`+text+`"}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("suggestion failed for %q: %d %s", text, rec.Code, rec.Body.String())
		}
	}
	session := getSession(t, svc, id)
	if tasks.published || session["draft"] != nil {
		t.Fatalf("suggestion caused a dispatch or a draft")
	}
	if replies := evTexts(session, "assistant/message"); len(replies) != 2 || replies[0] != "文档建议全文" {
		t.Fatalf("unexpected suggestion transcript: %q", replies)
	}
}

func TestDocumentSuggestionFollowsActiveModes(t *testing.T) {
	route := ModeRoute{Fixed: ModeChat, Modes: defaultModes()}
	if !route.allowsDocumentSuggestion() {
		t.Fatal("normal chat should allow text-only document suggestions")
	}
	disabled := ModeRoute{Modes: []Mode{{Name: ModeChat, Enabled: false}}}
	if disabled.allowsDocumentSuggestion() {
		t.Fatal("disabled modes must reject document suggestions")
	}
}
