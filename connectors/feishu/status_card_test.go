package feishu

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestChatBridgeCardLinksAndPrivacy(t *testing.T) {
	root := "https://console.example.test"
	c := StatusCard{Phase: "waiting", Approval: true, Request: "cb-" + strings.Repeat("a", 24), Session: "sc-cb-" + strings.Repeat("b", 24), Task: "[open](https://untrusted.example) <at id=all>", Applicant: "member", Reason: "review", Expires: 20000}
	for _, bad := range []string{"http://host", "https://user@host", "https://host?a=secret", "https://host/#/test", "javascript:alert(1)"} {
		if ValidateConsoleURL(bad) == nil {
			t.Fatal(bad)
		}
	}
	for _, tc := range []struct {
		phase, path, color string
		run                int64
	}{{"waiting", "session/" + c.Session, "orange", 0}, {"tracking", "run/19", "blue", 19}, {"done", "run/19", "green", 19}, {"stopped", "session/" + c.Session, "red", 0}} {
		c.Phase, c.Approval, c.Run, c.Action, c.Text = tc.phase, tc.phase == "waiting", tc.run, "task", "任务摘要"
		raw, err := c.Render(root)
		if err != nil {
			t.Fatal(err)
		}
		var card struct {
			Config struct {
				Forward bool `json:"enable_forward"`
			}
			Header   struct{ Template string }
			Elements []struct{ Actions []struct{ URL string } }
		}
		if json.Unmarshal([]byte(raw), &card) != nil || card.Header.Template != tc.color || card.Config.Forward || strings.Contains(raw, "lark_md") {
			t.Fatal(raw)
		}
		a := card.Elements[len(card.Elements)-2].Actions
		if len(a) < 1 || !c.Approval && len(a) < 2 {
			t.Fatal("missing links")
		}
		u, err := url.Parse(a[0].URL)
		if err != nil || u.Host != "applink.feishu.cn" || u.Query().Get("url") != root+"/#/"+tc.path || !c.Approval && a[1].URL != root+"/#/"+tc.path {
			t.Fatal(a)
		}
		if strings.Contains(raw, "/approve ") || strings.Contains(raw, `"decision":"approve"`) != c.Approval || strings.Contains(raw, `"decision":"reject"`) != c.Approval {
			t.Fatal(raw)
		}
	}
	c.Session = "sc-cb-../other"
	if _, err := c.Render(root); err == nil {
		t.Fatal("accepted injected link")
	}
}

func TestChatBridgeInteractiveSend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["msg_type"] != "interactive" || body["receive_id"] != "ou_dest" || !json.Valid([]byte(body["content"])) || body["uuid"] != "key" {
			t.Error(body)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_sent"}}`))
	}))
	defer srv.Close()
	talk := &Talk{NewClient("app", "test"), "tenant", ""}
	talk.client.BaseURL = srv.URL
	talk.client.token = "sample"
	talk.client.tokenExp = time.Now().Add(time.Hour)
	if err := talk.SendCard(t.Context(), "ou_dest", "key", "https://example.test", StatusCard{Request: "cb-" + strings.Repeat("a", 24), Text: "你好", Phase: "done"}); err != nil {
		t.Fatal(err)
	}
}
