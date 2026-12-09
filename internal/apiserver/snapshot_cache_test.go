// snapshot_cache_test.go —— issue #427 首屏装载回归测试。
//
// 产线实证（#427）：GET /v1/snapshot 单次 TTFB 12s+（载荷 ~1.9MB）——snapshotPayload 在
// 请求路径上同步触碰引擎热锁（mergedRunState→RunLog.mu）与跨 kind 全量扫描
// （objectsByKind→objects.List），welcome 首屏注水随 run 账本增长线性劣化。
//
// 本测试用「face 永久阻塞」假面复现同一词形（读面调用永不返回=引擎锁被占住/全量扫描
// 滞留的等价模拟），断言 #420 同款修复词形三件事：
//  1. 首屏红线：faces 全部永久阻塞时 GET /v1/snapshot 仍须 ≤1s 出 200 响应（旧实现=
//     请求路径内联聚合=12s+，阻塞 face 下直接挂死）；
//  2. 冷启动词形：快照未就绪的响应为 200 + stale:true + refreshing:true（诚实缺面，
//     行集不编造——runs/sessions 等数据键缺席而非空清单冒充）；
//  3. 快照词形：快面下后台首刷完成后同 handler 出全量载荷（schemeKinds/events 键在位、
//     stale=false、cachedAt 代际键在位），且第二次请求 ≤100ms 快投（纳秒级读锁路径）。
package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// getSnapshotBody GET /v1/snapshot with 全程耗时上限（首屏红线断言用）。
func getSnapshotBody(t *testing.T, ts *httptest.Server, max time.Duration) map[string]any {
	t.Helper()
	start := time.Now()
	type res struct {
		body map[string]any
		code int
		err  error
	}
	done := make(chan res, 1)
	go func() {
		resp, err := http.Get(ts.URL + "/v1/snapshot")
		if err != nil {
			done <- res{err: err}
			return
		}
		defer resp.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		done <- res{body: body, code: resp.StatusCode}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("GET /v1/snapshot 传输失败: %v", r.err)
		}
		if r.code != http.StatusOK {
			t.Fatalf("GET /v1/snapshot http=%d（期望 200——缺面也是可用性事实不是错误）", r.code)
		}
		if elapsed := time.Since(start); elapsed > max {
			t.Fatalf("GET /v1/snapshot 耗时 %v > 红线 %v——首屏被引擎锁/全量扫描阻塞（issue #427 回归）", elapsed, max)
		}
		return r.body
	case <-time.After(max):
		t.Fatalf("GET /v1/snapshot %v 未响应——首屏读面被引擎锁/扫描阻塞（issue #427 回归）", max)
		return nil
	}
}

// TestSnapshotFaceSlowFacesRegression issue #427 红线：faces 永久阻塞（引擎锁被占住等价）
// 时 handler 仍须 ≤1s 出 200 响应。旧实现（请求路径内联 snapshotPayload）此用例挂死不返回。
func TestSnapshotFaceSlowFacesRegression(t *testing.T) {
	sch := testCacheScheme(t)
	var gate atomic.Bool
	ts := httptest.NewServer(New(sch, blockingObjects{block: &gate}, nil, nil,
		fakeTriggers{}, blockingRuns{}, nil, nil, nil,
		WithEventLog(fakeEventLog{})))
	defer ts.Close()
	// 装配完成后开闸：此后 objects List 面阻塞；runs.State()（blockingRuns）恒阻塞——
	// 后台首刷滞留在 mergedRunState（RunLog.mu 等价），快照永不就绪=稳定测冷启动词形
	//（不是竞态窗口）。
	gate.Store(true)

	body := getSnapshotBody(t, ts, time.Second)
	if stale, _ := body["stale"].(bool); !stale {
		t.Fatalf("阻塞词形应 stale:true（诚实缺面），got %v", body["stale"])
	}
	if refreshing, _ := body["refreshing"].(bool); !refreshing {
		t.Fatalf("冷启动词形应 refreshing:true（后台首刷在位），got %v", body["refreshing"])
	}
	// 行集不编造：数据键缺席（无 runs/sessions 键冒充空清单）。
	for _, k := range []string{"runs", "sessions", "tasks", "objects"} {
		if _, ok := body[k]; ok {
			t.Fatalf("冷启动词形数据键 %s 不得编造（期望缺席，不冒充空清单）", k)
		}
	}
}

// TestSnapshotFaceCacheServes 快照词形：快面下后台首刷完成，handler 出全量载荷且快投
// （stale=false、cachedAt 代际键在位、单请求毫秒级）——welcome 首屏恢复亚秒级注水。
func TestSnapshotFaceCacheServes(t *testing.T) {
	sch := testCacheScheme(t)
	objs := &fakeObjSrc{objs: []*repository.Object{{
		Kind: "Workflow", Name: "wf-snapshot-face", Scope: "global", ResourceVersion: 7,
		Content: []byte(wfObjectYaml("wf-snapshot-face", "global", nil, []string{"plan", "apply"}, "")),
	}}}
	ts := httptest.NewServer(New(sch, objs, nil, nil,
		fakeTriggers{}, nil, nil, nil, nil,
		WithEventLog(fakeEventLog{})))
	defer ts.Close()

	// 后台首刷间隔内必然完成（快面）；最多等 2s 快照就绪。
	deadline := time.Now().Add(2 * time.Second)
	var body map[string]any
	for {
		body = getSnapshotBody(t, ts, time.Second)
		if stale, _ := body["stale"].(bool); !stale {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("快照未在期限内就绪（后台首刷失效）")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, ok := body["cachedAt"]; !ok {
		t.Fatalf("快照载荷缺 cachedAt 代际键")
	}
	if _, ok := body["schemeKinds"].([]any); !ok {
		t.Fatalf("快照载荷 schemeKinds 缺席: %v", body["schemeKinds"])
	}
	if _, ok := body["events"].([]any); !ok {
		t.Fatalf("快照载荷 events 键缺席（期望空清单词形不冒充全量）: %v", body["events"])
	}
	// 快投词形：同一 handler 连发两次，每次 ≤100ms（读锁快照投递路径）。
	for i := 0; i < 2; i++ {
		getSnapshotBody(t, ts, 100*time.Millisecond)
	}
}

// blockingAlways 装配期/被测期一律阻塞的闸已由 gated blockingObjects + blockingRuns 组合
// 取代（见 TestSnapshotFaceSlowFacesRegression 注释——装配期放行、被测期阻塞，与
// workflows_cache_test 同款词形）。
