// plansession.go —— plan session 执行面（2026-11-29 用户裁决 workflow.md §9c：apply 后第一个
// 环节=plan session）。
//
// 设计裁决（issue #52 / workflow.md §9c，commit ae9b360 已落文档）：DocApplied 触发 workflow
// 后不再直落 developer-system 执行——先经一个**重型 dsh 真 session**（unit=agent, op=plan-design,
// executor=dsh）做计划与设计：输入=本次 apply 的文档变更，输出=PlanDoc（做什么/为什么/改哪些
// 文件/风险与回滚/验收判据）+ 设计文档（ImplDoc 修订/新增）。
//
// 可见性红线（同规则 22）：run 视图可下钻 plan session 对话过程（headless_chat 通路）+ plan
// 产物原文（PlanDoc/ImplDoc 深链）——history.sessionId 空转=实现缺陷。plan 产物落文档对象
// （fieldManager=plan-session），人可见可评但不阻塞执行链（人拦在 approval-gate，不在 plan
// 后断流）。
//
// 零翻转口径（与 ServiceSpawns/InnerAgent 同范式）：RunOptions.PlanSessions 缺席（nil）=既有
// 行为面零翻转——plan-design 节点照旧纯查表推进，不挂起不拉起。装配层显式挂接才生效；本包只
// 做引擎面的挂起/拉起投影与会话锚回执，真正 dsh session 与文档落库归装配层桥。
package workflow

import (
	"strings"
	"sync"
	"time"
)

// plan session 信号/挂起/拉起词形。
const (
	// SignalPlanDone plan session 完成信号（部署侧 session 退出后经事件注入面发布；
	// involved=Workflow/<scope>/<name> 寻径，Run 定向可选）。
	SignalPlanDone = "PlanSessionCompleted"

	// SuspendPlan 挂起因由词（RunRecord.SuspendWhy）——plan session 执行中，与 service/
	// inner-agent 挂起区分（审批挂起归 ResumeSignal 管辖）。
	SuspendPlan = "plan-session"

	// SpawnPlanSpawned 拉起已受理（桥回执前稳态）；SpawnPlanCompleted 完成；SpawnPlanFailed 失败。
	SpawnPlanSpawned   = "spawned"
	SpawnPlanCompleted = "completed"
	SpawnPlanFailed    = "failed"

	// EdgePlanSpawn plan 落点迁移行词形（history on——迁移+挂起一体留痕）；
	// EdgePlanResume plan 完成续行行词形（SessionID=真实 dsh sessionId 回执）。
	EdgePlanSpawn  = "plan-session-spawn"
	EdgePlanResume = "plan-session-resume"

	// PlanFieldManager plan 产物落文档对象的 fieldManager 词形（文档面据此检索本轮 PlanDoc/
	// ImplDoc——可见性红线的写侧锚，装配层桥落库复用本常量，零硬编码双源）。
	PlanFieldManager = "plan-session"
)

// PlanArtifact 一条 plan 产物深链投影（plan session 完成的产物原文链接——run 视图据此下钻
// PlanDoc/ImplDoc 原文；Name=文档对象名，URL=可选深链，空=由前端按 Name 拼对象链接）。
type PlanArtifact struct {
	DocType string `json:"docType"`       // 文档类型（PlanDoc|ImplDoc）
	Name    string `json:"name"`          // 文档对象名（文档面可检索锚）
	URL     string `json:"url,omitempty"` // 深链（装配层回执提供；空=按 Name 拼）
}

// isPlanSessionSignalType 事件类型是否 plan session 信号族（hub 转发闸——廉价前置判定）。
func isPlanSessionSignalType(typ string) bool { return typ == SignalPlanDone }

// planNodeOf 相位 → plan session 节点投影（纯查投影）：plan-design 词形唯一判据=op==
// "plan-design"（design word form {unit: agent, op: plan-design, executor: dsh, outputs}）。
// executor 为空按缺省重型 dsh 通路处理（executor=inner 归 InnerAgent 面——不落本面）。
func planNodeOf(nodes []NodeView, phase string) (NodeView, bool) {
	for _, n := range nodes {
		if n.Phase == phase && n.Op == "plan-design" && n.Executor != "inner" {
			return n, true
		}
	}
	return NodeView{}, false
}

// PlanSessionSpawner run 域 plan session 拉起面（可选能力——RunOptions.PlanSessions 挂接；
// nil=零翻转）。实现须**非阻塞**（Advance/StartRun 锁内收集、锁外派发）且**不得回调 RunLog**
// （进程内投影面；会话锚/完成回执走独立入口）。节点投影携带 outputs——装配层据此拉起 session
// 并把 PlanDoc/ImplDoc 落文档对象（fieldManager=plan-session）。
type PlanSessionSpawner interface {
	SpawnPlanSession(run RunRecord, node NodeView)
}

// PlanSignalSink plan 完成信号面（hub 可选挂接——BindPlanSignals；装配层桥实现：翻拉起投影
// 终态后转交 RunLog.PlanSignal 续行并携带 sessionId + 产物深链）。非阻塞契约同族（锁内转发）。
type PlanSignalSink interface {
	PlanSignal(rec TriggerRecord)
}

// PlanSessionRecord 一条 plan session 拉起投影（观测面非账本——账本=event_log 归档 + run 投影
// history 行）。Session=真实 dsh sessionId（桥回执 Async AttachSession 回填；空=未回填诚实缺席）。
type PlanSessionRecord struct {
	Seq      int64     // 拉起序号（本 sink 进程内单调递增，1 起）
	Run      int64     // 来源 run 序号
	Workflow string    // workflow 锚名
	Node     string    // 节点名（spec.phases 富声明 name）
	Phase    string    // 落点相位锚
	Agent    string    // 执行 agent 锚（adapter.planSession.agent；空=未声明）
	Outputs  []string  // 产物文档类型（PlanDoc/ImplDoc）
	Status   string    // spawned|completed|failed
	Session  string    // 会话锚回执（dsh sessionId；空=未回填）
	At       time.Time // 拉起受理时刻
}

// PlanSessionState 查询快照（PlanSessionLog.State() 返回值）。
type PlanSessionState struct {
	Spawned int64               // 累计拉起受理
	Dropped int64               // 环溢出丢弃计数
	Records []PlanSessionRecord // 环内拉起投影（旧→新）
}

// PlanSessionLog plan session 拉起投影的进程内落点（PlanSessionSpawner 缺省实现；并发安全；
// 与 ServiceSpawnLog/WakeLog 同构——无出站机器，出站由装配层包装注入）。
type PlanSessionLog struct {
	ringSize int

	mu      sync.Mutex
	seq     int64
	ring    []PlanSessionRecord
	spawned int64
	dropped int64
}

// PlanSessionLogOptions 拉起投影环可调项（零值可用）。
type PlanSessionLogOptions struct {
	RingSize int // 缺省 256
}

// NewPlanSessionLog 构建拉起投影落点。
func NewPlanSessionLog(opts *PlanSessionLogOptions) *PlanSessionLog {
	p := &PlanSessionLog{}
	if opts != nil {
		p.ringSize = opts.RingSize
	}
	if p.ringSize <= 0 {
		p.ringSize = 256
	}
	return p
}

// SpawnPlanSession 记一条拉起投影（PlanSessionSpawner 缺省实现；真实 dsh session 由装配层
// 包装注入——本缺省实现只落进程内投影，agent 留空=未解析诚实缺席）。
func (p *PlanSessionLog) SpawnPlanSession(run RunRecord, node NodeView) {
	p.Dispatch(PlanSessionRecord{
		Run: run.Run, Workflow: run.Workflow, Node: node.Name, Phase: node.Phase,
		Outputs: node.Outputs, Status: SpawnPlanSpawned, At: time.Now(),
	})
}

// Dispatch 记一条拉起投影（环满丢最旧，dropped 计数可见）。同 run 同节点重复受理=noop 单飞
// （挂起 run 不再推进，天然幂等；此口径兜底人为重放）。返回落账后的记录（Seq=0=单飞命中）。
func (p *PlanSessionLog) Dispatch(rec PlanSessionRecord) PlanSessionRecord {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.ring {
		if p.ring[i].Run == rec.Run && p.ring[i].Node == rec.Node && p.ring[i].Status == SpawnPlanSpawned {
			return PlanSessionRecord{Seq: 0}
		}
	}
	p.seq++
	p.spawned++
	if excess := len(p.ring) + 1 - p.ringSize; excess > 0 {
		p.ring = p.ring[excess:]
		p.dropped += int64(excess)
	}
	rec.Seq = p.seq
	if rec.At.IsZero() {
		rec.At = time.Now()
	}
	if rec.Status == "" {
		rec.Status = SpawnPlanSpawned
	}
	p.ring = append(p.ring, rec)
	return p.ring[len(p.ring)-1]
}

// AttachSession 会话锚回执回填（装配层桥异步调用——dsh sessionId；空=回填失败，诚实缺席）。
func (p *PlanSessionLog) AttachSession(seq int64, sess string) bool {
	sess = strings.TrimSpace(sess)
	if sess == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.ring {
		if p.ring[i].Seq == seq {
			p.ring[i].Session = sess
			return true
		}
	}
	return false
}

// MarkCompleted 完成信号回填（装配层桥在 PlanSessionCompleted 到达时调用——按 run+节点定位
// 在途拉起翻终态词形）。返回被翻词形的记录拷贝与会话锚（桥转交 RunLog.PlanSignal 续行）。
func (p *PlanSessionLog) MarkCompleted(run int64, node, status string) (PlanSessionRecord, string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := len(p.ring) - 1; i >= 0; i-- {
		if p.ring[i].Run == run && p.ring[i].Node == node && p.ring[i].Status == SpawnPlanSpawned {
			p.ring[i].Status = status
			return p.ring[i], p.ring[i].Session, true
		}
	}
	return PlanSessionRecord{}, "", false
}

// State 查询快照（拷贝返回，调用方可安全持有；records 旧→新）。
func (p *PlanSessionLog) State() PlanSessionState {
	p.mu.Lock()
	defer p.mu.Unlock()
	rs := make([]PlanSessionRecord, len(p.ring))
	copy(rs, p.ring)
	return PlanSessionState{Spawned: p.spawned, Dropped: p.dropped, Records: rs}
}

// 编译期断言：PlanSessionLog 满足 PlanSessionSpawner（缺省实现可直接注入引擎）。
var _ PlanSessionSpawner = (*PlanSessionLog)(nil)

// AttachPlanSessionID 会话锚回执回填 run 投影（装配层桥在 AttachSession 成功后调用——plan
// 拉起行 history.sessionId 与 run.SessionID 同步回填，可见性红线：sessionId 空转=缺陷）。
// 命中该锚最新 plan 挂起 run 的 plan-session-spawn 行就地覆写；未命中=诚实缺席不翻转。
func (r *RunLog) AttachPlanSessionID(run int64, session string) bool {
	session = strings.TrimSpace(session)
	if session == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		rg := &r.ring[i]
		if rg.Run != run || rg.SuspendWhy != SuspendPlan {
			continue
		}
		for j := len(rg.History) - 1; j >= 0; j-- {
			if rg.History[j].On == EdgePlanSpawn {
				rg.History[j].SessionID = session
				rg.SessionID = session
				if r.opts.Store != nil {
					persistAppend("run plan 会话回填", r.opts.Store.AppendRun(runToRow(*rg)))
				}
				return true
			}
		}
		return false
	}
	return false
}

// PlanSignal plan session 完成信号的 run 域续行判定（同 ServiceSignal 口径）：plan 信号族事件
// 按 involved=Workflow 对象引用寻径，作用于该锚**最新挂起 run**（TargetRun>0=定向覆盖）中
// SuspendWhy=plan-session 的现势 run；命中=沿轨迹落续行行（on=plan-session-resume，SessionID=
// 真实 dsh sessionId 回执——可见性红线）、产物深链随 run 留痕、status 翻回 running（下拍 Advance
// 沿表续行，落点若是 developer-system service 节点=继续挂起拉起）。零动作防御面：非本族事件/
// involved 非 Workflow 引用/非 plan 挂起态/已续行（重复完成信号幂等 noop）一律原样保留。
func (r *RunLog) PlanSignal(rec TriggerRecord, session string, artifacts []PlanArtifact) {
	if !isPlanSessionSignalType(rec.Type) {
		return
	}
	name, ok := workflowRefOf(rec.Involved)
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	target := rec.TargetRun
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if target > 0 && run.Run != target {
			continue
		}
		if run.Workflow != name || len(run.Phases) == 0 {
			continue
		}
		if run.Status != RunSuspended || run.SuspendWhy != SuspendPlan {
			continue // 非 plan 挂起态（审批/service/终态/在途）不作用——继续扫描更旧 run
		}
		histAppend(run, run.Phase, run.Phase, EdgePlanResume)
		if session != "" {
			run.History[len(run.History)-1].SessionID = session
			run.SessionID = session
		}
		if len(artifacts) > 0 {
			run.PlanArtifacts = append(run.PlanArtifacts, artifacts...)
		}
		run.Status = RunRunning
		run.SuspendWhy = ""
		if r.opts.Store != nil {
			persistAppend("run plan 续行", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return
	}
}
