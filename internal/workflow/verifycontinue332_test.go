package workflow

import "testing"

// TestSessionContinuation332 issue #332 提速第二招钉面：verify-retry 第 ≥2 拍出续接
// 词形+前会话锚；首拍/零翻转路径不出词。
func TestSessionContinuation332(t *testing.T) {
	// 首拍重修（LoopCount=1）：无上下文可续——零翻转。
	run := RunRecord{Run: 7, SessionID: "sess-1"}
	if _, _, ok := SessionContinuation(run); ok {
		t.Fatalf("LoopCount=1 不应出续接词形（首拍无前拍上下文）")
	}
	// 第 2 拍：词形+锚齐出。
	run.Retry.LoopCount = 2
	word, sid, ok := SessionContinuation(run)
	if !ok || word != SessionContinueWord || sid != "sess-1" {
		t.Fatalf("LoopCount=2 续接判定错: word=%q sid=%q ok=%v", word, sid, ok)
	}
	// 第 3 拍同词形（3 拍重审链 ≤4m 的达成面——第 2/3 拍都续接）。
	run.Retry.LoopCount = 3
	if w, _, ok2 := SessionContinuation(run); !ok2 || w != SessionContinueWord {
		t.Fatalf("LoopCount=3 续接判定错")
	}
	// briefing 词形拼装：第 2 轮 brief 带续接词；第 1 轮不带。
	if s := retryBriefWithContinuation(2, run); s == "" || !contains(s, SessionContinueWord) {
		t.Fatalf("第 2 轮 brief 缺续接词形: %q", s)
	}
	if s := retryBriefWithContinuation(1, run); s != "" {
		t.Fatalf("第 1 轮 brief 不应带续接词形: %q", s)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// TestLintFirstAcceptance332 issue #332 提速第一招钉面：gate 已留 findings → acceptance
// 复核范围词形=lint 盲区+findings 行随载荷；run.Verify nil=零翻转。
func TestLintFirstAcceptance332(t *testing.T) {
	run := RunRecord{Run: 9}
	if scope, fs := LintFirstAcceptance(run); scope != "" || fs != nil {
		t.Fatalf("未过 gate 的 run 不应出验收范围词形: %q %v", scope, fs)
	}
	run.Verify = &VerifyVerdict{OK: false, ErrorFindings: 1, Findings: []VerifyFinding{
		{Rule: "R-PUB-1", Severity: "error", File: "a.md", Line: 3, Message: "含敏感词"},
	}}
	scope, fs := LintFirstAcceptance(run)
	if scope != AcceptanceScopeLintFirst {
		t.Fatalf("scope = %q, want %q", scope, AcceptanceScopeLintFirst)
	}
	if len(fs) != 1 || !contains(fs[0], "R-PUB-1") {
		t.Fatalf("lint findings 行随载荷错: %v", fs)
	}
}
