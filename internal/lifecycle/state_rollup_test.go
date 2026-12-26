package lifecycle

import (
	"slices"
	"testing"
)

func TestRollupSystemState(t *testing.T) {
	states := map[string]string{
		"app":    "insync",
		"child":  "outofsync",
		"sub":    "design",
		"gone":   "delete",
		"paused": "disable",
	}
	of := func(name string) string { return states[name] }
	if got := RollupSystemState("insync", []string{"child", "sub", "gone"}, of); got != "outofsync" {
		t.Fatalf("outofsync child must dominate: %s", got)
	}
	if got := RollupSystemState("insync", []string{"gone"}, of); got != "insync" {
		t.Fatalf("deleted child must not change parent: %s", got)
	}
	if got := RollupSystemState("delete", []string{"child"}, of); got != "delete" {
		t.Fatalf("deleted parent stays deleted: %s", got)
	}
	if got := RollupSystemState("insync", []string{"paused"}, of); got != "disable" {
		t.Fatalf("paused child must surface: %s", got)
	}
	ranked := []string{"insync", "syncing", "waiting", "disable", "predelete", "design", "depending", "outofsync"}
	if !slices.IsSortedFunc(ranked, func(a, b string) int { return SystemStateRank(a) - SystemStateRank(b) }) {
		t.Fatalf("rank order changed: %v", ranked)
	}
}
