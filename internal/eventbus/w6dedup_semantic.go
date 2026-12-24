// w6dedup_semantic.go —— issue #88 Escalate 风暴的语义去重内核（新文件，零改 eventbus.go）。
//
// 背景：巡检发出的 Escalate dedupKey 形如 inspection-hang-run253-1795901259（run 号
// + unix 秒），每次都是新键，总线 5s/10m 窗口永不命中 → 同因告警逐轮新增归档行。
// 本文件把「原因」与「时间」拆开：
//   - 语义稳定键 escalate:<type>:<involved>:<reason>——同因在窗口内只放行一次；
//   - 时间戳降级为事件附带字段（EventMeta.ReportedAt，不再参与键计算）；
//   - 同因重复不新增行、不派发，只在聚合账上 Deduped 递增（可见可查）。
//
// 零改既有主干：SemanticBus 是 *Bus 之上的可选包装层，只有显式经它发布才生效；
// 未接线的旧调用方行为完全不变。
package eventbus

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const (
	// EscalateType 语义去重面向的事件类型（scheme.yaml eventTypes 注册词）。
	EscalateType = schemelib.EventTypeEscalate
	// StableKeyPrefix 语义键前缀（与巡检稳定键契约一致）。
	StableKeyPrefix = "escalate:"
	// DefaultSemanticWindow 缺省同因窗口（与 cored --notify-dedup-window 缺省 10m 同量级）。
	DefaultSemanticWindow = 10 * time.Minute
	// fallbackReason 无法从原始键抽出原因时的保守占位（仍稳定，不引入时间戳）。
	fallbackReason = "unspecified"
)

// uniqueSeq 空键事件的账内唯一锚（底层总线口径：空 dedupKey=永不聚合）。
var uniqueSeq uint64

// ErrNoBase 语义总线未装底层总线（显式错误，不静默丢事件）。
var ErrNoBase = errors.New("eventbus: 语义总线缺底层总线")

// patrolDedupRe 巡检 dedup 词解析：<原因>[-r(未)n]-<unix秒>（兼容 run253 与 r253）。
// 例：inspection-hang-run253-1795901259 → reason=inspection-hang、ts=1795901259。
var patrolDedupRe = regexp.MustCompile(`^(.+?)(?:-r(?:un)?\d+)?-(\d{9,13})$`)

// ParsePatrolDedup 从巡检原始 dedup 键拆出（原因，时间）。ok=false 表示无时间戳可拆——
// 调用方仍可用原始词做原因，但绝不把时间戳留在语义键里。
func ParsePatrolDedup(raw string) (reason string, at time.Time, ok bool) {
	s := strings.TrimSpace(raw)
	m := patrolDedupRe.FindStringSubmatch(s)
	if len(m) != 3 {
		return s, time.Time{}, false
	}
	sec, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return s, time.Time{}, false
	}
	return m[1], time.Unix(sec, 0).UTC(), true
}

// EscalateStableKey 语义稳定键（时间戳永不入键）。
func EscalateStableKey(typ, involved, reason string) string {
	return StableKeyPrefix + typ + ":" + involved + ":" + reason
}

// StableReasonOf 解析原始 dedup 键得到稳定原因：显式 reason 优先（巡检侧已改稳定键时
// 直接传 service-hang/fanout-hang），否则从带时间戳的旧键前缀抽取；两者皆空=保守占位。
func StableReasonOf(raw, reason string) string {
	if r := strings.TrimSpace(reason); r != "" {
		return r
	}
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, StableKeyPrefix) {
		parts := strings.Split(s, ":")
		if len(parts) >= 4 {
			return strings.Join(parts[3:], ":")
		}
	}
	parsed, _, ok := ParsePatrolDedup(s)
	if ok && parsed != "" {
		return parsed
	}
	if parsed != "" {
		return parsed
	}
	return fallbackReason
}

// CanonicalDedupKey 事件 →（稳定 dedupKey，降级时间戳）。非 Escalate 原样返回，
// 零改其它类型的既有去重口径。已经是 escalate: 前缀的键视为稳定键，不再二次加工。
func CanonicalDedupKey(e *Event, reason string) (string, time.Time) {
	if e == nil || e.Type != EscalateType {
		if e == nil {
			return "", time.Time{}
		}
		return e.DedupKey, time.Time{}
	}
	if strings.HasPrefix(e.DedupKey, StableKeyPrefix) {
		return e.DedupKey, time.Time{}
	}
	_, at, _ := ParsePatrolDedup(e.DedupKey)
	return EscalateStableKey(e.Type, e.Involved, StableReasonOf(e.DedupKey, reason)), at
}

// EventMeta 事件的附带字段（不进语义键）。ReportedAt=原 dedup 键内的时间戳降级落点，
// Reason=稳定原因；EventID=代表行 id（聚合不新增行时仍可回指）。
type EventMeta struct {
	EventID    string
	Reason     string
	ReportedAt time.Time
}

// SemanticAggregate 一个语义键的聚合账（同因计数、首末时刻、代表事件）。
type SemanticAggregate struct {
	Key        string
	Type       string
	Involved   string
	Level      string
	Count      int64 // 同因总到达数（首封 + 被合并数）
	Deduped    int64 // 被合并数（递增不新增行）
	FirstAt    time.Time
	LastAt     time.Time
	ReportedAt time.Time // 最近一次上报自带的时间（降级字段，不参与键）
	LastEvent  Event     // 最近一次代表行（首封投递那一条的归一化副本）
}

// SemanticResult 一次语义发布的结果（Fresh=true=真放行，false=窗口内合并）。
type SemanticResult struct {
	Key       string
	Fresh     bool
	Deduped   int64 // 该键累计被合并数
	Count     int64 // 该键累计到达数
	Meta      EventMeta
	Aggregate SemanticAggregate
}

// SemanticBus *Bus 之上的语义去重包装层。Base 为 nil 时 Publish 返回 ErrNoBase。
type SemanticBus struct {
	Base   *Bus
	Window time.Duration

	mu   sync.Mutex
	agg  map[string]*SemanticAggregate
	meta map[string]EventMeta // EventID → 附带字段（时间戳降级的可查落点）
}

// NewSemanticBus 构建语义总线（Window<=0=DefaultSemanticWindow）。
func NewSemanticBus(base *Bus, window time.Duration) *SemanticBus {
	if window <= 0 {
		window = DefaultSemanticWindow
	}
	return &SemanticBus{Base: base, Window: window, agg: map[string]*SemanticAggregate{}, meta: map[string]EventMeta{}}
}

// Publish 语义发布：稳定键归一 → 时间戳降级为附带字段 → 同因窗口内合并（Deduped 递增，
// 不新增行、不派发、不归档）→ 新因放行到底层总线（去重/订阅/归档全走既有主干）。
func (s *SemanticBus) Publish(e *Event, reason string) (*SemanticResult, error) {
	if s == nil || s.Base == nil {
		return nil, ErrNoBase
	}
	if e == nil || e.Type == "" {
		return nil, ErrRejected
	}
	rawKey := e.DedupKey
	key, reportedAt := CanonicalDedupKey(e, reason)
	stableReason := StableReasonOf(rawKey, reason)
	now := time.Now()
	if key != rawKey {
		e.DedupKey = key // 就地归一：回执与归档同源
	}
	if key == "" {
		// 空键=永不聚合（沿用底层总线口径）：账内给唯一锚，但不写回事件的 dedupKey，
		// 让底层照旧填 ID，零行为漂移。
		key = fmt.Sprintf("unique:%s:%d", e.Type, atomic.AddUint64(&uniqueSeq, 1))
	}

	s.mu.Lock()
	if a, ok := s.agg[key]; ok && now.Sub(a.LastAt) < s.Window {
		a.Count++
		a.Deduped++
		a.LastAt = now
		if !reportedAt.IsZero() {
			a.ReportedAt = reportedAt
		}
		snapshot := *a
		s.mu.Unlock()
		return &SemanticResult{Key: key, Fresh: false, Deduped: snapshot.Deduped,
			Count: snapshot.Count, Aggregate: snapshot, Meta: EventMeta{
				EventID: snapshot.LastEvent.ID, Reason: stableReason, ReportedAt: reportedAt,
			}}, nil
	}
	a := &SemanticAggregate{
		Key: key, Type: e.Type, Involved: e.Involved, Level: e.Level,
		Count: 1, FirstAt: e.At, LastAt: now, ReportedAt: reportedAt, LastEvent: *e,
	}
	s.agg[key] = a
	s.mu.Unlock()

	if err := s.Base.Publish(e); err != nil {
		s.mu.Lock()
		delete(s.agg, key) // 发布失败不留假账（下一轮可重试）
		s.mu.Unlock()
		return nil, err
	}

	s.mu.Lock()
	a = s.agg[key]
	if a != nil {
		a.LastEvent = *e // 底层归一化后的 ID/At/Level/Scope 回填代表行
		if a.FirstAt.IsZero() {
			a.FirstAt = e.At
		}
	}
	meta := EventMeta{EventID: e.ID, Reason: stableReason, ReportedAt: reportedAt}
	if a != nil {
		meta.ReportedAt = a.ReportedAt
	}
	if a != nil {
		s.meta[e.ID] = meta
	}
	snapshot := SemanticAggregate{}
	if a != nil {
		snapshot = *a
	}
	s.mu.Unlock()
	return &SemanticResult{Key: key, Fresh: true, Deduped: snapshot.Deduped,
		Count: snapshot.Count, Aggregate: snapshot, Meta: meta}, nil
}

// Aggregates 聚合账快照（键序稳定，便于投影/测试；零到达=空数组）。
func (s *SemanticBus) Aggregates() []SemanticAggregate {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SemanticAggregate, 0, len(s.agg))
	for _, a := range s.agg {
		out = append(out, *a)
	}
	sortSemanticAggregates(out)
	return out
}

// Meta 事件附带字段（时间戳降级后的可查落点）；未登记=ok=false。
func (s *SemanticBus) Meta(eventID string) (EventMeta, bool) {
	if s == nil {
		return EventMeta{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.meta[eventID]
	return m, ok
}

func sortSemanticAggregates(xs []SemanticAggregate) {
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j].Key < xs[j-1].Key; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
}
