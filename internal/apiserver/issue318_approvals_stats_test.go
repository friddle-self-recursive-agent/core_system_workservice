package apiserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// TestApprovalsStatsByFullDenominator #318：主体筛选计数与全集同源——GET /v1/approvals
// stats.by=服务端全量 GROUP BY judgedBy（键=judgedBy 原词，空=anonymous）；各主体计数相加
// =granted+rejected（全集分母），不随本页账行 limit 窗口漂移。
func TestApprovalsStatsByFullDenominator(t *testing.T) {
	ts, ops := approvalServer(t)
	_ = ops
	base := time.Now().UTC().Add(-time.Hour)
	rows := []opslog.ApprovalLog{
		{Ts: base, ApprovalID: "draft:Agent/global/a", Obj: "Agent/global/a", Decision: opslog.DecisionGranted,
			JudgedBy: "console-operator", FieldManager: "console:approve", ResourceVersion: 1},
		{Ts: base.Add(time.Minute), ApprovalID: "draft:Agent/global/b", Obj: "Agent/global/b", Decision: opslog.DecisionGranted,
			JudgedBy: "console-operator", FieldManager: "console:approve", ResourceVersion: 2},
		{Ts: base.Add(2 * time.Minute), ApprovalID: "run:11", Obj: "Repository/global/r#11", Decision: opslog.DecisionGranted,
			JudgedBy: opslog.AgentJudgePrefix + "ops_core_inner_agent", FieldManager: "workflow:approve", ResourceVersion: 3},
		{Ts: base.Add(3 * time.Minute), ApprovalID: "draft:Agent/global/c", Obj: "Agent/global/c", Decision: opslog.DecisionRejected,
			JudgedBy: "", FieldManager: "draft:delete"},
	}
	for _, r := range rows {
		if err := ops.AppendApproval(r); err != nil {
			t.Fatal(err)
		}
	}
	code, body := get(t, ts, "/v1/approvals?limit=2")
	if code != http.StatusOK {
		t.Fatalf("GET /v1/approvals = %d", code)
	}
	st, _ := body["stats"].(map[string]any)
	if st == nil {
		t.Fatalf("stats 缺席: %v", body)
	}
	by, _ := st["by"].(map[string]any)
	if by == nil {
		t.Fatalf("stats.by 缺席（#318 主体计数全量口径）: %v", st)
	}
	// 各主体计数相加=全集（4 行）——与账行窗口（limit=2）无关。
	total := 0
	for _, v := range by {
		total += int(v.(float64))
	}
	if total != 4 {
		t.Fatalf("主体计数相加=%d, 要 4（全集分母）: %v", total, by)
	}
	if int(by["console-operator"].(float64)) != 2 || int(by["anonymous"].(float64)) != 1 {
		t.Fatalf("主体投影词形: %v", by)
	}
	// 时间倒序：limit=2 首两行=最后落账的两行（按 ts 降序）。
	rawRows, _ := body["approvals"].([]any)
	if len(rawRows) != 2 {
		t.Fatalf("limit=2 行数=%d", len(rawRows))
	}
	first := rawRows[0].(map[string]any)
	if first["approvalId"] != "draft:Agent/global/c" {
		t.Fatalf("#318 时间倒序首行（最后落账）: %v", first)
	}
}

// TestApprovalsStatsByEmptyLedger 空账=stats.by 空映射（零主体不冒充）。
func TestApprovalsStatsByEmptyLedger(t *testing.T) {
	_, ops := approvalServer(t)
	if _, err := ops.CountApprovalsBy(); err != nil {
		t.Fatalf("CountApprovalsBy: %v", err)
	}
	sch := &scheme.Scheme{}
	log := flowbind.NewApprovalLog(nil)
	sync := &flowbind.SyncApprovals{Log: log}
	ts2 := httptest.NewServer(New(sch, nil, nil, nil, nil, nil, nil, nil, nil, WithApprovalLog(ops), WithInboxFace(sync)))
	defer ts2.Close()
	code, body := get(t, ts2, "/v1/approvals")
	if code != http.StatusOK {
		t.Fatalf("GET /v1/approvals = %d", code)
	}
	st, _ := body["stats"].(map[string]any)
	by, _ := st["by"].(map[string]any)
	if by == nil || len(by) != 0 {
		t.Fatalf("空账 stats.by 应为空映射: %v", st)
	}
}
