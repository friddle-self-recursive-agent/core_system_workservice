// nodeverdict353_test.go —— #353 产物面可复盘锚测（判据：仅凭产物能回答「每节点判了什么/
// 依据什么输入/LLM 花了多少 token/重试了几次/为什么」）。
// 锚面：① 响应回填（正文/结束因由/显式缺席因由三词形+幂等+恢复词形）；② finish_reason/
// 正文解析；③ 节点判词落账（同 node×word 覆写+写穿透恢复）；④ verify pass 证据稿
// （绿时 findings 非空+ConditionLines 逐条 ✓）；⑤ usage/finishReason 联合解析。
package workflow

import (
	"strings"
	"testing"
)

func startRun353(t *testing.T, r *RunLog) int64 {
	t.Helper()
	r.StartRun(TriggerRecord{EventID: "e353", Type: "BugReport", Involved: "X/global/y"}, ExecutorBinding{})
	return r.State().Runs[len(r.State().Runs)-1].Run
}

// ① P0：响应正文回填（脱敏+hash）、结束因由在案。
func TestAttachLLMResponseLandsBodyAndFinishReason(t *testing.T) {
	r := NewRunLog(nil)
	runNo := startRun353(t, r)
	if !r.AttachLLMSnapshot(runNo, NewLLMSnapshot("batch-judge", "Analyzing", "judge-issues-batch", "judge", "p", "u", "m", "prov", nil, nil)) {
		t.Fatalf("快照落账失败")
	}
	if !r.AttachLLMResponse(runNo, "batch-judge", "judge",
		"判决正文 token=ghp_abcdefghijklmnopqrstuv", "stop", "") {
		t.Fatalf("响应回填失败")
	}
	snap := r.State().Runs[len(r.State().Runs)-1].LLMSnapshots
	_ = snap
	runs := r.State().Runs
	got := runs[len(runs)-1].LLMSnapshots[len(runs[len(runs)-1].LLMSnapshots)-1]
	if got.Response == "" || strings.Contains(got.Response, "ghp_abcdefghijklmnopqrstuv") {
		t.Fatalf("响应正文脱敏失败：%q", got.Response)
	}
	if len(got.ResponseHash) != 64 || got.ResponseAbsent != "" || got.FinishReason != "stop" {
		t.Fatalf("响应面词形不符：hash=%q absent=%q finish=%q", got.ResponseHash, got.ResponseAbsent, got.FinishReason)
	}
	// 幂等：已收口快照的正文不被失败词形覆盖。
	if r.AttachLLMResponse(runNo, "batch-judge", "judge", "", "", "调用失败——第二次") {
		t.Fatalf("已收口快照不应被失败词形覆盖")
	}
	runs2 := r.State().Runs
	if runs2[len(runs2)-1].LLMSnapshots[len(runs2[len(runs2)-1].LLMSnapshots)-1].ResponseAbsent != "" {
		t.Fatalf("正文被失败词形污染")
	}
	// 恢复词形：nodeVerdicts/响应面随 run 行往返不丢。
	back := runFromRow(runToRow(r.State().Runs[len(r.State().Runs)-1]))
	bg := back.LLMSnapshots[len(back.LLMSnapshots)-1]
	if bg.Response == "" || bg.FinishReason != "stop" {
		t.Fatalf("恢复丢响应面：%+v", bg)
	}
}

// ① P0：显式缺席因由词形（守卫重试后成功正文覆盖临时缺席——终态真相优先）。
func TestAttachLLMResponseAbsentWhyThenSuccessOverrides(t *testing.T) {
	r := NewRunLog(nil)
	runNo := startRun353(t, r)
	r.AttachLLMSnapshot(runNo, NewLLMSnapshot("verify-acceptance", "Verifying", "acceptance", "inner", "p", "", "m", "prov", nil, nil))
	if !r.AttachLLMResponse(runNo, "verify-acceptance", "inner", "", "", "调用失败——attempt=1 超时") {
		t.Fatalf("缺席因由落账失败")
	}
	got := r.State().Runs[len(r.State().Runs)-1].LLMSnapshots
	last := got[len(got)-1]
	if last.ResponseAbsent == "" || last.Response != "" {
		t.Fatalf("缺席词形不符：%+v", last)
	}
	// 重试成功=正文覆盖缺席词形。
	if !r.AttachLLMResponse(runNo, "verify-acceptance", "inner", "验收通过", "stop", "") {
		t.Fatalf("重试正文回填失败")
	}
	got2 := r.State().Runs[len(r.State().Runs)-1].LLMSnapshots
	last2 := got2[len(got2)-1]
	if last2.Response != "验收通过" || last2.ResponseAbsent != "" || last2.FinishReason != "stop" {
		t.Fatalf("终态真相未胜出：%+v", last2)
	}
	// 三面全空=零动作。
	if r.AttachLLMResponse(runNo, "verify-acceptance", "inner", "", "", "") {
		t.Fatalf("三面全空应零动作")
	}
}

// ② finish_reason/正文解析（choices[0]；缺席=空串不编造）。
func TestFinishReasonAndReplyFromBody(t *testing.T) {
	body := []byte(`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	if fr := FinishReasonFromResponseBody(body); fr != "stop" {
		t.Fatalf("finish_reason 解析失败：%q", fr)
	}
	if reply := ReplyFromResponseBody(body); reply != "ok" {
		t.Fatalf("正文解析失败：%q", reply)
	}
	// reasoning 兜底词形。
	rb := []byte(`{"choices":[{"message":{"content":"","reasoning_content":"思考链"},"finish_reason":"length"}]}`)
	if fr := FinishReasonFromResponseBody(rb); fr != "length" {
		t.Fatalf("finish_reason=length 解析失败：%q", fr)
	}
	if reply := ReplyFromResponseBody(rb); reply != "思考链" {
		t.Fatalf("reasoning 兜底失败：%q", reply)
	}
	if fr := FinishReasonFromResponseBody([]byte(`{}`)); fr != "" {
		t.Fatalf("缺席应空串：%q", fr)
	}
	if reply := ReplyFromResponseBody(nil); reply != "" {
		t.Fatalf("空 body 应空串：%q", reply)
	}
}

// ③ P1：节点判词落账（landNodeVerdict 锁内词形+RecordNodeVerdict 外部口+同 node×word 覆写）。
func TestNodeVerdictLandsAndRoundTrips(t *testing.T) {
	r := NewRunLog(nil)
	runNo := startRun353(t, r)
	if !r.RecordNodeVerdict(runNo, NodeVerdict{Node: "verify-acceptance", Word: "verify-blocked", Note: "findings=1"}) {
		t.Fatalf("判词落账失败")
	}
	// 同 node×word 覆写留最新词形。
	r.RecordNodeVerdict(runNo, NodeVerdict{Node: "verify-acceptance", Word: "verify-blocked", Note: "findings=0（重审过）"})
	// 不同 word 共存。
	r.RecordNodeVerdict(runNo, NodeVerdict{Node: "verify-acceptance", Word: "retry-develop", Note: "第 1 轮回退"})
	nv := r.State().Runs[len(r.State().Runs)-1].NodeVerdicts
	if len(nv) != 2 {
		t.Fatalf("判词条数不符：%+v", nv)
	}
	if nv[0].Word != "verify-blocked" || nv[0].Note != "findings=0（重审过）" {
		t.Fatalf("覆写未留最新词形：%+v", nv[0])
	}
	if nv[0].At == "" {
		t.Fatalf("at 引擎补齐缺失：%+v", nv[0])
	}
	// 恢复词形。
	back := runFromRow(runToRow(r.State().Runs[len(r.State().Runs)-1]))
	if len(back.NodeVerdicts) != 2 || back.NodeVerdicts[1].Word != "retry-develop" {
		t.Fatalf("恢复丢判词：%+v", back.NodeVerdicts)
	}
	// 防御：run 不在环/无锚判词=false。
	if r.RecordNodeVerdict(99999, NodeVerdict{Node: "x", Word: "y"}) {
		t.Fatalf("不在环应 false")
	}
	if r.RecordNodeVerdict(runNo, NodeVerdict{Node: "", Word: "y"}) || r.RecordNodeVerdict(runNo, NodeVerdict{Node: "x"}) {
		t.Fatalf("无锚判词应 false")
	}
	// PhaseNodeOf：节点投影在案=节点名，缺席=相位词。
	run := RunRecord{Phase: "Verifying", Nodes: []NodeView{{Name: "verify-acceptance", Phase: "Verifying"}}}
	if got := run.PhaseNodeOf(""); got != "verify-acceptance" {
		t.Fatalf("PhaseNodeOf 节点名解析失败：%q", got)
	}
	bare := RunRecord{Phase: "Executing"}
	if got := bare.PhaseNodeOf(""); got != "Executing" {
		t.Fatalf("缺席应回相位词：%q", got)
	}
}

// ④ P2：verify pass 证据稿（绿时 findings 非空+passChecks+ConditionLines ✓ 行）。
func TestDeclaredVerifyGatePassEvidence(t *testing.T) {
	run := RunRecord{Verification: VerificationView{Mode: "both", Conditions: []VerifyConditionView{
		{ID: "gofmt", Command: "fmt", Required: true},
		{ID: "lint-style", Command: "style", Required: false},
	}}}
	gate := DeclaredVerifyGate{Run: func(run RunRecord, cond VerifyConditionView) VerifyConditionResult {
		return VerifyConditionResult{OK: true, Note: "ok"}
	}}
	v := gate.Verify(run)
	if !v.OK || v.PassChecks != 2 || len(v.Findings) != 2 {
		t.Fatalf("绿时证据稿缺席：%+v", v)
	}
	lines := v.ConditionLines(8)
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "✓ gofmt") {
		t.Fatalf("pass 证据行不符：%v", lines)
	}
	// 红时：fail 行 + pass 行共存（逐条件稿）。
	gateFail := DeclaredVerifyGate{Run: func(run RunRecord, cond VerifyConditionView) VerifyConditionResult {
		if cond.ID == "gofmt" {
			return VerifyConditionResult{OK: false, Note: "格式漂移"}
		}
		return VerifyConditionResult{OK: true}
	}}
	vf := gateFail.Verify(run)
	if vf.OK || vf.ErrorFindings != 1 || vf.PassChecks != 1 || len(vf.Findings) != 2 {
		t.Fatalf("红时证据稿不符：%+v", vf)
	}
	fl := vf.ConditionLines(8)
	if !strings.HasPrefix(fl[0], "✗ gofmt") || !strings.Contains(fl[0], "格式漂移") {
		t.Fatalf("fail 行不符：%v", fl)
	}
	// Fingerprint 不吃 pass 行（通过集不是修复面输入）。
	if vf.Fingerprint() == "" {
		t.Fatalf("error findings 应参与指纹")
	}
}

// ⑤ usage/finishReason 联合（UsageFromResponseBody 既有口径回归+token 三元组）。
func TestUsageFromResponseBody353Regression(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120},"choices":[{"finish_reason":"stop"}]}`)
	u, ok := UsageFromResponseBody(body)
	if !ok || u.TotalTokens != 120 || u.PromptTokens != 100 || u.CompletionTokens != 20 {
		t.Fatalf("usage 口径漂移：%+v ok=%v", u, ok)
	}
	if _, ok := UsageFromResponseBody([]byte(`{"choices":[]}`)); ok {
		t.Fatalf("无 usage 应 ok=false")
	}
}
