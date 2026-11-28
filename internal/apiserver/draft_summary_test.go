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
	if code, _ := sessionDraftGate("", "", false); code != 0 {
		t.Fatal("控制台直存不应被闸")
	}
	if code, msg := sessionDraftGate("session-1", "小结", false); code != http.StatusConflict || !strings.Contains(msg, "PLAN") {
		t.Fatalf("无 PLAN 应 409: %d %q", code, msg)
	}
	if code, msg := sessionDraftGate("session-1", "  ", true); code != http.StatusBadRequest || !strings.Contains(msg, "中文小结") {
		t.Fatalf("无中文小结应 400: %d %q", code, msg)
	}
	if code, _ := sessionDraftGate("session-1", "改了标题：对齐三段式口径；影响=文档面。", true); code != 0 {
		t.Fatalf("齐备应放行，实得 %d", code)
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
