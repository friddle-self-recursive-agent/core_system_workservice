// issue321_regress_test.go —— #321 回归：gh-issue-trigger 读 issue 原文三路全空死锁。
// 根因①：timer 驱动父 run involved=Workflow/global/<workflow>，judge 锚补全照末段取 repo 词
// → Repository/global/gh-issue-trigger#<n> 在 GitHub 必 404 → gh 直读恒空。
// 回归点：①gh 直读 404 时按 Workflow 声明 issue-list params.repo 回退重读生效；
// ②三路各有独立失败因由上报（不再是哑「全空」）。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fake321Repo 对象读面假体（Get 面——ghOwnerOf/declIssueRepoOf/objectSpecBrief 依赖）。
type fake321Repo struct{ objs map[string]*repository.Object }

func (f *fake321Repo) Get(ctx context.Context, kind, scope, name string) (*repository.Object, error) {
	if o, ok := f.objs[kind+"/"+scope+"/"+name]; ok {
		return o, nil
	}
	return nil, errors.New("不在册")
}
func (f *fake321Repo) Close() error { return nil }
func (f *fake321Repo) List(ctx context.Context, kind, scope string) ([]*repository.Object, error) {
	return nil, errors.New("不在册")
}
func (f *fake321Repo) Write(ctx context.Context, o *repository.Object, fm, reason string) (int64, string, error) {
	return 0, "", errors.New("只读假体")
}
func (f *fake321Repo) Watch(ctx context.Context) (<-chan string, error) {
	return nil, errors.New("不在册")
}

// withGHAPITestBase 覆写 ghAPIBase 指向 httptest（终局恢复），并清空 GH_TOKEN（假体端点
// 不带真 token；token 缺席也顺带覆盖未认证路径）。
func withGHAPITestBase(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	oldBase := ghAPIBase
	ghAPIBase = srv.URL
	t.Cleanup(func() { ghAPIBase = oldBase })
	t.Setenv("GH_TOKEN", os.Getenv("GH_TOKEN")) // 注册终局恢复
	os.Setenv("GH_TOKEN", "")
	return srv
}

// fake321Docs 假文档库：connectops-gh owner 声明 + gh-issue-trigger workflow 声明
// （issue-list params.repo=core_system_workservice——与生产声明同词形）。
func fake321Docs() *fake321Repo {
	return &fake321Repo{objs: map[string]*repository.Object{
		"ConnectorOps/global/connectops-gh": {Kind: "ConnectorOps", Name: "connectops-gh",
			Content: []byte("apiVersion: core/v1\nkind: ConnectorOps\nspec:\n  config:\n    owner: test-org\n")},
		"Workflow/global/gh-issue-trigger": {Kind: "Workflow", Name: "gh-issue-trigger",
			Content: []byte("apiVersion: core/v1\nkind: Workflow\nspec:\n  phases:\n    - {name: gh-issue-fetch, phase: Idle, unit: connectops, connector: connectops-gh, op: issue-list, params: {repo: core_system_workservice, state: open}}\n")},
	}}
}

// TestIssueBodyReadDeclRepoFallback gh 直读 404（锚 repo 词=workflow 名，#321 生产词形）
// → 按 Workflow 声明 issue-list params.repo 回退重读生效（原文拿到，不再三路全空死锁）。
func TestIssueBodyReadDeclRepoFallback(t *testing.T) {
	withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		if strings.Contains(req.URL.Path, "/repos/test-org/core_system_workservice/issues/318") {
			_ = json.NewEncoder(w).Encode(map[string]string{"title": "bug(gh-issue-trigger): 三路全空", "body": "派发前正文获取恒失败"})
			return
		}
		http.NotFound(w, req) // test-org/gh-issue-trigger#318 等一律 404
	})
	text, reason := issueBodyRead(fake321Docs(), "gh-issue-trigger", 318)
	if text == "" {
		t.Fatalf("声明仓回退应拿到原文，实际空（reason=%s）", reason)
	}
	for _, word := range []string{"#318", "三路全空", "派发前正文获取恒失败"} {
		if !strings.Contains(text, word) {
			t.Fatalf("原文缺 %q: %q", word, text)
		}
	}
	if reason != "" {
		t.Fatalf("成功路 reason 应为空，got %q", reason)
	}
}

// TestIssueBodyReadDeclFallbackOff 声明缺席（workflow 对象不在册）=不回退不编造，
// 404 因由如实上报。
func TestIssueBodyReadDeclFallbackOff(t *testing.T) {
	withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		http.NotFound(w, req)
	})
	docs := &fake321Repo{objs: map[string]*repository.Object{
		"ConnectorOps/global/connectops-gh": {Kind: "ConnectorOps", Name: "connectops-gh",
			Content: []byte("spec:\n  config:\n    owner: test-org\n")},
	}}
	text, reason := issueBodyRead(docs, "gh-issue-trigger", 318)
	if text != "" {
		t.Fatalf("不可达仓应诚实缺席，got %q", text)
	}
	if !strings.Contains(reason, "HTTP 404") || !strings.Contains(reason, "锚 repo 词疑似 workflow 名") {
		t.Fatalf("404 因由应显式注记锚词形疑点，got %q", reason)
	}
}

// TestIssueUnreadableReasonsDistinct 三路各有独立失败因由：gh 直读/planItem 回补/对象 spec
// 内联——每路因由词非空且互不雷同（#321 排障成本收敛）。
func TestIssueUnreadableReasonsDistinct(t *testing.T) {
	withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		http.NotFound(w, req)
	})
	memo := workflow.NewRunMemo()
	memo.Set(51, "planItem", map[string]any{
		"involved": "Repository/global/another-missing-repo-321#888",
		"key":      "k321",
	})
	run := workflow.RunRecord{Run: 51, Involved: "Repository/global/no-such-repo-xyz-321#999999"}
	whys := issueUnreadableReasons(fake321Docs(), run, memo)
	if len(whys) != 3 {
		t.Fatalf("应三路逐路因由，got %d 路: %v", len(whys), whys)
	}
	if !strings.HasPrefix(whys[0], "gh直读=") || !strings.Contains(whys[0], "HTTP 404") || !strings.Contains(whys[0], "no-such-repo-xyz-321") {
		t.Fatalf("gh直读因由应带 404 与锚词，got %q", whys[0])
	}
	if !strings.HasPrefix(whys[1], "planItem回补=") || !strings.Contains(whys[1], "another-missing-repo-321") {
		t.Fatalf("planItem 回补因由应带自身锚词（独立因由），got %q", whys[1])
	}
	if !strings.HasPrefix(whys[2], "对象spec内联=") || !strings.Contains(whys[2], "非 Proposal/Workflow 不适用") {
		t.Fatalf("对象 spec 内联因由应注记词形不适用，got %q", whys[2])
	}
	if whys[0] == whys[1] || whys[1] == whys[2] || whys[0] == whys[2] {
		t.Fatalf("三路因由应互不雷同: %v", whys)
	}
}

// TestSpawnGateReasonsInFailureMessage gate 失败终态理由随三路因由（不再只说「全空」）。
func TestSpawnGateReasonsInFailureMessage(t *testing.T) {
	withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		http.NotFound(w, req)
	})
	memo := workflow.NewRunMemo()
	memo.Set(52, "planItem", map[string]any{
		"involved": "Repository/global/no-such-repo-xyz-321#999999",
		"key":      "k321",
	})
	spawns := workflow.NewServiceSpawnLog(nil)
	var logs []string
	b := newServiceSpawnBridge(spawns, "127.0.0.1:1", nil, fake321Docs(), memo, func(f string, a ...any) {
		logs = append(logs, fmt.Sprintf(f, a...))
	})
	run := workflow.RunRecord{Run: 52, Workflow: "gh-issue-trigger", Phase: "Executing", Involved: "Repository/global/no-such-repo-xyz-321#999999"}
	node := workflow.NodeView{Name: "developer-system", Phase: "Executing", Service: "developer-system", Op: "develop"}
	b.SpawnFromRun(run, node)
	st := waitSpawnStatus(t, spawns, workflow.SpawnFailed, 1)
	if st.Records[0].Status != workflow.SpawnFailed {
		t.Fatalf("#281 闸应落 failed，got=%q", st.Records[0].Status)
	}
	joined := strings.Join(logs, " ")
	if !strings.Contains(joined, "三路全空，逐路因由") || !strings.Contains(joined, "HTTP 404") {
		t.Fatalf("闸日志应随逐路因由（含 gh 直读 404），got %q", joined)
	}
}
