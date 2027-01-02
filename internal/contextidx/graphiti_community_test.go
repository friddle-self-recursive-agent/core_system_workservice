package contextidx

import (
	"slices"
	"testing"
)

func TestGraphitiCommunityIsPrivateAndVersioned(t *testing.T) {
	ix := New(nil, nil)
	delivered := map[string]string{}
	for _, name := range []string{"A", "B", "private"} {
		d := &Doc{Kind: "Doc", Scope: "global", Name: name, sourceHash: name, Tags: []Tag{{TagType: "area", Tag: "payments"}, {TagType: "area", Tag: "payments"}}}
		ix.PutDoc(d)
		if name != "private" {
			delivered[d.Key()] = name
		}
	}
	grants := []string{"Doc/global/A", "Doc/global/B"}
	got := ix.GraphitiCommunities(t.Context(), grants, delivered)
	if len(got) != 1 || got[0].Topic != "area:payments" || !slices.Equal(got[0].Members, grants) {
		t.Fatal(got)
	}
	if got := ix.GraphitiCommunities(t.Context(), grants[:1], delivered); len(got) > 0 {
		t.Fatal("revoked", got)
	}
	delivered[grants[0]] = "older"
	if got := ix.GraphitiCommunities(t.Context(), grants, delivered); len(got) > 0 {
		t.Fatal("stale", got)
	}
}
