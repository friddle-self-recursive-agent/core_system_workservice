package sessionpolicy

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestGraphitiComposition(t *testing.T) {
	ctx := t.Context()
	const shared = "SessionScheme/team/temporal"
	src := policyObjects{shared: {"type": "session", "memoryModeRef": GraphitiMemory}}
	for _, kind := range []string{"ChatModeScheme", "AgentWorkScheme"} {
		ref := kind + "/team/example"
		src[ref] = DefaultSpec(kind)
		src[ref]["sessionSchemeRef"] = shared
		e, err := Resolve(ctx, src, "team", ref, nil)
		if err != nil || e.MemoryRef != GraphitiMemory || !e.Memory.Uses(GraphitiSource) || !e.Memory.Full() {
			t.Fatal(e, err)
		}
		orig, err := Resolve(ctx, src, "team", kind+"/global/default", nil)
		if err != nil || orig.MemoryRef != "MemoryScheme/global/full" || orig.Memory.Uses(GraphitiSource) {
			t.Fatal(orig, err)
		}
		if _, err := Resolve(ctx, src, "team", ref, []string{DefaultMemory}); err == nil {
			t.Fatal("allowed conflicting memory")
		}
	}
	src[GraphitiMemory] = DefaultSpec("MemorySchemeGraphiti")
	src[GraphitiMemory]["sources"] = []string{"Graphiti"}
	if _, err := Resolve(ctx, src, "team", shared, nil); err == nil {
		t.Fatal("bypassed CtxCache or ignored override")
	}
	if _, err := Imports(ctx, nil, "team", []string{"MemoryScheme/other/graphiti"}); err == nil {
		t.Fatal("foreign scheme")
	}
}

func TestGraphitiRecall(t *testing.T) {
	ctx := t.Context()
	e, err := Imports(ctx, nil, "team", []string{GraphitiMemory})
	if err != nil {
		t.Fatal(err)
	}
	ix := contextidx.New(nil, nil)
	pins := map[string]string{}
	insert := func(kind, name, meta string, rv int64) string {
		content := []byte("---\ntitle: " + name + "\n" + meta + "\n---\n# " + name)
		ix.UpdateObject(&repository.Object{Kind: kind, Scope: "team", Name: name, ResourceVersion: rv, Content: content})
		ref := kind + "/team/" + name
		pins[ref] = fmt.Sprintf("%x", sha256.Sum256(content))
		return ref
	}
	a := insert("Doc", "entry", "tags: [{tag: ui}]\ndigest: latest-description", 1)
	b := insert("ImplDoc", "source", "trace: {implements: [{doc: "+a+", designRev: '1'}]}", 1)
	c := insert("VerifyReport", "proof", "trace: {verifies: [{doc: "+b+", targetRev: '1'}]}", 1)
	grants := []string{a, b, c}
	recall := func(allowed []string) (string, Usage) {
		return e.Recall(ctx, nil, ix, "", "界面", "", allowed, time.Now())
	}
	text, u := recall(grants)
	if len(u.Paths) != 2 || !strings.Contains(text, "verifies") || !strings.Contains(text, "implements") || !slices.Equal(u.Sources, grants) {
		t.Fatalf("missing path %q %+v", text, u)
	}
	text, u = recall([]string{a, c})
	if len(u.Paths) != 0 || strings.Contains(text, b) || strings.Contains(text, c) {
		t.Fatal("walk through missing grant", text, u)
	}
	text, u = recall([]string{})
	if text != "" || len(u.Sources) != 0 {
		t.Fatal("empty grants", text, u)
	}
	worker := func() (string, Usage) {
		return e.RecallPinnedWorker(ctx, nil, ix, "", "界面", grants, nil, []string{a}, time.Now(), pins)
	}
	text, u = worker()
	if len(u.Paths) != 2 || strings.TrimSpace(text) != strings.Join(grants, "\n") {
		t.Fatal("worker must receive IDs only", text, u)
	}
	old := pins[b]
	pins[b] = "different"
	text, u = worker()
	if len(u.Paths) != 0 || strings.Contains(text, b) || strings.Contains(text, c) {
		t.Fatal("pins", text, u)
	}
	pins[b] = old
	e.Memory.MaxChars = len([]rune(a)) + 2
	if text, u := worker(); len(u.Paths) != 0 || strings.TrimSpace(text) != a {
		t.Fatal("budget", text, u)
	}
	e.Memory.MaxChars = 12000
	e.Memory.MaxDocs = 2
	if _, u := worker(); len(u.Paths) != 1 {
		t.Fatal("top k", u)
	}
	e.Memory.MaxDocs = 12
	insert("ImplDoc", "source", "trace: {implements: [{doc: "+a+", designRev: '1'}]}", 2)
	if text, u := recall(grants); len(u.Paths) != 1 || strings.Contains(text, c) {
		t.Fatal("stale targetRev", text, u)
	}
	insert("Doc", "entry", "tags: [{tag: ui}]", 2)
	if text, u := recall(grants); len(u.Paths) != 0 || strings.Contains(text, b) {
		t.Fatal("stale designRev", text, u)
	}
	ix.Remove("Doc", "team", "entry")
	if text, u := recall(grants); len(u.Paths) != 0 || strings.Contains(text, a) {
		t.Fatal("removed", text, u)
	}
	if _, u := e.Recall(ctx, nil, nil, "", "界面", "", grants, time.Now()); !u.Degraded || u.Warning == "" {
		t.Fatal("missing degradation", u)
	}
}

func TestGraphitiGrantChangesDoNotReusePrivatePack(t *testing.T) {
	e, err := Imports(t.Context(), nil, "team", []string{GraphitiMemory})
	if err != nil {
		t.Fatal(err)
	}
	ix := contextidx.New(nil, nil)
	put := func(kind, scope, name, meta string) string {
		raw := []byte("---\ntitle: " + name + "\n" + meta + "\n---\n# " + name)
		ix.UpdateObject(&repository.Object{Kind: kind, Scope: scope, Name: name, ResourceVersion: 1, Content: raw})
		return kind + "/" + scope + "/" + name
	}
	root := put("Doc", "team", "seed", "tags: [{tag: ui}]")
	witness := put("VerifyReport", "global", "witness", "trace: {verifies: [{doc: "+root+", targetRev: '1'}]}")
	secret := put("SessionLog", "global", "private", "tags: [{tag: ui}]")
	other := put("VerifyReport", "global", "other", "trace: {verifies: [{doc: "+root+", targetRev: '2'}]}")
	for _, permitted := range []bool{true, false, true} {
		ctx := repository.WithDocumentAccess(t.Context(), "reader", func(scope, action string) bool { return permitted && scope == "team" && action == "read" })
		text, u := e.Recall(ctx, nil, ix, "", "界面", "", []string{root, witness, secret, other}, time.Now())
		if strings.Contains(text, secret) || strings.Contains(text, other) || (permitted && len(u.Paths) != 1) ||
			(!permitted && (text != "" || len(u.Paths) > 0 || len(u.Sources) > 0)) {
			t.Fatalf("permission=%v %q %+v", permitted, text, u)
		}
	}
}
