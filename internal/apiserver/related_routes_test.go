// related_routes_test.go —— 反向关联读面验收（GET /v1/objects/{kind}/{name}/related）：
// ①四组 leg（docs/runs/events/decisions）各自命中；②规模账如实（scanned/matched/truncated）；
// ③自身不计入「引用自己」；④对象不存在=404、写方法=405；⑤face 缺席=该 leg 诚实空+note。
package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const relatedSchemeRaw = `apiVersion: core/v1
kind: Scheme
metadata: {name: related, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Task, builtin: true, storage: global/<name>/<name>.yaml}
    - {kind: BugDoc, builtin: true, storage: global/<name>/<name>.yaml}
  eventTypes: []
`

type relatedSrc struct{ objs []*repository.Object }

func (f *relatedSrc) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	out := []*repository.Object{}
	for _, o := range f.objs {
		if o.Kind == kind && (scope == "" || o.Scope == scope) {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *relatedSrc) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	for _, o := range f.objs {
		if o.Kind == kind && o.Scope == scope && o.Name == name {
			return o, nil
		}
	}
	return nil, repository.ErrNotFound
}

type relRuns struct{ st workflow.RunState }

func (f *relRuns) State() workflow.RunState { return f.st }

const relatedTaskYAML = `apiVersion: core/v1
kind: Task
metadata:
  name: req-approval-bind-user-feishu
  scope: global
  refs:
    - id: doc:concepts/notification.md
      type: doc
spec: {title: 审批绑定用户}
`

func relatedFixture(t *testing.T) (*scheme.Scheme, *opslog.SQLiteStore, *relatedSrc, *relRuns) {
	t.Helper()
	sch, err := scheme.Load([]byte(relatedSchemeRaw))
	if err != nil {
		t.Fatal(err)
	}
	ops, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ops.Close() })
	key := "Task/global/req-approval-bind-user-feishu"
	src := &relatedSrc{objs: []*repository.Object{
		{Kind: "Task", Scope: "global", Name: "req-approval-bind-user-feishu", ResourceVersion: 9, Content: []byte(relatedTaskYAML)},
		// 正文提到任务键的第三方文档（反向关联的「被引用」行）。
		{Kind: "BugDoc", Scope: "global", Name: "ref-1", ResourceVersion: 2,
			Content: []byte("kind: BugDoc\nspec: {title: 关联任务 " + key + "}\n")},
		// 无关文档（不得命中）。
		{Kind: "BugDoc", Scope: "global", Name: "unrelated", ResourceVersion: 1,
			Content: []byte("kind: BugDoc\nspec: {title: 无关}\n")},
	}}
	base := time.Now().UTC().Add(-time.Hour)
	if err := ops.AppendEvent(opslog.EventLog{
		Ts: base, EventID: "ev-related-1", Type: "TaskStateChanged", Severity: "info",
		Involved: key, DedupKey: "task:global/req-approval-bind-user-feishu:ready",
	}); err != nil {
		t.Fatal(err)
	}
	if err := ops.AppendApproval(opslog.ApprovalLog{
		Ts: base.Add(time.Minute), ApprovalID: "draft:" + key, Obj: key,
		Decision: opslog.DecisionGranted, JudgedBy: "console-operator", ResourceVersion: 9,
	}); err != nil {
		t.Fatal(err)
	}
	runs := &relRuns{st: workflow.RunState{Runs: []workflow.RunRecord{
		{Run: 11, Workflow: "core-system-developer-loop", Phase: "Planning", Status: "suspended",
			Involved: key, EventID: "ev-related-1", StartedAt: base},
		{Run: 10, Workflow: "other", Phase: "Idle", Status: "running", Involved: "Workflow/global/other"},
	}}}
	return sch, ops, src, runs
}

func relatedGet(t *testing.T, rawurl string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(rawurl)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("载荷不可解析: %v", err)
	}
	return resp.StatusCode, out
}

func TestRelatedRoutesFourLegs(t *testing.T) {
	sch, ops, src, runs := relatedFixture(t)
	mux := http.NewServeMux()
	registerRelatedRoutes(&deps{sch: sch, objects: src, runs: runs, o: &options{eventLog: ops, approval: ops}}, mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	code, body := relatedGet(t, ts.URL+"/v1/objects/Task/req-approval-bind-user-feishu/related?scope=global")
	if code != http.StatusOK {
		t.Fatalf("related 应 200，得 %d: %v", code, body)
	}
	if body["key"] != "Task/global/req-approval-bind-user-feishu" {
		t.Fatalf("key 词形异常: %v", body["key"])
	}
	declared, _ := body["declared"].([]any)
	if len(declared) != 1 {
		t.Fatalf("declared 应 1 条（metadata.refs），得 %v", body["declared"])
	}
	docs := body["docs"].(map[string]any)
	if docs["matched"] != float64(1) || docs["scanned"] != float64(3) {
		t.Fatalf("docs 规模账应 matched=1/scanned=3，得 %v", docs)
	}
	items := docs["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["name"] != "ref-1" {
		t.Fatalf("docs 明细应只含 ref-1（自身不计），得 %v", items)
	}
	if docs["byKind"].(map[string]any)["BugDoc"] != float64(1) {
		t.Fatalf("byKind 应 BugDoc=1，得 %v", docs["byKind"])
	}
	runLeg := body["runs"].(map[string]any)
	if runLeg["total"] != float64(1) {
		t.Fatalf("runs 应只统计 involved 精确匹配的 1 条，得 %v", runLeg)
	}
	runItems := runLeg["items"].([]any)
	if len(runItems) != 1 || runItems[0].(map[string]any)["run"] != float64(11) ||
		runItems[0].(map[string]any)["workflow"] != "core-system-developer-loop" {
		t.Fatalf("runs 明细异常: %v", runItems)
	}
	events := body["events"].(map[string]any)
	if events["total"] != float64(1) || len(events["items"].([]any)) != 1 {
		t.Fatalf("events 应 1 条，得 %v", events)
	}
	decisions := body["decisions"].(map[string]any)
	if decisions["total"] != float64(1) {
		t.Fatalf("decisions 应 1 条 granted，得 %v", decisions)
	}
	d0 := decisions["items"].([]any)[0].(map[string]any)
	if d0["decision"] != "granted" || d0["judgedBy"] != "console-operator" {
		t.Fatalf("decision 行异常: %v", d0)
	}
}

func TestRelatedRoutesHonestEmptyAndErrors(t *testing.T) {
	sch, _, src, runs := relatedFixture(t)
	mux := http.NewServeMux()
	registerRelatedRoutes(&deps{sch: sch, objects: src, runs: runs}, mux) // o=nil：事件/审批面缺席
	ts := httptest.NewServer(mux)
	defer ts.Close()

	code, body := relatedGet(t, ts.URL+"/v1/objects/Task/req-approval-bind-user-feishu/related?scope=global")
	if code != http.StatusOK {
		t.Fatalf("face 缺席也应 200（leg 内诚实空），得 %d", code)
	}
	ev := body["events"].(map[string]any)
	if len(ev["items"].([]any)) != 0 || !strings.Contains(ev["note"].(string), "未接线") {
		t.Fatalf("事件面缺席应空+note，得 %v", ev)
	}
	dc := body["decisions"].(map[string]any)
	if !strings.Contains(dc["note"].(string), "未接线") {
		t.Fatalf("审批面缺席应空+note，得 %v", dc)
	}

	code, _ = relatedGet(t, ts.URL+"/v1/objects/Task/not-exist/related?scope=global")
	if code != http.StatusNotFound {
		t.Fatalf("对象不存在应 404，得 %d", code)
	}
	resp, err := http.Post(ts.URL+"/v1/objects/Task/req-approval-bind-user-feishu/related", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("只读面 POST 应 405，得 %d", resp.StatusCode)
	}
}
