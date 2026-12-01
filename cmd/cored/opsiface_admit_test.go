package main

// opsiface_admit_test.go —— OpsInterface 声明准入单测（#212 R2/R3 写路径闸）：
// must 无满足者=拒绝；provides/implements 满足=过；optional/disable 跳过；
// Workflow service 节点引用的 service 依赖未满足=声明期拒绝（故障前移）。
import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type fakeRepo struct {
	objs []*repository.Object
}

func (f *fakeRepo) Get(_ context.Context, _, _, _ string) (*repository.Object, error) {
	return nil, repository.ErrNotFound
}
func (f *fakeRepo) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	var out []*repository.Object
	for _, o := range f.objs {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out, nil
}
func (f *fakeRepo) Write(_ context.Context, _ *repository.Object, _, _ string) (int64, string, error) {
	return 0, "", nil
}
func (f *fakeRepo) Watch(_ context.Context) (<-chan string, error) { return nil, nil }
func (f *fakeRepo) Close() error                                   { return nil }

// 对象下标（ifaceAdmitTestRepo 稳定序）：
//  0=builtin-gh（provides gh-issue）  1=builtin-stat（requires gh-issue+session-stats must）
//  2=connectops-magpie（implements session-stats）
func ifaceAdmitTestRepo() *fakeRepo {
	return &fakeRepo{objs: []*repository.Object{
		{Kind: "ServiceDesc", Scope: "builtin", Name: "builtin-gh", Content: []byte("---\nname: builtin-gh\ndocType: ServiceDesc\nscope: builtin\n---\n\nspec:\n  provides:\n    - {interface: gh-issue, impl: ops}\n")},
		{Kind: "ServiceDesc", Scope: "builtin", Name: "builtin-stat", Content: []byte("---\nname: builtin-stat\ndocType: ServiceDesc\nscope: builtin\n---\n\nspec:\n  requires:\n    - {interface: gh-issue, level: must}\n    - {interface: session-stats, level: must}\n")},
		{Kind: "ConnectorOps", Scope: "global", Name: "connectops-magpie", Content: []byte("apiVersion: core/v1\nkind: ConnectorOps\nmetadata: {name: connectops-magpie, scope: global}\nspec:\n  workservice: ws\n  implements: [Interface/builtin/connector/session-stats]\n  ops: [session-summary]\n")},
	}}
}

func svcRaw(requires string) []byte {
	return []byte("---\nname: builtin-stat\ndocType: ServiceDesc\nscope: builtin\n---\n\nspec:\n" + requires)
}

// TestServiceAdmitMustUnsat R2：must 无满足者=准入拒绝；optional/disable=过；空 level=must 缺省同闸。
func TestServiceAdmitMustUnsat(t *testing.T) {
	// 仅 builtin-gh（provides gh-issue）在库：session-stats 无实现者 → must 未满足。
	admit := opsIfaceServiceAdmit(&fakeRepo{objs: ifaceAdmitTestRepo().objs[:1]})
	err := admit(svcRaw("  requires:\n    - {interface: gh-issue, level: must}\n    - {interface: session-stats, level: must}\n"))
	if err == nil || !strings.Contains(err.Error(), "R2") || !strings.Contains(err.Error(), "session-stats") {
		t.Fatalf("must 无满足者应拒绝，得 %v", err)
	}
	// 已满足的 gh-issue 不入缺口（缺口仅未满足项）。
	if strings.Count(err.Error(), "无满足者") != 1 {
		t.Fatalf("缺口应仅 session-stats 一项: %v", err)
	}
	// 空 level=must 缺省（无任何满足者）。
	if err := admit(svcRaw("  requires:\n    - {interface: never-any}\n")); err == nil {
		t.Fatalf("缺省 must 同闸应拒绝")
	}
	// magpie implements 在库 → session-stats 满足；optional/disable 跳过。
	full := ifaceAdmitTestRepo()
	if err := opsIfaceServiceAdmit(full)(svcRaw("  requires:\n    - {interface: gh-issue, level: must}\n    - {interface: session-stats, level: must}\n    - {interface: never-provided, level: optional}\n    - {interface: another, level: disable}\n")); err != nil {
		t.Fatalf("must 满足者可达（optional/disable 跳过）应过，得 %v", err)
	}
}

// TestWorkflowAdmitServiceDeps R3：service 节点引用的 service must 依赖未满足=声明期拒绝。
func TestWorkflowAdmitServiceDeps(t *testing.T) {
	wf := []byte("apiVersion: core/v1\nkind: Workflow\nmetadata: {name: wf, scope: global}\nspec:\n  phases:\n    - {name: go, unit: service, service: builtin-stat}\n")
	if err := opsIfaceWorkflowAdmit(ifaceAdmitTestRepo())(wf); err != nil {
		t.Fatalf("依赖满足应过，得 %v", err)
	}
	// 撤掉 magpie implements（index 2）→ builtin-stat 的 session-stats must 未满足 → 拒绝。
	repo2 := &fakeRepo{objs: ifaceAdmitTestRepo().objs[:2]}
	err := opsIfaceWorkflowAdmit(repo2)(wf)
	if err == nil || !strings.Contains(err.Error(), "R3") || !strings.Contains(err.Error(), "builtin-stat") {
		t.Fatalf("must 依赖未满足应拒绝，得 %v", err)
	}
	// 无 service 节点=零闸域。
	if err := opsIfaceWorkflowAdmit(repo2)([]byte("apiVersion: core/v1\nkind: Workflow\nmetadata: {name: wf2, scope: global}\nspec:\n  phases:\n    - {name: go, unit: agent}\n")); err != nil {
		t.Fatalf("无 service 节点应零闸域，得 %v", err)
	}
}

// TestWorkflowServiceRefs 锚集投影（去重、非 service 节点不计）。
func TestWorkflowServiceRefs(t *testing.T) {
	raw := []byte("spec:\n  phases:\n    - {name: a, unit: service, service: s1}\n    - {name: b, unit: service, service: s1}\n    - {name: c, unit: agent}\n    - {name: d, unit: service, service: s2}\n")
	got := workflowServiceRefs(raw)
	if len(got) != 2 || got[0] != "s1" || got[1] != "s2" {
		t.Fatalf("锚集投影不符: %v", got)
	}
}
