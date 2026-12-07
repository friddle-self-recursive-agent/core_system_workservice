package repository

import (
	"strings"
	"testing"
)

func TestMergeParseSidecarLabels(t *testing.T) {
	seed := "# 元数据侧车\ntags:\n  - domain:rule\nimportance: 50\n"
	labels := map[string]string{
		"core/trigger-run":   "28477",
		"core/trigger-issue": "Repository/global/core_system_workservice#335",
	}
	next, added := MergeSidecarLabels(seed, labels)
	if len(added) != 2 {
		t.Fatalf("added mismatch: %v\n%s", added, next)
	}
	got := ParseSidecarLabels(next)
	for k, v := range labels {
		if got[k] != v {
			t.Fatalf("label %s=%q, want %q\n%s", k, got[k], v, next)
		}
	}
	// 幂等：同值再合并不产生新写入
	_, added2 := MergeSidecarLabels(next, labels)
	if len(added2) != 0 {
		t.Fatalf("idempotent merge should add nothing: %v", added2)
	}
	// 异值覆盖
	next3, added3 := MergeSidecarLabels(next, map[string]string{"core/trigger-run": "28543"})
	if len(added3) != 1 || ParseSidecarLabels(next3)["core/trigger-run"] != "28543" {
		t.Fatalf("update mismatch: %v\n%s", added3, next3)
	}
}

func TestMergeSidecarLabelsNoBlock(t *testing.T) {
	// 无 importance 无 tags：文末追加 labels 块
	next, added := MergeSidecarLabels("plain", map[string]string{"core/trigger-event": "evt-1"})
	if len(added) != 1 || !strings.Contains(next, "core/trigger-event: \"evt-1\"") {
		t.Fatalf("append mismatch: %v\n%s", added, next)
	}
	if ParseSidecarLabels(next)["core/trigger-event"] != "evt-1" {
		t.Fatal("parse after append failed")
	}
}
