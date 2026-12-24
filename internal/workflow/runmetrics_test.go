// runmetrics_test.go —— issue #354 workflow metric 体系四族起步验收锚。
// ① token 三元组+node×op×model 下钻（usage 现采）② 分层耗时（phase/station/retry）
// ③ ctxPack 大小/分块/超 budget ④ 相关性分布/低相关占比/artifact 复用率
// + 显式缺口形态（采集失败不编造）+ 侧车 JSON 往返。
package workflow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func metricRunFixture(now time.Time) RunRecord {
	return RunRecord{
		Run: 354, Workflow: "gh-issue-trigger", Status: RunConverged,
		StartedAt: now.Add(-40 * time.Minute),
		History: []HistoryRow{
			{From: "Idle", To: "Analyzing", On: "advance", At: now.Add(-38 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Analyzing", To: "Executing", On: EdgeInnerSpawn, At: now.Add(-30 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Executing", To: "Executing", On: EdgeServiceRetry, At: now.Add(-20 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Executing", To: "Verifying", On: "advance", At: now.Add(-10 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Verifying", To: "Reporting", On: "advance", At: now.Add(-2 * time.Minute).Format(time.RFC3339Nano)},
		},
		LLMSnapshots: []LLMSnapshot{
			{
				Node: "judge", Op: "judge-issues-batch", Kind: "judge", Model: "gpt-low",
				Usage: &LLMUsage{PromptTokens: 120, CompletionTokens: 40, TotalTokens: 160, Model: "gpt-low", Tier: "low", Source: "openai-usage"},
				ContextSize: &ContextSize{
					TotalBytes: 8000, EstTokens: 4000, OverBudget: true, BudgetBytes: ContextPackBudgetBytes,
					Blocks: []ContextBlockSize{{Name: "文档 ref 块", Items: 3, Bytes: 4000}, {Name: "背景块", Items: 2, Bytes: 3000}},
				},
				Relevance: &Relevance{Injected: 4, Low: 1, Mean: 62.5, Buckets: map[string]int{"0-19": 1, "60-79": 3}},
				Refs:      []string{"Rule/core_system/design-doc", "Provider/global/openai-default"},
			},
			{
				Node: "developer", Op: "develop", Kind: "service-session",
				Usage:       &LLMUsage{PromptTokens: 300, CompletionTokens: 100, TotalTokens: 400, Model: "gpt-high", Source: "openai-usage"},
				ContextSize: &ContextSize{TotalBytes: 2000, EstTokens: 1000, BudgetBytes: ContextPackBudgetBytes},
				Relevance:   &Relevance{Injected: 2, Low: 2, Mean: 30, Buckets: map[string]int{"20-39": 2}},
			},
			{Node: "verify", Op: "verify", Kind: "service-session"}, // 缺样：显式缺口
		},
		NodeArtifacts: []NodeArtifact{
			{Kind: "DocumentDiff", Name: "plan-run354", Role: "plan"},
			{Kind: "Rule", Name: "core_system/design-doc", Role: "ref"}, // 命中注入 ref Rule/core_system/design-doc
		},
	}
}

func Test354TokenFamilyAggregateAndDrilldown(t *testing.T) {
	m := BuildRunMetrics(metricRunFixture(time.Now().UTC()), time.Now().UTC())
	if m.Tokens.Calls != 2 || m.Tokens.PromptTokens != 420 || m.Tokens.CompletionTokens != 140 || m.Tokens.TotalTokens != 560 {
		t.Fatalf("token 三元组聚合失配: %+v", m.Tokens)
	}
	if m.Tokens.MissingCalls != 1 {
		t.Fatalf("缺样调用应显式计数 1，得 %d", m.Tokens.MissingCalls)
	}
	if len(m.Tokens.Nodes) != 2 {
		t.Fatalf("node×op×model 下钻行数应为 2，得 %d", len(m.Tokens.Nodes))
	}
	judge := m.Tokens.Nodes[0]
	if judge.Node != "judge" || judge.Op != "judge-issues-batch" || judge.Model != "gpt-low" || judge.Tier != "low" || judge.TotalTokens != 160 {
		t.Fatalf("judge 下钻行失配: %+v", judge)
	}
}

func Test354DurationFamilyPhasesStationsRetries(t *testing.T) {
	m := BuildRunMetrics(metricRunFixture(time.Now().UTC()), time.Now().UTC())
	if m.Duration.TotalMS <= 0 {
		t.Fatal("总耗时应由 startedAt→末次迁移得出正数")
	}
	if m.Duration.Retries != 1 || m.Duration.RetryMS <= 0 {
		t.Fatalf("retry 次数/间隔失配: %+v", m.Duration)
	}
	stations := map[string]bool{}
	for _, s := range m.Duration.Stations {
		stations[s.Station] = true
	}
	if !stations["领单等待"] || !stations["spawn 排队"] || !stations["重试间隔"] {
		t.Fatalf("站位分层缺项: %v", stations)
	}
	phases := map[string]int64{}
	for _, p := range m.Duration.Phases {
		phases[p.Phase] = p.ElapsedMS
	}
	if phases["Verifying"] == 0 {
		t.Fatalf("Verifying 相位停留缺失: %v", phases)
	}
}

func Test354ContextAndRelevanceFamily(t *testing.T) {
	m := BuildRunMetrics(metricRunFixture(time.Now().UTC()), time.Now().UTC())
	if m.Context.Packs != 2 || m.Context.TotalBytes != 10000 || m.Context.EstTokens != 5000 {
		t.Fatalf("上下文聚合失配: %+v", m.Context)
	}
	if m.Context.OverBudget != 1 || m.Context.HugePacks != 1 {
		t.Fatalf("超 budget/异常大包计数失配: %+v", m.Context)
	}
	if len(m.Context.Blocks) != 2 || m.Context.Blocks[0].Bytes != 4000 {
		t.Fatalf("分块聚合失配: %+v", m.Context.Blocks)
	}
	if m.Relevance.Injected != 6 || m.Relevance.Low != 3 || m.Relevance.LowShare != 0.5 {
		t.Fatalf("相关性分布失配: %+v", m.Relevance)
	}
	if m.Relevance.RefsInjected != 2 || m.Relevance.RefsReused != 1 || m.Relevance.ReuseRate != 0.5 {
		t.Fatalf("artifact 复用率失配: %+v", m.Relevance)
	}
	if m.Relevance.Buckets["0-19"] != 1 || m.Relevance.Buckets["60-79"] != 3 {
		t.Fatalf("分值档分布失配: %+v", m.Relevance.Buckets)
	}
}

func Test354GapsExplicitNotZero(t *testing.T) {
	m := BuildRunMetrics(RunRecord{Run: 1, Status: RunFailed}, time.Now().UTC())
	if m.Tokens.Calls != 0 || m.Tokens.TotalTokens != 0 {
		t.Fatalf("零快照不应谎称 token 0：%+v", m.Tokens)
	}
	if len(m.Gaps) < 2 {
		t.Fatalf("缺样应出显式缺口形态（≥2），得 %v", m.Gaps)
	}
}

func Test354UsageFromResponseBody(t *testing.T) {
	u, ok := UsageFromResponseBody([]byte(`{"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20,"prompt_tokens_details":{"cached_tokens":5}}}`))
	if !ok || u.PromptTokens != 12 || u.CompletionTokens != 8 || u.TotalTokens != 20 || u.CacheReadTokens != 5 || u.Source != "openai-usage" {
		t.Fatalf("usage 解析失配: %+v ok=%v", u, ok)
	}
	if _, ok := UsageFromResponseBody([]byte(`{"choices":[]}`)); ok {
		t.Fatal("无 usage 的响应不得谎称已采")
	}
}

func Test354AttachLLMUsageBackfillOnce(t *testing.T) {
	runs := NewRunLog(nil)
	runs.StartRun(TriggerRecord{Type: "test", Involved: "Workflow/global/w"}, ExecutorBinding{})
	st := runs.State()
	run := st.Runs[len(st.Runs)-1].Run
	runs.AttachLLMSnapshot(run, NewLLMSnapshot("judge", "Analyzing", "judge", "judge", "p", "u", "m", "p1", nil, nil))
	if !runs.AttachLLMUsage(run, "judge", "judge", LLMUsage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5, Source: "openai-usage"}) {
		t.Fatal("usage 回填应命中调用前快照")
	}
	if runs.AttachLLMUsage(run, "judge", "judge", LLMUsage{PromptTokens: 9, Source: "openai-usage"}) {
		t.Fatal("同节点已写 usage 不得重复覆盖")
	}
	snaps := runs.State().Runs[len(runs.State().Runs)-1].LLMSnapshots
	if len(snaps) != 1 || snaps[0].Usage == nil || snaps[0].Usage.TotalTokens != 5 {
		t.Fatalf("usage 未现采现存到快照: %+v", snaps)
	}
}

func Test354MetricsSidecarRoundTrip(t *testing.T) {
	r := metricRunFixture(time.Now().UTC())
	row := runToRow(r)
	if !strings.Contains(row.SpecJSON, "metrics") {
		t.Fatalf("metrics 侧车未随 run upsert 落 rt_run_records: %s", row.SpecJSON)
	}
	var spec map[string]string
	if err := json.Unmarshal([]byte(row.SpecJSON), &spec); err != nil {
		t.Fatal(err)
	}
	var m RunMetrics
	if err := json.Unmarshal([]byte(spec["metrics"]), &m); err != nil {
		t.Fatal(err)
	}
	if m.Tokens.TotalTokens != 560 || m.Relevance.Injected != 6 {
		t.Fatalf("侧车回读失配: %+v", m)
	}
}

func TestMetricRunProjection(t *testing.T) {
	now := time.Now().UTC()
	r := metricRunFixture(now)
	r.WorkflowScope, r.Title = "demo", "nightly"
	r.LLMSnapshots[0].Prompt = "input text"
	r.LLMSnapshots[0].Response = "output text"
	r.LLMSnapshots = append(r.LLMSnapshots, LLMSnapshot{Model: "old", Tokens: map[string]any{"totalTokens": 123}})
	for _, status := range []string{RunConverged, RunRunning, RunSuspended} {
		r.Status = status
		row := runToRow(r)
		got := MetricRunFromRow(row)
		if got.Title != r.Title || got.WorkflowScope != r.WorkflowScope || got.LLMSnapshots[0].Prompt != "" || got.LLMSnapshots[0].Response != "" {
			t.Fatal("wrong list metadata or retained chat content")
		}
		if !reflect.DeepEqual(BuildRunMetrics(got, now), BuildRunMetrics(runFromRow(row), now)) {
			t.Fatalf("metrics changed after projection (%s)", status)
		}
	}
}

func TestInheritedVerdictIsNotMissingUsage(t *testing.T) {
	m := BuildRunMetrics(RunRecord{LLMSnapshots: []LLMSnapshot{{Kind: "defer"}, {Kind: "service-context"}, {Kind: "judge"}}}, time.Now())
	if m.Tokens.Calls != 0 || m.Tokens.MissingCalls != 1 {
		t.Fatal(m.Tokens)
	}
}

func TestWorkerManifestMetrics(t *testing.T) {
	pack := map[string]any{"contextBytes": 64000, "contextBudgetBytes": 96000,
		"manifest": []struct{ Ref string }{{"one"}, {"two"}}}
	snap := NewLLMSnapshot("build", "Build", "run", "connector-agent", "", "", "", "", pack, nil)
	s := snap.ContextSize
	if s == nil || s.TotalBytes != 64000 || s.BudgetBytes != 96000 || s.OverBudget || len(s.Blocks) != 1 || s.Blocks[0].Items != 2 {
		t.Fatal(s)
	}
	pack["contextBudgetBytes"] = 40000
	if size, _ := MetricsFromContextPack(pack); !size.OverBudget {
		t.Fatal(size)
	}
	// A pre-metering work snapshot has the old generic zero and default
	// budget, but the original assembly count is still in the run sidecar.
	delete(pack, "contextBudgetBytes")
	snap.ContextSize = &ContextSize{BudgetBytes: ContextPackBudgetBytes}
	row := runToRow(RunRecord{Run: 25, LLMSnapshots: []LLMSnapshot{snap}})
	projected := MetricRunFromRow(row)
	if len(projected.LLMSnapshots) != 1 || projected.LLMSnapshots[0].ContextPack != nil {
		t.Fatal("invalid metric projection")
	}
	for _, run := range []RunRecord{runFromRow(row), projected} {
		size := run.LLMSnapshots[0].ContextSize
		if size.TotalBytes != 64000 || size.BudgetBytes != 0 || size.OverBudget || size.Blocks[0].Items != 2 {
			t.Fatal(size)
		}
		got := BuildRunMetrics(run, time.Now()).Context
		if got.TotalBytes != 64000 || got.HugePacks != 0 {
			t.Fatal(got)
		}
	}
	pack["manifest"] = "corrupt"
	mixed := MetricRunFromRow(runToRow(RunRecord{Run: 26, LLMSnapshots: []LLMSnapshot{snap, {Model: "second"}}}))
	if len(mixed.LLMSnapshots) != 2 || mixed.LLMSnapshots[1].Model != "second" {
		t.Fatal("lost unrelated model usage")
	}
	for _, v := range []any{"123", -50, 2.2, 1e70, nil} {
		if size, _ := MetricsFromContextPack(map[string]any{"contextBytes": v}); size.TotalBytes != 0 {
			t.Fatal(v)
		}
	}
}
