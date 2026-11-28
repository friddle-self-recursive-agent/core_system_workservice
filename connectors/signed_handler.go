// signed_handler.go —— HTTP 通道服务端参考实现（Sybran 侧 docker/k8s pod 即插即用样板）。
//
// 职责边界：验签（±5min 窗 + ops_scheme_name 绑定）→ 重放闸 → 信封拆封 → 委派
// ChannelExecutor.Invoke → ConnectorScheme 响应对账（形状不符=可见错误词）→ 出站信封。
// 本 handler 与发起侧 HTTPChannel 成对，构成「带签名往返 + 重放拒绝」闭环试样；
// Sybran 侧可按自身服务框架替换传输层，验证语义复用 opsauth.go 的纯逻辑。
package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// SignedOpsHandler 带默认授权协议的 /ops/<op> 服务端处理器。
type SignedOpsHandler struct {
	SchemeName string           // 期望 ops_scheme_name（签名第三参绑定，防跨 scheme 重放）
	Key        string           // 与 init --key 同一 key（部署配置面注入，不进信封/日志）
	Executor   ChannelExecutor  // op 真执行面（builtin/cli/http 任一）
	Contract   *ConnectorScheme // 可选契约（non-nil 时响应按 out 形状机械对账）
	Skew       time.Duration    // 时间窗（<=0=DefaultSigSkew）
	Guard      *ReplayGuard     // 重放闸（nil=不拦；参考实现默认挂接）
	Clock      func() time.Time // 时钟注入（测试可固定；nil=time.Now）
}

// NewSignedOpsHandler 装配服务端参考实现（默认挂接重放闸）。
func NewSignedOpsHandler(scheme, key string, exec ChannelExecutor, contract *ConnectorScheme) *SignedOpsHandler {
	return &SignedOpsHandler{
		SchemeName: scheme, Key: key, Executor: exec, Contract: contract,
		Guard: NewReplayGuard(), Skew: DefaultSigSkew,
	}
}

// ServeHTTP 实现 http.Handler：POST /ops/<op>。
func (h *SignedOpsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "仅 POST /ops/<op>", http.StatusMethodNotAllowed)
		return
	}
	if h == nil || h.Executor == nil {
		writeOpsError(w, http.StatusServiceUnavailable, "ops 执行面未装配")
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/ops/")
	if op == "" || strings.Contains(op, "/") {
		writeOpsError(w, http.StatusBadRequest, "缺 op（路径须为 /ops/<op>）")
		return
	}
	now := time.Now()
	if h.Clock != nil {
		now = h.Clock()
	}
	headers := map[string]string{
		"Authorization":    r.Header.Get("Authorization"),
		OpsTokenHeader:     r.Header.Get(OpsTokenHeader),
		OpsTimestampHeader: r.Header.Get(OpsTimestampHeader),
	}
	if err := VerifyRequest(headers, h.Key, h.SchemeName, now, h.Skew); err != nil {
		writeOpsError(w, http.StatusUnauthorized, "授权失败: "+err.Error())
		return
	}
	ts := int64(0)
	_, _ = fmt.Sscanf(headers[OpsTimestampHeader], "%d", &ts) // 验签已确保合法
	if err := h.Guard.Accept(h.SchemeName, headers[OpsTokenHeader], ts, now, h.Skew); err != nil {
		writeOpsError(w, http.StatusUnauthorized, err.Error())
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, channelBodyMax+1))
	if err != nil || len(raw) > channelBodyMax {
		writeOpsError(w, http.StatusBadRequest, "请求体读取失败或超上限（1MiB）")
		return
	}
	var env OpsEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		writeOpsError(w, http.StatusBadRequest, "请求信封不可解析: "+err.Error())
		return
	}
	if env.Op != "" && env.Op != op {
		writeOpsError(w, http.StatusBadRequest, fmt.Sprintf("信封 op=%q 与路径 op=%q 不符", env.Op, op))
		return
	}
	if env.Scheme != "" && env.Scheme != h.SchemeName {
		writeOpsError(w, http.StatusUnauthorized, fmt.Sprintf("ops_scheme_name 绑定失败（信封=%q 期望=%q）", env.Scheme, h.SchemeName))
		return
	}
	res, err := h.Executor.Invoke(context.Background(), op, env.Payload)
	if err != nil {
		writeOpsEnvelope(w, http.StatusBadGateway, OpsResultEnvelope{OK: false, Error: err.Error()})
		return
	}
	if h.Contract != nil {
		if verr := h.Contract.ValidateResponse(op, res, http.StatusOK); verr != nil {
			writeOpsEnvelope(w, http.StatusBadGateway, OpsResultEnvelope{OK: false, Error: verr.Error()})
			return
		}
	}
	writeOpsEnvelope(w, http.StatusOK, OpsResultEnvelope{OK: true, Result: res})
}

func writeOpsError(w http.ResponseWriter, status int, msg string) {
	writeOpsEnvelope(w, status, OpsResultEnvelope{OK: false, Error: msg})
}

func writeOpsEnvelope(w http.ResponseWriter, status int, env OpsResultEnvelope) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(env)
}
