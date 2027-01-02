package contextidx_test

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/graphiti"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestGraphitiReplaySQLite(t *testing.T) {
	s, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: Agent, builtin: true, storage: global/agents/<name>/agent.yaml}`))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "docs.db")
	open := func() *repository.SQLiteRepo {
		db, err := repository.OpenSQLite(path, s, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	write := func(name string, rv int64, meta string) {
		raw := fmt.Sprintf("apiVersion: core/v1\nkind: Agent\nmetadata:\n  scope: global\n  name: %s\n  %s\nspec: {autoLevel: auto}\n", name, meta)
		if _, _, err := db.Write(ctx, &repository.Object{Kind: "Agent", Scope: "global", Name: name, ResourceVersion: rv, Content: []byte(raw)}, "test", ""); err != nil {
			t.Fatal(err)
		}
	}
	write("root", 0, "title: original")
	write("dependent", 0, "trace: {implements: [{doc: Agent/global/root, designRev: '1'}]}")
	before := time.Now()
	write("root", 1, "title: revised")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	defer db.Close()
	query := graphiti.Query{ValidAt: before, KnownAt: time.Now(), Allowed: map[string]bool{"Agent/global/root": true, "Agent/global/dependent": true}, Seeds: []graphiti.Seed{{Ref: "Agent/global/root", Score: 90}}, Limit: 5}
	got, err := contextidx.ReplayGraphiti(ctx, db, query)
	if err != nil || len(got) != 1 || got[0].Ref != "Agent/global/dependent" {
		t.Fatalf("before: %v %v", got, err)
	}
	query.ValidAt = time.Now()
	got, err = contextidx.ReplayGraphiti(ctx, db, query)
	if err != nil || len(got) != 0 {
		t.Fatalf("after: %v %v", got, err)
	}
	query.KnownAt = before
	got, err = contextidx.ReplayGraphiti(ctx, db, query)
	if err != nil || len(got) != 1 {
		t.Fatalf("as known: %v %v", got, err)
	}
	delete(query.Allowed, "Agent/global/dependent")
	got, err = contextidx.ReplayGraphiti(ctx, db, query)
	if err != nil || len(got) != 0 {
		t.Fatalf("after revocation: %v %v", got, err)
	}
}
