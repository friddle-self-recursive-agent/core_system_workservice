// verifyretry_budget_test.go —— verify-retry 死循环治理（131 线上形态：runs 25342/… 恒卡
// Verifying，errorFindings 恒 4）三条判据锚：
//  1. findings 明细随 retry-develop 下发（briefing 携 rule/file:line/message——修复会话知道修什么）；
//  2. maxVerifyRetries 预算：同一 error finding 集合连续 N 拍不收敛 → run failed +
//     Escalate（history 行 verify-budget），不无限重审重修；
//  3. 集合变化=修复有进展 → 预算清零重计（不误杀正常迭代）。
package workflow

import (
	"strings"
	"testing"
)

func verifyRetryRun() *RunRecord {
	return &RunRecord{
		Run: 25342, Workflow: "builtin-devops-core", Phase: "Verifying", Status: RunRunning,
		Verification: VerificationView{Mode: "code", OnFail: "retry-develop", MaxRetryLoops: 99},
		Transitions: []TransitionRow{
			{From: "Verifying", On: "advance", To: "Deploying"},
			{From: "Verifying", On: EdgeRetryDevelop, To: "Executing"},
		},
	}
}

func sameVerdict() VerifyVerdict {
	return VerifyVerdict{
		OK: false, AuditID: "audit-X", ErrorFindings: 4,
		Note: "卡 Verify：error findings=4 unbound=0",
		Findings: []VerifyFinding{
			{Rule: "R-PUB-1", Severity: "error", File: "/repo/docs/a.md", Line: 3, Message: "PII: 手机号"},
			{Rule: "R-DOC-6", Severity: "error", File: "/repo/docs/b.md", Message: "metadata 缺失"},
			{Rule: "R-DOC-8", Severity: "error", File: "/repo/scheme.yaml", Message: "镜像漂移"},
			{Rule: "R-ENG-7", Severity: "error", File: "/repo/internal/big.go", Line: 1, Message: "文件超行数上限"},
		},
	}
}

// Test1FindingsDetailInRetryBriefing retry-develop briefing 携 findings 明细（修什么可判）。
func Test1FindingsDetailInRetryBriefing(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	run := verifyRetryRun()
	var spawnQ []spawnReq
	var escQ []escalateNote
	if !r.handleVerifyFailureLocked(run, sameVerdict(), &spawnQ, &escQ) {
		t.Fatal("retry-develop 回退应发生（LoopCount 未耗尽且声明表有边）")
	}
	if run.Retry.LoopCount != 1 {
		t.Fatalf("LoopCount 应计 1，得 %d", run.Retry.LoopCount)
	}
	if len(run.History) == 0 {
		t.Fatal("缺迁移轨迹行")
	}
	last := run.History[len(run.History)-1]
	if last.On != EdgeRetryDevelop {
		t.Fatalf("轨迹行 on 应=retry-develop，得 %q", last.On)
	}
	for _, want := range []string{"R-PUB-1", "/repo/docs/a.md:3", "PII"} {
		if !strings.Contains(last.Note, want) {
			t.Fatalf("briefing 应含 findings 明细 %q，得 %q", want, last.Note)
		}
	}
	if run.Verify == nil || len(run.Verify.Findings) != 4 {
		t.Fatalf("判定（含 findings 明细）应随 run 留痕，得 %+v", run.Verify)
	}
	// 明细投影面：FindingLines 服务装配层 briefing 载荷（verifyFindings 键）。
	if lines := run.Verify.FindingLines(8); len(lines) != 4 || !strings.Contains(lines[0], "R-PUB-1") {
		t.Fatalf("FindingLines 投影不符，得 %v", lines)
	}
}

// Test2VerifyBudgetFailsAfterNCycles 同一 finding 集合连续 maxVerifyRetries 拍 → failed +
// verify-budget 行 + Escalate（携带 findings 摘要），不再回退。
func Test2VerifyBudgetFailsAfterNCycles(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	run := verifyRetryRun()
	run.Verification.MaxVerifyRetries = 3
	var escQ []escalateNote
	for i := 1; i <= 3; i++ {
		var sq []spawnReq
		if run.Status == RunFailed {
			t.Fatalf("第 %d 拍前不应已终态", i)
		}
		run.Phase = "Verifying" // 回退落点的既有迁移不改判定输入（本测只锚预算判定本身）
		r.handleVerifyFailureLocked(run, sameVerdict(), &sq, &escQ)
	}
	if run.Status != RunFailed {
		t.Fatalf("同集合连续 3 拍后应 failed（预算=3），得 %s/%s", run.Status, run.SuspendWhy)
	}
	var sawBudget bool
	for _, h := range run.History {
		if h.On == "verify-budget" {
			sawBudget = true
			if !strings.Contains(h.Note, "verify-retry 预算超限") || !strings.Contains(h.Note, "R-PUB-1") {
				t.Fatalf("verify-budget 行应携预算因由+findings 摘要，得 %q", h.Note)
			}
		}
	}
	if !sawBudget {
		t.Fatalf("缺 verify-budget 轨迹行，得 %+v", run.History)
	}
	if len(escQ) == 0 {
		t.Fatalf("预算超限应升级上报，escQ=%d", len(escQ))
	}
	if !strings.Contains(escQ[0].reason, "maxVerifyRetries=3") {
		t.Fatalf("Escalate 因由应携预算声明，得 %q", escQ[0].reason)
	}
}

// Test3BudgetResetsOnFindingsChange finding 集合变化=修复有进展 → 预算清零重计不误杀。
func Test3BudgetResetsOnFindingsChange(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	run := verifyRetryRun()
	run.Verification.MaxVerifyRetries = 3
	var escQ []escalateNote
	v := sameVerdict()
	// 两拍同集合（预算计 2）
	for i := 0; i < 2; i++ {
		var sq []spawnReq
		run.Phase = "Verifying"
		r.handleVerifyFailureLocked(run, v, &sq, &escQ)
	}
	if run.Retry.VerifyRetries != 2 {
		t.Fatalf("同集合两拍应计 2，得 %d", run.Retry.VerifyRetries)
	}
	// 第三拍集合缩小（修掉 2 条）——有进展：预算清零重计，run 不终态
	v.Findings = v.Findings[:2]
	v.ErrorFindings = 2
	var sq []spawnReq
	run.Phase = "Verifying"
	if r.handleVerifyFailureLocked(run, v, &sq, &escQ) != true {
		t.Fatal("集合变化后仍应走 retry-develop 回退")
	}
	if run.Status == RunFailed {
		t.Fatal("集合变化应清零预算，不得 failed")
	}
	if run.Retry.VerifyRetries != 1 || run.Retry.VerifyFingerprint == "" {
		t.Fatalf("新集合应重计 1 并留指纹，得 %d/%q", run.Retry.VerifyRetries, run.Retry.VerifyFingerprint)
	}
}

// Test4FingerprintStability 指纹口径：同集合同指纹；空 findings 无指纹（纯 unbound 卡不入预算）。
func Test4FingerprintStability(t *testing.T) {
	a, b := sameVerdict(), sameVerdict()
	if a.Fingerprint() == "" || a.Fingerprint() != b.Fingerprint() {
		t.Fatal("同 finding 集合应同指纹")
	}
	c := sameVerdict()
	c.Findings[0].Message = "变化"
	if c.Fingerprint() == a.Fingerprint() {
		t.Fatal("集合内容变化应换指纹")
	}
	onlyWarn := VerifyVerdict{Findings: []VerifyFinding{{Rule: "R-W", Severity: "warn", Message: "w"}}}
	if onlyWarn.Fingerprint() != "" {
		t.Fatal("无 error 级 findings=无指纹（不入预算）")
	}
}

// Test5UnfixableShortCircuit #320 短路收口：同一 findings 集合连续预算拍数完全无变化 →
// 判定不可修复类（VerifyUnfixable=true），收口因由标注「不可修复/非修复完成」（不冒充
// 修复达成），不再发 retry-develop；集合一旦变化标记不残留（新集合重计=修复有进展）。
func Test5UnfixableShortCircuit(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	run := verifyRetryRun()
	run.Verification.MaxVerifyRetries = 3
	var escQ []escalateNote
	v := sameVerdict()
	for i := 0; i < 3; i++ {
		var sq []spawnReq
		run.Phase = "Verifying"
		r.handleVerifyFailureLocked(run, v, &sq, &escQ)
	}
	if !run.Retry.VerifyUnfixable {
		t.Fatal("预算超限收口应置不可修复类标记（VerifyUnfixable=true）")
	}
	if run.Status != RunFailed {
		t.Fatalf("应按既有收口语义落失败终态，得 %s", run.Status)
	}
	var sawClose bool
	for _, h := range run.History {
		if h.On == "verify-budget" {
			sawClose = true
			for _, want := range []string{"不可修复类", "非修复完成", "不再重审"} {
				if !strings.Contains(h.Note, want) {
					t.Fatalf("收口因由应标注 %q（不冒充修复完成），得 %q", want, h.Note)
				}
			}
		}
	}
	if !sawClose {
		t.Fatal("缺 verify-budget 收口轨迹行")
	}
	if !strings.Contains(escQ[len(escQ)-1].reason, "不可修复类") {
		t.Fatalf("Escalate 因由应标注不可修复类，得 %q", escQ[len(escQ)-1].reason)
	}
}

// Test6UnfixableFlagClearsOnFindingsChange 集合变化=修复有进展：不可修复标记清零重计
// （标记只描述「当前卡住的集合」，新集合不得继承旧判定）。
func Test6UnfixableFlagClearsOnFindingsChange(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	run := verifyRetryRun()
	run.Verification.MaxVerifyRetries = 3
	run.Retry.VerifyUnfixable = true // 前一集合已收口过的残留词形
	var escQ []escalateNote
	v := sameVerdict()
	v.Findings = v.Findings[:1] // 修复有进展：集合缩小
	v.ErrorFindings = 1
	var sq []spawnReq
	run.Phase = "Verifying"
	if !r.handleVerifyFailureLocked(run, v, &sq, &escQ) {
		t.Fatal("集合变化后应走 retry-develop 回退")
	}
	if run.Retry.VerifyUnfixable {
		t.Fatal("新集合不得继承不可修复标记")
	}
	if run.Retry.VerifyRetries != 1 {
		t.Fatalf("新集合应重计 1，得 %d", run.Retry.VerifyRetries)
	}
}
