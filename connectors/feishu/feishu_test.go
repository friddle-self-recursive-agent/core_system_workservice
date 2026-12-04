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
			"user_list": []map[string]any{{"email": "user@example.com", "user_id": "ou_test"}},
		}})
	})
	mux.HandleFunc("/open-apis/contact/v3/users", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "success", "data": map[string]any{
			"has_more": false,
			"items": []map[string]any{{
				"open_id": "ou_named", "name": "示例用户", "en_name": "Example",
				"email": "", "mobile": "+15550000000",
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

	acc, err := c.ContactResolve(context.Background(), ContactQuery{Email: "user@example.com"})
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

	acc, err := c.ContactResolve(context.Background(), ContactQuery{Name: "示例用户"})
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
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/objects/User/test-user"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": `apiVersion: core/v1
kind: User
metadata: {name: test-user, scope: global, resourceVersion: 1}
spec:
  display: test-user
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
		BindParams{User: "test-user", FeishuAccountID: "ou_bind", FeishuAccountType: "open_id"})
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

// staticSecrets 测试用 SecretStore（secret:feishu/* → 固定值）。
type staticSecrets map[string]string

func (s staticSecrets) Secret(name string) (string, error) {
	if v, ok := s[name]; ok {
		return v, nil
	}
	return "", fmt.Errorf("secret %q 不存在", name)
}

func httpConnector(t *testing.T, baseURL string) *Connector {
	t.Helper()
	c := New(Config{Mode: "http", BaseURL: baseURL,
		AppIDRef: "secret:feishu/app-id", AppSecretRef: "secret:feishu/app-secret", Timeout: 5})
	c.SetSecretStore(staticSecrets{"feishu/app-id": "app", "feishu/app-secret": "secret"})
	return c
}

// 需求②：contact-resolve 回 {userId, openId, accountType}。
func TestContactResolveReturnsAccountType(t *testing.T) {
	srv, _ := fakeFeishu(t)
	c := httpConnector(t, srv.URL)
	out, err := c.Invoke(context.Background(), OpContactResolve, []byte(`{"email":"user@example.com"}`))
	if err != nil {
		t.Fatalf("Invoke contact-resolve: %v", err)
	}
	var acc Account
	if err := json.Unmarshal(out, &acc); err != nil {
		t.Fatalf("回执不可解析: %s", out)
	}
	if acc.OpenID != "ou_test" || acc.AccountType != "open_id" {
		t.Fatalf("回执=%+v，欲 openId=ou_test accountType=open_id", acc)
	}
}

// 需求④：to.type=email 先换 open_id 再发（桩只接受 open_id，未换会失败）。
func TestNotifySendEmailResolvesOpenID(t *testing.T) {
	srv, _ := fakeFeishu(t)
	c := httpConnector(t, srv.URL)
	out, err := c.Invoke(context.Background(), OpNotifySend,
		[]byte(`{"to":{"type":"email","id":"user@example.com"},"text":"hi"}`))
	if err != nil {
		t.Fatalf("Invoke notify-send(email): %v", err)
	}
	var res SendResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("回执不可解析: %s", out)
	}
	if res.MessageID != "om_test" || res.ReceiveIDType != "open_id" || res.ReceiveID != "ou_test" {
		t.Fatalf("回执=%+v，欲 messageId=om_test receiveIdType=open_id receiveId=ou_test", res)
	}
}

// 需求④：显式 feishu_account_id/type 优先（无需通讯录查询）。
func TestNotifySendExplicitAccountID(t *testing.T) {
	srv, _ := fakeFeishu(t)
	c := httpConnector(t, srv.URL)
	out, err := c.Invoke(context.Background(), OpNotifySend,
		[]byte(`{"feishu_account_id":"ou_direct","feishu_account_type":"open_id","text":"hi"}`))
	if err != nil {
		t.Fatalf("Invoke notify-send(explicit): %v", err)
	}
	var res SendResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("回执不可解析: %s", out)
	}
	if res.MessageID != "om_test" || res.ReceiveID != "ou_direct" {
		t.Fatalf("回执=%+v，欲 messageId=om_test receiveId=ou_direct", res)
	}
}

// 需求④：接收方全缺=显式失败（不猜）。
func TestNotifySendNoRecipientFails(t *testing.T) {
	srv, _ := fakeFeishu(t)
	c := httpConnector(t, srv.URL)
	if _, err := c.Invoke(context.Background(), OpNotifySend, []byte(`{"text":"hi"}`)); err == nil ||
		!strings.Contains(err.Error(), "缺接收方") {
		t.Fatalf("欲显式缺接收方错误，得 %v", err)
	}
}

// 验收：凭据错误=显式失败带 errcode（不假装成功）。
func TestTenantTokenWrongCredsExplicitError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 10003, "msg": "invalid app_id"})
	}))
	defer srv.Close()
	c := httpConnector(t, srv.URL)
	_, err := c.Invoke(context.Background(), OpContactResolve, []byte(`{"email":"user@example.com"}`))
	if err == nil || !strings.Contains(err.Error(), "code=10003") {
		t.Fatalf("欲显式 code=10003 错误，得 %v", err)
	}
}

// 需求③：secret 引用缺席=显式失败（不静默降级为明文/空凭据）。
func TestInvokeHTTPMissingSecretFails(t *testing.T) {
	srv, _ := fakeFeishu(t)
	c := New(Config{Mode: "http", BaseURL: srv.URL, Timeout: 5,
		AppIDRef: "secret:feishu/app-id", AppSecretRef: "secret:feishu/app-secret"})
	_, err := c.Invoke(context.Background(), OpContactResolve, []byte(`{"email":"user@example.com"}`))
	if err == nil || !strings.Contains(err.Error(), "无部署侧秘密库") {
		t.Fatalf("欲显式秘密库缺口错误，得 %v", err)
	}
}

// req-approval-bind-user-feishu：http 模式按 User 绑定解析接收方；未绑定显式失败，
// 即使配置了 defaultTo 也不回落（不把「本人没收到」伪装成已送达）。
func TestNotifySendUserBindingHTTP(t *testing.T) {
	srv, _ := fakeFeishu(t)
	c := httpConnector(t, srv.URL)
	cored := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/objects/User/friddle" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"content": "apiVersion: core/v1\nkind: User\nspec:\n  feishuAccountId: ou_friddle\n  feishuAccountType: open_id\n"})
	}))
	defer cored.Close()
	c.cfg.CoredURL = cored.URL
	c.cfg.DefaultTo = "ou_deploy_default"

	out, err := c.Invoke(context.Background(), OpNotifySend, []byte(`{"user":"friddle","text":"hi"}`))
	if err != nil {
		t.Fatalf("Invoke user: %v", err)
	}
	var res SendResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("回执不可解析: %s", out)
	}
	if res.ReceiveID != "ou_friddle" || res.ReceiveIDType != "open_id" {
		t.Fatalf("回执=%+v（期望发到本人 ou_friddle/open_id）", res)
	}

	// 未绑定用户：显式失败，不回落 defaultTo。
	c.cfg.CoredURL = cored.URL
	_, err = c.Invoke(context.Background(), OpNotifySend, []byte(`{"user":"ghost","text":"hi"}`))
	if err == nil || !strings.Contains(err.Error(), "不在册") {
		t.Fatalf("未绑定用户欲显式失败（且不回落 defaultTo），得 %v", err)
	}
}
