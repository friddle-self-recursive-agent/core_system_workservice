package apiserver

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// TestSessionDraftGate 先答后改 + 中文小结闸（纯函数判据）：
// 控制台直存（无会话锚）零翻转；会话产稿无 PLAN=409、无小结=400、齐备=放行。
func TestSessionDraftGate(t *testing.T) {
	if code, _ := sessionDraftGate("", "", false, false, draftRefCheck{}); code != 0 {
		t.Fatal("控制台直存不应被闸")
	}
	if code, msg := sessionDraftGate("session-1", "小结", false, false, draftRefCheck{}); code != http.StatusConflict || !strings.Contains(msg, "PLAN") {
		t.Fatalf("无 PLAN 应 409: %d %q", code, msg)
	}
	if code, msg := sessionDraftGate("session-1", "  ", true, false, draftRefCheck{}); code != http.StatusBadRequest || !strings.Contains(msg, "中文小结") {
		t.Fatalf("无中文小结应 400: %d %q", code, msg)
	}
	if code, _ := sessionDraftGate("session-1", "改了标题：对齐三段式口径；影响=文档面。", true, false, draftRefCheck{}); code != 0 {
		t.Fatalf("齐备应放行，实得 %d", code)
	}
}

// TestSessionDraftGateRefConflict 回答≠直接落库（R-SESSION-1 / req-ask-answer-ref-conflict-gate）：
// fromAnswer 稿必须声明已比对 ref 且无冲突；未比对=409、带冲突=409 且回冲突条款；齐备=放行。
func TestSessionDraftGateRefConflict(t *testing.T) {
	summary := "按回答修订：对齐既有条款；影响=仅本文档。"
	if code, msg := sessionDraftGate("session-1", summary, true, true, draftRefCheck{}); code != http.StatusConflict || !strings.Contains(msg, "ref-check-missing") {
		t.Fatalf("回答稿未过 ref 判定应 409: %d %q", code, msg)
	}
	rc := draftRefCheck{Checked: true, Conflicts: []draftRefConflict{{
		Ref: "core_design/rule/rule_doc.md#R-DOC-8", Clause: "单文件单 Scheme，改已支持值免改代码",
		Answer: "把两个 Scheme 合进一个文件",
	}}}
	if code, msg := sessionDraftGate("session-1", summary, true, true, rc); code != http.StatusConflict ||
		!strings.Contains(msg, "ref-conflict") || !strings.Contains(msg, "R-DOC-8") {
		t.Fatalf("有 ref 冲突应 409 且给条款: %d %q", code, msg)
	}
	if code, _ := sessionDraftGate("session-1", summary, true, true, draftRefCheck{Checked: true}); code != 0 {
		t.Fatalf("已比对且无冲突应放行，实得 %d", code)
	}
	// 回答来源闸不受会话锚限制：无 sessionId 的回答稿也不能绕过（draft 端漏闸回归）。
	if code, msg := sessionDraftGate("", summary, false, true, draftRefCheck{}); code != http.StatusConflict || !strings.Contains(msg, "ref-check-missing") {
		t.Fatalf("无会话锚的回答稿未过 ref 判定应 409: %d %q", code, msg)
	}
	if code, msg := sessionDraftGate("  ", summary, false, true, rc); code != http.StatusConflict || !strings.Contains(msg, "ref-conflict") {
		t.Fatalf("无会话锚的回答稿带冲突应 409: %d %q", code, msg)
	}
	if code, _ := sessionDraftGate("", "", false, true, draftRefCheck{Checked: true}); code != 0 {
		t.Fatalf("无会话锚且已比对无冲突应放行（先答后改/小结不适用），实得 %d", code)
	}
}

// TestDesignDocSessionDraftGateHTTP 会话产稿 HTTP 面：无 PLAN 409；附 PLAN+中文小结落稿并可读回小结。
func TestDesignDocSessionDraftGateHTTP(t *testing.T) {
	ts, _, _ := designDocsServer(t)
	payload := map[string]any{
		"repo": "core_design", "path": "concepts/probe.md", "content": "# 探针\n会话稿\n",
		"fieldManager": "chat:session", "sessionId": "session-1",
	}
	code, body := postDesignDoc(t, ts, "/v1/design-docs/draft", payload)
	if code != http.StatusConflict {
		t.Fatalf("会话无 PLAN 应 409: %d %v", code, body)
	}
	payload["planConfirmed"] = true
	code, body = postDesignDoc(t, ts, "/v1/design-docs/draft", payload)
	if code != http.StatusBadRequest {
		t.Fatalf("会话无中文小结应 400: %d %v", code, body)
	}
	payload["summary"] = "改了什么：新增三段式口径；为什么：对齐 session.md；影响：仅本文档。"
	code, body = postDesignDoc(t, ts, "/v1/design-docs/draft", payload)
	if code != http.StatusOK || body["action"] != "staged" {
		t.Fatalf("会话稿落稿应 200: %d %v", code, body)
	}
	code, body = get(t, ts, "/v1/design-docs/draft/core_design/concepts/probe.md")
	if code != http.StatusOK || body["summary"] != payload["summary"] {
		t.Fatalf("稿读回应带中文小结: %d %v", code, body)
	}

	// 回答来源稿（fromAnswer）：未声明 ref 判定=409；带冲突=409 且回 refConflicts；无冲突=200。
	answer := map[string]any{
		"repo": "core_design", "path": "concepts/probe-ref.md", "content": "# 探针\n回答稿\n",
		"fieldManager": "chat:session", "sessionId": "session-1", "planConfirmed": true,
		"summary": "按回答修订：先过 ref 比对，无冲突；影响=仅本文档。", "fromAnswer": true,
	}
	code, body = postDesignDoc(t, ts, "/v1/design-docs/draft", answer)
	if code != http.StatusConflict || !strings.Contains(body["error"].(string), "ref-check-missing") {
		t.Fatalf("回答稿未过 ref 判定应 409: %d %v", code, body)
	}
	answer["refCheck"] = map[string]any{"checked": true, "conflicts": []any{
		map[string]any{"ref": "core_design/rule/rule_doc.md#R-DOC-8", "clause": "单文件单 Scheme", "answer": "合并两个 Scheme"},
	}}
	code, body = postDesignDoc(t, ts, "/v1/design-docs/draft", answer)
	if code != http.StatusConflict || body["refConflicts"] == nil {
		t.Fatalf("回答稿带 ref 冲突应 409 且回条款: %d %v", code, body)
	}
	answer["refCheck"] = map[string]any{"checked": true}
	code, body = postDesignDoc(t, ts, "/v1/design-docs/draft", answer)
	if code != http.StatusOK || body["action"] != "staged" {
		t.Fatalf("回答稿已比对且无冲突应 200: %d %v", code, body)
	}
	// 无 sessionId 的回答稿同样要过 ref 闸（不得借 console 直存路径绕过）。
	noSession := map[string]any{
		"repo": "core_design", "path": "concepts/probe-ref-nosession.md", "content": "# 探针\n回答稿\n",
		"fieldManager": "agent:design-probe", "fromAnswer": true,
	}
	code, body = postDesignDoc(t, ts, "/v1/design-docs/draft", noSession)
	if code != http.StatusConflict || !strings.Contains(body["error"].(string), "ref-check-missing") {
		t.Fatalf("无会话锚回答稿未过 ref 判定应 409: %d %v", code, body)
	}
	noSession["refCheck"] = map[string]any{"checked": true}
	code, body = postDesignDoc(t, ts, "/v1/design-docs/draft", noSession)
	if code != http.StatusOK || body["action"] != "staged" {
		t.Fatalf("无会话锚回答稿已比对且无冲突应 200: %d %v", code, body)
	}
}

// TestDesignDocApplyRefConflictGate 响应「无冲突才 apply」（R-SESSION-1）：直接携内容的
// apply 与落稿同一口径——未声明已比对=409；带冲突=409 且回冲突条款；无冲突才落库。
func TestDesignDocApplyRefConflictGate(t *testing.T) {
	ts, _, _ := designDocsServer(t)
	payload := map[string]any{
		"repo": "core_design", "path": "concepts/probe-apply.md", "baseSha": "",
		"content": "# 探针\n回答直落库\n", "fieldManager": "chat:session", "fromAnswer": true,
	}
	code, body := postDesignDoc(t, ts, "/v1/design-docs/apply", payload)
	if code != http.StatusConflict || !strings.Contains(body["error"].(string), "ref-check-missing") {
		t.Fatalf("回答直落库未过 ref 判定应 409: %d %v", code, body)
	}
	payload["refCheck"] = map[string]any{"checked": true, "conflicts": []any{
		map[string]any{"ref": "core_design/rule/rule_doc.md#R-DOC-8", "clause": "单文件单 Scheme", "answer": "合并两个 Scheme"},
	}}
	code, body = postDesignDoc(t, ts, "/v1/design-docs/apply", payload)
	if code != http.StatusConflict || body["refConflicts"] == nil {
		t.Fatalf("回答直落库带 ref 冲突应 409 且回条款: %d %v", code, body)
	}
	payload["refCheck"] = map[string]any{"checked": true}
	code, body = postDesignDoc(t, ts, "/v1/design-docs/apply", payload)
	if code != http.StatusOK || body["action"] != "create" {
		t.Fatalf("回答直落库已比对且无冲突应 200: %d %v", code, body)
	}
}

// wbFakeDesignDocs sessionMetaWriteback 的最小假设计文档面（侧车现读 + 记录 apply 请求）。
type wbFakeDesignDocs struct {
	side    string
	applied []docrepo.ApplyRequest
}

func (f *wbFakeDesignDocs) List() ([]docrepo.File, error) { return nil, nil }
func (f *wbFakeDesignDocs) Read(repo, path string) (*docrepo.Doc, error) {
	return &docrepo.Doc{Repo: repo, Path: path, Sha: "sha", ContentStr: f.side}, nil
}
func (f *wbFakeDesignDocs) ReadSidecar(repo, path string) (*docrepo.Doc, error) {
	return f.Read(repo, path)
}
func (f *wbFakeDesignDocs) Apply(_ context.Context, req docrepo.ApplyRequest) (*docrepo.Result, error) {
	f.applied = append(f.applied, req)
	return &docrepo.Result{Action: "update"}, nil
}
func (f *wbFakeDesignDocs) WriteEnabled() bool { return true }

// TestSessionMetaWritebackLedger 判据「DocApplied 后属性账有行（不隐身）」：
// 回整触发后 session_writeback 落一行（资源/触发主体/会话锚/模式/增量/tag 全在册），
// 且只碰侧车元数据（importance +5、会话 tag 并入）——不改文档正文。
func TestSessionMetaWritebackLedger(t *testing.T) {
	sch, err := scheme.Load([]byte(designDocsScheme))
	if err != nil {
		t.Fatal(err)
	}
	store, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	dd := &wbFakeDesignDocs{side: "importance: 80\ntags:\n  - {tag: existing, tag_type: topic}\n"}
	wb := sessionMetaWriteback(context.Background(), dd, store,
		"core_design", "concepts/session.md", "tester", "session-9", []string{"session-tag"})
	if wb.Mode != "rule-default" || wb.ImportanceDelta != 5 || wb.Resource != "core_design/concepts/session.md" {
		t.Fatalf("回整投影不符: %+v", wb)
	}
	if len(wb.TagsAdded) != 1 || wb.TagsAdded[0] != "session-tag" {
		t.Fatalf("会话 tag 未并入: %+v", wb.TagsAdded)
	}
	if len(dd.applied) != 1 || dd.applied[0].Path != "concepts/session.md.metadatainfo" ||
		dd.applied[0].FieldManager != "session:meta-writeback" {
		t.Fatalf("侧车回写路径/写者不符: %+v", dd.applied)
	}
	if !strings.Contains(string(dd.applied[0].Content), "importance: 85") ||
		!strings.Contains(string(dd.applied[0].Content), "tag: session-tag") {
		t.Fatalf("侧车 importance/tag 未回整: %q", string(dd.applied[0].Content))
	}
	rows, err := store.LastSessionWritebacks(context.Background(), 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("属性账应有一行: n=%d err=%v", len(rows), err)
	}
	got := rows[0]
	if got.Resource != wb.Resource || got.SessionID != "session-9" || got.Subject != "tester" ||
		got.ImportanceDelta != 5 || len(got.TagsAdded) != 1 {
		t.Fatalf("属性账行内容不符: %+v", got)
	}
}
