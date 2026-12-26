// scheme_tunable.go —— scheme 可调字段读/写面（issue #290；#270 扩入 runGovernance 段）。
//
// 用户令（2026-12-06）：「scheme 中如何修改 6 个核心开发的并发……用浏览器操作」——
// taskScheduler.perService/perRepo/maxConcurrent 这类 scheme 声明自标「可调」的字段，
// 此前只能 ssh 登部署机 sed /home/friddle/core-ops/scheme-runtime.yaml + pkill cored
// 红线重启（#290 背景①）。本面把编辑入口从文件搬到 HTTP：
//
//	GET  /v1/scheme/tunable  白名单字段表 + 当前真实值（d.sch.Spec.Runtime 现读——
//	                         不是 /v1/scheme 的计数投影）+ hotReload 徽标 + writable
//	POST /v1/scheme/tunable  {values:{taskScheduler:{…}, runGovernance:{"sweep.apply":…}},
//	                         fieldManager, reasonRef, designAck}
//	                         白名单+类型/越界 400 → 写前备份（src+.bak-<ts>）→
//	                         YAML map 精改（只动白名单叶子）→ 原子写（tmp→
//	                         scheme.LoadFile 契约校验→rename）→ 回读校验逐字段比对 →
//	                         sch.Replace 内存热刷新（热字段下一轮/下一次现读生效零重启）
//
// #270 B1 扩展：白名单从单段 taskScheduler 泛化为「runtime 下的声明段+点路径叶子」
// （runGovernance.sweep.apply 等 7 键）——白名单字段带 Section+LeafPath，精改/回读按段通用化；
// 形态/校验规则不变（bool/int/duration，越界 400）。
//
// 只读部署（applier 缺席 / scheme 来源文件缺席）= 405 带「只读」形态，不静默。
//
// 关键坑（前次实现踩过）：runtime 段在 **spec.runtime** 之下（Scheme spec 契约，读面
// Spec.Runtime 同源）——写顶层 runtime 会造幽灵段、回读校验恒不符。本实现的 YAML 精改
// 走 yaml.Node 树：根→spec→runtime→<段>→<子段…> 逐层定位（缺席则建），只覆盖白名单叶子，
// 其余声明（注释/键序/无关段）原样保留。
package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"gopkg.in/yaml.v3"
)

// tunableField 白名单字段描述行（GET 投影的 fields 数组元素）。
type tunableField struct {
	Path      string   `json:"path"`           // 全路径（spec.runtime 前缀在读面省略，形态 taskScheduler.x / runGovernance.sweep.apply）
	Section   string   `json:"-"`              // runtime 下声明段名（Spec.Runtime 键=YAML 精改第一层）
	LeafPath  string   `json:"-"`              // 段内点路径（"sweep.apply"——YAML 精改/回读导航）
	Type      string   `json:"type"`           // bool|int|duration|enum
	Enum      []string `json:"enum,omitempty"` // enum 型合法形态集（白名单外值 400 拒收）
	Min       *int     `json:"min,omitempty"`  // int 型下界（#290 taskScheduler 白名单统一 Min=1）
	HotReload bool     `json:"hotReload"`      // true=消费点每轮/每次现读，Replace 后下一轮生效零重启
	Desc      string   `json:"desc"`           // 中文说明（与 scheme.yaml runtime 注释同源）
}

// tunableTaskSchedulerFields #290 可调字段白名单（唯一权威——写面只认这些叶子，
// 其余键一律 400 拒收；顺序即 GET 投影顺序）。
func tunableTaskSchedulerFields() []tunableField {
	one := 1
	return []tunableField{
		{Path: "taskScheduler.enabled", Section: "taskScheduler", LeafPath: "enabled", Type: "bool", HotReload: true,
			Desc: "任务调度器总开关（缺省 false=关断是缺省行为面；开/关下一轮生效零重启）"},
		{Path: "taskScheduler.maxConcurrent", Section: "taskScheduler", LeafPath: "maxConcurrent", Type: "int", Min: &one, HotReload: true,
			Desc: "全局并发上限（6 个核心开发的并发把总闸——#290 实操 10→14）"},
		{Path: "taskScheduler.perService", Section: "taskScheduler", LeafPath: "perService", Type: "int", Min: &one, HotReload: true,
			Desc: "同服务并发上限（键=scopeRef 归一——#290 实操 6→10）"},
		{Path: "taskScheduler.perRepo", Section: "taskScheduler", LeafPath: "perRepo", Type: "int", Min: &one, HotReload: true,
			Desc: "同仓并发上限（键=touches.repos；缺省 1=串行——#290 实操 6→10）"},
		{Path: "taskScheduler.maxAttempts", Section: "taskScheduler", LeafPath: "maxAttempts", Type: "int", Min: &one, HotReload: true,
			Desc: "失败重试上限（超限=failed）"},
	}
}

// tunableRunGovernanceFields #270 B1 运行治理可调字段（spec.runtime.runGovernance 段——
// scheme 声明 > env 兜底 > 缺省，形态见 scheme.RunGovernance 单点——2026-12-17 起零 env 读点）。
func tunableRunGovernanceFields() []tunableField {
	zero := 0
	return []tunableField{
		{Path: "runGovernance.sweep.apply", Section: "runGovernance", LeafPath: "sweep.apply", Type: "bool", HotReload: true,
			Desc: "挂起 run 超时收敛是否真写（缺省 false=dry-run 只统计——安全形态）"},
		{Path: "runGovernance.sweep.archiveDays", Section: "runGovernance", LeafPath: "sweep.archiveDays", Type: "int", Min: &zero, HotReload: true,
			Desc: "终态 Run 默认保留（0）。正数表示按启动时间清理终态 Run 及其专属任务资源的天数"},
		{Path: "runGovernance.sweep.stuckTTL", Section: "runGovernance", LeafPath: "sweep.stuckTTL", Type: "duration", HotReload: true,
			Desc: "running 态 run 超此时长无推进即 sweep 候选（缺省 6h；Go duration 形态。2026-12-17 起 env 形态作废）"},
		{Path: "runGovernance.runRate.max", Section: "runGovernance", LeafPath: "runRate.max", Type: "int", Min: &zero, HotReload: true,
			Desc: "产出限速窗口内最多受理 run 数（0=关断限速；缺省 30。2026-12-17 起 env 形态作废）"},
		{Path: "runGovernance.runRate.window", Section: "runGovernance", LeafPath: "runRate.window", Type: "duration", HotReload: true,
			Desc: "产出限速滑动窗口（缺省 1m；Go duration 形态。2026-12-17 起 env 形态作废）"},
		{Path: "runGovernance.nodeExecute.timeout", Section: "runGovernance", LeafPath: "nodeExecute.timeout", Type: "duration", HotReload: true,
			Desc: "单节点执行预算（缺省 5m——page-audit 全站审计实测远超 300s，run 25673 实证）"},
		{Path: "runGovernance.agentCli.sessionTimeout", Section: "runGovernance", LeafPath: "agentCli.sessionTimeout", Type: "duration", HotReload: true,
			Desc: "agent-cli（ConnectorOps Agent 节点）会话总预算（缺省 6h；经 runtime envelope 透传 connectops-codex——#544 原 15m 固定值把 gpt-6.2-sol xhigh 复杂任务在检出/推理中途掐死，run 2249/2310/2331 实证。声明残缺/缺席=回落 connector 自身 15m）"},
		{Path: "runGovernance.agentCli.suspendTimeout", Section: "runGovernance", LeafPath: "agentCli.suspendTimeout", Type: "duration", HotReload: true,
			Desc: "agent-cli 挂起失联收尸阈值（缺省 20m——与 sessionTimeout 分离：会话预算放大后本阈值须同步放大，否则预算未到点即被收尸重派）"},
		{Path: "runGovernance.stall.timeout", Section: "runGovernance", LeafPath: "stall.timeout", Type: "duration", HotReload: true,
			Desc: "挂起停滞兜底闸阈值（缺省 30m——agent-cli 形态已由分型闸收口不进本闸；fanout join 等无主形态的长子链仍受本闸，须 ≥ 最长子链预算。run 2287 实证：子链 InSync 收敛前父被 stall 杀）"},
		{Path: "runGovernance.judgeOnlyVisibility", Section: "runGovernance", LeafPath: "judgeOnlyVisibility", Type: "enum",
			Enum: []string{"default-hidden", "default-visible"}, HotReload: true,
			Desc: "仅判定 run 列表默认可见性（default-visible=完整列表；default-hidden/未配置=控制台默认收起仅判定运行；残缺形态 fail-open 保留记录。proposal judge-run-visibility）"},
		{Path: "runGovernance.debug.fanoutJoin", Section: "runGovernance", LeafPath: "debug.fanoutJoin", Type: "bool", HotReload: false,
			Desc: "fanout join 诊断日志（2026-12-17 env 形态 CORE_SYSTEM_FANOUT_JOIN_DEBUG 作废——声明面单源；装配期注入，改后需重启）"},
		{Path: "runGovernance.debug.sweep", Section: "runGovernance", LeafPath: "debug.sweep", Type: "bool", HotReload: false,
			Desc: "sweep 扫描诊断（status/phase 分布逐轮打印；env 形态 CORE_SYSTEM_RUN_SWEEP_DEBUG 作废——声明面单源；装配期注入，改后需重启）"},
		{Path: "runGovernance.ingest.semanticDedup", Section: "runGovernance", LeafPath: "ingest.semanticDedup", Type: "bool", HotReload: false,
			Desc: "#88 Escalate 语义 dedup 总线挂接（缺省 false=零翻转。装配期读一次，改后需重启——非热字段如实标注。2026-12-17 起 env 形态作废）"},
	}
}

// tunableSchedulerFields #270 B2 调度巡逻可调字段（spec.runtime.scheduler 段——全部
// 装配期读一次，改后需重启，hotReload:false 如实标注）。
func tunableSchedulerFields() []tunableField {
	one := 1
	return []tunableField{
		{Path: "scheduler.reconcileInterval", Section: "scheduler", LeafPath: "reconcileInterval", Type: "duration", HotReload: false,
			Desc: "定时巡检事件源间隔（0=关断；兼容 flag --reconcile-interval）"},
		{Path: "scheduler.advanceInterval", Section: "scheduler", LeafPath: "advanceInterval", Type: "duration", HotReload: false,
			Desc: "run 相位异步推进间隔（0=关断；兼容 flag --advance-interval）"},
		{Path: "scheduler.autoAudit.interval", Section: "scheduler", LeafPath: "autoAudit.interval", Type: "duration", HotReload: false,
			Desc: "预备器巡检作业间隔（0=关断；兼容 flag --auto-audit-interval）"},
		{Path: "scheduler.autoAudit.max", Section: "scheduler", LeafPath: "autoAudit.max", Type: "int", Min: &one, HotReload: false,
			Desc: "单轮巡检最多提交 issue 条数（兼容 flag --auto-audit-max）"},
		{Path: "scheduler.autoAudit.minCount", Section: "scheduler", LeafPath: "autoAudit.minCount", Type: "int", Min: &one, HotReload: false,
			Desc: "同类样本成项门槛（兼容 flag --auto-audit-min-count）"},
		{Path: "scheduler.autoAudit.dedup", Section: "scheduler", LeafPath: "autoAudit.dedup", Type: "duration", HotReload: false,
			Desc: "同签名去重窗口（兼容 flag --auto-audit-dedup）"},
		{Path: "scheduler.autoAudit.repo", Section: "scheduler", LeafPath: "autoAudit.repo", Type: "string", HotReload: false,
			Desc: "预备 issue 目标仓名（兼容 flag --auto-audit-repo）"},
		{Path: "scheduler.autoAudit.owner", Section: "scheduler", LeafPath: "autoAudit.owner", Type: "string", HotReload: false,
			Desc: "预备 issue 目标 org（兼容 flag --auto-audit-owner）"},
		{Path: "scheduler.autoAudit.publish", Section: "scheduler", LeafPath: "autoAudit.publish", Type: "bool", HotReload: false,
			Desc: "实际发送后发布 GhIssueEvent 预备批次事件（兼容 flag --auto-audit-publish）"},
		{Path: "scheduler.autoAudit.dryRun", Section: "scheduler", LeafPath: "autoAudit.dryRun", Type: "bool", HotReload: false,
			Desc: "草稿模式 true=不写 GitHub（兼容 flag --auto-audit-dry-run）"},
		{Path: "scheduler.autoAudit.state", Section: "scheduler", LeafPath: "autoAudit.state", Type: "string", HotReload: false,
			Desc: "seen 去重状态文件绝对路径——宿主部署事实，公开模板只落占位符 [runtime-only]（兼容 flag --auto-audit-state）"},
	}
}

// tunableSessionWatchFields #270 B2 会话活性可调字段（spec.runtime.sessionWatch 段）。
func tunableSessionWatchFields() []tunableField {
	one := 1
	return []tunableField{
		{Path: "sessionWatch.interval", Section: "sessionWatch", LeafPath: "interval", Type: "duration", HotReload: false,
			Desc: "会话活性 watchdog 扫描轮间隔（0=关断；兼容 flag --session-watch-interval）"},
		{Path: "sessionWatch.heartbeat", Section: "sessionWatch", LeafPath: "heartbeat", Type: "duration", HotReload: false,
			Desc: "底层心跳事件源轮间隔（0=关断；兼容 flag --heartbeat-interval / env CORE_SYSTEM_HEARTBEAT_INTERVAL）"},
		{Path: "sessionWatch.stallThreshold", Section: "sessionWatch", LeafPath: "stallThreshold", Type: "duration", HotReload: false,
			Desc: "会话停滞判定阈值（兼容 flag --stall-threshold）"},
		{Path: "sessionWatch.healRetryLimit", Section: "sessionWatch", LeafPath: "healRetryLimit", Type: "int", Min: &one, HotReload: false,
			Desc: "同会话连续自愈无效升级阈值（兼容 flag --heal-retry-limit）"},
		{Path: "sessionWatch.healWord", Section: "sessionWatch", LeafPath: "healWord", Type: "string", HotReload: false,
			Desc: "自愈第一动作注入词（兼容 flag --self-heal-word）"},
	}
}

// tunableNotifyFacesFields #270 B3/B5 通知面与能力开关可调字段（全部装配期读一次，
// hotReload:false 如实标注）。
func tunableNotifyFacesFields() []tunableField {
	one := 1
	return []tunableField{
		{Path: "notify.dedupWindow", Section: "notify", LeafPath: "dedupWindow", Type: "duration", HotReload: false,
			Desc: "通知去重窗口（兼容 flag --notify-dedup-window）"},
		{Path: "notify.minLevel", Section: "notify", LeafPath: "minLevel", Type: "string", HotReload: false,
			Desc: "通知等级下限（空=不过滤；兼容 flag --notify-min-level）"},
		{Path: "notify.pushEvents", Section: "notify", LeafPath: "pushEvents", Type: "string", HotReload: false,
			Desc: "用户推送白名单逗号清单（空=默认不推送）"},
		{Path: "notify.wake.cooldown", Section: "notify", LeafPath: "wake.cooldown", Type: "duration", HotReload: false,
			Desc: "唤醒点火节流（0=关闭）"},
		{Path: "notify.wake.types", Section: "notify", LeafPath: "wake.types", Type: "string", HotReload: false,
			Desc: "唤醒启动白名单逗号清单（空=回退 eventTypes[].wake）"},
		{Path: "metrics.source", Section: "metrics", LeafPath: "source", Type: "bool", HotReload: false,
			Desc: "metrics 阈值事件桥（兼容 flag --metrics-source）"},
		{Path: "metrics.window", Section: "metrics", LeafPath: "window", Type: "duration", HotReload: false,
			Desc: "MetricsInfo 数据面采样窗口（兼容 flag --metrics-window）"},
		{Path: "ghIssueWatch.watchSource", Section: "ghIssueWatch", LeafPath: "watchSource", Type: "bool", HotReload: false,
			Desc: "connector watch 事件桥（兼容 flag --watch-source）"},
		{Path: "ghIssueWatch.perPage", Section: "ghIssueWatch", LeafPath: "perPage", Type: "int", Min: &one, HotReload: false,
			Desc: "issue 扫描单页条数（兼容 flag --issuescan-per-page）"},
		{Path: "outbound.timeout", Section: "outbound", LeafPath: "timeout", Type: "duration", HotReload: false,
			Desc: "单次出站超时（兼容 flag --outbound-timeout）"},
		{Path: "pageAudit.evidenceDir", Section: "pageAudit", LeafPath: "evidenceDir", Type: "string", HotReload: false,
			Desc: "审计证据目录——宿主部署事实，公开模板只落占位符 [runtime-only]"},
		{Path: "connectops.run", Section: "connectops", LeafPath: "run", Type: "string", HotReload: false,
			Desc: "交付类执行面挂接开关 on|off"},
		{Path: "nodeExecute.run", Section: "nodeExecute", LeafPath: "run", Type: "string", HotReload: false,
			Desc: "nodeExecute 执行单元挂接开关 on|off"},
	}
}

// tunablePageAuditFields pageAudit 段可调字段（独立组——POST 按段收值，组内段必须同段）。
func tunablePageAuditFields() []tunableField {
	one := 1
	return []tunableField{
		{Path: "pageAudit.evidenceDir", Section: "pageAudit", LeafPath: "evidenceDir", Type: "string", HotReload: false,
			Desc: "审计证据目录——宿主部署事实，公开模板只落占位符 [runtime-only]（2026-12-17 env 形态 CORE_SYSTEM_PAGE_AUDIT_DIR 作废）"},
		{Path: "pageAudit.maxChrome", Section: "pageAudit", LeafPath: "maxChrome", Type: "int", Min: &one, HotReload: true,
			Desc: "chrome 并发闸上限（issue #362 chromium 风暴闸；缺省 2；env 形态 CORE_SYSTEM_PAGEAUDIT_MAX_CHROME 作废——声明面单源，ApplyScheme 热刷新）"},
	}
}

// tunableApprovalInnerFields #270 B4 审批/内判可调字段（approval 段装配期读一次
// hotReload:false；innerJudge 段每次判决现读=热）。
func tunableApprovalInnerFields() []tunableField {
	return []tunableField{
		{Path: "approval.timeout", Section: "approval", LeafPath: "timeout", Type: "duration", HotReload: false,
			Desc: "审批挂起超时全局缺省 TTL（workflow 级 approval 声明可逐锚覆盖；兼容 flag --approval-timeout）"},
		{Path: "approval.proposalAutoApprove", Section: "approval", LeafPath: "proposalAutoApprove", Type: "string", HotReload: false,
			Desc: "Proposal 低危自动批准分流 priority 逗号清单（空=全人审；兼容 flag --proposal-auto-approve）"},
		{Path: "innerJudge.agent", Section: "innerJudge", LeafPath: "agent", Type: "string", HotReload: true,
			Desc: "判决内置 agent 声明名（每次判决现读）"},
		{Path: "innerJudge.timeout", Section: "innerJudge", LeafPath: "timeout", Type: "duration", HotReload: true,
			Desc: "单次判决调用独立超时（每次判决现读）"},
	}
}

// schemeTunableWhitelist 全量白名单（#290 taskScheduler + #270 B1 runGovernance + B2
// scheduler/sessionWatch + B3/B5 notify/metrics/ghIssueWatch/outbound/pageAudit/connectops/
// nodeExecute——顺序即 GET 投影顺序）。
func schemeTunableWhitelist() []tunableField {
	all := tunableTaskSchedulerFields()
	all = append(all, tunableRunGovernanceFields()...)
	all = append(all, tunableSchedulerFields()...)
	all = append(all, tunableSessionWatchFields()...)
	all = append(all, tunableNotifyFacesFields()...)
	all = append(all, tunablePageAuditFields()...)
	all = append(all, tunableApprovalInnerFields()...)
	all = append(all, tunableVerifyFields()...)
	all = append(all, tunableAssistanceFields()...)
	all = append(all, tunablePoolFields()...)
	all = append(all, tunableSystemTreeFields()...)
	all = append(all, tunableDocHierarchyFields()...)
	return append(all, tunableSurfacesFields()...)
}

// tunableAssistanceFields 系统协助配置（spec.runtime.assistance——每次受理现读）。
func tunableAssistanceFields() []tunableField {
	one := 1
	return []tunableField{
		{Path: "assistance.maxVersion", Section: "assistance", LeafPath: "maxVersion", Type: "int", Min: &one, HotReload: true,
			Desc: "协助版本上限（超出即阻塞并说明原因，不回绕；缺省 100）"},
		{Path: "assistance.autoApprove", Section: "assistance", LeafPath: "autoApprove", Type: "bool", HotReload: true,
			Desc: "协助计划是否自动全部通过（缺省 false：沿用既有审批流；开启后复用审批账与 ApprovalGranted 事件）"},
	}
}

// tunableVerifyFields #274 verify 报告输出声明可调字段（spec.runtime.verify 段——
// 每次审计/汇总现读热刷新；形态见 scheme.VerifyOutput，pageaudit 只收解析产物）。
func tunableVerifyFields() []tunableField {
	return []tunableField{
		{Path: "verify.report.write", Section: "verify", LeafPath: "report.write", Type: "bool", HotReload: true,
			Desc: "page-audit/run 是否落 VerifyReport 对象（false=只产出不入库；缺省 true=留痕投影照旧）"},
		{Path: "verify.report.name", Section: "verify", LeafPath: "report.name", Type: "string", HotReload: true,
			Desc: "VerifyReport 幂等命名形态（{run} 占位展开；缺省 verify-report-run{run}）"},
		{Path: "verify.plan.write", Section: "verify", LeafPath: "plan.write", Type: "bool", HotReload: true,
			Desc: "page-audit/triage 是否落 WorkflowPlan 对象（false=只回 decision 词；缺省 true）"},
		{Path: "verify.plan.name", Section: "verify", LeafPath: "plan.name", Type: "string", HotReload: true,
			Desc: "WorkflowPlan 幂等命名形态（缺省 plan-run{run}）"},
	}
}

// tunableSystemTreeFields 系统树层级上限（spec.runtime.systemTree.maxDepth——
// 系统树 parent/child 深度，根=1，默认 6；写 ServiceDesc 准入与图投影现读）。
func tunableSystemTreeFields() []tunableField {
	one := 1
	return []tunableField{
		{Path: "systemTree.maxDepth", Section: "systemTree", LeafPath: "maxDepth", Type: "int", Min: &one, HotReload: true,
			Desc: "系统树 parent/child 最大层级（根=1，缺省 6；覆盖后代继承关系，写 ServiceDesc 与系统图实时生效）"},
	}
}

// tunableDocHierarchyFields 系统内设计文档层级上限（spec.runtime.docHierarchy.maxDepth——
// 文档 parentRef 深度，根=1，默认 6；docrepo 写入现读）。
func tunableDocHierarchyFields() []tunableField {
	one := 1
	return []tunableField{
		{Path: "docHierarchy.maxDepth", Section: "docHierarchy", LeafPath: "maxDepth", Type: "int", Min: &one, HotReload: true,
			Desc: "系统内设计文档 parentRef 最大层级（根=1，缺省 6；docrepo 写入现读）"},
	}
}

// tunablePoolFields 池巡检段可调字段（spec.runtime.pool——巡检循环每轮现读，
// Replace 后下一轮生效零重启）。
func tunablePoolFields() []tunableField {
	return []tunableField{
		{Path: "pool.statusCheckInterval", Section: "pool", LeafPath: "statusCheckInterval", Type: "duration", HotReload: true,
			Desc: "全局 Pool 成员状态巡检周期（成员类型实现状态复查接口才复查；缺省关断=观察只随真实调用更新；每轮复查距上次观察满 healthPolicy.unhealthyAfter 的异常成员，成功即回池——docs/model-providers.md §池成员状态巡检）"},
	}
}

// schemeTunableGet GET /v1/scheme/tunable：白名单字段表 + 当前真实值投影。
// 当前值从 d.sch.Spec.Runtime 现读（与 scheduler.ConfigOf/scheme.RunGovernance 同一读面
// 同源），缺席字段=null 。writable=false 时明示原因（只读部署不静默）。
func schemeTunableGet(d *deps, w http.ResponseWriter) {
	fields := schemeTunableWhitelist()
	values := map[string]any{}
	for _, f := range fields {
		sec, _ := values[f.Section].(map[string]any)
		if sec == nil {
			sec = map[string]any{}
			values[f.Section] = sec
		}
		sec[f.LeafPath] = tunableCoerce(tunableRuntimeLookup(d.sch, f.Section, f.LeafPath), f)
	}
	writable, reason := schemeTunableWritable(d)
	resp := map[string]any{
		"fields":    fields,
		"values":    values,
		"hotReload": true, // 白名单主体 hot：调度器每轮 ConfigOf / 运行治理每轮 RunGovernance 现读，Replace 后下一轮生效零重启（非热字段在 fields[].hotReload=false 逐字段如实标注）
		"writable":  writable,
	}
	if !writable {
		resp["readOnlyReason"] = reason
	}
	if d.sch.Source != "" {
		resp["source"] = d.sch.Source
	}
	writeJSON(w, http.StatusOK, resp)
}

// tunableRuntimeLookup 从 Spec.Runtime[section] 按点路径逐层取叶值（缺席=nil）。
func tunableRuntimeLookup(s *scheme.Scheme, section, leafPath string) any {
	if s == nil {
		return nil
	}
	cur, _ := s.Spec.Runtime[section]
	for _, seg := range strings.Split(leafPath, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[seg]
	}
	return cur
}

// tunableCoerce 把声明原值按白名单类型收敛（JSON 投影友好：int 收敛为 int、bool 收敛
// 为 bool、duration 收敛为形态字符串；缺席/类型残缺=nil ）。
func tunableCoerce(v any, f tunableField) any {
	switch f.Type {
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return nil
		}
		return b
	case "int":
		switch n := v.(type) {
		case int:
			return n
		case int64:
			return int(n)
		case float64:
			return int(n)
		}
		return nil
	case "string":
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		return nil
	case "duration":
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			if _, err := time.ParseDuration(strings.TrimSpace(s)); err == nil {
				return strings.TrimSpace(s)
			}
		}
		return nil
	case "enum":
		if s, ok := v.(string); ok && slices.Contains(f.Enum, strings.TrimSpace(s)) {
			return strings.TrimSpace(s)
		}
		return nil
	}
	return nil
}

// schemeTunableWritable 写能力判据：applier 在册（--allow-apply）且 scheme 来源文件
// 在册（--scheme 装载——LoadFile 会填 Source；纯内存 scheme 无落盘目标=不可写）。
// 不可写时返回原因形态（405 与 GET readOnlyReason 同源，不静默）。
func schemeTunableWritable(d *deps) (bool, string) {
	if d.applier == nil {
		return false, "只读部署：写面未开启（cored 缺 --allow-apply）"
	}
	if d.sch.Source == "" {
		return false, "只读部署：scheme 无落盘来源文件（非 --scheme 文件装载），无可改目标"
	}
	return true, ""
}

// schemeTunablePostBody POST 请求体（#290 形态：values.<段> 只收白名单叶子；#270 扩入
// runGovernance 段——键=段内点路径，如 {"sweep.apply": true}）。
type schemeTunablePostBody struct {
	// Values 段名→(叶子点路径→值)——白名单校验只认 schemeTunableWhitelist 全表叶子。
	Values       map[string]map[string]any `json:"values"`
	FieldManager string                    `json:"fieldManager"`
	ReasonRef    string                    `json:"reasonRef"`
	// DesignAck design 先行闸回执（issue #277 C：scheme 字段改动默认必须先触发改设计文档）。
	// true=调用方确认已先落设计文档（concepts/scheme.md——scheme 结构变更的设计真源）；
	// 缺省 false=写面 409 拒绝（reason=design-first），前端带「设计先行」确认形态回显。
	DesignAck bool `json:"designAck"`
}

// schemeTunablePost POST /v1/scheme/tunable：白名单校验 → 备份 → YAML 精改 → 原子写 →
// 回读校验 → Replace 热刷新。任一环失败原文件不动、错误词面可见。
func schemeTunablePost(d *deps, w http.ResponseWriter, r *http.Request) {
	if writable, reason := schemeTunableWritable(d); !writable {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": reason + "——scheme 可调字段写面拒绝（issue #290）"})
		return
	}
	var body schemeTunablePostBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON: " + err.Error()})
		return
	}
	// ① 白名单+类型/越界校验（任一违规=400，原文件不动）。按段收值：section→(leafPath→值)。
	type change struct {
		field tunableField
		value any
	}
	submitted := body.Values
	changes := map[string]change{}
	empty := len(submitted) == 0
	groups := [][]tunableField{tunableTaskSchedulerFields(), tunableRunGovernanceFields(),
		tunableSchedulerFields(), tunableSessionWatchFields(), tunableNotifyFacesFields(),
		tunableApprovalInnerFields(), tunableVerifyFields(), tunableAssistanceFields(), tunablePoolFields(),
		tunableSystemTreeFields(), tunableDocHierarchyFields()}
	for _, fields := range groups {
		sec := submitted[fields[0].Section]
		if len(sec) == 0 {
			continue
		}
		empty = false
		whitelist := map[string]tunableField{}
		for _, f := range fields {
			whitelist[f.LeafPath] = f
		}
		for k, v := range sec {
			f, ok := whitelist[k]
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("字段 %s.%s 不在可调白名单（全表白名单见 GET /v1/scheme/tunable）", f0(fields), k)})
				return
			}
			cv, err := tunableCheck(v, f)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("字段 %s 校验失败: %v", f.Path, err)})
				return
			}
			changes[f.LeafPath+"\x00"+f.Section] = change{field: f, value: cv}
		}
	}
	if empty {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "values 为空——无可应用变更（只 POST 变更字段）"})
		return
	}
	// design 先行闸（issue #277 C）：scheme 字段改动前必须先落设计文档——designAck=false
	// =写面 409（405/400 形态判据优先；设计文档锚=concepts/scheme.md，编辑走 /v1/design-docs apply 面）。
	if !body.DesignAck {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     "design 先行：scheme 字段改动默认必须先触发改设计文档（concepts/scheme.md）——确认后随请求带 designAck=true 重放",
			"reason":    "design-first",
			"designDoc": map[string]any{"repo": "core_design", "path": "concepts/scheme.md"},
		})
		return
	}
	// ② 读原文 → ③ YAML Node 树精改（只动白名单叶子，注释/键序/无关段保留）。
	src := d.sch.Source
	raw, err := os.ReadFile(src)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "读取 scheme 来源文件失败: " + err.Error()})
		return
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "scheme 来源文件 YAML 解析失败（不改动）: " + err.Error()})
		return
	}
	bySec := map[string]map[string]any{} // section→leafPath→值
	for _, c := range changes {
		m := bySec[c.field.Section]
		if m == nil {
			m = map[string]any{}
			bySec[c.field.Section] = m
		}
		m[c.field.LeafPath] = c.value
	}
	if err := tunablePatchRuntimeSections(&doc, bySec); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "scheme YAML 精改失败（不改动）: " + err.Error()})
		return
	}
	patched, err := yaml.Marshal(&doc)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "scheme YAML 再序列化失败（不改动）: " + err.Error()})
		return
	}
	// ④ 写前备份（src+.bak-<ts>；备份失败=中止，原文件不动）。
	bak := src + ".bak-" + time.Now().UTC().Format("20060102T150405")
	if err := os.WriteFile(bak, raw, 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "写前备份失败（" + bak + "，不改动）: " + err.Error()})
		return
	}
	// ⑤ 原子写：tmp 落盘 → scheme.LoadFile 契约校验 → rename（校验失败 tmp 即删、原文件不动）。
	tmp := src + ".tmp-tunable"
	if err := os.WriteFile(tmp, patched, 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "临时文件落盘失败（原文件不动）: " + err.Error()})
		return
	}
	if _, err := scheme.LoadFile(tmp); err != nil {
		os.Remove(tmp)
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "改后 scheme 未通过契约校验（已回退，原文件不动）: " + err.Error()})
		return
	}
	if err := os.Rename(tmp, src); err != nil {
		os.Remove(tmp)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "原子 rename 失败（原文件不动）: " + err.Error()})
		return
	}
	// ⑥ 回读校验：逐字段比对落盘真值（关键坑防线——runtime 段必须落在 spec.runtime 下，
	// 写顶层 runtime 会造幽灵段、回读恒不符）。
	fresh, err := scheme.LoadFile(src)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "改后回读失败: " + err.Error()})
		return
	}
	for _, c := range changes {
		if got := tunableCoerce(tunableRuntimeLookup(fresh, c.field.Section, c.field.LeafPath), c.field); got != c.value {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": fmt.Sprintf("回读校验不符（字段 %s 落盘=%v 期望=%v）——文件已落盘但热刷新中止，请检查 %s", c.field.Path, got, c.value, bak)})
			return
		}
	}
	// ⑦ sch.Replace 内存热刷新：scheduler 每轮 ConfigOf / 运行治理每轮 RunGovernance 现读，
	// 下一轮/下一次受理生效零重启。
	d.sch.Replace(fresh)
	applied := make([]string, 0, len(changes))
	for _, c := range changes {
		applied = append(applied, c.field.Path)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"applied":      applied,
		"appliedCount": len(applied),
		"backup":       bak,
		"source":       src,
		"hotReload":    true,
		"note":         "已落盘并热刷新内存 scheme——热字段每轮现读，下一轮生效零重启（issue #290/#270；非热字段见 fields[].hotReload=false）",
		"fieldManager": body.FieldManager,
		"reasonRef":    body.ReasonRef,
	})
}

// f0 取字段组的段名（错误形态用——组内字段同段）。
func f0(fields []tunableField) string { return fields[0].Section }

// tunableCheck 单字段类型/越界校验（bool 只收布尔；int 收数字、Min 下界；duration 收
// Go duration 形态字符串——#290/#270）。
func tunableCheck(v any, f tunableField) (any, error) {
	switch f.Type {
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("需要 bool，得到 %T(%v)", v, v)
		}
		return b, nil
	case "int":
		var n int64
		switch x := v.(type) {
		case float64: // JSON decode 的数字形态
			n = int64(x)
			if float64(n) != x {
				return nil, fmt.Errorf("需要整数，得到 %v", x)
			}
		case int:
			n = int64(x)
		default:
			return nil, fmt.Errorf("需要 int，得到 %T(%v)", v, v)
		}
		if f.Min != nil && n < int64(*f.Min) {
			return nil, fmt.Errorf("越界：最小值 %d，得到 %d", *f.Min, n)
		}
		return int(n), nil
	case "string":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("需要 string，得到 %T(%v)", v, v)
		}
		str = strings.TrimSpace(str)
		if str == "" {
			return nil, fmt.Errorf("需要非空 string")
		}
		return str, nil
	case "enum": // 形态白名单（judge-run-visibility：default-hidden|default-visible——白名单外 400 拒收）
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("需要 string，得到 %T(%v)", v, v)
		}
		str = strings.TrimSpace(str)
		if !slices.Contains(f.Enum, str) {
			return nil, fmt.Errorf("形态非法（%q）——合法形态: %v", str, f.Enum)
		}
		return str, nil
	case "duration":
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("需要 duration 形态字符串（如 6h/30m），得到 %T(%v)", v, v)
		}
		s = strings.TrimSpace(s)
		d, err := time.ParseDuration(s)
		if err != nil {
			return nil, fmt.Errorf("duration 形态非法（%q）: %v", s, err)
		}
		if d <= 0 {
			return nil, fmt.Errorf("duration 须为正（得到 %s）", s)
		}
		return s, nil
	}
	return nil, fmt.Errorf("白名单字段类型未知: %s", f.Type)
}

// tunablePatchRuntimeSections 在 yaml.Node 树上精改 spec.runtime.<段> 白名单叶子（#290
// taskScheduler + #270 runGovernance 通用化）。逐层定位 根→spec→runtime→<段>→<子段…>，
// 缺席则建（**必须挂在 spec.runtime 下**——写顶层 runtime 会造幽灵段、回读校验恒不符，
// 前次实现的坑）；其余内容原样保留。
func tunablePatchRuntimeSections(doc *yaml.Node, bySec map[string]map[string]any) error {
	root := doc
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return fmt.Errorf("空文档")
		}
		root = root.Content[0]
	}
	runtime, err := tunableEnsureMapping(root, "spec")
	if err != nil {
		return err
	}
	runtime, err = tunableEnsureMapping(runtime, "runtime")
	if err != nil {
		return err
	}
	for sec, leaves := range bySec {
		secNode, err := tunableEnsureMapping(runtime, sec)
		if err != nil {
			return err
		}
		for leafPath, v := range leaves {
			node, err := tunableLeafNode(v)
			if err != nil {
				return err
			}
			// 点路径逐层定位子 mapping（最后一段之前的缺席子段补建——如 sweep.apply 的 sweep）。
			segs := strings.Split(leafPath, ".")
			cur := secNode
			for _, seg := range segs[:len(segs)-1] {
				if cur, err = tunableEnsureMapping(cur, seg); err != nil {
					return err
				}
			}
			leaf := segs[len(segs)-1]
			if !tunableSetMappingValue(cur, leaf, node) {
				cur.Content = append(cur.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: leaf}, node)
			}
		}
	}
	return nil
}

// tunableLeafNode 白名单校验后的叶值→yaml 标量节点。
func tunableLeafNode(v any) (*yaml.Node, error) {
	node := &yaml.Node{Kind: yaml.ScalarNode}
	switch x := v.(type) {
	case bool:
		node.Tag = "!!bool"
		node.Value = fmt.Sprintf("%v", x)
	case int:
		node.Tag = "!!int"
		node.Value = fmt.Sprintf("%d", x)
	case string: // duration 形态
		node.Tag = "!!str"
		node.Value = x
	default:
		return nil, fmt.Errorf("不支持的叶值类型 %T", v)
	}
	return node, nil
}

// tunableEnsureMapping 在 mapping 节点 m 中定位 key 子 mapping，缺席则建空 mapping。
func tunableEnsureMapping(m *yaml.Node, key string) (*yaml.Node, error) {
	if m.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("期望 mapping 节点，得到 Kind=%d", m.Kind)
	}
	if existing := tunableMappingChild(m, key); existing != nil {
		if existing.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%q 段不是 mapping（Kind=%d）", key, existing.Kind)
		}
		return existing, nil
	}
	child := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, child)
	return child, nil
}

// tunableMappingChild 取 mapping m 中 key 的值节点（缺席=nil）。
func tunableMappingChild(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// tunableSetMappingValue 覆盖 mapping m 中 key 的值节点（缺席=false 零副作用）。
func tunableSetMappingValue(m *yaml.Node, key string, val *yaml.Node) bool {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = val
			return true
		}
	}
	return false
}

// registerSchemeTunableRoutes 注册 #290 scheme 可调字段读/写面（server.go 路由表同域）。
func registerSchemeTunableRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/scheme/tunable", func(w http.ResponseWriter, _ *http.Request) {
		schemeTunableGet(d, w)
	})
	mux.HandleFunc("POST /v1/scheme/tunable", func(w http.ResponseWriter, r *http.Request) {
		schemeTunablePost(d, w, r)
	})
}
