package sessionchat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStopTurnCancelsCurrentAndClearsQueue(t *testing.T) {
	s := New(t.TempDir(), fakeObjects{content: fmt.Sprintf(providerYAML, "http://unused")}, fakeSecrets{val: "fixture"})
	s.postChatHook = func(ctx context.Context, _ resolvedCfg, payload map[string]any) (string, error) {
		if _, ok := payload["messages"].([]map[string]any); !ok {
			return "标题", nil
		}
		<-ctx.Done()
		return "", ctx.Err()
	}
	mux := http.NewServeMux()
	s.Register(mux)
	sid := createSession(t, s, "{}")["sessionId"].(string)
	path := "/v1/chat/sessions/" + sid + "/messages"
	for _, body := range []string{`{"text":"第一","requestId":"r1"}`, `{"text":"第二","requestId":"r2"}`} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path+"?async=1", strings.NewReader(body)))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("send %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	time.Sleep(20 * time.Millisecond)
	stop := httptest.NewRecorder()
	mux.ServeHTTP(stop, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+sid+"/stop", strings.NewReader("{}")))
	if stop.Code != http.StatusOK || !strings.Contains(stop.Body.String(), `"cancelledQueued":1`) {
		t.Fatalf("stop response: %d %s", stop.Code, stop.Body.String())
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := httptest.NewRecorder()
		mux.ServeHTTP(st, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+sid+"/state", nil))
		if strings.Contains(st.Body.String(), `"running":false`) && strings.Contains(st.Body.String(), `"queueDepth":0`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tr := httptest.NewRecorder()
	mux.ServeHTTP(tr, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+sid, nil))
	var out struct{ Events []Event }
	if err := json.Unmarshal(tr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var interrupted, assistant bool
	for _, ev := range out.Events {
		if ev.Type == "turn/end" && ev.Data["reason"] == "interrupted" {
			interrupted = true
		}
		if ev.Type == "assistant/message" {
			assistant = true
		}
	}
	if !interrupted || assistant {
		t.Fatalf("unexpected events interrupted=%v assistant=%v", interrupted, assistant)
	}
}
