// Package runtimestore 可插拔运行态投影存储（R-ENG 任务书 §1——六类进程内投影记录的
// 统一持久化落点：workflow 触发留痕/对账 run/notification 送达/agent 唤醒/flowbind 派单/
// intake 录入会话）。设计依据：
//   - R-ENG-2 幂等建表迁移（DDL=CREATE TABLE IF NOT EXISTS；既有库无损升列——opslog 同款口径）；
//   - Core 单写者（concepts/core.md §7 串行队列——连接池=1，与 opslog.OpenSQLite 同口径）；
//   - 写穿透 + 启动恢复装配语义（消费包 workflow/flowbind/intake 内存照旧工作，每次变更
//     同步 Append；启动时装载历史行续接序号/游标——sqlite 为权威续接，memory 空启动）。
//
// 行结构字段直投自现有内存投影结构（workflow.TriggerRecord/RunRecord/DeliveryRecord/
// WakeRecord、flowbind.DispatchRecord、intake.SessionRecord），**不含语义改造**：时间统一
// 存 RFC3339Nano 文本列（opslog.stamp 同款形态），复杂字段（切片/map/结构体）存 JSON 文本列。
// 本包零业务语义：只追加/列举/关界（Close），不解释行内容、不发明状态机——消费方各投影
// 面仍是权威（Store 是运行态投影的持久化面，不是账本；账本=event_log/apply_log 归档）。
package runtimestore

import (
	"errors"
	"strings"
	"time"
)

// TriggerRow 触发留痕行（直投 workflow.TriggerRecord；Exec/CCExec 执行绑定投影=JSON 文本列）。
type TriggerRow struct {
	Seq        int64 // 收到序号（hub 进程内单调递增，1 起）——幂等主键
	EventID    string
	Type       string
	DedupKey   string
	Source     string
	Involved   string
	Level      string
	At         string // RFC3339Nano（事件时间，发布方时钟）
	ReceivedAt string // RFC3339Nano（收到时刻，订阅方时钟）
	Route      string
	CC         string
	ForPred    string // 命中行 for 谓词原文（列名 for_pred——for 为 SQL 保留词）
	Owner      string
	ExecJSON   string // route 目标执行绑定投影 JSON（workflow.ExecutorBinding）
	CCExecJSON string // cc 目标执行绑定投影 JSON
	Scope      string
	Note       string // 调度源留痕注记（issue #264：timer 轮受理/跳过原因——空=普通事件留痕）

	Cursor int64 // List 填充的不透明游标（=Seq；消费方透传给下次 List 的 since）
}

// TimerStateRow timer 调度条目持久状态（issue #264：cored 重启后定时轮静默停摆的
// 恢复锚）。按时钟条目键（scope/name）一行的可重建投影：last_fire=最近一次到点投递
// 时刻、next_due=下一次到期时刻——重启后按 last_fire+interval 续接节律，不用 now
// 重置把重启点变成一个未声明的周期起点；next_due 同时供「下次轮」观测面直接读取。
type TimerStateRow struct {
	Key       string // scope/name（rt_timer_states 主键）
	LastFire  string // RFC3339Nano
	NextDue   string // RFC3339Nano
	UpdatedAt string // RFC3339Nano
}

// RunRow 对账 run 行（直投 workflow.RunRecord；Phases/Transitions/Brakes=JSON 文本列）。
type RunRow struct {
	Run             int64 // run 序号（sink 进程内单调递增，1 起）——幂等主键
	Workflow        string
	SpecSource      string
	PhasesJSON      string // 声明相位序列 JSON（[]string）
	TransitionsJSON string // 声明迁移表投影 JSON（[]workflow.TransitionRow）
	Phase           string
	Status          string
	BrakesJSON      string // 生效刹车值投影 JSON（workflow.BrakeView）
	TriggerSeq      int64
	EventID         string
	Type            string
	DedupKey        string
	Route           string
	Owner           string
	Target          string
	Involved        string
	StartedAt       string // RFC3339Nano
	SessionID       string // 会话锚（G-08：loop 会话关联——唤醒桥受理回执回填；空=未回填）
	VerifyJSON      string // Verify 相位硬 gate 判定投影 JSON（workflow.VerifyVerdict；空=未审——G-09/G-12）
	SpecJSON        string // spec 侧车投影 JSON（2026-11-26 approvalMode——spec.approval.mode=auto 的 run 域策略随行；空=human 缺省）
	Title           string // run 任务名（issue #339——创建时落盘不随相位变；title 列，空=旧代 run 读侧回退 workflow@target）
	HistoryJSON     string // 运行轨迹 JSON（2026-11-26 F-04：workflow.HistoryRow[]——静态表与运行轨迹分离；'[]'=零轨迹）

	Cursor int64 // 不透明游标（=Run）
}

// Prefix without fractional part or Z compares both stored RFC3339Nano forms.
const runQuerySecond = "2006-01-02T15:04:05"

// RunQuery #313 runs 下推查询参数（ListRunsQuery 用）。零值=与 ListRuns(limit,since) 同语义。
type RunQuery struct {
	Service      string // Require a matching service invocation.
	ResultOnly   bool   // Exact run only. Load agent snapshots and artifacts for local result projection.
	EvidenceOnly bool   // Omit prompts, credentials, replay data and workflow definitions.
	WorkIndex    bool   // Scope, delivery and result evidence only. Omit snapshots and definitions.
	// Metric windows need history and the snapshot sidecar, but not workflow
	// definitions. Skip a contiguous interval already supplied by the hot log.
	MetricsOnly           bool
	SkipFrom, SkipThrough int64
	Involved              string    // Exact object key for reverse links. Never a substring query.
	Workflow              string    // workflow 维过滤（空=不过滤——全量口径不变）
	StartedFrom           time.Time // UTC 秒级下推预筛，调用端按精确时刻收窄
	StartedTo             time.Time // 同上，缺起始时刻的历史行留给轨迹回退
	Run                   int64     // run 号精确过滤（>0=仅取该 run——#338 按号现读下推，不再全库拉回前端自滤）
	Status                string    // status 维过滤（空=不过滤；#338 列表页状态筛下推）
	Q                     string    // #393 搜索词下推：全数字=run 号 OR 词；否则对 workflow/title/involved/event_id/dedup_key 做 LIKE 包含匹配（空=不过滤）
	Since                 int64     // 游标（run > since，升序页——Since/Before 二选一）
	Before                int64     // 反向游标（run < before，**降序**页——#313 真分页「加载更早」；输出降序，Cursor=页尾最小 run）
	Limit                 int       // ≤0=缺省 500（listLimit 形态）
	Slim                  bool      // true=不读 history_json（列表瘦投影——轨迹重载荷走单 run trace 面）
}

// DeliveryRow 送达投影行（直投 workflow.DeliveryRecord）。
type DeliveryRow struct {
	Delivery    int64 // 送达序号（sink 进程内单调递增，1 起）——幂等主键
	Channel     string
	Origin      string
	Status      string // accepted→sent/failed（出站结果就地翻转——重放以最新行为准）
	TriggerSeq  int64
	EventID     string
	Type        string
	DedupKey    string
	Level       string
	Route       string
	Owner       string
	Target      string
	At          string // RFC3339Nano
	Attempts    int
	CompletedAt string // RFC3339Nano（零值=空串——出站未完成）
	Error       string

	Cursor int64 // 不透明游标（=Delivery）
}

// WakeRow agent 唤醒投影行（直投 workflow.WakeRecord）。
type WakeRow struct {
	Wake       int64 // 唤醒序号（sink 进程内单调递增，1 起）——幂等主键
	Agent      string
	Origin     string
	Status     string
	Level      string
	TriggerSeq int64
	EventID    string
	Type       string
	DedupKey   string
	Route      string
	Owner      string
	At         string // RFC3339Nano
	SessionID  string // 会话锚（G-08：loop 会话关联——唤醒桥受理回执回填；空=未回填）

	Cursor int64 // 不透明游标（=Wake）
}

// ServiceSpawnRow service 启动投影行（2026-11-27 service session 裁决——直投 workflow.
// ServiceSpawnRecord；Context=JSON 文本列。可演化投影：受理→会话回填→终态同 seq upsert 覆写）。
type ServiceSpawnRow struct {
	Seq      int64 // 启动序号（sink 进程内单调递增，1 起）——演化主键（upsert）
	Run      int64
	Workflow string
	Node     string
	Phase    string
	Service  string
	Op       string
	Agent    string
	Role     string
	Context  string // contextPassing.fields JSON 文本列（旧名 ContextJSON 的列名=context）

	Status string // spawned|completed|failed|stale|spawn-error
	// #247 失败证据（spawn-error 行）：机读边词 + 脱敏原因（含 addr/端口）。
	FailureEdge string `json:"failureEdge,omitempty"`
	Error       string `json:"error,omitempty"`
	// Session 会话锚回执（dsh sessionId 优先，缺席=pid:<n> 降级锚；空=未回填）。
	Session string
	At      string // RFC3339Nano

	Cursor int64 // 不透明游标（=Seq）
}

var ErrAgentCLISpawnConflict = errors.New("runtimestore: agent-cli sequence belongs to a different attempt or terminal receipt")

// One sequence can evolve only within its original attempt. Never let a
// delayed update replace a bound session or reopen a terminal invocation.
func (old AgentCLISpawnRow) accepts(next AgentCLISpawnRow) bool {
	return old.Run == next.Run && old.Workflow == next.Workflow && old.Node == next.Node &&
		old.Phase == next.Phase && old.At == next.At &&
		(old.Session == "" || old.Session == next.Session) &&
		(old.Status == "started" || old.Status == next.Status)
}

// AgentCLISpawnRow agent-cli 启动投影行（issue #324——直投 workflow.AgentCLISpawnRecord；
// Context=JSON 文本列。可演化投影：受理→会话/登录 URL 回填→终态同 seq upsert 覆写——
// ServiceSpawnRow 同构同语义）。
type AgentCLISpawnRow struct {
	Seq      int64 // 启动序号，从存储中的最大值续接
	Run      int64
	Workflow string
	Node     string
	Phase    string
	Provider string // provider 形态（openai-cli——scheme 形态登记锚）
	Role     string
	Context  string // contextPassing.fields JSON 文本列

	Status string // started|completed|failed|stale
	// 失败证据（failed 行）：机读边词（login-timeout|cli-absent|spawn-error|session-exit）
	// + 脱敏原因——三种失败显式原因的对账锚（R-ENG-15）。
	FailureEdge string `json:"failureEdge,omitempty"`
	Error       string `json:"error,omitempty"`
	// Session 会话锚回执（CLI sessionId 优先，缺席=pid:<n> 降级锚；空=未回填）；
	// LoginURL 登录 URL 透出锚（未登录触发登录时回填——run 视图/事件流同源展示）。
	Session  string
	LoginURL string
	At       string // RFC3339Nano

	Cursor int64 // 不透明游标（=Seq）
}

// DispatchRow 派单受理投影行（直投 flowbind.DispatchRecord；Acceptance/Nodes=JSON 文本列）。
type DispatchRow struct {
	Seq            int64 // 派单序号（sink 进程内单调递增，1 起）——幂等主键
	Agent          string
	Status         string
	AutoLevel      string
	Action         string
	Kind           string
	Workflow       string
	Scope          string
	Connector      string
	Proposal       string
	Title          string
	Summary        string
	AcceptanceJSON string // 验收标准 JSON（[]string）
	Priority       string
	Proposer       string
	RV             int64
	EventID        string
	NodesJSON      string // 节点清单 JSON（[]flowbind.Node）
	At             string // RFC3339Nano

	Cursor int64 // 不透明游标（=Seq）
}

// IntakeSessionRow 录入会话投影行（直投 intake.SessionRecord；Fields/Sources=JSON 文本列）。
// 与五类流水行不同：会话是**演化态**（同 id 多轮推进）——Append=upsert（同 id 覆写最新投影），
// 重放恢复取最新形态。
type IntakeSessionRow struct {
	SessionID     string // 幂等主键（upsert）
	Kind          string
	Scope         string
	Name          string
	Proposer      string
	Turns         int
	GenVersion    int
	AskingField   string
	Ready         bool
	LastDryRunOk  bool
	FieldErrorCnt int
	ReasonRef     string
	FieldsJSON    string // 字段快照 JSON（map[string]any）
	SourcesJSON   string // 字段来源 JSON（map[string]string）
	CreatedAt     string // RFC3339Nano
	UpdatedAt     string // RFC3339Nano

	Cursor int64 // 不透明游标（存储侧行序——消费方透传不解释）
}

// BlockedRow blocked 原因持久账行（#294-2：同 involved 同形态 blocked 的最近一次升级
// 时刻与累计次数——跨 run 沉淀账，cored 重启后经 ListBlocked 装载续账）。
type BlockedRow struct {
	Key      string // involved|形态归一键（主键 upsert）
	Involved string
	Wordform string // 归一化 blocked 原因形态（数字/时间戳已抹——同形态判定锚）
	LastAt   string // RFC3339Nano 最近一次升级时刻
	Count    int64  // 累计次数（含被去重收敛的重复）
}

var ErrRunRemoved = errors.New("run 已清理，拒绝迟到的启动记录")
var ErrHistoryInFlight = errors.New("该工作流仍有未结束的运行，已跳过")
var ErrHistoryChanged = errors.New("运行记录已变化，请刷新后重试")

// HistoryPurge 历史清理结果（各类删除行数——页面上如实显示，不装「全清」）。
type HistoryPurge struct {
	RunIDs     []int64 `json:"-"` // 实际提交删除的编号，用于释放进程内资源。
	Runs       int
	Spawns     int
	Dispatches int
}

// Store 运行态投影存储口面（六类投影的追加/列举/关界）。实现须并发安全；追加幂等
// （五类流水=同 (kind,id) 重放 noop；会话=同 id upsert 覆写）；List 游标=上次返回行集
// 末行的 Cursor（0=从头），limit≤0=缺省 500（读面防拖库同口径）。驱动经 Register 注册、
// Open 构造（内置 sqlite 与 memory）。
type Store interface {
	AppendTrigger(r TriggerRow) error
	AppendRun(r RunRow) error
	AppendDelivery(r DeliveryRow) error
	AppendWake(r WakeRow) error
	AppendWakeSession(wake int64, sessionID string) error // G-08：唤醒会话锚回填（演化态就地覆写）
	AppendServiceSpawn(r ServiceSpawnRow) error           // 2026-11-27：service 启动投影（演化态 upsert——受理/回填/终态同 seq 覆写）
	AppendAgentCLISpawn(r AgentCLISpawnRow) error         // issue #324：agent-cli 启动投影（演化态 upsert——受理/会话与登录 URL 回填/终态同 seq 覆写）
	AppendDispatch(r DispatchRow) error
	AppendIntakeSession(r IntakeSessionRow) error
	// AppendTimerState timer 调度条目状态 upsert（issue #264——同 key 覆写最近一次
	// last/next；进程重启由消费方装载续接调度，不把重启点当周期起点）。
	AppendTimerState(r TimerStateRow) error
	// AppendBlocked blocked 原因持久账 upsert（#294-2——同 key 覆写最近时刻+累加计数）。
	AppendBlocked(r BlockedRow) error
	// ListBlocked blocked 原因持久账全量（恢复面装载——重启续账）。
	ListBlocked() ([]BlockedRow, error)

	// DeleteWorkflowHistory 真删某 workflow 的历史投影行（run / service-spawn / dispatch）。
	// 2026-12-02 用户令「B：真删」——用于把只剩历史残留的工作流名从控制台清掉；
	// 审计账本（event_log/apply_log）不在本域，删这里≠抹事件账。
	DeleteWorkflowHistory(workflow string) (HistoryPurge, error)

	// DeleteRun 原子删除已结束的运行与同号的 Agent、服务启动行。
	// 2026-12-02 用户令「运行时也可以删除」——按 run 号删单条，不动同名其余 run；
	// 审计账本（event_log/apply_log）不在本域。
	DeleteRun(run int64) (HistoryPurge, error)

	ListTriggers(limit int, since int64) ([]TriggerRow, error)
	ListRuns(limit int, since int64) ([]RunRow, error)

	// ListRunsQuery #313 runs 查询下推（workflow 维过滤 + 瘦投影）：workflow 非空=仅取该
	// workflow 的行（SQL WHERE 下推，不再全库捞回前端再滤）；slim=true=history_json 列
	// 不读（列表投影只留词面字段，轨迹/侧车重载荷按需走单 run trace 面）。其余语义同
	// ListRuns（run 升序、since 游标、limit 缺省形态）。SQLite 与 Memory 双实现同语义。
	ListRunsQuery(q RunQuery) ([]RunRow, error)

	// PurgeTerminalRuns 归档终态 run（opt-44 GC）：删除 status∈终态集且 started_at<cutoff 的行，
	// 只动运行投影，不动 event_log/apply_log 审计账。返回删除行数。
	PurgeTerminalRuns(cutoff time.Time) (int, error)
	ListDeliveries(limit int, since int64) ([]DeliveryRow, error)
	ListWakes(limit int, since int64) ([]WakeRow, error)
	ListServiceSpawns(limit int, since int64) ([]ServiceSpawnRow, error)
	ListAgentCLISpawns(limit int, since int64) ([]AgentCLISpawnRow, error)
	ListDispatches(limit int, since int64) ([]DispatchRow, error)
	ListIntakeSessions(limit int, since int64) ([]IntakeSessionRow, error)
	ListTimerStates() ([]TimerStateRow, error)

	Close() error
}

// listLimit List 行数归一（≤0=缺省 500——读面防拖库同口径，恢复面分页循环消费）。
func listLimit(limit int) int {
	if limit <= 0 {
		return 500
	}
	return limit
}

// Use a portable LIKE escape for SQLite and MariaDB, independent of SQL mode.
func likeEscape(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}
