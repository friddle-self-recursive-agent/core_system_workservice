// cluster216_test.go —— #216 judge 研判按面聚类：同面/同主题 issue 合并 plan-item、
// 3–5 上限拆批、与在途/防重复滤重逐 issue 兼容。
package approvaldiff

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestParsePlanJSONClusterStringKeys(t *testing.T) {
	raw := `{"decision":"worth_fixing","summary":"同面并簇","items":[` +
		`{"key":"216","title":"judge 聚类","action":"fix","risk":"medium","cluster":["216","215","214"]},` +
		`{"key":"212","title":"载荷截断","action":"defer","reason":"已在途"},` +
		`{"key":"213","title":"另一面","action":"fix","cluster":[{"key":"213"}]}]}`
	_, _, items, err := parsePlanJSON(raw)
	if err != nil {
		t.Fatalf("cluster 字符串形态应可解析: %v", err)
	}
	if len(items) != 3 || len(items[0].Cluster) != 3 {
		t.Fatalf("簇员解析失败: %+v", items)
	}
	if items[0].Cluster[0].Key != "216" || items[0].Cluster[2].Key != "214" {
		t.Fatalf("簇员键顺序/内容不符: %+v", items[0].Cluster)
	}
}

func TestValidatePlanKeysClusterMembers(t *testing.T) {
	ok := []planItem{{Key: "216", Action: "fix", Cluster: []planMember{{Key: "216"}, {Key: "215"}}}}
	if err := validatePlanKeys(ok, []string{"216", "215", "214"}); err != nil {
		t.Fatalf("合法簇员不应拒绝: %v", err)
	}
	badMember := []planItem{{Key: "216", Action: "fix", Cluster: []planMember{{Key: "216"}, {Key: "999"}}}}
	if err := validatePlanKeys(badMember, []string{"216", "215"}); err == nil {
		t.Fatal("簇员越界必须 fail-closed")
	}
	dup := []planItem{
		{Key: "216", Action: "fix", Cluster: []planMember{{Key: "216"}, {Key: "215"}}},
		{Key: "215", Action: "fix"},
	}
	if err := validatePlanKeys(dup, []string{"216", "215"}); err == nil {
		t.Fatal("同一 issue 跨项重复必须拒绝（否则会被修两次）")
	}
}

func TestClusterPlanItemsSurfaceAndDomain(t *testing.T) {
	items := []planItem{
		{Key: "216", Title: "ui a", Action: "fix", Risk: "low", issueSurface: "ui", issueDomain: "web/src"},
		{Key: "215", Title: "ui b", Action: "fix", Risk: "medium", issueSurface: "ui", issueDomain: "web/src"},
		{Key: "214", Title: "ui c", Action: "fix", Risk: "low", issueSurface: "ui", issueDomain: "web/src"},
		{Key: "213", Title: "engine a", Action: "fix", Risk: "low", issueSurface: "engine", issueDomain: "cmd/cored"},
		{Key: "212", Title: "engine b", Action: "fix", Risk: "low", issueSurface: "engine", issueDomain: "cmd/cored"},
		{Key: "211", Title: "defer", Action: "defer", Reason: "不做", issueSurface: "engine"},
	}
	got := clusterPlanItems(items)
	if len(got) != 3 {
		t.Fatalf("同面同域应并成 1 簇 + 另域 1 簇 + defer 1 项，得 %d: %+v", len(got), got)
	}
	if len(got[0].Cluster) != 3 || got[0].Key != "216" {
		t.Fatalf("ui 簇头/簇员不符: %+v", got[0])
	}
	if got[0].Risk != "medium" {
		t.Fatalf("簇项风险应取簇员最高（medium），得 %q", got[0].Risk)
	}
	if len(got[1].Cluster) != 2 || got[1].ClusterTag != "engine" {
		t.Fatalf("engine 同域簇不符: %+v", got[1])
	}
	if got[2].Action != "defer" || len(got[2].Cluster) != 0 {
		t.Fatalf("defer 项应逐 issue 单列: %+v", got[2])
	}
}

func TestClusterPlanItemsSplitOverLimit(t *testing.T) {
	var items []planItem
	for i := 1; i <= 12; i++ {
		items = append(items, planItem{
			Key: fmt.Sprint(300 + i), Action: "fix", Risk: "low",
			issueSurface: "engine", issueDomain: "internal/workflow",
		})
	}
	got := clusterPlanItems(items)
	if len(got) != 3 {
		t.Fatalf("12 项同簇应按 5/5/2 拆 3 项，得 %d", len(got))
	}
	total := 0
	for _, it := range got {
		if len(it.Cluster) > 5 {
			t.Fatalf("簇上限 5 被突破: %d", len(it.Cluster))
		}
		total += len(it.Cluster)
	}
	if total != 12 {
		t.Fatalf("拆批不应丢簇员，得 %d", total)
	}
}

func TestExpandClusterThenDedupPerIssue(t *testing.T) {
	meta := map[string]batchIssueMeta{
		"216": {Key: "216", Title: "ui a", Body: "web/src/a.go 按钮"},
		"215": {Key: "215", Title: "ui b", Body: "web/src/b.go 布局"},
		"214": {Key: "214", Title: "ui c", Body: "web/src/c.go 样式"},
	}
	items := []planItem{{
		Key: "216", Title: "簇", Action: "fix", Risk: "low",
		Cluster: []planMember{{Key: "216"}, {Key: "215"}, {Key: "214"}},
	}}
	flat := expandClusterItems(items, meta, "core_system_workservice")
	if len(flat) != 3 {
		t.Fatalf("簇应展开为 3 个独立 issue 项，得 %d", len(flat))
	}
	// #216 有在途链：只它回 defer，其余 215/214 仍应 fix 并成一簇。
	if n := guardInFlightFixes(flat, map[string][]string{"216": {"run900"}}); n != 1 {
		t.Fatalf("应只收敛 1 项，得 %d", n)
	}
	if flat[0].Action != "defer" || flat[1].Action != "fix" || flat[2].Action != "fix" {
		t.Fatalf("在途滤重不应拖累同簇其余 issue: %+v", flat)
	}
	got := clusterPlanItems(flat)
	if len(got) != 2 {
		t.Fatalf("应得 1 个 defer 单列 + 1 个 2 员簇，得 %d: %+v", len(got), got)
	}
	if got[0].Action != "defer" || got[0].Key != "216" {
		t.Fatalf("被滤重项应保持 defer 单项: %+v", got[0])
	}
	if len(got[1].Cluster) != 2 || got[1].Key != "215" {
		t.Fatalf("剩余 fix 应并簇且簇头=215: %+v", got[1])
	}
}

func TestIssueFileDomain(t *testing.T) {
	cases := []struct{ in, want string }{
		{"首页默认 console 化：web/src/console.tsx 与 dsh 端口", "web/src"},
		{"修改 internal/workflow/fanout.go 的验证", "internal/workflow"},
		{"同面 ui/docs/engine 形态不应误判为路径", ""},
		{"cmd/cored/ops_bridge.go 回帖", "cmd/cored"},
	}
	for _, c := range cases {
		if got := issueFileDomain(c.in); got != c.want {
			t.Fatalf("issueFileDomain(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestClusterInFlightAnchorsCoverAllMembers(t *testing.T) {
	memo := workflow.NewRunMemo()
	memo.Set(9, "planItem", map[string]any{
		"key":     "216",
		"cluster": []any{"216", "215"},
	})
	runs := &stubRuns40{runs: []workflow.RunRecord{
		{Run: 9, DedupKey: "fanout:1:216", Involved: "Repository/global/core_system_workservice#216", Status: "running", ParentRun: 1},
	}}
	anchors := inFlightIssueAnchorsMemo(runs, memo, 0)
	if len(anchors["216"]) == 0 || len(anchors["215"]) == 0 {
		t.Fatalf("在途簇子 run 的全部簇员应各自算在途: %+v", anchors)
	}
}

// TestJudgeMergesSameSurfacePlan 端到端（LLM 输出 cluster 字符串数组）：同面 3 个 fix issue
// 落成一个 plan-item，defer 项单列——会话数 < issue 数。
func TestJudgeMergesSameSurfacePlan(t *testing.T) {
	repo := newPlanRepoStub()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content := `{"decision":"worth_fixing","summary":"同面并簇","items":[` +
			`{"key":"216","title":"judge 聚类","action":"fix","risk":"low","cluster":["216","215","214"]},` +
			`{"key":"213","title":"单独 defer","action":"defer","reason":"不重复","risk":"low"}]}`
		out, _ := jsonMarshal(map[string]any{"choices": []any{
			map[string]any{"message": map[string]string{"content": content}},
		}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	provider := fmt.Sprintf(`apiVersion: core/v1
kind: Provider
metadata: {name: openai-default, scope: global}
spec:
  config:
    baseUrl: %s
    modelTiers: {low: test-model}
`, srv.URL)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "Provider", Scope: "global", Name: "openai-default", Content: []byte(provider),
	}, "test", "cluster216"); err != nil {
		t.Fatal(err)
	}
	memo := workflow.NewRunMemo()
	memo.Set(216, "op:issue-list", `[`+
		`{"key":"216","title":"judge 聚类","body":"修改 cmd/cored/fanout_bridge.go 与 internal/approvaldiff/runner.go"},`+
		`{"key":"215","title":"首页 console 化","body":"修改 cmd/cored/service_bridge.go"},`+
		`{"key":"214","title":"另同面","body":"修改 internal/workflow/fanout.go"},`+
		`{"key":"213","title":"单独 defer","body":"不改"}]`)
	// Exercise clustering with all three fix candidates admitted by the wave gate.
	r := &Runner{WaveConcurrency: 3, G: &Generator{Repo: repo, Timeout: 2 * time.Second, Logf: func(string, ...any) {}}, Memo: memo}
	decision, err := r.runJudge(workflow.RunRecord{Run: 216, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice"}, workflow.NodeView{Name: "batch-judge", Op: "judge-issues-batch"})
	if err != nil || decision != "worth_fixing" {
		t.Fatalf("judge 应成功: decision=%q err=%v", decision, err)
	}
	o, err := repo.Get(context.Background(), "WorkflowPlan", "global", "plan-run216")
	if err != nil {
		t.Fatalf("计划未入库: %v", err)
	}
	_, _, items, ok := parsePlanDoc(string(o.Content))
	if !ok || len(items) != 2 {
		t.Fatalf("应落 2 个 plan-item（1 簇 + 1 defer），得 ok=%v items=%+v", ok, items)
	}
	if items[0].Action != "fix" || len(items[0].Cluster) != 3 {
		t.Fatalf("同面 3 issue 应合并为一簇: %+v", items[0])
	}
	keys := []string{}
	for _, m := range items[0].Cluster {
		keys = append(keys, m.Key)
		if m.Title == "" || !strings.Contains(m.Involved, "#"+m.Key) {
			t.Fatalf("簇员标题/involved 应回填: %+v", m)
		}
	}
	if strings.Join(keys, ",") != "216,215,214" {
		t.Fatalf("簇员顺序/内容不符: %v", keys)
	}
	if items[1].Action != "defer" {
		t.Fatalf("defer 项应单列: %+v", items[1])
	}
}

// jsonMarshal 测试内 JSON 编码（避免与生产 helper 命名冲突）。
func jsonMarshal(v any) ([]byte, error) {
	return json.Marshal(v)
}
