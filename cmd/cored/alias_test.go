package main

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
)

const poolAliasRef = "Alias/global/model-pool"

// 两层间接：Agent → Alias → Pool → [多个实际账号]。装配钉住别名与目标两份版本，
// 改别名目标或嵌套别名都会使装配失效（concepts/alias.md）。
func TestModelPoolViaAlias(t *testing.T) {
	f, n := accountFixture()
	f["Agent/global/worker"] = strings.Replace(f["Agent/global/worker"], "pool: "+poolRef, "pool: "+poolAliasRef, 1)
	f[poolAliasRef] = "{target: " + poolRef + "}"
	ctx := t.Context()
	if err := providerhealth.Current.Record(accountTwo, 1, "model-confirmed"); err != nil {
		t.Fatal(err)
	}
	e, err := resolveWorker(ctx, f, "sample", &n)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{poolAliasRef, poolRef, ruleRef, accountOne, accountTwo} {
		if e.Versions[ref] != 1 {
			t.Fatal("not pinned", ref)
		}
	}
	// 改别名目标（新池缺席）→ 装配失效。
	f[poolAliasRef] = "{target: Pool/global/other}"
	if _, err := resolveWorker(ctx, f, "sample", &n); err == nil {
		t.Fatal("accepted retargeted alias")
	}
	// 嵌套别名 → 拒绝。
	f[poolAliasRef] = "{target: Alias/global/inner}"
	if _, err := resolveWorker(ctx, f, "sample", &n); err == nil {
		t.Fatal("accepted nested alias")
	}
}

// 一层间接：defaultProvider 走别名、无模型池时，运行时读展开后的 Provider 并对账别名版本。
func TestAgentProviderViaAlias(t *testing.T) {
	f, n := accountFixture()
	f["Agent/global/worker"] = "{runtime: dsh, defaultProvider: Alias/global/primary, providers: [Provider/global/model-two], remote: {provider: machine}}"
	f["Alias/global/primary"] = "{target: " + accountOne + "}"
	ctx := t.Context()
	e, err := resolveWorker(ctx, f, "sample", &n)
	if err != nil {
		t.Fatal(err)
	}
	if e.Versions["Alias/global/primary"] != 1 || e.Versions[accountOne] != 1 {
		t.Fatal("alias and target not pinned", e.Versions)
	}
	r := connectorAgentRuntime{repo: accountRepo{fixture: f}, ops: &opsRunBridge{secrets: fakeResolver{vals: map[string]string{"secret:one": "first"}}}}
	p, _, _, _, err := r.prepareRuntime(ctx, n, modelRoute{})
	if err != nil || p.ref != accountOne {
		t.Fatalf("routing failed: %v ref=%s", err, p.ref)
	}
	// 别名目标改变 → 派发对账失败。
	f["Alias/global/primary"] = "{target: " + accountTwo + "}"
	if _, _, _, _, err := r.prepareRuntime(ctx, n, modelRoute{}); err == nil {
		t.Fatal("accepted retargeted alias at dispatch")
	}
}
