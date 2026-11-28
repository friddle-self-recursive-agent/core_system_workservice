// opsauth_test.go —— 默认 HMAC 授权协议验收：签名往返 + scheme 绑定 + ±5min 窗 + 重放拒绝。
package connectors

import (
	"strings"
	"testing"
	"time"
)

func TestSignVerifyRoundTrip(t *testing.T) {
	key, err := NewSigningKey()
	if err != nil || len(key) != 64 {
		t.Fatalf("生成 key 失败: key=%q err=%v", key, err)
	}
	now := time.Unix(1_700_000_000, 0)
	header := SignRequest(key, "tok-1", now.Unix(), "gh-ops")
	hdrs := map[string]string{
		"Authorization":    header,
		OpsTokenHeader:     "tok-1",
		OpsTimestampHeader: "1700000000",
	}
	if err := VerifyRequest(hdrs, key, "gh-ops", now, DefaultSigSkew); err != nil {
		t.Fatalf("验签应过: %v", err)
	}
	// 跨 scheme 重放（mac 绑 scheme）——失败
	if err := VerifyRequest(hdrs, key, "deploy-ops", now, DefaultSigSkew); err == nil {
		t.Fatal("跨 scheme 重放应拒")
	}
	// 篡改 token
	bad := map[string]string{"Authorization": header, OpsTokenHeader: "tok-2", OpsTimestampHeader: "1700000000"}
	if err := VerifyRequest(bad, key, "gh-ops", now, DefaultSigSkew); err == nil {
		t.Fatal("token 篡改应拒")
	}
	// 超窗
	if err := VerifyRequest(hdrs, key, "gh-ops", now.Add(6*time.Minute), DefaultSigSkew); err == nil || !strings.Contains(err.Error(), "重放拒绝") {
		t.Fatalf("超窗应拒，得 %v", err)
	}
	// 授权头格式
	badHdr := map[string]string{"Authorization": "Bearer x", OpsTokenHeader: "tok-1", OpsTimestampHeader: "1700000000"}
	if err := VerifyRequest(badHdr, key, "gh-ops", now, DefaultSigSkew); err == nil {
		t.Fatal("非法授权头应拒")
	}
}

func TestReplayGuard(t *testing.T) {
	g := NewReplayGuard()
	now := time.Unix(1_700_000_000, 0)
	if err := g.Accept("gh-ops", "tok-1", now.Unix(), now, DefaultSigSkew); err != nil {
		t.Fatalf("首受理应过: %v", err)
	}
	if err := g.Accept("gh-ops", "tok-1", now.Unix(), now, DefaultSigSkew); err == nil || !strings.Contains(err.Error(), "重放拒绝") {
		t.Fatalf("同 (scheme,token,ts) 应拒，得 %v", err)
	}
	if err := g.Accept("deploy-ops", "tok-1", now.Unix(), now, DefaultSigSkew); err != nil {
		t.Fatalf("不同 scheme 独立计数: %v", err)
	}
	// 过期条目清理后同键可再次受理
	if err := g.Accept("gh-ops", "tok-1", now.Unix(), now.Add(2*DefaultSigSkew+time.Second), DefaultSigSkew); err != nil {
		t.Fatalf("过期后应可再受理: %v", err)
	}
}
