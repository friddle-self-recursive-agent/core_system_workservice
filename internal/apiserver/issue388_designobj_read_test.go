// issue388_designobj_read_test.go —— #388 验收：设计仓 Doc 对象锚（kind=Doc,
// scope=design/<repo>, name=仓内路径）经 /v1/objects 单取读面路由到 docrepo（git HEAD），
// 不再 404/502 死链；非设计词形零翻转；失败显式 404 + 环节归因不裸 502。
package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const issue388Scheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
  eventTypes:
    - {type: DocApplied, source: core, defaultLevel: info, route: owner-workflow}
`

// issue388Objects 普通对象源（记录 Get 入参，证明设计词形没落到 docs DB）。
type issue388Objects struct {
	gets []string
	obj  *repository.Object
}

func (f *issue388Objects) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	f.gets = append(f.gets, kind+"/"+scope+"/"+name)
	if f.obj == nil {
		return nil, repository.ErrNotFound
	}
	return f.obj, nil
}
func (f *issue388Objects) List(_ context.Context, _, _ string) ([]*repository.Object, error) {
	return nil, nil
}

// issue388DesignDocs docrepo 假面（只读最小集；err 非 nil 时原样上抛供错误映射测试）。
type issue388DesignDocs struct {
	docs  map[string]string
	err   error
	reads []string
}

func (f *issue388DesignDocs) List() ([]docrepo.File, error) { return nil, nil }
func (f *issue388DesignDocs) Read(repo, path string) (*docrepo.Doc, error) {
	f.reads = append(f.reads, repo+"/"+path)
	if f.err != nil {
		return nil, f.err
	}
	key := repo + "/" + path
	s, ok := f.docs[key]
	if !ok {
		return nil, docrepo.ErrNotFound
	}
	return &docrepo.Doc{Repo: repo, Path: path, Sha: "sha388", Bytes: len(s),
		Content: []byte(s), ContentStr: s}, nil
}
func (f *issue388DesignDocs) ReadSidecar(repo, path string) (*docrepo.Doc, error) {
	return f.Read(repo, path)
}
func (f *issue388DesignDocs) Apply(_ context.Context, _ docrepo.ApplyRequest) (*docrepo.Result, error) {
	return nil, docrepo.ErrNoRepo
}
func (f *issue388DesignDocs) WriteEnabled() bool { return false }

func issue388Server(t *testing.T, objs *issue388Objects, dd DesignDocs) *httptest.Server {
	t.Helper()
	sch, err := scheme.Load([]byte(issue388Scheme))
	if err != nil {
		t.Fatal(err)
	}
	var opts []Option
	if dd != nil {
		opts = append(opts, WithDesignDocs(dd))
	}
	ts := httptest.NewServer(New(sch, objs, nil, nil, nil, nil, nil, nil, nil, opts...))
	t.Cleanup(ts.Close)
	return ts
}

func issue388Get(t *testing.T, ts *httptest.Server, path string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("响应非 JSON（%s）: %v", path, err)
	}
	return resp.StatusCode, out
}

// 三词形（index 锚 %2F / console query / 冒号形）全部命中同一份设计仓文档，且零 docs DB 读。
func TestIssue388DesignDocObjectRead(t *testing.T) {
	const body = "# Rule — 文档规则\n\nR-DOC-1 终态展示\n"
	dd := &issue388DesignDocs{docs: map[string]string{"core_design/rule/rule_doc.md": body}}
	objs := &issue388Objects{}
	ts := issue388Server(t, objs, dd)
	for _, path := range []string{
		"/v1/objects/Doc/design%2Fcore_design/rule%2Frule_doc.md",       // 装配上下文锚词形
		"/v1/objects/Doc/rule%2Frule_doc.md?scope=design%2Fcore_design", // console api.object()
		"/v1/objects/Doc/design%3Acore_design/rule%3Arule_doc.md",       // 冒号兼容词形
		"/v1/objects/DesignDoc/design%2Fcore_design/rule%2Frule_doc.md", // #350 写面同族 kind
	} {
		code, out := issue388Get(t, ts, path)
		if code != http.StatusOK {
			t.Fatalf("GET %s 应 200，得 %d: %v", path, code, out)
		}
		if out["content"] != body || out["source"] != "design-repo" {
			t.Fatalf("GET %s 正文/来源不符: %v", path, out)
		}
		if out["repo"] != "core_design" || out["path"] != "rule/rule_doc.md" || out["sha"] != "sha388" {
			t.Fatalf("GET %s repo/path/sha 不符: %v", path, out)
		}
	}
	if len(objs.gets) != 0 {
		t.Fatalf("设计词形不应落 docs DB 读面，实际 calls=%v", objs.gets)
	}
	if len(dd.reads) != 4 {
		t.Fatalf("设计词形应走 docrepo 读面 4 次，实际 calls=%v", dd.reads)
	}
}

// 四个失败环节全部显式 404 + stage 归因（design 面缺席/仓未注册/HEAD 无文件/路径越权），
// 且内部错误细节（git 输出、宿主路径）不透出。
func TestIssue388DesignDocReadFailures(t *testing.T) {
	const path = "/v1/objects/Doc/design%2Fcore_design/rule%2Frule_doc.md"
	cases := []struct {
		name, stage string
		dd          DesignDocs
		err         error
	}{
		{name: "面缺席", stage: "设计文档读面未装配", dd: nil},
		{name: "仓未注册", stage: "设计仓未注册", dd: &issue388DesignDocs{}, err: docrepo.ErrNoRepo},
		{name: "HEAD 无文件", stage: "设计仓 HEAD 无此文件", dd: &issue388DesignDocs{}},
		{name: "路径越权", stage: "路径越权", dd: &issue388DesignDocs{}, err: docrepo.ErrForbidden},
		{name: "git 故障", stage: "设计仓 git 读面故障", dd: &issue388DesignDocs{},
			err: errors.New("git cat-file: /home/friddle/secret/path fatal: bad revision")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.err != nil {
				c.dd.(*issue388DesignDocs).err = c.err
			}
			ts := issue388Server(t, &issue388Objects{}, c.dd)
			code, out := issue388Get(t, ts, path)
			if code != http.StatusNotFound {
				t.Fatalf("应显式 404，得 %d: %v", code, out)
			}
			errText, _ := out["error"].(string)
			if !strings.Contains(errText, c.stage) {
				t.Fatalf("错误应带环节 %q，得 %q", c.stage, errText)
			}
			if got, _ := out["stage"].(string); got == "" {
				t.Fatalf("缺机读 stage 归因: %v", out)
			}
			if strings.Contains(errText, "/home/friddle") || strings.Contains(errText, "bad revision") {
				t.Fatalf("内部路径/git 细节不得回传: %q", errText)
			}
		})
	}
}

// 非设计词形零翻转：普通对象照走 docs DB；越界设计词形也不碰 docrepo（防双解码穿越）。
func TestIssue388NonDesignUnchanged(t *testing.T) {
	dd := &issue388DesignDocs{docs: map[string]string{"core_design/rule/rule_doc.md": "design body"}}
	objs := &issue388Objects{obj: &repository.Object{Kind: "Workflow", Scope: "global",
		Name: "wf", ResourceVersion: 7, Content: []byte("workflow body")}}
	ts := issue388Server(t, objs, dd)

	code, out := issue388Get(t, ts, "/v1/objects/Workflow/global/wf")
	if code != http.StatusOK || out["content"] != "workflow body" || out["resourceVersion"] != float64(7) {
		t.Fatalf("普通对象读面被误改: %d %v", code, out)
	}
	if len(objs.gets) != 1 || objs.gets[0] != "Workflow/global/wf" {
		t.Fatalf("普通对象应走 docs DB 一次: %v", objs.gets)
	}

	// 越界 ../ 在词形解析期拒绝 → 不达 docrepo（普通对象源给 404 也不冒充设计文档）。
	objs.obj = nil
	code, _ = issue388Get(t, ts, "/v1/objects/Doc/design%2Fcore_design/..%2Fetc%2Fpasswd.md")
	if code != http.StatusNotFound {
		t.Fatalf("越界词形应 404，得 %d", code)
	}
	if len(dd.reads) != 0 {
		t.Fatalf("越界词形不应触 docrepo: %v", dd.reads)
	}
}
