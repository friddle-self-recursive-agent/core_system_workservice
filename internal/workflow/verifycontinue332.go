// verifycontinue332.go —— verify 提速两词形（issue #332）：
//
//   - SessionContinuation：verify-retry 第 2/3 拍会话续接锚——同 run 的修复/验收会话
//     续接前拍上下文而非新 spawn（拍间上下文复用）。装配层（service 桥）把词形随载荷
//     派发，宿主 spawn 面按「resume 前会话」执行；LoopCount<2 或无前会话锚=零翻转
//     （首拍本就无上下文可续）。
//   - AcceptanceScopeLintFirst：lint 先行装配顺序词形——verify gate（秒级 lint/静态
//     脚本先行）已出 findings 时，acceptance LLM 会话的复核范围收敛为「lint 盲区+人工
//     视角」，不再全文重审（lint findings 随 briefing 同载荷派发）。
package workflow

import "strconv"

// SessionContinueWord / AcceptanceScopeLintFirst 载荷词形常量（派发面与宿主 spawn 面
// 共用词表；宿主按词形路由，不猜字符串）。
const (
	// SessionContinueWord 续接词形：宿主复用前拍会话上下文继续，不新开任务。
	SessionContinueWord = "resume-previous-session"
	// AcceptanceScopeLintFirst 验收范围词形：只复核 lint 盲区+人工视角，不全文重审。
	AcceptanceScopeLintFirst = "lint-first-blindspots"
)

// SessionContinuation verify-retry 会话续接判定（#332 提速第二招）：
//   - ok=true：本拍是该 run 第 ≥2 拍重修（Retry.LoopCount≥2）且历史有会话锚可续——
//     返回续接词形 + 前会话锚（RunRecord.SessionID；空锚=词形仍真但续接落宿主侧记忆）。
//   - ok=false：首拍重修/非重修拍——零翻转（既有新 spawn 通路原样）。
func SessionContinuation(run RunRecord) (word, sessionID string, ok bool) {
	if run.Retry.LoopCount < 2 {
		return "", "", false
	}
	return SessionContinueWord, run.SessionID, true
}

// LintFirstAcceptance lint 先行验收范围判定（#332 提速第一招装配词形）：
// verify gate 已留有 findings（run.Verify 非 nil 且有明细行）→ acceptance 复核范围=
// lint 盲区；返回词形与随载荷 findings 行集（≤8 条，FindingsSummary 同截断口径）。
// run.Verify nil（未过 gate/未装配）=零翻转。
func LintFirstAcceptance(run RunRecord) (scope string, findings []string) {
	if run.Verify == nil || len(run.Verify.Findings) == 0 {
		return "", nil
	}
	return AcceptanceScopeLintFirst, run.Verify.FindingLines(8)
}

// retryBrief #332 增补：第 ≥2 轮重修带续接词形——修复会话知道「续接前轮上下文增量修」
// 而不是把任务从头重做一遍（拍间无复用=3×(spawn+会话) 串行的直接病灶）。
func retryBriefWithContinuation(loop int, run RunRecord) string {
	if loop < 2 {
		return ""
	}
	word, sid, ok := SessionContinuation(run)
	if !ok {
		return ""
	}
	s := "会话续接：" + word + "（第 " + strconv.Itoa(loop) + " 轮重修——续接前拍会话上下文增量修复，不重开任务）"
	if sid != "" {
		s += " 前会话锚=" + sid
	}
	return s
}
