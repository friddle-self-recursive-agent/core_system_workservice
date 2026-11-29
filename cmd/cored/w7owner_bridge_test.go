// w7owner_bridge_test.go —— issue #102 装配层桥单测：文档库读面装配（spec.owner/holders/
// 通道）、env 降级输入、TriggerRecord→OwnerRequest 投影、DispatchRequested 序列化与出站。
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// w7OwnerFakeRepo 最小 Repository 假实现（只读面 Get/List；写/watch/close 桩满足接口）。
type w7OwnerFakeRepo struct {
	objs []*repository.Object
}

func (f *w7OwnerFakeRepo) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	for _, o := range f.objs {
		if o.Kind == kind && o.Scope == scope && o.Name == name {
			return o, nil
		}
	}
	return nil, context.Canceled // 缺席
}

func (f *w7OwnerFakeRepo) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	var out []*repository.Object
	for _, o := range f.objs {
		if o.Kind == kind && (scope == "" || o.Scope == scope) {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *w7OwnerFakeRepo) Write(context.Context, *repository.Object, string, string) (int64, string, error) {
	return 0, "", nil
}
func (f *w7OwnerFakeRepo) Watch(context.Context) (<-chan string, error) { return nil, nil }
func (f *w7OwnerFakeRepo) Close() error                                 { return nil }

func w7OwnerRepoFixture() *w7OwnerFakeRepo {
	return &w7OwnerFakeRepo{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "wf-with-owner", Content: []byte("spec:\n  owner: Agent/systems/devops/lead\n  phases: [a]\n")},
		{Kind: "Workflow", Scope: "global", Name: "wf-no-owner", Content: []byte("spec:\n  phases: [a]\n")},
		{Kind: "Role", Scope: "global", Name: "admin", Content: []byte("status:\n  holders: [user-alice, user-bob]\n")},
		{Kind: "Notification", Scope: "global", Name: "mail-chan", Content: []byte("spec:\n  channel: {kind: im, provider: lark}\n  route: {to: role-holders}\n")},
		{Kind: "Notification", Scope: "global", Name: "webhook-chan", Content: []byte("spec:\n  channel: {kind: webhook, provider: x}\n  route: {to: other}\n")},
		{Kind: "Notification", Scope: "global", Name: "broken", Content: []byte("spec: [unclosed\n")},
	}}
}

// TestW7OwnerSpecOwnerResolver Workflow 对象 spec.owner 读取（命中/缺席/损坏/零 repo）。
func TestW7OwnerSpecOwnerResolver(t *testing.T) {
	r := W7OwnerSpecOwnerResolver(w7OwnerRepoFixture())
	if got := r.OwnerOf("wf-with-owner"); got != "Agent/systems/devops/lead" {
		t.Fatalf("spec.owner 读取不符: %q", got)
	}
	if got := r.OwnerOf("wf-no-owner"); got != "" {
		t.Fatalf("未声明 spec.owner 应空串: %q", got)
	}
	if got := r.OwnerOf("missing"); got != "" {
		t.Fatalf("缺席 workflow 应空串: %q", got)
	}
	if got := W7OwnerSpecOwnerResolver(nil).OwnerOf("any"); got != "" {
		t.Fatalf("零 repo 应空串: %q", got)
	}
}

// TestW7OwnerRoleHoldersResolver Role/global/admin status.holders 读取（只读 admin、缺席诚实空）。
func TestW7OwnerRoleHoldersResolver(t *testing.T) {
	f := W7OwnerRoleHoldersResolver(w7OwnerRepoFixture())
	got := f("role/global/admin")
	if len(got) != 2 || got[0] != "user-alice" || got[1] != "user-bob" {
		t.Fatalf("holders 读取不符: %v", got)
	}
	if got := f("role/global/other"); len(got) != 0 {
		t.Fatalf("非 admin 角色应零 holders: %v", got)
	}
	if got := W7OwnerRoleHoldersResolver(nil)("role/global/admin"); len(got) != 0 {
		t.Fatalf("零 repo 应零 holders: %v", got)
	}
	// 缺席 Role 对象。
	empty := &w7OwnerFakeRepo{}
	if got := W7OwnerRoleHoldersResolver(empty)("role/global/admin"); len(got) != 0 {
		t.Fatalf("缺席 admin 对象应零 holders: %v", got)
	}
}

// TestW7OwnerChannelsResolver Notification 通道读取（只收 role-holders 族、跳过损坏对象）。
func TestW7OwnerChannelsResolver(t *testing.T) {
	f := W7OwnerChannelsResolver(w7OwnerRepoFixture())
	got := f("user-alice")
	if len(got) != 1 || got[0] != "im/mail-chan" {
		t.Fatalf("通道读取应只含 role-holders 族 im/mail-chan: %v", got)
	}
	if got := W7OwnerChannelsResolver(nil)("user-alice"); len(got) != 0 {
		t.Fatalf("零 repo 应零通道: %v", got)
	}
}

// TestW7OwnerEnvHoldersResolver env 降级输入（逗号分隔、空白裁剪、角色匹配）。
func TestW7OwnerEnvHoldersResolver(t *testing.T) {
	t.Setenv(W7OwnerEnvHolders, " user-1 , user-2 ,, ")
	t.Setenv(W7OwnerEnvAdminRole, "")
	f := W7OwnerEnvHoldersResolver()
	got := f("role/global/admin")
	if len(got) != 2 || got[0] != "user-1" || got[1] != "user-2" {
		t.Fatalf("env holders 解析不符: %v", got)
	}
	if got := f("role/global/other"); len(got) != 0 {
		t.Fatalf("角色不匹配应零 holders: %v", got)
	}
	// 空 env=零 holders（诚实未绑定）。
	t.Setenv(W7OwnerEnvHolders, "")
	if got := W7OwnerEnvHoldersResolver()("role/global/admin"); len(got) != 0 {
		t.Fatalf("空 env 应零 holders: %v", got)
	}
}

// TestW7OwnerDeps 装配全依赖（零 repo 仍可装配，诚实降级不 panic）。
func TestW7OwnerDeps(t *testing.T) {
	deps := W7OwnerDeps(w7OwnerRepoFixture(), func(e string) bool { return e == workflow.ExecAgent })
	if deps.SpecOwner == nil || deps.RoleHolders == nil || deps.UserChannels == nil || deps.Wired == nil {
		t.Fatal("全依赖应就位")
	}
	res := workflow.ResolveOwner(workflow.OwnerRequest{Involved: "Doc/devops/design", EventType: "DocApplied"}, deps)
	if res.Owner != workflow.OwnerRootAgent || res.DispatchPath != workflow.DispatchPathFallback {
		t.Fatalf("装配后无 owner 应 root 兜底: %+v", res)
	}
	if res.HonestEmpty || len(res.CC) != 2 || !res.Wired {
		t.Fatalf("装配后应解析出 holders + wired: %+v", res)
	}
	// 零 repo 装配不 panic，诚实空态。
	zero := W7OwnerDeps(nil, nil)
	resZero := workflow.ResolveOwner(workflow.OwnerRequest{Involved: "Doc/devops/design"}, zero)
	if resZero.DispatchPath != workflow.DispatchPathFallback || !resZero.HonestEmpty || resZero.Wired {
		t.Fatalf("零 repo 应诚实空态: %+v", resZero)
	}
}

// TestW7OwnerRequestFrom TriggerRecord+Decision → OwnerRequest 投影（含 exec 缺省）。
func TestW7OwnerRequestFrom(t *testing.T) {
	rec := workflow.TriggerRecord{Involved: "Doc/devops/design", Type: "DocApplied"}
	d := workflow.DispatchDecision{Route: "owner-workflow", Exec: workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "owner"}}
	req := W7OwnerRequestFrom(rec, d, "core-workflow", "")
	if req.Involved != "Doc/devops/design" || req.EventType != "DocApplied" || req.Workflow != "core-workflow" || req.Executor != workflow.ExecWorkflow {
		t.Fatalf("投影不符: %+v", req)
	}
	if req.ExplicitOwner != "" {
		t.Fatal("空显式 owner 应缺席")
	}
	// 空 Exec 缺省 workflow 面。
	d2 := workflow.DispatchDecision{Route: "owner-workflow"}
	if got := W7OwnerRequestFrom(rec, d2, "", "").Executor; got != workflow.ExecWorkflow {
		t.Fatalf("空 Exec 应缺省 workflow，得 %q", got)
	}
}

// TestW7OwnerDispatchRequestedJSON 序列化含关键载荷键（owner/依据/兜底/execution）。
func TestW7OwnerDispatchRequestedJSON(t *testing.T) {
	req := workflow.OwnerRequest{Involved: "Doc/devops/design", EventType: "DocApplied"}
	res := workflow.ResolveOwner(req, W7OwnerDeps(w7OwnerRepoFixture(), func(e string) bool { return true }))
	view := workflow.BuildDispatchRequested(req, res, "evt-7", "owner-workflow")
	b, err := W7OwnerDispatchRequestedJSON(view)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if m["owner"] != workflow.OwnerRootAgent || m["ownerBasis"] != workflow.OwnerBasisRootAgent ||
		m["dispatchPath"] != workflow.DispatchPathFallback || m["fallbackUsed"] != true {
		t.Fatalf("关键载荷键不符: %v", m)
	}
	exec, _ := m["exec"].(map[string]any)
	if exec["target"] != "root" || exec["executor"] != workflow.ExecAgent || exec["wired"] != true {
		t.Fatalf("execution 投影不符: %v", exec)
	}
}

// TestW7OwnerPostDispatchRequested HTTP 出站（成功/非 2xx/空 URL 诚实降级）。
func TestW7OwnerPostDispatchRequested(t *testing.T) {
	var gotBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("应 POST application/json，得 %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	view := workflow.DispatchRequestedView{Type: "DocApplied", Owner: workflow.OwnerRootAgent,
		DispatchPath: workflow.DispatchPathFallback}
	if err := W7OwnerPostDispatchRequested(ts.URL, view, ts.Client()); err != nil {
		t.Fatalf("出站应成功: %v", err)
	}
	if gotBody["owner"] != workflow.OwnerRootAgent {
		t.Fatalf("出站载荷不符: %v", gotBody)
	}
	// 非 2xx=error（不静默吞）。
	tsFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer tsFail.Close()
	if err := W7OwnerPostDispatchRequested(tsFail.URL, view, tsFail.Client()); err == nil || !strings.Contains(err.Error(), "非 2xx") {
		t.Fatalf("非 2xx 应显式 error，得 %v", err)
	}
	// 空 URL=诚实零出站 error（不冒充已发）。
	if err := W7OwnerPostDispatchRequested("", view, nil); err == nil || !strings.Contains(err.Error(), "未配置") {
		t.Fatalf("空 URL 应显式 error，得 %v", err)
	}
}

// TestW7OwnerEventURL 出站面 env 优先级（专属优先，降级复用 w5drain）。
func TestW7OwnerEventURL(t *testing.T) {
	t.Setenv(W7OwnerEnvEventURL, "http://owner.example/events")
	t.Setenv(W5DrainEnvEvent, "http://drain.example/events")
	if got := W7OwnerEventURL(); got != "http://owner.example/events" {
		t.Fatalf("专属 env 应优先: %q", got)
	}
	t.Setenv(W7OwnerEnvEventURL, "")
	if got := W7OwnerEventURL(); got != "http://drain.example/events" {
		t.Fatalf("应降级复用 w5drain: %q", got)
	}
}
