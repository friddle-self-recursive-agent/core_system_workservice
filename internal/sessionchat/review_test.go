package sessionchat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReviewUsesStoredTranscriptAndCachesSameRevision(t *testing.T) {
	s := New(t.TempDir(), fakeObjects{content: strings.Replace(providerYAML, "%s", "https://example.test", 1)}, fakeSecrets{val: "fixture"})
	sess := &Session{ID: "review-session"}
	s.appendEvent(sess, "user/message", map[string]any{"request": "Add a document"})
	s.appendEvent(sess, "assistant/message", map[string]any{"response": "I will add it later"})
	s.sessions()[sess.ID] = sess

	calls := 0
	s.postChatHook = func(_ context.Context, _ resolvedCfg, payload map[string]any) (string, error) {
		calls++
		messages := payload["messages"].([]map[string]string)
		if len(messages) != 2 || !strings.Contains(messages[1]["content"], "Add a document") {
			t.Fatalf("missing stored transcript: %+v", messages)
		}
		return `{"items":[{"requirement":"Add a document","status":"gap","evidence":"seq 2 only promises the change"}]}`, nil
	}
	mux := http.NewServeMux()
	s.Register(mux)
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/review-session/review", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"throughSeq":2`) ||
			!strings.Contains(rec.Body.String(), `"status":"gap"`) {
			t.Fatalf("review = %d %s", rec.Code, rec.Body)
		}
	}
	if calls != 1 {
		t.Fatalf("model called %d times for an unchanged transcript", calls)
	}
	reopened := New(s.Dir, nil, nil)
	if got := reopened.sessions()[sess.ID]; got == nil || got.Review == nil || got.Review.Items[0].Status != "gap" {
		t.Fatalf("review missing after reload: %+v", got)
	}
}

func TestReviewBenchmarkUsesRulesAndBlindsDSHLabels(t *testing.T) {
	s := New(t.TempDir(), fakeObjects{content: strings.Replace(providerYAML, "%s", "https://example.test", 1)}, fakeSecrets{val: "fixture"})
	sess := &Session{ID: "bench"}
	s.appendEvent(sess, "user/message", map[string]any{"request": "Add two documents"})
	s.appendEvent(sess, "assistant/message", map[string]any{"response": "Added the first"})
	sess.Review = &SessionReview{ThroughSeq: 2, Items: []ReviewItem{{Requirement: "doc A"}, {Requirement: "doc B"}}}
	s.sessions()[sess.ID] = sess
	calls := 0
	s.postChatHook = func(_ context.Context, _ resolvedCfg, payload map[string]any) (string, error) {
		calls++
		msg := payload["messages"].([]map[string]any)
		if !strings.Contains(msg[1]["content"].(string), "doc A") || strings.Contains(msg[1]["content"].(string), "expected") ||
			!strings.Contains(msg[0]["content"].(string), s.sessionRules(context.Background(), "").prompt) {
			t.Fatal("unblinded baseline or missing scoped rules")
		}
		if calls == 1 {
			return `["met"]`, nil
		}
		return `["met","gap"]`, nil
	}
	mux := http.NewServeMux()
	s.Register(mux)
	post := func(body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/v1/chat/sessions/bench/review/benchmark", strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	post(`{"throughSeq":2,"expected":["invalid"]}`, 400)
	post(`{"throughSeq":1,"expected":["met","met"]}`, 409)
	post(`{"throughSeq":2,"expected":["met"]}`, 409)
	const body = `{"throughSeq":2,"expected":["met","unverified"]}`
	post(body, 502)
	if len(sess.Review.Benchmarks) > 0 {
		t.Fatal("partial replay scored")
	}
	post(body, 200)
	again := New(s.Dir, nil, nil).sessions()[sess.ID]
	if len(again.Review.Benchmarks) != 1 || len(again.Events) != 2 {
		t.Fatal("benchmark lost or transcript changed")
	}
	result := again.Review.Benchmarks[0]
	if result.Met != 1 || result.Matched != 1 || len(result.RulesHash) != 64 || calls != 2 {
		t.Fatalf("%+v calls=%d", result, calls)
	}
}
