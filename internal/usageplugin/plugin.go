package usageplugin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// 读面状态词（判别联合；前端按词渲染，零状态机）。
const (
	StateOff    = "off"   // plugin 关闭（缺省）——零 magpie 出网
	StateEmpty  = "empty" // 锚缺席/连接器未装配——诚实空态，不伪造数值
	StateOK     = "ok"    // 只读三 op 取到统计
	StateError  = "error" // 取数失败——显式失败，不冒充空
	EmptyNoRef  = "usage 锚未回填"
	EmptyNoConn = "magpie 连接器未装配"
	OffReason   = "usage 追踪未开启"
	// DefaultWindow session-summary/session-usage 窗口缺省（协议：1h|24h|7d|30d，缺省 24h）。
	DefaultWindow = "24h"
)

// UsageStats session 统计只读投影（token/model/耗时；token 值来自 magpie 网关，
// 只经只读面透传渲染，零落本系统账本）。
type UsageStats struct {
	SessionID        string `json:"sessionId"`
	PromptTokens     int64  `json:"promptTokens"`
	CompletionTokens int64  `json:"completionTokens"`
	TotalTokens      int64  `json:"totalTokens"`
	Model            string `json:"model"`
	ElapsedMs        int64  `json:"elapsedMs"`
	Source           string `json:"source"`
}

// SummaryStats session-stats/v1 session-summary 窗口汇总投影（issue #214）。
// 词形逐字对齐 OpsProtocol/builtin/connector/session-stats-protocol：
// {sessions, tokens:{in,out}, byModel:{model:tokens}, durationP50/P95(ms), stopReasons:{reason:count}}。
// 数值只从只读回执透传，缺席保持零值（不编造）。
type SummaryStats struct {
	Window        string           `json:"window"`
	Sessions      int64            `json:"sessions"`
	Tokens        SummaryTokens    `json:"tokens"`
	ByModel       map[string]int64 `json:"byModel"`
	DurationP50Ms int64            `json:"durationP50"`
	DurationP95Ms int64            `json:"durationP95"`
	StopReasons   map[string]int64 `json:"stopReasons"`
	Source        string           `json:"source"`
}

// SummaryTokens 窗口汇总的 token 输入/输出对（协议 tokens:{in,out}）。
type SummaryTokens struct {
	In  int64 `json:"in"`
	Out int64 `json:"out"`
}

// OpsInvoker 只读 op 调用口（部署侧装配 connectops-magpie 实现；nil=缺席）。
// 契约只读：op 只能是 Ops 登记值；params 为 op 入参键（绝不含 token 值）。
type OpsInvoker interface {
	Invoke(ctx context.Context, op string, params map[string]string) ([]byte, error)
}

// Plugin 运行期门：缺省关的开关镜像 + usageRef 回填账 + 只读取数。
// 所有 magpie 出网必经 ReadUsage 且先过 ShouldFetch 闸——关=零请求（V1）。
type Plugin struct {
	mu      sync.RWMutex
	enabled bool              // 缺省 false（pages.devops-usage defaultOn:false 的运行镜像）
	invoker OpsInvoker        // 部署侧只读连接器；nil=零网络诚实空态
	refs    map[string]string // sessionId → magpie session id（history[].usageRef 运行镜像）
}

// New 构建 plugin（缺省关；invoker 可 nil=无连接器，安全构建不探活）。
func New(invoker OpsInvoker) *Plugin {
	return &Plugin{enabled: false, invoker: invoker, refs: map[string]string{}}
}

// Enabled 开关现值。
func (p *Plugin) Enabled() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.enabled
}

// SetEnabled 开/关（console `[开启 usage 追踪]` 一次 Apply 后镜像翻转）。
func (p *Plugin) SetEnabled(v bool) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	p.enabled = v
	p.mu.Unlock()
	return p.enabled
}

// ShouldFetch magpie 出网闸：仅开启时为真。所有取数调用前必过此闸（V1）。
func (p *Plugin) ShouldFetch() bool { return p != nil && p.Enabled() }

// BackfillUsageRef developer 作业 session 落档时，若网关回执携带 session 锚 → 记
// sessionId→magpie session id（=写 run history[].usageRef 的运行镜像）。缺席/空锚=不写，
// 不伪造映射。返回写入的 ref 与是否写入。
func (p *Plugin) BackfillUsageRef(sessionID string, receipt map[string]any) (string, bool) {
	if p == nil || strings.TrimSpace(sessionID) == "" {
		return "", false
	}
	ref := receiptAnchor(receipt)
	if ref == "" {
		return "", false
	}
	p.mu.Lock()
	p.refs[strings.TrimSpace(sessionID)] = ref
	p.mu.Unlock()
	return ref, true
}

// UsageRefOf 读 sessionId 的 magpie session 锚（缺席=空串，诚实不编造）。
func (p *Plugin) UsageRefOf(sessionID string) string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.refs[strings.TrimSpace(sessionID)]
}

// ReadUsage 读单会话 usage 统计（判别联合结果）。闸序固定：
//  1. 关 → off，调用方零 magpie 出网（V1）；
//  2. 锚缺席 → empty「usage 锚未回填」（V3）；
//  3. 连接器未装配 → empty「magpie 连接器未装配」（零网络诚实缺席）；
//  4. session-usage 只读调用 → ok 统计 / error 显式失败。
//
// token 值只从 invoker 返回值透传到 stats，绝不落本包任何账本/日志。
func (p *Plugin) ReadUsage(ctx context.Context, sessionID string) (state string, stats *UsageStats, reason string) {
	if !p.ShouldFetch() {
		return StateOff, nil, OffReason
	}
	ref := p.UsageRefOf(sessionID)
	if ref == "" {
		return StateEmpty, nil, EmptyNoRef
	}
	p.mu.RLock()
	invoker := p.invoker
	p.mu.RUnlock()
	if invoker == nil {
		return StateEmpty, nil, EmptyNoConn
	}
	raw, err := invoker.Invoke(ctx, "session-usage", map[string]string{"sessionId": ref})
	if err != nil {
		return StateError, nil, fmt.Sprintf("session-usage 读取失败: %v", err)
	}
	s := &UsageStats{SessionID: sessionID, Source: ConnectorName}
	if err := json.Unmarshal(raw, s); err != nil {
		return StateError, nil, fmt.Sprintf("session-usage 回执不可解析: %v", err)
	}
	if s.TotalTokens == 0 {
		s.TotalTokens = s.PromptTokens + s.CompletionTokens
	}
	s.SessionID, s.Source = sessionID, ConnectorName // 回执不可覆盖本系统锚/来源
	return StateOK, s, ""
}

// ReadSummary 读 session-stats/v1 会话统计窗口汇总（issue #214，console 会话统计视图）。
// 闸序与 ReadUsage 同源：
//  1. 关 → off，调用方零 magpie 出网（disable=不开启统计能力）；
//  2. 连接器未装配 → empty「magpie 连接器未装配」（optional 缺席不报错，诚实空态）；
//  3. session-summary 只读调用 → ok 汇总 / error 显式失败（含 404/401/429 信封）。
//
// window 缺省 24h（协议词形 1h|24h|7d|30d）；scope 可选，空串不下发。
func (p *Plugin) ReadSummary(ctx context.Context, window, scope string) (state string, summary *SummaryStats, reason string) {
	if !p.ShouldFetch() {
		return StateOff, nil, OffReason
	}
	p.mu.RLock()
	invoker := p.invoker
	p.mu.RUnlock()
	if invoker == nil {
		return StateEmpty, nil, EmptyNoConn
	}
	window = strings.TrimSpace(window)
	if window == "" {
		window = DefaultWindow
	}
	params := map[string]string{"window": window}
	if s := strings.TrimSpace(scope); s != "" {
		params["scope"] = s
	}
	raw, err := invoker.Invoke(ctx, "session-summary", params)
	if err != nil {
		return StateError, nil, fmt.Sprintf("session-summary 读取失败: %v", err)
	}
	if msg := errorEnvelope(raw); msg != "" {
		return StateError, nil, "session-summary 读取失败: " + msg
	}
	s := &SummaryStats{Window: window, Source: ConnectorName}
	if err := json.Unmarshal(raw, s); err != nil {
		return StateError, nil, fmt.Sprintf("session-summary 回执不可解析: %v", err)
	}
	s.Window, s.Source = window, ConnectorName // 回执不可覆盖本系统窗口/来源
	return StateOK, s, ""
}

// errorEnvelope 协议错误信封 {error:string} → 消息；非错误回执返回空串。
func errorEnvelope(raw []byte) string {
	var env struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &env) == nil {
		return strings.TrimSpace(env.Error)
	}
	return ""
}

// receiptAnchor 从网关回执取 session 锚（多词形兼容；只取引用 id，不取 token 值）。
func receiptAnchor(receipt map[string]any) string {
	for _, key := range []string{"usageRef", "session_ref", "sessionRef", "magpieSessionId", "sessionId"} {
		if v, ok := receipt[key]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}
