// rungovernance.go —— spec.runtime.runGovernance 运行治理配置（issue #270 B1 第一批迁移）。
//
// 用户令（2026-12-05）：「重新梳理 env 和 cmd，该走 scheme 的走 scheme」——run 生命周期
// 治理参数（sweep/限速/nodeExecute 预算/语义 dedup）此前散落 7 个 CORE_* env 散点读，
// 调一个超时要上宿主改 env 重启。本文件把这些行为参数收进 scheme 声明面：
//
//	取值优先级单点：scheme 声明 > env 兜底 > 缺省（#270 迁移纪律 1——RunGovernance 是
//	唯一解析函数，env 词形只在兼容窗口内做兜底，读点清零后由本函数统一承载）。
//	热刷新：sweep 循环每拍现读 / allowProduction·stuckTTL 每次受理现读 /
//	nodeExecute 上限每次调用现读——sch.Replace 后下一拍/下一次即生效零重启。
//	例外（装配期读，非热）：ingest.semanticDedup（总线装配一次）——标注见字段注释。
//
// 词形（scheme.yaml runtime.runGovernance 段同源）：
//
//	runGovernance:
//	  sweep:       {apply: false, archiveDays: 7, stuckTTL: 6h}   # apply=true 才真收敛挂起 run；archiveDays=0 关归档
//	  runRate:     {max: 30, window: 1m}                          # 产出限速滑动窗；max<=0=关断
//	  nodeExecute: {timeout: 5m}                                  # 单节点执行预算（run 25673 实证 300s 不够全站审计）
//	  service:     {suspendTimeout: 20m, probeInterval: 5m, budget: {default: 60m, large: 120m, largeFiles: 8, largeMinutes: 60, p75Window: 168h}}
//	               # service 挂起阈值（#79 同值零翻转；声明加大放行长 developer 会话）；
//	               # probeInterval=挂起 pid 探活先行间隔（#337——死会话早于阈值收口）；
//	               # budget=按任务规模分档的会话预算（#363——缺省 60m/大件 120m，
//	               # largeFiles/largeMinutes=规模阈值，p75Window=缺省值推导窗（近 7 天=168h））
//	  ingest:      {semanticDedup: false}                         # #88 Escalate 语义 dedup 总线挂接
//	  sprint:      {enabled: false, tickInterval: 5m, fanoutMaxConcurrent: 6}  # #413 第 7 项冲刺模式（enabled=true 时拍间隔 30m→5m、fanout 并发拉到 6；结束翻回 false 恢复既有缺省）
package scheme

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// RunGovernanceConfig 运行治理生效配置（scheme 声明 > env 兜底 > 缺省）。
type RunGovernanceConfig struct {
	// SweepApply 挂起 run 超时收敛是否真写（缺省 false=dry-run 只统计——安全词形）。
	// env 兜底：CORE_SYSTEM_RUN_SWEEP_APPLY=1。
	SweepApply bool
	// SweepArchiveDays 终态 run 归档天数（0=关闭归档；缺省 7）。env 兜底：CORE_SYSTEM_RUN_ARCHIVE_DAYS。
	SweepArchiveDays int
	// SweepStuckTTL running 态 run 超此时长无推进即 sweep 候选（缺省 6h）。env 兜底：CORE_SYSTEM_RUN_STUCK_TTL。
	SweepStuckTTL time.Duration
	// RunRateMax 产出限速窗口内最多受理 run 数（≤0=关断限速；缺省 30）。env 兜底：CORE_SYSTEM_RUN_RATE_MAX。
	RunRateMax int
	// RunRateWindow 产出限速滑动窗口（缺省 1m）。env 兜底：CORE_SYSTEM_RUN_RATE_WINDOW。
	RunRateWindow time.Duration
	// NodeExecuteTimeout 单节点执行预算（缺省 5m；sweep 放大口径同源 +10m 溢出保险丝）。
	// env 兜底：CORE_SYSTEM_NODEEXECUTE_TIMEOUT。
	NodeExecuteTimeout time.Duration
	// ServiceSuspendTimeout service 会话挂起阈值（缺省 30m——issue #413 第 3 项：spawn
	// 无完成回执超时缺省 30min；原 #79 缺省 20m，2026-12-07 诊断 run 28540/28541：真在
	// 写码的长 developer 会话（>20m，#324 25 文件双仓 54m 完成）被 20m 挂起闸误收尸、
	// 30m sweep 再终态化，回执/commit 晚到不入账=[zero-commit-gap] 假象——#413 统一放宽）。
	// env 兜底：CORE_SYSTEM_SERVICE_SUSPEND_TIMEOUT。
	ServiceSuspendTimeout time.Duration
	// ServiceProbeInterval service 挂起 pid 探活先行间隔（#337——service 挂起超此间隔即对
	// 在途拉起投影的 pid:<n> 锚探活：死会话提前 service-retry/终态，不再等满 suspendTimeout；
	// 活会话/锚缺席/非 pid 锚=零翻转走既有阈值路径。缺省 5m——死会话重试 <10m 达标）。
	// env 兜底：CORE_SYSTEM_SERVICE_PROBE_INTERVAL。
	ServiceProbeInterval time.Duration
	// ServiceBudgetDefault 会话预算缺省档（#363——缺省 60m；按近 7 天同族耗时分布 P75 取值，
	// 推导窗=ServiceBudgetP75Window）。service 节点受理时按计划项规模分档；未命中大件档=本值。
	// 与 ServiceSuspendTimeout 分离：后者是失联收尸阈值，前者是任务规模预算——大件不得被固定
	// 预算在 Executing ~55-60m 收割重派（#347/#360 两轮实证）。env 兜底：CORE_SYSTEM_SERVICE_BUDGET_DEFAULT。
	ServiceBudgetDefault time.Duration
	// ServiceBudgetLarge 大件档会话预算（#363——缺省 120m；规模命中 largeFiles/largeMinutes 即本档）。
	// env 兜底：CORE_SYSTEM_SERVICE_BUDGET_LARGE。
	ServiceBudgetLarge time.Duration
	// ServiceBudgetLargeFiles 大件判定：计划项 filesTouched 预估数 ≥ 本值（缺省 8；<=0=关断该维度）。
	// env 兜底：CORE_SYSTEM_SERVICE_BUDGET_LARGE_FILES。
	ServiceBudgetLargeFiles int
	// ServiceBudgetLargeMinutes 大件判定：计划项历史同类耗时/预估分钟 ≥ 本值（缺省 60；<=0=关断该维度）。
	// env 兜底：CORE_SYSTEM_SERVICE_BUDGET_LARGE_MINUTES。
	ServiceBudgetLargeMinutes int
	// ServiceBudgetP75Window 缺省预算推导窗（缺省 7 天=168h；声明值仅记口径，运行时不采样——
	// 采样会让缺省随运行数据漂移，调档仍走 scheme 声明）。env 兜底：CORE_SYSTEM_SERVICE_BUDGET_P75_WINDOW。
	ServiceBudgetP75Window time.Duration
	// IngestSemanticDedup #88 Escalate 语义 dedup 总线挂接（缺省 false=零翻转）。
	// env 兜底：CORE_SYSTEM_SEMANTIC_DEDUP=1。装配期读一次（总线构造），非热刷新。
	IngestSemanticDedup bool
	// SprintEnabled 冲刺模式总开关（issue #413 第 7 项：workflow run 参数 sprint:true 的
	// scheme 声明形——开启后 gh-issue-trigger 全量重扫拍间隔收窄到 SprintTickInterval、
	// fanout 扇出并发上限拉到 SprintFanoutMaxConcurrent；结束回落=声明翻回 false 即恢复
	// 既有 30m 缺省与既有 --fanout-concurrency 值，缺省 false=零翻转不改既有行为面）。
	// env 兜底：CORE_SYSTEM_SPRINT=1。
	SprintEnabled bool
	// SprintTickInterval 冲刺期 gh-issue-trigger 拍间隔（缺省 5m；声明值仅收窄不放大——
	// declared interval 更短时以声明为准）。env 兜底：CORE_SYSTEM_SPRINT_TICK_INTERVAL。
	SprintTickInterval time.Duration
	// SprintFanoutMaxConcurrent 冲刺期 fanout 扇出并发上限（缺省 6；只抬升不收窄——
	// 装配 --fanout-concurrency 已更高时以装配值为准）。env 兜底：CORE_SYSTEM_SPRINT_FANOUT。
	SprintFanoutMaxConcurrent int
}

// RunGovernanceDefaults scheme 缺省（缺键=本值不发明——与现行为面同值零翻转）。
func RunGovernanceDefaults() RunGovernanceConfig {
	return RunGovernanceConfig{
		SweepApply:                false,
		SweepArchiveDays:          7,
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
		SprintEnabled:             false,
		SprintTickInterval:        5 * time.Minute,
		SprintFanoutMaxConcurrent: 6,
	}
}

// RunGovernance 从 spec.runtime.runGovernance 热读生效配置（nil scheme=env 兜底 > 缺省——
// 兼容窗口内 env 词形继续生效；本函数是 #270 B1 七词形的唯一 env 读点）。
func (s *Scheme) RunGovernance() RunGovernanceConfig {
	c := RunGovernanceDefaults()
	if s == nil || s.Spec.Runtime == nil {
		return runGovernanceEnvFallback(c, nil)
	}
	rt, _ := s.Spec.Runtime["runGovernance"].(map[string]any)
	declared := map[string]bool{}
	if rt != nil {
		if m, ok := rt["sweep"].(map[string]any); ok {
			if v, ok := m["apply"]; ok {
				c.SweepApply = asGovernanceBool(v, c.SweepApply)
				declared["sweepApply"] = true
			}
			if n, ok := governanceInt(m["archiveDays"]); ok {
				c.SweepArchiveDays = n // 0=关归档是合法声明，不收紧兜底
				declared["archiveDays"] = true
			}
			if d, ok := governanceDuration(m["stuckTTL"]); ok && d > 0 {
				c.SweepStuckTTL = d
				declared["stuckTTL"] = true
			}
		}
		if m, ok := rt["runRate"].(map[string]any); ok {
			if n, ok := governanceInt(m["max"]); ok {
				c.RunRateMax = n // ≤0=关断限速是合法声明
				declared["rateMax"] = true
			}
			if d, ok := governanceDuration(m["window"]); ok && d > 0 {
				c.RunRateWindow = d
				declared["rateWindow"] = true
			}
		}
		if m, ok := rt["nodeExecute"].(map[string]any); ok {
			if d, ok := governanceDuration(m["timeout"]); ok && d > 0 {
				c.NodeExecuteTimeout = d
				declared["neTimeout"] = true
			}
		}
		if m, ok := rt["service"].(map[string]any); ok {
			if d, ok := governanceDuration(m["suspendTimeout"]); ok && d > 0 {
				c.ServiceSuspendTimeout = d
				declared["svcSuspend"] = true
			}
			if d, ok := governanceDuration(m["probeInterval"]); ok && d > 0 {
				c.ServiceProbeInterval = d
				declared["svcProbe"] = true
			}
			if bm, ok := m["budget"].(map[string]any); ok {
				if d, ok := governanceDuration(bm["default"]); ok && d > 0 {
					c.ServiceBudgetDefault = d
					declared["svcBudgetDefault"] = true
				}
				if d, ok := governanceDuration(bm["large"]); ok && d > 0 {
					c.ServiceBudgetLarge = d
					declared["svcBudgetLarge"] = true
				}
				if n, ok := governanceInt(bm["largeFiles"]); ok {
					c.ServiceBudgetLargeFiles = n // ≤0=关断该维度是合法声明
					declared["svcBudgetLargeFiles"] = true
				}
				if n, ok := governanceInt(bm["largeMinutes"]); ok {
					c.ServiceBudgetLargeMinutes = n
					declared["svcBudgetLargeMinutes"] = true
				}
				if d, ok := governanceDuration(bm["p75Window"]); ok && d > 0 {
					c.ServiceBudgetP75Window = d
					declared["svcBudgetP75Window"] = true
				}
			}
		}
		if m, ok := rt["sprint"].(map[string]any); ok { // #413 第 7 项：冲刺模式运行参数
			if v, ok := m["enabled"]; ok {
				c.SprintEnabled = asGovernanceBool(v, c.SprintEnabled)
				declared["sprintEnabled"] = true
			}
			if d, ok := governanceDuration(m["tickInterval"]); ok && d > 0 {
				c.SprintTickInterval = d
				declared["sprintTick"] = true
			}
			if n, ok := governanceInt(m["fanoutMaxConcurrent"]); ok && n > 0 {
				c.SprintFanoutMaxConcurrent = n
				declared["sprintFanout"] = true
			}
		}
		if m, ok := rt["ingest"].(map[string]any); ok {
			if v, ok := m["semanticDedup"]; ok {
				c.IngestSemanticDedup = asGovernanceBool(v, c.IngestSemanticDedup)
				declared["semanticDedup"] = true
			}
		}
	}
	// env 兜底只补「scheme 未声明」的字段（声明在册=env 不覆盖——scheme > env）。
	return runGovernanceEnvFallback(c, declared)
}

// runGovernanceEnvFallback 兼容窗口 env 兜底（#270 纪律：env 词形在迁移批次内继续生效，
// 下下批删除本函数与 declared 闸；scheme 已声明的字段 env 不覆盖——scheme > env）。
func runGovernanceEnvFallback(c RunGovernanceConfig, declared map[string]bool) RunGovernanceConfig {
	if !declared["sweepApply"] && strings.TrimSpace(os.Getenv("CORE_SYSTEM_RUN_SWEEP_APPLY")) == "1" {
		c.SweepApply = true
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_RUN_ARCHIVE_DAYS")); !declared["archiveDays"] && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.SweepArchiveDays = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_RUN_STUCK_TTL")); !declared["stuckTTL"] && v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.SweepStuckTTL = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_RUN_RATE_MAX")); !declared["rateMax"] && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.RunRateMax = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_RUN_RATE_WINDOW")); !declared["rateWindow"] && v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.RunRateWindow = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_NODEEXECUTE_TIMEOUT")); !declared["neTimeout"] && v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.NodeExecuteTimeout = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SERVICE_SUSPEND_TIMEOUT")); !declared["svcSuspend"] && v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.ServiceSuspendTimeout = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SERVICE_PROBE_INTERVAL")); !declared["svcProbe"] && v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.ServiceProbeInterval = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SERVICE_BUDGET_DEFAULT")); !declared["svcBudgetDefault"] && v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.ServiceBudgetDefault = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SERVICE_BUDGET_LARGE")); !declared["svcBudgetLarge"] && v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.ServiceBudgetLarge = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SERVICE_BUDGET_LARGE_FILES")); !declared["svcBudgetLargeFiles"] && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.ServiceBudgetLargeFiles = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SERVICE_BUDGET_LARGE_MINUTES")); !declared["svcBudgetLargeMinutes"] && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.ServiceBudgetLargeMinutes = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SERVICE_BUDGET_P75_WINDOW")); !declared["svcBudgetP75Window"] && v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.ServiceBudgetP75Window = d
		}
	}
	if !declared["sprintEnabled"] && strings.TrimSpace(os.Getenv("CORE_SYSTEM_SPRINT")) == "1" {
		c.SprintEnabled = true
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SPRINT_TICK_INTERVAL")); !declared["sprintTick"] && v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.SprintTickInterval = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SPRINT_FANOUT")); !declared["sprintFanout"] && v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			c.SprintFanoutMaxConcurrent = n
		}
	}
	if !declared["semanticDedup"] && os.Getenv("CORE_SYSTEM_SEMANTIC_DEDUP") == "1" {
		c.IngestSemanticDedup = true
	}
	return c
}

// asGovernanceBool 声明词形 bool（true/false/"1"/"0"）；残缺回落传入缺省。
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

// governanceInt 声明词形 int（int/int64/float64/数字字符串）；残缺 ok=false。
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

// governanceDuration 声明词形=Go duration 字面量（6h/30m——taskScheduler.leaseTtl 同源）；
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
