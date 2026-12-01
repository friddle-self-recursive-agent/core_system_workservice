package approvaldiff

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestApprovalJudgeDocName(t *testing.T) {
	if got := approvalJudgeDocName(112); got != "inneragent-approval-run112" {
		t.Fatalf("自审批判决文档名不符: %s", got)
	}
	if approvalJudgeDocName(1) == approvalJudgeDocName(2) {
		t.Fatal("不同 run 判决文档名不得碰撞")
	}
}

func TestParseVerdictJSON(t *testing.T) {
	cases := []struct {
		raw       string
		granted   bool
		risk      string
		wantError bool
	}{
		{`{"granted":true,"risk":"low","reason":"测试全绿"}`, true, "low", false},
		{"```json\n{\"granted\":false,\"risk\":\"high\",\"reason\":\"删库\"}\n```", false, "high", false},
		{`{"granted":true,"risk":"???","reason":"x"}`, true, "high", false}, // 词形非法=失败收敛
		{`{"granted":true,"reason":"缺 risk"}`, true, "high", false},
		{`前后散文`, false, "", true},
	}
	for _, c := range cases {
		v, err := parseVerdictJSON(c.raw)
		if (err != nil) != c.wantError {
			t.Errorf("parseVerdictJSON(%q) err=%v wantError=%v", c.raw, err, c.wantError)
			continue
		}
		if err == nil && (v.Granted != c.granted || v.Risk != c.risk) {
			t.Errorf("parseVerdictJSON(%q) = %+v", c.raw, v)
		}
	}
}

func TestParseVerdictDocIdempotentRead(t *testing.T) {
	v := workflow.ApprovalVerdict{Granted: false, Risk: "medium", Reason: "涉及权限"}
	doc := approvalVerdictDoc(workflow.RunRecord{Run: 42}, "Workflow/global/x", approvalJudgeDocName(42),
		workflow.ApprovalPolicy{AutoCriteria: "准则", MaxRiskLevel: "low"}, "escalate", v, "标题: 探针\n正文:\n内容")
	got, ok := parseVerdictDoc(doc)
	if !ok || got.Granted || got.Risk != "medium" || !strings.Contains(got.Reason, "涉及权限") {
		t.Fatalf("幂等回读不符: ok=%v v=%+v\ndoc=%s", ok, got, doc)
	}
	if !strings.Contains(doc, "subject: |") || !strings.Contains(doc, "标题: 探针") {
		t.Fatalf("判决文档应带被审物 subject 块（人审兜底信息面——2026-11-28 用户裁定）:\n%s", doc)
	}
}

func TestGhIssueSubjectAndReadSubject(t *testing.T) {
	// repo#n 词形解析：非法词形返回空串走 readBase/占位（真实拉取走网络，单测只验词形分派与占位兜底）。
	g := &Generator{}
	if s := g.ghIssueSubject(context.Background(), "bad-format"); s != "" {
		t.Fatalf("非 name#n 词形应返回空串走 readBase/占位: %q", s)
	}
	// 非对象、非 issue 词形 → 占位词形（不冒充空串——2026-11-28「待批内容为空」缺陷锚）。
	if s := g.readSubject(context.Background(), "NoSuch/none/x"); s == "" {
		t.Fatal("被审物不可读应有显式占位")
	}
}

// TestParseVerdictJSONCriteria 六判据逐项词形解析（R-ENG-10 / workservice #46）：
// 六键归一（全称同义）、非法词形失败收敛为「不确定」、非判据键丢弃。
func TestParseVerdictJSONCriteria(t *testing.T) {
	raw := `{"granted":true,"risk":"low","reason":"六项过","criteria":` +
		`{"完善":"满足","解耦":"不通过","可自动化运行":"满足","可用":"yes",` +
		`"可扩展":"??","以人为本":"满足","界面设计以人为本":"满足","杂项":"满足"}}`
	v, err := parseVerdictJSON(raw)
	if err != nil {
		t.Fatalf("parseVerdictJSON err=%v", err)
	}
	want := map[string]string{
		"完善": "满足", "解耦": "不满足", "可自动化运行": "满足",
		"可用": "满足", "可扩展": "不确定", "以人为本": "满足",
	}
	for k, w := range want {
		if v.Criteria[k] != w {
			t.Errorf("criteria[%q]=%q，期望 %q", k, v.Criteria[k], w)
		}
	}
	if len(v.Criteria) != len(want) {
		t.Fatalf("criteria 键数=%d，期望 %d（非判据键须丢弃）: %v", len(v.Criteria), len(want), v.Criteria)
	}
}

// TestApprovalVerdictDocSixCriteria 判决 DocumentDiff 可见六判据逐项判定 + 权威源引用，
// 且不复制判据释义全文（防双源漂移）。
func TestApprovalVerdictDocSixCriteria(t *testing.T) {
	v := workflow.ApprovalVerdict{Granted: true, Risk: "low", Reason: "全绿", Criteria: map[string]string{
		"完善": "满足", "解耦": "满足", "可自动化运行": "满足", "可用": "满足", "可扩展": "满足", "以人为本": "满足",
	}}
	doc := approvalVerdictDoc(workflow.RunRecord{Run: 46}, "Workflow/global/doc-apply", approvalJudgeDocName(46),
		workflow.ApprovalPolicy{AutoCriteria: "准则", MaxRiskLevel: "low"}, "approve", v, "标题")
	for _, k := range sixCriteriaKeys {
		if !strings.Contains(doc, k+" | ") {
			t.Errorf("判决文档缺六判据逐项判定行 %q:\n%s", k, doc)
		}
	}
	if !strings.Contains(doc, criteriaRuleRef) {
		t.Fatalf("判决文档应引用权威源规则名（不复制全文）:\n%s", doc)
	}
	if strings.Contains(doc, "覆盖该面全场景不缺角") {
		t.Fatal("判决文档复制了 rule_eng 判据全文——双源漂移，应只引用规则名")
	}
	got, ok := parseVerdictDoc(doc)
	if !ok || len(got.Criteria) != len(sixCriteriaKeys) {
		t.Fatalf("六判据幂等回读失败: ok=%v criteria=%v", ok, got.Criteria)
	}
	if got.Criteria["以人为本"] != "满足" {
		t.Fatalf("六判据幂等回读词形错: %v", got.Criteria)
	}
}

// TestParseVerdictDocGrantAndSubjectIsolation 无稿自判的 grant 词形必须可幂等回读；
// subject 正文块里的同名 decision 词形不得污染判决（#229 幂等面收紧）。
func TestParseVerdictDocGrantAndSubjectIsolation(t *testing.T) {
	doc := approvalVerdictDoc(workflow.RunRecord{Run: 229}, "Repository/global/repo", approvalJudgeDocName(229),
		workflow.ApprovalPolicy{AutoCriteria: "准则", MaxRiskLevel: "low"}, "grant",
		workflow.ApprovalVerdict{Granted: true, Risk: "low", Reason: "无稿自判"}, "正文：\n    decision: reject\n    risk: high")
	v, ok := parseVerdictDoc(doc)
	if !ok || !v.Granted || v.Risk != "low" || !strings.Contains(v.Reason, "无稿自判") {
		t.Fatalf("grant 判决应幂等回读且不被 subject 污染: ok=%v v=%+v\n%s", ok, v, doc)
	}
	meta, ok := parseVerdictDocMeta(doc)
	if !ok || meta.Decision != "grant" || meta.Generation != approvalJudgeGeneration {
		t.Fatalf("grant 判决元数据回读不符: ok=%v meta=%+v", ok, meta)
	}
}

// —— #229 判决文档代次/策略指纹/TTL 失效重判 ——

func TestParseVerdictDocMetaAndStale(t *testing.T) {
	policy := workflow.ApprovalPolicy{AutoCriteria: "旧准则", MaxRiskLevel: "low"}
	run := workflow.RunRecord{Run: 229}
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	build := func(decision, risk string, at time.Time, rejudged bool) verdictDocMeta {
		doc := approvalVerdictDocAt(run, "Repository/global/repo", approvalJudgeDocName(run.Run), policy,
			decision, workflow.ApprovalVerdict{Risk: risk, Reason: "测试"}, "subject", at, rejudged)
		meta, ok := parseVerdictDocMeta(doc)
		if !ok {
			t.Fatalf("元数据回读失败:\n%s", doc)
		}
		return meta
	}

	if reason, _ := verdictDocStale(build("escalate", "high", now, false), policy, now); reason != "" {
		t.Fatalf("同代次同策略新鲜 escalate 不应失效: %s", reason)
	}
	if reason, ttl := verdictDocStale(build("escalate", "high", now.Add(-approvalEscalateTTL-time.Second), false), policy, now); reason == "" || !ttl {
		t.Fatalf("超 TTL escalate 应失效且标记 TTL 重判: reason=%q ttl=%v", reason, ttl)
	}
	if reason, _ := verdictDocStale(build("escalate", "high", now.Add(-2*time.Hour), true), policy, now); reason != "" {
		t.Fatalf("已 TTL 重判过的 escalate 不应再重判: %s", reason)
	}
	if reason, ttl := verdictDocStale(build("escalate", "unknown", now, false), policy, now); reason == "" || ttl {
		t.Fatalf("risk=unknown 兜底稿应失效重判（非 TTL 重判）: reason=%q ttl=%v", reason, ttl)
	}

	staleGen := build("escalate", "high", now, false)
	staleGen.Generation = "2026-11-01.1"
	if reason, _ := verdictDocStale(staleGen, policy, now); reason == "" {
		t.Fatal("旧规则代次判决应失效重判")
	}
	if reason, _ := verdictDocStale(build("escalate", "high", now, false),
		workflow.ApprovalPolicy{AutoCriteria: "新准则", MaxRiskLevel: "high"}, now); reason == "" {
		t.Fatal("审批策略变化后旧判决应失效重判")
	}
}

func TestJudgeApprovalRejudgesOldGenerationEscalate(t *testing.T) {
	repo := newPlanRepoStub()
	g := &Generator{Repo: repo, Drafts: draft.NewStore(nil), Logf: func(string, ...any) {}}
	run := workflow.RunRecord{Run: 229, Involved: "Repository/global/repo"}
	policy := workflow.ApprovalPolicy{AutoCriteria: "旧准则", MaxRiskLevel: "low"}
	docName := approvalJudgeDocName(run.Run)
	old := approvalVerdictDocAt(run, run.Involved, docName, policy, "escalate",
		workflow.ApprovalVerdict{Risk: "unknown", Reason: "旧代次 escalate"}, "旧被审物", time.Now().Add(-2*time.Hour), false)
	old = strings.Replace(old, "judgeGeneration: "+approvalJudgeGeneration, "judgeGeneration: 2026-11-01.1", 1)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "DocumentDiff", Scope: "global", Name: docName, Content: []byte(old),
	}, "workflow-engine", "test-seed"); err != nil {
		t.Fatalf("种旧判决失败: %v", err)
	}

	v, err := g.JudgeApproval(run, policy, run.Involved)
	if err != nil {
		t.Fatalf("旧代次 escalate 应自动重判放行（无稿闸），err=%v", err)
	}
	if !v.Granted || !v.SelfJudged || v.Risk != "low" {
		t.Fatalf("旧代次 escalate 应重判为无稿自判放行: %+v", v)
	}
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", docName)
	if err != nil {
		t.Fatalf("重判后判决文档应存在: %v", err)
	}
	if !strings.Contains(string(obj.Content), "decision: grant") ||
		!strings.Contains(string(obj.Content), "judgeGeneration: "+approvalJudgeGeneration) {
		t.Fatalf("重判后判决文档应刷新为当前代次 grant:\n%s", obj.Content)
	}

	// 同 run 再来一次：新判决同代次同策略=幂等回读，不重复调 LLM/不改写。
	v2, err := g.JudgeApproval(run, policy, run.Involved)
	if err != nil || !v2.Granted || v2.Risk != "low" {
		t.Fatalf("同代次新判决应幂等回读: v=%+v err=%v", v2, err)
	}
}

// TestJudgeApprovalRejudgesLegacyVerdictWithoutGeneration 复现 #229 生产旧稿词形：修复前
// writeFallbackVerdict 落库的判决文档没有 judgeGeneration/policyFingerprint/judgedAt/rejudged
// 元数据（run 1026/1034/1035 的 decision=escalate/risk=unknown 即此形状）。自动重判拍必须判
// 其过期并重判，不能按 docName 幂等原样返回把 run 永久钉在 AwaitingApproval。
func TestJudgeApprovalRejudgesLegacyVerdictWithoutGeneration(t *testing.T) {
	repo := newPlanRepoStub()
	g := &Generator{Repo: repo, Drafts: draft.NewStore(nil), Logf: func(string, ...any) {}}
	run := workflow.RunRecord{Run: 1026, Involved: "Repository/global/core_system_workservice"}
	policy := workflow.ApprovalPolicy{AutoCriteria: "准则", MaxRiskLevel: "low"}
	docName := approvalJudgeDocName(run.Run)
	// 逐字复刻 c13d477 的兜底稿词形（无任何代次元数据）。
	legacy := "apiVersion: core/v1\nkind: DocumentDiff\nmetadata:\n  name: " + docName +
		"\n  scope: global\n  labels: {core/origin: workflow-engine}\nspec:\n  target: \"" + run.Involved +
		"\"\n  run: 1026\n  agent: ops_core_inner_agent\n  decision: escalate\n  risk: unknown\n" +
		"  reason: \"判决未产出（no draft）——回退人审，本次无自动判定依据\"\n" +
		"  verdict: |\n    判决缺席：审批判决 agent 未产出有效判决（原因见 reason）。\n    人审请直接看计划项与 diff 证据；本条不冒充自动判定。\n"
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "DocumentDiff", Scope: "global", Name: docName, Content: []byte(legacy),
	}, "workflow-engine", "test-seed"); err != nil {
		t.Fatalf("种旧稿失败: %v", err)
	}

	if stale, reason := g.ApprovalVerdictStale(run, policy); !stale {
		t.Fatalf("无代次元数据的旧稿应判过期（自动重判拍才会派发）: reason=%q", reason)
	}
	v, err := g.JudgeApproval(run, policy, run.Involved)
	if err != nil {
		t.Fatalf("旧稿应自动重判放行（无稿闸），err=%v", err)
	}
	if !v.Granted || v.Risk != "low" {
		t.Fatalf("旧 escalate/unknown 旧稿应重判为放行: %+v", v)
	}
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", docName)
	if err != nil {
		t.Fatalf("重判后判决文档应存在: %v", err)
	}
	for _, want := range []string{
		"decision: grant",
		"judgeGeneration: " + approvalJudgeGeneration,
		"policyFingerprint: " + approvalPolicyFingerprint(policy),
	} {
		if !strings.Contains(string(obj.Content), want) {
			t.Fatalf("重判后文档缺 %q:\n%s", want, obj.Content)
		}
	}
	if stale, _ := g.ApprovalVerdictStale(run, policy); stale {
		t.Fatal("重判后的新代次放行判决不应再判过期（防每拍重复派发）")
	}
}

func TestJudgeApprovalEscalateTTLRejudgeOnce(t *testing.T) {
	repo := newPlanRepoStub()
	g := &Generator{Repo: repo, Drafts: draft.NewStore(nil), Logf: func(string, ...any) {}}
	policy := workflow.ApprovalPolicy{AutoCriteria: "准则", MaxRiskLevel: "low"}

	// run 231：超 TTL 且未重判过 → 重判一次并落 rejudged=true。
	run := workflow.RunRecord{Run: 231, Involved: "Repository/global/repo"}
	docName := approvalJudgeDocName(run.Run)
	doc := approvalVerdictDocAt(run, run.Involved, docName, policy, "escalate",
		workflow.ApprovalVerdict{Risk: "high", Reason: "旧 escalate"}, "旧被审物", time.Now().Add(-2*time.Hour), false)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "DocumentDiff", Scope: "global", Name: docName, Content: []byte(doc),
	}, "workflow-engine", "test-seed"); err != nil {
		t.Fatalf("种 escalate 判决失败: %v", err)
	}
	if v, err := g.JudgeApproval(run, policy, run.Involved); err != nil || !v.Granted {
		t.Fatalf("超 TTL escalate 应重判放行: v=%+v err=%v", v, err)
	}
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", docName)
	if err != nil {
		t.Fatalf("重判后判决文档应存在: %v", err)
	}
	if !strings.Contains(string(obj.Content), "rejudged: true") {
		t.Fatalf("TTL 重判后的文档应标记 rejudged=true:\n%s", obj.Content)
	}

	// run 232：同一代次已 rejudged=true 的 escalate → 不再重判（等人工）。
	run2 := workflow.RunRecord{Run: 232, Involved: "Repository/global/repo"}
	docName2 := approvalJudgeDocName(run2.Run)
	doc2 := approvalVerdictDocAt(run2, run2.Involved, docName2, policy, "escalate",
		workflow.ApprovalVerdict{Risk: "high", Reason: "已重判仍 escalate"}, "被审物", time.Now().Add(-2*time.Hour), true)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "DocumentDiff", Scope: "global", Name: docName2, Content: []byte(doc2),
	}, "workflow-engine", "test-seed"); err != nil {
		t.Fatalf("种已重判 escalate 失败: %v", err)
	}
	v, err := g.JudgeApproval(run2, policy, run2.Involved)
	if err != nil || v.Granted || v.Risk != "high" {
		t.Fatalf("已重判过的 escalate 应原样返回等人工: v=%+v err=%v", v, err)
	}
	obj2, err := repo.Get(context.Background(), "DocumentDiff", "global", docName2)
	if err != nil || !strings.Contains(string(obj2.Content), "decision: escalate") {
		t.Fatalf("已重判过的 escalate 文档不应被改写: err=%v\n%s", err, obj2.Content)
	}
}

func TestJudgeApprovalPolicyChangeRejudges(t *testing.T) {
	repo := newPlanRepoStub()
	g := &Generator{Repo: repo, Drafts: draft.NewStore(nil), Logf: func(string, ...any) {}}
	run := workflow.RunRecord{Run: 233, Involved: "Repository/global/repo"}
	docName := approvalJudgeDocName(run.Run)
	oldPolicy := workflow.ApprovalPolicy{AutoCriteria: "旧准则", MaxRiskLevel: "low"}
	newPolicy := workflow.ApprovalPolicy{AutoCriteria: "新准则：文档改动自动通过", MaxRiskLevel: "high"}
	doc := approvalVerdictDocAt(run, run.Involved, docName, oldPolicy, "escalate",
		workflow.ApprovalVerdict{Risk: "high", Reason: "旧策略 escalate"}, "被审物", time.Now(), false)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "DocumentDiff", Scope: "global", Name: docName, Content: []byte(doc),
	}, "workflow-engine", "test-seed"); err != nil {
		t.Fatalf("种旧策略判决失败: %v", err)
	}
	if v, err := g.JudgeApproval(run, newPolicy, run.Involved); err != nil || !v.Granted {
		t.Fatalf("策略变化后旧 escalate 应失效重判放行: v=%+v err=%v", v, err)
	}
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", docName)
	if err != nil {
		t.Fatalf("重判后判决文档应存在: %v", err)
	}
	if !strings.Contains(string(obj.Content), "policyFingerprint: "+approvalPolicyFingerprint(newPolicy)) {
		t.Fatalf("重判后文档应落新策略指纹:\n%s", obj.Content)
	}
}

// TestApprovalVerdictStaleCheck 自动重判拍的只读判据：文档缺席/旧代次=stale；
// 当前代次同策略（含已 TTL 重判过的 escalate）=不 stale（存量清账不重复挂卡）。
func TestApprovalVerdictStaleCheck(t *testing.T) {
	repo := newPlanRepoStub()
	g := &Generator{Repo: repo, Logf: func(string, ...any) {}}
	run := workflow.RunRecord{Run: 234, Involved: "Repository/global/repo"}
	policy := workflow.ApprovalPolicy{AutoCriteria: "准则", MaxRiskLevel: "low"}

	if stale, reason := g.ApprovalVerdictStale(run, policy); !stale || reason == "" {
		t.Fatalf("判决文档缺席应判 stale（缺失不能当终判）: stale=%v reason=%q", stale, reason)
	}

	doc := approvalVerdictDocAt(run, run.Involved, approvalJudgeDocName(run.Run), policy, "escalate",
		workflow.ApprovalVerdict{Risk: "high", Reason: "当前代次 escalate"}, "被审物", time.Now(), false)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "DocumentDiff", Scope: "global", Name: approvalJudgeDocName(run.Run), Content: []byte(doc),
	}, "workflow-engine", "test-seed"); err != nil {
		t.Fatalf("种当前判决失败: %v", err)
	}
	if stale, reason := g.ApprovalVerdictStale(run, policy); stale {
		t.Fatalf("当前代次同策略新鲜判决不应 stale: reason=%q", reason)
	}

	old := strings.Replace(doc, "judgeGeneration: "+approvalJudgeGeneration, "judgeGeneration: 2026-11-01.1", 1)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "DocumentDiff", Scope: "global", Name: approvalJudgeDocName(run.Run), Content: []byte(old),
	}, "workflow-engine", "test-seed"); err != nil {
		t.Fatalf("种旧代次判决失败: %v", err)
	}
	if stale, _ := g.ApprovalVerdictStale(run, policy); !stale {
		t.Fatal("旧代次判决应判 stale（自动重判）")
	}
}

// TestFallbackVerdictRejudgedOnce 判决持续失败时兜底稿只重判一次：首次无稿落
// rejudged=false（下拍允许重判），再次失败覆盖旧 escalate 时落 rejudged=true，
// 自动重判拍不再每 5min 重复调 LLM（#229 TTL 重判一次口径）。
func TestFallbackVerdictRejudgedOnce(t *testing.T) {
	repo := newPlanRepoStub()
	g := &Generator{Repo: repo, Logf: func(string, ...any) {}}
	run := workflow.RunRecord{Run: 235, Involved: "Repository/global/repo"}
	policy := workflow.ApprovalPolicy{AutoCriteria: "准则", MaxRiskLevel: "low"}
	docName := approvalJudgeDocName(run.Run)

	g.writeFallbackVerdict(context.Background(), docName, run, run.Involved, policy, "首次失败")
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", docName)
	if err != nil {
		t.Fatalf("兜底稿应落库: %v", err)
	}
	meta, ok := parseVerdictDocMeta(string(obj.Content))
	if !ok || meta.Decision != "escalate" || meta.Risk != "unknown" || meta.Rejudged {
		t.Fatalf("首次兜底稿词形不符: ok=%v meta=%+v", ok, meta)
	}
	if reason, _ := verdictDocStale(meta, policy, time.Now()); reason == "" {
		t.Fatal("首次 unknown 兜底稿应允许重判")
	}

	g.writeFallbackVerdict(context.Background(), docName, run, run.Involved, policy, "再次失败")
	obj, err = repo.Get(context.Background(), "DocumentDiff", "global", docName)
	if err != nil {
		t.Fatalf("二次兜底稿应落库: %v", err)
	}
	meta, ok = parseVerdictDocMeta(string(obj.Content))
	if !ok || !meta.Rejudged {
		t.Fatalf("再次失败应落 rejudged=true（每代次只重判一次）: ok=%v meta=%+v\n%s", ok, meta, obj.Content)
	}
	if reason, _ := verdictDocStale(meta, policy, time.Now()); reason != "" {
		t.Fatalf("rejudged=true 兜底稿不应再触发重判: %s", reason)
	}
	if stale, _ := g.ApprovalVerdictStale(run, policy); stale {
		t.Fatal("自动重判拍不应再派发已重判过的失败兜底稿")
	}
}
