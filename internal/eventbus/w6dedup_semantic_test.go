// w6dedup_semantic_test.go —— issue #88 后端语义去重验收（新文件）：
// ① 巡检时间戳键拆成稳定因由+降级时间字段；② 同因 30 条→1 行归档/1 次投递、Deduped=29；
// ③ 不同因/不同 involved 不合并；④ 非 Escalate 口径零变化；⑤ 窗口过期后再放行。
package eventbus

import (
	"fmt"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
)

type w6dedupArchive struct{ rows []opslog.EventLog }

func (s *w6dedupArchive) AppendApply(opslog.ApplyLog) error { return nil }
func (s *w6dedupArchive) Reconcile() (int, error)           { return 0, nil }
func (s *w6dedupArchive) AppendEvent(l opslog.EventLog) error {
	s.rows = append(s.rows, l)
	return nil
}

func w6dedupBus(window time.Duration) (*Bus, *SemanticBus, <-chan Event, *w6dedupArchive) {
	arc := &w6dedupArchive{}
	// 底层窗口极小：语义层是唯一窗口权威，避免底层窗口掩盖判定。
	opts := Options{Ops: arc, DedupWindow: time.Millisecond}
	base := NewBus(&opts)
	ch, _ := base.Subscribe("")
	return base, NewSemanticBus(base, window), ch, arc
}

func w6dedupEscalate(raw, involved, reason string) *Event {
	return &Event{Type: EscalateType, Involved: involved, DedupKey: raw,
		Level: "error", Source: "agent", Scope: "global"}
}

func TestW6DedupPatrolKeySplitAndStableKey(t *testing.T) {
	reason, at, ok := ParsePatrolDedup("inspection-hang-run253-1795901259")
	if !ok || reason != "inspection-hang" {
		t.Fatalf("巡检键拆分失败 reason=%q ok=%v", reason, ok)
	}
	if at.Unix() != 1795901259 {
		t.Fatalf("降级时间戳=%d，要 1795901259", at.Unix())
	}
	if reason, _, ok := ParsePatrolDedup("inspection-hang-r254-1795933540"); !ok || reason != "inspection-hang" {
		t.Fatalf("r<N> 变体拆分失败 reason=%q ok=%v", reason, ok)
	}
	e := w6dedupEscalate("inspection-hang-run253-1795901259", "Workflow/global/gh-issue-trigger", "")
	key, demoted := CanonicalDedupKey(e, "")
	want := "escalate:Escalate:Workflow/global/gh-issue-trigger:inspection-hang"
	if key != want {
		t.Fatalf("稳定键=%q，要 %q", key, want)
	}
	if demoted.IsZero() || demoted.Unix() != 1795901259 {
		t.Fatalf("时间戳未降级为附带字段: %v", demoted)
	}
	// 显式 reason 优先（service-hang / fanout-hang 分因），时间戳不进键。
	if key2, _ := CanonicalDedupKey(w6dedupEscalate("inspection-hang-run254-1795901600", "Workflow/global/gh-issue-trigger", ""), "fanout-hang"); key2 == key {
		t.Fatalf("不同因不应同键：%q", key2)
	}
	// 已是稳定键=幂等，不二次加工。
	if key3, _ := CanonicalDedupKey(w6dedupEscalate(want, "Workflow/global/gh-issue-trigger", ""), ""); key3 != want {
		t.Fatalf("稳定键二次归一漂移：%q", key3)
	}
}

func TestW6DedupSameCause30ToOneRowWithCount(t *testing.T) {
	_, sem, ch, arc := w6dedupBus(10 * time.Minute)
	involved := "Workflow/global/gh-issue-trigger"
	var last *SemanticResult
	for i := 0; i < 30; i++ {
		raw := fmt.Sprintf("inspection-hang-run%d-%d", 253+i, 1795901259+i*1800)
		res, err := sem.Publish(w6dedupEscalate(raw, involved, "service-hang"), "service-hang")
		if err != nil {
			t.Fatalf("第 %d 条发布失败: %v", i+1, err)
		}
		if !res.Fresh && i == 0 {
			t.Fatal("首封应放行")
		}
		if res.Key != "escalate:Escalate:"+involved+":service-hang" {
			t.Fatalf("第 %d 条键漂移: %q", i+1, res.Key)
		}
		last = res
	}
	if len(arc.rows) != 1 {
		t.Fatalf("同因 30 条归档行数=%d，要 1（不新增行）", len(arc.rows))
	}
	if len(ch) != 1 {
		t.Fatalf("同因 30 条投递数=%d，要 1（不重复惊动订阅方）", len(ch))
	}
	if last.Deduped != 29 || last.Count != 30 {
		t.Fatalf("聚合计数 Deduped=%d Count=%d，要 29/30", last.Deduped, last.Count)
	}
	aggs := sem.Aggregates()
	if len(aggs) != 1 || aggs[0].Deduped != 29 || aggs[0].Count != 30 {
		t.Fatalf("聚合账不符: %+v", aggs)
	}
	if aggs[0].FirstAt.IsZero() || aggs[0].LastAt.IsZero() {
		t.Fatalf("首末时刻未记账: %+v", aggs[0])
	}
	// 时间戳从键里降级到附带字段（最近一拍的 unix 秒可查）。
	m, ok := sem.Meta(last.Aggregate.LastEvent.ID)
	if !ok || m.ReportedAt.IsZero() {
		t.Fatalf("时间戳降级字段丢失: %+v ok=%v", m, ok)
	}
	if m.Reason != "service-hang" {
		t.Fatalf("稳定因由附带字段=%q", m.Reason)
	}
}

func TestW6DedupDifferentCauseAndInvolvedNotMerged(t *testing.T) {
	_, sem, ch, arc := w6dedupBus(10 * time.Minute)
	involved := "Workflow/global/gh-issue-trigger"
	cases := []struct{ raw, inv, reason string }{
		{"inspection-hang-run253-1795901259", involved, "service-hang"},
		{"inspection-hang-run254-1795901259", involved, "fanout-hang"},
		{"inspection-hang-run255-1795901259", "Workflow/global/other", "service-hang"},
		{"inspection-hang-run256-1795901259", involved, "service-hang"}, // 同因再来→合并
	}
	var last *SemanticResult
	for _, c := range cases {
		res, err := sem.Publish(w6dedupEscalate(c.raw, c.inv, c.reason), c.reason)
		if err != nil {
			t.Fatal(err)
		}
		last = res
	}
	if len(arc.rows) != 3 {
		t.Fatalf("不同因/不同 involved 应 3 行，实际 %d", len(arc.rows))
	}
	if len(ch) != 3 {
		t.Fatalf("不同因/不同 involved 应 3 次投递，实际 %d", len(ch))
	}
	if last.Fresh || last.Deduped != 1 {
		t.Fatalf("末条同因应合并 Deduped=1: %+v", last)
	}
	if got := len(sem.Aggregates()); got != 3 {
		t.Fatalf("聚合账键数=%d，要 3", got)
	}
}

func TestW6DedupNonEscalateAndWindowExpiry(t *testing.T) {
	_, sem, _, arc := w6dedupBus(20 * time.Millisecond)
	// 非 Escalate 零行为变化：原始键原样透传。
	for i := 0; i < 2; i++ {
		res, err := sem.Publish(&Event{Type: "ApprovalGranted", DedupKey: "approval:x", Level: "info"}, "")
		if err != nil || res.Key != "approval:x" {
			t.Fatalf("非 Escalate 键被改写: %+v err=%v", res, err)
		}
	}
	if len(sem.Aggregates()) != 1 {
		t.Fatalf("非 Escalate 只走原键聚合，账键数=%d", len(sem.Aggregates()))
	}
	e := w6dedupEscalate("inspection-hang-run1-1795901259", "Workflow/global/w", "service-hang")
	if r, err := sem.Publish(e, ""); err != nil || !r.Fresh {
		t.Fatalf("首封失败 r=%+v err=%v", r, err)
	}
	time.Sleep(30 * time.Millisecond)
	e2 := w6dedupEscalate("inspection-hang-run2-1795901300", "Workflow/global/w", "service-hang")
	if r, err := sem.Publish(e2, ""); err != nil || !r.Fresh {
		t.Fatalf("窗口过期应重新放行 r=%+v err=%v", r, err)
	}
	if len(arc.rows) != 3 {
		t.Fatalf("归档行数=%d，要 3（两条 ApprovalGranted + 跨窗两拍 Escalate 中的新行）", len(arc.rows))
	}
}

func TestW6DedupEmptyKeyNeverAggregated(t *testing.T) {
	_, sem, _, _ := w6dedupBus(10 * time.Minute)
	for i := 0; i < 2; i++ {
		r, err := sem.Publish(&Event{Type: "DocApplied", Level: "info"}, "")
		if err != nil || !r.Fresh {
			t.Fatalf("空键第 %d 封应各自放行: r=%+v err=%v", i+1, r, err)
		}
	}
	if got := len(sem.Aggregates()); got != 2 {
		t.Fatalf("空键=永不聚合，账键数=%d，要 2", got)
	}
}

func TestW6DedupNilBaseExplicitError(t *testing.T) {
	s := NewSemanticBus(nil, 0)
	if _, err := s.Publish(w6dedupEscalate("x", "Workflow/global/w", "why"), ""); err != ErrNoBase {
		t.Fatalf("缺底层总线 err=%v，要 ErrNoBase", err)
	}
}
