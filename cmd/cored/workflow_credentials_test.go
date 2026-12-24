package main

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
)

func TestKubernetesProviderCredentialsUseWorkflowScopes(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Agent, storage: global/agents/<name>.yaml}
    - {kind: Provider, storage: global/providers/<name>.yaml}
  scopes:
    - {name: applications, system: commerce}
    - {name: machines, system: infrastructure}
`))
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	store, err := secretstore.OpenSQLite(filepath.Join(t.TempDir(), "secrets.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sealed, err := secretstore.NewDocumentSecrets(store, base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	const kubeconfig = "fixture cluster credential"
	secretRef, err := sealed.Seal("applications", []byte(kubeconfig))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	writer := repository.WithDocumentAccess(ctx, "fixture", func(string, string) bool { return true })
	write := func(kind, scope, name, spec string) {
		t.Helper()
		_, _, err := repo.Write(writer, &repository.Object{Kind: kind, Scope: scope, Name: name,
			Content: []byte("kind: " + kind + "\nmetadata: {scope: " + scope + ", name: " + name + "}\nspec:\n" + spec + "\n")}, "test", "")
		if err != nil {
			t.Fatal(err)
		}
	}
	write("Agent", "global", "observer", "  roles: [role/global/observer]")
	write("Provider", "machines", "worker", "  type: machine\n  endpoint: ssh://operator@192.0.2.3")
	write("Provider", "applications", "cluster", "  kind: generic\n  config: {kubeconfigRef: "+secretRef+
		"}\n  remote: {provider: Provider/machines/worker}")
	role := func(includeSystem bool) permission.ObjectDoc {
		grants := "    - {scope: applications, actions: [call, read]}\n" +
			"    - {scope: machines, actions: [call, read]}\n" +
			"    - {scope: systems/commerce/*, actions: [call, read]}\n"
		if includeSystem {
			grants += "    - {scope: systems/infrastructure/*, actions: [call, read]}\n"
		}
		return permission.ObjectDoc{Kind: "Role", Name: "observer", Scope: "global",
			Content: []byte("kind: Role\nmetadata: {name: observer, scope: global}\nspec:\n  permissions:\n" + grants)}
	}
	perm := permission.NewLoadedSystem()
	if err := perm.LoadObjects([]permission.ObjectDoc{role(false)}); err != nil {
		t.Fatal(err)
	}
	bridge := nodeExecuteBridge{repo: repo, sch: sch, documentSecrets: sealed}
	bridge.runtimePermission.Store(perm)
	run := workflow.RunRecord{Agent: "Agent/global/observer", WorkflowScope: "applications"}
	const provider = "provider:Provider/applications/cluster"
	if _, err := bridge.workflowCredential(ctx, run, "inspect", "kubeconfig", provider); err == nil {
		t.Fatal("upstream scope without system permission must block credential use")
	}
	if err := perm.LoadObjects([]permission.ObjectDoc{role(true)}); err != nil {
		t.Fatal(err)
	}
	value, err := bridge.workflowCredential(ctx, run, "inspect", "kubeconfig", provider)
	if err != nil || value != kubeconfig {
		t.Fatalf("authorized inspection did not resolve the credential: %v", err)
	}
	if _, err := bridge.workflowCredential(ctx, run, "apply", "kubeconfig", provider); err == nil {
		t.Fatal("a write operation resolved an observation credential")
	}
	group := run
	group.WorkflowScope = "team"
	group.RunRequest = &workflow.RunRequest{System: "applications", Stage: "verification"}
	group.PlanInputs = &delivery.Bindings{StageScheme: "SystemScheme/applications/default"}
	if v, err := bridge.workflowCredential(ctx, group, "verify", "kubeconfig", provider); err != nil || v != kubeconfig {
		t.Fatal("group must resolve the reviewed target scope", err)
	}
	write("Provider", "machines", "private", "  type: machine\n  system: separate\n  endpoint: ssh://operator@192.0.2.4")
	write("Provider", "applications", "mixed", "  kind: generic\n  config: {kubeconfigRef: "+secretRef+"}\n  remote: {provider: Provider/machines/private}")
	if _, err := bridge.workflowCredential(ctx, group, "verify", "kubeconfig", "provider:Provider/applications/mixed"); err == nil {
		t.Fatal("other system upstream accepted")
	}
	if _, err := sealed.Resolve(secretRef, "machines", true); err == nil {
		t.Fatal("a document secret resolved outside its owner scope")
	}
}
