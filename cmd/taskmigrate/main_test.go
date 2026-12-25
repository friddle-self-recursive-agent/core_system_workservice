package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
)

func TestMigrateSnapshot(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "docs.db")
	out := filepath.Join(dir, "next")
	db, err := sql.Open("sqlite", src)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE doc(kind,scope,name,content,resource_version,updated_at,PRIMARY KEY(kind,scope,name));
 CREATE TABLE doc_history(kind,scope,name,content,rev,applied_at,field_manager);
 CREATE TABLE builtin_revision(ref,rev,body,PRIMARY KEY(ref,rev));`); err != nil {
		t.Fatal(err)
	}
	add := func(kind, name, spec string) {
		t.Helper()
		body := fmt.Sprintf("kind: %s\nmetadata: {name: %s, scope: global, resourceVersion: 3}\nspec:\n%s\n", kind, name, spec)
		if _, err := db.Exec("INSERT INTO doc VALUES(?,?,?,?,3,'before')", kind, "global", name, body); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO builtin_revision VALUES(?,1,?)", kind+"/global/"+name, body); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO doc_history VALUES(?,?,?,?,3,'before','tester')", kind, "global", name, body); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{oldInstall, oldSimple} {
		add("Workflow", n, "  designRef: cored-builtin/workflows/"+n+"-design.md\n  enabled: false\n  prompt: keep simple-shot as quoted user text")
	}
	add("RuleScheme", "workflow_run_policy", "  oneShotRef: Workflow/global/simple-shot\n  legacyBindings: [{sourceRef: Workflow/global/simple-shot, sourceRevision: 3, family: simple-shot}]")
	add("ChatMode", "chat-mode-task", "  workflows: [Workflow/global/default-task]\n  tools: [run.read,task.submit]")
	before, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := prepare(src, "", "", true); err != nil {
		t.Fatal(err)
	}
	if err := prepare(src, "", out, true); err != nil {
		t.Fatal(err)
	}
	if err := prepare(src, "", out, true); err == nil {
		t.Fatal("overwrote existing output")
	}
	after, err := os.ReadFile(src)
	if err != nil || string(before) != string(after) {
		t.Fatal("modified source")
	}
	next, err := sql.Open("sqlite", filepath.Join(out, "docs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	for name, want := range map[string][]string{
		simple:                {"enabled: true", "simple-task-design.md", "keep simple-shot as quoted user text"},
		install:               {"enabled: false", "install-task-design.md"},
		"workflow_run_policy": {"Workflow/global/simple-task", "sourceRevision: 4", "family: simple-task"},
		"chat-mode-task":      {"Workflow/global/simple-task", "run.read", "task.submit"},
	} {
		var body string
		if err := next.QueryRow("SELECT content FROM doc WHERE name=? AND resource_version=4", name).Scan(&body); err != nil {
			t.Fatal(err)
		}
		for _, key := range want {
			if !strings.Contains(body, key) {
				t.Errorf("%s missing %s", name, key)
			}
		}
	}
	for table, want := range map[string]int{"doc": 0, "doc_history": 2, "retired_task_baselines": 2} {
		q := "SELECT count(*) FROM " + table
		if table != "retired_task_baselines" {
			q += " WHERE name IN ('default-task','simple-shot')"
		}
		var got int
		if err := next.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatal(table, err, got)
		}
	}
	add("Workflow", simple, "  enabled: false")
	if err := prepare(src, "", out+"2", true); err == nil {
		t.Fatal("conflicting destination not rejected")
	}
	if _, err := os.Stat(out + "2"); !os.IsNotExist(err) {
		t.Fatal("partial result left behind")
	}
}

func TestMigrateTaskRouting(t *testing.T) {
	src := strings.NewReplacer(simple, oldSimple, install, oldInstall).Replace(string(setup.DefaultScheme()))
	src = strings.ReplaceAll(src, "workflows/"+oldSimple, "workflows/"+oldInstall)
	src = strings.Replace(src, "aliases:", "aliases:\n        simple-shot: default-task", 1)
	raw, err := rewrite("Scheme", []byte(src), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	sch, err := scheme.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	if sch.WorkflowAliases()[simple] != "" || sch.WorkflowAliases()[oldSimple] != "" {
		t.Fatal("retired alias survived")
	}
	for _, key := range []string{simple, install} {
		if !sch.IsUndeletableWorkflow(key) {
			t.Fatal(key)
		}
	}
	if _, err := rewrite("Scheme", []byte(strings.ReplaceAll(src, "workflows/"+oldInstall, "workflows/custom")), nil, true); err == nil {
		t.Fatal("overrode custom route")
	}
}

func TestPreserveDisabledUnlessExplicitAndRejectStalePins(t *testing.T) {
	raw, err := rewrite("Workflow", []byte("metadata: {name: simple-shot, scope: global, resourceVersion: 2}\nspec: {enabled: false}"), map[string]int64{oldSimple: 2}, false)
	if err != nil || !strings.Contains(string(raw), "enabled: false") {
		t.Fatal(err, string(raw))
	}
	_, err = rewrite("RuleScheme", []byte("metadata: {name: workflow_run_policy, resourceVersion: 1}\nspec: {legacyBindings: [{sourceRef: Workflow/global/simple-shot, sourceRevision: 1}]}"), map[string]int64{oldSimple: 2}, true)
	if err == nil {
		t.Fatal("stale pin was promoted")
	}
}
