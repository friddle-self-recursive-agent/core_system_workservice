package sessionchat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestDocumentRevisionKeepsUserTextAndRoutesEveryTurn(t *testing.T) {
	s := New("", &policyObjects{}, fakeSecrets{val: "test"})
	s.Schemes = true
	s.JudgeMode = func(context.Context, []string, string) (ModeDecision, error) {
		t.Fatal("editing must not classify the document")
		return ModeDecision{}, nil
	}
	s.ReferenceReply = func(context.Context, string) string { t.Fatal("must not divert to a catalog lookup"); return "" }
	s.ModeSources = func(_ context.Context, mode Mode) ([]WorkflowSource, error) {
		if mode.Name != ModeDocEdit {
			t.Fatalf("wrong mode: %s", mode.Name)
		}
		return []WorkflowSource{{Ref: "mode", Text: "editing guide"}}, nil
	}
	s.postChatHook = func(_ context.Context, _ resolvedCfg, p map[string]any) (string, error) {
		msg := p["messages"].([]map[string]any)
		if !strings.Contains(msg[0]["content"].(string), "editing guide") || !strings.Contains(msg[0]["content"].(string), "document.edit") || !strings.Contains(msg[1]["content"].(string), "submit example") {
			t.Fatalf("bad prompt: %v", msg)
		}
		return "draft", nil
	}
	id := createSession(t, s, "{}")["sessionId"].(string)
	s.sessions()[id].Title = "editing"
	mux := http.NewServeMux()
	s.Register(mux)
	post := func(text string) int {
		data, _ := json.Marshal(documentRevision{Repo: "design", Path: "systems/example.md", Text: text, Content: "# submit example 提交任务 创建工作流 导入"})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/sessions/"+id+"/document-revisions", strings.NewReader(string(data))))
		return rec.Code
	}
	for _, text := range []string{"换标题", "提交任务，创建工作流"} {
		if code := post(text); code != 200 {
			t.Fatalf("status %d", code)
		}
		session := getSession(t, s, id)
		users := evTexts(session, "user/message")
		if len(users) == 0 || users[len(users)-1] != text {
			t.Fatalf("wrong bubble: %v", users)
		}
		if decision := s.sessions()[id].ModeDecision; decision == nil || decision.Mode != ModeDocEdit || decision.Source != "explicit" {
			t.Fatalf("wrong decision: %+v", decision)
		}
	}
	before := len(s.sessions()[id].Events)
	for _, spec := range []string{"mode: talk\nenable: true\nroute: fixed", "mode: doc-edit\nenable: false", "mode: doc-edit\nenable: true\ncapabilities: {doc-edit: false}"} {
		s.Lister = modeObjects{"global": []*repository.Object{modeObject("mode", spec)}}
		if code := post("再改"); code != 403 || len(s.sessions()[id].Events) != before {
			t.Errorf("%s: status=%d", spec, code)
		}
	}
	// Tool lists no longer gate access: document edit is a unified capability.
	s.Lister = modeObjects{"global": []*repository.Object{modeObject("mode", "mode: doc-edit\nenable: true\ntools: []")}}
	if code := post("再改"); code != 200 || len(s.sessions()[id].Events) == before {
		t.Errorf("tools: [] should not block document edit: status=%d", code)
	}
}

func TestDocumentSessionRestoresOnlyOwnExactEditor(t *testing.T) {
	s := New("", nil, nil)
	mux := http.NewServeMux()
	s.Register(mux)
	legacy := func(id, actor, path string, at int64) {
		sess := &Session{ID: id, Creator: actor, UpdatedAt: at}
		text := "请修改设计文档 docs/" + path + "（当前全文为权威源，全文如下）。修改意图：换标题\n\n```\n# A\n```"
		sess.Events = []Event{{Type: "user/message", Data: map[string]any{"content": []any{map[string]any{"text": text}}}}}
		s.sessions()[id] = sess
	}
	lookup := func(id, sha string) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/chat/document-session?repo=docs&path=a%2Fb.md", nil))
		var found struct{ SessionID, BaseSha string }
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &found) != nil || found.SessionID != id || found.BaseSha != sha {
			t.Fatalf("lookup: %s", rec.Body)
		}
	}
	legacy("other", "someone-else", "a/b.md", 5)
	legacy("similar", "", "a/b.md.md", 4)
	lookup("", "")
	legacy("old", "", "a/b.md", 1)
	lookup("old", "")
	s.sessions()["new"] = &Session{ID: "new", EditorRef: "DesignDoc/docs/a/b.md", EditorBase: "abc", UpdatedAt: 2}
	lookup("new", "abc")
}

func TestDocumentSetOneIntentAndBoundPaths(t *testing.T) {
	s := New("", &policyObjects{}, fakeSecrets{val: "test"})
	s.Schemes = true
	id := createSession(t, s, "{}")["sessionId"].(string)
	s.sessions()[id].Title = "editing"
	mux := http.NewServeMux()
	s.Register(mux)
	s.postChatHook = func(_ context.Context, _ resolvedCfg, p map[string]any) (string, error) {
		msg := p["messages"].([]map[string]any)
		if !strings.Contains(msg[0]["content"].(string), "doc-edits") || strings.Contains(msg[0]["content"].(string), revisionInstructions) ||
			!strings.Contains(msg[1]["content"].(string), "goal.md") || !strings.Contains(msg[1]["content"].(string), "goal base") {
			t.Fatalf("bad prompt: %v", msg)
		}
		return "批量建议", nil
	}
	post := func(path string) int {
		data, _ := json.Marshal(documentRevision{Repo: "design", Path: "design.md", Text: "同步修改", Content: "design base", Related: []relatedDocument{{Path: path, Content: "goal base"}}})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/sessions/"+id+"/document-revisions", strings.NewReader(string(data))))
		return rec.Code
	}
	for _, path := range []string{"design.md", "../goal.md", "a.yml"} {
		if post(path) != 400 {
			t.Fatalf("bad path allowed: %s", path)
		}
	}
	if code := post("goal.md"); code != 200 {
		t.Fatalf("status %d", code)
	}
	users := evTexts(getSession(t, s, id), "user/message")
	if len(users) != 1 || users[0] != "同步修改" {
		t.Fatalf("user: %v", users)
	}
	for _, e := range s.sessions()[id].Events {
		if e.Type == "assistant/message" && e.Data["documentSet"] == true {
			return
		}
	}
	t.Fatal("missing document set marker")
}

func TestNamedDocumentSessionIsolation(t *testing.T) {
	s := New(t.TempDir(), nil, nil)
	mux := http.NewServeMux()
	s.Register(mux)
	body := `{"editor":{"repo":"docs","path":"a/b.md","baseSha":"abc","title":"  后端评审  "}}`
	id := createSession(t, s, body)["sessionId"].(string)
	if sess := s.sessions()[id]; sess.EditorRef != "DesignDoc/docs/a/b.md" || sess.Title != "后端评审" || sess.EditorBase != "abc" || len(sess.Events) != 0 {
		t.Fatal("creation must bind without sending a message")
	}
	for _, bad := range []string{strings.Replace(body, "a/b.md", "../b.md", 1), strings.Replace(body, "后端评审", "", 1), strings.Replace(body, "后端评审", strings.Repeat("甲", 81), 1)} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/sessions", strings.NewReader(bad)))
		if rec.Code != 400 || len(s.sessions()) != 1 {
			t.Fatalf("invalid editor created a session: %d", rec.Code)
		}
	}
	for _, row := range []*Session{
		{ID: "other", Creator: "other", EditorRef: "DesignDoc/docs/a/b.md"},
		{ID: "similar", EditorRef: "DesignDoc/docs/a/b.md.md"},
		{ID: "older", EditorRef: "DesignDoc/docs/a/b.md", UpdatedAt: 1},
	} {
		s.sessions()[row.ID] = row
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/chat/document-session?repo=docs&path=a%2Fb.md", nil))
	var result struct {
		SessionID string
		Items     []editorSessionSummary
	}
	if json.Unmarshal(rec.Body.Bytes(), &result) != nil || len(result.Items) != 2 || result.SessionID != id || result.Items[0].Title != "后端评审" || result.Items[1].ID != "older" {
		t.Fatal(rec.Body.String())
	}
	req := httptest.NewRequest("POST", "/v1/chat/sessions/"+id+"/document-revisions", strings.NewReader(`{"repo":"docs","path":"other.md","text":"test"}`))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 409 || len(s.sessions()[id].Events) != 0 {
		t.Fatalf("wrong document accepted: %d", rec.Code)
	}
}
