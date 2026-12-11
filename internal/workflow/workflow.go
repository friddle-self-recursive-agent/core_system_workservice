// Package workflow 执行态机 + 触发规则（v0.8 吸收 Loop→Workflow，A41；A67 全局去 loop）。
// Workflow = 触发规则→事件整理→事件处理（相位态机）→文档回归；
// 相位/迁移纯声明，预算/成本不在核心循环语义内（budget 是 metrics 关注的东西，暂不做）。
// TaskScheme 管 Executing 相位内的步骤图。
// builtin 六项（scheme.yaml runtime.workflows.builtin 同源）：core-workflow（系统级循环）、
// default-task（任务态机）、simple-shot、watch-only、dev-delivery（研发交付 §1.1）、
// apply-workflow（workflow 落地 agent 任务态机 §1.2）——相位词汇映射表见 concepts/workflow.md §1。
// trigger.go：触发骨架（dispatch 接线第一段 v0.11）——TriggerHub 单订阅者收到事件落可查状态
// （apply→事件→订阅主干第一段），触发引擎主体（dispatch 路由→owner 解析→相位态机→派发→刹车）
// declared-deferred（cored-bridge.md §2.3）。
package workflow

import (
	"sort"
	"time"
)

// Phase 相位。
type Phase string

const (
	Idle             Phase = "Idle"
	Analyzing        Phase = "Analyzing"
	Planning         Phase = "Planning"
	AwaitingApproval Phase = "AwaitingApproval"
	Executing        Phase = "Executing"
	Verifying        Phase = "Verifying"
	Deploying        Phase = "Deploying" // dev-delivery 交付相位（v0.19 相位词汇只加不改：Deploy 步=deploy-system 按 envs 升序发布，workflow.md §1.1）
	Reporting        Phase = "Reporting"
	Failed           Phase = "Failed"
)

// Transition 相位迁移（纯声明：from + on 事件 → to）。
type Transition struct {
	From Phase
	On   string // 事件名（Scheme 注册）
	To   Phase
}

// OnFailed 失败出路：backoff → 超限 Escalate（root / role 持有者双通道）→ Idle。
type OnFailed struct {
	Backoff     time.Duration
	MaxAttempts int
	EscalateTo  string // root（默认）或 role 引用
}

// Spec Workflow 声明。
type Spec struct {
	Name        string
	Phases      []Phase
	Transitions []Transition
	OnFailed    OnFailed
}

// Triggers 触发规则（与事件 Level 联动：minLevel 过滤）。
type Triggers struct {
	Events   []string      // 事件类型列表（路由按类型+owner，v0.11 A47 无 selector）
	MinLevel string        // 事件 Level 过滤（A42：debug/info/warn/error/fatal）
	Resync   time.Duration // 巡检兜底（level-triggered 保险丝）
}

// Brakes 刹车三件套（Workflow 级强制默认：可收紧不可关闭）。
type Brakes struct {
	Cooldown         time.Duration // 成功后最小间隔（防震荡）
	MaxMutationsTick int           // 单轮最大变更数
	AvoidRepeatFix   bool          // DriftReport 记录"改过什么"，避免重复同类修复
}

// FullSpec 完整 Workflow（触发+态机+刹车+回归）。
// 成本观测归 metrics（ConnectorOps 收集→agent 报告），核心循环不带预算机器。
type FullSpec struct {
	Spec
	Triggers Triggers
	Brakes   Brakes
}

// Builtin 默认态机（core_system/concepts/workflow.md §1 相位词汇映射表——六项 builtin
// 的声明相位序列，声明面与投影面同源；相位语义只加不改，workflow.md §4）。
// v0.25 显式迁移表首段：builtin 表随构造物化（序列物化相邻行+审批边表行先例，
// MaterializeTransitions），判定器查表不再读序列——Can 与 run 域迁移判定同源。
func Builtin(name string) *Spec {
	switch name {
	case "simple-shot":
		return builtinSpec(name, []Phase{Idle, Executing, Reporting})
	case "watch-only":
		return builtinSpec(name, []Phase{Idle, Analyzing, Reporting})
	case "bug-lifecycle":
		// §9a 缺陷闭环（2026-11-26 F-04 随行落注册表：scheme builtinSet 七项同源——
		// BugReport→临时 BugDoc→验证→关闭；闸锚=人工确认修复方案）。
		return builtinSpec(name, []Phase{Idle, Analyzing, AwaitingApproval, Executing, Verifying, Reporting})
	case "dev-delivery":
		return builtinSpec(name, []Phase{ // §1.1 步锚映射：Analyze→Gate→Plan→Execute→Verify→Deploy→Report
			Idle, Analyzing, AwaitingApproval, Planning, Executing, Verifying, Deploying, Reporting,
		})
	case "core-system-developer-loop":
		// 2026-11-27 用户裁决：核心内置研发自循环主干（监听日志Event→Agent判断→审批/自动审批→
		// Doc Apply→developer-system→验收→deploy-system→总结归档+回写InSync），支持多节点触发切入
		// （如用户对话修改文档或产出临时 BugDoc 触发 DocApplied 直接从 Planning / doc-apply 节点切入）。
		spec := builtinSpec(name, []Phase{
			Idle, Analyzing, AwaitingApproval, Planning, Executing, Verifying, Deploying, Reporting,
		})
		// 2026-11-29 内置默认对齐 gh-issue-trigger（workflow.md §9c.2 裁决）：Verifying 判断分叉——
		// advance=默认跳过发版（直落 Reporting，每 fix 不打 tag）、release=任一 converged
		// 修复链即轻量发版（issue #117——单点修复也推，落 Deploying；判断词由 service/
		// connectops/inject 三通路回传查表命中）。覆盖
		// builtinSpec 物化的 Verifying→Deploying 相邻行（Deploying→Reporting 相邻行保留）。
		kept := spec.Transitions[:0]
		for _, t := range spec.Transitions {
			if t.From == Verifying && t.On == EdgeAdvance {
				continue
			}
			kept = append(kept, t)
		}
		spec.Transitions = append(kept,
			Transition{From: Verifying, On: EdgeAdvance, To: Reporting},
			Transition{From: Verifying, On: EdgeRelease, To: Deploying},
			Transition{From: Idle, On: "entry:DocApplied", To: Planning},
			Transition{From: Analyzing, On: "worth_fixing", To: AwaitingApproval},
			Transition{From: Analyzing, On: "ignore", To: Reporting},
			Transition{From: Verifying, On: "retry-develop", To: Executing},
			// fanout-complete 汇聚边（2026-12-05 实证缺口）：dev-flow 引用节点建嵌套 run 后
			// 父 join 等全部子终态——MaterializeTransitions 只物化相邻 advance 行，不产
			// fanout-complete；docs 声明（rv 现行）有 {Executing→Reporting} 而内置表漏配，
			// 父 run join 判据满足也无处迁移=永挂 SuspendFanout（run 25704 全子 converged
			// 父永挂实证；每拍 join 补扫也因此 stepByTable miss）。对齐 docs 声明补边。
			Transition{From: Executing, On: EdgeFanoutComplete, To: Reporting},
		)
		return spec
	case "doc-insync-loop":
		// #476 文档消化独立环（workflow.md §2 契约 7 loop 分类学——三环互不依赖）：按供给源
		// 分环后 doc 环只消化文档面变更——doc-apply（消费 DocApplied 事件+手动入口）→
		// dev-flow（消化实现——引用 developer-system 流程，子 workflow 引用词形随对象声明面
		// 落地，纯 builtin 相位机不发明执行语义）→ report-archive（归档报告回 InSync）。
		// 发行面=builtin-optional（dist.go 单点——出厂 enabled=false，安装者显式开启；
		// 与 issue 环 gh-issue-trigger 的 spec.enabled 互不牵连，#473 门拦语义随 enabled.go
		// 既有判定面天然生效：enabled=false 事件入口门拦、manual 显式意图放行带词形）。
		spec := builtinSpec(name, []Phase{Idle, PhaseDocApply, PhaseDevFlow, PhaseReportArchive})
		spec.Transitions = append(spec.Transitions,
			Transition{From: Idle, On: "entry:DocApplied", To: PhaseDocApply}, // 文档落稿（Apply）即入环
		)
		return spec
	case "builtin-devops-core":
		// issue #166：devops scope-service 的 builtin-default 工作流（systems/devops/system.yaml
		// spec.defaultWorkflows 声明名）。相位只用既有词形（A 路 proposal/approval + B 路 up/watch
		// 均落在此序列）；judge 分支/事件绑定等节点声明属设计面延展，不在此发明执行语义。
		// #418 本体回改：plan-design 节点 executor 弃 dsh 内联词形（唯一泄漏点），改 ref 词形
		// executor: {ref: "provider-ops/global/<组件>"}——供给端可替换（swap 零改动口径=换
		// 供给端后 workflow 其余零 diff）；声明文档见 docs/workflow-supply-chain.md（供给端可替换
		// 章节）。查无对象 fail-closed（apply 闸 admitWorkflowSupply），组件经 #416
		// component-install 落位后 ref 命中。
		return builtinSpec(name, []Phase{Idle, Analyzing, Planning, AwaitingApproval, Executing, Verifying, Reporting})
	case "runtime-artifact-cleanup":
		// #276 自动清理内置 workflow（默认关闭——BuiltinDefaultDisabled=true）：按 scheme
		// runtime.artifactCleanup.retentionDays 清理过期 raw transcript（SessionLog）与陈旧运行产物。
		return builtinSpec(name, []Phase{Idle, Analyzing, Executing, Reporting})
	case "apply-workflow":
		return builtinSpec(name, []Phase{ // §1.2 落地 agent 任务态机=default-task 词汇全量复用（不另立词汇）
			Idle, Analyzing, Planning, AwaitingApproval, Executing, Verifying, Reporting,
		})
	case "core-workflow":
		return builtinSpec(name, []Phase{ // 系统级循环（A41；A67 core-loop→core-workflow）
			Idle, Analyzing, Planning, AwaitingApproval, Executing, Verifying, Reporting,
		})
	default: // default-task
		// #451 default-task v2：经典链保留（老 TaskStateChanged/ProposalApproved 入口——
		// AwaitingApproval 闸路径不变），chat 直达入口（ChatTaskSubmitted）按触发源选
		// chat-direct 相位序列（无审批闸；安全兜底=brakes+写面闸+maxRiskLevel——免的是
		// 人工放行不是纪律，default-task-design.md §5）。两条序列并存按触发源选择：
		// StartRunOutcome 入口步按 rec.Type==ChatTaskSubmitted 落 chat-direct；其余照旧
		// 经典链（Phases 投影仍经典序列——投影面词形不变，入口步重排生效，单测锚定）。
		return builtinSpec("default-task", []Phase{
			Idle, Analyzing, Planning, AwaitingApproval, Executing, Verifying, Reporting,
		})
	}
}

// ChatTaskEvent default-task v2 chat 直达触发事件词形（scheme eventTypes ChatTaskSubmitted
// 注册名同源；sessionchat451.go 发布侧同词形零二次源——#451）。
const ChatTaskEvent = "ChatTaskSubmitted"

// chatDirectPhases chat 直达相位序列（#451 §5.2：Idle→Analyzing→Planning→Executing→
// Verifying→Reporting——无 AwaitingApproval 闸相位）。
var chatDirectPhases = []Phase{
	Idle, Analyzing, Planning, Executing, Verifying, Reporting,
}

// chatDirectSpec chat-direct 声明表物化（MaterializeTransitions 同款——序列物化相邻行，
// 无闸锚=无审批边；再补 ChatTaskSubmitted 入口边 Idle→Analyzing）。
func chatDirectSpec() *Spec {
	spec := builtinSpec("default-task", chatDirectPhases)
	spec.Transitions = append(spec.Transitions,
		Transition{From: Idle, On: "entry:" + ChatTaskEvent, To: Analyzing},
	)
	return spec
}

// builtinSpec 构造 builtin spec：相位序列 + 声明表物化（workflow.md 规则 14——表=序列
// 物化相邻行+审批边表行先例；判定器查表，行为面与序列前进等价）。
func builtinSpec(name string, seq []Phase) *Spec {
	return &Spec{Name: name, Phases: seq, Transitions: MaterializeTransitions(seq)}
}

// doc 环相位词（#476——concepts/workflow.md 契约 7：doc-apply → dev-flow → report-archive；
// 自定义词形随声明面投影，run 留痕原样——相位词汇只加不改既有六项）。
const (
	PhaseDocApply      = Phase("doc-apply")      // 消费 DocApplied 事件+手动入口
	PhaseDevFlow       = Phase("dev-flow")       // 消化实现（引用 developer-system 流程）
	PhaseReportArchive = Phase("report-archive") // 归档报告回 InSync
)

// EdgeAdvance 推进事件名（声明表物化相邻行的 on 词——序列前进=表的特例，workflow.md 规则 14）。
const EdgeAdvance = "advance"

// EdgeRelease 发版判断分叉词（2026-11-29 内置对齐 gh-issue-trigger——Verifying 上 advance=跳过
// 发版默认、release=任一 converged 修复链即轻量发版（issue #117——不再要求批完成）；
// 判断词由 service 结论 [decision:] / connectops result.decision /
// 注入面 decision 三通路回传，resume 查表命中即走，workflow.md §1.3/§9c.2）。
const EdgeRelease = "release"

// MaterializeTransitions builtin 声明表物化（v0.25 显式迁移表首段，workflow.md 规则 14）。
// 纯函数：声明相位序列 → 迁移表行集。
//   - 相邻行：from=seq[i] on=advance to=seq[i+1]（序列前进=表的特例——表行全量物化）；
//   - 审批边表行先例（规则 13 挂起-恢复的表侧落点）：批准边 from=闸锚 on=ApprovalGranted
//     to=闸锚后继（与相邻行同目标、异事件名——恢复判定查表）；驳回边 from=闸锚
//     on=ApprovalRejected to=终点锚 Failed——**表的首处非相邻迁移行**（机械判别器：
//     非相邻迁移按表命中）。
//
// 2026-11-26 F-04 纠偏：驳回边**无条件物化**（不再要求 Failed 在声明序列内——正向序列
// 不再携带侧轨 Failed，`Failed` 是侧轨终态：仅经 ApprovalRejected 边可达；声明序列带不带
// Failed 词形均同表）。声明无闸锚的序列=无对应审批边（无挂起面/驳回零迁移的表侧落点——
// 零动作面在表物化即收口，判定器无需特判）。
func MaterializeTransitions(seq []Phase) []Transition {
	rows := make([]Transition, 0, len(seq)+2)
	for i := 0; i+1 < len(seq); i++ {
		rows = append(rows, Transition{From: seq[i], On: EdgeAdvance, To: seq[i+1]})
	}
	for i, p := range seq {
		if p != AwaitingApproval {
			continue
		}
		if i+1 < len(seq) {
			rows = append(rows, Transition{From: p, On: SignalResume, To: seq[i+1]})
		}
		rows = append(rows, Transition{From: p, On: SignalReject, To: Failed})
	}
	return rows
}

// Can 迁移合法性判定（v0.25 显式迁移表首段起实接：Builtin 物化声明表——查表命中
// from+on → to，未命中=零迁移；与 run 域判定器 stepByTable 同一查表口径，workflow.md 规则 14）。
func (s *Spec) Can(from Phase, on string) (Phase, bool) {
	for _, t := range s.Transitions {
		if t.From == from && t.On == on {
			return t.To, true
		}
	}
	return from, false
}

// builtinSet 内置 workflow 注册表（判定用；与 Builtin 构造的已声明相位集合同源——
// scheme.yaml runtime.workflows.builtin 七项全量对齐（v0.19：dev-delivery/apply-workflow
// 相位词汇映射已落设计，concepts/workflow.md §1 映射表——声明先行、注册表随后，不即兴发明；
// 2026-11-26 F-04 纠偏：声明序列=正向业务步序，Failed 不再列线性尾——侧轨语义随
// MaterializeTransitions 驳回边保留，见 workflow.go §Failed 侧轨注）。
var builtinSet = map[string]bool{
	"builtin-devops-core":        true, // issue #166：devops 默认工作流（defaultWorkflows 对账名）
	"runtime-artifact-cleanup":   true, // #276：运行态产物与 raw session 清理工作流（默认关闭）
	"core-system-developer-loop": true,
	"doc-insync-loop":            true, // #476：文档消化独立环（出厂 enabled=false——builtin-optional）
	"core-workflow":              true,
	"default-task":               true,
	"simple-shot":                true,
	"watch-only":                 true,
	"dev-delivery":               true,
	"apply-workflow":             true,
	"bug-lifecycle":              true,
}

// BuiltinWorkflowCleanup 自动清理内置 workflow 名（默认 enabled=false——#276）。
const BuiltinWorkflowCleanup = "runtime-artifact-cleanup"

// BuiltinDefaultDisabled 内置 workflow 是否默认关闭（无文档对象覆盖时视为 enabled=false）。
// #276：留痕默认全量保存；清理工作流存在但默认关闭，须在 scheme 或对象声明中显式开启。
// #405：发行面 builtin-optional 级（cored-bug-report/cored-self-update 等模板）同一
// 默认关闭判据（出 schema 但 enabled=false——安装者显式开启）。
func BuiltinDefaultDisabled(name string) bool {
	return name == BuiltinWorkflowCleanup || DistTier(name) == DistBuiltinOptional
}

// IsBuiltin 名是否命中内置 workflow 注册表（run 锚解析的 SpecBuiltin/SpecObject 判据）。
func IsBuiltin(name string) bool { return builtinSet[name] }

// BuiltinPhaseNames 内置 workflow 的声明相位序列投影（v0.37 console 读面第二段导出面：
// `GET /v1/workflows` 聚合投影的 builtin 相位词汇与 run 投影同源——phaseNames 同一映射，
// 无双源；未命中=空）。
func BuiltinPhaseNames(name string) []string {
	if !IsBuiltin(name) {
		return []string{}
	}
	return phaseNames(Builtin(name).Phases)
}

// BuiltinNames 内置 workflow 注册表名清单（v0.37 console 读面第二段导出面：聚合面行集
// 三源并集的注册表半边——缺任何一源都不吞行；字典序确定性投影）。
func BuiltinNames() []string {
	out := make([]string, 0, len(builtinSet))
	for n := range builtinSet {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// DefaultWorkflows scope-service 声明的默认 workflow 对账名（issue #166）：
// 权威声明=core_design/systems/<s>/system.yaml spec.defaultWorkflows（builtin-default 层）。
// 运行时只投影声明名（不伪造文档对象/不写库）——读面 union 后 corectl get Workflow 与
// console #/workflows 可见；本体正文仍随设计仓 examples/workflows 声明面演进。
func DefaultWorkflows() []string {
	return []string{"builtin-devops-core", BuiltinWorkflowCleanup}
}
