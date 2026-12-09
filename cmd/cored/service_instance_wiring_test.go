// service_instance_wiring_test.go —— issue #392 ServiceInstance 现实面接线回归：
// spawn 受理 upsert 实例（缺席建/在册续命）、ServiceDesc 缺席不发明、repo 缺席零翻转、
// 健康读面声明×实例对账与心跳新鲜窗口。
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const instWiringScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: t, scope: global}
spec:
  version: t
  kinds:
    - {kind: Scheme, builtin: true, storage: "Scheme.yaml", spec: {version: "!string"}}
    - {kind: ServiceDesc, builtin: true, storage: "systems/<s>/<name>.yaml", spec: {name: "!string"}}
    - {kind: ServiceInstance, builtin: true, storage: "systems/<s>/instances/<name>.yaml", spec: {name: "!string"}}
`

func instWiringRepo(t *testing.T) *repository.SQLiteRepo {
	t.Helper()
	sch, err := scheme.Load([]byte(instWiringScheme))
	if err != nil {
		t.Fatalf("scheme: %v", err)
	}
	repo, err := repository.OpenSQLite("", sch, &repository.Options{}, "")
	if err != nil {
		t.Fatalf("docs db: %v", err)
	}
	ctx := context.Background()
	for _, o := range []*repository.Object{
		{Kind: "ServiceDesc", Scope: "dev", Name: "developer-system", Content: []byte("apiVersion: core/v1\nkind: ServiceDesc\nmetadata: {name: developer-system}\nspec:\n  instances:\n    - {name: developer-system, agentRefs: [dsh]}\n")},
		{Kind: "ServiceDesc", Scope: "dev", Name: "ghost-system", Content: []byte("apiVersion: core/v1\nkind: ServiceDesc\nmetadata: {name: ghost-system}\nspec: {}\n")},
	} {
		if _, _, err := repo.Write(ctx, o, "test", "fixture"); err != nil {
			t.Fatalf("seed ServiceDesc: %v", err)
		}
	}
	return repo
}

func TestUpsertServiceInstanceCreatesAndRenews(t *testing.T) {
	repo := instWiringRepo(t)
	rec := workflow.ServiceSpawnRecord{Run: 29768, Workflow: "daily-page-audit", Node: "verify", Service: "developer-system", Op: "develop"}
	if err := upsertServiceInstance(repo, "developer-system", "session-abc", rec); err != nil {
		t.Fatalf("首次 upsert: %v", err)
	}
	obj, err := repo.Get(context.Background(), "ServiceInstance", "dev", "developer-system")
	if err != nil {
		t.Fatalf("实例缺席——受理未登记（#392 声明≠现实病灶未修）: %v", err)
	}
	if !strings.Contains(string(obj.Content), "fieldManager: spawn-bridge") ||
		!strings.Contains(string(obj.Content), "lastSession: session-abc") ||
		!strings.Contains(string(obj.Content), "descRef: ServiceDesc/dev/developer-system") ||
		!strings.Contains(string(obj.Content), "agentRefs:") {
		t.Fatalf("实例真账词形缺键: %s", obj.Content)
	}
	// 在册续命：二次 upsert 只续 status 不翻 RV 冲突，lastRun/lastWorkflow 随行。
	rec2 := workflow.ServiceSpawnRecord{Run: 30001, Workflow: "bug-lifecycle", Service: "developer-system", Op: "develop"}
	if err := upsertServiceInstance(repo, "developer-system", "session-def", rec2); err != nil {
		t.Fatalf("续命 upsert: %v", err)
	}
	obj2, err := repo.Get(context.Background(), "ServiceInstance", "dev", "developer-system")
	if err != nil {
		t.Fatalf("续命后实例读失败: %v", err)
	}
	for _, want := range []string{"lastRun: \"30001\"", "lastWorkflow: bug-lifecycle", "lastSession: session-def"} {
		if !strings.Contains(string(obj2.Content), want) {
			t.Fatalf("续命词形缺 %s: %s", want, obj2.Content)
		}
	}
}

func TestUpsertServiceInstanceNoDescNoInvent(t *testing.T) {
	repo := instWiringRepo(t)
	// ServiceDesc 缺席：不发明实例（诚实缺席——#392 不造无声明系统的现实面）。
	rec := workflow.ServiceSpawnRecord{Run: 1, Workflow: "w", Service: "no-such-system"}
	if err := upsertServiceInstance(repo, "no-such-system", "session-x", rec); err == nil {
		t.Fatalf("无声明系统 upsert 应报缺席因由而非静默")
	}
	if _, err := repo.Get(context.Background(), "ServiceInstance", "", "no-such-system"); err == nil {
		t.Fatalf("无声明系统被发明了实例——违背诚实缺席")
	}
	// repo 缺席：零翻转 no-op。
	if err := upsertServiceInstance(nil, "developer-system", "s", workflow.ServiceSpawnRecord{}); err != nil {
		t.Fatalf("repo 缺席应零翻转 no-op: %v", err)
	}
}

func TestServiceHealthViewReconciles(t *testing.T) {
	repo := instWiringRepo(t)
	rec := workflow.ServiceSpawnRecord{Run: 29768, Workflow: "daily-page-audit", Service: "developer-system"}
	if err := upsertServiceInstance(repo, "developer-system", "session-abc", rec); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	// 经 HTTP 读面（/v1/service/health——deploy 视图健康探针接的真账）整链回归。
	sch, serr := scheme.Load([]byte(instWiringScheme))
	if serr != nil {
		t.Fatalf("scheme: %v", serr)
	}
	ts := httptest.NewServer(apiserver.New(sch, repo, nil, nil, nil, nil, nil, nil, nil,
		apiserver.WithServiceSpawnHealth(func() map[string]any { return map[string]any{"reachable": true} })))
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/v1/service/health")
	if err != nil {
		t.Fatalf("health 读面: %v", err)
	}
	defer resp.Body.Close()
	var view struct {
		Systems []struct {
			Service  string `json:"service"`
			Healthy  bool   `json:"healthy"`
			Why      string `json:"why"`
			Instances []struct {
				Name  string `json:"name"`
				Fresh bool   `json:"fresh"`
			} `json:"instances"`
		} `json:"systems"`
		Bridge map[string]any `json:"bridge"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&view); err != nil {
		t.Fatalf("health 载荷解析: %v", err)
	}
	if len(view.Systems) != 2 {
		t.Fatalf("对账行数不符: %+v", view.Systems)
	}
	healthy := map[string]bool{}
	for _, r := range view.Systems {
		healthy[r.Service] = r.Healthy
		if r.Service == "developer-system" && len(r.Instances) != 1 {
			t.Fatalf("developer-system 实例行缺席: %+v", r)
		}
	}
	if !healthy["developer-system"] {
		t.Fatalf("developer-system 刚受理应心跳新鲜=healthy: %+v", view.Systems)
	}
	if healthy["ghost-system"] {
		t.Fatalf("ghost-system 无实例不应判 healthy（#392 声明≠现实须显式缺口）")
	}
	if view.Bridge == nil || view.Bridge["present"] != true {
		t.Fatalf("桥活性应随读面在案: %+v", view.Bridge)
	}
}
