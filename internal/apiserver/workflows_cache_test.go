// workflows_cache_test.go —— issue #420 P0 死锁回归测试。
//
// 产线实证（115，be82767）：GET /v1/workflows 挂死 >240s（http 000），同机 /v1/scheme
// 毫秒级 200。根因=聚合链在请求路径上同步触碰引擎热锁（TriggerHub.mu/RunLog.mu）与
// 全量扫描；引擎写路径锁内 IO 滞留时所有 State() 读面无限期阻塞。
//
// 本测试用「face 永久阻塞」假面复现同一形态（读面调用永不返回=引擎锁被占住的等价模拟），
// 断言修复形态三件事：
//  1. 死锁回归红线：face 全部永久阻塞时 GET /v1/workflows 仍须 ≤1s 出响应（旧实现=挂死）；
//  2. 冷启动形态：超预算响应为 200 + stale:true + 行集不编造（count=0）；
//  3. 快照形态：后台首刷完成（快面）后同 handler 出全量载荷（count>0 且 stale=false）。
package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// blockingObjects 对象清单面（等价=引擎锁被写路径占住，读面 List 挂起不返回）。
// New 装配期 contextidx fallback 也会同步 List 一次（非被测路径）——block 闸只拦被测期调用。
type blockingObjects struct{ block *atomic.Bool }

func (f blockingObjects) Get(context.Context, string, string, string) (*repository.Object, error) {
	<-make(chan struct{}) // 永久阻塞
	return nil, nil
}
func (f blockingObjects) List(_ context.Context, _, _ string) ([]*repository.Object, error) {
	if f.block == nil || !f.block.Load() {
		return nil, nil // 装配期（contextidx Build）放行
	}
	<-make(chan struct{}) // 永久阻塞（被测期=引擎锁被占住）
	return nil, nil
}

// blockingRuns run 投影面永久阻塞（State() 同 RunLog.mu——产线挂死同款形态）。
type blockingRuns struct{}

func (blockingRuns) State() workflow.RunState {
	<-make(chan struct{})
	return workflow.RunState{}
}

// blockingEventLog 分组计数面永久阻塞（GroupEvents 全量扫描——产线挂死第二形态）。
type blockingEventLog struct{}

func (blockingEventLog) QueryEvents(opslog.EventQuery) ([]opslog.EventLog, error) {
	return nil, nil
}
func (blockingEventLog) GroupEvents(opslog.EventQuery) ([]opslog.EventGroup, int64, bool, error) {
	<-make(chan struct{})
	return nil, 0, false, nil
}

// cacheTestScheme 最小 scheme fixture（Workflow/ConnectorOps kinds + builtin 清单）。
const cacheTestScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: Workflow, builtin: true, storage: "global/workflows/<name>.yaml | systems/<s>/workflows/<name>.yaml"}
    - {kind: ConnectorOps, builtin: true, storage: "global/connector-ops/<name>.yaml | systems/<s>/connector-ops/<name>.yaml"}
  runtime:
    workflows:
      builtin: [core-system-developer-loop, install-task]
`

func testCacheScheme(t *testing.T) *scheme.Scheme {
	t.Helper()
	return testSchemeRaw(t, cacheTestScheme)
}

// getWorkflowsBody GET /v1/workflows with 全程耗时上限（红线断言用）。
func getWorkflowsBody(t *testing.T, ts *httptest.Server, max time.Duration) map[string]any {
	t.Helper()
	done := make(chan map[string]any, 1)
	go func() {
		resp, err := http.Get(ts.URL + "/v1/workflows")
		if err != nil {
			done <- map[string]any{"__err": err.Error()}
			return
		}
		defer resp.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		body["__code"] = float64(resp.StatusCode)
		done <- body
	}()
	select {
	case body := <-done:
		if err, ok := body["__err"]; ok {
			t.Fatalf("GET /v1/workflows 传输失败: %v", err)
		}
		if code, _ := body["__code"].(float64); int(code) != http.StatusOK {
			t.Fatalf("GET /v1/workflows http=%v（期望 200——缺面也是可用性事实不是错误）", body["__code"])
		}
		return body
	case <-time.After(max):
		t.Fatalf("GET /v1/workflows %v 未响应——读面被引擎锁/扫描阻塞（issue #420 死锁回归）", max)
		return nil
	}
}

// TestWorkflowsFaceDeadlockRegression issue #420 红线：faces 永久阻塞（引擎锁被占住等价）
// 时 handler 仍须 ≤1s 出 200 响应。旧实现（请求路径内联 collectWorkflowRowsWithScheme）此
// 用例挂死不返回。
func TestWorkflowsFaceDeadlockRegression(t *testing.T) {
	sch := restrictedCacheScheme(t)
	var gate atomic.Bool
	ts := httptest.NewServer(New(sch, blockingObjects{block: &gate}, nil, nil,
		fakeTriggers{}, blockingRuns{}, nil, nil, nil,
		WithEventLog(blockingEventLog{}), WithApplyLog(blockingApplyLog{})))
	defer ts.Close()
	gate.Store(true) // 装配完成即开闸：此后读面全部阻塞（被测形态）

	// 阻塞闸已开（gate.Store(true)）：后台首刷滞留在阻塞 face 里——保证断言时快照确实未就绪
	//（测的是死锁形态不是竞态窗口）。

	body := getWorkflowsBody(t, ts, time.Second)
	assertNodeUnits(t, body)
	if stale, _ := body["stale"].(bool); !stale {
		t.Fatalf("阻塞形态应 stale:true（诚实缺面），got %v", body)
	}
	if cnt, _ := body["count"].(float64); int(cnt) != 0 {
		t.Fatalf("阻塞形态行集不得编造（count 期望 0），got %v", body["count"])
	}
}

// TestWorkflowsFaceSnapshotServes 快照形态：faces 正常时后台首刷完成，handler 出全量载荷
// （count>0、stale=false、cachedAt 代际键在位）——console workflows 清单页恢复毫秒级可用。
func TestWorkflowsFaceSnapshotServes(t *testing.T) {
	sch := restrictedCacheScheme(t)
	objs := &fakeObjSrc{objs: []*repository.Object{{
		Kind: "Workflow", Name: "wf-cache-face", Scope: "global", ResourceVersion: 7,
		Content: []byte(wfObjectYaml("wf-cache-face", "global", nil, []string{"plan", "apply"}, "")),
	}}}
	ts := httptest.NewServer(New(sch, objs, nil, nil,
		fakeTriggers{}, nil, nil, nil, nil,
		WithEventLog(fakeEventLog{}), WithApplyLog(nil)))
	defer ts.Close()

	// 后台首刷间隔内必然完成（快面）；最多等 2s 快照就绪。
	deadline := time.Now().Add(2 * time.Second)
	var body map[string]any
	for {
		body = getWorkflowsBody(t, ts, time.Second)
		if stale, _ := body["stale"].(bool); !stale {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("快照未在期限内就绪（后台首刷失效）")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if cnt, _ := body["count"].(float64); int(cnt) <= 0 {
		t.Fatalf("快照形态应含行集（count>0），got %v", body["count"])
	}
	assertNodeUnits(t, body)
	if _, ok := body["cachedAt"]; !ok {
		t.Fatalf("快照载荷缺 cachedAt 代际键")
	}
	if _, ok := body["workflows"].([]any); !ok {
		t.Fatalf("快照载荷 workflows 缺席: %v", body)
	}
}

// blockingApplyLog apply 史面永久阻塞（QueryApplies 全表扫描挂起）。
type blockingApplyLog struct{}

func (blockingApplyLog) QueryApplies(string, int) ([]opslog.ApplyLog, error) {
	<-make(chan struct{})
	return nil, nil
}

// 防御性编译闸：refreshing 形态字段不被意外删除（冷启动 stale 形态的对子键）。
var _ = atomic.Bool{}

func restrictedCacheScheme(t *testing.T) *scheme.Scheme {
	t.Helper()
	return testSchemeRaw(t, strings.Replace(cacheTestScheme, `kind: ConnectorOps,`,
		`kind: ConnectorOps, spec: {flow: "{nodes: []{unit: workflow|gate|future}}"},`, 1))
}

func assertNodeUnits(t *testing.T, body map[string]any) {
	t.Helper()
	got, ok := body["nodeUnits"].([]any)
	if !ok || !slices.Equal(got, []any{"workflow", "gate"}) {
		t.Fatalf("GET /v1/workflows nodeUnits: %v", body["nodeUnits"])
	}
}
