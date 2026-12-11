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
