package sessionchat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type systemProbe struct {
	t     *testing.T
	calls int
}

func (p *systemProbe) Supports(name string) bool { return name == "system.read" }
func (p *systemProbe) Run(ctx context.Context, name, args string) (string, error) {
	p.calls++
	if !SearchGrants(ctx)["ServiceDesc/orders/orders"] || name != "system.read" || args != `{"system":"orders"}` {
		p.t.Fatal(name, args)
	}
	return `{"ref":"ServiceDesc/orders/orders","revision":3}`, nil
}
func TestSystemContextBeforeModel(t *testing.T) {
	for text, want := range map[string]string{"system就是orders 默认dev": "orders", "核对 SystemScheme/orders/default": "orders", "系统是orders": "orders", "system=orders system=stock": "", "检查 orders 的系统归属": "orders", "默认就dev": "", "orders 的用量": "", "system=orders@host": "", "system_read(\"orders\")": "orders"} {
		if got := systemHint(text, "orders"); got != want {
			t.Errorf("hint %q = %q want %q", text, got, want)
		}
	}
	s := New(t.TempDir(), fakeObjects{}, nil)
	p := &systemProbe{t: t}
	s.ChatTools = p
	sess := &Session{ID: "sc-known"}
	s.sessions()[sess.ID] = sess
	s.postChatHook = func(_ context.Context, _ resolvedCfg, in map[string]any) (string, error) {
		user := in["messages"].([]map[string]any)[1]["content"].(string)
		raw, _ := json.Marshal(in["tools"])
		if !strings.Contains(user, `"revision":3`) || strings.Contains(string(raw), "deepseek_web_search") {
			t.Fatal("missing lookup or native search exposed")
		}
		return "ok", nil
	}
	route := ModeRoute{Modes: []Mode{{Name: ModeTalk, Enabled: true}}}
	turn := &messageTurn{sess: sess, mode: route, text: "system就是orders 默认dev", decision: &ModeDecision{Mode: ModeTalk}, references: References{Allowed: []string{"ServiceDesc/orders/orders"}}}
	_, err := s.generateReply(t.Context(), turn, resolvedCfg{Model: "deepseek-flash", BaseURL: "https://api.deepseek.com"}, nil, "", nil, 1)
	if err != nil || p.calls != 1 || len(sess.Events) != 2 {
		t.Fatal(err, p.calls, len(sess.Events))
	}
}
