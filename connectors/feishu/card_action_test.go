package feishu

import (
	"encoding/json"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	"testing"
)

func TestChatBridgeCardAction(t *testing.T) {
	talk := &Talk{NewClient("app", "sample"), "tenant", "ou_bot"}
	var e callback.CardActionTriggerEvent
	if err := json.Unmarshal([]byte(`{"header":{"app_id":"app","tenant_key":"tenant","event_id":"evt","event_type":"card.action.trigger"},"event":{"operator":{"open_id":"ou_member","tenant_key":"tenant"},"action":{"tag":"button","value":{"request":"cb-1234567890abcdef12345678","decision":"approve"}},"host":"im_message","context":{"open_message_id":"om_card","open_chat_id":"oc_chat"}}}`), &e); err != nil {
		t.Fatal(err)
	}
	calls := 0
	h := talk.onCard(func(m Incoming) error {
		calls++
		if m.OpenID != "ou_member" || m.MessageID != "card:evt" || m.Group || m.Text != "/approve cb-1234567890abcdef12345678" {
			t.Fatal(m)
		}
		return nil
	})
	if got, _ := h(t.Context(), &e); got.Toast.Type != "info" || calls != 1 {
		t.Fatal(got)
	}
	e.Event.Action.Value["decision"] = "reject"
	if m, ok := talk.cardDecision(&e); !ok || m.Text != "/reject cb-1234567890abcdef12345678" {
		t.Fatal(m)
	}
	e.Event.Action.Value["decision"] = "approve extra"
	if _, ok := talk.cardDecision(&e); ok {
		t.Fatal("injected command")
	}
	e.Event.Action.Value["decision"] = "approve"
	e.EventV2Base.Header.TenantKey = "other"
	if got, _ := h(t.Context(), &e); got.Toast.Type != "error" || calls != 1 {
		t.Fatal("accepted other tenant")
	}
	e.EventV2Base.Header.TenantKey = "tenant"
	e.Event.Operator = nil
	if _, ok := talk.cardDecision(&e); ok {
		t.Fatal("missing actor")
	}
}
