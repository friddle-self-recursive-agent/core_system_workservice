// opsauth.go —— ConnectorOps HTTP 通道默认授权协议（core_design/concepts/node-execute.md v2 §1③）。
//
// 协议：Authorization: sig v1=<HMAC-SHA256(key, token+"."+unix_ts+"."+ops_scheme_name)>。
// key=初始化命令默认生成（cmd/connector-init --http --key <生成>）；时间窗 ±5min 防重放；
// ops_scheme_name 绑定防跨 scheme 重放。本文件只实现签名/验签/重放闸的**纯逻辑**，
// 通道侧 HTTP 客户端见 opschannel.go，服务端参考实现见 signed_handler.go。
//
// secret 口径（provider.md 规则 2/6）：key 只在进程内/部署配置面出现，不进信封、不进日志、
// 不进 run note——错误文本永不回显 key。
package connectors

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// SigPrefix 授权头词形（sig v1=<hex mac>）。
	SigPrefix = "sig v1="
	// OpsTokenHeader op token 头（签名输入第一段；不敏感，随请求明文）。
	OpsTokenHeader = "X-Ops-Token"
	// OpsTimestampHeader unix 秒时间戳头（签名输入第二段；服务端据此做 ±skew 窗）。
	OpsTimestampHeader = "X-Ops-Ts"
	// DefaultSigSkew 默认时间窗（±5min，防重放）。
	DefaultSigSkew = 5 * time.Minute
	// SigningKeyBytes 生成 key 的随机字节数（32B=256bit）。
	SigningKeyBytes = 32
)

// NewSigningKey 初始化默认生成的 HMAC key（hex 编码 32B 随机；crypto/rand 不降级）。
func NewSigningKey() (string, error) {
	buf := make([]byte, SigningKeyBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成签名 key 失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// SigningString 签名原文（token+"."+unix_ts+"."+ops_scheme_name）。
func SigningString(token string, ts int64, scheme string) string {
	return token + "." + strconv.FormatInt(ts, 10) + "." + scheme
}

// SignRequest 计算授权头（key 为 hex 或原始字节均可——按 hex 解析失败退化为原始字节）。
func SignRequest(key, token string, ts int64, scheme string) string {
	mac := hmac.New(sha256.New, keyBytes(key))
	_, _ = mac.Write([]byte(SigningString(token, ts, scheme)))
	return SigPrefix + hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature 低层验签（从授权头取 hex mac 与本地重算值做 constant-time 比对）。
// scheme 参数=服务端期望的 ops_scheme_name（绑定校验——跨 scheme 重放的 mac 必不符）。
func VerifySignature(header, key, token string, ts int64, scheme string) error {
	if !strings.HasPrefix(header, SigPrefix) {
		return fmt.Errorf("授权头格式错误（期望 sig v1=<hex>）")
	}
	got, err := hex.DecodeString(strings.TrimSpace(strings.TrimPrefix(header, SigPrefix)))
	if err != nil || len(got) != sha256.Size {
		return fmt.Errorf("授权头 mac 非 32B hex")
	}
	mac := hmac.New(sha256.New, keyBytes(key))
	_, _ = mac.Write([]byte(SigningString(token, ts, scheme)))
	if !hmac.Equal(got, mac.Sum(nil)) {
		return fmt.Errorf("签名不匹配（key/scheme/token/ts 任一不符）")
	}
	return nil
}

// VerifyRequest 服务端完整校验：授权头签名 + 时间窗 ±skew + scheme 绑定。
// headers 为 map（键大小写须调用方归一；HTTP 头经 r.Header.Get 取值后传入）。
func VerifyRequest(headers map[string]string, key, expectedScheme string, now time.Time, skew time.Duration) error {
	if skew <= 0 {
		skew = DefaultSigSkew
	}
	token := headers[OpsTokenHeader]
	if token == "" {
		return fmt.Errorf("缺 %s（签名输入 token）", OpsTokenHeader)
	}
	tsRaw := headers[OpsTimestampHeader]
	ts, err := strconv.ParseInt(strings.TrimSpace(tsRaw), 10, 64)
	if err != nil {
		return fmt.Errorf("%s 非 unix 秒时间戳", OpsTimestampHeader)
	}
	if delta := now.Unix() - ts; delta > int64(skew/time.Second) || delta < -int64(skew/time.Second) {
		return fmt.Errorf("时间戳超出 ±%s 窗（重放拒绝）", skew)
	}
	return VerifySignature(headers["Authorization"], key, token, ts, expectedScheme)
}

// ReplayGuard 时间窗内 (scheme, token, ts) 去重闸（服务端参考实现配套；进程内内存态，
// 重启即清空——分布式部署应换共享存储，接口不变）。
type ReplayGuard struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// NewReplayGuard 构造重放闸。
func NewReplayGuard() *ReplayGuard { return &ReplayGuard{seen: map[string]time.Time{}} }

// Accept 受理一次 (scheme, token, ts)：窗内重复=拒绝；过期条目按 now-2*skew 清理。
func (g *ReplayGuard) Accept(scheme, token string, ts int64, now time.Time, skew time.Duration) error {
	if g == nil {
		return nil // 缺席=不拦（调用方可选挂接）
	}
	if skew <= 0 {
		skew = DefaultSigSkew
	}
	key := scheme + "." + token + "." + strconv.FormatInt(ts, 10)
	g.mu.Lock()
	defer g.mu.Unlock()
	cutoff := now.Add(-2 * skew)
	for k, at := range g.seen {
		if at.Before(cutoff) {
			delete(g.seen, k)
		}
	}
	if _, dup := g.seen[key]; dup {
		return fmt.Errorf("重放拒绝（%s 已在时间窗内受理）", key)
	}
	g.seen[key] = now
	return nil
}

// keyBytes key 归一化：优先按 hex 解码（生成命令输出 hex），失败退化原始字节（部署面自定义 key）。
func keyBytes(key string) []byte {
	if b, err := hex.DecodeString(strings.TrimSpace(key)); err == nil && len(b) > 0 {
		return b
	}
	return []byte(key)
}
