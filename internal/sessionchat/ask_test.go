package sessionchat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInteractiveChatWaitsAndResumes(t *testing.T) {
	count := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []json.RawMessage
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		} else {
			names := map[string]bool{}
			for _, raw := range req.Tools {
				var tool struct{ Function struct{ Name string } }
				if json.Unmarshal(raw, &tool) == nil {
					names[tool.Function.Name] = true
				}
			}
			if !names["ask_user_question"] || !names["switch_chat_mode"] {
				t.Errorf("missing ask or switch tool: %v", names)
			}
		}
		count++
		last := req.Messages[len(req.Messages)-1].Content
		if !strings.Contains(last, "选择环境") || count >= 2 && !strings.Contains(last, "预发") {
			t.Errorf("missing context: %q", last)
		}
		if count == 3 {
			fmt.Fprint(w, `{"choices":[{"message":{"content":"完成"}}]}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"tool_calls":[{"id":"same","function":{"name":"ask_user_question","arguments":"{\"questions\":[{\"question\":\"哪个环境？\",\"options\":[{\"label\":\"预发\"}]}]}"}}]}}]}`)
	}))
	defer model.Close()
	dir := t.TempDir()
	start := func() (*Service, *http.ServeMux) {
		svc := New(dir, fakeObjects{content: fmt.Sprintf(providerYAML, model.URL)}, fakeSecrets{val: "test"})
		mux := http.NewServeMux()
		svc.Register(mux)
		return svc, mux
	}
	svc, mux := start()
	svc.sessions()["s1"] = &Session{ID: "s1", Scope: "global", Title: "ask"}
	post := func(path, body string, want int) string {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/sessions/s1/"+path, strings.NewReader(body)))
		if rec.Code != want {
			t.Fatalf("%s: %d, %s", path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	post("messages", `{"text":"选择环境"}`, 200)
	if !waitingForAnswer(svc.sessions()["s1"]) {
		t.Fatal("missing wait")
	}
	svc, mux = start()
	post("messages", `{"text":"绕过等待"}`, 409)
	session := svc.sessions()["s1"]
	answer := func(value string, code int) string {
		id := session.Events[len(session.Events)-1].Data["callId"]
		return post("answers", fmt.Sprintf(`{"callId":%q,"answers":[{"id":"q1",%s}]}`, id, value), code)
	}
	first := session.Events[len(session.Events)-1].Data["callId"]
	answer(`"selected":["无效"]`, 400)
	answer(`"custom":"  "`, 400)
	answer(`"selected":["预发"]`, 200)
	post("answers", fmt.Sprintf(`{"callId":%q,"answers":[{"id":"q1","custom":"重复"}]}`, first), 404)
	if !waitingForAnswer(session) {
		t.Fatal("follow-up closed early")
	}
	if !strings.Contains(answer(`"custom":"只验证"`, 200), "完成") || waitingForAnswer(session) || count != 3 {
		t.Fatal("did not resume exactly once")
	}
}
