package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeFeishu 最小飞书 OpenAPI 桩（token + batch_get_id + 目录 + 发消息）。
func fakeFeishu(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var tokenCalls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&tokenCalls, 1)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok",
			"tenant_access_token": "t-test", "expire": 7200})
	})
	mux.HandleFunc("/open-apis/contact/v3/users/batch_get_id", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "success", "data": map[string]any{
			"user_list": []map[string]any{{"email": "friddle@qq.com", "user_id": "ou_test"}},
		}})
	})
	mux.HandleFunc("/open-apis/contact/v3/users", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "success", "data": map[string]any{
			"has_more": false,
			"items": []map[string]any{{
				"open_id": "ou_named", "name": "廖远东", "en_name": "Friddle",
				"email": "", "mobile": "+8618874767522",
			}},
		}})
	})
	mux.HandleFunc("/open-apis/im/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("receive_id_type"); got != "open_id" {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 230001, "msg": "invalid receive_id_type"})
			return
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 99991663, "msg": "invalid token"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "success",
			"data": map[string]any{"message_id": "om_test"}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &tokenCalls
}

func TestClientTokenCacheAndContactResolve(t *testing.T) {
	srv, calls := fakeFeishu(t)
	c := NewClient("app", "secret")
	c.BaseURL = srv.URL

	acc, err := c.ContactResolve(context.Background(), ContactQuery{Email: "friddle@qq.com"})
	if err != nil {
		t.Fatalf("ContactResolve: %v", err)
	}
	if acc.OpenID != "ou_test" {
		t.Fatalf("open_id=%q，欲 ou_test", acc.OpenID)
	}
	if _, err := c.SendText(context.Background(), Target{Type: "open_id", ID: "ou_test"}, "hi"); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	if got := atomic.LoadInt32(calls); got != 1 {
		t.Fatalf("token 调用次数=%d，欲 1（缓存失效）", got)
	}
}

func TestClientDirectoryFallbackByName(t *testing.T) {
	srv, _ := fakeFeishu(t)
	c := NewClient("app", "secret")
	c.BaseURL = srv.URL

	acc, err := c.ContactResolve(context.Background(), ContactQuery{Name: "廖远东"})
	if err != nil {
		t.Fatalf("ContactResolve(name): %v", err)
	}
	if acc.OpenID != "ou_named" {
		t.Fatalf("open_id=%q，欲 ou_named", acc.OpenID)
	}
	if _, err := c.ContactResolve(context.Background(), ContactQuery{Name: "不存在"}); err == nil {
		t.Fatal("未命中应显式错误（不猜）")
	}
}

func TestSendTextExplicitAPIError(t *testing.T) {
	srv, _ := fakeFeishu(t)
	c := NewClient("app", "secret")
	c.BaseURL = srv.URL
	_, err := c.SendText(context.Background(), Target{Type: "chat_id", ID: "oc_x"}, "hi")
	if err == nil || !strings.Contains(err.Error(), "invalid receive_id_type") {
		t.Fatalf("欲显式 API 错误，得 %v", err)
	}
}

func TestBindUserWritesViaApply(t *testing.T) {
	var applied string
	var gotRV int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/objects/User/friddle"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": `apiVersion: core/v1
kind: User
metadata: {name: friddle, scope: global, resourceVersion: 1}
spec:
  display: friddle
  roles: [role/global/admin]
`, "resourceVersion": 1})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apply":
			var req struct {
				Content         string `json:"content"`
				ResourceVersion int64  `json:"resourceVersion"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			applied, gotRV = req.Content, req.ResourceVersion
			_ = json.NewEncoder(w).Encode(map[string]any{"rv": 2, "action": "ok"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	out, err := BindUser(context.Background(), NewClient("a", "b"), Config{CoredURL: srv.URL, SubjectUser: "t", SubjectRoles: []string{"role/global/admin"}},
		BindParams{User: "friddle", FeishuAccountID: "ou_bind", FeishuAccountType: "open_id"})
	if err != nil {
		t.Fatalf("BindUser: %v", err)
	}
	if gotRV != 1 {
		t.Fatalf("apply rv=%d，欲 1（乐观锁）", gotRV)
	}
	if !strings.Contains(applied, "feishuAccountId: ou_bind") || !strings.Contains(applied, "feishuAccountType: open_id") {
		t.Fatalf("apply 内容缺绑定字段:\n%s", applied)
	}
	var res BindResult
	if err := json.Unmarshal(out, &res); err != nil || res.ResourceVersion != 2 {
		t.Fatalf("回执=%s err=%v", out, err)
	}
}

func TestConnectorCLIModeDelegates(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "lark-cli")
	script := "#!/bin/sh\ncat >/dev/null\nprintf '%s' '{\"ok\":true,\"result\":{\"delegated\":true}}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	c := New(Config{})
	if err := c.ApplyConfig([]byte(fmt.Sprintf(`{"mode":"cli","binary":%q}`, bin))); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	out, err := c.Invoke(context.Background(), OpNotifySend, []byte(`{"text":"hi"}`))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !strings.Contains(string(out), "delegated") {
		t.Fatalf("out=%s", out)
	}
	if got := c.ConfigSnapshot()["mode"]; got != "cli" {
		t.Fatalf("snapshot mode=%v", got)
	}
}
