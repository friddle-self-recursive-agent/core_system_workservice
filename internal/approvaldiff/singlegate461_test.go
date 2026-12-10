package approvaldiff

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func Test461SingleWaveGate(t *testing.T) {
	// ① 有在途 fix 子链 → 整批 fix defer（单波门）。
	items := []planItem{
		{Key: "1", Action: "fix"},
		{Key: "2", Action: "fix"},
		{Key: "3", Action: "defer", Reason: "不值得修"},
	}
	if n := singleWaveGate(items, true, 1); n != 2 {
		t.Fatalf("在途时应 defer 全部 fix: %d", n)
	}
	for _, it := range items[:2] {
		if it.Action != "defer" || !strings.Contains(it.Reason, "单波门") {
			t.Fatalf("defer 理由应带单波门词形: %+v", it)
		}
	}
	if items[2].Reason != "不值得修" {
		t.Fatalf("defer 项不应被改写: %+v", items[2])
	}
	// ② 无在途 → 只放行第一个 fix（波内并发 1）。
	items2 := []planItem{{Key: "1", Action: "fix"}, {Key: "2", Action: "fix"}, {Key: "3", Action: "fix"}}
	if n := singleWaveGate(items2, false, 1); n != 2 {
		t.Fatalf("并发 1 应只放行 1 条: %d", n)
	}
	if items2[0].Action != "fix" || items2[1].Action != "defer" {
		t.Fatalf("首条放行其余排队: %+v", items2)
	}
	// ③ 波内并发 2。
	items3 := []planItem{{Key: "1", Action: "fix"}, {Key: "2", Action: "fix"}, {Key: "3", Action: "fix"}}
	singleWaveGate(items3, false, 2)
	if items3[0].Action != "fix" || items3[1].Action != "fix" || items3[2].Action != "defer" {
		t.Fatalf("并发 2 应放行 2 条: %+v", items3)
	}
}

func Test461AnyInFlightFixChain(t *testing.T) {
	r := &Runner{Runs: &stubRuns40{runs: []workflow.RunRecord{
		{Run: 901, DedupKey: "fanout:900:1", Status: "running", ParentRun: 900},
	}}}
	if !anyInFlightFixChain(r.Runs) {
		t.Fatal("在途 fanout 子链应判真")
	}
	r2 := &Runner{Runs: &stubRuns40{runs: []workflow.RunRecord{
		{Run: 902, DedupKey: "timer:x", Status: "running"},
		{Run: 903, DedupKey: "fanout:900:1", Status: "converged", ParentRun: 900},
	}}}
	if anyInFlightFixChain(r2.Runs) {
		t.Fatal("timer/终态链不应算在途 fix 链")
	}
}
