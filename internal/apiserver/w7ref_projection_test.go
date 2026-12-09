// w7ref_projection_test.go —— issue #101 ref 关联面 Go 验收：
// ①frontmatter+yaml 投影的规范化类型/六字段/id 唯一；②issue↔doc↔workflow 同一索引三向投影；
// ③DocApplied 下钻到 apply_log 行 + doc_history rev；④只读路由 GET 与 405 方法分立。
package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const w7refSchemeRaw = `apiVersion: core/v1
kind: Scheme
metadata: {name: w7ref, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Task, builtin: true, storage: global/<name>/<name>.yaml}
    - {kind: BugDoc, builtin: true, storage: global/<name>/<name>.yaml}
  eventTypes: []
`

const w7refIssueID = "gh:friddle-self-recursive-agent/core_system_workservice#101"
const w7refDocKeyStr = "Task|self-recursive-core|concept-visibility-20261126"

const w7refDocYAML = `apiVersion: core/v1
kind: Task
metadata:
  name: concept-visibility-20261126
  scope: self-recursive-core
  refs:
    - type: gh.issue
      url: https://github.com/friddle-self-recursive-agent/core_system_workservice/issues/101
      id: gh:friddle-self-recursive-agent/core_system_workservice#101
      openType: browser
      at: 2026-11-29T06:00:00Z
      summary: 修正 issue-judge 安全闸
      coreRef: Workflow/global/gh-issue-trigger
    - type: github session
      summary: 触发会话
    - ref/jenkins-docs
spec: {title: concept-visibility}
`

type w7refSrc struct{ objs []*repository.Object }

func (f *w7refSrc) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	out := []*repository.Object{}
	for _, o := range f.objs {
		if o.Kind == kind && (scope == "" || o.Scope == scope) {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *w7refSrc) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	for _, o := range f.objs {
		if o.Kind == kind && o.Scope == scope && o.Name == name {
			return o, nil
		}
	}
	return nil, repository.ErrNotFound
}

type w7refRuns struct{ st workflow.RunState }

func (f *w7refRuns) State() workflow.RunState { return f.st }

type w7refHist struct{ rows []repository.DocHistoryRow }

func (f *w7refHist) History(_, _, _ string) ([]repository.DocHistoryRow, error) { return f.rows, nil }

func w7refFixture(t *testing.T) (*scheme.Scheme, *opslog.SQLiteStore, *w7refSrc, *w7refRuns) {
	t.Helper()
	sch, err := scheme.Load([]byte(w7refSchemeRaw))
	if err != nil {
		t.Fatal(err)
	}
	ops, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ops.Close() })
	src := &w7refSrc{objs: []*repository.Object{
		{Kind: "Task", Scope: "self-recursive-core", Name: "concept-visibility-20261126", ResourceVersion: 3, Content: []byte(w7refDocYAML)},
		{Kind: "BugDoc", Scope: "global", Name: "no-refs", ResourceVersion: 1, Content: []byte("kind: BugDoc\nspec: {title: no refs}\n")},
	}}
	base := time.Now().UTC().Add(-time.Hour)
	if err := ops.AppendApply(opslog.ApplyLog{
		Ts: base, FieldManager: "agent:gh-issue-trigger", Subject: "agent:core-agent",
		Obj: "Task/self-recursive-core/concept-visibility-20261126", ResourceVersion: 3,
		Result: "ok", PolicyDecisions: "allow:apply", ReasonRef: w7refIssueID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ops.AppendApply(opslog.ApplyLog{
		Ts: base.Add(time.Minute), FieldManager: "console:editor", Subject: "u=tester",
		Obj: "BugDoc/global/no-refs", ResourceVersion: 1,
		Result: "ok", ReasonRef: "issue:102",
	}); err != nil {
		t.Fatal(err)
	}
	if err := ops.AppendEvent(opslog.EventLog{
		Ts: base.Add(2 * time.Minute), EventID: "ev-101", Type: "DocApplied",
		Involved: "Task/self-recursive-core/concept-visibility-20261126", DedupKey: "apply:Task/self-recursive-core/concept-visibility-20261126:3",
	}); err != nil {
		t.Fatal(err)
	}
	runs := &w7refRuns{st: workflow.RunState{Runs: []workflow.RunRecord{{
		Run: 7, Workflow: "gh-issue-trigger", Phase: "Planning", Status: "running", EventID: "ev-101",
		Involved: "Task/self-recursive-core/concept-visibility-20261126",
	}}}}
	return sch, ops, src, runs
}

func TestW7RefParseRefsNormalizesSixFieldsAndDedups(t *testing.T) {
	refs := w7refParseRefs([]byte(w7refDocYAML))
	if len(refs) != 3 {
		t.Fatalf("应有 3 条规范化 ref（结构化 issue + 散装 session + 内置 ref），得 %d: %+v", len(refs), refs)
	}
	issue := refs[0]
	if issue.Type != "gh.issue" || issue.URL != "https://github.com/friddle-self-recursive-agent/core_system_workservice/issues/101" ||
		issue.ID != w7refIssueID || issue.OpenType != "browser" || issue.At != "2026-11-29T06:00:00Z" ||
		issue.Summary == "" || issue.CoreRef != "Workflow/global/gh-issue-trigger" {
		t.Fatalf("六字段投影不全: %+v", issue)
	}
	if refs[1].Type != "gh.session" || strings.Contains(refs[1].Type, " ") {
		t.Fatalf("自然语言不得进 type: %+v", refs[1])
	}
	if refs[1].URL != "" {
		t.Fatalf("散装 session 不得编造 URL: %+v", refs[1])
	}
	if refs[2].Type != "builtin:ref" || !strings.HasPrefix(refs[2].ID, "ref:") {
		t.Fatalf("内置类型走同一 ref 表: %+v", refs[2])
	}
	seen := map[string]bool{}
	for _, r := range refs {
		if seen[r.ID] {
			t.Fatalf("重复 id: %s", r.ID)
		}
		seen[r.ID] = true
	}
	// 同 id 重复声明只保留一条（唯一性校验）。
	dup := strings.Replace(w7refDocYAML, "    - ref/jenkins-docs", "    - "+w7refIssueID, 1)
	if got := w7refParseRefs([]byte(dup)); len(got) != 2 {
		t.Fatalf("同 id 去重失败: %+v", got)
	}
}

func TestW7RefIndexThreeProjectionsFromOneIndex(t *testing.T) {
	sch, ops, src, runs := w7refFixture(t)
	ix, err := w7refBuildIndex(context.Background(), sch, src, ops, ops, runs)
	if err != nil {
		t.Fatal(err)
	}
	e := ix.ByID[w7refIssueID]
	if e == nil {
		t.Fatalf("issue ref 未入索引: %v", ix.Payload())
	}
	if len(e.Docs) != 1 || e.Docs[0].Key != w7refDocKeyStr {
		t.Fatalf("ref→doc 反查失败: %+v", e.Docs)
	}
	if len(e.Applies) != 1 || e.Applies[0].PolicyDecisions != "allow:apply" || e.Applies[0].RV != 3 {
		t.Fatalf("ref→apply 下钻锚缺失: %+v", e.Applies)
	}
	if len(e.Events) != 1 || e.Events[0].EventID != "ev-101" {
		t.Fatalf("ref→event 缺失: %+v", e.Events)
	}
	if len(e.Runs) != 1 || e.Runs[0].Workflow != "gh-issue-trigger" || e.Runs[0].Run != 7 {
		t.Fatalf("issue→workflow/run 反查失败: %+v", e.Runs)
	}
	back := ix.ByDoc[w7refDocKeyStr]
	found := false
	for _, id := range back {
		if id == w7refIssueID {
			found = true
		}
	}
	if !found {
		t.Fatalf("doc→issue 反查失败: %+v", back)
	}
	// 唯一 id：载荷 refs 不重复；散装 issue:102 有独立 id（不撞仓库 issue）。
	payload := ix.Payload()
	seen := map[string]bool{}
	for _, raw := range payload["refs"].([]W7Ref) {
		if seen[raw.ID] {
			t.Fatalf("载荷 id 重复: %s", raw.ID)
		}
		seen[raw.ID] = true
	}
	if ix.ByID["gh.issue:102"] == nil {
		t.Fatal("reason_ref=issue:102 应有独立 ref（无 URL 不编造）")
	}
	if ix.ByID["gh.issue:102"].Ref.URL != "" {
		t.Fatal("裸 issue id 不得编造 github URL")
	}
}

func TestW7RefApplyDetailDrillDown(t *testing.T) {
	_, ops, _, _ := w7refFixture(t)
	hist := &w7refHist{rows: []repository.DocHistoryRow{
		{Rev: 3, AppliedAt: time.Now().UTC().Add(-time.Hour), FieldManager: "agent:gh-issue-trigger", Bytes: 128},
		{Rev: 2, AppliedAt: time.Now().UTC().Add(-2 * time.Hour), FieldManager: "console:editor", Bytes: 96},
	}}
	detail, ok, err := w7refApplyDetail(ops, hist, "Task", "self-recursive-core", "concept-visibility-20261126", "", 3)
	if err != nil || !ok {
		t.Fatalf("下钻失败: ok=%v err=%v", ok, err)
	}
	for _, k := range []string{"obj", "resourceVersion", "fieldManager", "result", "policyDecisions", "reasonRef"} {
		if detail[k] == "" && detail[k] != nil {
			t.Fatalf("下钻缺 %s: %+v", k, detail)
		}
	}
	if detail["docRev"] != float64(3) && detail["docRev"] != int64(3) {
		t.Fatalf("doc_history rev 未对齐: %+v", detail)
	}
	if _, ok, _ := w7refApplyDetail(ops, hist, "Task", "self-recursive-core", "concept-visibility-20261126", "", 99); ok {
		t.Fatal("不存在的 rv 不得落到相邻版本")
	}
	if _, _, err := w7refApplyDetail(nil, hist, "Task", "global", "x", "", 1); err == nil {
		t.Fatal("apply_log 面缺席应显式错误")
	}
}

func w7refGet(t *testing.T, url string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(url)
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

func TestW7RefRoutesReadOnlyAndDrillDown(t *testing.T) {
	sch, ops, src, runs := w7refFixture(t)
	mux := http.NewServeMux()
	registerW7RefRoutes(&deps{sch: sch, objects: src, runs: runs, o: &options{applyLog: ops, eventLog: ops}}, mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	code, body := w7refGet(t, ts.URL+"/v1/refs?id="+url.QueryEscape(w7refIssueID))
	if code != http.StatusOK {
		t.Fatalf("id 查询应 200，得 %d: %v", code, body)
	}
	entry, ok := body["entry"].(map[string]any)
	if !ok || len(entry["docs"].([]any)) != 1 {
		t.Fatalf("id 反查载荷异常: %v", body)
	}
	code, body = w7refGet(t, ts.URL+"/v1/refs?type=gh.issue")
	if code != http.StatusOK || body["count"] != float64(2) {
		t.Fatalf("类型过滤应 2 条 gh.issue，得 %d %v", code, body)
	}
	code, body = w7refGet(t, ts.URL+"/v1/refs/apply?obj=Task%2Fself-recursive-core%2Fconcept-visibility-20261126&rv=3")
	if code != http.StatusOK || body["result"] != "ok" || body["reasonRef"] != w7refIssueID {
		t.Fatalf("apply 下钻应 200 且带 reasonRef，得 %d %v", code, body)
	}
	code, body = w7refGet(t, ts.URL+"/v1/refs/apply?obj=Task%2Fglobal%2Fx&rv=1")
	if code != http.StatusNotFound {
		t.Fatalf("未登记对象的 apply 应 404（不冒充相邻版本），得 %d %v", code, body)
	}
	code, _ = w7refGet(t, ts.URL+"/v1/refs/apply?rv=0")
	if code != http.StatusBadRequest {
		t.Fatalf("rv=0 应 400，得 %d", code)
	}
	resp, err := http.Post(ts.URL+"/v1/refs", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("ref 面零写路径：POST 应 405，得 %d", resp.StatusCode)
	}
}
