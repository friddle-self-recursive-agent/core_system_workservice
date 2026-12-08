package workflow

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// TestServiceBudgetFor363 预算分档按计划项规模现读（#363：缺省 60m，大件 120m；阈值全在
// scheme 声明面，代码只做解释器）。
func TestServiceBudgetFor363(t *testing.T) {
	gov := scheme.RunGovernanceDefaults()
	if got := ServiceBudgetFor(nil, gov); got.Tier != ServiceBudgetTierDefault || got.Timeout != 60*time.Minute {
		t.Fatalf("计划项缺席应走缺省档 60m，得 %+v", got)
	}
	if got := ServiceBudgetFor(map[string]any{"filesTouched": []any{"a", "b", "c"}}, gov); got.Tier != ServiceBudgetTierDefault {
		t.Fatalf("3 文件小件应缺省档，得 %+v", got)
	}
	if got := ServiceBudgetFor(map[string]any{"filesTouched": []any{"a", "b", "c", "d", "e", "f", "g", "h"}}, gov); got.Tier != ServiceBudgetTierLarge || got.Timeout != 120*time.Minute {
		t.Fatalf("8 文件大件应 120m，得 %+v", got)
	}
	if got := ServiceBudgetFor(map[string]any{"historicalMinutes": "75"}, gov); got.Tier != ServiceBudgetTierLarge {
		t.Fatalf("历史同类 75min 应大件档，得 %+v", got)
	}
	// 声明改阈值即改档位（不改代码）。
	gov.ServiceBudgetLargeFiles = 3
	if got := ServiceBudgetFor(map[string]any{"filesTouched": 3}, gov); got.Tier != ServiceBudgetTierLarge {
		t.Fatalf("声明阈值 3 文件应命中大件档，得 %+v", got)
	}
	gov.ServiceBudgetLarge = 90 * time.Minute
	if got := ServiceBudgetFor(map[string]any{"filesTouched": 3}, gov); got.Timeout != 90*time.Minute {
		t.Fatalf("声明大件预算 90m 应生效，得 %+v", got)
	}
}

// TestCheckpointOf363 checkpoint 稿只陈述账上证据，无证据=零翻转 nil。
func TestCheckpointOf363(t *testing.T) {
	run := RunRecord{
		Run: 42, Phase: "Executing",
		Nodes: []NodeView{{Name: "developer-system", Phase: "Executing", Unit: "service"}},
		History: []HistoryRow{
			{From: "Idle", To: "Analyzing", On: EdgeAdvance},
			{From: "Executing", To: "Executing", On: EdgeServiceSpawn, At: stampNano(time.Now().Add(-time.Hour))},
			{From: "Executing", To: "Executing", On: EdgeServiceRetry, At: stampNano(time.Now().Add(-10 * time.Minute)), Note: "收割点"},
		},
	}
	recs := []ServiceSpawnRecord{{Run: 42, Node: "developer-system", Status: SpawnSpawned, Session: "sess-363", At: time.Now()}}
	budget := ServiceBudget{Tier: ServiceBudgetTierLarge, Timeout: 120 * time.Minute}
	cp := CheckpointOf(run, recs, "", budget)
	if cp == nil {
		t.Fatal("有轨迹与会话锚应产出 checkpoint 稿")
	}
	if cp["word"] != CheckpointResumeWord || cp["budgetTier"] != ServiceBudgetTierLarge || cp["session"] != "sess-363" {
		t.Fatalf("checkpoint 词形/档位/会话锚错误: %+v", cp)
	}
	completed, _ := cp["completed"].([]string)
	if len(completed) == 0 || !strings.Contains(completed[0], EdgeServiceRetry) {
		t.Fatalf("completed 应含末次起跑锚（service-retry），得 %+v", completed)
	}
	if text := CheckpointBriefText(cp); !strings.Contains(text, CheckpointResumeWord) || !strings.Contains(text, "剩余") {
		t.Fatalf("briefing 人话词形缺续跑/剩余: %s", text)
	}
	if got := CheckpointOf(RunRecord{Run: 7}, nil, "node", budget); got != nil {
		t.Fatalf("无轨迹无会话锚应零翻转，得 %+v", got)
	}
}

// TestServiceBudgetHarvestCheckpoint363 大件档 120m 不在 60m 被收割；到预算时留草稿供重派续跑。
func TestServiceBudgetHarvestCheckpoint363(t *testing.T) {
	spawner := &fakeSpawner{}
	var captured []map[string]any
	runs := NewRunLog(&RunOptions{
		Specs:         SpecFunc(func(string) SpecView { return w5svcDevSpec }),
		ServiceSpawns: spawner,
		ServiceBudgetOf: func(RunRecord) (ServiceBudget, bool) {
			return ServiceBudget{Tier: ServiceBudgetTierLarge, Timeout: 120 * time.Minute}, true
		},
		ServiceCheckpointWriter: func(_ RunRecord, cp map[string]any) { captured = append(captured, cp) },
	})
	runs.StartRun(w5svcRec("budget363-large"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance() // 落 service 节点挂起+首次拉起

	// 60m 旧预算点：大件档不应收割（这正是 #347/#360 空转循环的根因）。
	w5svcAgeAnchor(t, runs, 0, 65*time.Minute)
	runs.Advance()
	if last := runAt(runs, 0); last.Status != RunSuspended || len(captured) != 0 {
		t.Fatalf("大件 65m 不应收割，得 %s/%s checkpoint=%d", last.Phase, last.Status, len(captured))
	}
	// 120m 到点：留 checkpoint 稿并重试（重派会话从草稿续跑）。
	w5svcAgeAnchor(t, runs, 0, 125*time.Minute)
	runs.Advance()
	if _, ok := w5svcHistRow(runAt(runs, 0), EdgeServiceRetry); !ok {
		t.Fatal("大件 125m 应落 service-retry 收割轨迹")
	}
	if len(captured) != 1 || captured[0]["budgetTier"] != ServiceBudgetTierLarge {
		t.Fatalf("收割应写一份大件档 checkpoint 稿，得 %+v", captured)
	}
}

// TestSweepThresholdForBudget363 sweep 与大件档预算同源（否则放宽挂起闸也会被 sweep 终态化）。
func TestSweepThresholdForBudget363(t *testing.T) {
	base := 30 * time.Minute
	if got := sweepThresholdForBudget(base, "service", scheme.RunGovernanceConfig{}, 0); got != base {
		t.Fatalf("无分档预算应零翻转，得 %v", got)
	}
	if got := sweepThresholdForBudget(base, "service", scheme.RunGovernanceConfig{}, 120*time.Minute); got != 130*time.Minute {
		t.Fatalf("大件 120m sweep 应 130m，得 %v", got)
	}
}
