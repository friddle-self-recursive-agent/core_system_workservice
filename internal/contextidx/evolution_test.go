package contextidx

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// w4_ 前缀避让 web 测试命名空间：本文件专验 BUG-006 w_div/Δ_emp/归因投影。

func edgeRuleObject(level string, importance int) *repository.Object {
	return &repository.Object{
		Kind: "Rule", Scope: "global", Name: "edge-doc",
		Content: []byte("apiVersion: core/v1\nkind: Rule\nmetadata:\n  name: edge-doc\n  scope: global\n  level: " +
			level + "\n  importance: " + itoa(importance) + "\n---\n正文\n"),
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func sameDomainTask(i int) TaskRef {
	return TaskRef{Key: "task-" + itoa(i), Title: "cache 命中率优化样式微调" + itoa(i),
		Tags: []string{"mech:cache", "surface:console"}, Scope: "core/mvp"}
}

func diverseTask(i int) TaskRef {
	return TaskRef{Key: "other-" + itoa(i), Title: []string{"发票对账幂等", "证书轮换审计", "日志归档压缩", "流水线权限复核", "镜像缓存治理"}[i%5],
		Tags:  []string{"domain:finance", "domain:security", "domain:observability"}[i%3 : i%3+1],
		Scope: []string{"billing/prod", "sec/prod", "ops/prod"}[i%3]}
}

func TestW4DiversityDiscountFormula(t *testing.T) {
	e := NewEvolutionState(DefaultHistory, DefaultEmaRetention)
	// 首个任务无历史 → 不打折。
	if w := e.DiversityDiscount(sameDomainTask(1)); w != 1 {
		t.Fatalf("首个任务 w_div 应为 1，实得 %v", w)
	}
	// 同域连续任务：Relevance 高 → w_div 显著小于 1。
	e.Apply([]Attribution{{Task: sameDomainTask(1), Doc: "Rule/global/edge-doc", Kind: AttributionUsedEffective}})
	wHom := e.DiversityDiscount(sameDomainTask(2))
	if wHom > 0.4 {
		t.Fatalf("同域任务 w_div 应 ≤0.4（高相关压折扣），实得 %v", wHom)
	}
	// 跨不同领域低相关任务 → w_div ≥0.7。
	e2 := NewEvolutionState(DefaultHistory, DefaultEmaRetention)
	e2.Apply([]Attribution{{Task: sameDomainTask(1), Doc: "Rule/global/edge-doc", Kind: AttributionUsedEffective}})
	wDiv := e2.DiversityDiscount(diverseTask(2))
	if wDiv < 0.7 {
		t.Fatalf("跨领域任务 w_div 应 ≥0.7，实得 %v", wDiv)
	}
	// 同 Key 重复观测不自比（不会被自己压成 0）。
	e3 := NewEvolutionState(DefaultHistory, DefaultEmaRetention)
	e3.Apply([]Attribution{{Task: sameDomainTask(1), Doc: "Rule/global/edge-doc", Kind: AttributionUsedEffective}})
	if w := e3.DiversityDiscount(sameDomainTask(1)); w != 1 {
		t.Fatalf("同任务重复观测不应自比，实得 %v", w)
	}
}

func TestW4FiveHomogeneousTasksDoNotInflateEdgeDoc(t *testing.T) {
	run := func(tasks func(int) TaskRef) (int, float64) {
		ix := New(nil, nil)
		evo := NewEvolutionState(DefaultHistory, DefaultEmaRetention)
		ix.SetEvolution(evo)
		if !ix.UpdateObject(edgeRuleObject("L4", 30)) {
			t.Fatal("索引更新失败")
		}
		for i := 1; i <= 5; i++ {
			ix.ApplyAttribution([]Attribution{{
				Task: tasks(i), Doc: "Rule/global/edge-doc", Kind: AttributionUsedEffective,
			}})
		}
		d, ok := ix.Get("Rule", "global", "edge-doc")
		if !ok {
			t.Fatal("文档缺席")
		}
		return d.Importance, ix.EmpiricalDelta("Rule/global/edge-doc")
	}
	homImp, homDelta := run(sameDomainTask)
	divImp, divDelta := run(diverseTask)
	// BUG-006 验收①：连续 5 同域任务不得把边缘文档刷到挤占 L0（95）。
	if homImp >= 40 || homDelta > 3 {
		t.Fatalf("同域 5 任务仍刷分: importance=%d Δ_emp=%.2f", homImp, homDelta)
	}
	// 对照：跨领域任务才实质抬升全局 Importance。
	if divDelta < 4 || divImp <= homImp {
		t.Fatalf("跨领域任务应显著抬升: hom=%d/%.2f div=%d/%.2f", homImp, homDelta, divImp, divDelta)
	}
}

func TestW4L0FloorSurvivesNegativeFeedback(t *testing.T) {
	ix := New(nil, nil)
	evo := NewEvolutionState(DefaultHistory, DefaultEmaRetention)
	ix.SetEvolution(evo)
	ix.UpdateObject(edgeRuleObject("L0", 95))
	for i := 1; i <= 8; i++ {
		ix.ApplyAttribution([]Attribution{{
			Task: sameDomainTask(i), Doc: "Rule/global/edge-doc", Kind: AttributionQueriedIrrelevant,
		}})
	}
	d, _ := ix.Get("Rule", "global", "edge-doc")
	if d.Importance < L0Floor || d.Importance > 100 {
		t.Fatalf("L0 刚性保底被负反馈挤出: importance=%d Δ_emp=%.2f", d.Importance, evo.Delta("Rule/global/edge-doc"))
	}
	// humanScore=0 显式评分同样不能挤出 L0。
	h := SynthesizeImportanceWithEmpirical(95, "L0", &[]int{0}[0], -AlphaEmpiricalCap)
	if h < L0Floor {
		t.Fatalf("L0+humanScore=0+负经验项应保底 95，实得 %d", h)
	}
}

func TestW4LocalTagRelevanceDecoupledFromGlobal(t *testing.T) {
	e := NewEvolutionState(DefaultHistory, DefaultEmaRetention)
	doc := "Rule/global/edge-doc"
	task := sameDomainTask(1)

	// Local=true：只升本域 tagRelevance，全局 Δ_emp 零变化。
	e.Apply([]Attribution{{Task: task, Doc: doc, Kind: AttributionUsedEffective, Local: true}})
	if got := e.LocalTagRelevance(doc, "mech:cache"); got != WeightLocalTag {
		t.Fatalf("局部 tagRelevance 应升 %v，实得 %v", WeightLocalTag, got)
	}
	if got := e.Delta(doc); got != 0 {
		t.Fatalf("Local 归因不得进全局 Δ_emp，实得 %v", got)
	}

	// queried_irrelevant 降权本任务 Tag；missed_in_phase1 补打。
	e.Apply([]Attribution{{Task: task, Doc: doc, Kind: AttributionQueriedIrrelevant}})
	if got := e.LocalTagRelevance(doc, "mech:cache"); got != 0 {
		t.Fatalf("无关归因应降权本域 tag，实得 %v", got)
	}
	e.Apply([]Attribution{{Task: task, Doc: doc, Kind: AttributionMissedInPhase1}})
	if got := e.LocalTagRelevance(doc, "surface:console"); got != WeightLocalTag {
		t.Fatalf("漏召回应补打本任务 Tag，实得 %v", got)
	}
}

func TestW4AttributionProjectionStructured(t *testing.T) {
	records := []Attribution{
		{Task: sameDomainTask(1), Doc: "Rule/global/a", Kind: AttributionUsedEffective, Reason: "救场"},
		{Task: sameDomainTask(2), Doc: "Rule/global/b", Kind: AttributionQueriedIrrelevant, Reason: "无关"},
		{Task: sameDomainTask(3), Doc: "Rule/global/c", Kind: AttributionMissedInPhase1, Reason: "首段漏召回"},
		{Task: sameDomainTask(4), Doc: "Rule/global/d", Kind: AttributionKind("invented")}, // 闭合集外不冒充
	}
	rep := ProjectAttributions(records)
	if len(rep.UsedEffective) != 1 || len(rep.QueriedIrrelevant) != 1 || len(rep.MissedInPhase1) != 1 {
		t.Fatalf("三类分桶错: %+v", rep)
	}
	if rep.MissedInPhase1[0].Reason != "首段漏召回" {
		t.Fatalf("归因理由未透传: %+v", rep.MissedInPhase1[0])
	}
	b := rep.JSON()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"used_effective", "queried_irrelevant", "missed_in_phase1"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("JSON 缺归因词形键 %s: %s", k, b)
		}
	}
	if strings.Contains(string(b), "invented") {
		t.Fatalf("闭合集外词形不得投影: %s", b)
	}
}

func TestW4IndexAttributionIncrementalWiring(t *testing.T) {
	ix := New(nil, nil)
	evo := NewEvolutionState(DefaultHistory, DefaultEmaRetention)
	ix.UpdateObject(edgeRuleObject("L3", 40))
	before := ix.Version()

	// 未挂载演化面：只做结构化投影，不冒充落分。
	rep := ix.ApplyAttribution([]Attribution{{Task: diverseTask(1), Doc: "Rule/global/edge-doc", Kind: AttributionUsedEffective}})
	if len(rep.UsedEffective) != 1 || ix.EmpiricalDelta("Rule/global/edge-doc") != 0 || ix.Version() != before {
		t.Fatalf("未挂载时不得落分: v=%d→%d Δ=%v", before, ix.Version(), ix.EmpiricalDelta("Rule/global/edge-doc"))
	}

	ix.SetEvolution(evo)
	v0 := ix.Version()
	ix.ApplyAttribution([]Attribution{{Task: diverseTask(2), Doc: "Rule/global/edge-doc", Kind: AttributionUsedEffective}})
	if ix.Version() <= v0 {
		t.Fatal("归因后索引版本应推进（增量重投影发生）")
	}
	d, _ := ix.Get("Rule", "global", "edge-doc")
	if d.Importance <= 40 {
		t.Fatalf("跨领域归因应抬升 Importance: %d", d.Importance)
	}
	views := ix.Project("", "")
	if len(views) != 1 || views[0].EmpiricalDelta <= 0 {
		t.Fatalf("Project 应投影 Δ_emp: %+v", views)
	}
	if l := ix.LastAttribution(); len(l.UsedEffective) != 1 {
		t.Fatalf("LastAttribution 应返回最近一批: %+v", l)
	}
}
