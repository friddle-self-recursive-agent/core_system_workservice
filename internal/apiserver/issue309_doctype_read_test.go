// issue309_doctype_read_test.go —— issue #309 回归锚：DocumentDiff 判决文档对象直读
// 「kind not registered」——DocType 词形被当 kind 注册闸直读拒绝。修法=读面统一：
// 单取面存库现读（行在即可读，kind 注册闸属于写面 apply）；清单面词形准入=kind ∪
// docType 注册表。泛化口径（#309 评论扩围）：Task 运行时记录词形同判——scheme 陈旧
// 缺词形时凡存库有行皆可读；未注册且无存库行才给诚实 404。写面 apply 闸零改动。
package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// issue309FullScheme 装载期 scheme（DocumentDiff/Task 以 kind 词形在场——种子写入经写面
// 注册闸）；staleScheme 模拟生产陈旧 scheme：kinds 缺 DocumentDiff/Task，仅 docType 留
// DocumentDiff 词形（scheme.yaml docTypes 真相源）。Replace 后读面按新口径放行。
const issue309FullScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: Task, builtin: true, storage: global/tasks/<name>.yaml}
    - {kind: DocumentDiff, builtin: true, storage: global/docdiffs/<name>.yaml}
  docTypes:
    - {name: DocumentDiff, category: runtime, sections: [changes, verdict], writers: [workflow-engine], appliesTo: ServiceInstance, admission: normal}
`

const issue309StaleScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
  docTypes:
    - {name: DocumentDiff, category: runtime, sections: [changes, verdict], writers: [workflow-engine], appliesTo: ServiceInstance, admission: normal}
`

func issue309Server(t *testing.T) (*scheme.Scheme, *httptest.Server) {
	t.Helper()
	sch, err := scheme.Load([]byte(issue309FullScheme))
	if err != nil {
		t.Fatalf("载入 scheme 失败: %v", err)
	}
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	ctx := context.Background()
	seed := []*repository.Object{
		{Kind: "DocumentDiff", Name: "inneragent-doc-apply-proposal-global-proposal-x", Scope: "global",
			Content: []byte("apiVersion: core/v1\nkind: DocumentDiff\nmetadata: {name: inneragent-doc-apply-proposal-global-proposal-x, scope: global}\nspec: {target: Proposal/global/proposal-x, verdict: 批准——变更影响面可控}\n")},
		{Kind: "Task", Name: "req-proposal-discuss-and-reapply", Scope: "global",
			Content: []byte("apiVersion: core/v1\nkind: Task\nmetadata: {name: req-proposal-discuss-and-reapply, scope: global}\nspec: {title: 提案讨论后重投}\n")},
	}
	for _, o := range seed {
		if _, _, err := repo.Write(ctx, o, "seed", ""); err != nil {
			t.Fatalf("seed %s: %v", o.Name, err)
		}
	}
	ts := httptest.NewServer(New(sch, repo, nil, nil, nil, nil, nil, nil, nil))
	return sch, ts
}

func TestIssue309DocTypeAnchorDirectRead(t *testing.T) {
	sch, ts := issue309Server(t)
	defer ts.Close()	// 陈旧化：kinds 缺 DocumentDiff/Task（模拟生产 scheme 装载缺词形）。
	stale, err := scheme.Load([]byte(issue309StaleScheme))
	if err != nil {
		t.Fatal(err)
	}
	sch.Replace(stale)

	// 1) DocumentDiff 锚直读（chips 词形 kind/scope/name 三段）：200 + 正文含 verdict 判决。
	code, body := get(t, ts, "/v1/objects/DocumentDiff/global/inneragent-doc-apply-proposal-global-proposal-x")
	if code != http.StatusOK {
		t.Fatalf("DocumentDiff 锚直读 = %d %v（要 200——docType 词形读面放行）", code, body)
	}
	if body["kind"] != "DocumentDiff" || body["scope"] != "global" {
		t.Errorf("直读键不符: %v %v", body["kind"], body["scope"])
	}
	if content, _ := body["content"].(string); !strings.Contains(content, "verdict: 批准") {
		t.Errorf("直读正文缺 verdict 判决节: %s", content)
	}
	// 1b) 查询形（两段 + ?scope=）同读面。
	code, body = get(t, ts, "/v1/objects/DocumentDiff/inneragent-doc-apply-proposal-global-proposal-x?scope=global")
	if code != http.StatusOK {
		t.Fatalf("DocumentDiff 查询形直读 = %d %v", code, body)
	}
	// 2) Task 运行时记录词形同判（泛化口径：存库现读，非特判 DocumentDiff）——锚词形。
	code, body = get(t, ts, "/v1/objects/Task/global/req-proposal-discuss-and-reapply")
	if code != http.StatusOK {
		t.Fatalf("Task 直读 = %d %v（要 200）", code, body)
	}
	if content, _ := body["content"].(string); !strings.Contains(content, "req-proposal-discuss-and-reapply") {
		t.Errorf("Task 直读正文不符: %s", content)
	}
	// 3) docType 词形清单面放行（词形准入=kind ∪ docType）。
	code, body = get(t, ts, "/v1/objects/DocumentDiff")
	if code != http.StatusOK || body["count"] != float64(1) {
		t.Errorf("DocumentDiff 清单 = %d %v", code, body)
	}
	// 4) 未注册词形仍拒（诚实词形）：清单 404；单取（行不在）404 带指引。
	code, _ = get(t, ts, "/v1/objects/Nope")
	if code != http.StatusNotFound {
		t.Errorf("未注册清单 = %d（要 404）", code)
	}
	code, body = get(t, ts, "/v1/objects/Nope/absent?scope=global")
	if code != http.StatusNotFound || !strings.Contains(body["error"].(string), "未注册") {
		t.Errorf("未注册且无行 = %d %v（要 404 诚实词形）", code, body)
	}
	// 5) 写闸仍在：apply 面未配置=405，读面放宽未旁路写路径。
	resp, err := http.Post(ts.URL+"/v1/apply", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("apply 写面 = %d（要 405——写闸未放宽）", resp.StatusCode)
	}
}
