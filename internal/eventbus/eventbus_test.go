// eventbus_test.go —— 总线最小实现验收：窗口聚合、订阅分发、死信可见、debug 不入库、退订竞态。
package eventbus

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
)

type memOps struct {
	applyRows []opslog.ApplyLog
	eventRows []opslog.EventLog
}

func (m *memOps) AppendApply(l opslog.ApplyLog) error {
	m.applyRows = append(m.applyRows, l)
	return nil
}
func (m *memOps) AppendEvent(l opslog.EventLog) error {
	m.eventRows = append(m.eventRows, l)
	return nil
}
func (m *memOps) Reconcile() (int, error) { return 0, nil }

func TestDedupWindowAggregates(t *testing.T) {
	ops := &memOps{}
	b := NewBus(&Options{Ops: ops, DedupWindow: 200 * time.Millisecond})
	ch, cancel := b.Subscribe("SystemChannel")
	defer cancel()

	e := Event{Type: "SystemChannel", Source: "apply", Involved: "Agent/global/a", DedupKey: "apply:Agent/global/a:1"}
	if err := b.Publish(&e); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(&e); err != nil { // 窗口内同因 → 聚合
		t.Fatal(err)
	}
	got := 0
	deadline := time.After(time.Second)
drain:
	for {
		select {
		case <-ch:
			got++
		case <-deadline:
			break drain
		}
	}
	if got != 1 {
		t.Fatalf("窗口内同 DedupKey 应聚合为一次投递，得 %d", got)
	}
	if len(ops.eventRows) != 1 {
		t.Fatalf("聚合事件只归档一次，event_log 行 = %d", len(ops.eventRows))
	}
	// 窗口过后同键再次发布 → 再次投递。
	time.Sleep(250 * time.Millisecond)
	if err := b.Publish(&e); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("窗口过期后同键事件应再次投递")
	}
}

// TestTypeDedupWindowAggregates issue #49：点火类事件按类型覆盖窗口——同源 LoopRequested
// 在全局窗口已过、类型窗口未过时仍聚合（cli-loop 稳定键 + 1min 窗口防点火风暴）。
func TestTypeDedupWindowAggregates(t *testing.T) {
	b := NewBus(&Options{
		DedupWindow:      60 * time.Millisecond,
		TypeDedupWindows: map[string]time.Duration{"LoopRequested": time.Hour},
	})
	ch, cancel := b.Subscribe("LoopRequested")
	defer cancel()

	first := Event{Type: "LoopRequested", Source: "human", DedupKey: "cli-loop:console-operator"}
	if err := b.Publish(&first); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("首发 LoopRequested 应投递")
	}

	time.Sleep(100 * time.Millisecond) // > 全局窗口 60ms，但 < 类型窗口 1h
	if err := b.Publish(&Event{Type: "LoopRequested", Source: "human", DedupKey: "cli-loop:console-operator"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
		t.Fatal("类型窗口内同源点火应聚合（不二次投递）")
	case <-time.After(150 * time.Millisecond):
	}

	// 未覆盖类型仍走全局窗口：同键跨过全局窗口可再投递（覆盖不误伤其它类型）。
	other, cancelOther := b.Subscribe("ReconcileTick")
	defer cancelOther()
	rk := "tick:same-key"
	third := Event{Type: "ReconcileTick", Source: "human", DedupKey: rk}
	if err := b.Publish(&third); err != nil {
		t.Fatal(err)
	}
	select {
	case <-other:
	case <-time.After(time.Second):
		t.Fatal("ReconcileTick 首发应投递")
	}
	time.Sleep(100 * time.Millisecond)
	if err := b.Publish(&Event{Type: "ReconcileTick", Source: "human", DedupKey: rk}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-other:
	case <-time.After(time.Second):
		t.Fatal("全局窗口过后未覆盖类型应再投递")
	}
}

func TestSubscribeFilterAndDeadLetter(t *testing.T) {
	b := NewBus(nil)
	ch, cancel := b.Subscribe("MetricThreshold")
	defer cancel()

	// 未订阅类型 → 死信（必须可见，event.md rule 4）。
	if err := b.Publish(&Event{Type: "SystemChannel", DedupKey: "k1"}); err != nil {
		t.Fatal(err)
	}
	if len(b.DeadLetters()) != 1 {
		t.Fatalf("路由不到应转死信，得 %d", len(b.DeadLetters()))
	}
	// 订阅类型 → 投递，不死信。
	if err := b.Publish(&Event{Type: "MetricThreshold", DedupKey: "k2"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("订阅类型应送达")
	}
	if len(b.DeadLetters()) != 1 {
		t.Fatalf("死信不应增长，得 %d", len(b.DeadLetters()))
	}
	// 退订后死信。
	cancel()
	if err := b.Publish(&Event{Type: "MetricThreshold", DedupKey: "k3"}); err != nil {
		t.Fatal(err)
	}
	if len(b.DeadLetters()) != 2 {
		t.Fatalf("退订后应转死信，得 %d", len(b.DeadLetters()))
	}
}

func TestDebugNotArchivedAndValidation(t *testing.T) {
	ops := &memOps{}
	b := NewBus(&Options{Ops: ops})
	ch, cancel := b.Subscribe("")
	defer cancel()

	if err := b.Publish(&Event{Type: "ExternalChanged", Level: "debug", DedupKey: "d1"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch: // debug 仍进内存队列
	case <-time.After(time.Second):
		t.Fatal("debug 应照常投递内存订阅方")
	}
	if len(ops.eventRows) != 0 {
		t.Fatalf("debug 默认不入库（rule 1b），event_log 行 = %d", len(ops.eventRows))
	}
	if err := b.Publish(&Event{DedupKey: "d2"}); err == nil {
		t.Fatal("缺 type 应被拒绝（ErrRejected）")
	}
}

// TestSubscribeCancelPublishRace 退订×发布并发互斥：订阅原语的健全性底线——
// 退订关频道与投递并发不得 send-on-closed（历史实现路由快照在锁外投递，存在此竞态窗口；
// 现投递与退订同锁互斥）。触发骨架（workflow.TriggerHub）Attach/Stop 依赖此不变量。
func TestSubscribeCancelPublishRace(t *testing.T) {
	b := NewBus(nil)
	stop := make(chan struct{})
	started := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // 发布者：持续发布独立 dedup 键事件（永不聚合，全量走路由）
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if err := b.Publish(&Event{Type: "SystemChannel", DedupKey: fmt.Sprintf("race-%d", i)}); err != nil {
				if i == 0 {
					close(started)
				}
				t.Errorf("发布被拒: %v", err)
				return
			}
			if i == 0 {
				close(started)
			}
		}
	}()
	// Ensure the publisher actually ran before measuring dead-letter delivery.
	<-started
	for i := 0; i < 200; i++ { // 订阅/退订 200 轮与发布者并发
		_, cancel := b.Subscribe("SystemChannel")
		cancel()
		cancel() // 退订幂等
	}
	close(stop)
	wg.Wait()
	if dead := len(b.DeadLetters()); dead == 0 {
		t.Fatal("并发窗口内事件应大部分转死信（无稳定订阅方），死信计数不应为空")
	}
}

// TestDedupDropVisible issue #230：窗口内同 dedupKey 被聚合时必须留下可见计数与最近锚，
// 不能「点了火没反应」却查不到任何痕迹；event_log 仍只记首次真正发布的事件。
func TestDedupDropVisible(t *testing.T) {
	ops := &memOps{}
	b := NewBus(&Options{Ops: ops, DedupWindow: time.Minute})
	if _, cancel := b.Subscribe("GhIssueEvent"); cancel != nil {
		defer cancel()
	}
	first := Event{Type: "GhIssueEvent", Source: "human", Involved: "Repository/global/r", DedupKey: "batch-1"}
	if err := b.Publish(&first); err != nil {
		t.Fatal(err)
	}
	second := Event{Type: "GhIssueEvent", Source: "human", Involved: "Repository/global/r", DedupKey: "batch-1"}
	if err := b.Publish(&second); err != nil {
		t.Fatal(err)
	}
	dropped, recent := b.DedupStats()
	if dropped != 1 {
		t.Fatalf("窗口内同键第二发应计 dedup drop=1，得 %d", dropped)
	}
	if len(recent) != 1 || recent[0].DedupKey != "batch-1" || recent[0].Involved != "Repository/global/r" {
		t.Fatalf("最近丢弃锚可见性不符：%+v", recent)
	}
	if len(ops.eventRows) != 1 {
		t.Fatalf("event_log 只应归档实际发送布的首条，得 %d", len(ops.eventRows))
	}
}
