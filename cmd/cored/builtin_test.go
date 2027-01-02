package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
)

func TestBuiltinInitializationAndProtection(t *testing.T) {
	ctx := t.Context()
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sessionpolicy.Register(sch)
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	boot := &coredStartup{scheme: sch, stores: &coredStores{repo: db}}
	if err := boot.seedBuiltins(ctx); err != nil {
		t.Fatal(err)
	}
	memory, err := db.Get(ctx, "MemoryScheme", "global", "graphiti")
	if err != nil || !bytes.Contains(memory.Content, []byte("Graphiti")) {
		t.Fatal("missing Graphiti memory scheme", err)
	}
	memory.Content = bytes.Replace(memory.Content, []byte("maxChars: 12000"), []byte("maxChars: 9000"), 1)
	if _, _, err := db.Write(ctx, memory, "tester", "local override"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"install-task", "simple-task", "core-system-developer-loop", "cored-self-update", "cored-bug-report", "workflow-bug-autofix", "workflow-design-loop", "main-codex-development"} {
		obj, err := db.Get(ctx, "Workflow", "global", name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var spec struct {
			Enabled   *bool
			DesignRef string `yaml:"designRef"`
		}
		if err := repository.DecodeObjectSpec(obj.Content, &spec); err != nil || spec.Enabled == nil || *spec.Enabled != (name == "simple-task" || name == "install-task") || spec.DesignRef == "" {
			t.Errorf("%s unexpected initial state or missing design: %+v %v", name, spec, err)
		}
	}
	for _, removed := range []string{"default-task", "simple-shot"} {
		if db.IsBuiltin("Workflow", "global", removed) || sch.IsUndeletableWorkflow(removed) {
			t.Fatalf("removed workflow still registered: %s", removed)
		}
		if _, err := db.Get(ctx, "Workflow", "global", removed); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("unexpected old object %s: %v", removed, err)
		}
	}
	for _, node := range []string{"workflow-design-loop", "issue-rules"} {
		if !db.IsBuiltin("NodeExecuteOps", "global", node) {
			t.Fatal("missing builtin rule node", node)
		}
	}
	if route, err := sessionpolicy.ResolveOneShot(ctx, db, ""); err != nil || route.WorkflowRef != "Workflow/global/simple-task" || route.WorkflowRevision != 1 {
		t.Fatal(route, err)
	}
	taskMode, err := db.Get(ctx, "ChatMode", "global", "chat-mode-chat")
	if err != nil || !bytes.Contains(taskMode.Content, []byte("Workflow/global/simple-task")) {
		t.Fatal("chat mode must authorize the ordinary workflow", err)
	}
	if !db.IsBuiltin("RuleScheme", "global", "system_doc_scheme") {
		t.Fatal("missing system document rule")
	}
	if policy, err := sessionpolicy.DocumentRules(ctx, db, "shop"); err != nil || policy.Revision != 1 || len(policy.Rule.DocValidate.Types) != 11 {
		t.Fatal(policy, err)
	}
	mode, err := db.Get(ctx, "ChatMode", "global", "chat-mode-chat-edit")
	if err != nil || !bytes.Contains(mode.Content, []byte("Workflow/global/main-codex-development")) {
		t.Fatalf("missing Chat workflow: %v", err)
	}
	mode.Content = bytes.Replace(mode.Content, []byte("enable: true"), []byte("enable: false"), 1)
	if _, _, err := db.Write(ctx, mode, "tester", "disable"); err != nil {
		t.Fatal(err)
	}
	if err := boot.seedBuiltins(ctx); err != nil {
		t.Fatal(err)
	}
	memory, err = db.Get(ctx, "MemoryScheme", "global", "graphiti")
	if err != nil || memory.ResourceVersion != 2 || !bytes.Contains(memory.Content, []byte("maxChars: 9000")) {
		t.Fatal("lost Graphiti override", err)
	}
	cur, err := db.Get(ctx, mode.Kind, mode.Scope, mode.Name)
	if err != nil || cur.ResourceVersion != 2 || !bytes.Contains(cur.Content, []byte("enable: false")) {
		t.Fatalf("lost override: %v", err)
	}
	initial, err := db.Builtin("ChatMode/global/chat-mode-chat-edit", 1)
	if err != nil || !bytes.Contains([]byte(initial.Content), []byte("enable: true")) {
		t.Fatalf("lost baseline: %v", err)
	}
	items, err := db.BuiltinHistory("")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range items {
		k, s, n, err := sessionpolicy.Split(row.Ref)
		if err != nil {
			t.Fatal(err)
		}
		obj, err := db.Get(ctx, k, s, n)
		if err != nil {
			t.Fatalf("%s: %v", row.Ref, err)
		}
		kind, err := sch.Lookup(k)
		if err != nil {
			t.Fatal(err)
		}
		if err := scheme.ValidateDoc(kind, []byte(row.Content)); err != nil {
			t.Errorf("%s: %v", row.Ref, err)
		}
		if _, err := db.Delete(k, s, n, obj.ResourceVersion, "tester", "delete"); !errors.Is(err, repository.ErrBuiltin) {
			t.Errorf("%s: %v", row.Ref, err)
		}
	}
}

func TestDeclaredBuiltinTakesPriorityOverLegacyAlias(t *testing.T) {
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	wf := sch.Spec.Runtime["workflows"].(map[string]any)
	wf["aliases"] = map[string]any{"simple-task": "install-task", "legacy-task": "install-task"}
	aliases := sch.WorkflowAliases()
	if aliases["simple-task"] != "" || aliases["legacy-task"] != "install-task" {
		t.Fatalf("unexpected aliases %v", aliases)
	}
}

func TestBuiltinSchemeVersionsAcrossRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "docs.db")
	open := func() *repository.SQLiteRepo {
		sch, err := scheme.Load(setup.DefaultScheme())
		if err != nil {
			t.Fatal(err)
		}
		sch.EnableDocuments()
		sessionpolicy.Register(sch)
		db, err := repository.OpenSQLite(path, sch, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		boot := &coredStartup{scheme: sch, stores: &coredStores{repo: db}}
		if err := boot.seedBuiltins(ctx); err != nil {
			db.Close()
			t.Fatal(err)
		}
		return db
	}
	db := open()
	const name = "system_doc_scheme"
	const ref = "RuleScheme/global/" + name
	first, err := db.Builtin(ref, 1)
	if err != nil {
		t.Fatal(err)
	}
	rule, err := db.Get(ctx, "RuleScheme", "global", name)
	if err != nil {
		t.Fatal(err)
	}
	rule.Content = bytes.Replace(rule.Content, []byte("instructions: |-"), []byte("instructions: |-\n      对齐交易编号。"), 1)
	if _, _, err := db.Write(ctx, rule, "test", "edit"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	defer db.Close()
	active, err := sessionpolicy.DocumentRules(ctx, db, "shop")
	if err != nil || active.Revision != 2 || !bytes.Contains([]byte(active.Rule.DocValidate.Instructions), []byte("对齐交易编号")) {
		t.Fatalf("latest version lost: %+v %v", active, err)
	}
	if _, err := db.Delete("RuleScheme", "global", name, 2, "test", "delete"); !errors.Is(err, repository.ErrBuiltin) {
		t.Fatal(err)
	}
	rule.Content = []byte(first.Content)
	rule.ResourceVersion = active.Revision
	if _, _, err := db.Write(ctx, rule, "test", "restore"); err != nil {
		t.Fatal(err)
	}
	original, err := db.Builtin(ref, 1)
	if err != nil || original.Content != first.Content {
		t.Fatal("modified the installation baseline", err)
	}
	previous, err := db.RevContent(ctx, "RuleScheme", "global", name, 2)
	if err != nil || !bytes.Contains([]byte(previous), []byte("对齐交易编号")) {
		t.Fatal("missing previous revision", err)
	}
	restored, err := sessionpolicy.DocumentRules(ctx, db, "shop")
	if err != nil || restored.Revision != 3 || restored.Rule.DocValidate.Instructions == active.Rule.DocValidate.Instructions {
		t.Fatal(restored, err)
	}
}

func TestBuiltinBrowserConnectorOptInAndReadOnlyCatalog(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const endpoint = "https://browser.example.invalid"
	if _, ok := remoteBrowserSpec(endpoint); ok {
		t.Fatal("binary missing")
	}
	if err := os.WriteFile(filepath.Join(dir, "chrome-driverless-ops"), []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "file:///tmp/test", "https://user:pass@browser.example.invalid", endpoint + "?secret=x"} {
		if _, ok := remoteBrowserSpec(bad); ok {
			t.Fatal("unsafe browser endpoint accepted")
		}
	}
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sessionpolicy.Register(sch)
	db, err := repository.OpenSQLite(filepath.Join(dir, "db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	boot := &coredStartup{scheme: sch, stores: &coredStores{repo: db}}
	t.Setenv("CHROME_DRIVERLESS_BASE_URL", endpoint)
	if err := boot.seedBuiltins(ctx); err != nil {
		t.Fatal(err)
	}
	obj, err := db.Get(ctx, "ConnectorOps", "global", "chrome-driverless-ops")
	if err != nil || bytes.Contains(obj.Content, []byte(endpoint)) {
		t.Fatalf("seed failed or leaked instance config: %v", err)
	}
	binding, err := parseConnectorAuthConfig(obj)
	if err != nil || binding.cli == nil || binding.cli.Binary != filepath.Join(dir, "chrome-driverless-ops") {
		t.Fatalf("missing CLI binding: %v", err)
	}
	tools := &coredChatTools{objects: db}
	out, err := tools.Run(ctx, "ops.read", `{"connector":"chrome"}`)
	if err != nil || !tools.Supports("ops.read") || tools.Supports("screenshot") || !strings.Contains(out, `"ops":["screenshot"]`) || strings.Contains(out, "binary") || strings.Contains(out, "env:") {
		t.Fatalf("unsafe or missing catalog entry: %s %v", out, err)
	}
}
