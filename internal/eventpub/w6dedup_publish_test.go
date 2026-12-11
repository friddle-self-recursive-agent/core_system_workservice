// w6dedup_publish_test.go —— issue #88 发布面语义去重验收（新文件）：
// 稳定键发布/同因合并回执/机器通路来源语义/校验链不降级。
package eventpub

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
)

func w6dedupSemanticPublisher(t *testing.T) (*Publisher, *eventbus.SemanticBus, <-chan eventbus.Event, func()) {
	t.Helper()
	bus, sch, ch, cancel := pubTestBus(t)
	sem := eventbus.NewSemanticBus(bus, 10*time.Minute)
	return &Publisher{Sch: sch, Bus: bus, Perm: permission.NewLoadedSystem()}, sem, ch, cancel // #455：装载=内置 seed 在册
}

func TestW6DedupPublishStableSameCauseCounts(t *testing.T) {
	p, sem, ch, cancel := w6dedupSemanticPublisher(t)
	defer cancel()
	involved := "Workflow/global/gh-issue-trigger"
	var last *StablePublishResult
	for i := 0; i < 30; i++ {
		r, err := p.PublishStable(Request{
			Type: "Escalate", Involved: involved,
			DedupKey: fmt.Sprintf("inspection-hang-run%d-%d", 253+i, 1795901259+i*1800),
		}, adminSub(), "service-hang", sem)
		if err != nil {
			t.Fatalf("第 %d 条失败: %v", i+1, err)
		}
		last = r
	}
	if last.Event.DedupKey != "escalate:Escalate:"+involved+":service-hang" {
		t.Fatalf("回执键未归一为稳定键: %q", last.Event.DedupKey)
	}
	if last.Event.Source != SourceHuman || last.Event.Level != "error" {
		t.Fatalf("来源/等级投影漂移: %+v", last.Event)
	}
	if last.Fresh || last.Deduped != 29 || last.Sem.Count != 30 {
		t.Fatalf("同因 30 条回执错误: fresh=%v deduped=%d count=%d", last.Fresh, last.Deduped, last.Sem.Count)
	}
	if got := len(ch); got != 1 {
		t.Fatalf("投递数=%d，要 1", got)
	}
}

func TestW6DedupPublishAsStableMachineSourceAndReasonSplit(t *testing.T) {
	p, sem, ch, cancel := w6dedupSemanticPublisher(t)
	defer cancel()
	a, err := p.PublishAsStable(Request{
		Type: "Escalate", Involved: "Workflow/global/gh-issue-trigger",
		DedupKey: "inspection-hang-run253-1795901259",
	}, SourceSystem, "service-hang", sem)
	if err != nil || !a.Fresh {
		t.Fatalf("机器通路首封失败: %+v err=%v", a, err)
	}
	if a.Event.Source != SourceSystem {
		t.Fatalf("机器来源=%q，要 system", a.Event.Source)
	}
	b, err := p.PublishAsStable(Request{
		Type: "Escalate", Involved: "Workflow/global/gh-issue-trigger",
		DedupKey: "inspection-hang-run254-1795901259",
	}, SourceAgent, "fanout-hang", sem)
	if err != nil || !b.Fresh {
		t.Fatalf("不同因应另起一行: %+v err=%v", b, err)
	}
	if b.Event.DedupKey == a.Event.DedupKey {
		t.Fatalf("不同因键相同: %q", b.Event.DedupKey)
	}
	if b.Event.Source != SourceAgent {
		t.Fatalf("第二封来源=%q，要 agent", b.Event.Source)
	}
	if got := len(ch); got != 2 {
		t.Fatalf("投递数=%d，要 2", got)
	}
}

func TestW6DedupPublishStableKeepsValidation(t *testing.T) {
	p, sem, _, cancel := w6dedupSemanticPublisher(t)
	defer cancel()
	// 未装配语义总线=显式错误，不静默退回刷屏通路。
	if _, err := p.PublishStable(Request{Type: "Escalate"}, adminSub(), "why", nil); !errors.Is(err, ErrNoSemanticBus) {
		t.Fatalf("缺语义总线 err=%v", err)
	}
	// 类型注册闸门仍在。
	if _, err := p.PublishStable(Request{Type: "Mystery"}, adminSub(), "why", sem); !errors.Is(err, ErrNotRegistered) {
		t.Fatalf("未注册类型 err=%v", err)
	}
	// 权限域仍在（空主体 fail-closed）。
	if _, err := p.PublishStable(Request{Type: "Escalate"}, &permission.Subject{}, "why", sem); !errors.Is(err, ErrDenied) {
		t.Fatalf("空主体 err=%v", err)
	}
	// level 词汇闸门仍在（与 emit 同口径）。
	if _, err := p.PublishAsStable(Request{Type: "Escalate", Level: "urgent"}, SourceAgent, "why", sem); !errors.Is(err, ErrLevel) {
		t.Fatalf("越词 level err=%v", err)
	}
	// 来源语义仍在。
	if _, err := p.PublishAsStable(Request{Type: "Escalate"}, SourceHuman, "why", sem); !errors.Is(err, ErrSource) {
		t.Fatalf("内部声明 human err=%v", err)
	}
}

func TestW6DedupParseReasonFallback(t *testing.T) {
	if got := eventbus.StableReasonOf("inspection-hang-run253-1795901259", ""); got != "inspection-hang" {
		t.Fatalf("旧键因由抽取=%q", got)
	}
	if got := eventbus.StableReasonOf("weird:key", ""); got != "weird:key" {
		t.Fatalf("无时间戳键因由=%q", got)
	}
	if got := eventbus.StableReasonOf("", ""); got != "unspecified" {
		t.Fatalf("空因由兜底=%q", got)
	}
}
