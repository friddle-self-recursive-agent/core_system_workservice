package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	im "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/larksuite/oapi-sdk-go/v3/ws"
)

// Talk is a dedicated, authenticated bot stream. No public HTTP route or
// browser session is involved. Each stream belongs to exactly one app/tenant.
type Talk struct {
	client      *Client
	tenant, bot string
}
type Incoming struct {
	MessageID, ChatID, Thread, OpenID, Text string
	Group                                   bool
}

func (c *Connector) OpenTalk(tenant, bot string) (*Talk, error) {
	c.mu.Lock()
	cfg, store := c.cfg, c.store
	c.mu.Unlock()
	if cfg.Mode != "http" || cfg.BaseURL != DefaultBaseURL || strings.TrimSpace(tenant) == "" {
		return nil, errors.New("ChatBridge requires Feishu HTTP mode, official endpoint and tenant key")
	}
	id, e1 := connectors.ResolveSecret(cfg.AppIDRef, store, os.Getenv)
	secret, e2 := connectors.ResolveSecret(cfg.AppSecretRef, store, os.Getenv)
	if e1 != nil || e2 != nil || strings.TrimSpace(id) == "" || strings.TrimSpace(secret) == "" {
		return nil, errors.New("ChatBridge requires the configured Feishu app secrets")
	}
	return &Talk{NewClient(id, secret), tenant, bot}, nil
}
func (t *Talk) AppID() string { return t.client.AppID }

func str(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
func (t *Talk) parse(e *im.P2MessageReceiveV1) (Incoming, bool) {
	var m Incoming
	if e == nil || e.EventV2Base == nil || e.EventV2Base.Header == nil || e.EventV2Base.Header.EventType != "im.message.receive_v1" || e.EventV2Base.Header.AppID != t.AppID() || e.EventV2Base.Header.TenantKey != t.tenant || e.Event == nil {
		return m, false
	}
	s, msg := e.Event.Sender, e.Event.Message
	if s == nil || str(s.SenderType) != "user" || s.SenderId == nil || str(s.TenantKey) != t.tenant || msg == nil || str(msg.MessageType) != "text" {
		return m, false
	}
	m.OpenID, m.ChatID, m.MessageID = str(s.SenderId.OpenId), str(msg.ChatId), str(msg.MessageId)
	if m.OpenID == "" || m.OpenID == t.bot || m.ChatID == "" || m.MessageID == "" {
		return m, false
	}
	var body struct {
		Text string `json:"text"`
	}
	if json.Unmarshal([]byte(str(msg.Content)), &body) != nil {
		return m, false
	}
	switch str(msg.ChatType) {
	case "p2p":
	case "group":
		found := false
		for _, v := range msg.Mentions {
			if v != nil && v.Id != nil && t.bot != "" && str(v.Id.OpenId) == t.bot && str(v.Key) != "" && strings.Contains(body.Text, *v.Key) {
				found = true
				body.Text = strings.ReplaceAll(body.Text, *v.Key, " ")
			}
		}
		if !found {
			return m, false
		}
		m.Group = true
		m.Thread = str(msg.ThreadId)
		if m.Thread == "" {
			m.Thread = str(msg.RootId)
		}
		if m.Thread == "" {
			m.Thread = m.MessageID
		}
	default:
		return m, false
	}
	m.Text = strings.TrimSpace(body.Text)
	return m, m.Text != ""
}

// Never pass SDK payloads, connection URLs or tokens to the process log.
type streamLogger struct{}

func (streamLogger) Debug(context.Context, ...any) {}
func (streamLogger) Info(context.Context, ...any)  {}
func (streamLogger) Warn(context.Context, ...any)  {}
func streamCategory(args ...any) string {
	if len(args) == 0 {
		return "unknown"
	}
	raw, _ := args[0].(string)
	for _, pair := range [][2]string{
		{"connect failed", "connect"}, {"receive message failed", "receive"}, {"handle message failed", "dispatch"},
		{"response message failed", "ack"}, {"unmarshal message failed", "decode"}, {"event handle err", "event"}, {"handle event", "event"}, {"connection is closed", "closed"},
	} {
		if strings.HasPrefix(raw, pair[0]) {
			for _, reason := range []string{"timeout", "connection reset", "EOF", "no such host", "certificate", "connection refused", "handler not found"} {
				if strings.Contains(raw, reason) {
					return pair[1] + " " + reason
				}
			}
			return pair[1]
		}
	}
	return "unknown"
}
func (streamLogger) Error(_ context.Context, args ...any) {
	log.Printf("ChatBridge: Feishu stream error category=%s", streamCategory(args...))
}

func (t *Talk) Listen(ctx context.Context, accept func(Incoming) error) {
	d := dispatcher.NewEventDispatcher("", "").OnP2MessageReceiveV1(func(_ context.Context, e *im.P2MessageReceiveV1) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if m, ok := t.parse(e); ok {
			return accept(m)
		}
		log.Print("ChatBridge: ignored unsupported or unmatched Feishu event")
		return nil
	})
	d.OnP2CardActionTrigger(t.onCard(accept))
	d.Config.Logger = streamLogger{}
	for ctx.Err() == nil {
		client := ws.NewClient(t.AppID(), t.client.AppSecret, ws.WithEventHandler(d), ws.WithLogger(streamLogger{}), ws.WithOnReady(func() { log.Print("ChatBridge: Feishu connected") }),
			ws.WithOnDisconnected(func() { log.Print("ChatBridge: Feishu disconnected") }),
			ws.WithOnReconnected(func() { log.Print("ChatBridge: Feishu reconnected") }))
		end := make(chan struct{})
		go func() { defer close(end); _ = client.Start(ctx) }()
		select {
		case <-ctx.Done():
			client.Close()
			return
		case <-end:
			client.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// Private notifications and thread acknowledgements have independent idempotency keys.
func (t *Talk) Send(ctx context.Context, openID, replyTo, text, key string) error {
	if text == "" {
		return errors.New("missing text")
	}
	content, _ := json.Marshal(map[string]string{"text": text})
	return t.sendContent(ctx, openID, replyTo, "text", string(content), key)
}
func (t *Talk) sendContent(ctx context.Context, openID, replyTo, kind, content, key string) error {
	if (openID == "") == (replyTo == "") || content == "" || key == "" {
		return errors.New("invalid ChatBridge destination")
	}

	body := map[string]string{"msg_type": kind, "content": content, "uuid": key}
	path := "/open-apis/im/v1/messages?receive_id_type=open_id"
	if replyTo != "" {
		if strings.ContainsAny(replyTo, "/\\.?#%") {
			return errors.New("invalid reply target")
		}
		path = "/open-apis/im/v1/messages/" + replyTo + "/reply"
	} else {
		body["receive_id"] = openID
	}
	var out struct {
		Code int
		Data struct {
			ID string `json:"message_id"`
		}
	}
	if err := t.client.doJSON(ctx, http.MethodPost, path, body, &out, true); err != nil {
		return errors.New("Feishu message request failed")
	}
	if out.Code != 0 || out.Data.ID == "" {
		return fmt.Errorf("Feishu message not acknowledged (code %d)", out.Code)
	}
	return nil
}

// OpenTalkFiles isolates the bot from credentials of other connectors in the process.
func OpenTalkFiles(dir, tenant, bot string) (*Talk, error) {
	id, e1 := os.ReadFile(filepath.Join(dir, "app-id"))
	secret, e2 := os.ReadFile(filepath.Join(dir, "app-secret"))
	a, b := strings.TrimSpace(string(id)), strings.TrimSpace(string(secret))
	if e1 != nil || e2 != nil || a == "" || b == "" || tenant == "" {
		return nil, errors.New("ChatBridge requires mounted Feishu credentials and tenant")
	}
	return &Talk{NewClient(a, b), tenant, bot}, nil
}

// Directory resolves only explicitly enrolled addresses in this application's namespace.
func (t *Talk) Directory(ctx context.Context, emails []string) (map[string]string, error) {
	ids := map[string]string{}
	if len(emails) == 0 {
		return ids, nil
	}
	var out struct {
		Code int `json:"code"`
		Data struct {
			Users []struct {
				Email string `json:"email"`
				ID    string `json:"user_id"`
			} `json:"user_list"`
		} `json:"data"`
	}
	err := t.client.doJSON(ctx, http.MethodPost, "/open-apis/contact/v3/users/batch_get_id?user_id_type=open_id&include_resigned=false", map[string][]string{"emails": emails}, &out, true)
	if err != nil || out.Code != 0 {
		return nil, errors.New("ChatBridge directory lookup failed")
	}
	allowed := map[string]bool{}
	for _, addr := range emails {
		allowed[addr] = true
	}
	seen := map[string]bool{}
	for _, u := range out.Data.Users {
		addr := strings.ToLower(strings.TrimSpace(u.Email))
		if u.ID == "" {
			continue
		}
		if !allowed[addr] || ids[addr] != "" || seen[u.ID] || !strings.HasPrefix(u.ID, "ou_") {
			return nil, errors.New("ambiguous directory binding")
		}
		ids[addr] = u.ID
		seen[u.ID] = true
	}
	return ids, nil
}
