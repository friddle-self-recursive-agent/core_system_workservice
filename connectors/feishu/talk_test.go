package feishu

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	im "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestChatBridgeTalkFilters(t *testing.T) {
	talk := &Talk{NewClient("app", "test"), "tenant", "ou_bot"}
	raw := `{"header":{"app_id":"app","event_type":"im.message.receive_v1","tenant_key":"tenant"},"event":{"sender":{"sender_type":"user","tenant_key":"tenant","sender_id":{"open_id":"ou_sender"}},"message":{"message_id":"om_1","chat_id":"oc_example","chat_type":"group","message_type":"text","mentions":[{"id":{"open_id":"ou_bot"},"key":"@_user_1"}],"content":"{\"text\":\"@_user_1 hi\"}"}}}`
	var e im.P2MessageReceiveV1
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		t.Fatal(err)
	}
	m, ok := talk.parse(&e)
	if !ok || !m.Group || m.Thread != "om_1" || m.Text != "hi" || m.OpenID != "ou_sender" {
		t.Fatal(m)
	}
	e.Event.Message.Mentions = nil
	if _, ok := talk.parse(&e); ok {
		t.Fatal("unmentioned group message")
	}
	*e.Event.Message.ChatType = "p2p"
	if _, ok := talk.parse(&e); !ok {
		t.Fatal("valid DM discarded")
	}
	*e.Event.Sender.SenderType = "bot"
	if _, ok := talk.parse(&e); ok {
		t.Fatal("bot loop")
	}
	*e.Event.Sender.SenderType = "user"
	e.EventV2Base.Header.TenantKey = "other"
	if _, ok := talk.parse(&e); ok {
		t.Fatal("foreign tenant")
	}
}
func TestChatBridgeTalkSend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["uuid"] != "key" || body["msg_type"] != "text" {
			t.Error(body)
		}
		if r.URL.Path == "/open-apis/im/v1/messages/om_src/reply" {
			if body["receive_id"] != "" {
				t.Error("reply target conflict")
			}
		} else if body["receive_id"] != "ou_dest" || r.URL.Query().Get("receive_id_type") != "open_id" {
			t.Error(body)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_sent"}}`))
	}))
	defer srv.Close()
	talk := &Talk{NewClient("app", "test"), "tenant", ""}
	talk.client.BaseURL = srv.URL
	talk.client.token = "sample"
	talk.client.tokenExp = time.Now().Add(time.Hour)
	for _, p := range [][2]string{{"ou_dest", ""}, {"", "om_src"}} {
		if err := talk.Send(t.Context(), p[0], p[1], "hello", "key"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStreamDiagnosticsOnlyExposeFixedCategories(t *testing.T) {
	for input, want := range map[string]string{"connect failed, err: secret timeout": "connect timeout", "handle message failed, id: private": "dispatch", "untrusted data": "unknown", "receive message failed, err: unexpected EOF": "receive EOF"} {
		if got := streamCategory(input); got != want {
			t.Fatalf("category %q", got)
		}
	}
}
