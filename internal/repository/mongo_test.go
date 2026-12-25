package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func testMongo(t *testing.T, opts *Options) *SQLiteRepo {
	t.Helper()
	uri := os.Getenv("CORE_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("requires isolated MongoDB replica set")
	}
	sch := mustScheme(t)
	sch.EnableDocuments()
	conf := mongodocs.Config{URI: uri, Database: fmt.Sprintf("test_docs_%d", time.Now().UnixNano())}
	r, err := OpenMongoDB(conf, sch, opts, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.mongo.Drop(context.Background()); err != nil {
			t.Error(err)
		}
		r.Close()
	})
	return r
}

func TestMongoDocuments(t *testing.T) {
	r := testMongo(t, nil)
	bg := context.Background()
	ctx := WithDocumentAccess(bg, "writer", func(s, _ string) bool { return s == "demo" })
	doc := func(name string) *Object {
		return &Object{Kind: "Doc", Scope: "demo", Name: name, Content: []byte(fmt.Sprintf("apiVersion: core/v1\nkind: Doc\nmetadata: {name: %s, scope: demo}\nspec: {text: '中文 $x.*'}\n", name))}
	}
	a, b := doc("a"), doc("b")
	b.ResourceVersion = 1
	if err := r.ImportDocuments(ctx, []*Object{a, b}, "writer"); err == nil {
		t.Fatal("missing conflict")
	}
	if _, err := r.Get(ctx, "Doc", "demo", "a"); !errors.Is(err, ErrNotFound) {
		t.Fatal("partial import", err)
	}
	b.ResourceVersion = 0
	if err := r.ImportDocuments(ctx, []*Object{a, b}, "writer"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(bg, "Doc", "demo", "a"); !errors.Is(err, ErrNotFound) {
		t.Fatal("unscoped read", err)
	}
	if _, scanned, n, _, err := r.SearchContent(bg, "中文", 10); err != nil || scanned != 0 || n != 0 {
		t.Fatal("unscoped search", scanned, n, err)
	}
	if hits, _, n, kinds, err := r.SearchContent(ctx, "$x.*", 1); err != nil || len(hits) != 1 || n != 2 || kinds["Doc"] != 2 {
		t.Fatal("literal search", n, err)
	}
	if rows, n, err := r.ListMetaPage(ctx, "Doc", "demo", "", "demo", "a", 1); err != nil || n != 2 || len(rows) != 1 || rows[0].Name != "b" {
		t.Fatal("pagination", err)
	}
	if err := r.ApproveDocumentMedia(ctx, "demo", "file", "writer"); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.DocumentMediaApproved(ctx, "demo", "file"); !ok || err != nil {
		t.Fatal("review", err)
	}
	if ok, err := r.DocumentMediaApproved(bg, "demo", "file"); ok || !errors.Is(err, ErrNotFound) {
		t.Fatal("review leaked", err)
	}
}

func TestMongoBuiltinsAndSession(t *testing.T) {
	r := testMongo(t, nil)
	ctx := context.Background()
	ref := "Agent/global/sample"
	if err := r.SeedBuiltin(ref, []byte("seed")); err != nil {
		t.Fatal(err)
	}
	v, err := r.Builtin(ref, 0)
	if err != nil || v.Content != "seed" || v.Rev != 1 || v.FieldManager == "" {
		t.Fatal("seed", err)
	}
	if _, err := r.AppendBuiltin(v, []byte("change"), "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AppendBuiltin(v, []byte("lost"), "operator"); !errors.Is(err, ErrAlreadyExists) {
		t.Fatal("stale append", err)
	}
	if rows, err := r.BuiltinHistory(ref); err != nil || len(rows) != 2 || rows[0].Content != "" {
		t.Fatal("history", err)
	}
	if _, err := r.Delete("Agent", "global", "sample", 0, "operator", ""); !errors.Is(err, ErrBuiltin) {
		t.Fatal("builtin delete", err)
	}
	cfg, err := r.GetSessionConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.BackgroundMaxChars = 8123
	cfg.MetaAutoUpdate = false
	if got, err := r.SetSessionConfig(ctx, cfg); err != nil || got.BackgroundMaxChars != 8123 || got.MetaAutoUpdate || len(got.Scheme) == 0 {
		t.Fatal("config", err)
	}
	wb := SessionWriteback{SessionID: "s", Resource: "demo", Mode: "work-memory", Note: "work-event/e", Lessons: []string{"a,b", "c"}}
	for range 2 {
		if err := r.AppendSessionWriteback(ctx, wb); err != nil {
			t.Fatal(err)
		}
	}
	if rows, err := r.MemoryRows(ctx, "demo", 10); err != nil || len(rows) != 1 || rows[0].Lessons[0] != "a,b" || rows[0].SessionID != "s" {
		t.Fatal("writeback dedup", err)
	}
	if rows, err := r.LastSessionWritebacks(ctx, 10); err != nil || len(rows) != 0 {
		t.Fatal("memory leaked", err)
	}
}

func TestMongoWorkContext(t *testing.T) {
	r := testMongo(t, nil)
	lib, err := r.WorkContextLibrary(func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	ref := "DesignDoc/public/a.md"
	docs := map[string]workcontext.Source{ref: {Body: "abc", RawHash: workcontext.Hash("abc")}}
	tmpl := workcontext.Template{Parts: []workcontext.Part{{Name: "part", Slots: []workcontext.Slot{{Ref: ref, View: "summary"}}}}}
	pack, err := lib.Assemble(tmpl, "development", "key", []string{ref}, nil, docs)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := lib.Complete(pack, workcontext.Record{Event: "evt", Handoff: "next"}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.mongo.Collection("work_context_records").CountDocuments(context.Background(), bson.M{}); err != nil || n != 1 {
		t.Fatal("dedup", err)
	}
	next, err := r.WorkContextLibrary(func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	got, err := next.Assemble(tmpl, "development", "key", []string{ref}, nil, docs)
	if err != nil || got.Previous == nil || got.Previous.Handoff != "next" {
		t.Fatal("previous", err)
	}
	docs[ref] = workcontext.Source{Body: "new", RawHash: workcontext.Hash("new")}
	next.Refresh(ref, docs[ref])
	got, err = next.Assemble(tmpl, "development", "key", []string{ref}, nil, docs)
	if err != nil || got.Previous.Handoff != "" || got.References[ref] != "[摘录] new" {
		t.Fatal("refresh", err)
	}
}

func TestMongoConcurrentRevision(t *testing.T) {
	r := testMongo(t, nil)
	ctx := context.Background()
	conf := mongodocs.Config{URI: os.Getenv("CORE_TEST_MONGO_URI"), Database: r.mongo.Name()}
	other, err := OpenMongoDB(conf, mustScheme(t), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	const name = "sample"
	seed := &Object{Kind: "Agent", Scope: "global", Name: name, Content: agentYAML(name, "")}
	if err := r.mongo.seed(seed); err != nil {
		t.Fatal(err)
	}
	seed.Content = agentYAML(name, "\n  extra: 1")
	if rv, _, err := r.WriteUnversioned(ctx, seed, "test", ""); err != nil || rv != 1 {
		t.Fatal(rv, err)
	}
	results := make(chan error, 2)
	for i, repo := range []*SQLiteRepo{r, other} {
		go func() {
			o := *seed
			o.ResourceVersion = 1
			o.Content = agentYAML(name, fmt.Sprintf("\n  extra: %d", i+2))
			_, _, err := repo.Write(ctx, &o, "test", "")
			results <- err
		}()
	}
	success, conflicts := 0, 0
	for range 2 {
		err := <-results
		var conflict *ConflictError
		switch {
		case err == nil:
			success++
		case errors.As(err, &conflict) && conflict.Current == 2:
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatal("stale update accepted")
	}
	if rows, err := r.DocHistory("Agent", "global", name); err != nil || len(rows) != 2 {
		t.Fatal("history mismatch", err)
	}
	if rv, err := r.GetRV(ctx, "Agent", "global", name); err != nil || rv != 2 {
		t.Fatal(rv, err)
	}
}
