// ghissues_face_test.go —— gh 议题展示读面（issue #213）单测：
// 列表/单条投影经 connectops-gh issue-display 规范化词形透传；limit 上限收敛；
// 回评写面权限门 fail-closed（匿名 403 且 Invoke 不达）；连接器/op 缺口=503 诚实词形。
package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

// ghIssueCall 记录一次 Invoke（op+params 机械锚）。
type ghIssueCall struct {
	Op     string
	Params map[string]any
}

// ghIssueFake connectops-gh 替身（固定回执；op 集可裁剪以验证缺口分支）。
type ghIssueFake struct {
	mu      sync.Mutex
	ops     []string
	list    []byte
	one     []byte
	comment []byte
	err     error
	calls   []ghIssueCall
}

func (f *ghIssueFake) Type() string    { return "connectops-gh" }
func (f *ghIssueFake) Version() string { return "test" }
func (f *ghIssueFake) Ops() []string   { return f.ops }
func (f *ghIssueFake) Invoke(_ context.Context, op string, params []byte) ([]byte, error) {
	var p map[string]any
	_ = json.Unmarshal(params, &p)
	f.mu.Lock()
	f.calls = append(f.calls, ghIssueCall{Op: op, Params: p})
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	switch op {
	case "issue-display":
		if _, ok := p["number"]; ok {
			return f.one, nil
		}
		return f.list, nil
	case "issue-comment":
		return f.comment, nil
	}
	return []byte(`{}`), nil
}
func (f *ghIssueFake) Probe(_ context.Context) error { return nil }

func (f *ghIssueFake) snapshot() []ghIssueCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]ghIssueCall, len(f.calls))
	copy(out, f.calls)
	return out
}

// withGHIssueFake 注册替身并恢复前值（注册表同型覆盖=幂等）。
func withGHIssueFake(t *testing.T, f *ghIssueFake) {
	t.Helper()
	prev, had := connectors.LookupOpsConnector("connectops-gh")
	connectors.RegisterOpsConnector(f)
	t.Cleanup(func() {
		if had {
			connectors.RegisterOpsConnector(prev)
		}
	})
}

func ghIssueServer(t *testing.T) *httptest.Server {
	t.Helper()
	ts := newConnectopsServer(t)
	return ts
}

func ghIssueGet(t *testing.T, ts *httptest.Server, path string) (*http.Response, map[string]any) {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("响应不可解析: %v", err)
	}
	return resp, out
}

func TestGHIssueListConsumesDisplayProjection(t *testing.T) {
	f := &ghIssueFake{
		ops:  []string{"issue-display", "issue-comment"},
		list: []byte(`[{"number":213,"title":"gh-issue 展示","state":"open","body":"正文","url":"https://github.com/acme/widgets/issues/213","labels":["bug"],"author":"friddle","updatedAt":"2026-12-01T05:00:00Z"}]`),
	}
	withGHIssueFake(t, f)
	ts := ghIssueServer(t)

	resp, out := ghIssueGet(t, ts, "/v1/gh/issues?repo="+url.QueryEscape("acme/widgets")+"&limit=500")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("列表应 200: %d %v", resp.StatusCode, out)
	}
	if out["count"].(float64) != 1 || out["source"] != "connectops-gh/issue-display" {
		t.Fatalf("列表投影漂移: %v", out)
	}
	issues := out["issues"].([]any)
	row := issues[0].(map[string]any)
	if row["number"].(float64) != 213 || row["title"] != "gh-issue 展示" || row["updatedAt"] != "2026-12-01T05:00:00Z" {
		t.Fatalf("规范化词形被改写: %v", row)
	}
	calls := f.snapshot()
	if len(calls) != 1 || calls[0].Op != "issue-display" {
		t.Fatalf("应恰调一次 issue-display: %+v", calls)
	}
	if calls[0].Params["owner"] != "acme" || calls[0].Params["repo"] != "widgets" {
		t.Fatalf("owner/repo 分离漂移: %+v", calls[0].Params)
	}
	if calls[0].Params["limit"].(float64) != 100 {
		t.Fatalf("limit 应收敛到上限 100: %+v", calls[0].Params)
	}
}

func TestGHIssueDetailSingleProjection(t *testing.T) {
	f := &ghIssueFake{
		ops: []string{"issue-display", "issue-comment"},
		one: []byte(`{"number":213,"title":"单条","state":"closed","body":"x","url":"u","labels":[],"author":"a","updatedAt":"t"}`),
	}
	withGHIssueFake(t, f)
	ts := ghIssueServer(t)

	resp, out := ghIssueGet(t, ts, "/v1/gh/issues/213?repo=core_system_workservice")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("单条应 200: %d %v", resp.StatusCode, out)
	}
	issue := out["issue"].(map[string]any)
	if issue["number"].(float64) != 213 || issue["state"] != "closed" {
		t.Fatalf("单条投影漂移: %v", issue)
	}
	call := f.snapshot()[0]
	if call.Params["number"].(float64) != 213 || call.Params["repo"] != "core_system_workservice" {
		t.Fatalf("单条 params 漂移: %+v", call.Params)
	}
	if _, ok := call.Params["owner"]; ok {
		t.Fatalf("裸 repo 不应臆造 owner: %+v", call.Params)
	}

	if resp, _ := ghIssueGet(t, ts, "/v1/gh/issues/0"); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法 number 应 400: %d", resp.StatusCode)
	}

	// repo 段只允许 GitHub 名字字符——../ 路径注入显式 400（不拼进 /repos/... 路径）。
	if resp, _ := ghIssueGet(t, ts, "/v1/gh/issues?repo="+url.QueryEscape("../evil")); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("repo 路径注入应 400: %d", resp.StatusCode)
	}
}

func TestGHIssueCommentPermissionFailClosed(t *testing.T) {
	f := &ghIssueFake{
		ops:     []string{"issue-display", "issue-comment"},
		comment: []byte(`{"id":9,"html_url":"https://github.com/acme/widgets/issues/213#issuecomment-9"}`),
	}
	withGHIssueFake(t, f)
	ts := ghIssueServer(t)

	// 匿名（无 subject）=403 且 Invoke 不达。
	resp := ghIssuePost(t, ts, "/v1/gh/issues/213/comments", map[string]any{"repo": "acme/widgets", "body": "复核完成"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("匿名回评应 403: %d", resp.StatusCode)
	}
	if calls := f.snapshot(); len(calls) != 0 {
		t.Fatalf("403 路径 Invoke 不得达: %+v", calls)
	}

	// 授权主体（DefaultAdmin 字面量）=200，params 带 number/body/repo。
	resp = ghIssuePost(t, ts, "/v1/gh/issues/213/comments", map[string]any{
		"repo": "acme/widgets", "body": "复核完成",
		"subject": map[string]any{"user": "console:operator", "roles": []string{"global/admin"}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("授权回评应 200: %d", resp.StatusCode)
	}
	calls := f.snapshot()
	if len(calls) != 1 || calls[0].Op != "issue-comment" {
		t.Fatalf("应恰调一次 issue-comment: %+v", calls)
	}
	if calls[0].Params["number"].(float64) != 213 || calls[0].Params["body"] != "复核完成" ||
		calls[0].Params["owner"] != "acme" || calls[0].Params["repo"] != "widgets" {
		t.Fatalf("回评 params 漂移: %+v", calls[0].Params)
	}

	// 空正文=400（不把空评论发去 GitHub）。
	resp = ghIssuePost(t, ts, "/v1/gh/issues/213/comments", map[string]any{
		"repo": "acme/widgets", "body": "  ",
		"subject": map[string]any{"user": "console:operator", "roles": []string{"global/admin"}},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("空正文应 400: %d", resp.StatusCode)
	}
}

func TestGHIssueDisplayGapIsHonest(t *testing.T) {
	// 连接器声明集缺 issue-display：读面 503 显式缺口（不降级 REST / 不编造空议题）。
	f := &ghIssueFake{ops: []string{"issue-list"}}
	withGHIssueFake(t, f)
	ts := ghIssueServer(t)
	resp, out := ghIssueGet(t, ts, "/v1/gh/issues")
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(out["error"].(string), "issue-display") {
		t.Fatalf("缺 op 应 503 显式缺口: %d %v", resp.StatusCode, out)
	}
}

func ghIssuePost(t *testing.T, ts *httptest.Server, path string, body map[string]any) *http.Response {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp, err := http.Post(ts.URL+path, "application/json", strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}
