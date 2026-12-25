// rungovernance.go —— spec.runtime.runGovernance 运行治理配置（issue #270 B1 第一批迁移）。
//
// 用户令（2026-12-05）：「重新梳理 env 和 cmd，该走 scheme 的走 scheme」——run 生命周期
// 治理参数（sweep/限速/nodeExecute 预算/语义 dedup）此前散落 7 个 CORE_* env 散点读，
// 调一个超时要上宿主改 env 重启。本文件把这些行为参数收进 scheme 声明面：
//
//	取值优先级单点：scheme 声明 > 缺省（2026-12-17 用户令：兼容窗口关闭——「没有 env 不读
//	env」，治理参数一律走 scheme 声明；本文件不再读任何 CORE_* env，env 形态作废）。
//	规则依据：rule/backend/env.md R-ENV-1/R-ENV-2（没有 env 不读 env；行为参数=必须 scheme）。
//	热刷新：sweep 循环每轮现读 / allowProduction·stuckTTL 每次受理现读 /
//	nodeExecute 上限每次调用现读——sch.Replace 后下一轮/下一次即生效零重启。
//	例外（装配期读，非热）：ingest.semanticDedup（总线装配一次）——标注见字段注释。
//
// 形态（scheme.yaml runtime.runGovernance 段同源）：
//
//	runGovernance:
//	  sweep:       {apply: false, archiveDays: 0, stuckTTL: 6h}   # apply=true 才真收敛挂起 run；archiveDays=0 关归档
//	  runRate:     {max: 30, window: 1m}                          # 产出限速滑动窗；max<=0=关断
//	  nodeExecute: {timeout: 5m}                                  # 单节点执行预算（run 25673 实证 300s 不够全站审计）
//	  service:     {suspendTimeout: 20m, probeInterval: 5m, budget: {default: 60m, large: 120m, largeFiles: 8, largeMinutes: 60, p75Window: 168h}}
//	               # service 挂起阈值（#79 同值零翻转；声明加大放行长 developer 会话）；
//	               # probeInterval=挂起 pid 探活先行间隔（#337——死会话早于阈值收口）；
//	               # budget=按任务规模分档的会话预算（#363——缺省 60m/大件 120m，
//	               # largeFiles/largeMinutes=规模阈值，p75Window=缺省值推导窗（近 7 天=168h））
//	  ingest:      {semanticDedup: false}                         # #88 Escalate 语义 dedup 总线挂接
//	  judgeOnlyVisibility: default-hidden                         # 仅判定 run 列表默认可见性（proposal
//	                                                              # judge-run-visibility：default-visible=完整列表；
//	                                                              # default-hidden/缺省=控制台默认收起仅判定运行；
//	                                                              # 残缺形态 fail-open 保留记录。无 env 形态）
//	  sprint:      {enabled: false, tickInterval: 5m, fanoutMaxConcurrent: 6}  # #413 第 7 项冲刺模式（enabled=true 时轮间隔 30m→5m、fanout 并发拉到 6；结束翻回 false 恢复既有缺省）
package scheme

import (
	"strconv"
	"strings"
	"time"
)

// RunGovernanceConfig 运行治理生效配置（scheme 声明 > 缺省——2026-12-17 用户令：不读 env）。
type RunGovernanceConfig struct {
	ManualPause, ResumeFailed, ForkRun bool
	// SweepApply 挂起 run 超时收敛是否真写（缺省 false=dry-run 只统计——安全形态）。
	SweepApply bool
	// SweepArchiveDays 终态 run 归档天数（缺省 0，永久保留。仅显式设为正数才清理）。
	SweepArchiveDays int
	// SweepStuckTTL running 态 run 超此时长无推进即 sweep 候选（缺省 6h）。
	SweepStuckTTL time.Duration
	// RunRateMax 产出限速窗口内最多受理 run 数（≤0=关断限速；缺省 30）。
	RunRateMax int
	// RunRateWindow 产出限速滑动窗口（缺省 1m）。
	RunRateWindow time.Duration
	// NodeExecuteTimeout 单节点执行预算（缺省 5m；sweep 放大口径同源 +10m 溢出保险机制）。
	//
	NodeExecuteTimeout time.Duration
	// ServiceSuspendTimeout service 会话挂起阈值（缺省 30m——issue #413 第 3 项：spawn
	// 无完成回执超时缺省 30min；原 #79 缺省 20m，2026-12-07 诊断 run 28540/28541：真在
	// 写码的长 developer 会话（>20m，#324 25 文件双仓 54m 完成）被 20m 挂起闸误收尸、
	// 30m sweep 再终态化，回执/commit 晚到不入账=[zero-commit-gap] 假象——#413 统一放宽）。
	//
	ServiceSuspendTimeout time.Duration
	// ServiceProbeInterval service 挂起 pid 探活先行间隔（#337——service 挂起超此间隔即对
	// 在途启动投影的 pid:<n> 锚探活：死会话提前 service-retry/终态，不再等满 suspendTimeout；
	// 活会话/锚缺席/非 pid 锚=零翻转走既有阈值路径。缺省 5m——死会话重试 <10m 达标）。
	//
	ServiceProbeInterval time.Duration
	// ServiceBudgetDefault 会话预算缺省档（#363——缺省 60m；按近 7 天同族耗时分布 P75 取值，
	// 推导窗=ServiceBudgetP75Window）。service 节点受理时按计划项规模分档；未命中大件档=本值。
	// 与 ServiceSuspendTimeout 分离：后者是失联收尸阈值，前者是任务规模预算——大件不得被固定
	// 预算在 Executing ~55-60m 收割重派（#347/#360 两轮实证）。
	ServiceBudgetDefault time.Duration
	// ServiceBudgetLarge 大件档会话预算（#363——缺省 120m；规模命中 largeFiles/largeMinutes 即本档）。
	//
	ServiceBudgetLarge time.Duration
	// ServiceBudgetLargeFiles 大件判定：计划项 filesTouched 预估数 ≥ 本值（缺省 8；<=0=关断该维度）。
	//
	ServiceBudgetLargeFiles int
	// ServiceBudgetLargeMinutes 大件判定：计划项历史同类耗时/预估分钟 ≥ 本值（缺省 60；<=0=关断该维度）。
	//
	ServiceBudgetLargeMinutes int
	// ServiceBudgetP75Window 缺省预算推导窗（缺省 7 天=168h；声明值仅记口径，运行时不采样——
	// 采样会让缺省随运行数据漂移，调档仍走 scheme 声明）。
	ServiceBudgetP75Window time.Duration
	// IngestSemanticDedup #88 Escalate 语义 dedup 总线挂接（缺省 false=零翻转）。
	// 装配期读一次（总线构造），非热刷新。
	IngestSemanticDedup bool
	// SprintEnabled 冲刺模式总开关（issue #413 第 7 项：workflow run 参数 sprint:true 的
	// scheme 声明形——开启后 gh-issue-trigger 全量重扫轮间隔收窄到 SprintTickInterval、
	// fanout 派发并发上限拉到 SprintFanoutMaxConcurrent；结束回落=声明翻回 false 即恢复
	// 既有 30m 缺省与既有 --fanout-concurrency 值，缺省 false=零翻转不改既有行为面）。
	SprintEnabled bool
	// SprintTickInterval 冲刺期 gh-issue-trigger 轮间隔（缺省 5m；声明值仅收窄不放大——
	// declared interval 更短时以声明为准）。
	SprintTickInterval time.Duration
	// SprintFanoutMaxConcurrent 冲刺期 fanout 派发并发上限（缺省 6；只抬升不收窄——
	// 装配 --fanout-concurrency 已更高时以装配值为准）。
	SprintFanoutMaxConcurrent int
	// JudgeOnlyVisibility 仅判定 run 列表默认可见性（proposal judge-run-visibility——
	// 声明形态 default-hidden | default-visible；缺省空=未配置，控制台默认收起仅判定 run。
	// 声明残缺（非法形态）=读面按 default-visible 处理——fail-open 保留记录，不静默收起。
	// 本字段是控制台视图语义，不是执行预算——不涉 env 形态。
	JudgeOnlyVisibility string
	// AgentCLISessionTimeout agent-cli（openai CLI / ConnectorOps Agent 节点）会话总预算
	// （#544——缺省 6h；invokeContext 与 connectops-codex session.Run 的 15m 固定 deadline
	// 会让 gpt-6.2-sol xhigh 复杂任务在检出+推理中途被掐（run 2249/2310/2331 实证），改由
	// scheme 声明覆盖。connector 侧经 runtime envelope 的 sessionTimeout 字段透传，旧
	// codex-ops 二进制无该字段=零反序列化影响（字段缺省 15m 由旧侧保留——灰度兼容）。
	// 0=回落 connector 侧自身缺省 15m（旧形态）。
	AgentCLISessionTimeout time.Duration
	// AgentCLISuspendTimeout agent-cli 挂起失联收尸阈值（缺省 20m——与 AgentCLISessionTimeout
	// 分离：后者是会话总预算，前者是「无完成回执」的失联判定。会话预算放大后本阈值须同步
	// 放大，否则预算未到点即被收尸重派）。
	AgentCLISuspendTimeout time.Duration
	// AgentCLIReviewTimeout 复核计划（明确任务节点）agent 会话进度超时阈值（#545——缺省 3h）。
	// HasReviewedInputs 的 run 被失联收尸闸豁免（防误杀长会话），但失败回执/失联会话从此
	// 永久挂起（2026-12-25 drama 实证：DSH 闸拒绝在 worker-lock-check 层伪装 failed 回执，
	// 无执行机观察 → 恢复通路全 409，run 挂死一天+）。本阈给这类 run 一条显式失败终态：
	// attempt 锚起 3h 无完成回执 → 失败终态（agentcli-timeout），SystemLoop 恢复通路
	// （PollSystemExit 支持 failed 态）随后接管；终态伴随收口在途启动投影（解单飞锁）。
	AgentCLIReviewTimeout time.Duration
	// SuspendedStallTimeout 挂起停滞兜底闸阈值（缺省 30m——用户裁定 2026-12-09。#544：
	// agent-cli 形态已由分型闸收口不进本闸，但 fanout join 等无主形态的长子链（dev 50m+
	// verify 30m+）仍会被 30m 误杀（run 2287 实证：子链 InSync 收敛前父被 stall 杀）——
	// 声明面放大到 ≥ 最长子链预算；0/负值=走缺省）。
	SuspendedStallTimeout time.Duration
	// DebugFanoutJoin fanout join 诊断日志（runGovernance.debug.fanoutJoin=true 时
	// advance join 判定逐候选打日志；缺省 false=零翻转）。
	DebugFanoutJoin bool
	// DebugSweep sweep 扫描诊断（runGovernance.debug.sweep=true 时库内 status/phase
	// 分布逐轮打印；缺省 false=零翻转）。
	DebugSweep bool
}

// JudgeOnlyCollapse 仅判定 run 是否默认收起（读面单点："" 未配置=default-hidden 语义收起；
// "default-hidden"=收起；"default-visible"=完整列表；其它残缺形态=fail-open 保留记录不收起）。
func (c RunGovernanceConfig) JudgeOnlyCollapse() bool {
	switch c.JudgeOnlyVisibility {
	case "", "default-hidden":
		return true
	default:
		return false
	}
}

// RunGovernanceDefaults scheme 缺省（缺键=本值不发明——与现行为面同值零翻转）。
func RunGovernanceDefaults() RunGovernanceConfig {
	return RunGovernanceConfig{
		ManualPause: true, ResumeFailed: true, ForkRun: true,
		SweepApply:                false,
		SweepArchiveDays:          0,
		SweepStuckTTL:             6 * time.Hour,
		RunRateMax:                30,
		RunRateWindow:             time.Minute,
		NodeExecuteTimeout:        5 * time.Minute,
		ServiceSuspendTimeout:     30 * time.Minute,
		ServiceProbeInterval:      5 * time.Minute,
		ServiceBudgetDefault:      60 * time.Minute,
		ServiceBudgetLarge:        120 * time.Minute,
		ServiceBudgetLargeFiles:   8,
		ServiceBudgetLargeMinutes: 60,
		ServiceBudgetP75Window:    7 * 24 * time.Hour,
		AgentCLISessionTimeout:    6 * time.Hour,
		AgentCLISuspendTimeout:    20 * time.Minute,
		AgentCLIReviewTimeout:     3 * time.Hour,
		SuspendedStallTimeout:     30 * time.Minute,
		SprintEnabled:             false,
		SprintTickInterval:        5 * time.Minute,
		SprintFanoutMaxConcurrent: 6,
	}
}

// RunGovernance 从 spec.runtime.runGovernance 热读生效配置（nil scheme=纯缺省——
// 2026-12-17 用户令「没有 env 不读 env」：本域零 env 读点，env 形态作废）。
func (s *Scheme) RunGovernance() RunGovernanceConfig {
	c := RunGovernanceDefaults()
	if s == nil {
		return c
	}
	// Replace publishes a new spec. Keep this read on one immutable runtime map.
	s.mu.RLock()
	rt, _ := s.Spec.Runtime["runGovernance"].(map[string]any)
	s.mu.RUnlock()
	if rt != nil {
		if m, ok := rt["manualControls"].(map[string]any); ok {
			c.ManualPause = asGovernanceBool(m["pause"], true)
			c.ResumeFailed = asGovernanceBool(m["resumeFailed"], true)
			c.ForkRun = asGovernanceBool(m["fork"], true)
		}
		if m, ok := rt["sweep"].(map[string]any); ok {
			if v, ok := m["apply"]; ok {
				c.SweepApply = asGovernanceBool(v, c.SweepApply)
			}
			if n, ok := governanceInt(m["archiveDays"]); ok {
				c.SweepArchiveDays = n // 0=关归档是合法声明，不收紧兜底
			}
			if d, ok := governanceDuration(m["stuckTTL"]); ok && d > 0 {
				c.SweepStuckTTL = d
			}
		}
		if m, ok := rt["runRate"].(map[string]any); ok {
			if n, ok := governanceInt(m["max"]); ok {
				c.RunRateMax = n // ≤0=关断限速是合法声明
			}
			if d, ok := governanceDuration(m["window"]); ok && d > 0 {
				c.RunRateWindow = d
			}
		}
		if m, ok := rt["nodeExecute"].(map[string]any); ok {
			if d, ok := governanceDuration(m["timeout"]); ok && d > 0 {
				c.NodeExecuteTimeout = d
			}
		}
		if m, ok := rt["service"].(map[string]any); ok {
			if d, ok := governanceDuration(m["suspendTimeout"]); ok && d > 0 {
				c.ServiceSuspendTimeout = d
			}
			if d, ok := governanceDuration(m["probeInterval"]); ok && d > 0 {
				c.ServiceProbeInterval = d
			}
			if bm, ok := m["budget"].(map[string]any); ok {
				if d, ok := governanceDuration(bm["default"]); ok && d > 0 {
					c.ServiceBudgetDefault = d
				}
				if d, ok := governanceDuration(bm["large"]); ok && d > 0 {
					c.ServiceBudgetLarge = d
				}
				if n, ok := governanceInt(bm["largeFiles"]); ok {
					c.ServiceBudgetLargeFiles = n // ≤0=关断该维度是合法声明
				}
				if n, ok := governanceInt(bm["largeMinutes"]); ok {
					c.ServiceBudgetLargeMinutes = n
				}
				if d, ok := governanceDuration(bm["p75Window"]); ok && d > 0 {
					c.ServiceBudgetP75Window = d
				}
			}
		}
		if m, ok := rt["agentCli"].(map[string]any); ok { // #544 agent-cli 会话预算（scheme 单源）
			if d, ok := governanceDuration(m["sessionTimeout"]); ok && d > 0 {
				c.AgentCLISessionTimeout = d
			}
			if d, ok := governanceDuration(m["suspendTimeout"]); ok && d > 0 {
				c.AgentCLISuspendTimeout = d
			}
			if d, ok := governanceDuration(m["reviewTimeout"]); ok && d > 0 { // #545 复核计划进度超时
				c.AgentCLIReviewTimeout = d
			}
		}
		if m, ok := rt["stall"].(map[string]any); ok { // #544 停滞兜底闸阈值（scheme 单源）
			if d, ok := governanceDuration(m["timeout"]); ok && d > 0 {
				c.SuspendedStallTimeout = d
			}
		}
		if m, ok := rt["sprint"].(map[string]any); ok { // #413 第 7 项：冲刺模式运行参数
			if v, ok := m["enabled"]; ok {
				c.SprintEnabled = asGovernanceBool(v, c.SprintEnabled)
			}
			if d, ok := governanceDuration(m["tickInterval"]); ok && d > 0 {
				c.SprintTickInterval = d
			}
			if n, ok := governanceInt(m["fanoutMaxConcurrent"]); ok && n > 0 {
				c.SprintFanoutMaxConcurrent = n
			}
		}
		if m, ok := rt["debug"].(map[string]any); ok { // 诊断开关（诊断形态也是声明面——不读 env）
			if v, ok := m["fanoutJoin"]; ok {
				c.DebugFanoutJoin = asGovernanceBool(v, c.DebugFanoutJoin)
			}
			if v, ok := m["sweep"]; ok {
				c.DebugSweep = asGovernanceBool(v, c.DebugSweep)
			}
		}
		if m, ok := rt["judgeOnlyVisibility"]; ok { // 仅判定 run 列表默认可见性（形态校验在读面 JudgeOnlyCollapse——残缺 fail-open）
			if s, ok := m.(string); ok {
				c.JudgeOnlyVisibility = strings.TrimSpace(s)
			} else {
				c.JudgeOnlyVisibility = "invalid" // 非字符串残形=fail-open 保留记录（不落缺省收起）
			}
		}
		if m, ok := rt["ingest"].(map[string]any); ok {
			if v, ok := m["semanticDedup"]; ok {
				c.IngestSemanticDedup = asGovernanceBool(v, c.IngestSemanticDedup)
			}
		}
	}
	return c
}

// asGovernanceBool 声明形态 bool（true/false/"1"/"0"）；残缺回落传入缺省。
func asGovernanceBool(v any, def bool) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		if b, err := strconv.ParseBool(strings.TrimSpace(t)); err == nil {
			return b
		}
	}
	return def
}

// governanceInt 声明形态 int（int/int64/float64/数字字符串）；残缺 ok=false。
func governanceInt(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case float64:
		return int(t), true
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return n, true
		}
	}
	return 0, false
}

// governanceDuration 声明形态=Go duration 字面量（6h/30m——taskScheduler.leaseTtl 同源）；
// 残缺 ok=false。
func governanceDuration(v any) (time.Duration, bool) {
	if str, ok := v.(string); ok {
		if d, err := time.ParseDuration(strings.TrimSpace(str)); err == nil {
			return d, true
		}
	}
	if d, ok := v.(time.Duration); ok {
		return d, true
	}
	return 0, false
}
