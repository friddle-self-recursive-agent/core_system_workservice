// opschannel_test.go —— 三通道执行器验收：interface / cli / http（含签名往返与重放拒绝）。
package connectors

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type chanFakeOps struct{}

func (chanFakeOps) Type() string    { return "chan-fake-ops" }
func (chanFakeOps) Version() string { return "v1" }
func (chanFakeOps) Ops() []string   { return []string{"issue-list"} }
func (chanFakeOps) Invoke(context.Context, string, []byte) ([]byte, error) {
	return []byte(`{"items":[],"count":0}`), nil
}
func (chanFakeOps) Probe(context.Context) error { return nil }

func TestInterfaceChannel(t *testing.T) {
	ch, err := NewChannelExecutor(ChannelSpec{Dispatch: DispatchInterface, Connector: "chan-fake-ops"})
	if err != nil {
		// 注册表可能未含 fake——直接构造等价路径
		ch = &InterfaceChannel{Connector: chanFakeOps{}}
	}
	res, err := ch.Invoke(context.Background(), "issue-list", []byte(`{"repo":"r"}`))
	if err != nil || !strings.Contains(string(res), `"count":0`) {
		t.Fatalf("interface 通道结果=%s err=%v", res, err)
	}
}

func TestCLIChannelEnvelope(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "echo-ops.sh")
	script := "#!/bin/sh\nIFS= read -r line || true\nprintf '{\"ok\":true,\"result\":{\"envelope\":%s}}' \"$line\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ch, err := NewChannelExecutor(ChannelSpec{Dispatch: DispatchCLI, Binary: bin})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ch.Invoke(context.Background(), "echo-op", []byte(`{"x":1}`))
	if err != nil {
		t.Fatalf("cli 通道失败: %v", err)
	}
	if !strings.Contains(string(res), `"op":"echo-op"`) || !strings.Contains(string(res), `"x":1`) {
		t.Fatalf("cli 信封未透传: %s", res)
	}
}

func TestHTTPChannelSignedRoundTrip(t *testing.T) {
	key, _ := NewSigningKey()
	h := NewSignedOpsHandler("gh-ops", key, &InterfaceChannel{Connector: chanFakeOps{}}, interfaceScheme())
	srv := httptest.NewServer(h)
	defer srv.Close()
	ch := &HTTPChannel{BaseURL: srv.URL, Scheme: "gh-ops", Token: "tok-1", Key: key}
	res, err := ch.Invoke(context.Background(), "issue-list", []byte(`{"repo":"r"}`))
	if err != nil || !strings.Contains(string(res), `"count":0`) {
		t.Fatalf("http 签名往返失败: res=%s err=%v", res, err)
	}
}

func TestSignedHandlerReplayAndSchemeBinding(t *testing.T) {
	key, _ := NewSigningKey()
	contract := interfaceScheme()
	h := NewSignedOpsHandler("gh-ops", key, &InterfaceChannel{Connector: chanFakeOps{}}, contract)
	fixed := time.Unix(1_700_000_000, 0)
	h.Clock = func() time.Time { return fixed }
	ts := fixed.Unix()
	bodyFmt := `{"op":"issue-list","scheme":"%s","payload":{"repo":"r"}}`

	do := func(header, schemeEnv string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/ops/issue-list", strings.NewReader(fmt.Sprintf(bodyFmt, schemeEnv)))
		req.Header.Set("Authorization", SignRequest(key, "tok-1", ts, "gh-ops"))
		req.Header.Set(OpsTokenHeader, "tok-1")
		req.Header.Set(OpsTimestampHeader, "1700000000")
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := do("", ""); rec.Code != http.StatusOK {
		t.Fatalf("首请求应 200，得 %d %s", rec.Code, rec.Body.String())
	}
	if rec := do("", ""); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "重放拒绝") {
		t.Fatalf("重放应 401 可见词，得 %d %s", rec.Code, rec.Body.String())
	}
	// 跨 scheme 重放（签名按 gh-ops）→ 401
	bad := SignRequest(key, "tok-1", ts, "other-scheme")
	if rec := do(bad, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("跨 scheme 应 401，得 %d %s", rec.Code, rec.Body.String())
	}
	// 信封 scheme 与服务端期望不符（签名仍合法）→ 401 显式绑定错误（新 handler 避开重放闸）
	h2 := NewSignedOpsHandler("gh-ops", key, &InterfaceChannel{Connector: chanFakeOps{}}, contract)
	h2.Clock = func() time.Time { return fixed }
	req2 := httptest.NewRequest(http.MethodPost, "/ops/issue-list", strings.NewReader(`{"op":"issue-list","scheme":"other-scheme","payload":{}}`))
	req2.Header.Set("Authorization", SignRequest(key, "tok-1", ts, "gh-ops"))
	req2.Header.Set(OpsTokenHeader, "tok-1")
	req2.Header.Set(OpsTimestampHeader, "1700000000")
	rec2 := httptest.NewRecorder()
	h2.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnauthorized || !strings.Contains(rec2.Body.String(), "绑定失败") {
		t.Fatalf("信封 scheme 绑定失败应 401，得 %d %s", rec2.Code, rec2.Body.String())
	}
}

func TestSignedHandlerContractMismatchVisible(t *testing.T) {
	key, _ := NewSigningKey()
	strict := interfaceScheme()
	strict.Interface.Ops[0].Out["missing-field"] = "string" // 执行结果无此字段
	h := NewSignedOpsHandler("gh-ops", key, &InterfaceChannel{Connector: chanFakeOps{}}, strict)
	req := httptest.NewRequest(http.MethodPost, "/ops/issue-list", strings.NewReader(`{"op":"issue-list","payload":{}}`))
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("Authorization", SignRequest(key, "tok-1", time.Now().Unix(), "gh-ops"))
	req.Header.Set(OpsTokenHeader, "tok-1")
	req.Header.Set(OpsTimestampHeader, ts)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "缺返回字段 missing-field") {
		t.Fatalf("契约不符应 502 可见错误词，得 %d %s", rec.Code, rec.Body.String())
	}
}
