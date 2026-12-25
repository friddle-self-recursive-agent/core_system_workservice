// agentcli.go —— agent 执行单元 openai CLI provider 执行面（issue #324：feat(agent)——
// agent 执行单元支持 openai CLI（codex 类）作为 LLM provider——含登录 URL 触发展示与
// DSH/scheme 全功能面接入）。
//
// 形态：节点 phases 行 {unit: agent, provider: openai-cli}（executor 缺省=dsh 重型通路
// 同族形态——executor=inner 归 InnerAgent 面，不落本面）。run 推进落到本形态节点时 run
// **挂起在该节点**（status=suspended，suspendWhy=agent-cli，history 行 on=agentcli-spawn），
// 锁外派发启动请求——装配层桥（cored agentcli_bridge）按节点声明启动 openai CLI 子进程
// 会话：登录态检测→未登录触发登录并把登录 URL 透出（OpenAILoginRequired 事件→console
// 通知/审批卡带可点 URL + run 事件流）→轮询登录完成→CLI 会话执行（refDocs/refRules/
// contextPassing/permissionRole 随载荷注入，语义与 DSH agent 同）→退出经注入面发布
// OpenAICLISessionCompleted→run 沿表续行（AgentCLISignal，续行 history 行回填真实会话锚
// ——G-08 SessionEnded/done+agentSession 口径；CLI 会话锚优先，缺席=pid:<n> 降级锚）。
// 判断分叉（2026-11-28 分叉裁决）同 ServiceSignal：会话结论末行 [decision:词] 标记随完成
// 信号回传，命中判断边立即走+落点钩子派发；不输出=机械 advance 兜底。
//
// 三种失败显式原因（R-ENG-15 不静默——#299 不空等同口径）：
//   - 未登录且登录等待超时 → agentcli-login-timeout 失败终态行（Note=「等待 openai 登录
//     超时」原因，父 join 按失败如实计）；
//   - CLI 缺席（宿主命令不可执行）→ agentcli-error 挂起态失败原因（桥侧投影显式 failed，
//     超时闸兜底落终态）；
//   - 会话退出非零码 → 完成信号 level=error，启动投影翻 failed，run 保持挂起缺口可见。
//
// 零翻转口径（与 ServiceSpawns/PlanSessions/InnerAgent 同范式）：RunOptions.OpenAICLISpawns
// 缺席（nil）=既有行为面零翻转——openai-cli 形态节点照旧纯查表推进，不挂起不启动（装配层
// 显式挂接才生效）。http 通道（Responses API 直连）scheme 形态预留（provider 值域注释），
// 本面只接 mode=cli 第一实现（issue 需求 2 通道口径）。
package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// openai CLI provider 形态（节点声明 provider 值域——scheme.yaml ConnectorOps flow 节点
// provider 注记与 Workflow phases 注记同步登记）。
const (
	// ProviderOpenAICLI openai CLI（codex 类）本机子进程通道形态——unit=agent 节点声明
	// provider: openai-cli 即走本面（mode=cli 第一实现；http 通道形态预留）。
	ProviderOpenAICLI = "openai-cli"
)

// agent-cli 挂起/启动/续行形态。
const (
	// SuspendAgentCLI 挂起原因词（RunRecord.SuspendWhy）——openai CLI 会话执行中，与
	// service/plan-session/inner-agent 挂起区分（审批挂起归 ResumeSignal 管辖）。
	SuspendAgentCLI = "agent-cli"

	// EdgeAgentCLISpawn 落点迁移行形态（history on——迁移+挂起一体留痕）；
	// EdgeAgentCLIResume 完成续行行形态（history on——SessionID=真实会话锚回执）；
	// EdgeAgentCLIRetry 挂起超时自动重试行形态（同 service-retry 语义——重试留痕即
	// 计数锚）；EdgeAgentCLITimeout 登录等待/会话无回执超时的失败终态行形态；
	// EdgeAgentCLIError CLI 缺席/执行错误的失败终态行形态。
	EdgeAgentCLISpawn   = "agentcli-spawn"
	EdgeAgentCLIResume  = "agentcli-resume"
	EdgeAgentCLIRetry   = "agentcli-retry"
	EdgeAgentCLITimeout = "agentcli-timeout"
	EdgeAgentCLIError   = "agentcli-error"

	// SpawnAgentCLIStarted 启动已受理
	// SpawnAgentCLICompleted CLI 会话完成（宿主完成信号回填——run 已可续行）；
	// SpawnAgentCLIFailed 会话失败退出（run 保持挂起——缺口可见）；
	// SpawnAgentCLIStale 在途启动投影已被超时重试收口（死会话——解除单飞锁）。
	SpawnAgentCLIStarted   = "started"
	SpawnAgentCLICompleted = "completed"
	SpawnAgentCLIFailed    = "failed"
	SpawnAgentCLIStale     = "stale"
)

// agentCLISuspendTimeout agent-cli 挂起缺省阈值（含登录等待窗口——轮询期也在本窗内计；
// 对齐 service 闸 20min 语义：登录 OAuth device 流人工完成常需数分钟，20min 上限内
// 未完成=显式失败终态不空等）。RunOptions.AgentCLISuspendTimeout 可配（<=0 走缺省）。
const agentCLISuspendTimeout = 20 * time.Minute

// agentCLIReviewTimeout 复核计划（明确任务节点）agent 会话进度超时缺省阈值（#545——
// 3h）。复核 run 被失联收尸闸豁免（agentcli.go Advance 闸 HasReviewedInputs 分支只放行
// 零命令代理重试），失败回执/失联会话因此永久挂起无终点；本阈=这类 run 的显式失败
// 终态（SystemLoop 恢复通路支持 failed 态接管），终态伴随收口在途启动投影解单飞锁。
const agentCLIReviewTimeout = 3 * time.Hour

// agentCLIMaxRetries agent-cli 挂起超时自动重试次数（超阈值重试一次→再挂=失败终态；
// service/ops/inner 闸同口径）。
const agentCLIMaxRetries = 1

// Only an explicit, command-free model proxy failure is safe to retry early.
// A failed invocation without a fresh receipt still follows the normal timeout.
func agentCLIProxyRetryDue(run *RunRecord, now time.Time) bool {
	if len(run.History) == 0 || !agentCLIAttemptFailed(run.History, run.Phase) {
		return false
	}
	var failedAt time.Time
	for i := len(run.History) - 1; i >= 0; i-- {
		h := run.History[i]
		if h.To != run.Phase {
			continue
		}
		if h.On == EdgeAgentCLIError && failedAt.IsZero() {
			var err error
			failedAt, err = time.Parse(time.RFC3339Nano, h.At)
			if err != nil || now.Sub(failedAt) < 30*time.Second {
				return false
			}
		}
		if h.On != EdgeAgentCLISpawn && h.On != EdgeAgentCLIRetry {
			continue
		}
		start, err := time.Parse(time.RFC3339Nano, h.At)
		node, ok := agentCLINodeOf(run.Nodes, run.Phase)
		if err != nil || !ok {
			return false
		}
		for j := len(run.NodeArtifacts) - 1; j >= 0; j-- {
			a := run.NodeArtifacts[j]
			if a.Kind != schemelib.ArtifactKindAgentSessionReceipt || a.Node != node.Name || a.Phase != run.Phase {
				continue
			}
			at, err := time.Parse(time.RFC3339Nano, a.At)
			if err != nil || at.Before(start) || at.After(failedAt) {
				return false
			}
			return transientModelFailure(a.Summary)
		}
		return false
	}
	return false
}

func transientModelFailure(raw string) bool {
	var r struct {
		Status, Summary, SessionID, Decision string
		SuccessfulCommands                   *int
		Steps                                []struct{ Type string }
		StepsOmitted                         int
		Delivery                             json.RawMessage
	}
	if json.Unmarshal([]byte(raw), &r) != nil || r.Status != schemelib.RunStatusFailed || r.SessionID == "" ||
		r.SuccessfulCommands == nil || *r.SuccessfulCommands != 0 || r.Decision != "" ||
		len(r.Delivery) != 0 || r.StepsOmitted != 0 || len(r.Steps) != 1 || r.Steps[0].Type != "error" {
		return false
	}
	for _, code := range []string{"502", "503", "504"} {
		if r.Summary == "Codex did not return a completed session (model proxy HTTP "+code+")" {
			return true
		}
	}
	return false
}

// agentCLISuspendedTooLong agent-cli 挂起是否超阈值（History 末条起跑锚起算——
// agentcli-spawn / agentcli-retry 皆锚，重试后重新计时；纯查投影；无锚/时间戳不可解析=
// 不判超时（保守防御，不误杀在途会话）。At=RFC3339Nano）。
func agentCLISuspendedTooLong(hist []HistoryRow, limit time.Duration) bool {
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].On == EdgeAgentCLISpawn || hist[i].On == EdgeAgentCLIRetry || hist[i].On == EdgePrerequisiteReady {
			at, err := time.Parse(time.RFC3339Nano, hist[i].At)
			if err != nil {
				return false
			}
			return time.Since(at) > limit
		}
	}
	return false
}

// agentCLIRetryCount 已自动重试次数（History 内 agentcli-retry 行数——重试计数随轨迹
// 留痕，不引入新载荷键；恢复面从 run history 自然还原，零双源漂移）。
func agentCLIRetryCount(hist []HistoryRow) int {
	n := 0
	for _, h := range hist {
		if h.On == EdgeAgentCLIRetry {
			n++
		}
	}
	return n
}

// ActiveExecution excludes failed launches still suspended for reconciliation.
// A worker observation belongs only to the attempt that produced it.
func (run RunRecord) ActiveExecution() bool {
	if run.Status == RunRunning {
		return true
	}
	if run.Status != RunSuspended {
		return false
	}
	if w := run.Worker; w != nil && w.matches(run) && w.Process == "exited" {
		return false
	}
	switch run.SuspendWhy {
	case SuspendAgentCLI:
		return !agentCLIAttemptFailed(run.History, run.Phase)
	case SuspendOps, SuspendInner:
		return true
	}
	return false
}

func agentCLIAttemptFailed(history []HistoryRow, phase string) bool {
	for i := len(history) - 1; i >= 0; i-- {
		row := history[i]
		if row.To != phase {
			continue
		}
		switch row.On {
		case EdgeAgentCLIError:
			return true
		case EdgeAgentCLISpawn, EdgeAgentCLIRetry, EdgeAgentCLIResume:
			return false
		}
	}
	return false
}

// agentCLINodeOf 相位 → openai CLI provider 的 agent 执行单元节点（纯查投影）：判据=
// unit=agent ∧ executor≠inner（inner 归轻量面）∧ provider=openai-cli。provider 缺省
// （空）=DSH 既有通路不命中本面——旧形态零翻转。
func agentCLINodeOf(nodes []NodeView, phase string) (NodeView, bool) {
	for _, n := range nodes {
		if n.Phase == phase && n.Unit == schemelib.NodeUnitAgent && n.Executor != "inner" && strings.TrimSpace(n.Provider) == ProviderOpenAICLI {
			return n, true
		}
	}
	return NodeView{}, false
}

func (r *RunLog) agentCLISpawner(node NodeView) AgentCLISpawner {
	if node.Connector != "" {
		return r.opts.ConnectorAgentSpawns
	}
	return r.opts.OpenAICLISpawns
}

// AgentCLISpawner run 域 openai CLI agent 节点会话启动面（可选能力——RunOptions.
// OpenAICLISpawns 挂接；nil=零翻转）。实现须**非阻塞**（Advance/StartRun 锁内收集、
// 锁外派发）且**不得回调 RunLog**（进程内投影面；会话锚回执与完成信号走独立入口）。
// 节点投影携带 provider/role/contextFields——桥据此组装 CLI 会话（登录检测/URL 透出/
// 上下文注入/secret 引用解析都在实现侧，引擎不感知文档库与凭据值）。
type AgentCLISpawner interface {
	SpawnAgentCLI(run RunRecord, node NodeView)
}

// AgentCLISignalSink openai CLI 完成信号面（hub 可选挂接——装配层桥实现：翻启动投影
// 终态后转交 RunLog.AgentCLISignal 续行并携带会话锚与判断词）。非阻塞契约同族（锁内转发）。
type AgentCLISignalSink interface {
	AgentCLISignal(rec TriggerRecord, session string)
}

// AgentCLISpawnRetirer 可选能力：agent-cli 挂起超时重试前把该 run+node 的在途启动投影
// 翻 SpawnAgentCLIStale 收口，解除单飞锁（ServiceSpawnRetirer 同款——否则重试派发会被
// Dispatch 单飞幂等吞掉只留 retry 轨迹不重拉）。接口缺席=零翻转。
type AgentCLISpawnRetirer interface {
	RetireStaleAgentCLISpawn(run int64, node string) bool
}

// AgentCLISpawnRecord 一条 agent-cli 会话启动投影（观测面非账本，账本=event_log 归档
// + run 投影 history 行）。Session=真实会话锚回执（CLI sessionId 优先，缺席=pid:<n>
// 降级锚——G-08 同形态；空=未回填诚实缺席）。LoginURL=登录透出锚（桥触发登录流程时
// 回填——run 视图/事件流同源展示，可点完成认证）。
type AgentCLISpawnRecord struct {
	Seq      int64    // 启动序号，从存储中的最大值续接
	Run      int64    // 来源 run 序号（可回指 GET /v1/workflows/runs）
	Workflow string   // workflow 锚名
	Node     string   // 落点节点名（spec.phases 富声明 name）
	Phase    string   // 落点相位锚（run.Phase 同词域）
	Provider string   // provider 形态（openai-cli——scheme 形态登记锚）
	Role     string   // permissionRole 锚（P7 权限随文档；空=未声明）
	Context  []string // contextPassing.fields（上一轮上下文声明字段——随载荷透传）
	Status   string   // started|completed|failed|stale（完成/失败由宿主完成信号回填）
	Session  string   // 会话锚回执（CLI sessionId 优先，缺席=pid:<n> 降级锚；空=未回填）
	LoginURL string   // 登录 URL（未登录触发登录时回填——可点完成认证；空=未触发/已登录）
	// FailureEdge 失败机读边词（login-timeout|cli-absent|spawn-error|session-exit——三种
	// 失败显式原因的对账锚）；Error=脱敏后的原因。原始错误是审计主证据。
	FailureEdge string `json:"failureEdge,omitempty"`
	Error       string `json:"error,omitempty"`
	At          time.Time
}

// AgentCLISpawnState 查询快照（AgentCLISpawnLog.State() 返回值）。
type AgentCLISpawnState struct {
	Spawned int64                 // 累计启动受理（含已被环挤出的）
	Dropped int64                 // 环溢出丢弃计数（可观测）
	Records []AgentCLISpawnRecord // 环内启动投影（旧→新）
}

// AgentCLISpawnOptions 启动投影环可调项（零值可用）。
type AgentCLISpawnOptions struct {
	// RingSize 启动环容量（缺省 128）。仅淘汰已结束的记录，在途记录保留到收尾。
	RingSize int
	// Store 运行态投影存储挂接（R-ENG §1 可选能力——nil=纯内存零翻转）。挂接后写穿透
	// （受理/回填/终态每次变更同步 Append——可演化投影 upsert 同 seq 覆写）。
	Store runtimestore.Store
}

// AgentCLISpawnRow 存储行形态（runtimestore.AppendAgentCLISpawn 消费——与
// ServiceSpawnRow 同构；装配层 sqlite.go 落表列集一致）。
type AgentCLISpawnRow struct {
	Seq         int64    `json:"seq"`
	Run         int64    `json:"run"`
	Workflow    string   `json:"workflow"`
	Node        string   `json:"node"`
	Phase       string   `json:"phase"`
	Provider    string   `json:"provider,omitempty"`
	Role        string   `json:"role,omitempty"`
	Context     []string `json:"context,omitempty"`
	Status      string   `json:"status"`
	Session     string   `json:"session,omitempty"`
	LoginURL    string   `json:"loginUrl,omitempty"`
	FailureEdge string   `json:"failureEdge,omitempty"`
	Error       string   `json:"error,omitempty"`
	At          string   `json:"at"`
}

// AgentCLISpawnLog agent-cli 启动投影的进程内落点（AgentCLISpawner 缺省实现；并发安全；
// 与 ServiceSpawnLog 同构——无出站机器，出站由装配层包装注入）。
type AgentCLISpawnLog struct {
	opts       AgentCLISpawnOptions
	restoreErr error

	mu      sync.Mutex
	seq     int64
	ring    []AgentCLISpawnRecord
	spawned int64
	dropped int64
}

// NewAgentCLISpawnLog 构建启动投影落点（RingSize<=0=缺省 128；Store 缺席=纯内存）。
func NewAgentCLISpawnLog(opts *AgentCLISpawnOptions) *AgentCLISpawnLog {
	s := &AgentCLISpawnLog{}
	if opts != nil {
		s.opts = *opts
	}
	if s.opts.RingSize <= 0 {
		s.opts.RingSize = 128
	}
	if s.opts.Store != nil {
		s.restoreErr = s.readSpawns(func(rec AgentCLISpawnRecord) {
			s.seq = rec.Seq
			if rec.FailureEdge == "" {
				s.spawned++
			}
			s.ring = append(s.ring, rec)
			s.trimLocked()
		})
	}
	return s
}

// SpawnAgentCLI 记一条启动投影（AgentCLISpawner 缺省实现——同 run 同节点重复受理=noop
// 单飞，Advance 挂起面天然幂等，此防御兜底人为重放）。
func (s *AgentCLISpawnLog) SpawnAgentCLI(run RunRecord, node NodeView) {
	s.Dispatch(AgentCLISpawnRecord{
		Run: run.Run, Workflow: run.Workflow, Node: node.Name, Phase: node.Phase,
		Provider: node.Provider, Role: node.Role, Context: node.ContextFields,
		Status: SpawnAgentCLIStarted, At: time.Now(),
	})
}

// Dispatch 记一条启动投影（环满丢最旧，dropped 计数可见）。返回入库后的存储形态
// （Seq=受理序号——桥异步回执会话锚/登录 URL 回填的定位锚；单飞命中=返回零值记录，
// Seq=0 判别）。
func (s *AgentCLISpawnLog) Dispatch(rec AgentCLISpawnRecord) AgentCLISpawnRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inFlightLocked(rec.Run, rec.Node) {
		return AgentCLISpawnRecord{Seq: 0}
	}
	stored := s.appendLocked(rec)
	if stored.Seq != 0 {
		s.spawned++
	}
	return stored
}

// RecordSpawnError 直接落一条失败投影（CLI 缺席/启动不可达——投递根本没发生，不写
// started 空壳再翻词）。单飞语义同 Dispatch：同 run+node 已有在途 started=noop。
func (s *AgentCLISpawnLog) RecordSpawnError(rec AgentCLISpawnRecord, failureEdge, errText string) AgentCLISpawnRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inFlightLocked(rec.Run, rec.Node) {
		return AgentCLISpawnRecord{Seq: 0}
	}
	rec.Status = SpawnAgentCLIFailed
	rec.FailureEdge = strings.TrimSpace(failureEdge)
	rec.Error = strings.TrimSpace(errText)
	return s.appendLocked(rec)
}

// inFlightLocked 同 run+node 是否已有在途启动（单飞判据；调用方持 s.mu）。
func (s *AgentCLISpawnLog) inFlightLocked(run int64, node string) bool {
	for i := range s.ring {
		if s.ring[i].Run == run && s.ring[i].Node == node && s.ring[i].Status == SpawnAgentCLIStarted {
			return true
		}
	}
	return false
}

// appendLocked 追加一条投影（环满丢最旧 + 写穿透；调用方持 s.mu 且已完成单飞判定）。
func (s *AgentCLISpawnLog) appendLocked(rec AgentCLISpawnRecord) AgentCLISpawnRecord {
	if s.restoreErr != nil {
		return AgentCLISpawnRecord{}
	}
	s.seq++
	rec.Seq = s.seq
	if rec.At.IsZero() {
		rec.At = time.Now()
	}
	if rec.Status == "" {
		rec.Status = SpawnAgentCLIStarted
	}
	if s.opts.Store != nil {
		if err := s.opts.Store.AppendAgentCLISpawn(agentCLISpawnToRow(rec)); err != nil {
			persistAppend("agent-cli spawn", err)
			return AgentCLISpawnRecord{}
		}
	}
	s.ring = append(s.ring, rec)
	s.trimLocked()
	return rec
}

// AttachSession 会话锚回执回填（装配层桥异步调用——CLI sessionId 优先，缺席=pid:<n>
// 降级锚；未命中只注记不翻转——G-08 同口径）。loginURL 非空同轮回填登录透出锚。
func (s *AgentCLISpawnLog) AttachSession(seq int64, sess, loginURL string) bool {
	sess = strings.TrimSpace(sess)
	loginURL = strings.TrimSpace(loginURL)
	if sess == "" && loginURL == "" {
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
			if loginURL != "" && s.ring[i].LoginURL == "" {
				s.ring[i].LoginURL = loginURL
				changed = true
			}
			if changed && s.opts.Store != nil {
				persistAppend("agent-cli receipt", s.opts.Store.AppendAgentCLISpawn(agentCLISpawnToRow(s.ring[i])))
			}
			return changed
		}
	}
	return false
}

// MarkCompleted 完成信号回填（装配层桥在 OpenAICLISessionCompleted 到达时调用——按
// run+节点定位在途启动并翻终态形态）。返回被翻形态的记录拷贝与会话锚（桥转交
// RunLog.AgentCLISignal 作续行 history 的会话锚）；未命中/重复信号=false noop。
func (s *AgentCLISpawnLog) MarkCompleted(run int64, node, status string) (AgentCLISpawnRecord, string, bool) {
	return s.CompleteReceipt(run, node, status, "")
}

func (s *AgentCLISpawnLog) CompleteReceipt(run int64, node, status, key string) (AgentCLISpawnRecord, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.ring) - 1; i >= 0; i-- {
		if s.ring[i].Run == run && s.ring[i].Node == node && s.ring[i].Status == SpawnAgentCLIStarted {
			if strings.HasPrefix(key, "agent-cli:") && key != fmt.Sprintf("agent-cli:%d:%s:%d", run, node, s.ring[i].Seq) {
				return AgentCLISpawnRecord{}, "", false
			}
			s.ring[i].Status = status
			if s.opts.Store != nil {
				persistAppend("agent-cli receipt", s.opts.Store.AppendAgentCLISpawn(agentCLISpawnToRow(s.ring[i])))
			}
			rec := s.ring[i]
			s.trimLocked()
			return rec, rec.Session, true
		}
	}
	return AgentCLISpawnRecord{}, "", false
}

// RetireStaleAgentCLISpawn 把 run+node 的在途启动投影翻 SpawnAgentCLIStale 收口（超时
// 重试派发前调用——死会话投影不再占单飞锁，随后的 Dispatch 才能真正受理新会话）。
func (s *AgentCLISpawnLog) RetireStaleAgentCLISpawn(run int64, node string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	hit := false
	for i := range s.ring {
		if s.ring[i].Run == run && s.ring[i].Node == node && s.ring[i].Status == SpawnAgentCLIStarted {
			s.ring[i].Status = SpawnAgentCLIStale
			hit = true
			if s.opts.Store != nil {
				persistAppend("agent-cli receipt", s.opts.Store.AppendAgentCLISpawn(agentCLISpawnToRow(s.ring[i])))
			}
		}
	}
	s.trimLocked()
	return hit
}

// State 查询快照（拷贝返回，调用方可安全持有；records 旧→新）。
func (s *AgentCLISpawnLog) State() AgentCLISpawnState {
	s.mu.Lock()
	defer s.mu.Unlock()
	rs := make([]AgentCLISpawnRecord, len(s.ring))
	copy(rs, s.ring)
	return AgentCLISpawnState{Spawned: s.spawned, Dropped: s.dropped, Records: rs}
}

// agentCLISpawnToRow 投影 → 存储行形态（At=RFC3339Nano——persist.go 既有时间形态）。
func agentCLISpawnToRow(rec AgentCLISpawnRecord) runtimestore.AgentCLISpawnRow {
	return runtimestore.AgentCLISpawnRow{
		Seq: rec.Seq, Run: rec.Run, Workflow: rec.Workflow, Node: rec.Node, Phase: rec.Phase,
		Provider: rec.Provider, Role: rec.Role, Context: agentCLISpawnContextJSON(rec.Context), Status: rec.Status,
		Session: rec.Session, LoginURL: rec.LoginURL, FailureEdge: rec.FailureEdge, Error: rec.Error,
		At: rec.At.Format(time.RFC3339Nano),
	}
}

// agentCLISpawnContextJSON contextPassing.fields → JSON 文本列（空=nil 列形态 '[]' 由
// 存储面归一；json.Marshal 失败=空数组形态诚实降级，不炸启动主链）。
func agentCLISpawnContextJSON(fields []string) string {
	if len(fields) == 0 {
		return "[]"
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// isAgentCLISignalType 事件类型是否 openai CLI 完成信号族（hub 转发闸——廉价前置判定；
// scheme.yaml eventTypes 注册后经总线主干到达——run 域迁移事件不是新对账触发，dispatch
// 无目标 dead-letter 兜底，ServiceSessionCompleted 同款）。
func isAgentCLISignalType(typ string) bool {
	return typ == SignalAgentCLIDone
}

// SignalAgentCLIDone openai CLI 会话完成信号词（部署侧 CLI 会话退出后经事件注入面发布；
// involved=Workflow/<scope>/<name> 寻径，Run 定向可选；level=error|fatal=失败退出不续行）。
const SignalAgentCLIDone = schemelib.EventTypeOpenAICLISessionCompleted

// agentCLIGateLocked 停留门（与 fanout/inner/serviceGate 同族缺口收口——#330 病灶形）：
// openai CLI agent 节点经审批边（judge 自判放行/人批 ResumeSignal）或判断词查表到达（这两
// 路不走 landAfterAdvanceLocked）时，run 驻留在该相位而落点判定只在 advance 步命中——下一轮
// advance 直接把节点机械跳过。本门=驻留即补 landing：当前相位=provider=openai-cli 的 agent
// 节点 ∧ History 无落点行（To==本相位的 agentcli-spawn）→ 挂起+锁外派发；会话完成
// AgentCLISignal 续行回本相位后本门放行（History 标记防重复）沿表 advance 离开。受理首步钩子
// 与 landAfterAdvanceLocked 落点、retry 回退落点均已留 To==本相位行——门零重复派发。调用方
// 持 r.mu；OpenAICLISpawns 缺席=零翻转（返回 nil 既有行为面不变）。
func (r *RunLog) agentCLIGateLocked(run *RunRecord) *spawnReq {
	node, ok := agentCLINodeOf(run.Nodes, run.Phase)
	if !ok || r.agentCLISpawner(node) == nil {
		return nil
	}
	for _, h := range run.History {
		if h.On == EdgeAgentCLISpawn && h.To == run.Phase {
			return nil // 本相位落点行在案（landAfter/受理首步/本门此前已补）——放行 advance 离开
		}
	}
	at := stampNano(time.Now())
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeAgentCLISpawn, At: at})
	run.Status = RunSuspended
	run.SuspendWhy = SuspendAgentCLI
	if r.opts.Store != nil {
		persistAppend("run agent-cli 驻留补 landing", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return &spawnReq{kind: spawnKindAgentCLI, run: *run, node: node}
}

// agentCLITimeoutOf 生效 agent-cli 挂起超时阈值（RunOptions.AgentCLISuspendTimeout 显式
// 值>0 覆盖缺省；零值/负值=先 scheme runGovernance.agentCli.suspendTimeout 热读（#544——
// 会话预算放大后失联阈值须同步放大，否则预算未到点即被收尸重派），再缺省——issue #79
// 「可配阈值<=0 走缺省」同口径）。
func (r *RunLog) agentCLITimeoutOf() time.Duration {
	if r.opts.AgentCLISuspendTimeout > 0 {
		return r.opts.AgentCLISuspendTimeout
	}
	if r.opts.Scheme != nil {
		if d := r.opts.Scheme.RunGovernance().AgentCLISuspendTimeout; d > 0 {
			return d
		}
	}
	return agentCLISuspendTimeout
}

// agentCLIReviewTimeoutOf 生效复核计划 agent 会话进度超时阈值（#545——RunOptions 显式
// 值>0 覆盖；零值=先 scheme runGovernance.agentCli.reviewTimeout 热读，再缺省 3h。
// 与 agentCLITimeoutOf 分离：失联收尸闸对复核 run 豁免，本阈是复核 run 的独立终点）。
func (r *RunLog) agentCLIReviewTimeoutOf() time.Duration {
	if r.opts.AgentCLIReviewTimeout > 0 {
		return r.opts.AgentCLIReviewTimeout
	}
	if r.opts.Scheme != nil {
		if d := r.opts.Scheme.RunGovernance().AgentCLIReviewTimeout; d > 0 {
			return d
		}
	}
	return agentCLIReviewTimeout
}

// AgentCLISignal openai CLI 会话完成信号的 run 域续行判定（issue #324——hub 按可选能力接口
// AgentCLISignalSink 转发，cored 装配的桥在翻完启动投影终态后转交本入口并携带会话锚）。
// 匹配口径与 ServiceSignal 同款：信号按 involved=Workflow 对象引用寻径，作用于该锚**最新
// 挂起 run**（TargetRun>0=定向覆盖）中 SuspendWhy=agent-cli 的当前 run；命中=沿轨迹落续行
// 行（on=agentcli-resume，SessionID=会话锚回执——G-08 done+agentSession 口径，非空时同轮
// 回填 run.SessionID #5 红线）、status 翻回 running（SuspendWhy 清空），下轮 Advance 沿表
// 续行。decision 判断词（2026-11-28 分叉裁决——CLI 会话结论末行 [decision:词] 标记随完成
// 信号回传，语义同 OpsSignal/ServiceSignal：命中判断边立即走+落点钩子派发；未命中/未携带=
// 机械 advance 兜底）。level=error|fatal 时，本轮明确的队列拒绝直接失败；
// 其他失败落 agentcli-error 并保持挂起。session 参数=启动投影回执的会话锚（空=诚实缺席
// 续行行不带会话锚不编造）；involved 无 Workflow 锚但带 TargetRun 的（子流程 CLI 会话完成事件
// involved 常为 Repository/<repo>#<N>——spawn 载荷 involved 原样回传）按定向 run 序号匹配，
// 防子 run 因锚形态不符永久挂起。
func (r *RunLog) AgentCLISignal(rec TriggerRecord, session string) {
	if !isAgentCLISignalType(rec.Type) {
		return
	}
	name, hasAnchor := workflowRefOf(rec.Involved)
	if !hasAnchor && rec.TargetRun <= 0 {
		return
	}
	// 判断分叉派发队列（锁内收集出锁派发——decision 边落点=执行单元节点时与 Advance 同一
	// 挂起-派发落面；ServiceSignal 同构）。
	var forkQ []spawnReq
	defer func() {
		r.mu.Unlock()
		for _, sp := range forkQ {
			r.dispatchSpawnReq(sp)
		}
	}()
	r.mu.Lock()
	target := rec.TargetRun
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if target > 0 && run.Run != target {
			continue
		}
		if len(run.Phases) == 0 {
			continue // 相位未投影无从续行
		}
		if hasAnchor && run.Workflow != name {
			continue
		}
		if run.Status != RunSuspended || run.SuspendWhy != SuspendAgentCLI {
			continue // 非 agent-cli 挂起态（审批挂起/终态/在途）不作用——继续扫描更旧 run
		}
		if pendingPrerequisite(*run) != "" {
			continue
		}
		if rec.Level == "error" || rec.Level == "fatal" {
			// Unknown external outcomes stay suspended. A bound admission refusal
			// is terminal for this attempt and must not start the timeout clock.
			run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeAgentCLIError,
				At: stampNano(time.Now()), SessionID: session,
				Note: truncateRunNote("openai CLI 会话失败退出（level=" + rec.Level + "）——run 保持挂起缺口可见")})
			if QueueRejection(*run) {
				h := &run.History[len(run.History)-1]
				h.On, h.Note = EdgeQueueRejected, QueueRejectedReason
				landNodeVerdict(run, run.PhaseNodeOf(""), EdgeQueueRejected, QueueRejectedReason)
				run.Status, run.SuspendWhy = RunFailed, ""
				r.notifyParentLocked(run)
			}
			if r.opts.Store != nil {
				persistAppend("run agent-cli 失败退出留痕", r.opts.Store.AppendRun(runToRow(*run)))
			}
			return
		}
		if run.Consumed(rec) {
			return
		}
		terminalBlocked := strings.EqualFold(strings.TrimSpace(rec.Decision), "blocked")
		if terminalBlocked {
			rec.Decision = "blocked"
		}
		decision, bindings, err := resolveReceipt(run, rec.Decision, nil)
		if _, declared := stepByTable(run.Transitions, run.Phase, rec.Decision); err != nil && (!terminalBlocked || declared) {
			histAppend(run, run.Phase, run.Phase, EdgeAgentCLIError)
			run.History[len(run.History)-1].Note = err.Error()
			if r.opts.Store != nil {
				persistAppend("rejected receipt", r.opts.Store.AppendRun(runToRow(*run)))
			}
			return
		}
		if err == nil {
			rec.Decision = decision
		}
		histAppend(run, run.Phase, run.Phase, EdgeAgentCLIResume)
		run.History[len(run.History)-1].Receipt = receiptKey(rec)
		if session != "" {
			run.History[len(run.History)-1].SessionID = session
			run.SessionID = session // #5：run 投影回填真会话锚（持久写穿透在下方同轮落行）
		}
		if n := note2Summary(rec.Decision); n != "" {
			run.History[len(run.History)-1].Note = truncateRunNote(n)
		}
		// A blocked receipt is not a successful completion. A declared
		// recovery edge takes precedence over the terminal failure.
		if strings.EqualFold(strings.TrimSpace(rec.Decision), "blocked") {
			next, declared := stepByTable(run.Transitions, run.Phase, "blocked")
			if !declared || next == run.Phase {
				run.Status, run.SuspendWhy = RunFailed, ""
				run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeAgentCLIError, At: stampNano(time.Now()), SessionID: session, Note: "decision:blocked — 节点执行受阻，详见会话回执"})
				word, note := EdgeAgentCLIError, "节点执行受阻，详见会话回执"
				if v := run.Verify; v != nil && !v.OK && v.RejectedAttempt != "" && v.RejectedAttempt == AttemptID(*run) {
					word, note = "verify-blocked", "验证失败。"+strings.Join(v.FindingLines(8), "、")
					run.History[len(run.History)-1].Note = truncateRunNote(note)
				}
				landNodeVerdict(run, run.PhaseNodeOf(""), word, truncateRunNote(note))
				if r.opts.Store != nil {
					persistAppend("agent blocked", r.opts.Store.AppendRun(runToRow(*run)))
				}
				r.notifyParentLocked(run)
				return
			}
			rec.Decision = "blocked"
		}
		run.Status = RunRunning
		run.SuspendWhy = ""
		// 判断分叉（2026-11-28 用户裁决）：回执携带 decision 词且当前相位有该判断边 →
		// 立即沿判断边走（迁移行 on=<判断词>）；落点=执行单元节点则同一挂起-派发落面
		// （forkQ 出锁派发）。未命中/未携带=纯续行（机械 advance 兜底）。
		if d := rec.Decision; d != "" {
			if next, ok := stepByTable(run.Transitions, run.Phase, d); ok && next != run.Phase {
				run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: d, Bindings: bindings, At: stampNano(time.Now())})
				run.Phase = next
				if sp := r.landAfterAdvanceLocked(run, next); sp != nil {
					forkQ = append(forkQ, *sp)
				}
			}
		}
		if r.opts.Store != nil {
			persistAppend("run agent-cli 续行", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return
	}
}

// AgentCLILoginTimeout openai CLI 登录等待超时的失败终态（引擎侧收口点——装配层桥在登录
// 轮询超阈值时调用）：定位 run 的 agent-cli 挂起态 → history 落 agentcli-timeout 行
// （Note=「等待 openai 登录超时」显式原因——R-ENG-15 不静默/#299 不空等）→ status=failed、
// SuspendWhy 清空 → 写穿透 + 通知父 run join（不永久卡父流程）。非 agent-cli 挂起/run 已终态
// =false。
func (r *RunLog) AgentCLILoginTimeout(runID int64, node, reason string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		rg := &r.ring[i]
		if rg.Run != runID {
			continue
		}
		if rg.Status != RunSuspended || rg.SuspendWhy != SuspendAgentCLI {
			return false
		}
		rg.History = append(rg.History, HistoryRow{
			From: rg.Phase, To: rg.Phase, On: EdgeAgentCLITimeout, At: stampNano(time.Now()),
			Note: truncateRunNote(reason), Evidence: "failureEdge=login-timeout node=" + node,
		})
		rg.Status = RunFailed
		rg.SuspendWhy = ""
		if r.opts.Store != nil {
			persistAppend("run agent-cli 登录超时终态", r.opts.Store.AppendRun(runToRow(*rg)))
		}
		r.notifyParentLocked(rg)
		return true
	}
	return false
}

// AttachAgentCLISessionID 会话锚同步回填（装配层桥宿主回执到手即调——plan 面
// AttachPlanSessionID 同款：末条 agentcli-spawn 行 + run 投影同轮回填，可见性红线——
// run 卡 sessionId 不再是空运行空词）。非 agent-cli 挂起/锚空=false noop。
func (r *RunLog) AttachAgentCLISessionID(run int64, session string) bool {
	return r.attachAgentSession(run, nil, session)
}
func (r *RunLog) AttachAttemptSession(attempt RunRecord, session string) bool {
	return r.attachAgentSession(attempt.Run, &attempt, session)
}
func (r *RunLog) attachAgentSession(run int64, attempt *RunRecord, session string) bool {
	session = strings.TrimSpace(session)
	if session == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		rg := &r.ring[i]
		if rg.Run != run || rg.SuspendWhy != SuspendAgentCLI {
			continue
		}
		if attempt != nil && (rg.Status != RunSuspended || rg.Involved != attempt.Involved || rg.Phase != attempt.Phase || AttemptID(*rg) != AttemptID(*attempt)) {
			return false
		}
		for j := len(rg.History) - 1; j >= 0; j-- {
			if rg.History[j].On == EdgeAgentCLISpawn || rg.History[j].On == EdgeAgentCLIRetry {
				if attempt != nil && rg.History[j].SessionID != "" && rg.History[j].SessionID != session {
					return false
				}
				if rg.History[j].SessionID == session && rg.SessionID == session {
					return true
				}
				rg.History[j].SessionID = session
				rg.SessionID = session
				if r.opts.Store != nil {
					persistAppend("run agent-cli 会话锚回填", r.opts.Store.AppendRun(runToRow(*rg)))
				}
				return true
			}
		}
	}
	return false
}

// 编译期断言：AgentCLISpawnLog 满足 AgentCLISpawner。
var _ AgentCLISpawner = (*AgentCLISpawnLog)(nil)
