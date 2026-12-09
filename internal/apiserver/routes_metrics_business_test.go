// routes_metrics_business_test.go —— issue #410 验收：业务 metric 四件（误报率/一次通过率/
// 每 issue 成本/站位跨 run 分布）+ 失败聚类 + usage 开启路径可见，全部走既有
// /v1/metrics/workflows 读面投影，零新采集机制。
package apiserver

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func bizRunFixture(n int64, at time.Time, mutate func(*workflow.RunRecord)) workflow.RunRecord {
	r := workflow.RunRecord{
		Run: n, Workflow: "gh-issue-trigger", Status: workflow.RunConverged, StartedAt: at,
		LLMSnapshots: []workflow.LLMSnapshot{{
			Node: "judge", Op: "judge", Model: "m",
			Usage: &workflow.LLMUsage{PromptTokens: 100, CompletionTokens: 10, TotalTokens: 110, Source: "openai-usage"},
		}},
		History: []workflow.HistoryRow{
			{From: "Idle", To: "Verifying", On: "advance", At: at.Add(time.Minute).Format(time.RFC3339Nano)},
			{From: "Verifying", To: "Reporting", On: "advance", At: at.Add(2 * time.Minute).Format(time.RFC3339Nano)},
		},
		Relations: workflow.RunRelations{Issues: []workflow.RunIssueRef{{Repo: "acme/app", Number: 42}}},
	}
	if mutate != nil {
		mutate(&r)
	}
	return r
}

func Test410BusinessMetricsFourFamilies(t *testing.T) {
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	mutBlockedHumanPass := func(r *workflow.RunRecord) { // verify 卡 + 人工放行=误报样本
		r.Status = workflow.RunFailed
		r.Verify = &workflow.VerifyVerdict{OK: false, ErrorFindings: 2}
		r.NodeVerdicts = []workflow.NodeVerdict{{Node: "impl", Word: "verify-blocked", At: base.Format(time.RFC3339Nano)}}
		r.Interventions = []workflow.HumanIntervention{{Kind: workflow.InterventionManualResume, Actor: "console-operator", At: base.Format(time.RFC3339Nano)}}
		r.History = append(r.History, workflow.HistoryRow{From: "Verifying", To: "Verifying", On: "verify-blocked", At: base.Add(3 * time.Minute).Format(time.RFC3339Nano)})
		r.Relations.Issues = []workflow.RunIssueRef{{Repo: "acme/app", Number: 43}}
	}
	mutRetryDevelop := func(r *workflow.RunRecord) { // verify 重试=非首过
		r.Verify = &workflow.VerifyVerdict{OK: false}
		r.NodeVerdicts = []workflow.NodeVerdict{{Node: "impl", Word: "retry-develop", At: base.Format(time.RFC3339Nano)}}
		r.History = append(r.History,
			workflow.HistoryRow{From: "Verifying", To: "Executing", On: "retry-develop", At: base.Add(3 * time.Minute).Format(time.RFC3339Nano)},
			workflow.HistoryRow{From: "Executing", To: "Verifying", On: "advance", At: base.Add(4 * time.Minute).Format(time.RFC3339Nano)},
			workflow.HistoryRow{From: "Verifying", To: "Reporting", On: "advance", At: base.Add(5 * time.Minute).Format(time.RFC3339Nano)},
		)
	}
	mutSpawnFail := func(r *workflow.RunRecord) { // spawn 失败聚类样本（无 verify 参与）
		r.Status = workflow.RunFailed
		r.Verify = nil
		r.History = []workflow.HistoryRow{
			{From: "Idle", To: "Executing", On: "advance", At: base.Add(time.Minute).Format(time.RFC3339Nano)},
			{From: "Executing", To: "Executing", On: "service-spawn", At: base.Add(2 * time.Minute).Format(time.RFC3339Nano), Note: "spawn failed: no session"},
		}
		r.Relations.Issues = []workflow.RunIssueRef{{Repo: "acme/app", Number: 43}}
	}
	st := workflow.RunState{Runs: []workflow.RunRecord{
		bizRunFixture(1, base, nil),               // 首过样本
		bizRunFixture(2, base, mutRetryDevelop),   // 非首过（retry-develop+重入）
		bizRunFixture(3, base, mutBlockedHumanPass), // 误报样本
		bizRunFixture(4, base, mutSpawnFail),      // spawn 失败聚类
	}}
	srv := httptest.NewServer(New(&scheme.Scheme{}, nil, nil, nil, nil, metricsRunFace{st}, nil, nil, nil))
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/v1/metrics/workflows")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Workflows     []workflowMetricsRow `json:"workflows"`
		UsageTracking struct {
			Page    string `json:"page"`
			Enabled bool   `json:"enabled"`
		} `json:"usageTracking"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Workflows) != 1 {
		t.Fatalf("应恰一 workflow 行: %d", len(body.Workflows))
	}
	biz := body.Workflows[0].Business
	if biz == nil {
		t.Fatal("业务聚合缺席（应至少有一次通过率与失败聚类样本）")
	}
	// ① 误报率：verify 卡过 2（run2 retry-develop、run3 verify-blocked），人工放行 1（run3）→ 1/2。
	if biz.VerifyBlocks != 2 || biz.FalsePositives != 1 || biz.FalsePositiveRate != 0.5 {
		t.Fatalf("误报率口径失配: %+v", biz)
	}
	// ② 一次通过率：进 verify 的 run（1/2/3；4 无 verify），首过=run1 → 1/3≈0.33。
	if biz.VerifySamples != 3 || biz.FirstPassRuns != 1 {
		t.Fatalf("一次通过率口径失配: %+v", biz)
	}
	if biz.FirstPassRate < 0.32 || biz.FirstPassRate > 0.34 {
		t.Fatalf("一次通过率失配: %v", biz.FirstPassRate)
	}
	// ③ 每 issue 成本：issue#42 两 run（220 token）、#43 两 run（220 token）。
	if biz.IssueCount != 2 {
		t.Fatalf("issue 分摊失配: %+v", biz.Issues)
	}
	byKey := map[string]issueCostRow{}
	for _, row := range biz.Issues {
		byKey[row.Key] = row
	}
	r42, ok42 := byKey["acme/app#42"]
	if !ok42 || r42.Runs != 2 || r42.TotalTokens != 220 {
		t.Fatalf("issue#42 成本失配: %+v", byKey["acme/app#42"])
	}
	r43, ok43 := byKey["acme/app#43"]
	if !ok43 || r43.Runs != 2 || r43.TotalTokens != 220 {
		t.Fatalf("issue#43 成本失配: %+v", byKey["acme/app#43"])
	}
	// ④ 站位跨 run 分布：verify 站位聚合在场且 P50/P95 有值。
	foundVerify := false
	for _, st := range biz.Stations {
		if st.Station == "verify" {
			foundVerify = true
			if st.Count == 0 || st.ElapsedMS <= 0 || st.P50MS <= 0 {
				t.Fatalf("verify 站位聚合失配: %+v", st)
			}
		}
	}
	if !foundVerify {
		t.Fatalf("verify 站位缺席: %+v", biz.Stations)
	}
	// 失败聚类：run3=verify 拒（但被人工推翻仍是 failed）、run4=spawn 失败。
	cl := map[string]int{}
	for _, c := range biz.FailureClusters {
		cl[c.Reason] = c.Count
	}
	if cl["verify 拒"] != 1 || cl["spawn 失败"] != 1 {
		t.Fatalf("失败聚类失配: %+v", cl)
	}
	if biz.Failures != 2 {
		t.Fatalf("failed run 计数失配: %d", biz.Failures)
	}
	// usage 开启路径在 metric 读面可见（缺省关）。
	if body.UsageTracking.Page != "devops-usage" || body.UsageTracking.Enabled {
		t.Fatalf("usageTracking 投影失配: %+v", body.UsageTracking)
	}
}

// 诚实空态：零业务样本（无 verify/issue/失败/站位毫秒）→ business 整体缺席，不冒充 0。
func Test410BusinessMetricsHonestEmpty(t *testing.T) {
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	r := bizRunFixture(1, base, nil)
	r.Verify = nil
	r.Relations = workflow.RunRelations{}
	r.StartedAt = base.Add(time.Minute) // 领单等待=0（不产站位样本——只验业务维度缺席口径）
	r.History = []workflow.HistoryRow{{From: "Idle", To: "Reporting", On: "advance", At: base.Add(time.Minute).Format(time.RFC3339Nano)}}
	st := workflow.RunState{Runs: []workflow.RunRecord{r}}
	srv := httptest.NewServer(New(&scheme.Scheme{}, nil, nil, nil, nil, metricsRunFace{st}, nil, nil, nil))
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/v1/metrics/workflows")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Workflows []workflowMetricsRow `json:"workflows"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Workflows[0].Business != nil {
		t.Fatalf("零业务样本应整体缺席: %+v", body.Workflows[0].Business)
	}
}
