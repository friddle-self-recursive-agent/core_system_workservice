// snapshot_cache_nil_scheme_test.go —— issue #437 回归：snapshot_cache 后台刷新 goroutine
// 在 sch=nil 时的 nil 闸（快照恒可构造，缺面键=null/空清单，不 nil deref panic）。
package apiserver

import (
	"testing"
	"time"
)

// TestSnapshotCacheNilSchemeNoPanic sch=nil 时 newSnapshotCache 后台首刷与
// snapshotPayload/serveSnapshotFace 全链路不 panic，缺面键诚实缺席。
func TestSnapshotCacheNilSchemeNoPanic(t *testing.T) {
	d := &deps{o: &options{}}
	// 直接构造不 panic（旧实现此处 schemeKindNames→ListKinds nil deref）。
	payload := snapshotPayload(d)
	if payload["schemeKinds"] != nil {
		t.Fatalf("sch=nil 时 schemeKinds 应为 null 诚实缺面，got %v", payload["schemeKinds"])
	}
	if payload["eventTypes"] != nil {
		t.Fatalf("sch=nil 时 eventTypes 应为 null 诚实缺面，got %v", payload["eventTypes"])
	}
	if objs, ok := payload["objects"].(map[string][]map[string]any); ok && len(objs) != 0 {
		t.Fatalf("sch=nil 时 objects 应为空投影，got %v", objs)
	}
	if evs := payload["events"]; evs != nil {
		if rows, ok := evs.([]map[string]any); !ok || len(rows) != 0 {
			t.Fatalf("sch=nil 时 events 应为空清单词形，got %v", evs)
		}
	}
	// 后台刷新 goroutine 全链路（含先刷后歇循环首轮）不 panic 且快照就绪。
	c := newSnapshotCache(d)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, ok := c.snapshotNow(); ok {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	snap, _, ok := c.snapshotNow()
	if !ok {
		t.Fatalf("sch=nil 时后台首刷应就绪（快照恒可构造），2s 内未见快照")
	}
	if snap["schemeKinds"] != nil {
		t.Fatalf("后台刷新快照 schemeKinds 应为 null，got %v", snap["schemeKinds"])
	}
}
