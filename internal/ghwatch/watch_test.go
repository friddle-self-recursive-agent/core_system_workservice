package ghwatch

import (
	"context"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// ---- 替身 ----

type fakeLister struct {
	refs []IssueRef
	err  error
}

func (f *fakeLister) Issues(ctx context.Context, repo, state string) ([]IssueRef, error) {
	return f.refs, f.err
}

type fakeConnector struct{ ops []string }

func (f *fakeConnector) Type() string                             { return "connectops-gh" }
func (f *fakeConnector) Version() string                          { return "test" }
func (f *fakeConnector) Ops() []string                            { return f.ops }
func (f *fakeConnector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	return nil, nil
}
func (f *fakeConnector) Probe(ctx context.Context) error { return nil }

func testScheme(t *testing.T) *scheme.Scheme {
	t.Helper()
	raw := `apiVersion: core/v1
kind: Scheme
metadata: {name: t}
spec:
  version: t
  kinds:
    - kind: Scheme
      builtin: true
      storage: "t.yaml"
      spec: {version: "!string"}
  eventTypes:
    - {type: GhIssueEvent, source: connector, defaultLevel: info, tier: domain, visibility: default-visible, dedup: "gh-issue:<repo>:<num>", route: workflows/gh-issue-trigger}
`
	s, err := scheme.Load([]byte(raw))
	if err != nil {
		t.Fatalf("scheme load: %v", err)
	}
	return s
}

func reg(ops []string) func(string) (connectors.OpsConnector, bool) {
	return func(name string) (connectors.OpsConnector, bool) {
		if name != "connectops-gh" {
			return nil, false
		}
		return &fakeConnector{ops: ops}, true
	}
}

// ---- Enabled 判据 ----

func TestEnabledRequiresAllPieces(t *testing.T) {
	s := testScheme(t)
	if _, _, ok := Enabled(nil, s, reg([]string{"issue-list"})); ok {
		t.Fatal("runtime nil 应不启动")
	}
	// 配置缺席（scheme 在但 runtime.ghIssueWatch 缺席）
	if _, _, ok := Enabled(s.Spec.Runtime, s, reg([]string{"issue-list"})); ok {
		t.Fatal("runtime.ghIssueWatch 缺席应不启动")
	}
	// 配置在案但 interval 空
	rt := map[string]any{"ghIssueWatch": map[string]any{"repos": []any{"r"}}}
	if _, _, ok := Enabled(rt, s, reg([]string{"issue-list"})); ok {
		t.Fatal("interval 缺席应不启动")
	}
	// 数据面缺席
	rt2 := map[string]any{"ghIssueWatch": map[string]any{"interval": "1m", "repos": []any{"r"}}}
	if _, _, ok := Enabled(rt2, s, reg([]string{"issue-close"})); ok {
		t.Fatal("issue-list 不在声明集应不启动")
	}
}

// 注：Enabled 的配置分支在 ghIssueWatchConfig 内（map 解析），这里经 New 的 seen 路径
// 与 PollOnce 的发布语义覆盖主行为；装配判据的完整矩阵由装配层测试覆盖。

// ---- PollOnce 发布语义 ----

func newWatcher(t *testing.T, refs []IssueRef, bus *eventbus.Bus) *Watcher {
	t.Helper()
	cfg := Config{Interval: "1m", Repos: []string{"core_system_workservice"}, Label: "needs-triage", State: "open"}
	w, err := New(bus, testScheme(t), &fakeLister{refs: refs}, cfg, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return w
}

func TestPollOncePublishesNewIssuesWithSchemeWordforms(t *testing.T) {
	bus := eventbus.NewBus(nil)
	w := newWatcher(t, []IssueRef{
		{Repo: "core_system_workservice", Number: 7, State: "open", Title: "t7", Labels: []string{"needs-triage"}},
		{Repo: "core_system_workservice", Number: 9, State: "open", Title: "t9", Labels: nil}, // 无标签应被滤
	}, bus)
	keys, err := w.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce: %v", err)
	}
	if len(keys) != 1 || keys[0] != "gh-issue:core_system_workservice:7" {
		t.Fatalf("应只发布带标签的 #7: %v", keys)
	}
	// 幂等：第二轮不重发
	keys2, err := w.PollOnce(context.Background())
	if err != nil || len(keys2) != 0 {
		t.Fatalf("幂等失败: %v %v", keys2, err)
	}
}

func TestPollOnceLabelFilterOffWhenEmpty(t *testing.T) {
	bus := eventbus.NewBus(nil)
	cfg := Config{Interval: "1m", Repos: []string{"r"}, Label: "", State: "open"}
	w, err := New(bus, testScheme(t), &fakeLister{refs: []IssueRef{
		{Repo: "r", Number: 1, State: "open", Title: "x"},
	}}, cfg, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	keys, err := w.PollOnce(context.Background())
	if err != nil || len(keys) != 1 {
		t.Fatalf("空 label=不过滤: %v %v", keys, err)
	}
}

func TestSeenFilePersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/seen.json"
	bus := eventbus.NewBus(nil)
	cfg := Config{Interval: "1m", Repos: []string{"r"}, Label: "", State: "open", SeenPath: path}
	l := &fakeLister{refs: []IssueRef{{Repo: "r", Number: 3, State: "open", Title: "x"}}}
	w1, err := New(bus, testScheme(t), l, cfg, path)
	if err != nil {
		t.Fatalf("New1: %v", err)
	}
	if _, err := w1.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce1: %v", err)
	}
	w2, err := New(bus, testScheme(t), l, cfg, path)
	if err != nil {
		t.Fatalf("New2: %v", err)
	}
	keys, err := w2.PollOnce(context.Background())
	if err != nil || len(keys) != 0 {
		t.Fatalf("重启后不应重放: %v %v", keys, err)
	}
}

func TestMaxPerPollBound(t *testing.T) {
	bus := eventbus.NewBus(nil)
	cfg := Config{Interval: "1m", Repos: []string{"r"}, State: "open", MaxPerPoll: 2}
	var refs []IssueRef
	for i := 1; i <= 5; i++ {
		refs = append(refs, IssueRef{Repo: "r", Number: i, State: "open", Title: "x"})
	}
	w, err := New(bus, testScheme(t), &fakeLister{refs: refs}, cfg, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	keys, err := w.PollOnce(context.Background())
	if err != nil || len(keys) != 2 {
		t.Fatalf("单轮上限应=2: %v %v", keys, err)
	}
	keys, _ = w.PollOnce(context.Background())
	if len(keys) != 2 {
		t.Fatalf("下一拍续发: %v", keys)
	}
}
