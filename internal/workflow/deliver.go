// deliver.go —— notification 送达投影面（引擎主体第四段 v0.16——真实启动第二子段；
// v0.17 收尾：受理后的真实通道出站挂接——送达状态机 accepted→sent/failed）。
// 事件语义锚（concepts/event.md）：notification/<通道> 族目标（route 主路与 cc 旁路）
// 在执行面=notification 且装配层已登记接线（TriggerHub.WireExecutor(ExecNotification)）时，
// 触发骨架把该绑定推进为一条 DeliveryRecord（一次送达的受理投影），查询面见
// GET /v1/notifications/deliveries。
//
// 解耦边界（诚实投影，与 run.go 同构）：送达记录=送达已受理 + 通道投影（notification 规则 4
// 的送达记录进 ops DB 属账本落地轮；本投影是进程内观测面非账本，账本=event_log）。
// v0.17 起，装配层可经 DeliveryOptions.Outbound 注入**真实出站执行器**（cored-bridge.md
// §2.3：exec 出站桥接实现侧出站入口，依赖方向不反转——本包不感知通道内部）：受理后异步
// 出站，出站完成把该投影就地翻转为 sent/failed（一次尝试，无重试；重试/降级/静默
// declared-deferred）。未注入出站时语义与 v0.16 完全一致（恒 accepted，零 goroutine）。
//
// route 与 cc 双路（与 run 面的差异点，声明如下）：run 投影只消费 route 主路（v0.15 口径），
// 送达投影同时消费 route 主路与 cc 旁路——通知本身即旁路语义（Escalate 的 root 上报为主路、
// notification 送达为旁路；ApprovalNeeded 则以通知为主路），主/旁维度由 Origin 字段留痕，
// 单一 sink 双路收编（不再为旁路单开 sink 面）。非 notification 执行面（workflow/agent/none）
// 不产生送达投影。
//
// 通知门链（v0.35 KI-001 通知段修复）：受理前三闸=minLevel 等级过滤→PhaseGate 阶段门
// （通知只由相位终态事实触发——apply 写入不触发用户通知）→dedup.window 聚合（窗口内同
// dedupKey 至多一封，其余 deduped 计数可查询）；gated/filtered/deduped 三计数随载荷新键
// 出现=代际判别器。判定器见 notifygate.go；nil 选项=既有行为面零翻转（零值可用口径）。
package workflow

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 送达状态词汇（v0.16 受理；v0.17 扩出站结果——status 就地翻转，一投影一终态）。
const (
	DeliverAccepted = "accepted" // 送达已受理（通道投影在位；出站未完成/未注入）
	DeliverRetired  = "retired"  // Superseded before delivery, including a retry.
	DeliverSent     = "sent"     // 真实出站成功（Outbound 注入且返回 nil）
	DeliverFailed   = "failed"   // 真实出站失败（Outbound 返回错误/出站队列满/停机前未起跑）
)

// 送达来源词汇（主/旁维度留痕：同一 sink 双路收编的判别锚）。
const (
	OriginRoute = "route" // route 主路绑定（如 ApprovalNeeded → notification/*）
	OriginCC    = "cc"    // cc 旁路绑定（如 Escalate/HeartbeatLost 的旁路通知）
)

// 出站默认值（DeliveryOptions 零值/越界时的兜底）。
const (
	DefaultOutboundTimeout = 60 * time.Second // 单次出站超时
	DefaultOutboundQueue   = 64               // 出站任务队列容量
	// DefaultOutboundWorkers 出站协程数（issue #286 ③：1→4——exec 桥逐条串行时单条送达
	// 实测 ~2.5 分钟、风暴积压放大；4 并发把单条 P95 拉回秒级。保序需求=显式置 1 回退串行）。
	DefaultOutboundWorkers = 4
	// 失败重试缺省（issue #286 ②：指数退避收敛——failed 不再终局，缺省至多 3 次尝试）。
	DefaultRetryAttempts = 3                // 单条送达总尝试次数上限（含首次）
	DefaultRetryBackoff  = 2 * time.Second  // 首次重试前等待（×2 指数增长）
	DefaultRetryMaxWait  = 30 * time.Second // 单次退避等待封顶
)

// DeliveryRecord 一条送达投影（notification 族绑定→送达域的受理留痕；观测面非账本）。
// v0.17 出站结果就地写入同一投影（Status 翻转 + Attempts/CompletedAt/Error 留痕）。
type DeliveryRecord struct {
	// ApprovalSummary is populated only on the outgoing copy. Never persist
	// prompts, run objects or incident payloads in the delivery ledger.
	ApprovalSummary *ApprovalReview `json:"-"`

	Delivery      int64     // 送达序号（本 sink 进程内单调递增，1 起）
	Channel       string    // 通道投影（notification/<通道> 的通道段；*=全部已绑通道）
	Origin        string    // 送达来源（OriginRoute/OriginCC——主路/旁路留痕）
	Status        string    // 送达状态（accepted→sent/failed；未注入出站恒 accepted）
	TriggerSeq    int64     // 来源触发留痕 seq（可回指 GET /v1/triggers records）
	EventID       string    // 与发布方回执同源（apply 响应 event.id / event_log.event_id）
	Type          string    // 事件类型
	DedupKey      string    // 与发布方回执同源
	Level         string    // 事件等级（fatal 必接 Notification 规则的机械观察点）
	Route         string    // 命中行 route 原文
	Owner         string    // owner 解析值
	Assignee      string    // 绑定用户（req-approval-bind-user-feishu：审批/通知落到本人；空=未绑定，发送面显式失败不猜）
	AssigneeBasis string    // 绑定依据（proposal-proposer|task-owner|role-holder|explicit；空=未绑定）
	Target        string    // 执行面锚点投影（=ExecutorBinding.Target）
	At            time.Time // 送达受理时刻（收到留痕同刻）
	Attempts      int       // 出站尝试次数（0=未尝试；issue #286 ②：失败重试后>1——逐次退避留账）
	CompletedAt   time.Time // 出站完成时刻（零值=出站未完成）
	Error         string    // 出站失败原因（成功=空）
}

// DeliveryState 查询快照（DeliveryLog.State() 返回值；apiserver
// GET /v1/notifications/deliveries 载荷来源）。
type DeliveryState struct {
	Accepted   int64            // 累计受理（含已被环挤出的）
	Sent       int64            // 累计出站成功（v0.17）
	Failed     int64            // 累计出站失败（v0.17）
	Dropped    int64            // 环溢出丢弃计数（可观测）
	Gated      int64            // 累计阶段门禁拦截阻（v0.35 KI-001——非相位终态事实不进通知面；新载荷键=代际判别器）
	Filtered   int64            // 累计等级过滤（v0.35 minLevel——低于声明的下限不进通知面；新载荷键=代际判别器）
	Deduped    int64            // 累计去重聚合（v0.35 dedup.window——窗口内同 dedupKey 至多一封，其余计此可查询；新载荷键=代际判别器）
	Deliveries []DeliveryRecord // 环内送达投影（旧→新）
}

// Outbound 真实出站执行器（v0.17 注入点；cored-bridge.md §2.3 进程内自动投递的
// 执行面）。解耦：workflow 包不感知通道内部（im/email/webhook、重试、降级）——实现由
// 装配层注入（exec 桥/未来进程内驱动）；Send 在出站协程内同步调用（可阻塞，受
// OutboundTimeout 约束），返回 nil=成功（status→sent），错误=失败（status→failed，
// 错误文本进投影 Error）。实现不得回调 sink 自身（无递归投影）。
type Outbound interface {
	Send(ctx context.Context, rec DeliveryRecord) error
}

// DeliverySink notification 送达面的送达投影落点（引擎主体第四段 v0.16）。
// 解耦：hub 只把「执行面=notification ∧ 已接线」的绑定推进给 sink，不感知通道内部
// （真实投递/重试/降级——v0.17 起真实出站经 Outbound 注入 sink，hub 仍零感知）；
// 扩展性：真实通道落地换实现不动 hub。实现须**非阻塞**（hub 在订阅路径上锁内同步调用）
// 且**不得回调 hub**（进程内投影面）；origin 区分主/旁路。
type DeliverySink interface {
	Deliver(rec TriggerRecord, b ExecutorBinding, origin string)
}

// DeliveryOptions 送达投影环可调项（零值可用=无出站、无门，v0.16 语义）。
type DeliveryOptions struct {
	ApprovalSummary func(TriggerRecord) *ApprovalReview
	// RingSize 送达环容量（缺省 256）：溢出丢最旧、dropped 计数可见。
	RingSize int
	// Outbound 真实出站执行器（nil=不注入，恒 accepted；注入后受理即异步出站）。
	Outbound Outbound
	// StillPending is checked outside the delivery lock, before every attempt.
	StillPending func(DeliveryRecord) bool
	// OutboundTimeout 单次出站超时（<=0 → DefaultOutboundTimeout）。
	OutboundTimeout time.Duration
	// OutboundQueue 出站任务队列容量（<=0 → DefaultOutboundQueue；满=立即判 failed
	// 不阻塞受理路径，错误=出站队列满）。
	OutboundQueue int
	// OutboundWorkers 出站协程数（<=0 → DefaultOutboundWorkers；1=串行保序）。
	OutboundWorkers int
	// PhaseGate 通知阶段门（v0.35 KI-001——nil=不过门=既有行为面零翻转；装配层经
	// NotifyPhaseGate 接线运行时判定器）。false=非相位终态事实不进通知面：零受理零投影，
	// gated 计数可见；事件本体照常留痕/归档/推进 run（门只作用于用户通知面）。
	PhaseGate NotifyGate
	// MinLevel 事件等级下限（v0.35 minLevel 落地——""=不过滤；低于下限零受理零投影，
	// filtered 计数可见。声明面=Notification on.levels/severity 过滤，notification.md §3）。
	MinLevel string
	// DedupWindow 同 dedupKey 聚合窗口（v0.35 dedup.window 落地——窗口内同 dedupKey 至多
	// 一封，其余 deduped 计数可见不投影；<=0=不去重。声明面缺省 10m，notification.md §3
	// 「同因聚合防轰炸」；空 dedupKey 永不聚合（与总线无键=永不聚合同口径）。
	// 判别器：同 dedupKey 窗口内 N 次注入 → 实发 1、deduped=N-1（KI-001 §6）。
	DedupWindow time.Duration
	// Store 运行态投影存储挂接（R-ENG §1 可选能力——nil=纯内存既有行为面零翻转）。挂接后
	// 写穿透（受理/出站起跑/出站终态翻转同步 upsert——送达是可演化投影，恢复取最新形态）
	// + 启动恢复（New 时装载历史行续接 seq/accepted 与环内最近投影；门链计数/gate 窗口键
	// 面不恢复=重启重置——窗口语义可接受偏差）。读面零变化。
	Store runtimestore.Store
	// ResolveAssignee 通知寻址（req-approval-bind-user-feishu；nil=不绑定=既有行为面零
	// 翻转）：事件 involved → 绑定用户 + 依据。返回空用户=未绑定（出站信封不带人锚，
	// 发送面显式失败不猜默认人）。纯只读判定，在受理锁外调用。
	ResolveAssignee func(rec TriggerRecord) (user, basis string)
	// ResolveAssignees returns the recipients of a single event. Each recipient has an independent delivery record.
	ResolveAssignees func(rec TriggerRecord) []DeliveryAssignee
	// AssigneeChannel 通配绑定落人后的通道投影真值（issue #286 ①：notification/* 落到
	// 具体用户时通道不再是诚实但不可路由的 "*"，而投影为装配声明的真值——cored 装配
	// approvalChannel="im/feishu"；空=不投影=既有行为面零翻转。未绑定/具体通道绑定
	// 保留原形态——"*" 仍是「未绑定」的诚实形态）。
	AssigneeChannel string
	// RetryAttempts 单条送达总尝试次数上限（issue #286 ②：failed 指数退避重试收敛；
	// 含首次，<=0 → DefaultRetryAttempts=3。1=不重试——显式回退 v0.17 一次尝试口径）。
	RetryAttempts int
	// RetryBackoff 首次重试前等待（×2 指数增长，<=0 → DefaultRetryBackoff=2s）。
	RetryBackoff time.Duration
	// RetryMaxWait 单次退避等待封顶（<=0 → DefaultRetryMaxWait=30s——风暴下退避不发散）。
	RetryMaxWait time.Duration
}

// DeliveryAssignee is a notification recipient and the reason they were selected.
type DeliveryAssignee struct {
	User  string
	Basis string
}

// DeliveryLog 送达投影的进程内落点（DeliverySink 缺省实现；并发安全；与 RunLog 同构）。
// v0.17：Outbound 注入后受理即入队异步出站，完成就地把该投影 Status 翻转为 sent/failed
// 并进计数。停机语义（Close）：在途出站等其完成（受超时约束），未起跑任务**留 accepted
// 不重放**（本投影是观测面非账本，重启不重放——与草稿恢复/账本重放面分野）。
type DeliveryLog struct {
	opts DeliveryOptions

	mu       sync.Mutex
	seq      int64
	ring     []DeliveryRecord
	accepted int64
	sent     int64
	failed   int64
	dropped  int64
	gated    int64                // 阶段门禁拦截阻计数（v0.35）
	filtered int64                // 等级过滤计数（v0.35）
	deduped  int64                // 去重聚合计数（v0.35）
	lastDup  map[string]time.Time // dedupKey → 窗口内最近放行受理时刻（DedupWindow>0 时维护）

	outCtx   context.Context     // 出站协程生存期（Close 取消；per-Send 超时独立派生不受其影响）
	cancelFn context.CancelFunc  // outCtx 配对 cancel（Close 触发——协程退出闸）
	outCh    chan DeliveryRecord // 出站任务队列（投影副本；关停后入队无协程消费=留 accepted）
	outWG    sync.WaitGroup
	closeOne sync.Once
}

// NewDeliveryLog 构建送达投影落点（Outbound=nil 时零 goroutine，v0.16 语义不变）。
// 挂有 Store 时先做启动恢复（R-ENG §1——装载历史行填环内最近 RingSize 条、seq/accepted
// 续接为行数口径；sent/failed 计数从恢复行形态重推——诚实口径只认装载窗内行）。
func NewDeliveryLog(opts *DeliveryOptions) *DeliveryLog {
	d := &DeliveryLog{}
	if opts != nil {
		d.opts = *opts
	}
	if d.opts.RingSize <= 0 {
		d.opts.RingSize = 256
	}
	if d.opts.DedupWindow > 0 {
		d.lastDup = map[string]time.Time{}
	}
	if d.opts.Store != nil {
		rows := loadDeliveryRows(d.opts.Store)
		if len(rows) > 0 {
			recs := make([]DeliveryRecord, len(rows))
			maxSeq := int64(0)
			for i, row := range rows {
				recs[i] = deliveryFromRow(row)
				if row.Delivery > maxSeq {
					maxSeq = row.Delivery
				}
				switch recs[i].Status {
				case DeliverRetired:
					d.filtered++
				case DeliverSent:
					d.sent++
				case DeliverFailed:
					d.failed++
				}
			}
			d.seq = maxSeq
			d.accepted = int64(len(rows))
			if excess := len(recs) - d.opts.RingSize; excess > 0 {
				recs = recs[excess:]
			}
			d.ring = recs
		}
	}
	if d.opts.Outbound != nil {
		if d.opts.OutboundTimeout <= 0 {
			d.opts.OutboundTimeout = DefaultOutboundTimeout
		}
		if d.opts.OutboundQueue <= 0 {
			d.opts.OutboundQueue = DefaultOutboundQueue
		}
		if d.opts.OutboundWorkers <= 0 {
			d.opts.OutboundWorkers = DefaultOutboundWorkers
		}
		// 重试缺省（issue #286 ②：<=0 → 缺省；显式 1=一次尝试不重试——v0.17 口径回退闸）。
		if d.opts.RetryAttempts <= 0 {
			d.opts.RetryAttempts = DefaultRetryAttempts
		}
		if d.opts.RetryBackoff <= 0 {
			d.opts.RetryBackoff = DefaultRetryBackoff
		}
		if d.opts.RetryMaxWait <= 0 {
			d.opts.RetryMaxWait = DefaultRetryMaxWait
		}
		d.outCtx, d.cancelFn = context.WithCancel(context.Background())
		d.outCh = make(chan DeliveryRecord, d.opts.OutboundQueue)
		for i := 0; i < d.opts.OutboundWorkers; i++ {
			d.outWG.Add(1)
			go d.outboundLoop()
		}
	}
	return d
}

// Deliver 记一条送达投影（环满丢最旧，dropped 计数可见）。
// 通道投影取绑定锚点（notification/* → *，全部已绑通道；具体通道名原样）。
// 已注入出站时受理即入队（非阻塞：hub 在订阅路径上锁内同步调用本方法）；队列满=立即判
// failed（错误=出站队列满），受理路径永不阻塞。hub 锁内调用本方法：只取 d.mu、无出站
// 同步等待——出站全部异步。
//
// 通知门链（v0.35 KI-001，顺序=声明面过滤语义从订阅面到聚合面）：
//  1. minLevel 等级过滤（on.levels 声明面）——低于下限零受理零投影，filtered 计数可见；
//  2. PhaseGate 阶段门——非相位终态事实零受理零投影，gated 计数可见；
//  3. dedup.window 聚合——窗口内同 dedupKey 至多一封，其余 deduped 计数可见不投影。
//
// 三闸都只作用于用户通知面：事件本体照常留痕/归档/推进 run（触发主干零旁路）；
// 同一事件 route+cc 双路同窗聚合为一封（同因同窗至多一封口径——key=dedupKey）。
func (d *DeliveryLog) Deliver(rec TriggerRecord, b ExecutorBinding, origin string) {
	// Resolve before taking the delivery lock. Some installations read users from the document store.
	var assignees []DeliveryAssignee
	if d.opts.ResolveAssignees != nil {
		assignees = d.opts.ResolveAssignees(rec)
	} else if d.opts.ResolveAssignee != nil {
		user, basis := d.opts.ResolveAssignee(rec)
		assignees = []DeliveryAssignee{{User: user, Basis: basis}}
	}
	if len(assignees) == 0 {
		assignees = []DeliveryAssignee{{}}
	}
	d.mu.Lock()
	// 闸一：等级下限。
	if !LevelAtLeast(rec.Level, d.opts.MinLevel) {
		d.filtered++
		d.mu.Unlock()
		return
	}
	// 闸二：阶段门（nil=不过门=既有行为面零翻转）。
	if d.opts.PhaseGate != nil && !d.opts.PhaseGate(rec) {
		d.gated++
		d.mu.Unlock()
		return
	}
	// 闸三：dedup 窗口（DedupWindow<=0=不去重；空 dedupKey=永不聚合）。
	if d.opts.DedupWindow > 0 && rec.DedupKey != "" {
		now := time.Now()
		if last, ok := d.lastDup[rec.DedupKey]; ok && now.Sub(last) < d.opts.DedupWindow {
			d.deduped++
			d.mu.Unlock()
			return
		}
		d.lastDup[rec.DedupKey] = now
	}
	projections := make([]DeliveryRecord, 0, len(assignees))
	for _, assignee := range assignees {
		projections = append(projections, d.acceptDeliveryLocked(rec, b, origin, assignee))
	}
	d.mu.Unlock()

	if d.opts.Outbound != nil {
		var summary *ApprovalReview
		if rec.Type == SignalSuspend && d.opts.ApprovalSummary != nil {
			summary = d.opts.ApprovalSummary(rec)
		}
		for _, proj := range projections {
			proj.ApprovalSummary = summary
			select {
			case d.outCh <- proj:
			default:
				d.finish(proj.Delivery, fmt.Errorf("出站队列满（容量=%d，受理路径不阻塞）", d.opts.OutboundQueue))
			}
		}
	}
}

func (d *DeliveryLog) acceptDeliveryLocked(rec TriggerRecord, b ExecutorBinding, origin string, assignee DeliveryAssignee) DeliveryRecord {
	d.seq++
	d.accepted++
	if excess := len(d.ring) + 1 - d.opts.RingSize; excess > 0 {
		d.ring = d.ring[excess:]
		d.dropped += int64(excess)
	}
	user, basis := strings.TrimSpace(assignee.User), strings.TrimSpace(assignee.Basis)
	if user == "" {
		basis = ""
	} else if basis == "" {
		basis = "explicit"
	}
	proj := DeliveryRecord{
		Delivery: d.seq, Origin: origin, Status: DeliverAccepted,
		TriggerSeq: rec.Seq, EventID: rec.EventID, Type: rec.Type, DedupKey: rec.DedupKey,
		Level: rec.Level, Route: rec.Route, Owner: rec.Owner, At: rec.ReceivedAt,
		Assignee: user, AssigneeBasis: basis,
	}
	// 通道投影真值（issue #286 ①）：通配绑定（notification/* 形态；Wildcard 既有形态 "*"）
	// 落到具体用户 → 投影装配声明的真通道（im/feishu 可路由）；未绑定/具体通道绑定保留
	// 原形态（"*"=未绑定的诚实形态）。
	proj.Channel = b.Target
	if user != "" && d.opts.AssigneeChannel != "" &&
		(proj.Channel == Wildcard || strings.HasSuffix(proj.Channel, "/*")) {
		proj.Channel = d.opts.AssigneeChannel
	}
	d.ring = append(d.ring, proj)
	// 写穿透（R-ENG §1）：受理形态同步 upsert（出站终态翻转随后续 attempt/finish 入库）。
	if d.opts.Store != nil {
		persistAppend("送达受理", d.opts.Store.AppendDelivery(deliveryToRow(proj)))
	}
	return proj
}

// outboundLoop 出站协程：逐条消费队列；Close 取消生存期后退出（队列残留任务留 accepted）。
func (d *DeliveryLog) outboundLoop() {
	defer d.outWG.Done()
	for {
		select {
		case <-d.outCtx.Done():
			return
		case proj := <-d.outCh:
			d.dispatch(proj)
		}
	}
}

// dispatch 执行真实出站（per-Send 超时独立派生：Close 不打断在途——在途等完成）。
// 重试收敛（issue #286 ②）：失败按指数退避重试（backoff×2^(n-1) 封顶 RetryMaxWait），
// 至多 RetryAttempts 次尝试；逐次留账（Attempts 进位 + Error 记最近失败原因），终态只在
// 成功或尝试耗尽时翻转。退避等待可被 Close 取消（取消=留账 failed 不再重试——停机不空运行）。
// panic 兜底=判 failed（注入实现缺陷不拖垮 sink）。
func (d *DeliveryLog) dispatch(proj DeliveryRecord) {
	defer func() {
		if r := recover(); r != nil {
			d.finish(proj.Delivery, fmt.Errorf("出站实现 panic: %v", r))
		}
	}()
	for i := 1; ; i++ {
		if proj.Type == schemelib.EventTypeApprovalNeeded && d.opts.StillPending != nil && !d.opts.StillPending(proj) {
			d.complete(proj.Delivery, DeliverRetired, "")
			return
		}
		d.attempt(proj.Delivery)
		ctx, cancel := context.WithTimeout(context.Background(), d.opts.OutboundTimeout)
		err := d.opts.Outbound.Send(ctx, proj)
		cancel()
		if err == nil {
			d.finish(proj.Delivery, nil) // 终态=sent（重试收敛成功）
			return
		}
		if i >= d.opts.RetryAttempts {
			d.finish(proj.Delivery, err) // 尝试耗尽=终态 failed（Error=最近失败原因）
			return
		}
		d.noteError(proj.Delivery, err) // 逐次留账：Error=最近失败原因，Status 仍 accepted（未终局）
		wait := d.opts.RetryBackoff
		for j := 1; j < i; j++ {
			wait *= 2 // 指数退避：2s→4s→8s…
		}
		if d.opts.RetryMaxWait > 0 && wait > d.opts.RetryMaxWait {
			wait = d.opts.RetryMaxWait
		}
		select {
		case <-d.outCtx.Done(): // Close 取消退避（issue #286 ②：Close 取消退避）——留账 failed 不再重试
			d.finish(proj.Delivery, fmt.Errorf("停机取消重试（上次失败: %v）", err))
			return
		case <-time.After(wait):
		}
	}
}

// attempt 出站起跑进位（attempts=真实尝试次数；投影已被环挤出=无处可记，只留结果计数；
// 写穿透——起跑形态同步 upsert，R-ENG §1）。
func (d *DeliveryLog) attempt(seq int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := len(d.ring) - 1; i >= 0; i-- {
		if d.ring[i].Delivery == seq {
			d.ring[i].Attempts++
			if d.opts.Store != nil {
				persistAppend("送达起跑", d.opts.Store.AppendDelivery(deliveryToRow(d.ring[i])))
			}
			return
		}
	}
}

// noteError 重试间留账（issue #286 ②：逐次留账 Error=最近失败原因；Status 不翻转——
// 终态由 finish 落。写穿透：中间形态同步 upsert，R-ENG §1）。
func (d *DeliveryLog) noteError(seq int64, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := len(d.ring) - 1; i >= 0; i-- {
		if d.ring[i].Delivery == seq {
			d.ring[i].Error = err.Error()
			if d.opts.Store != nil {
				persistAppend("送达重试留账", d.opts.Store.AppendDelivery(deliveryToRow(d.ring[i])))
			}
			return
		}
	}
}

// finish 出站结果落投影（就地把同序号投影 Status 翻转 + CompletedAt/Error；attempts 已在
// dispatch 起跑时进位；投影已被环挤出=只进计数——诚实投影：环是观测窗非账本）。
func (d *DeliveryLog) finish(seq int64, err error) {
	status, text := DeliverSent, ""
	if err != nil {
		status, text = DeliverFailed, err.Error()
	}
	d.complete(seq, status, text)
}

func (d *DeliveryLog) complete(seq int64, status, text string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := len(d.ring) - 1; i >= 0; i-- {
		if d.ring[i].Delivery == seq {
			d.ring[i].Status = status
			d.ring[i].CompletedAt = time.Now()
			// Error 只在失败时写入（issue #286 ②：重试收敛成功的送达保留最后一次失败
			// 留账——「试了 3 次才成」可查；成功不留账形态不清空既有 Error）。
			if text != "" {
				d.ring[i].Error = text
			}
			// 写穿透（R-ENG §1）：出站终态形态同步 upsert（可演化投影——恢复取终态）。
			if d.opts.Store != nil {
				persistAppend("送达终态", d.opts.Store.AppendDelivery(deliveryToRow(d.ring[i])))
			}
			break
		}
	}
	if status == DeliverRetired {
		d.filtered++
	} else if status == DeliverSent {
		d.sent++
	} else {
		d.failed++
	}
}

// State 查询快照（拷贝返回，调用方可安全持有；deliveries 旧→新）。
func (d *DeliveryLog) State() DeliveryState {
	d.mu.Lock()
	defer d.mu.Unlock()
	dl := make([]DeliveryRecord, len(d.ring))
	copy(dl, d.ring)
	return DeliveryState{Accepted: d.accepted, Sent: d.sent, Failed: d.failed,
		Dropped: d.dropped, Gated: d.gated, Filtered: d.filtered, Deduped: d.deduped,
		Deliveries: dl}
}

// Close 停机（幂等）：取消出站协程生存期并等在途任务完成（受 per-Send 超时约束——
// per-Send 超时独立派生自 Background，cancel 不打断在途）。队列内未起跑任务留 accepted
// （见类型注释停机语义）。未注入出站=no-op。
func (d *DeliveryLog) Close() {
	d.closeOne.Do(func() {
		if d.opts.Outbound == nil {
			return
		}
		d.cancelFn()
		d.outWG.Wait()
	})
}

// 编译期断言：DeliveryLog 满足 DeliverySink。
var _ DeliverySink = (*DeliveryLog)(nil)
