// w7owner_resolve.go —— issue #102 派发执行体 owner 四层兜底解析（纯决策面）。
//
// 背景（issue #102 活体）：DocApplied 命中 `owner:* → owner-workflow` 行后，若 involved 无 owner
// 锚（如 Doc/devops/devops-service-design），执行体解析不出 owner → 事件只被订阅者消费，
// 零 run 静默丢弃。本文件把「派发执行体解析失败一律向上兜底，不得静默终止」落为一条
// **纯函数解析链**，与 hub/run/deliver/wake/advance 零耦合（不改它们一行）：
//
//	第一层 显式 owner        （事件/请求直接携带 owner 锚）           → primary
//	第二层 workflow spec.owner（目标 workflow 对象自声明 spec.owner） → primary
//	第三层 root-agent         （builtinRoot，对齐 scheme route 权威行） → fallback
//	第四层 root-agent 绑定用户（role/global/admin → status.holders[]
//	                          → 用户通知通道；cc 旁路）               → fallback 的 cc 面
//
// 纪律（逐条对齐 issue #102 正文 + 2026-11-29 06:4xZ 回评）：
//  1. 前两层任一命中=primary，不误兜底（有 owner 的 DocApplied 仍走 owner-workflow）；
//  2. 前两层全缺=向上兜底到 root-agent（第三层），FallbackUsed=true、Target=root-agent、
//     DispatchPath=fallback， execution 投影显示真实兜底目标与 wired 接线态（不再只显 unbound）；
//  3. 兜底同时 cc 到 root-agent 绑定用户——解析链写死为
//     `root-agent → role/global/admin → Role.status.holders[] → 用户通知通道`；
//  4. holders 为空或通道未配置=**诚实零外发 + 页面可见**（HonestEmpty=true + Warn 注明），
//     绝不因为兜底就擅自外发，也不静默；
//  5. 第三层 root-agent 不可用（装配层显式关断；builtinRoot 不可删不可停用是缺省）
//     → dead-letter + 显式 Warn，**兜底失败才 dead-letter**，不静默；
//  6. 兜底只发生在派发解析阶段：不改 scheme 事件类型、不改权限模型、不改既有 dispatch 表行。
//
// 装配层（cmd/cored/w7owner_*）负责把文档库/方案/通知配置注入 deps；本包零外部依赖、零 IO、
// 零副作用，go test 与 cored 既有行为面零翻转。
package workflow

import "strings"

// 四层解析依据（OwnerResolution.Basis 词汇；自顶向下首层命中即停）。
const (
	OwnerBasisExplicit  = "explicit"   // 第一层：事件/请求显式 owner
	OwnerBasisSpecOwner = "spec.owner" // 第二层：目标 workflow 的 spec.owner
	OwnerBasisRootAgent = "root-agent" // 第三层：内置 root-agent（builtinRoot）
	OwnerBasisBoundUser = "bound-user" // 第四层：root-agent 绑定用户（通知 cc 面）
	OwnerBasisNone      = "none"       // 全层失败（仅 dead-letter + warn）
)

// dispatchPath 词汇（POST /v1/events 回执与 /v1/triggers 投影消费同一词表，issue #102 要点 3）。
const (
	DispatchPathPrimary    = "primary"
	DispatchPathFallback   = "fallback"
	DispatchPathDeadLetter = "dead-letter"
)

// owner 兜底权威锚（对齐 concepts/agent.md builtinRoot 与 scheme route: root-agent 权威行）。
const (
	OwnerRootAgent = "root-agent"        // 第三层兜底目标（wake.go <p>-agent 前缀 p=root）
	OwnerAdminRole = "role/global/admin" // 第四层绑定角色（builtinRoot 挂 role/global/admin，不可更改）
)

// 层迹 status 词汇（OwnerLayerTrace.Status；轨迹可下钻「谁兜了底、谁缺席」）。
const (
	OwnerLayerHit     = "hit"
	OwnerLayerAbsent  = "absent"
	OwnerLayerSkipped = "skipped"
)

// SpecOwnerResolver 第二层：从目标 workflow 声明读取 spec.owner。
// 装配层用文档库读面实现（Workflow 对象 spec.owner 原文）；nil/未命中=该层缺席，顺延下一层
// （缺口可见不静默）。可选能力接口范式同 SpecResolver——能力增量不破既有契约。
type SpecOwnerResolver interface {
	OwnerOf(workflow string) string
}

// SpecOwnerFunc 函数适配器（装配层零样板）。
type SpecOwnerFunc func(workflow string) string

// OwnerOf 实现 SpecOwnerResolver（nil 函数=空串缺席）。
func (f SpecOwnerFunc) OwnerOf(workflow string) string {
	if f == nil {
		return ""
	}
	return f(workflow)
}

// OwnerDeps 四层解析依赖（装配层注入；nil 层=该层缺席诚实降级，不阻断解析）。
// 全部为函数字段而非接口集合：纯函数解析、调用方可零样板闭包注入、单测可逐层缺席模拟。
type OwnerDeps struct {
	// SpecOwner 第二层解析器（nil=无 spec.owner 面，顺延 root-agent）。
	SpecOwner SpecOwnerResolver
	// RoleHolders 第四层前置：role 名 → status.holders[]（nil=无 Role 读面，绑定用户缺席）。
	// 调用约定：只应传 OwnerAdminRole；返回空=未绑定用户（诚实零外发）。
	RoleHolders func(role string) []string
	// UserChannels 第四层：user → 通知通道列表（nil=无通道配置面，诚实零外发）。
	UserChannels func(user string) []string
	// RootAvailable 第三层可用性：nil=缺省 true（builtinRoot 不可删不可停用）；
	// 显式 false=兜底目标不可用→dead-letter + warn（不静默）。
	RootAvailable func() bool
	// Wired 执行面接线态查询：executor 种类 → bool（nil=全 false 诚实投影）。
	Wired func(executor string) bool
}

// OwnerRequest 一次派发 owner 解析输入（装配层从 TriggerRecord/DispatchDecision 投影）。
type OwnerRequest struct {
	// Involved involvedRef 投影（kind/scope/name；仅作回执可回指，不参与 owner 判定——
	// 本链不靠 involved scope 根猜 owner，那正是 #102 无 owner 静默的根因）。
	Involved string
	// ExplicitOwner 第一层：事件/请求显式携带的 owner 锚（空=缺席）。
	ExplicitOwner string
	// Workflow 第二层：目标 workflow 名（owner-workflow 解析后的锚，如 core-workflow）。
	Workflow string
	// EventType 事件类型（回执/DispatchRequested 投影用）。
	EventType string
	// Executor 主目标执行面（primary 命中时 wired 查询用；兜底命中时按 root-agent 的
	// ExecAgent 面查询——覆盖本字段）。
	Executor string
}

// OwnerLayerTrace 单层解析轨迹（可下钻：哪层命中、哪层缺席、为何跳过）。
type OwnerLayerTrace struct {
	Basis  string `json:"basis"`           // OwnerBasis* 之一
	Value  string `json:"value,omitempty"` // 命中值（缺席层为空）
	Status string `json:"status"`          // hit|absent|skipped
	Note   string `json:"note,omitempty"`  // 缺席/跳过因由（诚实投影）
}

// OwnerResolution 四层兜底解析结果（唯一权威出口；JSON 键可直接挂 /v1/triggers 投影）。
type OwnerResolution struct {
	Owner        string            `json:"owner"`                 // 最终 owner 锚（命中层的值）
	Basis        string            `json:"basis"`                 // 最终依据层（OwnerBasis*）
	FallbackUsed bool              `json:"fallbackUsed"`          // 是否用了兜底（前两层缺= true）
	DispatchPath string            `json:"dispatchPath"`          // primary|fallback|dead-letter
	Target       string            `json:"target"`                // 最终执行目标（owner 锚 / root-agent / dead-letter）
	CC           []string          `json:"cc,omitempty"`          // 兜底 cc：解析出的 holder 列表（未绑定诚实空）
	Channels     []string          `json:"channels,omitempty"`    // 兜底 cc：holder 的通知通道（未配置诚实空）
	HonestEmpty  bool              `json:"honestEmpty,omitempty"` // 绑定用户/通道缺席=诚实零外发仅页面可见
	Wired        bool              `json:"wired"`                 // 最终目标执行面接线态（真实接线，非 unbound 占位）
	Warn         string            `json:"warn,omitempty"`        // 显式告警（零外发言明 / dead-letter 因由）
	Layers       []OwnerLayerTrace `json:"layers,omitempty"`      // 四层轨迹（可下钻兜底路径）
}

// ResolveOwner 四层兜底解析（纯函数，零 IO 零副作用）。
//
// 返回总是携带 Basis/DispatchPath/Target/Wired/Layers——任何路径都不静默：
// 命中层给 primary；前两层缺给 root-agent fallback + 绑定用户 cc；root 不可用给 dead-letter+warn。
func ResolveOwner(req OwnerRequest, deps OwnerDeps) OwnerResolution {
	r := OwnerResolution{Layers: []OwnerLayerTrace{}}

	// 第一层：显式 owner（primary）。
	if v := strings.TrimSpace(req.ExplicitOwner); v != "" {
		r.Owner, r.Basis, r.DispatchPath, r.Target = v, OwnerBasisExplicit, DispatchPathPrimary, v
		r.Layers = append(r.Layers, OwnerLayerTrace{Basis: OwnerBasisExplicit, Value: v, Status: OwnerLayerHit})
		r.Wired = deps.wiredFor(v, req.Executor)
		return r
	}
	r.Layers = append(r.Layers, OwnerLayerTrace{Basis: OwnerBasisExplicit, Status: OwnerLayerAbsent, Note: "事件/请求未携带显式 owner"})

	// 第二层：workflow spec.owner（primary；有 owner 的 DocApplied 不误兜底）。
	if wf := strings.TrimSpace(req.Workflow); wf != "" && deps.SpecOwner != nil {
		if v := strings.TrimSpace(deps.SpecOwner.OwnerOf(wf)); v != "" {
			r.Owner, r.Basis, r.DispatchPath, r.Target = v, OwnerBasisSpecOwner, DispatchPathPrimary, v
			r.Layers = append(r.Layers, OwnerLayerTrace{Basis: OwnerBasisSpecOwner, Value: v, Status: OwnerLayerHit, Note: "workflow=" + wf})
			r.Wired = deps.wiredFor(v, req.Executor)
			return r
		}
	}
	r.Layers = append(r.Layers, OwnerLayerTrace{Basis: OwnerBasisSpecOwner, Status: OwnerLayerAbsent, Note: "目标 workflow 未声明 spec.owner（或解析面缺席）"})

	// 第三层：root-agent 兜底（builtinRoot 缺省可用）。
	r.FallbackUsed = true
	r.DispatchPath = DispatchPathFallback
	if !deps.rootAvailable() {
		// 兜底失败才 dead-letter（显式 warn，不静默）。
		r.Owner, r.Basis, r.Target = "", OwnerBasisNone, DeadLetterRoute
		r.DispatchPath = DispatchPathDeadLetter
		r.Warn = "owner 解析全层失败（显式 owner/spec.owner 缺席，root-agent 兜底不可用）：dead-letter 显式告警，不静默无 run"
		r.Layers = append(r.Layers, OwnerLayerTrace{Basis: OwnerBasisRootAgent, Status: OwnerLayerAbsent, Note: "root-agent 兜底目标不可用"})
		r.Layers = append(r.Layers, OwnerLayerTrace{Basis: OwnerBasisBoundUser, Status: OwnerLayerSkipped, Note: "root-agent 缺席，绑定用户 cc 不适用"})
		r.Wired = deps.wiredFor(DeadLetterRoute, ExecNone)
		return r
	}
	r.Owner, r.Basis, r.Target = OwnerRootAgent, OwnerBasisRootAgent, OwnerRootAgent
	r.Layers = append(r.Layers, OwnerLayerTrace{Basis: OwnerBasisRootAgent, Value: OwnerRootAgent, Status: OwnerLayerHit, Note: "builtinRoot 向上兜底（wake+run 投影）"})

	// 第四层：root-agent 绑定用户（role/global.admin → holders[] → 通道；cc 旁路）。
	holders := deps.holdersOf(OwnerAdminRole)
	if len(holders) == 0 {
		r.HonestEmpty = true
		r.Warn = "root-agent 未绑定用户（role/global/admin.status.holders 为空）：诚实零外发仅页面可见"
		r.Layers = append(r.Layers, OwnerLayerTrace{Basis: OwnerBasisBoundUser, Status: OwnerLayerAbsent, Note: r.Warn})
	} else {
		r.CC = append([]string{}, holders...)
		r.Layers = append(r.Layers, OwnerLayerTrace{Basis: OwnerBasisBoundUser, Value: strings.Join(holders, ","), Status: OwnerLayerHit, Note: "role/global.admin → holders[]"})
		var channels []string
		for _, u := range holders {
			channels = append(channels, deps.channelsOf(u)...)
		}
		channels = dedupeOwnerStrings(channels)
		if len(channels) == 0 {
			r.HonestEmpty = true
			r.Warn = "root-agent 绑定用户未配置任何通知通道：诚实零外发仅页面可见（notification.md 规则 6）"
		} else {
			r.Channels = channels
		}
	}
	// 兜底目标执行面=agent（root-agent），wired 反映真实接线态（非 unbound 占位）。
	r.Wired = deps.wiredFor(OwnerRootAgent, ExecAgent)
	return r
}

// rootAvailable root-agent 兜底可用性（nil=缺省 true：builtinRoot 不可删不可停用）。
func (d OwnerDeps) rootAvailable() bool {
	if d.RootAvailable == nil {
		return true
	}
	return d.RootAvailable()
}

// holdersOf 绑定用户读取（nil 面=空，诚实降级）。
func (d OwnerDeps) holdersOf(role string) []string {
	if d.RoleHolders == nil {
		return nil
	}
	return d.RoleHolders(role)
}

// channelsOf 用户通知通道读取（nil 面=空，诚实降级）。
func (d OwnerDeps) channelsOf(user string) []string {
	if d.UserChannels == nil {
		return nil
	}
	return d.UserChannels(user)
}

// wiredFor 执行面接线态（target 先由 execFor 映射家族，再查 Wired；nil=全 false 诚实投影）。
// primary 命中时 executor 优先取请求声明的主执行面（如 owner-workflow=workflow），
// 兜底/dead-letter 时按 target 家族映射（root-agent→agent）。
func (d OwnerDeps) wiredFor(target, executor string) bool {
	if d.Wired == nil {
		return false
	}
	if executor == "" {
		executor = execFor(target).Executor
	}
	if executor == "" {
		return false
	}
	return d.Wired(executor)
}

// dedupeOwnerStrings 保序去重（通道/holder 折叠，不影响判定，只收敛投影形状）。
func dedupeOwnerStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// DispatchRequestedView 派发请求投影（issue #102「发 DispatchRequested 时带最终 owner 与依据」落点）。
// 装配层把本结构随 DispatchRequested 事件/审批投影一并发出，消费方无需回查 scheme 即知
// 谁执行、依据哪层、是否兜底、绑定用户是否诚实缺席。
type DispatchRequestedView struct {
	Type         string          `json:"type"`
	EventID      string          `json:"eventId,omitempty"`
	Involved     string          `json:"involved"`
	Route        string          `json:"route,omitempty"` // 命中行 route 原文（owner-workflow 等）
	Owner        string          `json:"owner"`           // 最终 owner
	OwnerBasis   string          `json:"ownerBasis"`      // 依据层（explicit/spec.owner/root-agent/none）
	FallbackUsed bool            `json:"fallbackUsed"`
	DispatchPath string          `json:"dispatchPath"`
	Target       string          `json:"target"`
	Exec         ExecutorBinding `json:"exec"` // 最终执行绑定（兜底时=root-agent/agent/wired）
	CC           []string        `json:"cc,omitempty"`
	HonestEmpty  bool            `json:"honestEmpty,omitempty"`
	Warn         string          `json:"warn,omitempty"`
	Resolution   OwnerResolution `json:"resolution"` // 完整四层轨迹（可下钻）
}

// BuildDispatchRequested 由解析结果构造 DispatchRequested 投影（纯映射，零 IO）。
func BuildDispatchRequested(req OwnerRequest, res OwnerResolution, eventID, route string) DispatchRequestedView {
	exec := ExecutorBinding{Executor: execFor(res.Target).Executor, Target: execFor(res.Target).Target, Wired: res.Wired}
	return DispatchRequestedView{
		Type: req.EventType, EventID: eventID, Involved: req.Involved, Route: route,
		Owner: res.Owner, OwnerBasis: res.Basis, FallbackUsed: res.FallbackUsed,
		DispatchPath: res.DispatchPath, Target: res.Target, Exec: exec,
		CC: res.CC, HonestEmpty: res.HonestEmpty, Warn: res.Warn, Resolution: res,
	}
}

// ApprovalOwnerView 审批投影携带的最终 owner 与依据（issue #102「审批时带最终 owner 与依据」落点）。
// 与 DispatchRequestedView 共用同一解析结果——审批与派发不出现两套 owner 口径。
type ApprovalOwnerView struct {
	Owner        string `json:"owner"`
	OwnerBasis   string `json:"ownerBasis"`
	FallbackUsed bool   `json:"fallbackUsed"`
	DispatchPath string `json:"dispatchPath"`
	Reason       string `json:"reason,omitempty"`
}

// ApprovalOwnerOf 由解析结果抽取审批 owner 投影（纯映射）。
func ApprovalOwnerOf(res OwnerResolution) ApprovalOwnerView {
	return ApprovalOwnerView{
		Owner: res.Owner, OwnerBasis: res.Basis, FallbackUsed: res.FallbackUsed,
		DispatchPath: res.DispatchPath, Reason: res.Warn,
	}
}

// OwnerFallbackProjection /v1/triggers(resolve) 追加的 owner 兜底投影（验收 2：
// dispatchPath=fallback ∧ execution.route.target=root-agent ∧ wired=true）。
// 装配层把它作为新载荷键挂到既有 execution 区旁，不改原 DispatchDecision 形状。
type OwnerFallbackProjection struct {
	DispatchPath string          `json:"dispatchPath"`
	Owner        string          `json:"owner"`
	OwnerBasis   string          `json:"ownerBasis"`
	FallbackUsed bool            `json:"fallbackUsed"`
	Execution    ExecutorBinding `json:"execution"` // 最终兜底目标绑定（root-agent/agent/wired=true）
	CC           []string        `json:"cc,omitempty"`
	HonestEmpty  bool            `json:"honestEmpty,omitempty"`
	Warn         string          `json:"warn,omitempty"`
}

// ResolveWithOwner 在 Resolve 决策上追加 owner 兜底投影（纯查询，零事件注入零留痕）。
// 装配层持有 deps；主 agent 可把 apiserver /v1/triggers(resolve) 改为调用本方法——
// 原 DispatchDecision 形状零改动，仅多返回一份 OwnerFallbackProjection 载荷键。
// workflowName=解析后的 workflow 锚（如 core-workflow；空=跳过 spec.owner 层）；
// explicitOwner=事件/请求显式 owner（空=缺席）。
func (h *TriggerHub) ResolveWithOwner(typ, involved, workflowName, explicitOwner string, deps OwnerDeps) (DispatchDecision, OwnerFallbackProjection) {
	d := h.Resolve(typ, involved)
	req := OwnerRequest{
		Involved:      involved,
		ExplicitOwner: explicitOwner,
		Workflow:      workflowName,
		EventType:     typ,
		Executor:      d.Exec.Executor,
	}
	return d, EnrichResolveWithOwner(d, req, deps)
}

// EnrichResolveWithOwner 给既有派发决策追加 owner 兜底投影（纯函数，不改 d）。
// primary 命中：execution 沿用主路 d.Exec；fallback 命中：execution 覆盖为 root-agent 绑定
// （target=root-agent、wired 取解析结果，反映真实接线态）。
func EnrichResolveWithOwner(d DispatchDecision, req OwnerRequest, deps OwnerDeps) OwnerFallbackProjection {
	res := ResolveOwner(req, deps)
	exec := d.Exec
	if res.FallbackUsed {
		exec = ExecutorBinding{Executor: ExecAgent, Target: OwnerRootAgent, Wired: res.Wired}
	}
	return OwnerFallbackProjection{
		DispatchPath: res.DispatchPath, Owner: res.Owner, OwnerBasis: res.Basis,
		FallbackUsed: res.FallbackUsed, Execution: exec, CC: res.CC,
		HonestEmpty: res.HonestEmpty, Warn: res.Warn,
	}
}
