package workcontext

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
)

func source(body string) Source { return Source{RawHash: Hash(body), Body: body} }
func TestTemplateCacheCycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	open := func() *Library {
		db, err := sqlcompat.Open(sqlcompat.SQLite, path)
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		l, err := New(db, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := open()
	const a = "DesignDoc/public/a.md"
	const b = "DesignDoc/public/b.md"
	const c = "DesignDoc/public/c.md"
	const d = "DesignDoc/public/d.md"
	docs := map[string]Source{a: source("# A\n|A-1|stable value|\n|A-2|other|\n"), b: source("## B\nstable\nline\nother"), c: source("## C\n" + strings.Repeat("large", 22000)), d: source("# D\nmore"), "Rule/global/check": source("must")}
	tmpl := Template{Budget: 500, Parts: []Part{
		{Name: "base", Slots: []Slot{{Ref: a, Selector: "A-1", View: "full"}, {Ref: b, View: "summary", Flexible: true}}},
		{Name: "dev", Stage: "development", Slots: []Slot{{Ref: c, View: "index"}, {Ref: d, View: "concept", When: "for details"}}},
	}}
	assemble := func(key string) *Pack {
		p, err := l.Assemble(tmpl, "development", key, []string{a, b, c, d}, []string{"Rule/global/check"}, docs)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := assemble("scope")
	if p.References[a] != "|A-1|stable value|\n" || !strings.Contains(p.References[b], "stable") || p.References[c] != "## C" || !strings.Contains(p.References[d], "for details") || p.References["Rule/global/check"] != "must" || l.builds != 3 {
		t.Fatal(p.References, l.builds)
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), "large") {
		t.Fatal("source leaked")
	}
	l.db.Close()
	l = open()
	defer l.db.Close()
	p = assemble("scope")
	if l.builds != 0 {
		t.Fatal("restart lost views")
	}
	r := Record{Event: "e", Run: 9, Outcome: "advance", Verified: true, Reads: []string{b, c, "not-granted"}, Citations: []string{b, c}, Repairs: []string{d, "unknown"}, Handoff: "next"}
	if err := l.Complete(p, r); err != nil || l.builds != 1 {
		t.Fatal(l.builds, err)
	}
	if err := l.Complete(p, r); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := l.db.QueryRow("SELECT count(*) FROM work_context_records").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	q := assemble("scope")
	if q.Previous == nil || len(q.Previous.Reads) != 2 || q.References[b] != docs[b].Body || q.References[c] != "## C" || assemble("other").Previous != nil {
		t.Fatal("feedback not isolated")
	}
	before := l.builds
	docs[b] = source("## B\nchanged\n")
	l.Refresh(b, docs[b])
	if l.builds != before+1 {
		t.Fatal("did not regenerate exactly one dependency")
	}
	q = assemble("scope")
	if l.builds != before+1 || !q.Previous.Verified || len(q.Delta) != 1 || !q.Delta[0].SelectedChanged || len(q.Changes) != 1 || q.Changes[0] != b || !strings.Contains(q.References[b], "changed") || q.Previous.Handoff != "" {
		t.Fatal(q, l.builds)
	}
	l.Refresh(d, Source{})
	assemble("scope")
	if l.builds != before+2 {
		t.Fatal("delete did not evict")
	}
	docs[b] = source("## B\nnew without event")
	if !strings.Contains(assemble("scope").References[b], "new without event") {
		t.Fatal("stale read after missed event")
	}
	t.Logf("SQLite restart: 3 hits; changed 1 ref: 1 rebuild; duplicate completion: %d record; 110k source packed into %d bytes", count, p.Bytes)
	tmpl.Budget = 1
	if _, err := l.Assemble(tmpl, "development", "scope", []string{a, b, c, d}, []string{"Rule/global/check"}, docs); err == nil {
		t.Fatal("mandatory content truncated")
	}
}
func TestTemplateRejectsUnsafeSlots(t *testing.T) {
	if _, err := Select("## X\none\n## Y\n## X\ntwo", "## X"); err == nil {
		t.Fatal("ambiguous heading")
	}
	if _, err := Select("|R|1|\n|R|2|", "R"); err == nil {
		t.Fatal("ambiguous row")
	}
	tmpl := Template{Parts: []Part{{Name: "part", Slots: []Slot{{Ref: "x", View: "index"}}}}}
	if tmpl.Validate([]string{"x"}, []string{"x"}) == nil || tmpl.Validate(nil, nil) == nil {
		t.Fatal("grant widened")
	}
}

func TestTemplateRepairAndLateReceipt(t *testing.T) {
	lib, _ := New(nil, nil)
	s := Slot{Ref: "x", View: "summary"}
	t1 := Template{Parts: []Part{{Name: "s", Slots: []Slot{s}}}}
	v1 := source("# A\nfirst line\nsecond line\nthird line")
	build := func(src Source) *Pack {
		p, err := lib.Assemble(t1, "dev", "same", []string{"x"}, nil, map[string]Source{"x": src})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := build(v1)
	key := recipeID(s)
	bad := lib.entries[key]
	bad.Value.Summary = "damaged"
	lib.entries[key] = bad
	if q := build(v1); q.References["x"] != p.References["x"] || lib.builds != 2 {
		t.Fatal("checksum failure not repaired")
	}
	if err := lib.Complete(p, Record{Event: "report", Outcome: "blocked", Repairs: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if q := build(v1); q.References["x"] != v1.Body || len(q.Favored) != 0 {
		t.Fatal("reported bad summary not replaced by authoritative text")
	}
	v2 := source("# A\nchanged")
	lib.Refresh("x", v2)
	before := lib.builds
	if err := lib.Complete(p, Record{Event: "late", Outcome: "blocked", Repairs: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	q := build(v2)
	if lib.builds != before || !strings.Contains(q.References["x"], "changed") || q.Manifest[0].View != "summary" {
		t.Fatal("late repair displaced newer ref")
	}
}

func TestReferenceCharacterBudget(t *testing.T) {
	var library *Library
	for _, char := range []string{"a", "文", "🎯"} {
		body := strings.Repeat(char, MaxCharacters-1)
		docs := map[string]Source{"rule": source("规"), "doc": source(body)}
		compile := func(b int) (*Pack, error) {
			return library.Assemble(Template{Budget: b}, "", "", []string{"doc"}, []string{"rule"}, docs)
		}
		got, err := compile(0)
		if err != nil || got.References["doc"] != body || got.References["rule"] != "规" || got.Bytes != len(body)+len("规") {
			t.Fatalf("boundary %q: %v", char, err)
		}
		if _, err := compile(got.Bytes - 1); err == nil || !strings.Contains(err.Error(), "bytes") {
			t.Fatal("explicit byte budget not enforced")
		}
		docs["doc"] = source(body + char)
		if _, err := compile(0); err == nil || !strings.Contains(err.Error(), "500001 > 500000 characters") {
			t.Fatalf("unexpected overflow: %v", err)
		}
	}
}

func TestSyncUsesBoundSourceAndHonorsSelector(t *testing.T) {
	a, b, c := "DesignDoc/docs/a/ui.md", "DesignDoc/docs/b/ui.md", "Rule/global/test"
	template := Template{Sync: true, Parts: []Part{{Name: "work", Slots: []Slot{{Ref: a, View: "index"}, {Ref: b, View: "concept", When: "check", Selector: "## Allowed"}}}}}
	docs := map[string]Source{a: source("# A\nfull text"), b: source("## Allowed\nselected\n## Other\nnot selected"), c: source("rule")}
	p, err := (*Library)(nil).Assemble(template, "", "", []string{a, b}, []string{c}, docs)
	if err != nil {
		t.Fatal(err)
	}
	d, err := p.Directory()
	if err != nil || len(d.Files) != 3 || d.Files[0].Content != docs[a].Body || d.Files[1].Content != "## Allowed\nselected\n" || d.Files[2].Content != "rule" || d.Files[0].Ref == d.Files[1].Ref {
		t.Fatal(err, d)
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), "full text") || strings.Contains(p.References[a], "full text") {
		t.Fatal("full source leaked into the prompt")
	}
	if second, _ := p.Directory(); second.SHA256 != d.SHA256 {
		t.Fatal("unstable digest")
	}
	docs[a] = source("new version")
	if _, err := p.Directory(); err == nil {
		t.Fatal("stale revision")
	}
	for _, name := range []string{"DesignDoc/demo/../file", "Doc/demo/a\\b", "Rule/global/\nname", "/etc/hosts", "Secret/global/secret"} {
		src := source("source")
		bad := &Pack{Sources: map[string]Source{name: src}, Manifest: []Entry{{Ref: name, Hash: src.RawHash}}, Selected: map[string]string{name: src.RawHash}}
		if _, err := bad.Directory(); err == nil {
			t.Fatal("accepted", name)
		}
	}
}
