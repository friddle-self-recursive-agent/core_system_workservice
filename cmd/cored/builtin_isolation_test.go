package main

import (
	"bytes"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"path/filepath"
	"testing"
)

func TestBuiltinWorkflowIsInstanceOwned(t *testing.T) {
	ctx := t.Context()
	for _, edit := range []bool{true, false} {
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
		if err = boot.seedBuiltins(ctx); err != nil {
			t.Fatal(err)
		}
		const name = "main-codex-development"
		o, err := db.Get(ctx, "Workflow", "global", name)
		if err != nil {
			t.Fatal(err)
		}
		initial := bytes.Clone(o.Content)
		v1, err := db.Builtin("Workflow/global/"+name, 1)
		if err != nil {
			t.Fatal(err)
		}
		if edit {
			o.Content = bytes.Replace(o.Content, []byte("enabled: false"), []byte("enabled: true"), 1)
			if bytes.Equal(initial, o.Content) {
				t.Fatal("expected disabled workflow")
			}
			if _, _, err = db.Write(ctx, o, "operator", "customization"); err != nil {
				t.Fatal(err)
			}
		}
		if err = boot.seedBuiltins(ctx); err != nil {
			t.Fatal(err)
		}
		got, err := db.Get(ctx, o.Kind, o.Scope, o.Name)
		if err != nil || !bytes.Contains(got.Content, []byte(map[bool]string{true: "enabled: true", false: "enabled: false"}[edit])) {
			t.Fatal("runtime overwritten on restart", err)
		}
		base, err := db.Builtin("Workflow/global/"+name, 1)
		if err != nil || base.Content != v1.Content {
			t.Fatal("baseline mutated", err)
		}
		if (got.ResourceVersion == 2) != edit {
			t.Fatal("instances share runtime data")
		}
	}
}
