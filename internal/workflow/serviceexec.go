// serviceexec.go —— service 节点 session 执行面（2026-11-27 用户裁决「builtin 的 service 的
// agent 可以用 session 来解决。突破下限制」——workflow.md §1.3）。
//
// 语义：run 推进落到 unit=service 节点（developer-system / verify / deploy-system）时，run
// **挂起在该节点**（status=suspended，suspendWhy=service，history 行 on=service-spawn），
// 同轮产出一条 ServiceSpawnRecord 启动投影——引擎为 service 的 agent（ServiceDesc.instances
// .agentRefs，装配面解析回填）**开一个执行 session**：contextPassing 上一轮上下文作为首轮
// 输入注入（wake 桥/task-spawn 桥同族通路——固定命令、载荷经 stdin、零 shell 拼接）；
// session 心跳终结（部署侧发布 ServiceSessionCompleted 事件）→ run 沿表续行（ServiceSignal），
// 续行 history 行回填真实会话锚。**突破两条既有限制**：①service 节点执行从 declared-deferred
// 变真实通路；②「workflow 直挂 agent 必须 headless」只约束 workflow 直接挂载的 agent 节点，
// service 内部 agent 挂 ServiceDesc.instances.agentRefs，由 service 以 session 驱动（agent.md
// 两类形态边界注记同账）。
//
// 零翻转口径（与 VerifyGate/Brakes 同范式）：RunOptions.ServiceSpawns 缺席（nil）=既有行为面
// 零翻转——service 节点照旧纯查表推进，不挂起不启动（装配层显式挂接才生效）。
//
// 解耦边界（诚实投影，与 wake.go/dispatch.go 同构）：启动投影=引擎已受理该节点的 session
// 启动 + agent 锚投影——**投影出现 ≠ session 已执行完毕**（执行面在 session 域：心跳/终结
// 随 sessionliveness 与部署侧完成事件；本面只证明引擎面的启动接线在位）。会话锚回执
// （sessionId 优先，缺席=pid:<n> 降级锚——wake 桥 G-08 同形态）经 AttachSession 异步回填。
package workflow

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// service 信号族（completion 信号——scheme.yaml eventTypes 注册后经总线主干到达；hub 按
// 族转发，审批信号族 ResumeSignal 同款「run 域迁移事件不是新对账触发」口径——不另起 run）。
const (
	// SignalServiceDone service 执行 session 完成信号（部署侧 session 退出后经事件注入面
	// 发布；involved=Workflow/<scope>/<name> 寻径，Run 定向可选）。
	SignalServiceDone = schemelib.EventTypeServiceSessionCompleted
)

// isServiceSignalType 事件类型是否 service 信号族（hub 转发闸——廉价前置判定）。
func isServiceSignalType(typ string) bool {
	return typ == SignalServiceDone
}

// service 节点挂起/启动投影状态词。
const (
	// SuspendService 挂起原因词（RunRecord.SuspendWhy——「相位机等待外部信号」的细分投影：
	// service=session 执行中，与审批闸锚挂起区分）。
	SuspendService = "service"
	// SpawnSpawned 启动已受理。
	SpawnSpawned = "spawned"
	// SpawnCompleted session 完成（部署侧完成信号回填——run 已可续行）。
	SpawnCompleted = "completed"
	// SpawnFailed session 失败退出（run 保持挂起——缺口可见，人不批不续行）。
	SpawnFailed = "failed"
	// SpawnStale 在途启动投影已被超时重试收口（死会话/失联 pid——#126 cleanup-stale）。
	// 翻此态即解除单飞锁，令随后的重试启动能真正落新投影（新 seq/新会话锚）；非在途
	// 投影=w5drain/w6resume 扫描天然不再计其为 unresolved 会话。
	SpawnStale = "stale"
	// SpawnError 启动投递前/投递时桥不可达（#247 端口漂移：addr 陈旧→connection refused）。
	// 与 SpawnSpawned 区分：spawn-error=本次受理根本没有到达宿主（无 pid/无 session 锚），
	// 不再留「spawned 空壳下一秒 stale」的假在途行；连续 2 次即失败终态。
	SpawnError = "spawn-error"
	// EdgeServiceSpawn service 落点迁移行形态（history on——迁移+挂起一体留痕）。
	EdgeServiceSpawn = "service-spawn"
	// EdgeServiceSpawnResume service 完成续行行形态（history on——SessionID=真实会话锚回执）。
	EdgeServiceSpawnResume = "service-resume"
	// EdgeServiceRetry service 挂起超时自动重试行形态（issue #79——history on——Note=重试
	// 原因；run 保持挂起，同节点再派发一次启动；兼作下一次超时判定的计时锚）。
	// #413 第 3 项：该动作即 spawn 超时无回执的**自动 respawn**——介入点形态
	// InterventionAutoRespawn 沿用 manual-respawn（manual_control.go）的 respawn 形态。
	EdgeServiceRetry = "service-retry"
	// EdgeServiceSpawnError service 桥不可达的失败终态行形态（#247——history on——Note=
	// 原因（含 addr/端口），Evidence=结构化证据（env/file/active addr/failureEdge））；
	// run 直接 failed 并通知父 join，不再空等 20min 超时。
	EdgeServiceSpawnError = "spawn-error"
	// EdgeServiceTimeout service 挂起超时的失败终态行形态（issue #79——history on——会话在
	// 无完成回执的情况下 dispose/失联（run253/254/262 实际「flush on a closed handle」实证
	// ——ServiceSignal 纯被动续行，会话异常终止不发信号），缺口可见，父 join 按失败如实计，
	EdgeServiceTimeout = "service-timeout"
	// serviceSuspendTimeout service 挂起（spawn 无完成回执）缺省阈值（issue #413 第 3 项：
	// 30min 缺省——可配面见 serviceTimeoutOf（RunOptions.ServiceSuspendTimeout / scheme
	// runGovernance.service.suspendTimeout / env 兜底均可覆盖）；spawn 受理即等确认回执
	// （AttachSession 会话锚回执），超时无回执 → 自动 respawn 一次（service-retry 行+
	// auto-respawn 介入点，形态沿用 manual-respawn），再超时 → service-timeout 失败终态
	// 留痕。原 #79/#82/#90 缺省 20min——2026-12-07 诊断（run 28540/28541）长 developer
	// 会话被短阈值误收尸，#413 统一放宽到 30min）。
	serviceSuspendTimeout = 30 * time.Minute
	// serviceProbeDefaultInterval service 挂起 pid 探活先行间隔缺省（issue #337 验收 2：
	// 5m 级 pid 探活先行——死会话重试从阈值等满压到 <10m；活会话零影响走既有阈值路径）。
	serviceProbeDefaultInterval = 5 * time.Minute
)

// serviceMaxRetries service 挂起超时自动重试次数（超阈值重试一次→再挂=失败终态；
// opsMaxRetries 同口径——#79 优化建议第 1 条「自动重试一次 service-spawn（新会话）」）。
const serviceMaxRetries = 1

// serviceSuspendedTooLong service 挂起是否超阈值（History 末条起跑锚起算——service-spawn /
// service-retry 皆锚，重试后重新计时；#39 retry-develop 回退落 service 节点的迁移行被改写为
// retry-develop（单行迁移不双写），故该词亦计锚——后到的 service-spawn 行在扫描序上自然覆盖；
// 纯查投影；重复 spawn 刷新起算点，完成信号一到 run 即不再 suspended 故不会误杀）。无锚/
// 时间戳不可解析=不判超时（保守防御，不误杀在途会话）。At=RFC3339Nano。
func serviceSuspendedTooLong(hist []HistoryRow, limit time.Duration) bool {
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].On == EdgeServiceSpawn || hist[i].On == EdgeServiceRetry || hist[i].On == EdgeRetryDevelop || hist[i].On == EdgePrerequisiteReady {
			at, err := time.Parse(time.RFC3339Nano, hist[i].At)
			if err != nil {
				return false
			}
			return time.Since(at) > limit
		}
	}
	return false
}

// serviceRetryCount 已自动重试次数（History 内 service-retry 行数——重试计数随轨迹留痕，
// 不引入新载荷键；恢复面从 run history 自然还原，零双源漂移）。
func serviceRetryCount(hist []HistoryRow) int {
	n := 0
	for _, h := range hist {
		if h.On == EdgeServiceRetry {
			n++
		}
	}
	return n
}

// serviceDeadProbeLocked service 挂起的 pid 探活先行判定（issue #337；调用方持 r.mu）。
// 判据链：
//  1. 挂起起跑锚龄 ≥ serviceProbeInterval（#337 验收 2 的 5m 级先行——早于阈值闸）；
//  2. opts.ServiceSpawnRecords 读面在场（进程内 ServiceSpawnLog 装配侧注入；缺席=零作用）；
//  3. 该 run+落点节点存在 spawned 在途投影（终态投影是收口史不是在途会话）；
//  4. 投影会话锚 pid 探活=确定死（signal 0=ESRCH——唯一死形态）。
//
// 返回：dead=true 时返回完整 ProbeOutcome 与挂起龄（用于轨迹 Evidence 入库与锁外
// OnServiceDeadProbe 提前落 transcript）；dead=false=不判死（含探活对象缺席/非 pid 锚/
// 进程在场——全部零翻转走既有阈值路径，不误杀在途会话）。
func (r *RunLog) serviceDeadProbeLocked(run *RunRecord) (ProbeOutcome, time.Duration, bool) {
	elapsed, ok := serviceProbeElapsedLastAnchor(run.History, time.Now())
	if !ok || elapsed < r.serviceProbeInterval() {
		return ProbeOutcome{}, 0, false
	}
	if r.opts.ServiceSpawnRecords == nil {
		return ProbeOutcome{}, 0, false
	}
	recs := r.opts.ServiceSpawnRecords()
	if len(recs) == 0 {
		return ProbeOutcome{}, 0, false
	}
	anchor := probeAnchorOf(recs, run.Run, serviceNodeNameOf(run.Nodes, run.Phase))
	out := probePidAnchor(anchor)
	if !out.Dead {
		return ProbeOutcome{}, elapsed, false
	}
	return out, elapsed, true
}

// serviceTimeoutProbeEvidenceLocked 阈值超时闸触发时的回执链定因诊断（issue #337 验收 1
// 「回执链根因定位：死进程 vs 丢回执」；调用方持 r.mu）。
// 读面缺席（ServiceSpawnRecords==nil）返回空串零翻转；在场时记录在途投影与探活快照，
// 区分「进程仍在场但无回执（疑似丢回执/卡死）」「无在途 spawned 投影（已翻终态或未落）」与
// 「锚缺席/非 pid 锚」。
func (r *RunLog) serviceTimeoutProbeEvidenceLocked(run *RunRecord) string {
	if r.opts.ServiceSpawnRecords == nil {
		return ""
	}
	recs := r.opts.ServiceSpawnRecords()
	nodeName := serviceNodeNameOf(run.Nodes, run.Phase)
	anchor := probeAnchorOf(recs, run.Run, nodeName)
	if anchor == "" {
		// 区分「无 spawned 在途投影」与「有 spawned 投影但锚未回填」
		for i := len(recs) - 1; i >= 0; i-- {
			if recs[i].Run == run.Run && recs[i].Node == nodeName {
				if recs[i].Status == SpawnSpawned {
					out := probePidAnchor("")
					return "threshold-timeout: " + out.Reason
				}
				return "threshold-timeout: 无在途 spawned 投影（最近投影 status=" + recs[i].Status + " session=" + recs[i].Session + "——非进程存活失联，属终态未续行/回执未达）"
			}
		}
		return "threshold-timeout: 无匹配启动投影（run+node 无在途记录——桥未受理或投影已挤出）"
	}
	out := probePidAnchor(anchor)
	return "threshold-timeout: " + out.Reason
}

// serviceNodeNameOf 相位 → service 节点名（spawn 投影键=node.Name 非相位词；未命中=相位词
// 兜底——旧代 run 节点投影缺席时锚检索仍可落相位形态，与 ServiceSignal 定位同口径）。
func serviceNodeNameOf(nodes []NodeView, phase string) string {
	for _, n := range nodes {
		if n.Phase == phase && n.Unit == schemelib.NodeUnitService {
			return n.Name
		}
	}
	return phase
}

// serviceTimeoutOf 生效 service 挂起超时阈值（RunOptions.ServiceSuspendTimeout 显式值>0
// 覆盖缺省；零值/负值=先 scheme runGovernance.service.suspendTimeout 热读（每轮现读，
// 声明>env 兜底>缺省——#270 迁移纪律；2026-12-07 诊断 run 28540/28541：长 developer 会话
// 被 20m 缺省误收尸，回执/commit 晚到不入账），再缺省——issue #79「可配阈值<=0 走缺省」）。
func (r *RunLog) serviceTimeoutOf() time.Duration {
	if r.opts.ServiceSuspendTimeout > 0 {
		return r.opts.ServiceSuspendTimeout
	}
	if d := r.governance().ServiceSuspendTimeout; d > 0 {
		return d
	}
	return serviceSuspendTimeout
}

// ServiceBudgetOfRun 装配层读面（briefing 组装用——与引擎超时闸同一分档函数，零双源漂移）。
// 读面缺席/计划项缺席=ok=false，载荷不编造预算形态。
func (r *RunLog) ServiceBudgetOfRun(run RunRecord) (ServiceBudget, bool) {
	if r == nil || r.opts.ServiceBudgetOf == nil {
		return ServiceBudget{}, false
	}
	return r.opts.ServiceBudgetOf(run)
}

// serviceBudgetForRun 本 run 生效的 service 会话预算（#363）：装配层预算分档读面在场时
// 按计划项规模现读（scheme 声明阈值），缺席=既有全局阈值零翻转。超时闸与 sweep 放大口径
// 同源读本函数——大件 120m 不会被 60m 固定预算在 Executing 收割。
func (r *RunLog) serviceBudgetForRun(run RunRecord) ServiceBudget {
	if r.opts.ServiceBudgetOf != nil {
		if b, ok := r.opts.ServiceBudgetOf(run); ok && b.Timeout > 0 {
			return b
		}
	}
	return ServiceBudget{Tier: ServiceBudgetTierDefault, Timeout: r.serviceTimeoutOf()}
}

// serviceTimeoutForRun 本 run 挂起闸生效阈值（预算分档同源）。
func (r *RunLog) serviceTimeoutForRun(run RunRecord) time.Duration {
	return r.serviceBudgetForRun(run).Timeout
}

// emitServiceCheckpoint 收割点 checkpoint 稿写面（#363）：只在有真实证据时回调装配层，
// 草稿含完成度（history 轨迹行）、会话锚与剩余形态；写面缺席=零翻转，panic 隔离不阻断运行环。
func (r *RunLog) emitServiceCheckpoint(run RunRecord) {
	if r.opts.ServiceCheckpointWriter == nil {
		return
	}
	var records []ServiceSpawnRecord
	if r.opts.ServiceSpawnRecords != nil {
		records = r.opts.ServiceSpawnRecords()
	}
	cp := CheckpointOf(run, records, serviceNodeNameOf(run.Nodes, run.Phase), r.serviceBudgetForRun(run))
	if cp == nil {
		return
	}
	func() {
		defer func() { _ = recover() }()
		r.opts.ServiceCheckpointWriter(run, cp)
	}()
}

// serviceGateLocked 停留门（与 fanout run138 门 / innerGate 同族缺口收口——#330
// 「Executing 30s 空翻 Verifying」病灶根因）：unit=service 节点经审批边（ApprovalGranted：
// judge 自判放行 / 人批 ResumeSignal）或判断词查表到达（这两路不走 landAfterAdvanceLocked）
// 时，run 驻留在 service 相位而落点判定只在 advance 步命中——下一轮 advance 直接把 service
// 节点机械跳过（run 28425 实际实证：developer-system develop 从未派发，Exec 相位 30s 翻
// Verifying 只启动 verify，零 diff 零 commit）。本门=驻留即补 landing（同款停留门语义）：
// 当前相位=unit=service ∧ History 无落点行（h.To==本相位的 service-spawn）→ 挂起+锁外派发；
// 会话完成 ServiceSignal 续行回本相位后本门放行（History 标记防重复）沿表 advance 离开。
// 受理首步钩子（run.go service 落点）与 landAfterAdvanceLocked 落点、retry-develop 回退落点
// 均已留 To==本相位行——门零重复派发。调用方持 r.mu；ServiceSpawns 缺席=零翻转（返回 nil
// 既有行为面不变）。
func (r *RunLog) serviceGateLocked(run *RunRecord) *spawnReq {
	if r.opts.ServiceSpawns == nil {
		return nil
	}
	node, ok := serviceNodeOf(run.Nodes, run.Phase)
	if !ok {
		return nil
	}
	for _, h := range run.History {
		if h.On == EdgeServiceSpawn && h.To == run.Phase {
			return nil // 本相位落点行在案（landAfter/受理首步/retry-develop/本门此前已补）——放行 advance 离开
		}
	}
	at := stampNano(time.Now())
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeServiceSpawn, At: at})
	run.Status = RunSuspended
	run.SuspendWhy = SuspendService
	if r.opts.Store != nil {
		persistAppend("run service 驻留补 landing", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return &spawnReq{kind: spawnKindService, run: *run, node: node}
}

// serviceNodeOf 相位 → service 执行单元节点（纯查投影；unit=service 才命中——gate/agent/
// connectops 节点不落本面）。
func serviceNodeOf(nodes []NodeView, phase string) (NodeView, bool) {
	for _, n := range nodes {
		if n.Phase == phase && n.Unit == schemelib.NodeUnitService {
			return n, true
		}
	}
	return NodeView{}, false
}

// ServiceSpawner run 域 service 节点 session 启动面（可选能力——RunOptions.ServiceSpawns
// 挂接；nil=零翻转口径）。实现须**非阻塞**（Advance 在订阅路径锁内收集、锁外派发）且
// **不得回调 RunLog**（进程内投影面；会话锚回执走 AttachSession 独立入口）。
type ServiceSpawner interface {
	// SpawnFromRun 一次启动受理：run 快照 + 落点节点投影（agent 解析随实现侧声明面——
	// ServiceDesc.instances.agentRefs 由装配层解析回填，引擎不感知文档库）。
	SpawnFromRun(run RunRecord, node NodeView)
}

// ServiceSpawnRetirer 可选能力（#126）：service 挂起超时重试前把该 run+node 的在途启动
// 投影（死会话/失联 pid）翻 SpawnStale 收口，解除单飞锁——否则重试派发会被 Dispatch
// 的同 run 同节点单飞幂等吞掉，只留 service-retry 轨迹而不重启动（父流程 fanout 永久悬挂）。
// 装配层桥/ServiceSpawnLog 实现；接口缺席=零翻转（引擎不 retire，既有行为面不变）。
type ServiceSpawnRetirer interface {
	RetireStaleServiceSpawn(run int64, node string) bool
}

// ServiceSignalSink service 完成信号面（hub 可选挂接——BindServiceSignals；装配层桥实现：
// 翻启动投影终态后转交 RunLog.ServiceSignal 续行并携带会话锚）。非阻塞契约同族（锁内转发）。
type ServiceSignalSink interface {
	ServiceSignal(rec TriggerRecord)
}

// ServiceSpawnRecord 一条 service 节点 session 启动投影（观测面非账本，账本=event_log 归档
// + run 投影 history 行）。
type ServiceSpawnRecord struct {
	Seq      int64    // 启动序号（本 sink 进程内单调递增，1 起）
	Run      int64    // 来源 run 序号（可回指 GET /v1/workflows/runs）
	Workflow string   // workflow 锚名
	Node     string   // 落点节点名（spec.phases 富声明 name）
	Phase    string   // 落点相位锚（run.Phase 同词域）
	Service  string   // 目标系统名（developer-system / deploy-system…）
	Op       string   // 调用 op（develop|acceptance|release…）
	Agent    string   // service 的 agent 锚（ServiceDesc.instances.agentRefs 解析；空=未解析——诚实缺席）
	Role     string   // permissionRole 锚（P7 权限随文档；空=未声明）
	Context  []string // contextPassing.fields（上一轮上下文声明字段——随载荷透传）
	Status   string   // spawned|completed|failed|stale|spawn-error（完成/失败由部署侧信号回填）
	Session  string   // 会话锚回执（dsh sessionId 优先，缺席=pid:<n> 降级锚；空=未回填）
	// #247 失败证据：FailureEdge=spawn-unreachable|spawn-http-error 等机读边词；
	// Error=脱敏后的原因。
	FailureEdge string `json:"failureEdge,omitempty"`
	Error       string `json:"error,omitempty"`
	// #148 宿主日志路径（spawn 回执随载荷带回——会话锚缺席时前端抽屉显式示
	// 「会话锚缺席（宿主日志 <path>）」诚实缺口。进程内观测面
	// 不写穿透持久行——重启即失，只作临时提示）。
	LogPath string
	At      time.Time // 启动受理时刻
}

// ServiceSpawnState 查询快照（ServiceSpawnLog.State() 返回值）。
type ServiceSpawnState struct {
	Spawned int64                // 累计启动受理（含已被环挤出的）
	Dropped int64                // 环溢出丢弃计数（可观测）
	Records []ServiceSpawnRecord // 环内启动投影（旧→新）
}

// ServiceSpawnOptions 启动投影环可调项（零值可用）。
type ServiceSpawnOptions struct {
	// RingSize 启动环容量（缺省 256）：溢出丢最旧、dropped 计数可见。
	RingSize int
	// Store 运行态投影存储挂接（R-ENG §1 可选能力——nil=纯内存零翻转）。挂接后写穿透
	// （受理/回填/终态每次变更同步 Append——可演化投影 upsert 同 seq 覆写）+ 启动恢复。
	Store runtimestore.Store
}

// ServiceSpawnLog service 启动投影的进程内落点（ServiceSpawner 缺省实现；并发安全；
// 与 WakeLog/DispatchLog 同构——无出站机器，出站由装配层包装注入，wake 桥同范式）。
type ServiceSpawnLog struct {
	opts ServiceSpawnOptions

	mu      sync.Mutex
	seq     int64
	ring    []ServiceSpawnRecord
	spawned int64
	dropped int64
}

// NewServiceSpawnLog 构建启动投影落点。挂有 Store 时先做启动恢复（装载历史行续接 seq/
// spawned 与环内最近投影；恢复的是投影视图非启动动作重放——dispatch.go 同口径）。
func NewServiceSpawnLog(opts *ServiceSpawnOptions) *ServiceSpawnLog {
	s := &ServiceSpawnLog{}
	if opts != nil {
		s.opts = *opts
	}
	if s.opts.RingSize <= 0 {
		s.opts.RingSize = 256
	}
	if s.opts.Store != nil {
		rows := loadServiceSpawnRows(s.opts.Store)
		if len(rows) > 0 {
			recs := make([]ServiceSpawnRecord, len(rows))
			maxSeq := int64(0)
			for i, r := range rows {
				recs[i] = serviceSpawnFromRow(r)
				if r.Seq > maxSeq {
					maxSeq = r.Seq
				}
			}
			s.seq = maxSeq
			s.spawned = int64(len(rows))
			if excess := len(recs) - s.opts.RingSize; excess > 0 {
				recs = recs[excess:]
			}
			s.ring = recs
		}
	}
	return s
}

// SpawnFromRun 记一条启动投影（ServiceSpawner 缺省实现——agent 留空=未解析诚实缺席；
// ServiceDesc.instances.agentRefs 解析由装配层包装注入，引擎侧不感知文档库）。
func (s *ServiceSpawnLog) SpawnFromRun(run RunRecord, node NodeView) {
	s.Dispatch(ServiceSpawnRecord{
		Run: run.Run, Workflow: run.Workflow, Node: node.Name, Phase: node.Phase,
		Service: node.Service, Op: node.Op, Role: node.Role, Context: node.ContextFields,
		Status: SpawnSpawned, At: time.Now(),
	})
}

// Dispatch 记一条启动投影（环满丢最旧，dropped 计数可见；装配层桥在 SpawnFromRun 基础上
// 先解析 agent 再走本入口落投影——flowbind DispatchLog 同构）。返回入库后的存储形态
// （Seq=受理序号——桥异步回执会话锚回填的定位锚；单飞命中=返回零值记录 ok 语义由 Seq=0
// 判别）。同 run 同节点重复受理=noop 单飞（Advance 挂起面天然幂等——挂起 run 不再推进，
// 不会重复落点；此防御兜底人为重放）。
func (s *ServiceSpawnLog) Dispatch(rec ServiceSpawnRecord) ServiceSpawnRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inFlightLocked(rec.Run, rec.Node) {
		return ServiceSpawnRecord{Seq: 0} // 已有在途启动（单飞幂等——不重复受理）
	}
	stored := s.appendLocked(rec)
	if stored.Seq != 0 {
		s.spawned++
	}
	return stored
}

// RecordSpawnError 直接落一条 spawn-error 投影（#247 投递前探测失败——投递根本没发生，
// 不写 spawned 空壳再翻词，records 里从第一条起就是失败证据）。单飞语义同 Dispatch：
// 同 run+node 已有在途 spawned=noop 返回零值（真实在途优先，不叠加假失败行）。spawned
// 计数不增（未受理出站，只是失败留痕——「累计启动受理」口径不被失败尝试污染）。
func (s *ServiceSpawnLog) RecordSpawnError(rec ServiceSpawnRecord) ServiceSpawnRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inFlightLocked(rec.Run, rec.Node) {
		return ServiceSpawnRecord{Seq: 0}
	}
	rec.Status = SpawnError
	if rec.FailureEdge == "" {
		rec.FailureEdge = "spawn-unreachable"
	}
	return s.appendLocked(rec)
}

// inFlightLocked 同 run+node 是否已有在途启动（单飞判据；调用方持 s.mu）。
func (s *ServiceSpawnLog) inFlightLocked(run int64, node string) bool {
	for i := range s.ring {
		if s.ring[i].Run == run && s.ring[i].Node == node && s.ring[i].Status == SpawnSpawned {
			return true
		}
	}
	return false
}

// appendLocked 追加一条投影（环满丢最旧 + 写穿透；调用方持 s.mu 且已完成单飞判定）。
// 返回入库后的记录拷贝（seq/at/status 归一后）。
func (s *ServiceSpawnLog) appendLocked(rec ServiceSpawnRecord) ServiceSpawnRecord {
	s.seq++
	rec.Seq = s.seq
	if rec.At.IsZero() {
		rec.At = time.Now()
	}
	if rec.Status == "" {
		rec.Status = SpawnSpawned
	}
	if s.opts.Store != nil {
		if err := s.opts.Store.AppendServiceSpawn(serviceSpawnToRow(rec)); err != nil {
			persistAppend("service 启动受理", err)
			return ServiceSpawnRecord{}
		}
	}
	if excess := len(s.ring) + 1 - s.opts.RingSize; excess > 0 {
		s.ring = s.ring[excess:]
		s.dropped += int64(excess)
	}
	s.ring = append(s.ring, rec)
	return rec
}

// RetireStaleServiceSpawn 把 run+node 的在途启动投影（status=spawned）翻 SpawnStale 收口
// （#126 cleanup-stale）。超时重试派发前先调本面：死会话投影不再占单飞锁，随后的
// SpawnFromRun/Dispatch 才能真正受理新会话（新 seq/新 pid 锚），杜绝「retry 只留痕不重拉」。
// 同 run+node 可能有多条遗留 in-flight（重启恢复叠加）——全部翻 stale；返回是否命中翻形态。
// 写穿透随 AppendServiceSpawn 同 seq 覆写（可演化投影 upsert——persist.go）。
func (s *ServiceSpawnLog) RetireStaleServiceSpawn(run int64, node string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	hit := false
	for i := range s.ring {
		if s.ring[i].Run == run && s.ring[i].Node == node && s.ring[i].Status == SpawnSpawned {
			s.ring[i].Status = SpawnStale
			hit = true
			if s.opts.Store != nil {
				persistAppend("service 启动超时收口", s.opts.Store.AppendServiceSpawn(serviceSpawnToRow(s.ring[i])))
			}
		}
	}
	return hit
}

// AttachSession 会话锚回执回填（装配层桥异步调用——dsh sessionId 优先，缺席=pid:<n> 降级锚；
// 未命中只注记不翻转——wake 桥 G-08 同口径）。保留原签名——内部委托 AttachSessionMeta。
func (s *ServiceSpawnLog) AttachSession(seq int64, sess string) bool {
	return s.AttachSessionMeta(seq, sess, "")
}

// AttachSessionMeta 会话锚 + 宿主日志路径回填（#148）。sess/logPath 各自独立：任一非空
// 即更新对应字段并写穿透（同 seq 覆写）；都空=noop。锚缺席但日志路径在场时仍入库——
// 前端按 run+node 查锚可见「会话锚缺席（宿主日志 <path>）」诚实缺口。
func (s *ServiceSpawnLog) AttachSessionMeta(seq int64, sess, logPath string) bool {
	sess = strings.TrimSpace(sess)
	logPath = strings.TrimSpace(logPath)
	if sess == "" && logPath == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.ring {
		if s.ring[i].Seq == seq {
			changed := false
			if sess != "" && s.ring[i].Session == "" {
				s.ring[i].Session = sess
				changed = true
			}
			if logPath != "" && s.ring[i].LogPath == "" {
				s.ring[i].LogPath = logPath
				changed = true
			}
			if changed && s.opts.Store != nil {
				persistAppend("service 启动会话回填", s.opts.Store.AppendServiceSpawn(serviceSpawnToRow(s.ring[i])))
			}
			return changed
		}
	}
	return false
}

// MarkCompleted 完成信号回填（装配层桥在 ServiceSessionCompleted 到达时调用——按 run+节点
// 定位在途启动并翻终态形态）。返回被翻形态的记录拷贝与会话锚（桥转交 RunLog.ServiceSignal
// 作续行 history 的会话锚）；未命中（已被环挤出/重复信号）=false，重复完成信号幂等 noop。
func (s *ServiceSpawnLog) MarkCompleted(run int64, node, status string) (ServiceSpawnRecord, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.ring) - 1; i >= 0; i-- {
		if s.ring[i].Run == run && s.ring[i].Node == node && s.ring[i].Status == SpawnSpawned {
			s.ring[i].Status = status
			if s.opts.Store != nil {
				persistAppend("service 启动终态", s.opts.Store.AppendServiceSpawn(serviceSpawnToRow(s.ring[i])))
			}
			return s.ring[i], s.ring[i].Session, true
		}
	}
	return ServiceSpawnRecord{}, "", false
}

// State 查询快照（拷贝返回，调用方可安全持有；records 旧→新）。
func (s *ServiceSpawnLog) State() ServiceSpawnState {
	s.mu.Lock()
	defer s.mu.Unlock()
	rs := make([]ServiceSpawnRecord, len(s.ring))
	copy(rs, s.ring)
	return ServiceSpawnState{Spawned: s.spawned, Dropped: s.dropped, Records: rs}
}

// 编译期断言：ServiceSpawnLog 满足 ServiceSpawner / ServiceSpawnRetirer。
var _ ServiceSpawner = (*ServiceSpawnLog)(nil)
var _ ServiceSpawnRetirer = (*ServiceSpawnLog)(nil)

// MarkSpawnError 把一条在途启动投影翻 spawn-error 并落失败证据（#247 桥不可达：
// addr 陈旧/连接被拒/宿主未监听）。同 seq upsert 写穿透——记录带 pid/session 空锚，
// 读面一眼可见「本次根本没到达宿主」，不再伪装 spawned 空壳。未命中/终态已翻=false
// （重复失败幂等 noop）。
func (s *ServiceSpawnLog) MarkSpawnError(seq int64, failureEdge, errText string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.ring {
		if s.ring[i].Seq != seq {
			continue
		}
		if s.ring[i].Status != SpawnSpawned {
			return false
		}
		s.ring[i].Status = SpawnError
		s.ring[i].FailureEdge = strings.TrimSpace(failureEdge)
		s.ring[i].Error = strings.TrimSpace(errText)
		if s.opts.Store != nil {
			persistAppend("service 启动不可达", s.opts.Store.AppendServiceSpawn(serviceSpawnToRow(s.ring[i])))
		}
		return true
	}
	return false
}

// SpawnErrorStreak 同一 run+node 从最新记录向前连续 spawn-error 的条数（#247「连续 2 次
// spawn-error 即失败终态」判据）。扫描遇到该 run+node 的非 spawn-error 行即停（成功/
// 终态重置计数）；其他 run/node 行跳过，保持「同 run 同节点」语义。
func (s *ServiceSpawnLog) SpawnErrorStreak(run int64, node string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for i := len(s.ring) - 1; i >= 0; i-- {
		r := s.ring[i]
		if r.Run != run || r.Node != node {
			continue
		}
		if r.Status != SpawnError {
			break
		}
		n++
	}
	return n
}

// ServiceSpawnEvidenceText 桥不可达失败证据（#247：env/file/active addr + failureEdge +
// 原始错误——端口漂移审计主证据；JSON 序列化失败=空串诚实降级，不炸运行环）。
func ServiceSpawnEvidenceText(envAddr, fileAddr, activeAddr, failureEdge, errText string) string {
	m := map[string]any{
		"failureEdge": strings.TrimSpace(failureEdge),
		"envAddr":     strings.TrimSpace(envAddr),
		"fileAddr":    strings.TrimSpace(fileAddr),
		"activeAddr":  strings.TrimSpace(activeAddr),
		"error":       strings.TrimSpace(errText),
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

// FailServiceSpawn service 桥不可达的失败终态（#247——桥 goroutine 在连续 2 次 spawn-error
// 后调用）：定位 run 的 service 挂起态 → history 落 spawn-error 行（Note 人话原因+Evidence
// 端口证据）→ status=failed、SuspendWhy 清空 → 写穿透 + 通知父 run join（不永久卡父流程）。
// 非 service 挂起/run 已终态=false。
func (r *RunLog) FailServiceSpawn(run int64, phase, node, reason, evidence string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		rg := &r.ring[i]
		if rg.Run != run {
			continue
		}
		if rg.Status != RunSuspended || rg.SuspendWhy != SuspendService {
			return false
		}
		if phase != "" && rg.Phase != phase {
			return false
		}
		to := rg.Phase
		rg.History = append(rg.History, HistoryRow{
			From: rg.Phase, To: to, On: EdgeServiceSpawnError, At: stampNano(time.Now()),
			Note: reason, Evidence: evidence,
		})
		// #353 节点终态判定结论入稿：service 失败终态判定结论（无可读 issue/作业缺席等原因）随 run 可复盘。
		landNodeVerdict(rg, rg.PhaseNodeOf(node), "service-failed", reason+" | "+evidence)
		rg.Status = RunFailed
		rg.SuspendWhy = ""
		if r.opts.Store != nil {
			persistAppend("run service 桥不可达终态", r.opts.Store.AppendRun(runToRow(*rg)))
		}
		r.notifyParentLocked(rg)
		return true
	}
	return false
}
