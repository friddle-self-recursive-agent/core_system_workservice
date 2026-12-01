package contextidx

// trace_declared_test.go —— #189 空态可操作化单测：三族全空 + 声明面在册=Declared 锚清单；
// 有声明=零投影；声明面缺席=零投影（不冒充）。
import (
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"testing"
)

type fakeDeclareSink struct{ hits int }

func (f *fakeDeclareSink) DeclaredTraceAnchors(kind, scope, name string) []string {
	f.hits++
	return []string{"verifies: concepts/workflow.md@69 [§9c]"}
}

func newTraceTestIndex(t *testing.T, objs []*repository.Object) (*Index, *fakeSrc) {
	t.Helper()
	src := &fakeSrc{objs: objs}
	ix := New(src, func() []string { return []string{"Workflow"} })
	if err := ix.Build(context.Background()); err != nil {
		t.Fatalf("索引构建失败: %v", err)
	}
	return ix, src
}

func TestTraceDeclaredProjectionOnEmpty(t *testing.T) {
	ix, _ := newTraceTestIndex(t, []*repository.Object{
		mdDoc("Workflow", "global", "trace-declared-wf", "name: trace-declared-wf"),
	})
	sink := &fakeDeclareSink{}
	ix.SetDeclareSink(sink)
	rep, ok := ix.Trace("Workflow", "global", "trace-declared-wf")
	if !ok {
		t.Fatalf("对象应在索引")
	}
	if len(rep.Implements)+len(rep.ImplementedBy)+len(rep.VerifiedBy) != 0 {
		t.Fatalf("前置：对象须零声明: %+v", rep)
	}
	if len(rep.Declared) == 0 || !strings.Contains(rep.Declared[0], "workflow.md@69") {
		t.Fatalf("空态 Declared 锚缺席: %+v", rep.Declared)
	}
	if sink.hits != 1 {
		t.Fatalf("sink 应恰被查一次: %d", sink.hits)
	}
}

func TestTraceDeclaredAbsentWhenDeclaredOrNoSink(t *testing.T) {
	ix, src := newTraceTestIndex(t, []*repository.Object{
		mdDoc("Workflow", "global", "trace-has-decl", "name: trace-has-decl\ntrace:\n  implements:\n    - doc: rule/rule-ux.md"),
		mdDoc("Workflow", "global", "trace-declared-wf2", "name: trace-declared-wf2"),
	})
	sink := &fakeDeclareSink{}
	ix.SetDeclareSink(sink)
	rep, ok := ix.Trace("Workflow", "global", "trace-has-decl")
	if !ok {
		t.Fatalf("对象应在索引")
	}
	if len(rep.Declared) != 0 {
		t.Fatalf("有声明须零 Declared 投影: %+v", rep.Declared)
	}
	// 声明面缺席：Declared 零投影（不冒充）。
	ix.SetDeclareSink(nil)
	rep3, _ := ix.Trace("Workflow", "global", "trace-declared-wf2")
	if len(rep3.Declared) != 0 {
		t.Fatalf("声明面缺席须零投影: %+v", rep3.Declared)
	}
	_ = src
}
