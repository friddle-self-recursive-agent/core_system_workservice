package graphiti

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

func day(n int) time.Time { return time.Date(2026, 1, n, 0, 0, 0, 0, time.UTC) }
func version(ref, rev string, valid, known int, links ...Link) Episode {
	return Episode{Ref: ref, Revision: rev, Hash: ref + "-" + rev, ValidAt: day(valid), RecordedAt: day(known), Links: links}
}
func search() Query {
	return Query{Allowed: map[string]bool{"D": true, "I": true, "V": true}, Seeds: []Seed{{"D", 100}}, ValidAt: day(11), KnownAt: day(11), Limit: 10}
}

func TestLateCorrectionAndVersionedIntermediate(t *testing.T) {
	v1 := version("D", "1", 1, 1)
	v2 := version("D", "2", 10, 12)
	impl := version("I", "1", 2, 2, Link{"implements", "D", "1"})
	test := version("V", "1", 3, 3, Link{"verifies", "I", "1"})
	events := []Episode{test, v2, impl, v1, impl}
	q := search()
	old := Expand(events, q)
	if len(old) != 2 || old[0].Ref != "I" || old[1].Ref != "V" || len(old[1].Hops) != 2 || !old[1].Hops[1].Reverse {
		t.Fatal(old)
	}
	q.KnownAt = day(13)
	if paths := Expand(events, q); len(paths) != 0 {
		t.Fatal("stale intermediate edge", paths)
	}
	q.ValidAt = day(9)
	slices.Reverse(events)
	if !reflect.DeepEqual(Expand(events, q), old) {
		t.Fatal("order or duplicate affected result")
	}
	q.ValidAt = day(10)
	q.KnownAt = day(12)
	if len(Expand(events, q)) != 0 {
		t.Fatal("boundary must include the new revision")
	}
	// Backdated replacement of the same effective point.
	corrected := version("I", "2", 2, 12, Link{"implements", "D", "2"})
	events = append(events, corrected)
	if got := Expand(events, q); len(got) != 1 || got[0].Hops[0].SourceHash != "I-2" {
		t.Fatal(got)
	}
	if got := Expand(events, search()); !reflect.DeepEqual(got, old) {
		t.Fatal("future knowledge leaked", got)
	}
}

func TestRetractionConflictPermissionsAndCycles(t *testing.T) {
	doc := version("D", "1", 1, 1, Link{"related", "I", ""})
	mid := version("I", "1", 1, 1, Link{"related", "V", ""}, Link{"related", "D", ""})
	leaf := version("V", "1", 1, 1)
	ev := []Episode{doc, mid, leaf}
	q := search()
	q.Allowed["I"] = false
	if len(Expand(ev, q)) != 0 || len(Expand(ev, Query{})) != 0 {
		t.Fatal("walked through a revoked vertex")
	}
	q = search()
	if len(Expand(ev, q)) != 2 {
		t.Fatal("cycle or missing endpoint")
	}
	q.Minimum = 80
	if got := Expand(ev, q); len(got) != 1 || got[0].Score != 85 {
		t.Fatal(got)
	}
	q = search()
	removed := version("I", "2", 10, 10)
	removed.Removed = true
	if len(Expand(append(ev, removed), q)) != 0 {
		t.Fatal("deleted reference returned")
	}
	conflict := version("I", "other", 1, 1)
	if len(Expand(append(ev, conflict), q)) != 0 {
		t.Fatal("ambiguous version returned")
	}
	q.Limit = 1
	if len(Expand(ev, q)) != 1 {
		t.Fatal("limit")
	}
}
