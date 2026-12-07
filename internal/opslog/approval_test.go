// approval_test.go —— approval_log 审批判定独立账验收（v0.46，ops-log.md §2 v0.46 注记）：
// 落行/闭合集校验、读面过滤与排序（rv 降序+limit 收敛）、账面对账零耦合（Reconcile 不变量
// 不受 approval_log 影响）。
package opslog

import (
	"strings"
	"testing"
	"time"
)

func TestApprovalAppendAndQuery(t *testing.T) {
	s, err := OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := time.Now().UTC().Add(-time.Hour)
	rows := []ApprovalLog{
		{Ts: base, ApprovalID: "draft:Agent/global/a", Obj: "Agent/global/a", Decision: DecisionGranted,
			JudgedBy: "console-operator", FieldManager: "console:approve", ResourceVersion: 1, ReasonRef: "console:approve"},
		{Ts: base.Add(time.Minute), ApprovalID: "draft:Agent/global/b", Obj: "Agent/global/b", Decision: DecisionRejected,
			JudgedBy: "console-operator", FieldManager: "draft:delete", ReasonRef: "draft-delete"},
		{Ts: base.Add(2 * time.Minute), ApprovalID: "draft:Agent/global/a", Obj: "Agent/global/a", Decision: DecisionGranted,
			JudgedBy: "anonymous", FieldManager: "console:approve", ResourceVersion: 2, ReasonRef: "console:approve"},
	}
	for _, r := range rows {
		if err := s.AppendApproval(r); err != nil {
			t.Fatal(err)
		}
	}
	// 全量：#318 时间倒序（时刻 base+2m/1m/0 → 依时刻出 rv=2、rv=0、rv=1——rv 只随行
	// 不参与排序，rejected 行不再因旧「rv 降序」口径沉底）。
	all, err := s.QueryApprovals(ApprovalQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("行数=%d, 要 3", len(all))
	}
	if all[0].ResourceVersion != 2 || all[1].ResourceVersion != 0 || all[2].ResourceVersion != 1 {
		t.Fatalf("行应按时刻倒序（rv 投影 2,0,1）: %d,%d,%d", all[0].ResourceVersion, all[1].ResourceVersion, all[2].ResourceVersion)
	}
	if all[1].Decision != DecisionRejected || all[1].ResourceVersion != 0 {
		t.Fatalf("rejected 行应保留 rv=0: %+v", all[1])
	}
	// decision 过滤。
	granted, err := s.QueryApprovals(ApprovalQuery{Decision: DecisionGranted})
	if err != nil || len(granted) != 2 {
		t.Fatalf("granted 行=%d err=%v, 要 2", len(granted), err)
	}
	rejected, err := s.QueryApprovals(ApprovalQuery{Decision: DecisionRejected})
	if err != nil || len(rejected) != 1 {
		t.Fatalf("rejected 行=%d err=%v, 要 1", len(rejected), err)
	}
	// obj 精确过滤。
	one, err := s.QueryApprovals(ApprovalQuery{Obj: "Agent/global/b"})
	if err != nil || len(one) != 1 || one[0].ApprovalID != "draft:Agent/global/b" {
		t.Fatalf("obj 过滤=%+v err=%v", one, err)
	}
	// limit 收敛。
	if lim, err := s.QueryApprovals(ApprovalQuery{Limit: 1}); err != nil || len(lim) != 1 {
		t.Fatalf("limit=1 行=%d err=%v", len(lim), err)
	}
	// 计数（探针「查询代替日志」取证面）。
	if n, err := s.CountApprovals(DecisionGranted); err != nil || n != 2 {
		t.Fatalf("CountApprovals(granted)=%d err=%v, 要 2", n, err)
	}
	if n, err := s.CountApprovals(""); err != nil || n != 3 {
		t.Fatalf("CountApprovals(all)=%d err=%v, 要 3", n, err)
	}
	// 闭合集校验：decision 集外拒、approval_id/obj 必填。
	if err := s.AppendApproval(ApprovalLog{Obj: "Agent/global/c", Decision: "maybe"}); err == nil {
		t.Fatal("decision 闭合集外应被拒")
	}
	if err := s.AppendApproval(ApprovalLog{Obj: "Agent/global/c", Decision: DecisionGranted}); err == nil {
		t.Fatal("缺 approval_id 应被拒")
	}
	if err := s.AppendApproval(ApprovalLog{ApprovalID: "draft:x", Decision: DecisionRejected}); err == nil {
		t.Fatal("缺 obj 应被拒")
	}
	if _, err := s.QueryApprovals(ApprovalQuery{Decision: "maybe"}); err == nil {
		t.Fatal("查询 decision 闭合集外应被拒")
	}
}

func TestApprovalLedgerUncoupledFromReconcile(t *testing.T) {
	s, err := OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// 既有不变量：apply_log(ok) ≙ event_log(DocApplied)。
	if err := s.AppendApply(ApplyLog{Obj: "Agent/global/a", Result: "ok", ResourceVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendEvent(EventLog{EventID: "e1", Type: "DocApplied"}); err != nil {
		t.Fatal(err)
	}
	if diff, err := s.Reconcile(); err != nil || diff != 0 {
		t.Fatalf("基线对账 diff=%d err=%v, 要 0", diff, err)
	}
	// 审批账落行不进对账不变量（双账并存零耦合——L46-07 判据）。
	if err := s.AppendApproval(ApprovalLog{
		ApprovalID: "draft:Agent/global/a", Obj: "Agent/global/a", Decision: DecisionGranted, ResourceVersion: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendApproval(ApprovalLog{
		ApprovalID: "draft:Agent/global/b", Obj: "Agent/global/b", Decision: DecisionRejected,
	}); err != nil {
		t.Fatal(err)
	}
	if diff, err := s.Reconcile(); err != nil || diff != 0 {
		t.Fatalf("审批账落行后对账 diff=%d err=%v, 要 0（approval_log 不进 Reconcile 不变量）", diff, err)
	}
}

// TestApprovalByFilter workservice #30：--by agent|human 判定来源过滤（judged_by=agent: 前缀
// =机器判决；其余=真人注入）。闭合集外的来源词拒绝，避免静默退化成全量。
func TestApprovalByFilter(t *testing.T) {
	s, err := OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := time.Now().UTC()
	rows := []ApprovalLog{
		{Ts: base, ApprovalID: "draft:Agent/global/a", Obj: "Agent/global/a", Decision: DecisionGranted,
			JudgedBy: "console-operator", FieldManager: "console:approve"},
		{Ts: base.Add(time.Second), ApprovalID: "run:12", Obj: "Repository/global/r#12", Decision: DecisionGranted,
			JudgedBy: AgentJudgePrefix + "ops_core_inner_agent", FieldManager: "workflow:approve", ReasonRef: "inneragent-approval-run12"},
		{Ts: base.Add(2 * time.Second), ApprovalID: "run:13", Obj: "Repository/global/r#13", Decision: DecisionRejected,
			JudgedBy: AgentJudgePrefix + "ops_core_inner_agent", FieldManager: "workflow:approve", ReasonRef: "inneragent-approval-run13"},
	}
	for _, r := range rows {
		if err := s.AppendApproval(r); err != nil {
			t.Fatal(err)
		}
	}
	agents, err := s.QueryApprovals(ApprovalQuery{By: ApprovalByAgent})
	if err != nil || len(agents) != 2 {
		t.Fatalf("by=agent 行=%d err=%v, 要 2", len(agents), err)
	}
	for _, a := range agents {
		if !strings.HasPrefix(a.JudgedBy, AgentJudgePrefix) || a.ReasonRef == "" {
			t.Fatalf("agent 行应带前缀与判决文档锚: %+v", a)
		}
	}
	humans, err := s.QueryApprovals(ApprovalQuery{By: ApprovalByHuman})
	if err != nil || len(humans) != 1 || humans[0].JudgedBy != "console-operator" {
		t.Fatalf("by=human 行=%+v err=%v, 要 1 条真人判定", humans, err)
	}
	// 组合过滤：agent ∧ granted 应只 1 条。
	combo, err := s.QueryApprovals(ApprovalQuery{By: ApprovalByAgent, Decision: DecisionGranted})
	if err != nil || len(combo) != 1 || combo[0].ApprovalID != "run:12" {
		t.Fatalf("by=agent ∧ granted 行=%+v err=%v", combo, err)
	}
	if _, err := s.QueryApprovals(ApprovalQuery{By: "robot"}); err == nil {
		t.Fatal("by=robot 应闭合集外拒绝")
	}
}
