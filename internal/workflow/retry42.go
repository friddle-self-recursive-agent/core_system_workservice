// retry42.go —— issue #39/#42 + 差距 H1/H2/H3 的声明消费面（纯投影/纯判定，无 IO）。
//
// 三声明面与回滚四类分派都是「声明数据 → 机械落点」：引擎不即兴、不感知文档库/连接器，
// 装配层经 SpecView 注入投影后由 advance/verifygate 消费。零声明=既有行为面零翻转（与
// G-09/G-12 Verify gate、v0.32 刹车同款可选能力范式）。
//
//   - H1 spec.verification：mode/conditions[].command/onFail 三词一次解析，验收 gate 按
//     mode 过滤条件、按 command 执行（执行回调注入），onFail 决定失败出路；
//   - #39 loopCount + maxRetryLoops（缺省 2）：retry-develop 回退轮次投影，写穿透/恢复同源；
//   - H2 spec.onFailed：backoff（base*2^n 形态）/maxAttempts/EscalateTo 机械消费；
//   - H3 spec.onEscalate：pause|finish-tick|continue 三策略 + Paused 侧轨相位 + Resume；
//   - #42 rollback 四类：never / auto[code|agent|human] / ask / optional+irreversible，
//     一律走既有通路（connectops op / inner agent / 人审闸 / 直修不回滚），零新增执行面。
package workflow

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// DefaultMaxRetryLoops #39 retry-develop 回退缺省上限（与 repopush 桥 repoPushMaxRetryLoops
// 同口径；声明可覆盖——0/未声明即走本缺省）。耗尽即收口：不再发 retry-develop，落
// onFailed 升级/阻断通路，绝不无限回退。
const DefaultMaxRetryLoops = 2

// DefaultMaxVerifyRetries verify-retry 预算缺省（verify-retry 死循环治理：同一 finding
// 集合连续 N 轮不改 → 收口，不无限重审重修）。声明 maxVerifyRetries 可覆盖。
const DefaultMaxVerifyRetries = 3

// VerifyConditionView 验收条件声明投影（spec.verification.conditions[]，H1 三词之一=
// command）：一条条件=一次可执行检查；required=false 的 warn 条件不翻转判定只进报告。
type VerifyConditionView struct {
	ID       string `json:"id,omitempty"`
	Kind     string `json:"kind,omitempty"` // code|test|agent|probe|custom
	Title    string `json:"title,omitempty"`
	Command  string `json:"command,omitempty"` // 执行锚（connectops-code-audit/audit、go test ./…、agent-verify…）
	Required bool   `json:"required"`
}

// VerificationView 验收声明投影（spec.verification，H1）。
type VerificationView struct {
	Mode          string                `json:"mode,omitempty"`          // both|code|agent|human（缺省 both）
	Connector     string                `json:"connector,omitempty"`     // 验收连接器锚
	Op            string                `json:"op,omitempty"`            // 验收 op 锚
	OnFail        string                `json:"onFail,omitempty"`        // retry-develop|block|ask（缺省 retry-develop）
	Conditions    []VerifyConditionView `json:"conditions,omitempty"`    // 条件清单（顺序保留）
	MaxRetryLoops int                   `json:"maxRetryLoops,omitempty"` // #39 显式上限；<=0=DefaultMaxRetryLoops
	// MaxVerifyRetries verify-retry 预算（死循环治理）：同一 error finding 集合连续本数轮
	// 不变 → run failed + Escalate（history 行 verify-budget）；<=0=DefaultMaxVerifyRetries。
	MaxVerifyRetries int `json:"maxVerifyRetries,omitempty"`
}

// VerifyRetriesBudget verify-retry 预算生效值（声明覆盖缺省；<=0 走缺省 3）。
func (v VerificationView) VerifyRetriesBudget() int {
	if v.MaxVerifyRetries > 0 {
		return v.MaxVerifyRetries
	}
	return DefaultMaxVerifyRetries
}

// RetryLoops 本 workflow 的 retry-develop 上限（声明覆盖缺省；<=0 走缺省 2）。
func (v VerificationView) RetryLoops() int {
	if v.MaxRetryLoops > 0 {
		return v.MaxRetryLoops
	}
	return DefaultMaxRetryLoops
}

// Declared 各声明面是否非空（零声明=既有行为面零翻转的机械判据）。
func (v VerificationView) Declared() bool {
	return v.Mode != "" || v.Connector != "" || v.Op != "" || v.OnFail != "" || v.MaxRetryLoops > 0 || v.MaxVerifyRetries > 0 || len(v.Conditions) > 0
}

func (v OnFailedView) Declared() bool {
	return v.Backoff != "" || v.MaxAttempts > 0 || v.RollbackPolicy != "" || v.EscalateTo != "" || v.EscalateNotify != ""
}

func (v OnEscalateView) Declared() bool { return v.Action != "" || v.Notify != "" }

func (v RollbackView) Declared() bool {
	return v.Policy != "" || v.Type != "" || v.Description != "" || v.DocRef != "" || v.InverseOp != ""
}

// OnFailWord 验收失败出路形态（scheme 缺省 retry-develop——未声明即打回重修；
// block/ask 为其余两词，缺口可见不静默吞）。
func (v VerificationView) OnFailWord() string {
	if s := strings.TrimSpace(v.OnFail); s != "" {
		return s
	}
	return "retry-develop"
}

// EdgeRetryDevelop #39 验收失败打回 developer-system 重修的判断边词（声明表行 on=该词；
// 未声明该边=机械 advance 兜底，零翻转既有行为面）。
const EdgeRetryDevelop = "retry-develop"

// SuspendEscalate H3 onEscalate 暂停挂起的 SuspendWhy 形态（区别于审批/自动执行挂起）。
const SuspendEscalate = "escalate"

// ConditionsForMode 按验收 mode 过滤适用条件（H1 消费 mode）：code=仅 code/test/probe，
// agent=仅 agent/custom，both=全量，human=空（人工验收不跑机械条件）；未知 mode=全量兜底
// （不把未声明形态吞成零检查）。
func (v VerificationView) ConditionsForMode() []VerifyConditionView {
	switch v.Mode {
	case schemelib.WorkflowSpecVerificationModeCode:
		return filterConditions(v.Conditions, func(k string) bool {
			return k == "code" || k == "test" || k == "probe"
		})
	case schemelib.WorkflowSpecVerificationModeAgent:
		return filterConditions(v.Conditions, func(k string) bool {
			return k == "agent" || k == "custom"
		})
	case schemelib.WorkflowSpecVerificationModeHuman:
		return nil
	default: // both / 未声明 / 未知形态——全量（诚实兜底不静默跳过）
		return v.Conditions
	}
}

func filterConditions(in []VerifyConditionView, keep func(string) bool) []VerifyConditionView {
	out := make([]VerifyConditionView, 0, len(in))
	for _, c := range in {
		if keep(c.Kind) {
			out = append(out, c)
		}
	}
	return out
}

// OnFailedView 失败出路声明投影（spec.onFailed，H2）：backoff 形态/重试次数/超限升级锚。
type OnFailedView struct {
	Backoff        string `json:"backoff,omitempty"`        // 原文（30s / 30s*2^n）；base*2^n 语义
	MaxAttempts    int    `json:"maxAttempts,omitempty"`    // 0=不限（只退避不升级）
	RollbackPolicy string `json:"rollbackPolicy,omitempty"` // never|auto|ask|by-step（#42 与四类契约映射）
	EscalateTo     string `json:"escalateTo,omitempty"`     // root 或 role 引用（缺省 root）
	EscalateNotify string `json:"escalateNotify,omitempty"` // bind-role|role-holders 通知通道
}

// BackoffBase backoff 声明的基准时长（"30s*2^n"→30s，"30s"→30s）；非法/未声明=0（不
// 退避——零翻转既有行为面）。只解析 '*' 前的基准段，指数由 BackoffFor 按 attempt 施加。
func (v OnFailedView) BackoffBase() time.Duration {
	s := strings.TrimSpace(v.Backoff)
	if s == "" {
		return 0
	}
	if i := strings.Index(s, "*"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0
	}
	return d
}

// BackoffFor 第 attempt 次失败后的退避时长（attempt 从 0 起：base*2^attempt）。指数封顶
// 16 防整数溢出/无界等待；base<=0 或 attempt 非法=0（零退避）。
func (v OnFailedView) BackoffFor(attempt int) time.Duration {
	base := v.BackoffBase()
	if base <= 0 || attempt < 0 {
		return 0
	}
	if attempt > 16 {
		attempt = 16
	}
	for i := 0; i < attempt; i++ {
		base *= 2
	}
	return base
}

// EscalateTarget 升级锚（缺省 root——Escalate 出口默认上溯 root agent，workflow.md §5）。
func (v OnFailedView) EscalateTarget() string {
	if s := strings.TrimSpace(v.EscalateTo); s != "" {
		return s
	}
	return "root"
}

// OnEscalateView 升级暂停策略声明投影（spec.onEscalate，H3）：AUTO 处理不了的 Escalate
// 到达时的暂停决策；缺省 pause（workflow.md 规则 10）。
type OnEscalateView struct {
	Action string `json:"action,omitempty"` // pause|finish-tick|continue（缺省 pause）
	Notify string `json:"notify,omitempty"` // bind-role 双通道通知
}

// EscalateAction 生效暂停策略（未声明/未知形态=pause——规则 10 默认即暂停）。
func (v OnEscalateView) EscalateAction() string {
	switch v.Action {
	case "pause", "finish-tick", "continue":
		return v.Action
	default:
		return "pause"
	}
}

// 回滚四类（workflow.md 规则 19 / issue #42）：policy 决定「要不要回滚」，type 决定
// 「谁来回滚」；irreversible=事前人审事后补救不逆操作（与 optional 同族「无逆操作」）。
const (
	RollbackNever        = "never"
	RollbackAuto         = "auto"
	RollbackAsk          = "ask"
	RollbackOptional     = "optional"
	RollbackIrreversible = "irreversible"
	RollbackCode         = "code"
	RollbackAgent        = "agent"
	RollbackHuman        = "human"
	RollbackByStep       = "by-step"
)

// RollbackView 回滚声明投影（规则 19 四类）：节点级 rollback 或 workflow 级 onFailed
// 的回滚细则走同一投影；描述/docRef 随失败上下文进 briefing 给人/Agent 诊断。
type RollbackView struct {
	Policy      string `json:"policy,omitempty"`      // never|auto|ask|optional
	Type        string `json:"type,omitempty"`        // irreversible|code|agent|human
	Description string `json:"description,omitempty"` // 回滚文档描述（Agent 读此诊断）
	DocRef      string `json:"docRef,omitempty"`      // Runbook/回滚文档引用
	InverseOp   string `json:"inverseOp,omitempty"`   // auto/code 的确定性逆 op
}

// RollbackPath 四类回滚的既有通路落点（#42「走既有通路」——零新增执行面）：
//   - none：never / optional+irreversible——不回滚，直修续行；
//   - ops：auto+code——既有 connectops 通路派发 inverseOp（或审计 op）；
//   - inner：auto+agent——既有 inner agent 通路读 description/docRef 诊断后回滚；
//   - approval：auto+human——既有 AwaitingApproval 人审闸挂起按 Runbook 操作；
//   - ask：ask——既有审批/升级通路问人是否回滚（缺省安全路径）。
type RollbackPath string

const (
	RollbackPathNone     RollbackPath = "none"
	RollbackPathOps      RollbackPath = "ops"
	RollbackPathInner    RollbackPath = "inner"
	RollbackPathApproval RollbackPath = "approval"
	RollbackPathAsk      RollbackPath = "ask"
)

// ResolvePath 声明 → 既有通路机械落点（纯函数）。缺省（未声明/by-step 且无细则）=ask
// （安全侧：问人不擅自回滚）；optional+irreversible=none（无逆操作可走）。
func (v RollbackView) ResolvePath() RollbackPath {
	p := strings.TrimSpace(v.Policy)
	t := strings.TrimSpace(v.Type)
	switch p {
	case RollbackNever:
		return RollbackPathNone
	case RollbackAuto:
		switch t {
		case RollbackCode:
			return RollbackPathOps
		case RollbackAgent:
			return RollbackPathInner
		case RollbackHuman:
			return RollbackPathApproval
		default:
			return RollbackPathAsk // auto 未细分 type=问人（不猜）
		}
	case RollbackOptional:
		if t == RollbackIrreversible {
			return RollbackPathNone
		}
		return RollbackPathAsk
	case RollbackAsk, RollbackByStep:
		return RollbackPathAsk
	default:
		return RollbackPathAsk // 未声明=问人（安全缺省，不静默回滚）
	}
}

// RetryState #39/#42 可演化重试状态（随 run 写穿透；侧车 retry 列一次 JSON 往返）。
type RetryState struct {
	LoopCount       int    `json:"loopCount,omitempty"`       // 已发 retry-develop 次数
	FailureAttempts int    `json:"failureAttempts,omitempty"` // onFailed 已退避次数
	RetryAfter      string `json:"retryAfter,omitempty"`      // 退避截止（RFC3339Nano；空=不在退避）
	EscalatePending string `json:"escalatePending,omitempty"` // finish-tick 待停原因（空=无）
	PausedFrom      string `json:"pausedFrom,omitempty"`      // Paused 前的相位（Resume 还原点）
	// VerifyFingerprint/VerifyRetries verify-retry 预算账（死循环治理）：最近一次卡 Verify
	// 的 error finding 集合指纹 + 同一集合连续卡轮数（集合变化=修复有进展→清零重计）。
	VerifyFingerprint string `json:"verifyFingerprint,omitempty"`
	VerifyRetries     int    `json:"verifyRetries,omitempty"`
	// VerifyUnfixable 不可修复类收口标记（#320）：verify-retry 预算超限收口时置 true——
	// 同一 findings 集合连续预算轮数完全无变化=代码面修不动（被排除类/备份产物等），
	// 落失败终态而非修复完成，摘要/升级面如实标注。
	VerifyUnfixable bool `json:"verifyUnfixable,omitempty"`
}

// BackoffUntil 当前是否处于退避窗口（t < RetryAfter）。截止解析失败=不在退避（诚实降级
// 不永久卡死）。
func (s RetryState) BackoffUntil(t time.Time) bool {
	if s.RetryAfter == "" {
		return false
	}
	deadline, err := time.Parse(time.RFC3339Nano, s.RetryAfter)
	return err == nil && t.Before(deadline)
}

// retryStateFromSpec 侧车 JSON → 状态（空/损坏=零值——诚实降级）。
func retryStateFromSpec(s string) RetryState {
	var st RetryState
	if s == "" || json.Unmarshal([]byte(s), &st) != nil {
		return RetryState{}
	}
	return st
}

// retryBrief 重修 briefing：带失败上下文（H1 onFail=retry-develop 的「重修带失败上下文」）。
// 形态=轮次 + 判定摘要 + findings 明细行（verify-retry 治理：修复会话须知道修什么——rule
// file:line message 逐条，上限 8 条防膨胀）+ 失败条件 command + 审计锚；无内容也给出
// 「第 N 轮重修」不静默。
func retryBrief(loop int, note string, conds []VerifyConditionView, auditID string, findings []string) string {
	parts := []string{strconv.Itoa(loop) + " 轮重修"}
	if note != "" {
		parts = append(parts, "验收失败："+note)
	}
	if len(findings) > 0 {
		parts = append(parts, "待修 findings："+strings.Join(findings, "；"))
	}
	var cmds []string
	for _, c := range conds {
		if c.Command != "" {
			cmds = append(cmds, c.ID+":"+c.Command)
		}
	}
	if len(cmds) > 0 {
		parts = append(parts, "失败条件："+strings.Join(cmds, "；"))
	}
	if auditID != "" {
		parts = append(parts, "证据 "+auditID)
	}
	return strings.Join(parts, " | ")
}
