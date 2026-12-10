// docwatch_test.go —— 观察闸对账（#451）：DocApplied→Relevance≥阈值→dirty 账→
// CodeDiffReport 触发事件；关断纪律与 absent-索引零动作。
package docwatch

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
)

func timeNow() time.Time                   { return time.Now() }
func timeNowAdd(d time.Duration) time.Time { return time.Now().Add(d) }
func timeSecond() time.Duration            { return time.Second }
func sleepMilli(ms int)                    { time.Sleep(time.Duration(ms) * time.Millisecond) }

type fakePub struct {
	calls []string
}

func (f *fakePub) PublishCodeDiffReport(docAnchor, note string) (string, bool) {
	f.calls = append(f.calls, docAnchor+"|"+note)
	return "ev-" + docAnchor, true
}

func codeDoc(repo, path, sym string) *contextidx.Doc {
	return contextidx.ParseCodeFile(repo, path, []byte("package "+repo+"\n\n// "+sym+" 测试锚\nfunc "+sym+"() {}\n"))
}

func TestObserveMarksDirtyAndPublishes(t *testing.T) {
	bus := eventbus.NewBus(nil)
	ix := contextidx.New(nil, nil)
	// 低阈值档（threshold=40）：同域 tag 覆盖（66.7）命中——阈值是声明面可调（scheme
	// docUpdateWatch.threshold），测试取低档验证观察闸机械面不赌具体分布。
	doc := &contextidx.Doc{Kind: "WorkflowDesign", Scope: "devops", Name: "design-x",
		Title: "design-x", Tags: []contextidx.Tag{{Tag: "core_system_workservice", TagType: "domain"}},
		Keywords: contextidx.Tokenize("design-x core_system_workservice fix")}
	ix.PutDoc(doc)
	ix.PutDoc(codeDoc("core_system_workservice", "internal/workflow/advance.go", "advance"))
	pub := &fakePub{}
	w := New(bus, ix, pub, Config{Enabled: "on", Threshold: 40}, nil)
	w.observe("WorkflowDesign/devops/design-x")
	if w.dirtyCount() == 0 {
		t.Fatalf("零 dirty（同域 tag 覆盖应命中阈值）: dirty=%v", w.Dirty())
	}
	if len(pub.calls) == 0 {
		t.Fatalf("零 CodeDiffReport 触发（dirty 命中应派单判断面）")
	}
	if !strings.Contains(pub.calls[0], "WorkflowDesign/devops/design-x") {
		t.Fatalf("触发事件缺文档锚: %q", pub.calls[0])
	}
}

func TestObserveAbsentDocNoop(t *testing.T) {
	bus := eventbus.NewBus(nil)
	ix := contextidx.New(nil, nil)
	pub := &fakePub{}
	w := New(bus, ix, pub, Config{Enabled: "on"}, nil)
	w.observe("WorkflowDesign/global/not-in-index")
	if w.dirtyCount() != 0 || len(pub.calls) != 0 {
		t.Fatalf("索引缺席应零动作: dirty=%d pub=%d", w.dirtyCount(), len(pub.calls))
	}
}

func TestDisabledByDefault(t *testing.T) {
	if _, ok := Enabled(map[string]any{}, nil, nil, nil); ok {
		t.Fatalf("缺 runtime.docUpdateWatch 应不启动")
	}
	if _, ok := Enabled(map[string]any{SchemeConfigKey: map[string]any{"enabled": "off"}}, nil, contextidx.New(nil, nil), eventbus.NewBus(nil)); ok {
		t.Fatalf("enabled=off 应不启动")
	}
}

func TestStartConsumesDocApplied(t *testing.T) {
	bus := eventbus.NewBus(nil)
	ix := contextidx.New(nil, nil)
	doc := &contextidx.Doc{Kind: "Rule", Scope: "global", Name: "rule-x",
		Title: "rule-x", Tags: []contextidx.Tag{{Tag: "core_system_workservice", TagType: "domain"}}}
	ix.PutDoc(doc)
	ix.PutDoc(codeDoc("core_system_workservice", "internal/workflow/run.go", "startRun"))
	pub := &fakePub{}
	w := New(bus, ix, pub, Config{Enabled: "on", Threshold: 40}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Start(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond) // 订阅先就位（Start goroutine 到 Subscribe 有调度窗口）
	et := &eventbus.Event{Type: "DocApplied", Involved: "Rule/global/rule-x"}
	if err := bus.Publish(et); err != nil {
		t.Fatalf("publish: %v", err)
	}
	deadline := timeNowAdd(2 * timeSecond())
	for timeNow().Before(deadline) {
		if w.dirtyCount() > 0 {
			break
		}
		sleepMilli(10)
	}
	cancel()
	<-done
	if w.dirtyCount() == 0 {
		t.Fatalf("Start 订阅路径未标 dirty（DocApplied 未被消费）")
	}
}
