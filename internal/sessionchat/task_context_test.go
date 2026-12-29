package sessionchat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
)

type taskCapture struct {
	suggestionTaskRecorder
	got string
}

func (p *taskCapture) SubmitChatTask(_ context.Context, session, text string) (TaskReceipt, error) {
	p.got = text
	return TaskReceipt{Run: 42, Workflow: "development", EventID: "fixture-event"}, nil
}
func TestSubmitVersionedDiscussion(t *testing.T) {
	svc := New("", nil, nil)
	svc.Schemes = true
	pub := &taskCapture{}
	svc.AttachChatTaskPublisher(pub)
	mux := http.NewServeMux()
	svc.Register(mux)
	id := createSession(t, svc, "{}")["sessionId"].(string)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+id+"/messages", strings.NewReader(`{"text":"提交任务 按上面方案修改并实测"}`))
	req.SetPathValue("id", id)
	s := svc.sessionForRequest(req)
	if s == nil {
		t.Fatal("missing session")
	}
	s.Scope = "shop"
	svc.SubmitChange = func(r *http.Request, q ChangeRequest) (TaskReceipt, error) {
		if q.System != "shop" {
			t.Fatal(q.System)
		}
		return pub.SubmitChatTask(r.Context(), q.Session, q.Text)
	}
	policy, err := sessionpolicy.Resolve(t.Context(), nil, "global", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	say := func(kind, body string) {
		svc.appendEvent(s, kind, map[string]any{"content": []map[string]any{{"type": "text", "text": body}}})
	}
	say("user/message", "缓存有误自动更新，设计文档有误提出草稿，当前只讨论")
	say("assistant/message", "已记录缓存修复与设计提案两条处理规则")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"run":42`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	history := recentHistory(s.Events, policy.Memory, svc.now())
	if !strings.Contains(pub.got, "草稿") || !strings.Contains(pub.got, "throughSeq") || !strings.Contains(pub.got, sessionpolicy.DefaultSession) || !strings.Contains(history, "fixture-event") || s.Events[len(s.Events)-1].Data["taskVersion"] != taskVersion(pub.got) {
		t.Fatal(pub.got, history)
	}
	if _, err := taskRequest(&messageTurn{sess: s, text: "按上面继续", policy: &policy}, svc.now()); err == nil {
		t.Fatal("reused previous task")
	}
	rememberDecision(s, "约束：保持兼容", svc.now())
	if len(activeDecisions(s, 1, svc.now())) != 1 {
		t.Fatal("lost constraint")
	}
	rememberDecision(s, "开始新任务", svc.now())
	if len(s.Decisions) != 0 {
		t.Fatal("previous task decisions leaked")
	}
}

type bugCapture struct{ called bool }

func (m *bugCapture) PublishBugReport(id, text string) (string, bool) {
	m.called = true
	return "fixture-only", true
}
func TestNegatedBugRoute(t *testing.T) {
	svc := New("", nil, nil)
	svc.Schemes = true
	pub := &bugCapture{}
	svc.AttachBugReportPublisher(pub)
	mux := http.NewServeMux()
	svc.Register(mux)
	id := createSession(t, svc, "{}")["sessionId"].(string)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+id+"/messages", strings.NewReader(`{"text":"先不要提交 bug，只分析原因"}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if pub.called || IsTaskSubmission("不要提交任务，只分析") || IsBugReportSubmission("不要提交 bug") {
		t.Fatal("unexpected submission")
	}
}
