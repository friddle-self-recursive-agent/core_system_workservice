// fanout291_root3_test.go —— #291 根因③回归：嵌套 ref:* 子链 NestedChildStarted 绑定时
// 沿 parentRun 账上溯（≤4 层）把父链 judge/planSummary 透传回填子 run 账——briefing 的
// judge 键不再恒缺席（写点唯一在 approvaldiff runner memo planSummary，嵌套链 fanout 前
// 不跑 approvaldiff）。
package main

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestNestedChildBackfillPlanSummary(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo}
	// 三层链：run1（judge 结论在账）→ run2（中转无结论）→ run3（嵌套子链）。
	memo.Set(1, "planSummary", "批次判定：修 #291 的 ②③④⑤⑥")
	memo.Set(2, "parentRun", int64(1))
	parent := workflow.RunRecord{Run: 2, Involved: "Workflow/global/ref-chain"}
	b.NestedChildStarted(parent, 3, workflow.ChildRunSpec{Key: "k1"})
	if s := memo.GetString(3, "planSummary"); s == "" {
		t.Fatal("子 run 账应透传回填父链 planSummary，实际缺席")
	} else if s != "批次判定：修 #291 的 ②③④⑤⑥" {
		t.Fatalf("透传内容不符: %q", s)
	}
}

func TestNestedChildBackfillAbsentHonest(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo}
	// 父链全无 planSummary=诚实缺席（子 run 账不编造空结论）。
	memo.Set(10, "parentRun", int64(9))
	parent := workflow.RunRecord{Run: 10, Involved: "Workflow/global/ref-chain"}
	b.NestedChildStarted(parent, 11, workflow.ChildRunSpec{Key: "k1"})
	if s := memo.GetString(11, "planSummary"); s != "" {
		t.Fatalf("父链无结论不应编造: %q", s)
	}
}

func TestNestedChildBackfillDepthCap(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo}
	// 上溯上限 4 层：结论在第 6 层=取不到（诚实缺席不冒充）。
	memo.Set(1, "planSummary", "深层结论")
	for i := 2; i <= 7; i++ {
		memo.Set(int64(i), "parentRun", int64(i-1))
	}
	parent := workflow.RunRecord{Run: 5, Involved: "Workflow/global/ref-chain"}
	b.NestedChildStarted(parent, 6, workflow.ChildRunSpec{Key: "k1"})
	if s := memo.GetString(6, "planSummary"); s != "" {
		t.Fatalf("超 4 层上溯不应命中: %q", s)
	}
}
