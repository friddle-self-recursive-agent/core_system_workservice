package chatbridge

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestProjectNoticeDelivery(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	if e := f.b.EnableProjects(); e != nil {
		t.Fatal(e)
	}
	recipients := []int{3, 4, 3}
	var apiErr error
	observe := func(version string) (string, error) {
		return f.b.ObserveProject(ctx, "project/git", version, ProjectNotice{ProjectID: 3}, func() ([]int, error) { return recipients, apiErr })
	}
	check := func(ver, status string) {
		t.Helper()
		if s, e := observe(ver); s != status || e != nil {
			t.Fatal(s, e)
		}
	}
	check("old", "baseline")
	check("old", "")
	apiErr = errors.New("lookup failed")
	if _, e := observe("new"); e == nil {
		t.Fatal("lookup error lost")
	}
	apiErr = nil
	check("new", "pending")
	check("new", "")
	calls := map[int]int{}
	keys := map[int]string{}
	drain := func() {
		if e := f.b.DrainProjects(ctx, func(_ context.Context, d ProjectDelivery) string {
			calls[d.OwnerID]++
			if prior := keys[d.OwnerID]; prior != "" && prior != d.Key {
				t.Fatal("changed idempotency key")
			}
			keys[d.OwnerID] = d.Key
			if d.OwnerID == 4 && d.Attempts == 0 {
				return "directory"
			}
			return "sent"
		}); e != nil {
			t.Fatal(e)
		}
	}
	drain()
	if calls[3] != 1 || calls[4] != 1 || keys[3] == keys[4] {
		t.Fatal(calls)
	}
	f.b.Close()
	f.open()
	if e := f.b.EnableProjects(); e != nil {
		t.Fatal(e)
	}
	check("new", "")
	f.now = f.now.Add(time.Minute)
	drain()
	drain()
	if calls[3] != 1 || calls[4] != 2 {
		t.Fatal(calls)
	}
	recipients = nil
	check("empty", "no_owner")
	drain()
	if len(calls) != 2 {
		t.Fatal("sent without owners")
	}
}
