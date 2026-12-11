// docface_test.go —— issue #35 会话文档修改三面留痕 HTTP 验收：
// 事件面（SessionDocEdited 归档+involved=Session/cored/<id>）、草稿面（DesignDoc 草稿 upsert
// → inbox DocReview 待批 → fromDraft Apply 后才生效）、界面面（GET /v1/sessions/{id}/doc-edits
// 三态投影：review/applied/untracked）、属性调整侧车同类留痕、失败/门控诚实降级。
package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
)

const docfaceScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
  eventTypes:
    - {type: DocApplied, source: core, defaultLevel: info, route: owner-workflow}
    - {type: SessionDocEdited, source: agent, defaultLevel: info, route: dead-letter}
`

const docfaceSID = "session-8b71065f-4a6b-4e5b-b38d-840ecb608f65"

// docfaceServer 三面最小装配（真实 ops SQLite + 真实 git 设计仓 + 真实草稿缓存 + 事件总线）。
func docfaceServer(t *testing.T) (*httptest.Server, *eventpub.Publisher) {
	t.Helper()
	sch, err := scheme.Load([]byte(docfaceScheme))
	if err != nil {
		t.Fatal(err)
	}
	ops, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ops.Close() })
	repo, err := repository.NewGit(t.TempDir(), sch, &repository.Options{Ops: ops})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	root := designDocRepo(t, map[string]string{
		"rule/rule.md":              "# 规则\n目录行\n",
		"rule/rule.md.metadatainfo": "importance: 40\ntags: []\n",
	})
	set, err := docrepo.NewSet("core_design=" + root)
	if err != nil {
		t.Fatal(err)
	}
	dr := draft.NewStore(nil)
	bus := eventbus.NewBus(&eventbus.Options{Ops: ops})
	perm := fixturePerm(t)
	if err := perm.LoadObjects([]permission.ObjectDoc{
		{Kind: "Role", Name: "ev-publisher", Scope: "global", Content: []byte(evPublisherRole)},
		{Kind: "Role", Name: "design-editor", Scope: "global", Content: []byte(designDocsRole)},
	}); err != nil {
		t.Fatal(err)
	}
	set.BindEngine(&docrepo.Engine{Bus: bus, Ops: ops, Perm: perm, Domain: "core/design-docs"})
	pub := &eventpub.Publisher{Sch: sch, Bus: bus, Perm: perm}
	ts := httptest.NewServer(New(sch, repo, nil, dr, nil, nil, nil, nil, pub,
		WithEventLog(ops), WithApplyLog(ops), WithDesignDocs(set),
		WithInboxFace(&flowbind.SyncApprovals{Log: flowbind.NewApprovalLog(nil)})))
	t.Cleanup(ts.Close)
	return ts, pub
}

func docfaceQ(s string) string { return url.QueryEscape(s) }

func docfacePost(t *testing.T, ts *httptest.Server, path string, payload any) (int, map[string]any) {
	t.Helper()
	return postHeader(t, ts, path, payload, authHeader("agent:docface", "role/ev-publisher"))
}

func docfaceEditPayload(repo, path, content, summary string) map[string]any {
	return map[string]any{
		"repo": repo, "path": path, "tool": "edit", "action": "edit",
		"content": content, "summary": summary, "oldLines": 2, "newLines": 3,
	}
}

func TestDocfaceSessionEditEventAndDraft(t *testing.T) {
	ts, _ := docfaceServer(t)
	url := "/v1/sessions/" + docfaceSID + "/doc-edits"
	code, out := docfacePost(t, ts, url, docfaceEditPayload("core_design", "rule/rule.md",
		"# 规则\n目录行\n新增 R-UX-11 节\n", "新增 R-UX-11 节：文档修改清单"))
	if code != http.StatusOK {
		t.Fatalf("会话文档编辑留痕应 200，得 %d: %v", code, out)
	}
	if out["eventId"] == "" || out["involved"] != "Session/cored/"+docfaceSID {
		t.Fatalf("留痕回执缺事件/会话锚: %v", out)
	}
	if out["draft"] != true || out["resource"] != "DesignDoc/core_design/rule/rule.md" {
		t.Fatalf("设计仓编辑应落草稿: %v", out)
	}
	key, _ := out["dedupKey"].(string)
	if !strings.HasPrefix(key, "sessiondoc:"+docfaceSID+":core_design/rule/rule.md:") || !strings.Contains(key, ":edit:2→3") {
		t.Fatalf("dedupKey 应携带文件锚与行数变更摘要: %q", key)
	}
	// 事件面：归档可查（GET /v1/events type+involved 精确过滤）。
	code, body := get(t, ts, "/v1/events?type=SessionDocEdited&involved="+docfaceQ("Session/cored/"+docfaceSID))
	if code != http.StatusOK || body["count"] != float64(1) {
		t.Fatalf("事件归档应命中 1 行: %d %v", code, body)
	}
	// 草稿面：GET /v1/drafts 含 DesignDoc 行 + inbox DocReview 待批行。
	code, body = get(t, ts, "/v1/drafts")
	if code != http.StatusOK {
		t.Fatalf("草稿清单: %d %v", code, body)
	}
	found := false
	for _, raw := range body["drafts"].([]any) {
		d := raw.(map[string]any)
		if d["kind"] == "DesignDoc" && d["scope"] == "core_design" && d["name"] == "rule/rule.md" {
			found = true
			if d["summary"] != "新增 R-UX-11 节：文档修改清单" {
				t.Fatalf("草稿缺会话小结: %v", d)
			}
		}
	}
	if !found {
		t.Fatalf("草稿清单缺 DesignDoc 行: %v", body)
	}
	code, body = get(t, ts, "/v1/inbox")
	if code != http.StatusOK {
		t.Fatalf("inbox: %d %v", code, body)
	}
	docReview := 0
	for _, raw := range body["items"].([]any) {
		if raw.(map[string]any)["class"] == "DocReview" {
			docReview++
		}
	}
	if docReview < 1 {
		t.Fatalf("草稿应产 DocReview 待批行: %v", body["items"])
	}
}

func TestDocfaceSessionDocEditsReadFace(t *testing.T) {
	ts, pub := docfaceServer(t)
	url := "/v1/sessions/" + docfaceSID + "/doc-edits"
	if code, out := docfacePost(t, ts, url, docfaceEditPayload("core_design", "rule/rule.md",
		"# 规则\n目录行\n新增节\n", "新增节")); code != http.StatusOK {
		t.Fatalf("落稿: %d %v", code, out)
	}
	// 工作区普通文档：只留痕不落草稿。
	if code, out := docfacePost(t, ts, url, docfaceEditPayload("", "notes.md", "a\nb\nc", "工作区笔记")); code != http.StatusOK || out["draft"] != false {
		t.Fatalf("工作区文档应只留痕: %d %v", code, out)
	}
	code, body := get(t, ts, url)
	if code != http.StatusOK || body["count"] != float64(2) {
		t.Fatalf("文档修改清单: %d %v", code, body)
	}
	byPath := map[string]map[string]any{}
	for _, raw := range body["items"].([]any) {
		row := raw.(map[string]any)
		byPath[row["path"].(string)] = row
	}
	doc := byPath["rule/rule.md"]
	if doc["status"] != "review" || doc["hash"] == "" || doc["action"] != "edit" {
		t.Fatalf("设计仓行应待审+哈希+动作: %v", doc)
	}
	if byPath["notes.md"]["status"] != "untracked" {
		t.Fatalf("工作区文档应仅留痕: %v", byPath["notes.md"])
	}
	// Apply 后：DocApplied 事件（involved=DesignDoc/...）→ 清单转 applied（批了才生效）。
	_, err := pub.Publish(eventpub.Request{
		Type: "DocApplied", Involved: "DesignDoc/core_design/rule/rule.md", Level: "info",
		Scope: "global",
	}, &permission.Subject{User: "agent:test", Roles: []string{"role/ev-publisher"}})
	if err != nil {
		t.Fatal(err)
	}
	code, body = get(t, ts, url)
	if code != http.StatusOK {
		t.Fatal(code)
	}
	for _, raw := range body["items"].([]any) {
		row := raw.(map[string]any)
		if row["path"] == "rule/rule.md" && row["status"] != "applied" {
			t.Fatalf("Apply 后应转生效: %v", row)
		}
	}
}

func TestDocfaceSidecarAndGuards(t *testing.T) {
	ts, _ := docfaceServer(t)
	url := "/v1/sessions/" + docfaceSID + "/doc-edits"
	// 属性调整：.metadatainfo 侧车同面留痕+草稿（侧车白名单走 ReadSidecar）。
	code, out := docfacePost(t, ts, url, docfaceEditPayload("core_design", "rule/rule.md.metadatainfo",
		"importance: 45\ntags: [doc]\n", "属性调整：importance 40→45，新增 doc 标签"))
	if code != http.StatusOK || out["draft"] != true {
		t.Fatalf("侧车属性调整应留痕+草稿: %d %v", code, out)
	}
	code, body := get(t, ts, url)
	if code != http.StatusOK || body["count"] != float64(1) {
		t.Fatalf("侧车清单: %d %v", code, body)
	}
	// 非文档后缀/路径穿越/越权仓=拒绝；未注册事件类型由 scheme 闸拒绝（同族防御）。
	for _, p := range []string{"src/index.ts", "../secret.md", "rule/ok.md"} {
		repo := "core_design"
		if p == "rule/ok.md" {
			repo = "unknown_repo"
		}
		code, out := docfacePost(t, ts, url, docfaceEditPayload(repo, p, "x\n", "拒绝"))
		if code == http.StatusOK {
			t.Fatalf("应拒绝 %s/%s: %v", repo, p, out)
		}
	}
	if code, _ := docfacePost(t, ts, "/v1/sessions/bad%20id/doc-edits",
		docfaceEditPayload("core_design", "rule/rule.md", "x\n", "x")); code != http.StatusBadRequest {
		t.Fatalf("畸形 sessionId 应 400，得 %d", code)
	}
	// 同内容重入：dedupKey 相同 → 事件窗口聚合（归档不重复行）。
	_, first := docfacePost(t, ts, url, docfaceEditPayload("core_design", "rule/rule.md", "same\ncontent\n", "同内容"))
	_, again := docfacePost(t, ts, url, docfaceEditPayload("core_design", "rule/rule.md", "same\ncontent\n", "同内容"))
	if first["dedupKey"] != again["dedupKey"] {
		t.Fatalf("同内容重入应同聚合键: %v vs %v", first, again)
	}
}

func TestDocfaceKeyPartsPure(t *testing.T) {
	key, hash := sessionDocEdgeKey("s1", "core_design", "rule/a.md", "edit", "line1\nline2", 1, 2)
	if hash == "" || len(hash) != 8 {
		t.Fatalf("hash 应 8 位: %q", hash)
	}
	repo, path, action, h, old, new := sessionDocKeyParts(key, "s1")
	if repo != "core_design" || path != "rule/a.md" || action != "edit" || h != hash || old != 1 || new != 2 {
		t.Fatalf("键解析不符: %s %s %s %s %d %d", repo, path, action, h, old, new)
	}
	if _, _, _, _, _, _ = sessionDocKeyParts("garbage", "s1"); false {
		t.Fatal("unreachable")
	}
	_, _, _, h2, _, _ := sessionDocKeyParts("garbage", "s1")
	if h2 != "" {
		t.Fatalf("畸形键零值: %q", h2)
	}
	// 非设计仓（repo 空）走 workspace 段——不编造 DesignDoc 锚。
	key, _ = sessionDocEdgeKey("s1", "", "notes.md", "create", "x", 0, 1)
	if !strings.Contains(key, ":workspace/notes.md:") {
		t.Fatalf("工作区路径段: %q", key)
	}
	if !isSessionDocPath("a/b.md") || !isSessionDocPath("a/b.md.metadatainfo") || isSessionDocPath("a/b.ts") {
		t.Fatal("文档后缀判据")
	}
	if fmt.Sprint(sessionDocEditFieldManager("s1")) != "session:docface:s1" {
		t.Fatal("草稿溯源串")
	}
	_ = json.Valid
}

type liveDocfaceModes struct {
	enabled bool
}

func (m *liveDocfaceModes) List(_ context.Context, _, _ string) ([]*repository.Object, error) {
	content := fmt.Sprintf("spec: {mode: doc-edit, enable: %t}", m.enabled)
	return []*repository.Object{{Name: "docs", Content: []byte(content)}}, nil
}

func TestDocfaceGatesLiveChatMode(t *testing.T) {
	svc := sessionchat.New("", nil, nil)
	modes := &liveDocfaceModes{}
	svc.Lister = modes
	mux := http.NewServeMux()
	registerSessionDocEditRoutes(&deps{o: &options{chat: svc}, publisher: &eventpub.Publisher{}}, mux)

	request := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/sessions/"+docfaceSID+"/doc-edits", strings.NewReader("{}")))
		return rec
	}

	rec := request()
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "当前 chat 模式未启用文档编辑") {
		t.Fatalf("disabled mode: %d %s", rec.Code, rec.Body)
	}

	modes.enabled = true
	rec = request()
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "path") {
		t.Fatalf("enabled mode did not pass to request validation: %d %s", rec.Code, rec.Body)
	}
}
