package feishu

import (
	"context"
	"log"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

// The callback transports a decision only. The durable queue checks the
// original approver and their current permissions again before dispatch.
func (t *Talk) cardDecision(e *callback.CardActionTriggerEvent) (Incoming, bool) {
	var none Incoming
	if e == nil || e.EventV2Base == nil || e.EventV2Base.Header == nil || e.EventV2Base.Header.AppID != t.AppID() || e.EventV2Base.Header.TenantKey != t.tenant || e.EventV2Base.Header.EventType != "card.action.trigger" || e.EventV2Base.Header.EventID == "" {
		return none, false
	}
	v := e.Event
	if v == nil || v.Operator == nil || !strings.HasPrefix(v.Operator.OpenID, "ou_") || v.Operator.OpenID == t.bot || v.Operator.TenantKey != nil && *v.Operator.TenantKey != t.tenant || v.Host != "im_message" || v.Context == nil || v.Context.OpenMessageID == "" || v.Context.OpenChatID == "" || v.Action == nil || v.Action.Tag != "button" || len(v.Action.Value) != 2 {
		return none, false
	}
	req, _ := v.Action.Value[schemelib.ChatBridgeDecisionFieldRequest].(string)
	choice, _ := v.Action.Value[schemelib.ChatBridgeDecisionFieldDecision].(string)
	if !bridgeRequestID.MatchString(req) || (choice != "approve" && choice != "reject") {
		return none, false
	}
	return Incoming{MessageID: "card:" + e.EventV2Base.Header.EventID, ChatID: v.Context.OpenChatID, OpenID: v.Operator.OpenID, Text: "/" + choice + " " + req}, true
}
func (t *Talk) onCard(accept func(Incoming) error) func(context.Context, *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
	return func(ctx context.Context, e *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
		reply := func(kind, text string) (*callback.CardActionTriggerResponse, error) {
			return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: kind, Content: text}}, nil
		}
		m, ok := t.cardDecision(e)
		if !ok {
			return reply("error", "无法验证这张审批卡，请核对账号和申请。")
		}
		if ctx.Err() != nil || accept(m) != nil {
			return reply("error", "未能记录操作，请稍后重试。")
		}
		log.Print("ChatBridge: Feishu decision queued")
		return reply("info", "已收到操作，核验后将在私聊中反馈。")
	}
}
