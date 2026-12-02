// dispatch.go —— apply-workflow agent 派单面（v0.50，R-8——workflow-runtime.md §8+§11.2）。
// 设计依据：instance 仓 runtime/workflow-runtime.md §8（workflow 落地=专用 agent
// apply-workflow，AUTOLEVEL=ask 默认）+ §11.1 落地形态二分（骨架+节点接线=cored 确定性
// 机械面；实现代码=apply-workflow agent 面）+ §11.2 拉起形态首段（骨架物化即派单受理投影）
// + agent-session.md §2（AUTOLEVEL：ask=「问不问」的数据面在册——批准/拉起动作面随真实
// 拉起段落地）。
//
// 触发接线：物化器一次真实物化动作（created|updated——骨架新建/更新，即「该版本实现未落」
// 的机械签名）→ 记一条对 apply-workflow 锚的派单受理投影；noop（幂等重入零差异）/skipped
// （非本物化器所有面）不派单——无新实现可做，不制造噪音。
//
// 诚实投影（wake.go 同构）：**派单受理 ≠ agent 会话已拉起**（真实拉起=dsh 会话挂载/
// agent-session 域，declared-deferred）——本面只证明「骨架→agent 派单接口面已接线」。
// 观测面非账本：持久态=骨架对象本体（聚合面 execution.skeleton=true）+ apply_log 审计
// （workflow:bind 行）；本面=受理投影（环有界；挂接 Store 后写穿透 rt_dispatch_records
// ——G-01 收口：投影重启恢复，恢复的是投影视图不是派发动作重放，幂等重入语义不变）。
//
// 解耦口径：本件只依赖 apply.Result 投影，零新写路径零旁路；sink 由装配层注入
// （nil=静默不派单——headless 载体/旧装配零影响）。
package flowbind

import (
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

// 派单锚与词汇（workflow-runtime.md §8：builtin 派单锚+AUTOLEVEL=ask 默认；扩展=Agent
// 文档面 spec.autoLevel 读面落地时改读声明——当前 builtin 常量，声明面外不即兴）。
const (
	// DispatchAgent 派单目标锚（builtin 专用 agent——concepts/workflow.md §1.2）。
	DispatchAgent = "apply-workflow"
	// DispatchAccepted 受理状态词（与 workflow.WakeAccepted 同语义族：受理投影，非拉起）。
	DispatchAccepted = "accepted"
	// DispatchAutoLevel 派单 autoLevel 数据。2026-12-02 用户令「autoLevel 是 auto 这种解 bug
	// 先全自动吧」：解 bug 的骨架派单（kind=workflow）默认 auto=不挂待批；提案派单仍 ask。
	// 部署侧可用 CORE_DISPATCH_AUTOLEVEL=ask|auto 全局覆写（观测面同词）。
	DispatchAutoLevel = "auto"
)

// DispatchRecord 一条派单受理投影（apply-workflow 锚——v0.50=骨架物化→agent 派单接口面的
// 受理留痕；v0.51 扩展=第二触发源 Proposal 批准派单（kind=proposal，载荷带提案名/目标/验收）。
// 观测面非账本，账本=apply_log 归档+骨架对象本体+Proposal 对象状态机）。
type DispatchRecord struct {
	Seq       int64  // 派单序号（本 sink 进程内单调递增，1 起）
	Agent     string // 派单目标锚（apply-workflow）
	Status    string // 受理状态（v0.50 恒 DispatchAccepted）
	AutoLevel string // 派单 autoLevel（ask 默认——agent-session.md §2 级别数据面）
	Action    string // 触发动作（created|updated=骨架物化；approved=Proposal 批准——noop/skipped 不派单）
	Kind      string // 触发源种类（v0.51：workflow|proposal——恒投影，空值视为 workflow 兼容旧形）
	Workflow  string // workflow 锚名（kind=workflow：实现对象）
	Scope     string // 对象 scope
	Connector string // 骨架对象名（绑定 ConnectorOps——实现落点；kind=proposal 空）
	// v0.51 Proposal 派单载荷（kind=proposal：执行体输入随行——agent 面消费余量）。
	Proposal   string   // proposal 锚名
	Title      string   // 提案标题（spec.title）
	Summary    string   // 目标（spec.summary）
	Acceptance []string // 验收标准（spec.acceptance——Goal.acceptance 同词汇）
	Priority   string   // 优先级（spec.priority）
	Proposer   string   // 提出人（spec.proposer）
	RV         int64    // 落库后 resourceVersion（实现侧 diff 基线）
	EventID    string   // 关联 DocApplied 回执 id（apply 来源链——可回指 event_log）
	// v0.55 节点接线载荷（kind=workflow 行——拉起投影面首件，workflow-runtime.md §11.2 第三段：
	// 派单受理行=apply-workflow 的拉起输入面；节点清单=骨架 spec.flow.nodes 投影单点真相，
	// 聚合面 reconcile.executionFlow 消费同一投影零硬编码）。
	Nodes []Node
	At    time.Time // 受理时刻
}

// 派单源种类词（Kind 字段取值；v0.50 形记录投影补 workflow——新载荷键=代际判别器）。
const (
	DispatchKindWorkflow = "workflow"
	DispatchKindProposal = "proposal"
)

// DispatchSink 派单投影落点（装配层注入；实现须**非阻塞**且不得回调物化器——进程内投影面，
// WakeSink 同款约束）。nil=静默零派单。
type DispatchSink interface {
	Dispatch(rec DispatchRecord)
}

// DispatchOptions 派单投影环可调项（零值可用）。
type DispatchOptions struct {
	// RingSize 派单环容量（缺省 256）：溢出丢最旧、dropped 计数可见。
	RingSize int
	// Store 运行态投影存储挂接（R-ENG §1 可选能力——nil=纯内存既有行为面零翻转）。挂接后
	// 写穿透（受理同步 AppendDispatch——同 seq 重放 noop）+ 启动恢复（New 时装载历史行续接
	// seq/accepted 与环内最近投影；rt_dispatch_records 权威续接，memory 空启动=零行）。
	// 恢复面语义（perf-lint-baseline.md §2.3）：恢复的是投影视图不是派发动作重放——恢复后
	// 骨架对象幂等重入照旧 noop 不重复派单，「进程内环有界、重启归零」口径由 rt_* 装载承接。
	Store runtimestore.Store
}

// DispatchState 查询快照（DispatchLog.State() 返回值）。
type DispatchState struct {
	Accepted int64            // 累计受理（含已被环挤出的）
	Dropped  int64            // 环溢出丢弃计数（可观测）
	Records  []DispatchRecord // 环内派单投影（旧→新）
}

// DispatchLog 派单受理投影的进程内落点（DispatchSink 缺省实现；并发安全；与 workflow.WakeLog
// 同构——无出站机器，受理即终态投影）。
type DispatchLog struct {
	opts DispatchOptions

	// Approvals ask 批准动作面伴生投影（v0.56 R-10——workflow-runtime.md §11.4 第一段；
	// nil=静默零投影——旧装配兼容）。Dispatch 同拍调用 Approvals.Attach（受理即挂批准投影）。
	Approvals *SyncApprovals

	mu       sync.Mutex
	seq      int64
	ring     []DispatchRecord
	accepted int64
	dropped  int64
}

// NewDispatchLog 构建派单投影落点。挂有 Store 时先做启动恢复（R-ENG §1——装载历史行填
// 环内最近 RingSize 条、seq/accepted 续接为行数口径；dropped=恢复前的环挤出不可考，诚实投影）。
func NewDispatchLog(opts *DispatchOptions) *DispatchLog {
	d := &DispatchLog{}
	if opts != nil {
		d.opts = *opts
	}
	if d.opts.RingSize <= 0 {
		d.opts.RingSize = 256
	}
	if d.opts.Store != nil {
		rows := loadDispatchRows(d.opts.Store)
		if len(rows) > 0 {
			records := make([]DispatchRecord, len(rows))
			maxSeq := int64(0)
			for i, r := range rows {
				records[i] = dispatchFromRow(r)
				if r.Seq > maxSeq {
					maxSeq = r.Seq
				}
			}
			d.seq = maxSeq
			d.accepted = int64(len(rows))
			if excess := len(records) - d.opts.RingSize; excess > 0 {
				records = records[excess:]
			}
			d.ring = records
		}
	}
	return d
}

// Dispatch 记一条派单受理投影（环满丢最旧，dropped 计数可见）。ask 批准动作面（v0.56
// R-10）：受理同拍挂一条 pending 批准投影（autoLevel=ask 的派单默认挂批准——approval.go）。
func (d *DispatchLog) Dispatch(rec DispatchRecord) {
	d.mu.Lock()
	d.seq++
	rec.Seq = d.seq
	d.accepted++
	if excess := len(d.ring) + 1 - d.opts.RingSize; excess > 0 {
		d.ring = d.ring[excess:]
		d.dropped += int64(excess)
	}
	approvals := d.Approvals
	d.ring = append(d.ring, rec)
	// 写穿透（R-ENG §1）：受理词形同步 Append（受理即终态——同 seq 重放 noop；锁内同步
	// 落库与投影同序，失败只注记不翻转投影行为——persistAppend）。
	if d.opts.Store != nil {
		persistAppend("派单受理", d.opts.Store.AppendDispatch(dispatchToRow(rec)))
	}
	d.mu.Unlock()
	if approvals != nil {
		approvals.Attach(rec) // ask 批准投影同拍（受理≠拉起；批准=Apply 判定）
	}
}

// State 查询快照（拷贝返回，调用方可安全持有；records 旧→新）。
func (d *DispatchLog) State() DispatchState {
	d.mu.Lock()
	defer d.mu.Unlock()
	rs := make([]DispatchRecord, len(d.ring))
	copy(rs, d.ring)
	return DispatchState{Accepted: d.accepted, Dropped: d.dropped, Records: rs}
}

// 编译期断言：DispatchLog 满足 DispatchSink。
var _ DispatchSink = (*DispatchLog)(nil)
