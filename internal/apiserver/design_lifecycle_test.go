// design_lifecycle_test.go —— 设计文档生命周期面 HTTP 契约（停用 / 恢复 / 物理删除）：
// 二次确认闸 409、dry-run 零副作用、停用后直链可读而搜索与目录不出现、乐观锁、参数与权限闸、
// 内置文档 403、写面关断 405、DELETE 路由的查询串与请求体两种形态、删除后在途草稿随删。
package apiserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
)

const designEditorSubject = `{"user":"agent:design-probe","roles":["role/design-editor"]}`

// designCall 带主体头发起 JSON 请求（payload=nil 不带请求体）。
func designCall(t *testing.T, ts *httptest.Server, method, path string, payload any, subject string) (int, map[string]any) {
	t.Helper()
	var body []byte
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		body = raw
	}
	req, err := http.NewRequest(method, ts.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set(SubjectHeader, subject)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("%s %s 响应非 JSON: %v", method, path, err)
	}
	return resp.StatusCode, out
}

func designShaOf(t *testing.T, ts *httptest.Server, repoPath string) string {
	t.Helper()
	code, body := get(t, ts, "/v1/design-docs/"+repoPath)
	if code != http.StatusOK {
		t.Fatalf("read %s: %d %v", repoPath, code, body)
	}
	return body["sha"].(string)
}

// catalogueHas 目录搜索结果里是否出现给定仓/路径（停用文档不得出现）。
func catalogueHas(t *testing.T, ts *httptest.Server, query, repo, path string) bool {
	t.Helper()
	code, body := get(t, ts, "/v1/design-docs?view=catalog&limit=100&q="+url.QueryEscape(query))
	if code != http.StatusOK {
		t.Fatalf("catalogue: %d %v", code, body)
	}
	items, _ := body["items"].([]any) // 空结果不带 items 键
	for _, raw := range items {
		row := raw.(map[string]any)
		if row["repo"] == repo && row["path"] == path {
			return true
		}
	}
	return false
}

func TestDesignLifecycleHTTPFlow(t *testing.T) {
	ts, _, drafts := designDocsServer(t)
	const doc = "core_design/concepts/proposal.md"
	sha := designShaOf(t, ts, doc)
	lifecycle := func(payload map[string]any) (int, map[string]any) {
		if _, ok := payload["repo"]; !ok { // 显式给出的键（含空串）不被缺省覆盖——参数闸用例靠它
			payload["repo"] = "core_design"
		}
		if _, ok := payload["path"]; !ok {
			payload["path"] = "concepts/proposal.md"
		}
		if _, ok := payload["fieldManager"]; !ok {
			payload["fieldManager"] = "console:design-doc"
		}
		return designCall(t, ts, http.MethodPost, "/v1/design-docs/lifecycle", payload, designEditorSubject)
	}

	// 二次确认闸：未确认=409 携 needsConfirm，零副作用。
	code, body := lifecycle(map[string]any{"action": "delete", "baseSha": sha})
	if code != http.StatusConflict || body["needsConfirm"] != true || body["resource"] != "DesignDoc/"+doc {
		t.Fatalf("unconfirmed delete: %d %v", code, body)
	}
	if designShaOf(t, ts, doc) != sha {
		t.Fatal("unconfirmed delete changed the document")
	}
	// dry-run 预览：零副作用，报告是否带侧车。
	code, body = lifecycle(map[string]any{"action": "delete", "baseSha": sha, "dryRun": true})
	if code != http.StatusOK || body["action"] != "delete" || body["dryRun"] != true || body["sidecar"] != false || body["commit"] != nil {
		t.Fatalf("delete dry-run: %d %v", code, body)
	}

	// 停用：提交在账 + SystemChannel 事件；正文不动，直链仍可读并带停用态。
	code, body = lifecycle(map[string]any{"action": "disable", "baseSha": sha})
	if code != http.StatusOK || body["action"] != "disable" || body["sidecar"] != true || body["dryRun"] != false {
		t.Fatalf("disable: %d %v", code, body)
	}
	if commit, _ := body["commit"].(map[string]any); commit == nil || commit["sha"] == "" {
		t.Fatalf("disable commit missing: %v", body)
	}
	if event, _ := body["event"].(map[string]any); event == nil || event["type"] != "SystemChannel" || event["dedupKey"] == "" {
		t.Fatalf("disable event missing: %v", body)
	}
	code, body = get(t, ts, "/v1/design-docs/"+doc)
	if code != http.StatusOK || body["disabled"] != true || body["content"] != "# 提案\n正文。\n" || body["sha"] != sha {
		t.Fatalf("disabled document must stay readable by direct link: %d %v", code, body)
	}
	if catalogueHas(t, ts, "proposal.md", "core_design", "concepts/proposal.md") {
		t.Fatal("catalogue search surfaced a disabled document")
	}
	code, body = get(t, ts, "/v1/design-docs?q=proposal.md&repo=core_design")
	if code != http.StatusOK || body["count"] != float64(0) {
		t.Fatalf("list search surfaced a disabled document: %d %v", code, body)
	}
	code, body = get(t, ts, "/v1/design-docs?q=proposal.md&repo=core_design&includeDisabled=1")
	if code != http.StatusOK || body["count"] != float64(1) {
		t.Fatalf("includeDisabled must keep the document searchable: %d %v", code, body)
	}
	// 按路径解析用的全量清单不受影响（停用≠删除）。
	code, body = get(t, ts, "/v1/design-docs?repo=core_design")
	if code != http.StatusOK || body["count"] != float64(2) {
		t.Fatalf("resolution listing must still contain disabled documents: %d %v", code, body)
	}

	// 幂等：已停用再停用=noop（无提交无事件）。
	code, body = lifecycle(map[string]any{"action": "disable", "baseSha": sha})
	if code != http.StatusOK || body["action"] != "noop" || body["commit"] != nil || body["event"] != nil {
		t.Fatalf("second disable should be noop: %d %v", code, body)
	}
	// 乐观锁：陈旧基线=409（expected/current 在载荷）。
	code, body = lifecycle(map[string]any{"action": "enable", "baseSha": "deadbeef"})
	if code != http.StatusConflict || body["expected"] != "deadbeef" || body["current"] != sha {
		t.Fatalf("stale baseSha: %d %v", code, body)
	}
	// 恢复：回到搜索与目录。
	code, body = lifecycle(map[string]any{"action": "enable", "baseSha": sha})
	if code != http.StatusOK || body["action"] != "enable" {
		t.Fatalf("enable: %d %v", code, body)
	}
	code, body = get(t, ts, "/v1/design-docs/"+doc)
	if code != http.StatusOK || body["disabled"] != nil {
		t.Fatalf("enabled document still marked disabled: %d %v", code, body)
	}
	if !catalogueHas(t, ts, "proposal.md", "core_design", "concepts/proposal.md") {
		t.Fatal("enabled document did not return to the catalogue")
	}

	// 参数闸：未知动作 / 缺基线 / 键不全 / 越权路径 / 未注册仓 / HEAD 缺席。
	for _, tc := range []struct {
		payload map[string]any
		want    int
	}{
		{map[string]any{"action": "archive", "baseSha": sha}, http.StatusBadRequest},
		{map[string]any{"action": "disable"}, http.StatusBadRequest},
		{map[string]any{"action": "disable", "baseSha": sha, "path": ""}, http.StatusBadRequest},
		{map[string]any{"action": "disable", "baseSha": "", "path": "core/scheme.yaml"}, http.StatusBadRequest},
		{map[string]any{"action": "disable", "baseSha": sha, "path": "concepts/absent.md"}, http.StatusNotFound},
		{map[string]any{"action": "delete", "baseSha": sha, "confirm": true, "path": "concepts/absent.md"}, http.StatusNotFound},
	} {
		code, body = lifecycle(tc.payload)
		if code != tc.want {
			t.Fatalf("%v: got %d want %d: %v", tc.payload, code, tc.want, body)
		}
	}
	// 权限：无可写角色的主体=403。
	code, _ = designCall(t, ts, http.MethodPost, "/v1/design-docs/lifecycle",
		map[string]any{"action": "disable", "repo": "core_design", "path": "concepts/proposal.md", "baseSha": sha, "fieldManager": "f"},
		`{"user":"agent:nobody"}`)
	if code != http.StatusForbidden {
		t.Fatalf("subject without the writer role must be denied, got %d", code)
	}
	// 内置文档（随版本发布）：停用/删除一律 403。
	code, body = get(t, ts, "/v1/design-docs?repo=cored-builtin")
	if code != http.StatusOK || body["count"] == float64(0) {
		t.Fatalf("builtin listing: %d %v", code, body)
	}
	builtin := body["docs"].([]any)[0].(map[string]any)
	builtinDoc := "cored-builtin/" + builtin["path"].(string)
	for _, action := range []string{"disable", "enable", "delete"} {
		code, body = designCall(t, ts, http.MethodPost, "/v1/design-docs/lifecycle", map[string]any{
			"action": action, "repo": "cored-builtin", "path": builtin["path"], "baseSha": designShaOf(t, ts, builtinDoc),
			"fieldManager": "console:design-doc", "confirm": true,
		}, designEditorSubject)
		if code != http.StatusForbidden {
			t.Fatalf("builtin %s: got %d want 403: %v", action, code, body)
		}
	}

	// DELETE 路由（查询串形态）：未确认 409；在途草稿随物理删除一并丢弃。
	code, body = postDesignDoc(t, ts, "/v1/design-docs/draft", map[string]any{
		"repo": "core_design", "path": "concepts/proposal.md", "content": "# 在途\n", "fieldManager": "console:editor:designdoc",
	})
	if code != http.StatusOK || body["action"] != "staged" {
		t.Fatalf("stage draft: %d %v", code, body)
	}
	code, body = designCall(t, ts, http.MethodDelete, "/v1/design-docs/"+doc+"?baseSha="+sha+"&fieldManager=console:design-doc", nil, designEditorSubject)
	if code != http.StatusConflict || body["needsConfirm"] != true {
		t.Fatalf("DELETE without confirm: %d %v", code, body)
	}
	code, body = designCall(t, ts, http.MethodDelete, "/v1/design-docs/"+doc+"?baseSha="+sha+"&confirm=true&fieldManager=console:design-doc", nil, designEditorSubject)
	if code != http.StatusOK || body["action"] != "delete" || body["sidecar"] != true || body["resource"] != "DesignDoc/"+doc {
		t.Fatalf("DELETE: %d %v", code, body)
	}
	if code, _ = get(t, ts, "/v1/design-docs/"+doc); code != http.StatusNotFound {
		t.Fatalf("deleted document still readable: %d", code)
	}
	if _, err := drafts.Get(docrepo.DraftKind, "core_design", "concepts/proposal.md"); err == nil {
		t.Fatal("draft of a deleted document was not discarded")
	}
	if catalogueHas(t, ts, "proposal.md", "core_design", "concepts/proposal.md") {
		t.Fatal("deleted document still in the catalogue")
	}
	// 重复删除=404（不是 500）。
	code, _ = designCall(t, ts, http.MethodDelete, "/v1/design-docs/"+doc+"?baseSha="+sha+"&confirm=true&fieldManager=f", nil, designEditorSubject)
	if code != http.StatusNotFound {
		t.Fatalf("re-delete: got %d want 404", code)
	}
	// 草稿弃稿路由不被通配 DELETE 抢路（更具体的字面段优先）：弃稿=200 discarded，文档仍在。
	const other = "core_design/concepts/legacy-empty.md"
	code, body = postDesignDoc(t, ts, "/v1/design-docs/draft", map[string]any{
		"repo": "core_design", "path": "concepts/legacy-empty.md", "content": "# 在途\n", "fieldManager": "console:editor:designdoc",
	})
	if code != http.StatusOK || body["action"] != "staged" {
		t.Fatalf("stage draft: %d %v", code, body)
	}
	code, body = designCall(t, ts, http.MethodDelete, "/v1/design-docs/draft/"+other, nil, designEditorSubject)
	if code != http.StatusOK || body["action"] != "discarded" {
		t.Fatalf("draft discard route shadowed by the document DELETE route: %d %v", code, body)
	}
	// DELETE 路由（请求体形态）：基线与确认随 JSON 体。
	code, body = designCall(t, ts, http.MethodDelete, "/v1/design-docs/"+other,
		map[string]any{"baseSha": designShaOf(t, ts, other), "confirm": true, "fieldManager": "console:design-doc"}, designEditorSubject)
	if code != http.StatusOK || body["action"] != "delete" {
		t.Fatalf("DELETE with body: %d %v", code, body)
	}
}

func TestDesignLifecycleWriteFaceClosed(t *testing.T) {
	ts := designDocsServerNoEngine(t)
	const doc = "core_design/concepts/proposal.md"
	sha := designShaOf(t, ts, doc)
	code, body := designCall(t, ts, http.MethodPost, "/v1/design-docs/lifecycle",
		map[string]any{"action": "disable", "repo": "core_design", "path": "concepts/proposal.md", "baseSha": sha, "fieldManager": "f"}, designEditorSubject)
	if code != http.StatusMethodNotAllowed {
		t.Fatalf("lifecycle without engine: got %d want 405: %v", code, body)
	}
	code, _ = designCall(t, ts, http.MethodDelete, "/v1/design-docs/"+doc+"?baseSha="+sha+"&confirm=true&fieldManager=f", nil, designEditorSubject)
	if code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE without engine: got %d want 405", code)
	}
	if designShaOf(t, ts, doc) != sha {
		t.Fatal("closed write face still changed the document")
	}
}

// 停用文档：目录与搜索缺省不出现；disabled=1 只看停用文档（带 disabled 标记的恢复入口）；
// includeDisabled=1 两者都看；直链单读照常。
func TestDesignCatalogueHidesDisabledDocs(t *testing.T) {
	const guide, active = "systems/example/docs/guide.md", "systems/example/docs/active.md"
	root := designDocRepo(t, map[string]string{
		guide: "# Guide\n\nCanary rollouts\n",
		"systems/example/docs/guide.md.metadatainfo": "tags:\n  - {tag: guide, tag_type: doc}\nimportance: 80\ndisabled: true\n",
		active: "# Active\n\nCanary rollouts too\n",
	})
	docs, err := docrepo.NewSet("test-design=" + root)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerDesignDocRoutes(mux, docs, nil, nil, nil, &scheme.Scheme{}, nil)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	type row struct {
		path     string
		disabled bool
	}
	rows := func(query string) []row {
		t.Helper()
		code, body := get(t, ts, "/v1/design-docs?view=catalog&limit=100"+query)
		if code != http.StatusOK {
			t.Fatalf("catalogue %s: %d %v", query, code, body)
		}
		out := []row{}
		items, _ := body["items"].([]any) // 空结果不带 items 键
		for _, raw := range items {
			item := raw.(map[string]any)
			out = append(out, row{path: item["path"].(string), disabled: item["disabled"] == true})
		}
		return out
	}
	only := func(got []row, path string) {
		t.Helper()
		if len(got) != 1 || got[0].path != path {
			t.Fatalf("want only %s, got %+v", path, got)
		}
	}
	if got := rows(""); len(got) != 1 || got[0].path != active || got[0].disabled {
		t.Fatalf("default catalogue must hide the disabled document: %+v", got)
	}
	only(rows("&q=canary"), active)
	if got := rows("&q=guide"); len(got) != 0 {
		t.Fatalf("search by the disabled document's own name must find nothing: %+v", got)
	}
	only(rows("&disabled=1"), guide)
	if got := rows("&disabled=1"); !got[0].disabled {
		t.Fatalf("disabled=1 rows must carry the disabled flag: %+v", got)
	}
	if got := rows("&includeDisabled=1"); len(got) != 2 {
		t.Fatalf("includeDisabled=1 must list both: %+v", got)
	}
	// 清单搜索面同口径；无 q 的清单是路径解析面，保留停用文档。
	code, body := get(t, ts, "/v1/design-docs?q=guide")
	if code != http.StatusOK || body["count"] != float64(0) {
		t.Fatalf("list search must hide the disabled document: %d %v", code, body)
	}
	code, body = get(t, ts, "/v1/design-docs")
	if code != http.StatusOK || body["count"] != float64(2) {
		t.Fatalf("full listing must keep the disabled document for path resolution: %d %v", code, body)
	}
	// 直链可读。
	code, body = get(t, ts, "/v1/design-docs/test-design/"+url.PathEscape(guide))
	if code != http.StatusOK || body["disabled"] != true || body["content"] != "# Guide\n\nCanary rollouts\n" {
		t.Fatalf("direct link of a disabled document: %d %v", code, body)
	}
	if meta, _ := body["meta"].(map[string]any); meta == nil || meta["disabled"] != true {
		t.Fatalf("sidecar meta must carry the flag: %v", body["meta"])
	}
}

// @ 引用搜索不出现停用文档；显式写全 ref 的解析不受影响（直链仍可读）。
func TestMentionSearchHidesDisabledDocs(t *testing.T) {
	sch := testSchemeRaw(t, designDocsScheme)
	const guide, active = "systems/example/docs/guide.md", "systems/example/docs/active.md"
	docs, err := docrepo.NewSet("team=" + designDocRepo(t, map[string]string{
		guide: "# Guide\n\n## Search\norchidlookup\n",
		"systems/example/docs/guide.md.metadatainfo": "importance: 80\ndisabled: true\n",
		active: "# Active\n\n## Search\norchidlookup\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	// 关键词命中走上下文索引：停用文档不进索引（与真实装配一致），这里只把在用文档并入。
	ix := contextidx.New(nil, nil)
	ix.UpsertDesignDoc("team", active, []byte("# Active\n\n## Search\norchidlookup\n"))
	ms := newMentionSearch(&deps{sch: sch, o: &options{designDocs: WithBundledDesignDocs(docs), chat: &sessionchat.Service{Index: ix}}}, ix)
	request := func(q string) *http.Request {
		r := withSubjectSource(httptest.NewRequest("GET", "/v1/context/find?view=mentions&k=50&q="+url.QueryEscape(q), nil), SubjectSourceSession)
		r.Header.Set(SubjectHeader, `{"user":"user/global/test","roles":["global/admin"]}`)
		return r
	}
	hits := func(q string) []mention {
		t.Helper()
		w := httptest.NewRecorder()
		ms.serve(w, request(q), "mentions")
		var result struct{ Hits []mention }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return result.Hits
	}
	for _, q := range []string{"orchidlookup", "文档 guide", "DesignDoc/team/" + guide} {
		for _, m := range hits(q) {
			if m.Ref == "DesignDoc/team/"+guide {
				t.Fatalf("mention search %q surfaced a disabled document: %+v", q, m)
			}
		}
	}
	found := false
	for _, m := range hits("orchidlookup") {
		found = found || m.Ref == "DesignDoc/team/"+active
	}
	if !found {
		t.Fatal("mention search lost the active document")
	}
	w := httptest.NewRecorder()
	ms.serve(w, withSubjectSource(httptest.NewRequest("GET", "/v1/context/find?view=mentions&ref="+url.QueryEscape("DesignDoc/team/"+guide), nil), SubjectSourceSession), "mentions")
	if w.Code != 200 {
		t.Fatalf("explicit reference of a disabled document must still resolve: %d %s", w.Code, w.Body.String())
	}
}
