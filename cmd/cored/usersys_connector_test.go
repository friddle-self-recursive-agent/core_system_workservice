// usersys_connector_test.go —— connector: 形态实时认证桥回归（stand-user-system#3）：
// binary 声明现读（spec.config 优先顶层 config）、缺席=显式错误不外呼、cli 通道信封
// user/uid/password 下发、authenticated=false=显式失败（fail-closed）、成功=nil error。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

// fakeConnectorOpsRepo ConnectorOps 声明读面假体。
type fakeConnectorOpsRepo struct {
	objs []*repository.Object
}

func (f *fakeConnectorOpsRepo) Get(ctx context.Context, kind, scope, name string) (*repository.Object, error) {
	for _, o := range f.objs {
		if o.Kind == kind && o.Name == name {
			return o, nil
		}
	}
	return nil, errors.New("不在册")
}

func (f *fakeConnectorOpsRepo) List(ctx context.Context, kind, scope string) ([]*repository.Object, error) {
	out := []*repository.Object{}
	for _, o := range f.objs {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out, nil
}

func connectorOpsDoc(binaryYAML string) *repository.Object {
	raw := `apiVersion: core/v1
kind: ConnectorOps
metadata:
  name: connectops-directory-fixture
  scope: stand-user-system
spec:
  ops: [user-auth]
` + binaryYAML + `
`
	return &repository.Object{Kind: "ConnectorOps", Scope: "stand-user-system", Name: "connectops-directory-fixture", Content: []byte(raw)}
}

// stubConnectorBin cli 信封假体：回读入站信封，按模式回 authenticated true/false 或非零退出。
func stubConnectorBin(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "connectops-directory-fixture")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestConnectorAuthBridgeBinaryMissing(t *testing.T) {
	b := newConnectorAuthBridge(&fakeConnectorOpsRepo{}, nil)
	err := b.Auth(context.Background(), "connectops-directory-fixture", "user-auth", "alice", "pw")
	if err == nil || !strings.Contains(err.Error(), "binary 未声明") {
		t.Fatalf("binary 缺席应显式失败: %v", err)
	}
	if newConnectorAuthBridge(nil, nil) != nil {
		t.Fatalf("repo 缺席应装配 nil face（fail-closed）")
	}
}

func TestConnectorAuthBridgeSuccessAndRefuse(t *testing.T) {
	okBin := stubConnectorBin(t, `cat >/dev/null; echo '{"ok":true,"result":{"authenticated":true,"uid":"alice"}}'`)
	b := newConnectorAuthBridge(&fakeConnectorOpsRepo{objs: []*repository.Object{
		connectorOpsDoc("config:\n  binary: " + okBin + "\n"),
	}}, nil)
	if err := b.Auth(context.Background(), "connectops-directory-fixture", "user-auth", "alice", "pw"); err != nil {
		t.Fatalf("authenticated=true 应通过: %v", err)
	}
	// authenticated=false（bind 拒绝）=显式失败 fail-closed
	noBin := stubConnectorBin(t, `cat >/dev/null; echo '{"ok":true,"result":{"authenticated":false,"error":"bind 失败"}}'`)
	b2 := newConnectorAuthBridge(&fakeConnectorOpsRepo{objs: []*repository.Object{
		connectorOpsDoc("config:\n  binary: " + noBin + "\n"),
	}}, nil)
	if err := b2.Auth(context.Background(), "connectops-directory-fixture", "user-auth", "alice", "bad"); err == nil {
		t.Fatalf("authenticated=false 应拒绝（401 形态）")
	}
	// cli 执行失败（ldap-utils 缺席形态）=显式失败，不伪造成功
	deadBin := stubConnectorBin(t, `cat >/dev/null; echo '{"ok":false,"error":"ldap-utils 缺席"}'; exit 1`)
	b3 := newConnectorAuthBridge(&fakeConnectorOpsRepo{objs: []*repository.Object{
		connectorOpsDoc("config:\n  binary: " + deadBin + "\n"),
	}}, nil)
	if err := b3.Auth(context.Background(), "connectops-directory-fixture", "user-auth", "alice", "pw"); err == nil {
		t.Fatalf("cli 执行失败应显式报错")
	}
}

func TestConnectorAuthBridgeSpecConfigPriority(t *testing.T) {
	// spec.config 优先于顶层 config（applyConnectorConfigs 同口径）：顶层指向必败假体、
	// spec 指向放行假体——spec 优先生效即通过。
	good := stubConnectorBin(t, `cat >/dev/null; echo '{"ok":true,"result":{"authenticated":true}}'`)
	b := newConnectorAuthBridge(&fakeConnectorOpsRepo{objs: []*repository.Object{
		connectorOpsDoc("config:\n  binary: " + good + "\n"),
	}}, nil)
	// 顶层 binary 命中（spec 未声明时回落顶层）
	if err := b.Auth(context.Background(), "connectops-directory-fixture", "user-auth", "alice", "pw"); err != nil {
		t.Fatalf("顶层 config.binary 应生效: %v", err)
	}
	bad := stubConnectorBin(t, `exit 1`)
	// spec 声明在场=优先于顶层（顶层换必败假体后仍走 spec 的放行假体）
	specDoc := &repository.Object{Kind: "ConnectorOps", Scope: "stand-user-system", Name: "connectops-directory-fixture",
		Content: []byte("apiVersion: core/v1\nkind: ConnectorOps\nmetadata:\n  name: connectops-directory-fixture\n  scope: stand-user-system\nspec:\n  config:\n    binary: " + good + "\nconfig:\n  binary: " + bad + "\n")}
	bs := newConnectorAuthBridge(&fakeConnectorOpsRepo{objs: []*repository.Object{specDoc}}, nil)
	if err := bs.Auth(context.Background(), "connectops-directory-fixture", "user-auth", "alice", "pw"); err != nil {
		t.Fatalf("spec.config.binary 应优先于顶层: %v", err)
	}
}

func TestConnectorAuthBridgeUnknownConnector(t *testing.T) {
	b := newConnectorAuthBridge(&fakeConnectorOpsRepo{objs: []*repository.Object{
		connectorOpsDoc(""),
	}}, nil)
	err := b.Auth(context.Background(), "connectops-other", "user-auth", "alice", "pw")
	if err == nil || !strings.Contains(err.Error(), "binary 未声明") {
		t.Fatalf("未声明 connector 应显式失败: %v", err)
	}
}

func TestConnectorAuthBridgeHTTP(t *testing.T) {
	t.Setenv("LDAP_TEST_GATEWAY_TOKEN", "gateway-fixture")
	response := `{"ok":true,"result":{"authenticated":true}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/directory/ops/user-auth" ||
			r.Header.Get("Authorization") != "Bearer gateway-fixture" {
			t.Errorf("unexpected gateway request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil ||
			len(payload) != 2 || payload["uid"] != "alice" || payload["password"] != "account-fixture" {
			t.Error("gateway did not receive the raw LDAP parameters")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(response))
	}))
	defer server.Close()
	b := newConnectorAuthBridge(&fakeConnectorOpsRepo{objs: []*repository.Object{
		connectorOpsDoc("config:\n  mode: http\n  baseURL: " + server.URL +
			"/directory/\n  tokenRef: env:LDAP_TEST_GATEWAY_TOKEN\n"),
	}}, nil)
	invoke := func() error {
		return b.Auth(context.Background(), "connectops-directory-fixture", "user-auth", "alice", "account-fixture")
	}
	if err := invoke(); err != nil {
		t.Fatalf("accepted gateway response: %v", err)
	}
	for _, output := range []string{
		`{"ok":true,"result":{"authenticated":false}}`,
		`{"ok":true,"result":{}}`,
		`{"ok":true}`,
		`{"result":{"authenticated":true}}`,
		`{"ok":false,"error":"account-fixture"}`,
	} {
		response = output
		if err := invoke(); err == nil || strings.Contains(err.Error(), "account-fixture") {
			t.Errorf("unexpected auth result for rejected response: %v", err)
		}
	}
}

func TestConnectorAuthBridgeLDAPFailureCodes(t *testing.T) {
	binding := &usersys.DirectoryIdentity{EntryUUID: "710af6b9-4106-4854-b10f-3858a872c331"}
	for _, tc := range []struct{ raw, want string }{
		{`{"authenticated":false,"failure":"invalid_credentials"}`, "invalid_credentials"},
		{`{"authenticated":false,"failure":"sensitive input"}`, "authentication_denied"},
		{`{"authenticated":true,"failure":"identity_mismatch"}`, "identity_mismatch"},
		{`{"authenticated":true}`, "identity_unreadable"},
		{`{"authenticated":true,"entryUUID":"710af6b9-4106-4854-b10f-3858a872c332"}`, "identity_mismatch"},
		{`{"authenticated":true,"entryUUID":"710AF6B9-4106-4854-B10F-3858A872C331"}`, ""},
		{`not JSON`, "invalid_response"},
	} {
		if got := ldapAuthFailure([]byte(tc.raw), nil, binding); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
	if got := ldapAuthFailure(nil, errors.New("sensitive input"), binding); got != "connector_error" {
		t.Fatalf("unbounded failure %q", got)
	}
	if got := ldapAuthFailure([]byte(`{"authenticated":true}`), nil, nil); got != "" {
		t.Fatal(got)
	}
}
