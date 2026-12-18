// run.go —— 对账 run 投影面（引擎主体第三段 v0.15——真实启动第一子段：workflow 触发面接线）。
// 事件语义锚（concepts/event.md）：「Event 只触发，不修改：收到事件的反应永远是触发一次
// Workflow 对账」——本文件把「触发一次对账」落为**进程内可查的 run 留痕**：route 目标执行面
// =workflow 且装配层已登记接线（TriggerHub.WireExecutor(ExecWorkflow)）时，触发骨架把该次
// 决策推进为一条 RunRecord（一次对账的起点投影），查询面见 GET /v1/workflows/runs。
//
// 相位推进器首段（v0.23——迁移判定=声明序列单调前进，workflows 规则 12）：run 受理即启动
// 信号——引擎在受理路径上执行**单步迁移判定**：builtin run 从声明首相位沿声明相位序列单调
// 前进一步（Idle→Analyzing），status 形态翻转 triggered→running（触发已受理→首步进行中）。
// v0.25 显式迁移表首段：迁移判定从「序列前进」泛化为**声明表驱动**（workflows 规则 14）——
// builtin 表=声明序列物化相邻行（from=seq[i] on=advance to=seq[i+1]，序列前进=表的特例）
// +挂起-恢复审批边=表行先例；判定器=纯查表（from+on 命中→to，未命中=零迁移），受理首步/
// 批准恢复/驳回终态三路径共用同一查表落点（行为面不变，序列语义零翻转）；object 源 run
// 自 v0.28 起随对象自声明 spec（spec.phases 相位序列+spec.transitions 迁移表，装配层注入
// 解析面）参与同一查表判定——相位投影即点亮判定，判定器零改动；未声明 phases 的对象=零
// 投影，status 恒 triggered（零投影口径不稀释）；已居序列尾（Failed 等终点）不再前进。
// 受理与首步推进同轮完成（同步路径——真实异步派发 deferred，投影面只见推进后形态）。
// 查询面声明表可见键：run 载荷新增 transitions（物化表行投影 from/on/to——新载荷键出现
// =代际判别器）。
//
// 挂起-恢复首段（v0.24——闸锚挂起判定+审批信号迁移，workflows 规则 13/event.md 规则 11）：
// 闸锚=声明相位序列中的 AwaitingApproval 锚（人批闸；闸锚必须在声明序列内，无闸锚的序列
// 无挂起面）。三层判定：(1) 闸锚挂起——run 迁移判定落点=闸锚 → status 翻 suspended（相位机
// 等待外部审批信号，非终态非执行完毕）；(2) 审批提升——ApprovalNeeded（involved=Workflow
// 对象引用）到达 → 该锚最新 run 相位落闸锚挂起（「AwaitingApproval 相位插入」的机读落点）；
// (3) 批准恢复/驳回终态——ApprovalGranted → 闸锚沿声明序列续行（status 翻回 running——
// 恢复=序列续行，原相位不回跳；细粒度断点续跑靠 SessionLog，载体未落地挂起登记）；
// ApprovalRejected → 终态（相位=声明终点锚 Failed，status=failed）。审批信号按 involved
// 的 workflow 锚寻径、作用于该锚最新 run，**是相位机的迁移事件不是新对账触发**——不另起
// run（hub 侧经可选 ResumeSink 能力接口转发，非 dispatch 派发路径；同一条总线订阅主干零
// 旁路）。零动作防御面：object 源无从迁移、终态不迁移、非挂起态无可恢复、锚无 run/无闸锚
// 无可作用、既有 ApprovalNeeded 权限拒绝产源（involved=Role/Group）不命中 run 域。
//
// 诚实投影边界不变：run 出现 ≠ 对账执行完毕——status=running 只证明引擎已把 run 推进到
// 声明序列第二相位（Analyzing 进行中），后续相位推进/刹车/冷却/minLevel 仍属引擎主体余量
// （cored-bridge.md §2.3）。
//
// 锚解析（resolveRunAnchor，纯映射，与 execFor 家族收编同构）：
//   - 以 workflows 为前缀的直接引用 → 按名解析：builtin 注册表命中=内置 spec（相位序列可投影）；
//     未命中=平台对象引用（Workflow 是平台对象，spec 随文档面——run 只留锚，不吞并不缺口化）
//   - 对账锚（p 加 -workflow 后缀，如 owner-workflow）→ 对账循环锚 core-workflow
//     （对账=系统级循环本体，concepts/workflow.md「Controller/Reconciler（触发+对账+刹车）」
//     对照；owner 维度由留痕 Owner/Target 字段承载，不丢失）
//   - 其余 → 空锚（防御性：sink 只被 workflow 执行面调用；万一到达原样可见）
package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// ApprovalNeededDedupPrefix approval-needed dedup 键前缀单点声明（#400 L3-2 律三/律四：
// 键构造与解析同源——此前写点 1（cmd/cored/approval_needed）+ 解析点 4（apiserver/
// routes_events、outbound、larkapproval、lark-cli 形态注释）各自手抄字符串，改拼法漏
// 一处审批深链即断；此后构造/解析只经下面两函数）。
const ApprovalNeededDedupPrefix = "approval-needed:"

// ApprovalNeededDedupKey 构造单点（run 号 → dedupKey）。
func ApprovalNeededDedupKey(run int64) string {
	return ApprovalNeededDedupPrefix + strconv.FormatInt(run, 10)
}

// RunOfApprovalNeededDedup 解析单点（dedupKey → run 号；非该形态/无号=ok=false）。
func RunOfApprovalNeededDedup(key string) (int64, bool) {
	k := strings.TrimSpace(key)
	if !strings.HasPrefix(k, ApprovalNeededDedupPrefix) {
		return 0, false
	}
	id := strings.TrimSpace(strings.TrimPrefix(k, ApprovalNeededDedupPrefix))
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// run 状态词汇（v0.15 起点 triggered；v0.23 相位推进器首段扩枚举 running；v0.24 挂起-恢复
// 首段扩枚举 suspended/failed——闸锚挂起与终态迁移的 status 形态；2026-11-26 F-04 扩枚举
// converged——正向序列末步收束态，workflow.md §1 单次 run 状态闭合集第六值）。
const (
	RunTriggered = "triggered" // 触发已受理（相位未投影 run 的稳态——零投影口径不稀释）
	RunRunning   = "running"   // 引擎已把 run 从声明首相位沿序列推进一步（首步进行中；非执行完毕）
	RunSuspended = "suspended" // 闸锚挂起（相位机等待外部审批信号——非终态非执行完毕）
	RunFailed    = "failed"    // 驳回终态（相位=侧轨终点锚 Failed；仅经 ApprovalRejected 边可达）
	RunConverged = "converged" // 正常收束（相位停驻正向序列末步——Reporting 完成即收束；非引擎失败语义）
	// Paused H3 onEscalate=pause/finish-tick 挂起落点（侧轨态——与 Failed 同族不列线性
	// phases 尾；恢复=人批 Resume（=Apply），断点由 RetryState.PausedFrom 承载）。
	Paused Phase = "Paused"
)

// #398/#400 run 终态闭合集单点声明落在 runtimestore.runstatus（依赖最底层零环——
// workflow import runtimestore）；以下三签名=包内既有消费点的转接面（同源零复制）。

// IsTerminalRunStatus 终态判定单点（在途=任何不在册形态）。
func IsTerminalRunStatus(st string) bool { return runtimestore.IsTerminalRunStatus(st) }

// RunTerminalStatuses 闭合集快照（排序稳定）。
func RunTerminalStatuses() []string { return runtimestore.RunTerminalStatuses() }

// TerminalStatusSQLList SQL IN 形态。
func TerminalStatusSQLList() string { return runtimestore.TerminalStatusSQLList() }

// 审批信号族（v0.24 挂起-恢复首段，event.md 规则 11/workflows 规则 13）：类型注册表
// 闸门前置（未注册类型进不了总线主干——发布面 404 语义），此处词汇=注册表已声明三型的
// run 域作用语义。信号按 involved=Workflow 对象引用寻径（kind/scope/name 首段 kind=Workflow）。
const (
	SignalSuspend = "ApprovalNeeded"   // 审批提升：相位落闸锚挂起（既有产源 involved=Role/Group 不命中 run 域）
	SignalResume  = "ApprovalGranted"  // 批准：闸锚沿声明序列续行（恢复）
	SignalReject  = "ApprovalRejected" // 驳回：闸锚→声明终点锚（终态迁移）
)

// approvalSignal 事件类型 → run 域信号语义（非审批信号族=零作用）。
func approvalSignal(typ string) (string, bool) {
	switch typ {
	case SignalSuspend:
		return "suspend", true
	case SignalResume:
		return "resume", true
	case SignalReject:
		return "reject", true
	}
	return "", false
}

// isApprovalSignalType 事件类型是否审批信号族（hub 转发闸——廉价前置判定，信号语义
// 细分与 involved 寻径在 ResumeSignal）。
func isApprovalSignalType(typ string) bool {
	_, ok := approvalSignal(typ)
	return ok
}

// workflowRefOf involved 投影 → workflow 锚名（involved=Workflow 对象引用即锚：
// kind/scope/name 三段首段 kind=Workflow 且 name 非空；其余=非锚，零作用）。
func workflowRefOf(involved string) (string, bool) {
	segs := strings.Split(involved, "/")
	if len(segs) >= 3 && segs[0] == "Workflow" && segs[2] != "" {
		return segs[2], true
	}
	return "", false
}

// InvolvedWorkflowRef involved 投影 → workflow 锚名（导出面：装配层 service 桥寻径同一判定
// ——workflowRefOf 单点真相导出，无双源；serviceexec.go 完成信号面消费）。
func InvolvedWorkflowRef(involved string) (string, bool) {
	return workflowRefOf(involved)
}

// spec 来源词汇（run 锚解析的声明来源投影）。
const (
	SpecBuiltin = "builtin" // 内置注册表命中（相位序列随代码声明，可投影）
	SpecObject  = "object"  // 平台对象引用（Workflow 对象，spec 随文档面；run 只留锚）
)

// SubRunRef 子 run 投影（fanout 派发——状态随子 run 终态回填；子 run 被环挤出后本行仍是
// join 判据的唯一权威，不依赖回查子 run 投影）。
type SubRunRef struct {
	Run        int64  `json:"run"`                  // 子 run 序号
	ItemKey    string `json:"itemKey,omitempty"`    // 执行计划项键（幂等 dedup 锚）
	Status     string `json:"status"`               // spawned|converged|failed
	Session    string `json:"session,omitempty"`    // 子 run 会话锚（若回填）
	RetryCount int    `json:"retryCount,omitempty"` // #223 观测维度：子 run inner 重派次数（runs 投影对账用）
}

// TransitionRow 迁移表行投影（v0.25 显式迁移表首段——查询面载荷词汇：from/on/to 小写键，
// 表行可回指声明面；物化口径见 MaterializeTransitions）。
type TransitionRow struct {
	From string `json:"from"` // 迁移源相位
	On   string `json:"on"`   // 迁移事件名（advance=序列推进；ApprovalGranted/ApprovalRejected=审批边）
	To   string `json:"to"`   // 迁移目标相位
}

// transitionRows 声明表 → 投影行（声明面 → 留痕面；顺序保留）。
func transitionRows(ts []Transition) []TransitionRow {
	out := make([]TransitionRow, len(ts))
	for i, t := range ts {
		out[i] = TransitionRow{From: string(t.From), On: t.On, To: string(t.To)}
	}
	return out
}

// HistoryRow 运行轨迹一行（F-04——真实迁移留痕：静态表 transitions 的运行期对应行；
// UI 按本行集标绿已走过节点与时间线，静态表不再当时间线展示）。
type HistoryRow struct {
	From      string `json:"from"`                // 迁移源相位
	To        string `json:"to"`                  // 迁移目标相位
	On        string `json:"on"`                  // 迁移事件（advance/ApprovalGranted/ApprovalRejected/converged）
	At        string `json:"at"`                  // 迁移时刻（RFC3339Nano）
	SessionID string `json:"sessionId,omitempty"` // 迁移时刻 run 会话锚（空=未回填——诚实缺席，不编造节点会话）
	UsageRef  string `json:"usageRef,omitempty"`  // #202 usage plugin：sessionId→magpie session 锚（网关回执携带才回填；空=诚实缺席）
	Actor     string `json:"actor,omitempty"`     // #276 迁移/介入主体（console-operator / grant-memory / agent:...；空=未标注）
	Note      string `json:"note,omitempty"`      // 迁移注记（2026-11-28 connectops 执行面——op 结果摘要/显式错误；新载荷键=代际判别器）
	// Evidence 结构化失败/派发证据（issue #244：connectops 落点留 connector/op/params 锚；
	// 失败回执/超时终态追加原始错误——status code/响应体由连接器错误文本携带。空=无证据，
	// JSON 文本随 history 写穿透，API 投影为 failureEvidence。）
	Evidence string `json:"evidence,omitempty"`
}

// ReconcileWorkflow 对账锚的循环本体锚（owner 对账 workflow → core-workflow）。
// 依据：concepts/workflow.md——core-workflow=系统级循环（触发→整理→处理→回归），
// 即「收到事件的反应=触发一次 Workflow 对账」的那个对账循环。
const ReconcileWorkflow = "core-workflow"

// RunRecord 一条对账 run 投影（触发面→workflow 域的执行留痕；观测面非账本，
// 账本=event_log 归档，ops-log.md §2）。
type RunRecord struct {
	// Process-local marker only. A restart does not prove that the remote worker stopped.
	restoredCLISpawn  string
	restoredInspectAt string // loaded dispatch anchor, never serialized

	Run            int64           // run 序号（本 sink 进程内单调递增，1 起）
	Workflow       string          // workflow 锚（对账锚解析=core-workflow；直接引用=按名）
	WorkflowScope  string          `json:"workflowScope,omitempty"` // 执行时解析的声明作用域
	SpecSource     string          // 锚的声明来源（builtin=内置注册表命中；object=平台对象引用；空=未解析）
	Phases         []string        // 声明相位序列（builtin 命中或 object 源声明 spec.phases 时投影；未声明=空）
	Transitions    []TransitionRow // 声明迁移表投影（v0.25 显式迁移表首段：builtin=物化相邻行+审批边；v0.27/v0.28 对象自声明 spec 解析：object 源=文档库 spec.transitions 投影）
	ApprovalMode   string          // 审批策略投影（2026-11-26「Agent 节点自动级别」："auto"=闸锚自动通过；空=human 缺省=闸锚挂起等人。新载荷键=代际判别器）
	ApprovalPolicy ApprovalPolicy  // 审批策略全投影（autoCriteria/maxRiskLevel/approvalDiff——2026-11-28 自动审批实际判决消费；零值=未声明）
	Phase          string          // 当前相位投影（v0.23 迁移判定首段：受理即沿声明序列前进一步=第二相位；v0.24 审批提升落闸锚/批准续行/驳回落终点锚；v0.25 判定器改查表；v0.28 object 源随声明 phases 参与同一查表判定）
	Status         string          // run 状态（v0.24 词汇四值：triggered 受理/running 首步进行中/suspended 闸锚挂起/failed 驳回终态；相位未投影 run 恒 triggered）
	Brakes         BrakeView       // 生效刹车值投影（v0.32 刹车首段：声明→留痕面——spec.brakes 钳定后的每锚生效值；新载荷键=代际判别器）
	TriggerSeq     int64           // 来源触发留痕 seq（可回指 GET /v1/triggers records）
	ReplayOf       int64           `json:"replayOf,omitempty"` // original failed run
	EventID        string          // 与发布方回执同源（apply 响应 event.id / event_log.event_id）
	Type           string          // 事件类型
	DedupKey       string          // 与发布方回执同源
	// BatchFingerprint 批次指纹（issue #227——gh-issue-trigger 父 run 的 issue 集合 hash；
	// judge 产出批后回填，双父时可一眼看出是否同批。空=非批式父 run/批尚未判定）。
	BatchFingerprint string `json:"batchFingerprint,omitempty"`
	Route            string // 命中行 route 原文（owner-workflow / workflows/<name> 等锚的出处）
	Owner            string // owner 解析值（对账锚的 owner 维度在此承载）
	Target           string // 执行面锚点投影（=ExecutorBinding.Target）
	Involved         string // 来源留痕 involved 投影（kind/scope/name——run 涉及对象链的第一跳；
	//                             v0.37 console 读面第二段新增载荷键=代际判别器：运行抽屉「涉及文档」
	//                             直接取本字段落对象链接，无前端拼凑）
	// #16 执行 agent 锚（与 involved 正交：involved=被涉对象，agent=执行者——
	// workflow 对象 spec.agent / spec.services 解析；Agent 对象页 run 反查的锚）。
	Agent     string
	SessionID string // 会话锚（G-08：loop 会话关联——唤醒桥受理回执经 AttachSessionID 回填，
	//                         export.go LoopSession 读面消费；空=未回填）
	// DeliveryStatus 交付状态投影（issue #222：子流程 commit 停 Local 未 push、父流程仍 converged）。
	// none=无交付面/无 commit 证据；local-only=有 commit 未落地 origin（责任真空缺口）；
	// pushed=分支/合并提交已落地 origin。repo-push op 回执经 SetDeliveryStatus 写穿透；
	// 空=旧代 run 未投影。
	DeliveryStatus string         `json:"deliveryStatus,omitempty"`
	Verify         *VerifyVerdict // Verify 相位硬 gate 判定投影（G-09/G-12：离开 Verifying 相位先过 gate——
	//                         判定随 run 留痕写穿透，恢复取最新形态；nil=未审。新载荷键=代际判别器）
	// History 运行期实际轨迹（2026-11-26 F-04——workflow.md 规则 14：静态迁移规则表
	// transitions 与运行轨迹 history 分离；UI 节点图按 history 标绿已走过的真实节点，
	// 不按数组下标盲标）。行=每次真实迁移追加（受理首步/推进/批准/驳回/收束同口径）。
	// Title run 任务名（issue #339——创建时落盘，不随相位变）：确定性源优先（issue 标题/
	// timer 时间窗/DocApplied 对象），无确定语义源 LLM 摘要兜底（异步回填）；空=读侧回退
	// workflow@target。TitleSource=manual 的人工重命名永不被自动回填覆盖。新载荷键=代际判别器。
	Title       string      `json:"title,omitempty"`
	TitleSource string      `json:"titleSource,omitempty"` // manual=人工重命名（issue #339 追加 UE 规则；空=自动生成）
	FanoutPlan  string      `json:"fanoutPlan,omitempty"`  // 执行计划文档锚（batch-judge 产物；观测面）
	ParentRun   int64       `json:"parentRun,omitempty"`   // 子 run 的父 run 序号（0=非子 run；2026-11-28 #6）
	SubRuns     []SubRunRef `json:"subRuns,omitempty"`     // 父 run 派发的子 run 行集（join 判据）
	// PlanArtifacts plan session 产物深链投影（workflow.md §9c 可见性红线：run 视图可下钻
	// PlanDoc/ImplDoc 原文）——PlanSignal 回执随 run 留痕；空=未回填（诚实缺席不编造）。
	PlanArtifacts []PlanArtifact `json:"planArtifacts,omitempty"`
	History       []HistoryRow   `json:"history,omitempty"`
	StartedAt     time.Time      `json:"startedAt"` // run 起始时刻（收到留痕同刻）
	// Nodes 节点声明投影快照（2026-11-27 service session 裁决——新载荷键=代际判别器）：
	// 受理时随对象 spec 一次解析随行（运行期零文件 IO——Advance 落点判定纯内存查投影；
	// 恢复面 NewRunLog 重解析回填）。builtin 源恒空（内置注册表无节点细节——service 面
	// 只对 object 源声明了富节点的 run 生效）。不落行（RunRow 无列——恢复重解析，声明面
	// 是权威）。
	Nodes []NodeView `json:"nodes,omitempty"`
	// TraceNodes is the persisted declaration outline used for historical display.
	TraceNodes []NodeView `json:"-"`
	// SuspendWhy 挂起原因（2026-11-27 service session 裁决——新载荷键=代际判别器）：
	// approval=闸锚挂起（缺省形态=既有口径不标注）；service=service 执行 session 进行中
	// （ServiceSpawner 挂接时落点即挂起——serviceexec.go）。空=非挂起/未细分。
	SuspendWhy string `json:"suspendWhy,omitempty"` // service|inner-agent（2026-11-28 内置轻量 agent——低智商润滑剂）
	// Verification/OnFailed/OnEscalate/Rollback 四声明面投影（#39/#42 + H1/H2/H3）：
	// 受理时随对象 spec 一次解析随行（运行期零文件 IO；builtin 源零值=既有行为面零翻转）。
	Verification VerificationView `json:"verification,omitempty"`
	OnFailed     OnFailedView     `json:"onFailed,omitempty"`
	OnEscalate   OnEscalateView   `json:"onEscalate,omitempty"`
	Rollback     RollbackView     `json:"rollback,omitempty"`
	// Retry 可演化重试状态（loopCount/failureAttempts/退避/finish-tick 待停/Paused 还原点）——
	// 写穿透随 run upsert，恢复取最新形态（新载荷键=代际判别器）。
	Retry RetryState `json:"retry,omitempty"`
	// LLMSnapshots 每次 LLM 调用前的透明快照（issue #201 run 节点透明面板——
	// prompt/contextPack/refs/model 写侧入库；随 run upsert，恢复取最新形态。
	// 空=旧代 run 无快照，读侧显式注记缺席）。
	LLMSnapshots []LLMSnapshot `json:"llmSnapshots,omitempty"`
	// #278 人工「修改下一步」入参覆盖（phase → 入参 JSON 对象原文）：console 编辑后随
	// run upsert 写穿透（SpecJSON 侧车 nodeParams），重派/续行 spawn 时合入节点 Params
	// 随载荷进会话（contextPassing 实体以人改后的为准）。空=无覆盖零翻转。
	NodeParams map[string]string `json:"nodeParams,omitempty"`
	// #276 run 全留痕四面（随 run upsert 写穿透到 SpecJSON 侧车，恢复取最新形态）：
	// Interventions=人工介入点（审批/驳回/代批/授权记忆/答复）；NodeArtifacts=各节点显式产物；
	// RawSessions=原始会话对话写入（SessionLog）；Relations=结构化关联图（commits/issues）。
	Interventions []HumanIntervention `json:"interventions,omitempty"`
	NodeArtifacts []NodeArtifact      `json:"nodeArtifacts,omitempty"`
	RawSessions   []RawSessionRef     `json:"rawSessions,omitempty"`
	Relations     RunRelations        `json:"relations,omitempty"`
	// #353 节点终态判定结论（结构化入稿——判据「产物应能还原流程」）：节点进入/退出判定结论
	// （verify-blocked/rollback/escalate-pause/无草稿收敛原因…）随判定时刻落一条结构化行，
	// 节点卡直接展示判定结论与原因——复盘不再走 history note 与宿主日志考古。
	// 空=该 run 无节点级判定结论。
	NodeVerdicts []NodeVerdict `json:"nodeVerdicts,omitempty"`
	// #417 引导态（input-secret/install-cli/bind-connectOps/auth-terminal 等待——
	// GuidedResumeTick 监听 secretRef 探活转绿自动解除续跑）。随 SpecJSON 侧车写穿透，
	// 恢复取最新形态；nil=未挂引导态（既有行为面零翻转）。
	Guided *GuidedState `json:"guidedState,omitempty"`
}

// NodeVerdict 一个节点的终态判定结论行（#353：词=判别形态，与 history 边词同词域；note=人话
// 原因原文；phase/node=落点锚；at=判定时刻；session=判定时会话锚可回查输入）。同一
// node×word 重复判定=覆写留最新形态（verify-blocked 每轮重判同款语义——终态真相优先）。
type NodeVerdict struct {
	Node    string `json:"node,omitempty"`    // 节点名（与 llmSnapshots.node 同词域）
	Phase   string `json:"phase,omitempty"`   // 判定时相位
	Word    string `json:"word"`              // 判别形态（verify-blocked/rollback-auto-agent/escalate-pause/verify-budget/retry-develop/…）
	Note    string `json:"note,omitempty"`    // 判定结论原因（人话原文——与 history note 同源）
	Session string `json:"session,omitempty"` // 判定时 run 会话锚（输入溯源）
	At      string `json:"at"`                // 判定时刻 RFC3339Nano
}

// RunState 查询快照（RunLog.State() 返回值；apiserver GET /v1/workflows/runs 载荷来源）。
type RunState struct {
	Started          int64 // 累计 start（含已被环挤出的）
	Dropped          int64 // 环溢出丢弃计数（可观测）
	Advances         int64 // 累计异步推进的 run·步计数（v0.26 异步推进首段——新载荷键=代际判别器）
	Braked           int64 // 累计冷却门禁拦截阻触发数（v0.32 刹车首段——新载荷键=代际判别器）
	Capped           int64 // 累计推进轮上限拦阻 run·步数（v0.32 刹车首段——新载荷键=代际判别器）
	Disabled         int64 // 累计 enabled=false 锚拦阻触发数（v0.58b enabled honoring——新载荷键=代际判别器）
	EntryFiltered    int64 // Events excluded by a workflow's configured entry document types.
	Gated            int64 // 累计 Verify 硬 gate 卡 Verify 拦阻 run·步数（G-09/G-12——新载荷键=代际判别器）
	SelfApproved     int64 // 累计自动审批判决消费数（2026-11-28 #4——新载荷键=代际判别器）
	ApprovalTimedOut int64 // 累计审批挂起超时终态数（issue #26——新载荷键=代际判别器）
	ServiceTimedOut  int64 // 累计 service 挂起超时终态数（issue #79——新载荷键=代际判别器；#337 探活提前终态同账）
	// ServiceProbeRetried 累计 pid 探活死会话提前重试数（issue #337——探活先行收口与阈值闸
	// 等满重试分账：死会话早收口的吞吐收益在 runs 查询面可读）。
	ServiceProbeRetried int64 `json:"serviceProbeRetried,omitempty"`
	// ServiceProbeTimedOut 累计 pid 探活死会话提前终态数（issue #337 验收 1 显式监控位：
	// 与 ServiceTimedOut 差值=阈值闸收口数，直分「死进程」vs「在场/无锚超时」）。
	ServiceProbeTimedOut int64 `json:"serviceProbeTimedOut,omitempty"`
	InnerRetried         int64 // 累计 inner 无回执超时重派数（issue #127——新载荷键=代际判别器）
	InnerTimedOut        int64 // 累计 inner 无回执失败终态数（issue #127——新载荷键=代际判别器）
	// SuspendedStallTimedOut 累计挂起停滞收口失败终态数（2026-12-09 用户裁定兜底闸——
	// SuspendedStallSweepTick：suspended 超阈值无进度反馈→主动探测纠正→纠正不了=失败终态）。
	SuspendedStallTimedOut int64 `json:"suspendedStallTimedOut,omitempty"`
	// FanoutZeroJoinTimedOut 累计零子记录 fanout join 超时收口数（#294-1 item1——fanout-spawn
	// 后无任何子 run 入库/升级留痕的静默丢失兜底；runs 查询面可读）。
	FanoutZeroJoinTimedOut int64 `json:"fanoutZeroJoinTimedOut,omitempty"`
	SignalMissed           int64 // 累计审批信号零作用数（issue #65——新载荷键=代际判别器）
	BatchJoined            int64 // 累计第二入口 join 在途父 run 次数（issue #227——不再新起父 run）
	// BatchDeduped/BatchDedups 批事件按 dedupKey 分组吞掉的重复入口观测（issue #230——
	// 不同 dedupKey 各起 run；同键窗口内第二次才吞，且必须可见）。
	BatchDeduped int64            `json:"batchDeduped"`
	BatchDedups  []BatchDedupDrop `json:"batchDedups,omitempty"`
	// TimerSkipped 累计因在途预备批而跳过的 timer 轮数（issue #263——互斥闸不静默：
	// 跳过的轮数在 runs 查询面可读，父 run 落 timer-skip 轨迹行）。
	TimerSkipped int64 `json:"timerSkipped"`
	// CircuitBroken 累计被熔断闸抑制的 timer 轮数（T-ENG-01 workflow.md §9f——不静默：
	// 轮数在 runs 查询面可读，最近终态 run 落 circuit-broken 轨迹行）。
	CircuitBroken int64       `json:"circuitBroken"`
	Runs          []RunRecord // 环内 run 投影（旧→新）
}

// RunSink workflow 触发面的 run 投影落点（引擎主体第三段 v0.15）。
// 解耦：hub 只把「route 目标执行面=workflow ∧ 已接线」的留痕推进给 sink，不感知 run 内部
// （相位态机/刹车/冷却）；扩展性：真实相位态机落地换实现不动 hub。实现须**非阻塞**（hub 在
// 订阅路径上同步调用）且**不得回调 hub**（进程内投影面；真实异步派发落地时由实现自行解耦）。
type RunSink interface {
	StartRun(rec TriggerRecord, b ExecutorBinding)
}

// StartOutcome 一次受理尝试的结果投影（issue #264：timer 调度源只有拿到「是否真建
// run / 被哪道闸跳过」才能把每轮落成可区分的触发留痕）。Accepted=false 时 Reason 为
// 下面 StartReason* 形态之一；Accepted=true 时 RunID=新 run 序号。
type StartOutcome struct {
	Accepted bool
	RunID    int64
	Reason   string
}

// StartRunOutcomeSink StartRun 的**可选能力接口**：需要受理结果的调度源（timer）按能力
// 断言调用；普通 hub 路径仍走 RunSink.StartRun（零契约翻转）。
type StartRunOutcomeSink interface {
	StartRunOutcome(rec TriggerRecord, b ExecutorBinding) StartOutcome
}

// 受理尝试的跳过原因形态（issue #264 触发留痕 note 的机读前缀）。
const (
	StartReasonDisabled = "disabled-rule" // enabled=false 锚拦阻（自动触发面——事件/timer）
	// StartReasonDisabledManual enabled=false 锚的**人工显式放行**形态（#473 裁定：manual=显式
	// 主体意图不门禁拦截；受理成功但 Reason 带本形态——人工触发口面响应体据此注明停用态放行）。
	StartReasonDisabledManual = "disabled-rule-manual"
	StartReasonEntryFiltered  = "entry-doc-type-mismatch"
	StartReasonDedup          = "dedup-group"    // 同 dedupKey 批事件窗口去重
	StartReasonBatchJoin      = "batch-join"     // 命中在途父 run（#227）
	StartReasonTimerSkip      = "timer-skip"     // timer 轮撞在途预备批（#263）
	StartReasonCooldown       = "cooldown"       // 刹车冷却门
	StartReasonCircuit        = "circuit-broken" // 熔断闸（workflow.md §9f——timer 轮抑制）
)

// ResumeSink 审批信号面（挂起-恢复首段 v0.24）——RunSink 的**可选能力接口**：实现侧
// 声明自己承接审批信号的 run 域迁移判定（workflows 规则 13），hub 按能力断言转发（类型
// 断言失败=不转发，未声明能力的 sink 不受审批信号作用——解耦：能力增量不破既有 sink 契约）。
// 转发时机=hub.record 锁内（与留痕/run 同序）；转发前提=事件类型∈审批信号族（类型注册
// 闸门在总线/发布面前置——未注册类型进不了主干），involved 寻径由实现侧判定。
type ResumeSink interface {
	ResumeSignal(rec TriggerRecord)
}

// RunOptions run 投影环可调项（零值可用）。
type RunOptions struct {
	ApprovalDefaults func() ApprovalPolicy
	// RingSize run 环容量（缺省 256）：溢出丢最旧、dropped 计数可见。
	RingSize int
	// ParentDedupWindow 父 run 级去重窗口（issue #227——gh-issue-trigger 双入口叠加：
	// GhIssueEvent 即时入口 + timer resync 同批各起一个父 run）。零值=缺省 10m（与
	// scheme GhIssueEvent dedup.window 同窗）；负值=关断（既有行为面零翻转，测试/调试用）。
	ParentDedupWindow time.Duration
	// Specs 对象 spec 解析面（对象声明表解析 v0.27+v0.28 相位投影接线，workflows 规则 16
	// ——可选能力，缺省 nil=既有行为面不变：object 源零投影零迁移）。注入后 object 源 run
	// 的相位序列与声明表按对象 spec 投影（builtin 物化口径之外的第二声明来源——同一载荷
	// 键）；相位投影即点亮既有表驱动判定（受理首步/审批信号/异步推进三路径自然生效，判定器
	// 零改动）；未声明 phases 的对象=零投影既有口径不稀释。
	Specs SpecResolver
	// PoolAgent 节点池选执行者解析面（R17——可选能力，nil=零翻转：节点 pool 声明不被消费，
	// run.Agent 仍取 workflow 级 spec.agent 投影）。注入后：unit=agent 节点声明 pool 时按
	// Selector 规则从 Pool 成员选一个 agent，选中覆盖 run.Agent 锚 + history 留痕；解析失败
	// =诚实空 agent + 缺口注记（不谎称已派单）。
	PoolAgent PoolAgentResolver
	// Brakes 刹车闸挂接项（v0.32 刹车首段，workflows 规则 17——可选能力，缺省零值=
	// 零刹车既有行为面零翻转：触发全落 run、推进不限量）。注入开启后冷却门（受理路径）
	// 与推进轮变更上限（推进路径）按生效刹车值生效（解析面未注入=全锚强制默认）。
	Brakes BrakeOptions
	// CircuitBreaker 熔断闸挂接项（T-ENG-01 workflow.md §9f——可选能力，缺省零值=零熔断
	// 既有行为面零翻转）。挂接开启后：同 workflow 锚连续失败达 spec.circuitBreaker 阈值
	// （缺省 3）即熔断——timer 来源受理抑制（事件来源照常）+ Escalate 上报（OnCircuitBroken）
	// + run history 轨迹行；cooldown（缺省 30m）窗后半开试探一拍，收束复位/失败复断。
	CircuitBreaker CircuitBreakerOptions
	// EnabledRules 规则开关判定面（v0.58b 触发路径 enabled honoring——E3 余量段收口，
	// 可选能力，缺省 nil=零闸既有行为面零翻转）。注入后 enabled=false 的锚触发留痕仍在、
	// run 不落（disabled 计数可见）；判定缺席（未命中/解析失败）=放行（缺口可见不静默拦）。
	EnabledRules EnabledResolver
	// Installed rejects events and manual starts outside an explicitly installed workflow set.
	Installed func(name string, nested bool) bool
	// Authorizations 授权记忆面（T-SEC-01b——可选能力，nil=零授权记忆：闸锚每次询问，既有
	// 行为面零翻转）。注入后：闸锚人审判断前先 Check(workflow, action, rv)——remembered=
	// 已授权放行（history 行 grant-remembered）；未记住/已失效/出错=既有询问流；人工批准
	// 回调（ResumeSignal resume）落 Grant 记账。声明开关 spec.approval.firstGrantMemory
	// （缺省 true）可按 workflow 关闭。cored 装配层用 apiserver.GrantStore 适配实现。
	Authorizations AuthorizationChecker
	// RouteAlias 对账锚别名消解面（issue #54 派发段——可选能力，缺省 nil=既有行为面零翻转）。
	// scheme.yaml runtime.workflows.aliases 声明历史形态→标准名（如 core-workflow →
	// core-system-developer-loop）；对账锚 owner-workflow 解析到 core-workflow 后，若别名命中
	// 则按目标名重新解析 builtin spec——使 DocApplied 的 entry:DocApplied 多节点入口边落在
	// developer-loop 本体、enabled 判定锚同目标（出厂关断/disabled 计数如实生效）。
	// 零缓存=每次现读（装配层闭包读 scheme，apply 入库热替换即生效）；缺席=旧形态零翻转。
	RouteAlias func(name string) (target string, ok bool)
	// Store 运行态投影存储挂接（R-ENG §1 可选能力——nil=纯内存既有行为面零翻转）。挂接后
	// 写穿透（run 落环/推进迁移/审批信号迁移/会话回填/Verify 判定同步 upsert——run 是可演化
	// 投影，恢复取最新形态）+ 启动恢复（New 时装载历史行续接 seq/started 与环内最近 run；
	// 冷却窗键面 lastAccepted 不恢复=重启重置冷却窗——窗口语义可接受偏差，留痕仍在）。
	// 读面零变化。
	Store runtimestore.Store
	// Scheme 运行治理声明面（#270 B1——可选能力，nil=env 兜底 > 缺省既有口径零翻转）。
	// 注入后 sweep 阈值/产出限速/nodeExecute 预算从 spec.runtime.runGovernance 热读
	// （scheme.RunGovernance 唯一解析函数；sch.Replace 后下一轮/下一次受理即生效零重启）。
	Scheme *scheme.Scheme
	// VerifyGate Verify 相位硬 gate（G-09/G-12，R-TYPE-3——可选能力，nil=既有行为面零翻转）。
	// 挂接后 run 试图离开 Verifying 相位先过 gate（connectops-code-audit 审核；判定锁外执行
	// 不阻塞订阅主干）：OK=false 卡 Verify 不放行（gated 计数可见）+ OnVerifyBlocked 上报；
	// OK=true 放行且判定随 run 留痕。装配层（cored）恒挂接（修复非选项——验收纪律收口）。
	VerifyGate VerifyGate
	// OnVerifyBlocked 卡 Verify 上报钩子（G-09/G-12——nil=只卡不上报）。gate 判定 blocked 时
	// 在锁外调用（可发布 Escalate 事件——cored 走既有注册类型 root 通道）；同 run 每轮重审
	// 重复 blocked 时重复回调（总线 dedup 窗口承担风暴抑制；checker 幂等只读）。
	OnVerifyBlocked func(run RunRecord, v VerifyVerdict)
	// ServiceSpawns service 节点 session 启动面（2026-11-27 service session 裁决——可选能力，
	// nil=既有行为面零翻转：service 节点照旧纯查表推进不挂起不启动）。挂接后 run 推进落
	// unit=service 节点即挂起（suspendWhy=service）+ 启动投影（锁内收集锁外派发——非阻塞
	// 契约）；完成信号经 ServiceSignal 续行。
	ServiceSpawns ServiceSpawner
	// ServiceSpawnRecords 在途启动投影读面（issue #337 pid 探活先行探针的数据源——返回
	// ServiceSpawnLog.State().Records 形态，装配层注入；nil=探针零作用零翻转）。引擎不持
	// 投影环的引用（环在装配层 sink 侧），探活时经本读面取在途 spawned 投影的会话锚。
	ServiceSpawnRecords func() []ServiceSpawnRecord
	// PlanSessions plan session 启动面（2026-11-29 用户裁决 workflow.md §9c：apply 后第一个
	// 环节=plan session，node {unit: agent, op: plan-design, executor: dsh}——可选能力，nil=
	// 零翻转：plan-design 节点照旧纯查表推进不挂起不启动）。挂接后 run 落 plan-design 节点
	// 即挂起（suspendWhy=plan-session）+ 启动投影（锁内收集锁外派发）；完成信号经 PlanSignal
	// 续行，history 行回填真实 dsh sessionId（可见性红线——空运行=实现缺陷）。
	PlanSessions PlanSessionSpawner
	// DiffSummarizer 审批判决文档生成面（2026-11-28 用户裁定「审批裁定的时候走一个小内置
	// agent[调用 llm 即可]整理下 DocumentDiff。生成 Diff 文档。告诉我改了什么」——可选能力，
	// nil=既有行为面零翻转：人审挂起不生成判决文档）。挂接后 run 落 AwaitingApproval 且
	// 实际挂起等人（auto/agent 模式直续不触发）时锁外异步调用实现侧（读稿+现值→内置小
	// agent 调 LLM 整理→DocumentDiff 文档入库——ops_core_inner_agent 形态，实现归装配层）。
	DiffSummarizer DiffSummarizer
	// InnerAgent 内置轻量 agent 执行面（2026-11-28 用户裁定「doc-apply 的审批以及部分服务
	// 运行起来可以使用内置的 agent 来做润滑剂。即低智商要求的可以使用内置 agent」——可选
	// 能力，nil=既有行为面零翻转）。挂接后 run 落 executor=inner 的 agent/service 节点即挂起
	// （suspendWhy=inner-agent）+ 锁外派发 RunInner（引擎内直调 Provider 轻量 LLM——不拉
	// session）；实现完成调 InnerDone 续行（on=inner-resume 轨迹行）。
	InnerAgent InnerAgentRunner
	// InnerRetryBackoff inner 无回执超时重派的退避基准（issue #127——可选覆盖，零值=
	// innerRetryBackoffBase 缺省 2s，第 attempt 次按 base*2^attempt 指数放大并封顶）。
	// 显式正值可收紧/放宽重派等待；<=0=走缺省。
	InnerRetryBackoff time.Duration
	// ApprovalJudge 自动审批实际判决面（2026-11-28 用户裁定「自动审批未接线」修复 / workservice #4
	// ——可选能力，nil=旧形态零翻转：mode=agent 仍盲放行）。挂接后 mode=agent 落闸锚即
	// 挂起（suspendWhy=self-approve）+ 锁外派发 ops_core_inner_agent 实际判决决；判决回执
	// ApprovalVerdictDone 沿声明表续行/终态/回退人审。
	ApprovalJudge ApprovalJudge
	// ApprovalSuspendTimeout 审批挂起超时阈值（issue #26——可选覆盖，零值=approvalSuspendTimeout
	// 缺省 6h）。Advance 超时闸对 AwaitingApproval 挂起超时的 run 落失败终态（缺口可见），
	// 防批量派发垃圾审批在 inbox 无限堆积；<=0=走缺省，显式正值=收紧/放宽阈值。
	ApprovalSuspendTimeout time.Duration
	// ServiceSuspendTimeout service 挂起超时阈值（issue #79——可选覆盖，零值=serviceSuspendTimeout
	// 缺省 20min）。Advance 超时闸对 SuspendWhy=service 且无完成回执的 run 先自动重试一次
	// 启动（service-retry 锚重新计时）→再挂则失败终态（service-timeout 行）+ notifyParent
	// （缺口可见，父 join 按失败如实计
	// 关闭后永久 suspended 实际实证）；<=0=走缺省，显式正值=收紧/放宽阈值。
	ServiceSuspendTimeout time.Duration
	// SuspendedStallTimeout 挂起停滞兜底阈值（2026-12-09 用户裁定——可选覆盖，零值=
	// DefaultSuspendedStallTimeout 缺省 30min）。SuspendedStallSweepTick 对无进度反馈的
	// suspended 先主动探测纠正（ManualResume respawn→skip），纠正不了或纠正后仍停滞=
	// 失败终态+notifyParent。分型闸（inner/ops/service/审批）之外的统一收口面。
	SuspendedStallTimeout time.Duration
	// ServiceProbeInterval service 挂起 pid 探活先行间隔（issue #337——可选覆盖，零值=
	// scheme runGovernance.service.probeInterval 热读，再缺省 5min）。service 挂起超此间隔
	// 且在途启动投影带 pid:<n> 锚时对 pid 探活：进程已死=提前收口（service-retry/终态，
	// 不等满 ServiceSuspendTimeout——#337 四例每例烧满阈值+一次重试的吞吐拖累根治）；
	// 进程在场/锚缺席/非 pid 锚=零翻转走既有阈值路径（不误杀在途会话）。显式负值=关断探针。
	ServiceProbeInterval time.Duration
	// ServiceBudgetOf service 会话预算分档读面（issue #363——可选能力，nil=零翻转：挂起闸
	// 仍按 serviceTimeoutOf 全局阈值）。挂接后受理/超时闸按本 run 的计划项规模现读分档预算
	// （default 60m / large 120m 等形态全在 scheme.runGovernance.service.budget 声明），
	// 大件不再被固定预算收割重派。返回 ok=false=诚实缺席走既有全局阈值。
	ServiceBudgetOf func(run RunRecord) (ServiceBudget, bool)
	// ServiceCheckpointWriter 收割点 checkpoint 稿写面（#363——可选能力，nil=零翻转：
	// 引擎不产草稿）。service 挂起超时/探活判死收口前调用，装配层把草稿按 run 键入上下文账，
	// 重派会话 briefing 据此续跑而非从头重写。空稿（无证据）=不回调。
	ServiceCheckpointWriter func(run RunRecord, checkpoint map[string]any)
	// OnServiceDeadProbe service 挂起 pid 探活判死伴随回调（issue #337——锁外先于重试
	// retire/SpawnFromRun 执行，用于死会话 transcript/宿主日志提前落 SessionLog 辅助定因，
	// 防止重试新会话覆盖死会话宿主日志；nil=零翻转，panic 隔离不阻断引擎运行环）。
	OnServiceDeadProbe func(run RunRecord, node NodeView, outcome ProbeOutcome, elapsed time.Duration)
	// OnApprovalNeeded run 落/重落 AwaitingApproval 挂起的人注意上报钩子（issue #168——
	// nil=零翻转：只落 run 投影不发布事件；挂接后由装配层在**同一拍锁外**发布 ApprovalNeeded
	// （involved=Workflow/<scope>/<name>、run=runNo、dedup=approval-needed:<runNo>）。同一挂起
	// 代次只回调一次，批准/驳回/超时等离开闸锚后再次挂起=新代次重新回调（旧判决不挡新审批）。
	OnApprovalNeeded func(run RunRecord)
	// OnApprovalVerdict 判决留痕上报钩子（nil=只落 run history；装配层可发布
	// ApprovalGranted/ApprovalRejected 事件进 event_log 审计账）。锁外调用。
	OnApprovalVerdict func(run RunRecord, v ApprovalVerdict)
	// OnSignalMissed 审批信号零作用上报钩子（issue #65——nil=只累加 SignalMissed 计数，
	// 零翻转既有行为面）。ResumeSignal 匹配失败（无锚/targetRun 无此挂起 run/锚不符/
	// 无迁移边）时锁外调用，装配层可回执 warn 事件（dedup=eventId）与 stderr 告警——
	// 缺口可见不静默，批准不再静默丢失挂到 approval 超时闸。
	OnSignalMissed func(rec TriggerRecord, reason string)
	// FanoutLauncher 第四形态 unit=workflow 的派发执行面（2026-11-28 #6——可选能力，
	// nil=零翻转：unit=workflow 节点照旧纯查表推进）。挂接后落派发节点挂起+锁外读执行计划
	// 建子 run，父 run join 等全部子 run 终态后 fanout-complete 迁移到汇聚相位。
	FanoutLauncher FanoutLauncher
	// OnFanoutLaunched 派发回执钩子（nil=只落 run history；装配层可发通知/审计）。锁外调用。
	OnFanoutLaunched func(run RunRecord, refs []SubRunRef)
	// ConnectOpsRunner connectops 节点 op 执行面（2026-11-28 用户裁定「做成workflow的一个节点。
	// 即gh-release包括git push/release[scheme调用]」——可选能力，nil=零翻转：connectops 节点
	// 照旧纯查表推进）。挂接后 run 推进落 unit=connectops 节点即挂起（suspendWhy=connectops）
	// + 锁外派发 RunOp（实现侧按 node.Connector 查 ops 注册表 Invoke）；完成回执经 OpsSignal
	// 续行（on=connectops-resume；失败 on=connectops-error 留挂起缺口可见）。
	ConnectOpsRunner ConnectOpsRunner
	// ResumeInterruptedInspect permits a known local read-only operation to consume
	// its normal retry at startup. No opt-in means the ordinary timeout applies.
	ResumeInterruptedInspect func(RunRecord, NodeView) bool
	// NodeExecuteRunner nodeExecute 节点执行面（core_design/concepts/node-execute.md v2——
	// 与 ConnectOpsRunner 零复用的独立执行单元；可选能力，nil=零翻转：unit=nodeExecute 节点
	// 照旧纯查表推进）。挂接后落该节点挂起（suspendWhy=nodeExecute）+ 锁外派发 RunNode
	// （builtin/generated/script 三型），完成回执经 NodeExecuteSignal 续行；产物 sha 由
	// 实现侧入 run 上下文账（storages/node-executes/<name>/<sha> 幂等复用）。
	NodeExecuteRunner NodeExecuteRunner
	NodePrerequisites NodePrerequisiteRunner
	// DeferNodeExecuteRecovery lets the host finish wiring the runner's callback before redispatch.
	DeferNodeExecuteRecovery bool
	// OpenAICLISpawns openai CLI agent 节点会话启动面（issue #324 feat(agent)——可选能力，
	// nil=零翻转：provider=openai-cli 的 unit=agent 节点照旧纯查表推进不挂起不启动）。挂接后
	// run 落该形态节点即挂起（suspendWhy=agent-cli）+ 启动投影（锁内收集锁外派发）；桥侧
	// 登录检测/登录 URL 透出（OpenAILoginRequired 事件）/轮询/超时闸与 CLI 子进程会话都在
	// 实现侧；完成信号经 AgentCLISignal 续行（on=agentcli-resume，会话锚随行回填——G-08）。
	OpenAICLISpawns AgentCLISpawner
	// ConnectorAgentSpawns runs agent nodes that explicitly select a local ConnectorOps.
	ConnectorAgentSpawns AgentCLISpawner
	// AgentCLISuspendTimeout agent-cli 挂起超时阈值（issue #324——可选覆盖，零值=
	// agentCLISuspendTimeout 缺省 20min，登录 OAuth device 流人工完成窗口含在内）。
	// Advance 超时闸对 SuspendWhy=agent-cli 且无完成回执的 run 先自动重试一次启动
	// （agentcli-retry 锚重新计时）→再挂则失败终态（agentcli-timeout 行）+ notifyParent
	// （缺口可见，父 join 按失败如实计）；<=0=走缺省，显式正值=收紧/放宽阈值。
	AgentCLISuspendTimeout time.Duration
	// StaleApproval AwaitingApproval 僵尸 run 回收判定面（issue #33——可选能力，零值 Get=nil=
	// 关断：既有行为面零翻转）。挂接后每轮 Advance 顺带扫面：人审挂起 ≥24h 且审批记录
	// rejected/invalid → 终态 failed（原因如实留痕）；≥72h 无记录 → NeedsHuman 上报（保持
	// 挂起、一次性去重）。判定回调读外部权威面（approval_log + 对象现值），本包零依赖。
	StaleApproval StaleApprovalOptions
	// OnStaleNeedHuman 僵尸 run NeedsHuman 上报钩子（issue #33——nil=只落 run 轨迹标记不上报；
	// 挂接后由 Advance 在锁外逐条调用，实现侧走既有事件发布链写 NeedsHuman 留痕）。
	OnStaleNeedHuman func(decision StaleDecision)
	// OnEscalate H2/H3 升级上报钩子（nil=只按 onEscalate 策略改 run 相位/状态不发事件）。
	// onFailed 次数耗尽/retry-develop 超限等升级点在锁外调用：装配层可发布 Escalate 事件
	// （root 上报 + bind-role/role-holders 双通道），与状态迁移零耦合。
	OnEscalate func(run RunRecord, reason, target, notify string)
	// OnCircuitBroken 熔断进入/复断上报钩子（T-ENG-01 workflow.md §9f——nil=只抑制不上报）。
	// 锁外调用：装配层可发布 Escalate 事件（involved=Workflow/<scope>/<name>、level=warn、
	// dedup=circuit-broken:<workflow>:<generation>——同代次只回调一次，复断=换代重报）。
	OnCircuitBroken func(note CircuitBreakNote)
	// OnRunBatch 每 10 条 run 终态批量上报钩子（2026-12-05 用户令「参考 daily-page-audit
	// 创造一个 workflow-session-analysis……触发条件是 10 条 run 结束」——runbatch.go 扫描面）。
	// 锁外调用：每跨 RunBatchSize=10 的倍数回调一次（terminalCount=进程内累计终态数、
	// lastRun=本批最后落终态的 run），装配层发布 RunBatchDone（involved=Workflow/<scope>/<name>、
	// dedup=run-batch:<n>）。nil=零扫描零翻转。
	OnRunBatch func(terminalCount int64, lastRun RunRecord)
	// OnDeliveryPushed 交付落地事件钩（issue #367 修法方向②——push→merge→close 同轮完成）。
	// repo-push 桥核对 origin 落地写穿透 SetDeliveryStatus(pushed) 时，父流程 run 同轮回调
	// （锁内收集锁外派发——OnRunBatch 同范式；同 run 幂等只回调一次）。装配层消费：子流程
	// FanoutSignal 上行（父 run Releasing 即刻执行，不等 join 补扫/下一轮）+ RunBatchDone
	// 事件（交付完成即时可见）。nil=纯写穿透既有行为面零翻转（deliveryhook.go）。
	OnDeliveryPushed func(run RunRecord)
	// IssueTitle issue 标题缓存面（issue #339——可选能力，nil=issue 形态确定性取名降级为
	// 异步现读/留空）。入参=involved 形态解析出的 repo#num；实现侧须走**缓存**（缓存命中才
	// true——受理同步路径零网络；未命中由异步补名面二次现读）。cored 装配层用 connectops-gh
	// issue-get + TTL 缓存适配实现。
	IssueTitle func(repo string, num int64) (string, bool)
	// IssueTitleFetch issue 标题现读面（issue #339——可选能力，nil=仅缓存命中可取）。**只允许
	// 锁外异步补名路径调用**（connectops-gh issue-get 网络现读——受理同步路径禁网络）。
	IssueTitleFetch func(repo string, num int64) (string, bool)
	// TitleSummarizer LLM 任务名摘要面（issue #339——可选能力，nil=无确定语义源的 run 留空
	// 读侧回退 workflow@target）。仅在锁外异步补名路径调用（热路径禁 LLM——StartRun 契约）：
	// 从 run 的 involved/target/type 提炼 ≤30 字中文动宾短名；失败返回 error=留空。
	TitleSummarizer func(ctx context.Context, run RunRecord) (string, error)
	// OnBugDocInvalidate 临时 BugDoc 收尾标记失效钩子（T-ENG-01 BugDoc invalidate——nil=只落
	// run history 轨迹行不写文档）。run 收束且 involved 指向 BugDoc ∧ 投影策略=invalidate 时
	// 锁外调用：装配层对 BugDoc 落 label core/invalidated=true（不删除——证据留存）。
	OnBugDocInvalidate func(run RunRecord, docRef string)
}

// SetVerifyGate 装配后挂接 Verify 硬 gate（cored 构造序：RunLog 先于 verify 配置就绪——
// 旧写法改 runOpts 不生效（opts 已拷入），本 setter 为唯一权威挂接点；nil=关断）。
func (r *RunLog) SetVerifyGate(g VerifyGate, onBlocked func(run RunRecord, v VerifyVerdict)) {
	r.mu.Lock()
	r.opts.VerifyGate = g
	r.opts.OnVerifyBlocked = onBlocked
	r.mu.Unlock()
}

// SetStaleApproval 装配后挂接僵尸 run 回收判定面与 NeedsHuman 上报钩子（issue #33——
// cored 构造序：RunLog 早于 Publisher/ops 查询面就绪，同 SetVerifyGate 本 setter 为唯一
// 权威挂接点；零值 Get=nil=关断既有行为面零翻转）。
func (r *RunLog) SetStaleApproval(opts StaleApprovalOptions, onNeedHuman func(decision StaleDecision)) {
	r.mu.Lock()
	r.opts.StaleApproval = opts
	r.opts.OnStaleNeedHuman = onNeedHuman
	r.mu.Unlock()
}

// InnerAgentRunner 内置轻量 agent 契约（ops_core_inner_agent 形态——润滑剂：低智商环节
// 不拉 session 引擎内直调 LLM）。实现侧自管产物入库与幂等；err 非 nil=留挂起（续行靠重试）。
// 返回值 decision=判断词（2026-11-28 分叉裁决——judge 型 inner 产出的分叉边词，如
// worth_fixing/ignore/release/defer；空串=机械 advance 兜底）。
type InnerAgentRunner interface {
	RunInner(run RunRecord, node NodeView) (string, error)
}

// DiffSummarizer 审批判决文档生成契约（实现侧异步执行——引擎只通知不等待不重试；
// 幂等/防重复归实现侧按 target rv 自管）。objKey=审批对象键 kind/scope/name。
type DiffSummarizer interface {
	OnApprovalSuspended(run RunRecord, objKey string)
}

// RunLog run 投影的进程内落点（RunSink 缺省实现；并发安全）。
type RunLog struct {
	opts RunOptions

	prerequisitesInFlight map[int64]bool // guarded by mu

	// 产出闸（2026-12-04 事故根治）：所有 run 的必经入口 StartRunOutcome 做滑动窗口限速。
	// 事故实测：循环在 90 秒内产出 496 个 run（≈8/秒），load 冲到 317、SSH/控制台全挂；
	// wake 层节流无效（run 不经 Wake 创建），必须在受理入口掐。
	prodMu     sync.Mutex
	prodWindow []time.Time

	mu                     sync.Mutex
	seq                    int64
	ring                   []RunRecord
	started                int64
	dropped                int64
	advances               int64 // 累计异步推进 run·步数（v0.26 异步推进入口 Advance 累加；advance.go）
	braked                 int64 // 累计冷却门禁拦截阻触发数（v0.32 刹车首段——新载荷键=代际判别器）
	capped                 int64 // 累计推进轮上限拦阻 run·步数（v0.32 刹车首段——新载荷键=代际判别器）
	disabled               int64 // 累计 enabled=false 锚拦阻触发数（v0.58b enabled honoring——新载荷键=代际判别器）
	entryFiltered          int64
	gated                  int64                               // 累计 Verify 硬 gate 卡 Verify 拦阻 run·步数（G-09/G-12——新载荷键=代际判别器）
	selfApproved           int64                               // 累计自动审批判决消费数（2026-11-28 #4——新载荷键=代际判别器）
	approvalTimedOut       int64                               // 累计审批挂起超时终态数（issue #26——Advance 超时闸累加）
	serviceTimedOut        int64                               // 累计 service 挂起超时终态数（issue #79——Advance 超时闸累加；#337 探活提前终态同账）
	serviceProbeRetried    int64                               // 累计 pid 探活死会话提前重试数（issue #337——新载荷键=代际判别器）
	serviceProbeTimedOut   int64                               // 累计 pid 探活死会话提前终态数（issue #337——与阈值超时分账：死进程 vs 丢回执监控位）
	innerRetried           int64                               // 累计 inner 无回执超时重派数（issue #127——Advance 超时闸累加）
	innerTimedOut          int64                               // 累计 inner 无回执失败终态数（issue #127——Advance 超时闸累加）
	suspendedStallTimedOut int64                               // 累计停滞收口失败终态数（2026-12-09 用户裁定兜底闸——SuspendedStallSweepTick 累加）
	fanoutZeroJoinTimedOut int64                               // 累计零子记录 fanout join 超时收口数（#294-1 item1）
	signalMissed           int64                               // 累计审批信号零作用数（issue #65——ResumeSignal 匹配失败累加）
	batchJoined            int64                               // 累计第二入口 join 在途父 run 次数（issue #227）
	batchDeduped           int64                               // 累计批事件按 dedupKey 分组吞掉的重复入口数（issue #230）
	timerSkipped           int64                               // 累计因在途预备批跳过的 timer 轮数（issue #263）
	circuitBroken          int64                               // 累计被熔断闸抑制的 timer 轮数（T-ENG-01 §9f）
	circuit                map[string]*circuitStatePerWorkflow // 熔断闸单锚态（T-ENG-01 §9f——进程内账）
	circuitSeen            map[int64]string                    // 熔断扫描面：run→上轮状态词（RunFailed/RunConverged 迁移捕捉）
	grantOutcomeSeen       map[int64]bool                      // 授权记忆结局账已回写 run 集（issue #293——引擎侧幂等去重）
	runBatchSeen           map[int64]string                    // 批量事件扫描面：run→上轮状态词（非终态→终态迁移捕捉——2026-12-05 用户令「每 10 条 run 结束」）
	deliverySeen           map[int64]bool                      // #367 交付落地扫描面：run→上轮 deliveryStatus=pushed 已上报（幂等——同 run 只回调一次）
	runBatchTerminals      int64                               // 进程内累计 run 终态数（跨 RunBatchSize 倍数报数——runbatch.go）
	batchSeen              map[string]time.Time                // 批事件 dedupKey → 窗口内最近受理时刻（issue #230 分组口径）
	batchDrops             []BatchDedupDrop                    // 最近被分组去重吞掉的批事件锚（可见性，上限 batchDedupRecentCap）
	selfApproveInFlight    map[int64]bool                      // 自动审批判决在途防重复（同 run 重复挂起/重启不重复调 LLM）
	approvalNotified       map[int64]bool                      // 已上报 ApprovalNeeded 的闸锚挂起代次（issue #168——离开闸锚即清，重挂再报）
	lastAccepted           map[string]time.Time                // 冷却门键→最新受理时刻（刹车闸挂接时维护；v0.32）
	blockedMu              sync.Mutex                          // #294-2 blocked 原因账并发面（独立锁——回调路径不持 r.mu）
	blockedSeen            map[string]time.Time                // #294-2 (involved|形态)→最近升级时刻（启动自持久账装载）
	blockedDeduped         int64                               // #294-2 窗口内同形态收敛的重复 Escalate 数（可观测）
}

// NewRunLog 构建 run 投影落点。挂有 Store 时先做启动恢复（R-ENG §1——装载历史行填环内
// 最近 RingSize 条、seq/started 续接为行数口径；冷却窗键面不恢复=重启重置，见 RunOptions.Store 注）。
func NewRunLog(opts *RunOptions) *RunLog {
	r := &RunLog{}
	if opts != nil {
		r.opts = *opts
	}
	if r.opts.RingSize <= 0 {
		r.opts.RingSize = 256
	}
	r.lastAccepted = map[string]time.Time{}
	r.batchSeen = map[string]time.Time{}
	r.circuit = map[string]*circuitStatePerWorkflow{}
	r.circuitSeen = map[int64]string{}
	r.runBatchSeen = map[int64]string{} // 批量事件扫描面（runbatch.go——nil 钩子时零扫描零翻转）
	r.deliverySeen = map[int64]bool{}   // #367 交付落地扫描面（deliveryhook.go——nil 钩子时零扫描零翻转）
	r.selfApproveInFlight = map[int64]bool{}
	r.approvalNotified = map[int64]bool{}
	r.loadBlockedLedger() // #294-2 blocked 原因持久账装载（重启续账——缺席=空账诚实降级）
	if r.opts.Store != nil {
		if seq, ok := r.opts.Store.(interface{ RunHighWater() (int64, error) }); ok {
			high, err := seq.RunHighWater()
			persistAppend("run 清理序号读取", err)
			r.seq = high
		}
		rows := loadRunRows(r.opts.Store)
		if len(rows) > 0 {
			runs := make([]RunRecord, len(rows))
			maxSeq := int64(0)
			for i, row := range rows {
				runs[i] = runFromRow(row)
				runs[i].restoredCLISpawn = runs[i].unacknowledgedCLI()
				if r.opts.ResumeInterruptedInspect != nil && runs[i].SuspendWhy == SuspendOps {
					if h := runs[i].History; len(h) > 0 && h[len(h)-1].On == EdgeOpsRun {
						runs[i].restoredInspectAt = h[len(h)-1].At
					}
				}
				if row.Run > maxSeq {
					maxSeq = row.Run
				}
			}
			r.seq = max(r.seq, maxSeq)
			r.started = int64(len(rows))
			if excess := len(runs) - r.opts.RingSize; excess > 0 {
				runs = runs[excess:]
			}
			// 节点投影恢复回填（2026-11-27 service session 裁决）：object 源 run 的 Nodes 不落行
			// （声明面是权威）——恢复时重解析回填，挂起 run 的 service 落点判定照常纯内存。
			// 启动期文件 IO（非热路径）；解析缺席=零投影（诚实降级，缺口可见不编造）。
			if r.opts.Specs != nil {
				for i := range runs {
					if len(runs[i].Nodes) == 0 { // docs 命中即回填（builtin 遮蔽同口径——StartRun 节点投影注）
						runs[i].Nodes = r.opts.Specs.ResolveSpec(runs[i].Workflow).Nodes
					}
				}
			}
			r.ring = runs
			// #367 交付落地扫描面 pre-seen：恢复装载的历史 pushed 状态
			// 真事实（runbatch.go「首见登记不计数」同口径——重启不重放 delivery-pushed 上报）。
			for i := range runs {
				if runs[i].DeliveryStatus == DeliveryPushed {
					r.deliverySeen[runs[i].Run] = true
				}
			}
			// 重启孤儿重派（issue #362 run 29313 实证）：进程重启打断 nodeExecute 执行
			// goroutine，run 留 suspended/suspendWhy=nodeExecute 而执行面已死——无重派面
			// 即永久悬挂（sweep.apply 缺省 false 只统计不收敛）。恢复装载后对命中 run
			// 重发一次 RunNode（与 Advance 派发同款锁外 goroutine + panic 屏蔽）；留痕行
			// on=nodeExecute-run（Note=重启重派注记），回执仍走 NodeExecuteSignal 同一续行。
			if !r.opts.DeferNodeExecuteRecovery {
				r.RecoverNodeExecutions()
			}
		}
	}
	return r
}

// StartRun 记一条 run 投影（环满丢最旧，dropped 计数可见）。锚解析见 resolveRunAnchor。
func (r *RunLog) StartRun(rec TriggerRecord, b ExecutorBinding) {
	_ = r.StartRunOutcome(rec, b)
}

// StartRunOutcome 同 StartRun，并返回本次受理尝试的结果（issue #264——timer 调度源据此
// 把「受理/被哪道闸跳过」写进触发留痕；普通调用方仍用 StartRun，零契约翻转）。
func (r *RunLog) StartRunOutcome(rec TriggerRecord, b ExecutorBinding) (out StartOutcome) {
	// 产出闸：滑动窗口内超过上限即拒绝受理（拒绝也计数留痕，不静默）。
	if ok, why := r.allowProduction(); !ok {
		return StartOutcome{Accepted: false, Reason: why}
	}
	// 受理时刻归一（issue #246）：TimerTick 调度源直投本入口（不经 Trigger 骨架），
	// TriggerRecord 未带 ReceivedAt → StartedAt/首步 history 落零值（9/1050 实证）。
	// 所有直投受理面共用本归一：有事件时刻退事件时刻，皆缺才取当前时刻——
	// 恒非零，挂死判定/耗时显示不再吃到 0001-01-01。
	if rec.ReceivedAt.IsZero() {
		if !rec.At.IsZero() {
			rec.ReceivedAt = rec.At
		} else {
			rec.ReceivedAt = time.Now().UTC()
		}
	}
	wf, source, phases, trans := resolveRunAnchor(rec.Route)
	// #451 default-task v2 chat 直达：触发源=ChatTaskSubmitted 且目标=default-task 时落
	// chat-direct 相位序列（无审批闸——免的是人工放行不是纪律，安全兜底=brakes+写面闸+
	// maxRiskLevel；default-task-design.md §5.2）。表行取 chatDirectSpec 物化（含 entry:
	// ChatTaskSubmitted 入口边）；经典 TaskStateChanged/ProposalApproved 入口零翻转。
	if rec.Type == ChatTaskEvent && wf == "default-task" {
		cs := chatDirectSpec()
		wf, source, phases, trans = cs.Name, SpecBuiltin, phaseNames(cs.Phases), transitionRows(cs.Transitions)
	}
	// 派发别名消解（issue #54）：对账锚 owner-workflow → core-workflow，scheme 别名表若把
	// core-workflow 指向 core-system-developer-loop（runtime.workflows.default 同词），按目标名
	// 重新解析——entry:DocApplied 入口边与 enabled 判定锚均落到 developer-loop 本体。判定在锁外
	// （别名闭包读 scheme 不持 r.mu），缺席/自映射=既有行为面零翻转。
	if route := r.resolveStartRoute(rec.Route); route != rec.Route {
		wf, source, phases, trans = resolveRunAnchor(route)
	}
	guide := rec.Type == ProjectGuideEvent && rec.Source == "manual" && wf == "simple-shot"
	if guide {
		spec := builtinSpec(wf, []Phase{Idle, Analyzing, AwaitingApproval, Executing, Reporting})
		phases, trans = phaseNames(spec.Phases), transitionRows(spec.Transitions)
	}
	if r.opts.Installed != nil && !r.opts.Installed(wf, rec.ParentRun > 0) && !guide {
		r.mu.Lock()
		r.disabled++
		r.mu.Unlock()
		return StartOutcome{Accepted: false, Reason: "workflow-not-installed"}
	}
	// 对象 spec 解析接线（v0.27 表投影首段+v0.28 相位投影，workflows 规则 16）：object
	// 源且装配层注入了解析面 → 对象自声明 spec 一次解析两面投影（相位序列+声明表，声明→
	// 留痕面，顺序保留）。解析在锁外（文档库读面文件 IO 不持 r.mu——hub 同步调用路径不因
	// 投影阻塞）。相位投影即点亮判定：phases 非空后，下方受理首步判定分支对 object 源自然
	// 生效（判定器零改动——stepByTable 纯查表落点通用，推进器已完全表驱动，接表即得全量
	// 推进语义）；未声明 phases 的对象=零投影（phases 恒空），三条判定路径零动作防御面
	// 原样生效，既有行为面零翻转。
	approvalMode := "" // 空=human 缺省（审批策略声明走对象 spec）
	var approvalPolicy ApprovalPolicy
	var nodes []NodeView
	var workflowScope string
	var entryPhase string
	agent := "" // #16 执行 agent 锚（对象 spec 解析；空=未声明——诚实缺席）
	// #39/#42 + H1/H2/H3 四声明面：builtin 源零值（零翻转）；object 源随 spec 一次解析随行。
	var verification VerificationView
	var onFailed OnFailedView
	var onEscalate OnEscalateView
	var rollbackDecl RollbackView
	if r.opts.Specs != nil {
		view := r.opts.Specs.ResolveSpec(wf)
		if view.BindingError != "" {
			return StartOutcome{Reason: view.BindingError}
		}
		workflowScope = view.Scope
		if rec.ReplayWorkflowScope != "" && rec.ReplayWorkflowScope != workflowScope {
			return StartOutcome{Accepted: false, Reason: "workflow-scope-changed"}
		}
		if wf == "core-system-developer-loop" && view.MutableTopology &&
			len(view.Phases) > 0 && len(view.Transitions) > 0 {
			source = SpecObject
		}
		if source == SpecObject {
			if len(view.Transitions) > 0 {
				trans = view.Transitions
			}
			if len(view.Phases) > 0 {
				phases = view.Phases
			}
		}
		if phase, filtered := view.documentEntry(rec); filtered {
			if phase == "" || !containsPhase(phases, phase) {
				r.mu.Lock()
				r.entryFiltered++
				r.mu.Unlock()
				out.Reason = StartReasonEntryFiltered
				return
			}
			entryPhase = phase
		}
		// 节点投影随 run 快照（2026-11-27 service session 裁决——service 落点判定纯内存，
		// 运行期零文件 IO）。口径与 approvalMode 同款：docs 对象命中即投影（builtin 遮蔽下
		// docs 权威种子的富节点 unit:service 声明仍供启动面——纯 builtin 无文档对象=零投影
		// 零翻转；文档形态与 builtin 相位词汇分歧时 serviceNodeOf 查不中=天然零动作防御）。
		nodes = view.Nodes
		agent = view.Agent // #16 执行者随 run 投影落载荷（与 involved 被涉对象正交）
		approvalPolicy = view.Approval
		verification, onFailed, onEscalate, rollbackDecl = view.Verification, view.OnFailed, view.OnEscalate, view.Rollback
		if view.ApprovalMode != "" {
			approvalMode = view.ApprovalMode // spec.approval.mode=auto|agent 投影（Agent 节点自动判断/自动级别）
		}
	}
	// R17 池选解析（锁外文档 IO——与 spec/brakes 同轮）：首个声明 pool 的 agent 节点即
	// 本 run 的执行者来源；缺席/候选空=诚实空锚 + 轨迹缺口注记，不谎称已有执行者。
	var poolNode NodeView
	var poolDeclared, poolOK bool
	var poolAgent, poolReason string
	if r.opts.PoolAgent != nil {
		for _, n := range nodes {
			if n.Unit == "agent" && strings.TrimSpace(n.Pool) != "" {
				poolNode, poolDeclared = n, true
				poolAgent, poolReason, poolOK = r.opts.PoolAgent.Select(n.Pool, n.Selector)
				break
			}
		}
	}
	if r.opts.ApprovalDefaults != nil {
		defaults := r.opts.ApprovalDefaults()
		if approvalMode == "" {
			approvalMode = defaults.Mode
			approvalPolicy.Mode = defaults.Mode
		}
		if approvalPolicy.AutoCriteria == "" {
			approvalPolicy.AutoCriteria = defaults.AutoCriteria
		}
		if approvalPolicy.MaxRiskLevel == "" {
			approvalPolicy.MaxRiskLevel = defaults.MaxRiskLevel
		}
	}
	// 刹车首段（v0.32，workflows 规则 17）：每锚生效刹车值（表驱动——spec.brakes → 强制
	// 默认钳定 → 生效值；声明→留痕面投影不依赖挂接态）。冷却门只在刹车闸挂接时生效（未挂
	// 接=零刹车既有行为面零翻转——基线保护）：同锚同 involved 最新 run 受理时刻起 cooldown
	// 窗口内的后续触发不落 run（触发留痕仍在——braked 计数可见）；窗口外照落；跨 involved
	// 不互踩（防震荡语义粒度=同一对象）。cooldown 锚首段=run 受理时刻（rec.ReceivedAt）。
	// 判定在锁外算生效值（解析面文件 IO 不持 r.mu），闸判在锁内（braked/lastAccepted 并发安全）。
	// 规则开关闸（v0.58b enabled honoring——E3 余量段收口）：enabled=false 的锚=该规则
	// 不再触发（workflow.md §1 语义零新形态）——触发留痕仍在、run 不落、disabled 计数可见；
	// 判定在锁外（解析面文件 IO 不持 r.mu——与刹车生效值同一拍面），缺席（ok=false）=放行
	// 既有行为面（判定面不放大解析形变为整面拦阻——缺口可见不静默）。在途 run 的迁移判定
	// 不受开关作用（ResumeSignal/Advance 零改动——已完成轮次与回归记录保留）。
	brk := effectiveBrakes(r.opts.Brakes.Resolver, wf)
	// 熔断生效值（T-ENG-01 §9f——spec.circuitBreaker → 强制默认钳定；解析面文件 IO 不持
	// r.mu，与刹车生效值同一拍面）。nil 解析面=强制默认（max=3/escalate/30m）。
	cb := effectiveCircuitBreaker(r.opts.CircuitBreaker.Resolver, wf)
	if r.opts.EnabledRules != nil {
		if on, ok := r.opts.EnabledRules.Enabled(wf); ok {
			// #473 裁定：enabled=false 门禁拦截**自动触发**（事件/timer——契约「spec.enabled 可启停」
			// 的 kind 级总开关语义）；manual=显式主体意图，放行但受理回执带 disabled-rule-manual
			// 形态（人工触发口面据此在响应体注明停用态放行）。已在途 run 迁移判定不受开关作用。
			if !on {
				if rec.Source == "manual" {
					out.Reason = StartReasonDisabledManual
				} else {
					r.mu.Lock()
					r.disabled++
					r.mu.Unlock()
					out.Reason = StartReasonDisabled
					return
				}
			}
		} else if BuiltinDefaultDisabled(wf) && rec.Source != "manual" {
			r.mu.Lock()
			r.disabled++
			r.mu.Unlock()
			out.Reason = StartReasonDisabled
			return
		}
	} else if BuiltinDefaultDisabled(wf) && rec.Source != "manual" {
		r.mu.Lock()
		r.disabled++
		r.mu.Unlock()
		out.Reason = StartReasonDisabled
		return
	}
	r.mu.Lock()
	if rec.ReplayOf > 0 {
		for _, existing := range r.ring {
			if existing.Workflow == wf && existing.DedupKey == rec.DedupKey && !IsTerminalRunStatus(existing.Status) {
				r.mu.Unlock()
				return StartOutcome{Accepted: false, Reason: StartReasonDedup, RunID: existing.Run}
			}
		}
	}
	// 批事件分组去重（issue #230）：无 issue 尾段的 Repository 批触发天然以自身 dedupKey
	// 为分组键——异键各起 run；同键窗口内第二次吞掉但计数/最近锚可见。该闸必须先于父 run
	// join，否则「无 issue 分组」会把不同批事件误当同批 join 掉（17:37 零 run 的实证路径）。
	if r.dedupBatchEventLocked(wf, rec) {
		r.mu.Unlock()
		out.Reason = StartReasonDedup
		return
	}
	// 父 run 级去重（issue #227）：同批第二入口命中在途父 run → 只落 join 注释，不再新起
	// 父 run（双父=双倍 token/重复回帖/结论自相矛盾）。锁内判定+留痕，与 seq/started 同轮。
	if parentID, joinNote := r.joinGhIssueBatchLocked(wf, rec); parentID > 0 {
		r.batchJoined++
		if idx := r.indexOfRunLocked(parentID); idx >= 0 {
			run := &r.ring[idx]
			at := rec.ReceivedAt
			if at.IsZero() {
				at = time.Now()
			}
			run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeBatchJoin, At: stampNano(at), Note: joinNote})
			if r.opts.Store != nil {
				persistAppend("run 批次 join 留痕", r.opts.Store.AppendRun(runToRow(*run)))
			}
		}
		r.mu.Unlock()
		out.Reason, out.RunID = StartReasonBatchJoin, parentID
		return
	}
	// timer 轮 × 在途预备批互斥（issue #263）：17:26 起的预备父 run 仍在途时，17:42 的
	// timer 轮不再另起父 run（同批会被 inner 派发两遍）。join 判定在前——窗口内仍走 #227
	// join；本闸只补「窗口外但父 run 仍未终态」这一格。跳过三面留痕（父 run history/
	// stderr/TimerSkipped 计数），不静默。
	if r.skipTimerTickOnInFlightLocked(wf, rec) {
		r.mu.Unlock()
		out.Reason = StartReasonTimerSkip
		return
	}
	var judgeQ []spawnReq           // 自动审批判决派发请求（锁内收集、出锁派发——LLM 不持 run 锁）
	var circuitQ []CircuitBreakNote // 熔断进入/复断上报（锁内收集、出锁回调——T-ENG-01 §9f）
	defer func() {
		var needQ []RunRecord // issue #168：同轮收集新挂起闸锚（环内新增/现存 run），出锁统一上报
		r.collectApprovalNeededLocked(&needQ)
		r.mu.Unlock()
		for _, sp := range judgeQ {
			r.dispatchSpawnReq(sp)
		}
		r.notifyApprovalNeeded(needQ)
		// 熔断上报（锁外——回调侧可走总线/HTTP 面任意时长；nil=只抑制不上报）。
		if r.opts.OnCircuitBroken != nil {
			for _, n := range circuitQ {
				r.opts.OnCircuitBroken(n)
			}
		}
	}()
	// 熔断闸（T-ENG-01 workflow.md §9f）：只作用 timer 直投入口（事件来源照常——事件触发
	// 是外部世界的输入不是引擎自产的故障循环重放）。锁内判（circuit 账并发安全）；抑制=
	// 触发留痕仍在、run 不落、circuitBroken 计数可见 + 最近终态 run 落 circuit-broken 轨迹行。
	if isTimerSourceRun(rec) && r.circuitGateLocked(wf, rec.ReceivedAt, cb) {
		r.circuitBroken++
		r.circuitSuppressHistoryLocked(wf, rec)
		out.Reason = StartReasonCircuit
		return
	}
	if r.opts.Brakes.Enabled && brk.Cooldown > 0 {
		key := brakeKey(wf, rec.Involved)
		if last, ok := r.lastAccepted[key]; ok && rec.ReceivedAt.Sub(last) < brk.Cooldown {
			r.braked++ // 拦阻=触发留痕仍在、run 不落（防震荡——冷却窗口语义）
			out.Reason = StartReasonCooldown
			return
		}
		r.lastAccepted[key] = rec.ReceivedAt
	}
	r.seq++
	r.started++
	// 批事件受理行（issue #230）：受理侧与 dropped: dedup-group 行对称，run 序号可回指。
	if batchEventCandidate(wf, rec) {
		logBatchAccepted(rec, r.seq)
	}
	if excess := len(r.ring) + 1 - r.opts.RingSize; excess > 0 {
		r.ring = r.ring[excess:]
		r.dropped += int64(excess)
	}
	phase := ""
	status := RunTriggered
	var hist []HistoryRow
	var innerLand *NodeView // inner 落点钩子命中节点（nr 构建后统一翻挂起+派发——作用域跨出 phases 块）
	var planLand *NodeView  // plan session 落点钩子命中节点（同上——pre-advance 停步，见下方）
	if len(phases) > 0 {
		phase = string(phases[0]) // 受理投影=声明首相位（起点词先落，迁移判定在其上判）
		// 多节点入口切入（2026-11-27 解释器多入口：如用户对话修改文档或临时 BugDoc 触发 DocApplied，
		// 声明表含 on="entry:DocApplied" → 直接切入 Planning / doc-apply 节点，再顺沿 advance 进入 Executing）。
		if rec.Type != "" {
			entryTo, ok := entryPhase, entryPhase != ""
			if !ok {
				entryTo, ok = stepByTable(trans, phase, "entry:"+rec.Type)
			}
			if ok {
				hist = append(hist, HistoryRow{From: phase, To: entryTo, On: "entry:" + rec.Type, At: stampNano(rec.ReceivedAt)})
				phase, status = entryTo, RunRunning
			}
		}
		// inner 落点钩子（2026-11-28 批量 fan-out 用户令「judge判断哪些要下发」——与 ops/service
		// 钩子同缺口同修法）：受理入口步直落 executor=inner 执行单元且 InnerAgent 已挂接 →
		// 与 Advance 同一挂起-派发落面（入口节点=batch-judge/doc-apply 这类 judge/写入节点
		// 原先被入口步+advance 步双跳机械越过不执行）。窄口=仅 inner 且非闸锚（闸锚挂起判定
		// 优先）；命中即停步——advance 步以 status==RunRunning 为闸（下方），inner 完成回执
		// 后续轮自然沿表续行。落点行先记 hist，run 落环时随行（nr 构建后统一翻挂起）。
		if status == RunRunning && r.opts.InnerAgent != nil && Phase(phase) != AwaitingApproval {
			if node, ok := innerNodeOf(nodes, phase); ok {
				hist = append(hist, HistoryRow{From: phase, To: phase, On: EdgeInnerSpawn, At: stampNano(rec.ReceivedAt), Evidence: fmt.Sprintf("inner:pre:%s:%s", rec.DedupKey, node.Name)}) // #294-5：首派幂等键留痕（受理步 run 号未分配=以 dedupKey 锚键；重派沿 lastInnerDispatchKey 继承同键）
				status = RunSuspended
				innerLand = &node
			}
		}
		// plan session 落点钩子（2026-11-29 workflow.md §9c：apply 后第一个环节=plan session）——
		// 受理入口步直落 plan-design 节点（unit=agent/op=plan-design/executor=dsh）且 PlanSessions
		// 已挂接 → 停步挂起（status=RunSuspended 拦住下方 advance，run 停在 plan 相位不直落
		// Executing），nr 构建后统一派发重型 dsh session 启动；完成回执 PlanSignal 续行并在
		// history 行回填真实 sessionId（可见性红线）。与 inner 钩子同族前置口径，判定集正交
		// （plan-design agent vs inner）——两钩子缺席=零翻转。
		if status == RunRunning && r.opts.PlanSessions != nil && Phase(phase) != AwaitingApproval {
			if node, ok := planNodeOf(nodes, phase); ok {
				hist = append(hist, HistoryRow{From: phase, To: phase, On: EdgePlanSpawn, At: stampNano(rec.ReceivedAt)})
				status = RunSuspended
				planLand = &node
			}
		}
		// 相位推进器首段（v0.23）+显式迁移表首段（v0.25）：受理即启动信号——引擎单步迁移
		// 判定，按声明表查推进行（from=当前入口相位 on=advance）并把状态词翻转为 running
		//（stepByTable 纯查表，判定口径见包注释——序列前进=表的特例）。
		entryCLI, isCLI := agentCLINodeOf(nodes, phase)
		if status != RunSuspended && isCLI && entryCLI.AgentWorkRef != "" {
			status = RunRunning
		} else if status != RunSuspended { // 受理首步 advance（v0.23 口径——triggered 无入口/running 有入口都推；仅 inner 钩子挂起拦步）
			if next, ok := stepByTable(trans, phase, EdgeAdvance); ok {
				hist = append(hist, HistoryRow{From: phase, To: next, On: EdgeAdvance, At: stampNano(rec.ReceivedAt)})
				phase, status = next, RunRunning
			}
		}
		// 挂起-恢复首段（v0.24）：迁移判定落点=闸锚 → 挂起（相位机等待外部审批信号，
		// workflows 规则 13 第一层判定；auto 盲放行；agent 挂接 judge=实际判决决挂起，
		// judge 缺席=旧形态零翻转盲放行）。T-SEC-01b：授权记忆 remembered=放行不挂起
		// （受理首步轨迹行随 run 落环留痕）。
		var startGrantNote string
		if status == RunRunning && Phase(phase) == AwaitingApproval && !r.gateAutoPass(approvalMode) {
			if r.grantRememberedLocked(wf, rec.Type, approvalPolicy) {
				startGrantNote = "授权记忆放行（" + grantActionFor(wf, rec.Type) + "——rv 一致未失效；批准者=grant-memory）"
				hist = append(hist, HistoryRow{From: phase, To: phase, On: EdgeGrantRemembered,
					At:    stampNano(rec.ReceivedAt),
					Actor: "grant-memory",
					Note:  startGrantNote})
			} else {
				status = RunSuspended
			}
		} else if status == RunRunning && Phase(phase) == AwaitingApproval && len(hist) > 0 {
			// #8 auto 档自动放行留痕（受理首步同口径）：不挂起、不产生人工待批事件，
			// 判定链路可追溯——轨迹行落 Actor=workflow:auto / 理由=无草稿放行。
			last := len(hist) - 1
			if hist[last].To == string(AwaitingApproval) {
				hist[last].Actor = "workflow:auto"
				hist[last].Note = "无草稿放行（auto 档——无人工介入点，自动放行；判定理由=无待批稿）"
			}
		}
	}
	if phases == nil {
		phases = []string{} // 相位未投影（未声明 phases 的 object 源）：载荷形状归一为空数组（null=缺席语义，[]=声明为空——消费方可 len）
	}
	if trans == nil {
		trans = []TransitionRow{} // object 源不投影声明表：载荷形状归一同口径（新键可 len）
	}
	// R17 池选落 run：选中覆盖 workflow 级 agent 锚（节点声明优先——selector.md 规则 3 只收
	// 不宽的声明粒度方向），成功/失败都留轨迹行（"当时选了谁、为什么"可审计）。
	if poolDeclared {
		if poolOK {
			agent = poolAgent
			hist = append(hist, HistoryRow{From: phase, To: phase, On: EdgePoolAgentSelect,
				At: stampNano(rec.ReceivedAt), Actor: "workflow:pool",
				Note: "池选执行者 pool=" + poolNode.Pool + " selector=" + poolNode.Selector + " → " + poolAgent + "（" + poolReason + "）"})
		} else {
			agent = "" // 诚实空锚：池解析失败不谎称有执行者（缺口可见不静默）
			hist = append(hist, HistoryRow{From: phase, To: phase, On: EdgePoolAgentSelect,
				At: stampNano(rec.ReceivedAt), Actor: "workflow:pool",
				Note: "池选失败 pool=" + poolNode.Pool + " selector=" + poolNode.Selector + "（" + poolReason + "）——run.Agent 空，缺口可见"})
		}
	}
	nr := RunRecord{
		Run: r.seq, Workflow: wf, WorkflowScope: workflowScope, SpecSource: source, Phases: phases, Transitions: trans,
		ApprovalMode: approvalMode, ApprovalPolicy: approvalPolicy, Nodes: nodes,
		Phase: phase, Status: status, Brakes: brk, History: hist,
		Verification: verification, OnFailed: onFailed, OnEscalate: onEscalate, Rollback: rollbackDecl,
		TriggerSeq: rec.Seq, EventID: rec.EventID, Type: rec.Type, DedupKey: rec.DedupKey,
		Route: rec.Route, Owner: rec.Owner, Target: b.Target, Involved: rec.Involved, Agent: agent, StartedAt: rec.ReceivedAt,
		ParentRun: rec.ParentRun, ReplayOf: rec.ReplayOf,
		Relations: seedRunRelationsFromInvolved(rec.Involved),
		Title:     deriveRunTitle(rec, wf, r.opts.IssueTitle), // #339 任务名（确定性源缓存命中才落——未命中异步补名）
	}
	if rec.ReplayOf > 0 {
		nr.History = append(nr.History, HistoryRow{
			From: phase, To: phase, On: "manual-replay", At: stampNano(rec.ReceivedAt),
			Actor: rec.Actor, Note: truncateRunNote(rec.Note),
		})
	}
	for _, h := range nr.History {
		if h.On == EdgeGrantRemembered {
			appendInterventionLocked(&nr, HumanIntervention{
				Kind:     InterventionGrantRemembered,
				Phase:    h.To,
				Actor:    "grant-memory",
				At:       h.At,
				Decision: "授权记忆放行",
				Content:  h.Note,
			})
		}
	}
	if nr.Status == RunSuspended && Phase(nr.Phase) == AwaitingApproval && r.selfApproveMode(nr.ApprovalMode) {
		if sp := r.beginSelfApproveLocked(&nr); sp != nil {
			judgeQ = append(judgeQ, *sp)
		}
	}
	// inner 落点回填（innerLand 命中时——挂起态+派发请求随 run 落环同轮收口；写穿透随下方
	// run 投影 upsert 一并入库，挂起形态完整在案）。
	if innerLand != nil {
		nr.Status = RunSuspended
		nr.SuspendWhy = SuspendInner
		judgeQ = append(judgeQ, spawnReq{kind: spawnKindInner, run: nr, node: *innerLand})
	}
	// plan session 落点回填（planLand 命中——挂起态+派发请求随 run 落环同轮收口）。
	if planLand != nil {
		nr.Status = RunSuspended
		nr.SuspendWhy = SuspendPlan
		judgeQ = append(judgeQ, spawnReq{kind: spawnKindPlan, run: nr, node: *planLand})
	}
	// #228 交付类 op fail-closed（首步落点同口径——gh-issue-fetch/issue-feedback 这类入口
	// 直落 connectops 的声明形态不经 landAfterAdvanceLocked）：Runner 缺席且落点是交付类
	// op → 受理即显式失败终态，外部世界零变化。
	if nr.Status == RunRunning && r.opts.ConnectOpsRunner == nil && Phase(nr.Phase) != AwaitingApproval {
		if node, ok := opsNodeOf(nr.Nodes, nr.Phase); ok && IsDeliveryOp(node.Op) {
			nr.History = append(nr.History, HistoryRow{From: nr.Phase, To: nr.Phase, On: EdgeOpsRun,
				At: stampNano(rec.ReceivedAt), Note: opsNoPathNote(node.Op), Evidence: opsAnchorEvidence(node)})
			nr.Status = RunFailed
			nr.SuspendWhy = ""
		}
	}
	// connectops 落点钩子（2026-11-28 opsrun.go）：受理首步直落 connectops 执行单元且
	// ConnectOpsRunner 已挂接 → 与 Advance 同一挂起-派发落面（首步不走 landAfterAdvanceLocked
	// 的历史缺口——入口节点=connectops 的声明形态如 gh-issue-fetch 原先机械越过不执行）。
	// 窄口=仅 ops（service/fanout 首步既有行为面不动——landAfter 复用会连带翻转）。
	if nr.Status == RunRunning && r.opts.ConnectOpsRunner != nil && Phase(nr.Phase) != AwaitingApproval {
		if node, ok := opsNodeOf(nr.Nodes, nr.Phase); ok {
			nr.History = append(nr.History, HistoryRow{From: nr.Phase, To: nr.Phase, On: EdgeOpsRun,
				At: stampNano(rec.ReceivedAt), Evidence: opsAnchorEvidence(node)})
			nr.Status = RunSuspended
			nr.SuspendWhy = SuspendOps
			judgeQ = append(judgeQ, spawnReq{kind: spawnKindOps, run: nr, node: node})
		}
	}
	// nodeExecute 落点钩子（node-execute.md v2——与 connectops 零复用的独立执行面）：
	// 受理首步直落 unit=nodeExecute 且 NodeExecuteRunner 已挂接 → 与 Advance 同一挂起-派发
	// 落面（首步不走 landAfterAdvanceLocked 的既有缺口——入口节点机械越过不执行）。
	if nr.Status == RunRunning && Phase(nr.Phase) != AwaitingApproval {
		if node, ok := nodeExecuteNodeOf(nr.Nodes, nr.Phase); ok {
			if r.opts.NodeExecuteRunner != nil {
				nr.History = append(nr.History, HistoryRow{From: nr.Phase, To: nr.Phase, On: EdgeNodeExecuteRun, At: stampNano(rec.ReceivedAt)})
				nr.Status = RunSuspended
				nr.SuspendWhy = SuspendNodeExecute
				judgeQ = append(judgeQ, spawnReq{kind: spawnKindNodeExecute, run: nr, node: node})
			} else if requiresNodeExecution(node) {
				nr.History = append(nr.History, HistoryRow{From: nr.Phase, To: nr.Phase, On: EdgeNodeExecuteError,
					At: stampNano(rec.ReceivedAt), Note: "NodeExecute 执行器未启用"})
				nr.Status = RunFailed
			}
		}
	}
	// service 落点钩子（2026-11-28 sybran-release-update 用户自有 workflow 首条真派发——
	// 与 ops 钩子同缺口同修法：受理首步直落 unit=service 且 ServiceSpawner 已挂接 → 挂起+
	// 启动派发；既有 spec 的 service 节点均在相位链中后段（经 Advance 落点）不受影响）。
	if nr.Status == RunRunning && r.opts.ServiceSpawns != nil && Phase(nr.Phase) != AwaitingApproval {
		if node, ok := serviceNodeOf(nr.Nodes, nr.Phase); ok {
			nr.History = append(nr.History, HistoryRow{From: nr.Phase, To: nr.Phase, On: EdgeServiceSpawn, At: stampNano(rec.ReceivedAt)})
			nr.Status = RunSuspended
			nr.SuspendWhy = SuspendService
			judgeQ = append(judgeQ, spawnReq{kind: spawnKindService, run: nr, node: node})
		}
	}
	if nr.Status == RunRunning && Phase(nr.Phase) != AwaitingApproval {
		if node, ok := agentCLINodeOf(nr.Nodes, nr.Phase); ok {
			if r.agentCLISpawner(node) != nil {
				nr.History = append(nr.History, HistoryRow{From: nr.Phase, To: nr.Phase, On: EdgeAgentCLISpawn, At: stampNano(rec.ReceivedAt)})
				nr.Status = RunSuspended
				nr.SuspendWhy = SuspendAgentCLI
				judgeQ = append(judgeQ, spawnReq{kind: spawnKindAgentCLI, run: nr, node: node})
			} else if node.Connector != "" || node.PrerequisiteRef != "" {
				nr.History = append(nr.History, HistoryRow{From: nr.Phase, To: nr.Phase, On: EdgeAgentCLIError,
					At: stampNano(rec.ReceivedAt), Note: "ConnectorOps Agent 执行器未启用"})
				nr.Status = RunFailed
			}
		}
	}
	if node, ok := nodeOfPhase(nr.Nodes, nr.Phase); ok && nr.Status == RunRunning && node.PrerequisiteRef != "" {
		if sp := r.landAfterAdvanceLocked(&nr, nr.Phase); sp != nil {
			judgeQ = append(judgeQ, *sp)
		}
	}
	r.ring = append(r.ring, nr)
	r.circuitSeen[nr.Run] = string(nr.Status) // 熔断扫描基线（受理形态登记——终态迁移自下一轮起捕捉）
	// 写穿透（R-ENG §1）：run 落环同步 upsert 至挂接的 Store（run 是可演化投影——同 run
	// id 覆写最新形态；锁内同步入库与投影同序，失败只注记不翻转行为）。
	if r.opts.Store != nil {
		persistAppend("run 投影", r.opts.Store.AppendRun(runToRow(r.ring[len(r.ring)-1])))
	}
	// #339 异步补名：确定性源未命中（Title 空）且补名面（issue 标题现读/LLM 摘要）在挂接
	// 时锁外异步回填——StartRun 订阅路径零网络零 LLM（非阻塞契约）。
	if nr.Title == "" && (r.opts.IssueTitle != nil || r.opts.TitleSummarizer != nil) {
		r.asyncFillRunTitle(nr)
	}
	out.Accepted, out.RunID = true, nr.Run
	return
}

// containsPhase 序列内判定（纯函数）。
func containsPhase(phases []string, p string) bool {
	for _, x := range phases {
		if x == p {
			return true
		}
	}
	return false
}

// histAppend 运行轨迹追加（F-04——真实迁移留痕；Phase 改写前调用，from=改写前形态。
// 上限 64 行防长 run 无界增长——轨迹属投影面非账本，环挤出即随之消失）。
func histAppend(run *RunRecord, from, to, on string) {
	const histMax = 64
	if len(run.History) >= histMax {
		run.History = run.History[len(run.History)-histMax+1:]
	}
	run.History = append(run.History, HistoryRow{From: from, To: to, On: on, At: stampNano(time.Now()), SessionID: run.SessionID})
}

// AppendHistory 外部执行面（安装向导回滚/重试）往 run 轨迹追加一行（on=rollback/retry，
// note=回了什么/从哪步重试）：from/to=当前相位原样（不伪造迁移），沿用既有 history 上限与
// 写穿透。返回 false=run 不在环（诚实缺席，不编造 run 记录）。
func (r *RunLog) AppendHistory(runID int64, on, note string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	const histMax = 64
	if len(run.History) >= histMax {
		run.History = run.History[len(run.History)-histMax+1:]
	}
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: on,
		At: stampNano(time.Now()), SessionID: run.SessionID, Note: note})
	if r.opts.Store != nil {
		persistAppend("run 外部执行面留痕", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return true
}

// SweepStaleSuspended 挂起超时归宿（2026-12-04 req-stale-run-sweeper）：
// 把「suspended 且启动超过 threshold」的 run 收敛为 failed（带 why），
// 避免模型/连接器不可用期间挂住的 run 永久滞留（实测 12 小时累积 5,446 条）。
//
// sweepThresholdFor 挂起超时阈值的按原因放大（2026-12-05 实证修正）：base 缺省 30m 是
// 「等回执」的口径，但 nodeExecute/fanout 挂起有自己的执行预算/子流程兜底
// （nodeExecute=调用上限，fanout=childStaleJoinTimeout 逐子兜底）——统一 30m 会把仍在
// 正常工作的长任务收割掉（page-audit 全站审计 run 25684/25683 同轮误杀实证）。
// 放大口径：nodeExecute=节点预算（runGovernance.nodeExecute.timeout——与执行面同源，
// #270 B1 迁移后 env 形态只在兼容窗口内经 scheme.RunGovernance 兜底）；
// fanout=base×2（join 兜底在子级，父级只做最终保险机制）。
func sweepThresholdFor(base time.Duration, suspendWhy string, gov scheme.RunGovernanceConfig) time.Duration {
	return sweepThresholdForBudget(base, suspendWhy, gov, 0)
}

// sweepThresholdForBudget #363：service 分支优先取本 run 生效预算（大件 120m），无分档
// 预算（budget<=0）=既有 sweepThresholdFor 口径零翻转。sweep 与挂起闸同源——否则大件
// 放宽到 120m 也会被 70m sweep 终态化（#347/#360 收割循环换谁杀 run 而已）。
func sweepThresholdForBudget(base time.Duration, suspendWhy string, gov scheme.RunGovernanceConfig, budget time.Duration) time.Duration {
	if base <= 0 {
		base = 30 * time.Minute
	}
	switch suspendWhy {
	case "nodeExecute":
		if gov.NodeExecuteTimeout > 0 {
			return gov.NodeExecuteTimeout + 10*time.Minute // 预算到点后由执行面自报失败；sweep 只做溢出保险机制
		}
		return base * 3
	case "fanout":
		return base * 2
	case "service":
		if budget > serviceSuspendTimeout {
			return budget + 10*time.Minute // 分档预算同源 +10m 溢出保险机制
		}
		// service 挂起与挂起闸同源放宽（2026-12-07 诊断 run 28540/28541 实证：长 developer
		// 会话被 20m 闸收尸后，30m sweep 自 run 起点再终态化——重试刷新不了 StartedAt 起算，
		// 闸放宽而 sweep 不放 = 只是换谁杀 run）。声明值 > base 才放大（缺省 20m<30m=零翻转）；
		// +10m 溢出保险机制与 nodeExecute 同口径。
		if gov.ServiceSuspendTimeout > base {
			return gov.ServiceSuspendTimeout + 10*time.Minute
		}
		return base
	}
	return base
}

// governance 运行治理生效配置（#270 B1 取值优先级单点——scheme.RunGovernance 唯一解析；
// opts.Scheme 缺席=nil=env 兜底 > 缺省既有口径零翻转）。
func (r *RunLog) governance() scheme.RunGovernanceConfig {
	if r == nil {
		return scheme.RunGovernanceDefaults()
	}
	return r.opts.Scheme.RunGovernance()
}

// 不碰：AwaitingApproval（等人是合法状态）、非 suspended、已收敛过的（lastError 含标记=幂等）。

// dryRun=true 只统计不写（先看规模再落地）。返回 (扫描到的候选数, 实际收敛数)。
func (r *RunLog) SweepStaleSuspended(threshold time.Duration, now time.Time, dryRun bool) (candidates int, swept int) {
	// issue #420：进锁有界化（8s 预算）——写路径滞留时 Lock 无界等待会把 sweep goroutine
	// 整个卡死（prod 实证：sweep 轮静默停止、超阈 suspended run 永不收敛、manual-resume 同
	// 锁挂死）。预算内未得锁=本轮跳过（诚实注记可见），goroutine 存活下轮重试。
	if !lockMuBounded(&r.mu, 8*time.Second) {
		fmt.Fprintf(os.Stderr, "cored: run 挂起超时扫描 跳过本轮（run 锁忙超 8s——写路径滞留；下轮重试）\n")
		return 0, 0
	}
	defer r.mu.Unlock()
	var respawnQ []spawnReq // heal-413：respawn 派发出锁收集（非阻塞契约同款）
	if threshold <= 0 {
		threshold = 30 * time.Minute
	}
	for i := range r.ring {
		run := &r.ring[i]
		// #319 triggered 超时收割：受理未起跑 run（零投影/交接失败）超 SweepStuckTTL 零推进
		// =终态缺口——落 failed 收口，不无限占 timer 互斥（issue #319 run35 实证：triggered
		// 5h40m 挡死全 loop timer 轮点）。triggered=从未起跑（零 phase/零 session/零在途
		// 写面），收割不丢任何执行态——不走 dryRun/apply 闸（那道闸是给「有在途证据的
		// suspended/running」的保险）；幂等=翻 failed 终态后不再进本支。
		if run.Status == RunTriggered {
			ttl := r.governance().SweepStuckTTL
			if !run.StartedAt.IsZero() && now.Sub(run.StartedAt) >= ttl {
				candidates++
				run.Status = RunFailed
				const histMaxT = 64
				if len(run.History) >= histMaxT {
					run.History = run.History[len(run.History)-histMaxT+1:]
				}
				run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: "sweep-triggered",
					At: stampNano(now), Note: fmt.Sprintf("triggered 超时收割（受理超 %s 从未起跑——零推进零 session，终态缺口收口，issue #319）", ttl)})
				if r.opts.Store != nil {
					persistAppend("run triggered 超时收割", r.opts.Store.AppendRun(runToRow(*run)))
				}
				swept++
			}
			continue
		}
		if run.Status != RunSuspended {
			continue
		}
		if run.Phase == "AwaitingApproval" {
			continue // 合法等人
		}
		if run.SuspendWhy == "sweep-timeout" {
			continue // 已收敛（幂等）
		}
		eff := sweepThresholdForBudget(threshold, run.SuspendWhy, r.governance(), r.serviceTimeoutForRun(*run))
		started := run.StartedAt
		if run.SuspendWhy == SuspendNodeExecute {
			if dispatched, err := time.Parse(time.RFC3339Nano, lastNodeExecuteDispatch(*run)); err == nil {
				started = dispatched
			}
		}
		if !started.IsZero() && now.Sub(started) < eff {
			continue
		}
		candidates++
		if dryRun {
			continue
		}
		// heal-413 修复：suspended 超阈不再直接终态化——先自动 respawn 一次（形态
		// service-retry，Actor=workflow-engine，#413 第 3 项同形态；prod 实证 run 30200：
		// inner 重入 1s 后被 sweep 按 started_at 老锚直接 sweep-timeout 杀掉，零 respawn
		// 机会）。respawn 不可落点（节点投影/执行面缺席、SuspendFanout=子流程已在册重派会
		// 重复执行）或已 respawn 过（再超阈）→ service-timeout 失败终态（缺口可见）。
		// StartedAt=now 锚刷新：respawn 后重新计时（再超阈才落终态，同挂起闸锚语义）。
		if why, node, ok := sweepRespawnTargetLocked(run); ok && serviceRetryCount(run.History) < serviceMaxRetries {
			at := stampNano(now)
			run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeServiceRetry,
				Actor: "workflow-engine", At: at, SessionID: run.SessionID,
				Note: fmt.Sprintf("挂起超时（超过 %s 无回执/无推进）——sweep 自动 respawn 一次（同节点再发一次 spawn；再超阈落 service-timeout 终态；#413 第 3 项）", eff)})
			appendInterventionLocked(run, HumanIntervention{Kind: InterventionAutoRespawn,
				Node: node.Name, Phase: run.Phase, Actor: "workflow-engine", At: at,
				Decision: "自动 respawn 节点",
				Content:  "run 挂起超阈——sweep 自动 respawn（同节点再发一次 spawn，形态 service-retry；再超阈落 service-timeout 终态）"})
			run.StartedAt = now // respawn 锚刷新：重新计时（不刷新=sweep 自 run 受理起点起算会立即再判超阈）
			if r.opts.Store != nil {
				persistAppend("run 挂起超时自动 respawn", r.opts.Store.AppendRun(runToRow(*run)))
			}
			respawnQ = append(respawnQ, spawnReq{kind: why, run: *run, node: node, retry: true})
			continue
		}
		reason := fmt.Sprintf("挂起超时（超过 %s 无回执/无推进——已 respawn 过或不可重派）：相位=%s 原挂起=%s", eff, run.Phase, run.SuspendWhy)
		run.Status = RunFailed
		run.SuspendWhy = ""
		const histMax = 64
		if len(run.History) >= histMax {
			run.History = run.History[len(run.History)-histMax+1:]
		}
		run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: "service-timeout",
			Actor: "workflow-engine", At: stampNano(now), SessionID: run.SessionID, Note: reason})
		if r.opts.Store != nil {
			persistAppend("run 挂起超时收敛", r.opts.Store.AppendRun(runToRow(*run)))
		}
		swept++
	}
	// respawn 派发出锁（非阻塞契约同款——dispatchSpawnReq 实现侧自锁落环；heal-413：
	// 派发本身不阻塞 sweep 轮——service/plan 同步桥已改 goroutine 异步）。
	for _, sp := range respawnQ {
		r.dispatchSpawnReq(sp)
	}
	return candidates, swept
}

// sweepRespawnTargetLocked sweep 通路 respawn 落点解析（调用方持 r.mu）：按挂起原因定位
// 本相位节点投影与派发形态。SuspendFanout=不可 respawn（子流程已在册重派会重复执行——与
// manualRespawnLocked 同判）；返回 ok=false=不可重派（调用方直落 service-timeout 终态）。
func sweepRespawnTargetLocked(run *RunRecord) (string, NodeView, bool) {
	if run == nil || run.Status != RunSuspended {
		return "", NodeView{}, false
	}
	switch run.SuspendWhy {
	case SuspendService:
		if node, ok := serviceNodeOf(run.Nodes, run.Phase); ok {
			return spawnKindService, node, true
		}
	case SuspendInner:
		if node, ok := innerNodeOf(run.Nodes, run.Phase); ok {
			return spawnKindInner, node, true
		}
	case SuspendOps:
		if node, ok := opsNodeOf(run.Nodes, run.Phase); ok {
			return spawnKindOps, node, true
		}
	case SuspendNodeExecute:
		if node, ok := nodeExecuteNodeOf(run.Nodes, run.Phase); ok {
			return spawnKindNodeExecute, node, true
		}
	case SuspendPlan:
		if node, ok := planNodeOf(run.Nodes, run.Phase); ok {
			return spawnKindPlan, node, true
		}
	}
	return "", NodeView{}, false
}

// SweepStaleSuspendedStore 扫**持久层**的挂起 run 并收敛（2026-12-04 修正）：
// 上一版只扫内存 ring（容量 256），而库里 suspended 有 5,897 条——所以「候选=0」形同虚设。
//
// 判据与 ring 版一致：status=suspended ∧ phase≠AwaitingApproval ∧ 起始超阈值 ∧ 非已收敛。
// dryRun=true 只统计。返回 (候选数, 已收敛数)。
func (r *RunLog) SweepStaleSuspendedStore(threshold time.Duration, now time.Time, dryRun bool) (candidates int, swept int) {
	if r.opts.Store == nil || threshold <= 0 {
		if threshold <= 0 {
			threshold = 30 * time.Minute
		}
		if r.opts.Store == nil {
			return 0, 0
		}
	}
	list, ok := r.opts.Store.(interface {
		ListRuns(limit int, since int64) ([]runtimestore.RunRow, error)
	})
	if !ok {
		return 0, 0
	}
	const page = 2000
	var since int64
	scanned := 0
	// 诊断（runGovernance.debug.sweep 声明——2026-12-17 起 env 形态作废）：把库里看到的
	// status/phase 分布打出来，用于回答「SQL 说有 16 条、Go 扫出 0 条」这类同谓词不同结果的问题。
	seenStatus := map[string]int{}
	seenPhase := map[string]int{}
	debug := diagSweep // runGovernance.debug.sweep 声明注入（SetDebugFlags 单点）
	// 进度留痕（2026-12-04 教训：上一版首轮「无声跑」，没人能判断是没跑完还是卡死）。
	for {
		rows, err := list.ListRuns(page, since)
		if err != nil || len(rows) == 0 {
			break
		}
		for _, row := range rows {
			if row.Run > since {
				since = row.Run
			}
			if debug {
				seenStatus[row.Status]++
				seenPhase[row.Phase]++
			}
			// 2026-12-04 扩展：running 也需要归宿——实测 3,755 条 running 超 1 小时、
			// 3,589 条超 6 小时（Planning 2,255 / Analyzing 1,490），全部无推进。
			// 判据用 started_at 超 stuckTTL（默认 6h，够保守，不与正常长任务冲突；
			// #270 B1：runGovernance.sweep.stuckTTL 声明可调，env 形态兼容窗口兜底）。
			stuckTTL := r.governance().SweepStuckTTL
			if row.Status == RunRunning {
				if t, perr := time.Parse(time.RFC3339Nano, row.StartedAt); perr == nil && now.Sub(t) >= stuckTTL {
					candidates++
					if !dryRun {
						msg := fmt.Sprintf("运行超时（超过 %s 无推进）：相位=%s", stuckTTL, row.Phase)
						row.Status = RunFailed
						hist := []HistoryRow{}
						_ = json.Unmarshal([]byte(row.HistoryJSON), &hist)
						if len(hist) >= 64 {
							hist = hist[len(hist)-63:]
						}
						hist = append(hist, HistoryRow{From: row.Phase, To: row.Phase, On: "sweep-stuck",
							At: stampNano(now), SessionID: row.SessionID, Note: msg})
						if b, e := json.Marshal(hist); e == nil {
							row.HistoryJSON = string(b)
						}
						if aerr := r.opts.Store.AppendRun(row); aerr == nil {
							swept++
						}
					}
				}
				continue
			}
			// #319 triggered 超时收割（与运行环同形态 sweep-triggered）：受理未起跑 run 超
			// stuckTTL 零推进=终态缺口——落 failed，不无限占 timer 互斥（run35 实证）。
			// triggered=零 phase/零 session/从未起跑，收割不丢执行态——不走 dryRun/apply 闸；
			// 幂等=翻 failed 终态后不再进本支。
			if row.Status == RunTriggered {
				ttl := r.governance().SweepStuckTTL
				if t, perr := time.Parse(time.RFC3339Nano, row.StartedAt); perr == nil && now.Sub(t) >= ttl {
					candidates++
					msg := fmt.Sprintf("triggered 超时收割（受理超 %s 从未起跑——零推进零 session，终态缺口收口，issue #319）", ttl)
					row.Status = RunFailed
					var histT []HistoryRow
					if json.Unmarshal([]byte(row.HistoryJSON), &histT) != nil {
						histT = nil
					}
					const histMaxT = 64
					if len(histT) >= histMaxT {
						histT = histT[len(histT)-histMaxT+1:]
					}
					histT = append(histT, HistoryRow{From: row.Phase, To: row.Phase, On: "sweep-triggered",
						At: stampNano(now), Note: msg})
					if b, e := json.Marshal(histT); e == nil {
						row.HistoryJSON = string(b)
					}
					if aerr := r.opts.Store.AppendRun(row); aerr == nil {
						swept++
					}
				}
				continue
			}
			if row.Status != RunSuspended || row.Phase == "AwaitingApproval" {
				continue
			}
			// heal-413：环内在册 run 由 SweepStaleSuspended（运行环）同一拍处置——store 版
			// 只兜运行环外存量（防双写：运行环 respawn 的 service-retry 行/锚刷新 store 版看不到，
			// 会对同一 run 重复 respawn/终态化）。
			r.mu.Lock()
			inRing := r.indexOfRunLocked(row.Run) >= 0
			r.mu.Unlock()
			if inRing {
				continue
			}
			if strings.Contains(row.HistoryJSON, "sweep-timeout") {
				continue // 已收敛（幂等）
			}
			spec := specFromJSON(row.SpecJSON)
			suspendWhy := spec["suspendWhy"]
			eff := sweepThresholdForBudget(threshold, suspendWhy, r.governance(),
				r.serviceTimeoutForRun(RunRecordFromRow(row))) // #363 分档预算同源（内存/Store 两扫同口径）
			if t, perr := time.Parse(time.RFC3339Nano, row.StartedAt); perr == nil && now.Sub(t) < eff {
				continue
			}
			candidates++
			if dryRun {
				continue
			}
			// heal-413：运行环外存量同 respawn-once 口径——首超阈落 service-retry 行
			// （Actor=workflow-engine）+ auto-respawn 介入点（写 spec 侧车 interventions）
			// 并刷新 StartedAt 锚重新计时；再超阈落 service-timeout 失败终态。store 行无
			// 节点投影（Nodes 不入列）——respawn 派发交还运行环/下轮重入环时接管，此处只
			// 留痕+重计时。
			if row.HistoryJSON == "" || row.HistoryJSON == "[]" {
				row.HistoryJSON = "[]"
			}
			var hist []HistoryRow
			if json.Unmarshal([]byte(row.HistoryJSON), &hist) != nil {
				hist = nil
			}
			const histMax = 64
			if len(hist) >= histMax {
				hist = hist[len(hist)-histMax+1:]
			}
			if suspendWhy != SuspendFanout && serviceRetryCount(hist) < serviceMaxRetries {
				at := stampNano(now)
				hist = append(hist, HistoryRow{From: row.Phase, To: row.Phase, On: EdgeServiceRetry,
					Actor: "workflow-engine", At: at, SessionID: row.SessionID,
					Note: fmt.Sprintf("挂起超时（超过 %s 无回执/无推进）——sweep 自动 respawn 一次（store 运行环外存量：留痕+锚重计时，重派由重入环后的引擎轮承接；再超阈落 service-timeout 终态；#413 第 3 项）", eff)})
				ivs := parseJSONT[[]HumanIntervention](spec["interventions"])
				ivs = append(ivs, HumanIntervention{Kind: InterventionAutoRespawn, Phase: row.Phase,
					Actor: "workflow-engine", At: at,
					Decision: "自动 respawn 节点",
					Content:  "run 挂起超阈（运行环外存量）——sweep 自动 respawn 留痕+重计时（再超阈落 service-timeout 终态）"})
				spec["interventions"] = mustJSON(ivs)
				spec["suspendWhy"] = suspendWhy
				row.SpecJSON = mustJSON(spec)
				if b, e := json.Marshal(hist); e == nil {
					row.HistoryJSON = string(b)
				}
				row.StartedAt = stampNano(now) // respawn 锚刷新：重新计时（不刷新=下一轮立即再判超阈直落终态）
				if aerr := r.opts.Store.AppendRun(row); aerr == nil {
					continue // respawn 轮不计收敛（run 仍挂起——再超阈由下轮终态化）
				}
				continue
			}
			msg := fmt.Sprintf("挂起超时（超过 %s 无回执/无推进——已 respawn 过或不可重派）：相位=%s", eff, row.Phase)
			row.Status = RunFailed
			spec["suspendWhy"] = ""
			row.SpecJSON = mustJSON(spec)
			hist = append(hist, HistoryRow{From: row.Phase, To: row.Phase, On: "service-timeout",
				Actor: "workflow-engine", At: stampNano(now), SessionID: row.SessionID, Note: msg})
			if b, e := json.Marshal(hist); e == nil {
				row.HistoryJSON = string(b)
			}
			if aerr := r.opts.Store.AppendRun(row); aerr == nil {
				swept++
			}
		}
		scanned += len(rows)
		if scanned%(page*2) == 0 || len(rows) < page {
			fmt.Fprintf(os.Stderr, "cored: run 超时扫描进度 已扫=%d 命中=%d 已写=%d dryRun=%v\n",
				scanned, candidates, swept, dryRun)
		}
		if len(rows) < page {
			break
		}
	}
	if debug {
		fmt.Fprintf(os.Stderr, "cored: run 超时扫描诊断 已扫=%d status=%v phase=%v\n", scanned, seenStatus, seenPhase)
	}
	return candidates, swept
}

// State 查询快照（拷贝返回，调用方可安全持有；runs 旧→新）。
func (r *RunLog) State() RunState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stateLocked()
}

// StateBounded 有界快照读（batch-judge-regression）：budget 内拿到锁=同 State()；
// 超时=ok=false（调用方诚实降级——judge 判据读面缺席优于无限期等锁；prod run
// 30341/30455 实证：judge 轮在 runs 投影读上无限期等锁，handling-statuses 段
// 37min 无 done 无 fail，goroutine 活到进程重启才消失）。ok=false=零副作用。
func (r *RunLog) StateBounded(budget time.Duration) (RunState, bool) {
	if !lockMuBounded(&r.mu, budget) {
		return RunState{}, false
	}
	defer r.mu.Unlock()
	return r.stateLocked(), true
}

// stateLocked 快照拷贝（调用方持 r.mu）。
func (r *RunLog) stateLocked() RunState {
	runs := make([]RunRecord, len(r.ring))
	copy(runs, r.ring)
	drops := make([]BatchDedupDrop, len(r.batchDrops))
	copy(drops, r.batchDrops)
	return RunState{Started: r.started, Dropped: r.dropped, Advances: r.advances, Braked: r.braked, Capped: r.capped, Disabled: r.disabled, EntryFiltered: r.entryFiltered, Gated: r.gated, SelfApproved: r.selfApproved, ApprovalTimedOut: r.approvalTimedOut, ServiceTimedOut: r.serviceTimedOut, ServiceProbeRetried: r.serviceProbeRetried, ServiceProbeTimedOut: r.serviceProbeTimedOut, InnerRetried: r.innerRetried, InnerTimedOut: r.innerTimedOut, SuspendedStallTimedOut: r.suspendedStallTimedOut, FanoutZeroJoinTimedOut: r.fanoutZeroJoinTimedOut, SignalMissed: r.signalMissed, BatchJoined: r.batchJoined, BatchDeduped: r.batchDeduped, BatchDedups: drops, TimerSkipped: r.timerSkipped, CircuitBroken: r.circuitBroken, Runs: runs}
}

// stepByTable 迁移判定（v0.25 显式迁移表首段，workflows 规则 14——纯查表）：声明表内命中
// from+on 行 → to；未命中=零迁移（ok=false，原相位保留）。判定器从「序列前进」泛化为
// 「声明表驱动」：受理首步（on=advance）与审批边（on=ApprovalGranted/ApprovalRejected）
// 共用同一查表落点——序列前进=表的特例（表=序列物化相邻行，MaterializeTransitions），
// 非相邻迁移按表命中（驳回边=表的首处非相邻行，机械判别器）。行为面不变：既有序列语义
// 零翻转（物化相邻行⟷序列前进等价）。
func stepByTable(table []TransitionRow, from, on string) (string, bool) {
	for _, t := range table {
		if t.From == from && t.On == on {
			return t.To, true
		}
	}
	return from, false
}

// RunAnchor 派发 route 原文 → run 锚名与声明来源（v0.37 console 读面第二段导出面：
// `GET /v1/workflows` 聚合投影按 dispatch 决议归档计数时复用同一锚解析——聚合与 run 投影
// 同一解析函数，无双源；空锚=""）。source 词汇：builtin=内置注册表命中；object=平台对象引用。
func RunAnchor(routeTarget string) (wf, source string) {
	wf, source, _, _ = resolveRunAnchor(routeTarget)
	return wf, source
}

// resolveRunAnchor 命中行 route 原文 → run 投影的 workflow 锚（纯映射；引擎主体第三段 v0.15）。
// 口径见包注释；直接引用按 builtin 注册表解析，未命中=平台对象引用（SpecObject，锚保留、
// 相位/表皆零投影——对象 spec 随文档面，投影由装配层注入的解析面承接，v0.27 表投影+v0.28
// 相位投影）。
func runAnchorName(routeTarget string) string {
	if name, ok := strings.CutPrefix(routeTarget, "workflows/"); ok && name != "" {
		return name
	}
	if _, ok := strings.CutSuffix(routeTarget, "-workflow"); ok && routeTarget != "-workflow" {
		return ReconcileWorkflow
	}
	return ""
}

func resolveRunAnchor(routeTarget string) (wf, source string, phases []string, trans []TransitionRow) {
	name := runAnchorName(routeTarget)
	if name == "" {
		return "", "", nil, nil
	}
	if IsBuiltin(name) {
		spec := Builtin(name)
		return spec.Name, SpecBuiltin, phaseNames(spec.Phases), transitionRows(spec.Transitions)
	}
	return name, SpecObject, nil, nil
}

func (r *RunLog) resolveStartRoute(route string) string {
	name := runAnchorName(route)
	if r.opts.RouteAlias != nil && name != "" {
		if alias, ok := r.opts.RouteAlias(name); ok && alias != "" && alias != name {
			return "workflows/" + alias
		}
	}
	return route
}

func (r *RunLog) workflowTarget(route string) string {
	return runAnchorName(r.resolveStartRoute(route))
}

// phaseNames 相位序列投影为字符串切片（声明面 → 留痕面；顺序保留）。
func phaseNames(ps []Phase) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	return out
}

// 编译期断言：RunLog 满足 RunSink 与 ResumeSink（审批信号能力，v0.24）。
var (
	_ RunSink    = (*RunLog)(nil)
	_ ResumeSink = (*RunLog)(nil)
)

// PurgeWorkflowHistory 真删某 workflow 的运行时历史：进程内投影环 + 持久投影行
// （rt_run_records / rt_service_spawns / rt_dispatch_records）。
// 2026-12-02 用户令「B：真删」——把只剩历史残留的 workflow 名从控制台彻底清掉。
// 边界：只清运行时投影，event_log/apply_log 审计账本不在本域（删这里 ≠ 抹事件账）。
func (r *RunLog) PurgeWorkflowHistory(workflow string) runtimestore.HistoryPurge {
	var out runtimestore.HistoryPurge
	if r == nil || workflow == "" {
		return out
	}
	r.mu.Lock()
	keep := r.ring[:0]
	n := 0
	for _, run := range r.ring {
		if run.Workflow == workflow {
			n++
			continue
		}
		keep = append(keep, run)
	}
	r.ring = keep
	store := r.opts.Store
	r.mu.Unlock()
	out.Runs = n
	if store != nil {
		if p, err := store.DeleteWorkflowHistory(workflow); err == nil {
			out.Spawns = p.Spawns
			out.Dispatches = p.Dispatches
			if p.Runs > out.Runs {
				out.Runs = p.Runs
			}
		}
	}
	return out
}

// DeleteRun 真删单条 run 的运行时投影：进程内环 + 持久投影行（rt_run_records 该 run、
// rt_service_spawns 同 run）。2026-12-02 用户令「运行时也可以删除」——单条删，不动同名
// 其余 run；event_log/apply_log 审计账本不在本域（删这里 ≠ 抹事件账）。
// 在途闸在 HTTP 面（非终态 run 409）——本方法只管入库。
func (r *RunLog) DeleteRun(run int64) runtimestore.HistoryPurge {
	var out runtimestore.HistoryPurge
	if r == nil || run <= 0 {
		return out
	}
	r.mu.Lock()
	keep := r.ring[:0]
	n := 0
	for _, rr := range r.ring {
		if rr.Run == run {
			n++
			continue
		}
		keep = append(keep, rr)
	}
	r.ring = keep
	store := r.opts.Store
	r.mu.Unlock()
	out.Runs = n
	if store != nil {
		if p, err := store.DeleteRun(run); err == nil {
			out.Spawns = p.Spawns
			if p.Runs > out.Runs {
				out.Runs = p.Runs
			}
		}
	}
	return out
}

// allowProduction 产出限速（默认 60 秒内最多 30 个 run；#270 B1 迁移——
// runGovernance.runRate.{max,window} 声明可调，max<=0 关断；env 形态 CORE_SYSTEM_RUN_RATE_MAX /
// _WINDOW 在兼容窗口内经 scheme.RunGovernance 兜底）。超限=拒绝受理并返回人话原因。
func (r *RunLog) allowProduction() (bool, string) {
	gov := r.governance()
	maxN := gov.RunRateMax
	win := gov.RunRateWindow
	if maxN <= 0 {
		return true, ""
	}
	now := time.Now()
	r.prodMu.Lock()
	defer r.prodMu.Unlock()
	// 滑出窗口
	keep := r.prodWindow[:0]
	for _, t := range r.prodWindow {
		if now.Sub(t) < win {
			keep = append(keep, t)
		}
	}
	r.prodWindow = keep
	if len(r.prodWindow) >= maxN {
		if len(r.prodWindow)%10 == 0 {
			fmt.Fprintf(os.Stderr, "cored: run 产出限速 拒绝受理（%s 内已受理 %d 个，上限 %d）\n", win, len(r.prodWindow), maxN)
		}
		return false, fmt.Sprintf("run 产出限速：%s 内已受理 %d 个（上限 %d）", win, len(r.prodWindow), maxN)
	}
	r.prodWindow = append(r.prodWindow, now)
	return true, ""
}

// ArchiveTerminalRuns 归档终态 run（opt-44）：删除 status∈终态 ∧ started_at 早于 now-olderThan 的行。
// 只动运行投影（rt_run_records），event_log/apply_log 审计账不动。返回删除行数。
func (r *RunLog) ArchiveTerminalRuns(olderThan time.Duration) (int, error) {
	if r.opts.Store == nil {
		return 0, nil
	}
	p, ok := r.opts.Store.(interface {
		PurgeTerminalRuns(time.Time) (int, error)
	})
	if !ok {
		return 0, nil
	}
	if olderThan <= 0 {
		olderThan = 7 * 24 * time.Hour
	}
	return p.PurgeTerminalRuns(time.Now().Add(-olderThan))
}

// specSuspendWhyOf store 行 → suspendWhy（spec 侧车 JSON；解析失败=零值诚实降级）。
func specSuspendWhyOf(row runtimestore.RunRow) string {
	var spec map[string]string
	if err := json.Unmarshal([]byte(row.SpecJSON), &spec); err != nil {
		return ""
	}
	return spec["suspendWhy"]
}

// ChatTaskRun resolves a task from a trusted core event. Within a single
// session, a repeated submission may be coalesced before the bus assigns a
// downstream run, so retain the original event id in the receipt.
func (r *RunLog) ChatTaskRun(involved, dedup string) (int64, string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		v := &r.ring[i]
		if v.ParentRun == 0 && v.Type == ChatTaskEvent && v.Involved == involved && v.DedupKey == dedup && v.EventID != "" {
			return v.Run, v.Workflow, v.EventID
		}
	}
	return 0, "", ""
}
