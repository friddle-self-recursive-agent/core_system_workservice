// Package eventbus 事件队列：dedupKey 时间窗聚合、按类型订阅分发、死信可见。
// 设计依据：core_system/concepts/event.md——事件只触发不修改、可丢可重可乱序（P3 level-triggered）；
// v1 进程内最小实现（内存队列），dsh 侧持久队列/滚动归档随 connector 接入演进。
package eventbus

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventscope"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Event 事件（短生命周期数据，非文档对象；event.md §3 结构的进程内投影）。
type Event struct {
	Ref      string `json:"ref,omitempty"`
	Action   string `json:"action,omitempty"`
	Revision string `json:"revision,omitempty"`
	DocType  string `json:"docType,omitempty"` // Declared by the committed document, never by the request envelope.
	// DocStatus is the committed document status (active|reference|disabled).
	// Reference/disabled documents keep their event, index and version but do
	// not create or enqueue a system ChangePlan.
	DocStatus string `json:"docStatus,omitempty"`
	DocScope  string `json:"docScope,omitempty"`
	// DocEnvironments is the committed environment association metadata
	// (sidecar overrides frontmatter), kept on the event for deterministic
	// environment synchronization and reference matching.
	DocEnvironments []string `json:"docEnvironments,omitempty"`
	ChangePlan      string   `json:"changePlan,omitempty"`
	// DeferPlan marks a member of an explicit batch: the event still updates
	// indexes, but the lifecycle planner groups the batch into one plan.
	DeferPlan bool `json:"-"`

	ID       string
	Type     string
	Source   string
	Involved string // involvedRef：路由按 类型+involved/owner+scope（v0.11 A47，无 selector）
	At       time.Time
	DedupKey string
	Level    string // debug/info/warn/error/fatal（A42，rule 1b 强制）
	Scope    string // metadata.scope 四层词（BUG-010，event.md 规则 19——总线侧强制回填，空=按 involved 派生兜底）
	Run      int64  // 审批信号目标 run 序号（可选：0=按锚最新挂起 run；>0=定向 run——console 批闸行携带）
	Decision string // 判断词（可选——2026-11-28 workflow 分叉裁决「跳过这一步可以在workflow做分叉」：完成回执携带的分叉边词——resume 时查表 (phase, decision) 命中即沿判断边走，未命中=纯续行机械 advance 兜底；词须在该 workflow 迁移表声明）
	// #217 结构化改动账（可选——session_writeback 回整升列的传输载体：会话完成回执
	// filesTouched[]/verdict/lessons[] 三词随 ServiceSessionCompleted 携带，装配层桥转交
	// 回写触发点入库。零校验透传（内容面信任=执行会话输出投影；读侧诚实投影不编造）。
	FilesTouched []string
	Verdict      string   // done|blocked（空=未声明）
	Lessons      []string // 仓级教训（build 前先 go mod tidy 等——repo 键聚合去重上限 10）
	// #276 人工介入点留痕：主体（谁批/谁答）、正文/理由（批了什么/答了什么）、代批委托方（代批）。
	Actor       string
	Note        string
	DelegatedBy string
	// #331 service 会话完成回执 transcript 引用/正文（ServiceSessionCompleted 携带：真实
	// session-* 锚 + 侧车/会话存储路径或内联正文；空=零翻转，cored 按既有侧车路径兜底）。
	SessionID      string
	TranscriptPath string
	Transcript     string
}

// Options 总线可调项（零值可用；测试注入小窗口/假 ops store）。
type Options struct {
	// DedupWindow 同 DedupKey 聚合窗口（缺省 5s；event.md rule 1 防风暴。
	// 正式数值随 Scheme.dispatch/Workflow 冷却期接入校准）。
	DedupWindow time.Duration
	// TypeDedupWindows 按事件类型覆盖 DedupWindow（缺省=空，全类型走 DedupWindow）。
	// 点火类事件（LoopRequested 自循环启动）同源窗口需长于通用窗口防点火风暴——
	// 类型命中且 >0 即用本值，其余回退 DedupWindow；零值行为面零翻转。
	TypeDedupWindows map[string]time.Duration
	// SubscriberBuffer 单订阅方频道缓冲（缺省 16；满=慢消费者，事件转死信——可丢语义）。
	SubscriberBuffer int
	// DeadLetterCap 死信环形容量（缺省 128；event.md rule 4 死信必须可见）。
	DeadLetterCap int
	// Ops ops DB 归档钩子（event_log）。nil=跳过。debug 级不入库（event.md rule 1b）。
	Ops opslog.Store
}

// Bus 事件总线（Core 内）。Publish/Subscribe 并发安全。
// SystemRef points to the immutable apply receipt in the event archive.
func SystemRef(source, scope, id, involved string) string {
	if source == "apply" {
		return "DocApply/" + scope + "/" + id
	}
	return involved
}
func (b *Bus) OnSystemChannel(fn func(Event) string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onChange = fn
}

type Bus struct {
	onChange func(Event) string
	opts     Options

	mu           sync.Mutex
	lastDup      map[string]dupStamp // DedupKey → 最近发布时刻 + 该键生效窗口（逐键记窗，覆盖窗口不被全局 prune 误删）
	subs         []*subscription
	dead         []Event
	dedupDropped int64       // 窗口内同 DedupKey 被聚合丢弃的累计数（issue #230——丢事件必须可见）
	dedupRecent  []DedupDrop // 最近被聚合丢弃的事件锚（环形，防长进程无界增长）
}

// DedupDrop 一条被窗口去重吞掉的事件留痕（issue #230——「点了火没反应」时至少能看见
// 哪条事件因同 DedupKey 被聚合；）。
type DedupDrop struct {
	Type     string    `json:"type"`
	Source   string    `json:"source"`
	Involved string    `json:"involved"`
	DedupKey string    `json:"dedupKey"`
	At       time.Time `json:"at"`
}

// dedupRecentCap 最近丢弃留痕容量（观测面，不是账本；event_log 仍只记真正发布的事件）。
const dedupRecentCap = 32

// dupStamp 一次放行的去重锚：窗口随该键锁定（配置覆盖窗口长于全局时，prune 不得按全局窗提前删键）。
type dupStamp struct {
	at     time.Time
	window time.Duration
}

type subscription struct {
	typ string // "" = 全类型
	ch  chan Event
}

// NewBus 构建总线。
func NewBus(opts *Options) *Bus {
	b := &Bus{lastDup: map[string]dupStamp{}}
	if opts != nil {
		b.opts = *opts
	}
	if b.opts.DedupWindow <= 0 {
		b.opts.DedupWindow = 5 * time.Second
	}
	if len(b.opts.TypeDedupWindows) > 0 {
		m := make(map[string]time.Duration, len(b.opts.TypeDedupWindows))
		for typ, window := range b.opts.TypeDedupWindows {
			if window > 0 {
				m[typ] = window
			}
		}
		b.opts.TypeDedupWindows = m
	}
	if b.opts.SubscriberBuffer <= 0 {
		b.opts.SubscriberBuffer = 16
	}
	if b.opts.DeadLetterCap <= 0 {
		b.opts.DeadLetterCap = 128
	}
	return b
}

// Subscribe 订阅事件流（typ 为空订阅全类型）。返回只读频道与退订函数（退订幂等，频道关闭）。
func (b *Bus) Subscribe(typ string) (<-chan Event, func()) {
	sub := &subscription{typ: typ, ch: make(chan Event, b.opts.SubscriberBuffer)}
	b.mu.Lock()
	b.subs = append(b.subs, sub)
	b.mu.Unlock()
	cancel := func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		for i, s := range b.subs {
			if s == sub {
				b.subs = append(b.subs[:i], b.subs[i+1:]...)
				close(sub.ch)
				return
			}
		}
	}
	return sub.ch, cancel
}

// dedupWindowFor 事件类型生效的去重窗口（类型覆盖优先；未覆盖/非正=全局 DedupWindow）。
func (b *Bus) dedupWindowFor(typ string) time.Duration {
	if window, ok := b.opts.TypeDedupWindows[typ]; ok && window > 0 {
		return window
	}
	return b.opts.DedupWindow
}

// ErrRejected 事件被总线拒绝（缺关键字段；区别于可丢语义的聚合/死信）。
var ErrRejected = errors.New("eventbus: 事件缺 type")

// Publish 发布事件：窗口内同 DedupKey 聚合（返回 nil，不投递不归档）；命中订阅方投递；
// 无订阅方或频道满 → 死信（event.md rule 4）。返回 err 仅代表事件本身不可发布。
// e 传指针：缺省字段（ID/At/Level/DedupKey）就地归一化，调用方持有回执即可复读真实 ID。
func (b *Bus) Publish(e *Event) error {
	if e.Type == "" {
		return fmt.Errorf("%w: %+v", ErrRejected, e)
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	if e.Level == "" {
		e.Level = "info"
	}
	if e.ID == "" {
		e.ID = fmt.Sprintf("evt-%s-%d", e.Type, e.At.UnixNano())
	}
	if e.DedupKey == "" {
		e.DedupKey = e.ID // 无显式 dedup 键=永不聚合
	}
	if e.Scope == "" {
		// metadata.scope 强制回填（BUG-010，event.md 规则 19①）：显式声明优先，缺席按
		// involvedRef 所属 scope 派生（服务侧回填，禁止无 scope 的野事件）；派生不出合法
		// 四层词（畸形 involved/空 involved）=兜底 global——保守形态不炸旧发布链。
		e.Scope = eventscope.FromInvolved(e.Involved)
	}

	b.mu.Lock()
	now := time.Now() // 窗口以墙钟计；e.At 只是事件时间戳（重放事件不重置其窗口判定）
	if last, ok := b.lastDup[e.DedupKey]; ok && now.Sub(last.at) < last.window {
		// issue #230：窗口内同因聚合是正常防风暴，但「被吞」本身必须可见——记累计数
		// + 最近事件锚（/v1/triggers 的 dedupDropped/dedupDrops 投影）。不写 event_log：
		// 归档=真正发布事件，聚合丢弃只在观测面显式留痕，避免把未投递事件谎称成事实。
		b.dedupDropped++
		b.dedupRecent = append(b.dedupRecent, DedupDrop{
			Type: e.Type, Source: e.Source, Involved: e.Involved, DedupKey: e.DedupKey, At: e.At,
		})
		if excess := len(b.dedupRecent) - dedupRecentCap; excess > 0 {
			b.dedupRecent = b.dedupRecent[excess:]
		}
		b.mu.Unlock()
		return nil // 窗口内同因事件合并（不投递不归档；防风暴）
	}
	var onChange func(Event) string
	if e.Type == schemelib.EventTypeSystemChannel {
		if e.Source == "apply" && e.Note == "" {
			e.Note = e.Action
		}
		e.Ref = SystemRef(e.Source, e.Scope, e.ID, e.Involved)
		if (e.Source == "apply" || e.Source == "system" && e.Action != "") && e.ChangePlan == "" {
			onChange = b.onChange
		}
	}
	b.lastDup[e.DedupKey] = dupStamp{at: now, window: b.dedupWindowFor(e.Type)}
	b.pruneDupLocked(now)

	routed := make([]*subscription, 0, len(b.subs))
	for _, s := range b.subs {
		if s.typ == "" || s.typ == e.Type {
			routed = append(routed, s)
		}
	}
	slow := 0
	if len(routed) == 0 {
		b.pushDeadLocked(*e)
	}
	// 投递与退订同锁互斥：退订关频道在锁内进行，投递（非阻塞 select）也在锁内——
	// 排除「路由快照已含订阅方、退订抢先关频道」的 send-on-closed 竞态。
	// 非阻塞投递锁内驻留有界（满即转死信，不等待消费者）。
	for _, s := range routed {
		select {
		case s.ch <- *e:
		default: // 慢消费者：转死信（可丢语义，event.md §1）
			slow++
		}
	}
	for range slow {
		b.pushDeadLocked(*e)
	}
	b.mu.Unlock()

	if b.opts.Ops != nil && e.Level != "debug" { // rule 1b：debug 只进内存队列
		routedTo := ""
		if len(routed) == 0 {
			routedTo = "dead-letter"
		} else {
			routedTo = fmt.Sprintf("%d subscriber(s)", len(routed))
		}
		_ = b.opts.Ops.AppendEvent(opslog.EventLog{
			Ts: e.At, EventID: e.ID, Type: e.Type, Source: e.Source,
			Involved: e.Involved, DedupKey: e.DedupKey, Severity: e.Level, RoutedTo: routedTo,
			Scope: e.Scope, Run: e.Run, // run 锚随行（issue #168——批闸事件定向 run 一等锚可审计）
			Note: e.Note, // 载荷注记随行（issue #324——openai CLI 登录 URL 透出等，console 事件流同源展示）
		})
	}
	if onChange != nil {
		e.ChangePlan = onChange(*e)
	}
	return nil
}

// DedupStats 窗口去重丢弃统计（累计数+最近锚拷贝；观测面，调用方可安全持有）。
func (b *Bus) DedupStats() (int64, []DedupDrop) {
	b.mu.Lock()
	defer b.mu.Unlock()
	drops := make([]DedupDrop, len(b.dedupRecent))
	copy(drops, b.dedupRecent)
	return b.dedupDropped, drops
}

// DeadLetters 路由不到/投递失败的事件（观测面健康指标；最多保留 DeadLetterCap 条新到事件）。
func (b *Bus) DeadLetters() []Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Event, len(b.dead))
	copy(out, b.dead)
	return out
}

func (b *Bus) pushDeadLocked(e Event) {
	b.dead = append(b.dead, e)
	if excess := len(b.dead) - b.opts.DeadLetterCap; excess > 0 {
		b.dead = b.dead[excess:] // 丢旧保新：死信是健康信号不是账本（账本在 event_log 归档）
	}
}

// pruneDupLocked 清理窗口外的去重键（防长进程 map 膨胀；逐键按锁定窗口判定——
// 类型覆盖窗口长于全局时不被提前清理）。
func (b *Bus) pruneDupLocked(now time.Time) {
	for k, s := range b.lastDup {
		if now.Sub(s.at) >= s.window {
			delete(b.lastDup, k)
		}
	}
}
