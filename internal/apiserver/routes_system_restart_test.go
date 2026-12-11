// routes_system_restart_test.go —— issue #432 POST /v1/system/restart 机械直测：
// admin 闸（403 fail-closed / admin 字面量放行）、无 supervisor 诚实 409、
// 202 受理+运行面快照同源+逐 running run 落 history on=config-restart 留痕+shutdown 回调触发、
// GET 预读零副作用、面未装配 405 代际判别器。
package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// restartHistoryRow AppendHistory 记账行（on=config-restart 留痕断言用）。
type restartHistoryRow struct {
	run  int64
	on   string
	note string
}

// restartRunsStub 最小 RunFace+RunRestartTraceFace 桩（内存 State + history 记账）。
type restartRunsStub struct {
	runs    []workflow.RunRecord
	history []restartHistoryRow
}

func (s *restartRunsStub) State() workflow.RunState {
	return workflow.RunState{Runs: append([]workflow.RunRecord{}, s.runs...)}
}
func (s *restartRunsStub) AppendHistory(runID int64, on, note string) bool {
	s.history = append(s.history, restartHistoryRow{run: runID, on: on, note: note})
	return true
}

func restartHandler(t *testing.T, runs *restartRunsStub, shutdown RestartShutdownFace, supervised func() bool) http.Handler {
	t.Helper()
	return New(nil, nil, nil, nil, nil, runs, nil, nil, nil,
		WithSystemRestart(shutdown, supervised),
		WithPerm(permission.NewLoadedSystem())) // #455：admin 断言走快照内置对象（零值=全拒）
}

func subjHeader(user string, roles ...string) string {
	b, _ := json.Marshal(map[string]any{"user": user, "roles": roles})
	return string(b)
}

func TestRestart405WhenFaceMissing(t *testing.T) {
	h := New(nil, nil, nil, nil, nil, &restartRunsStub{}, nil, nil, nil)
	for _, method := range []string{"GET", "POST"} {
		req := httptest.NewRequest(method, "/v1/system/restart", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s 面未装配应 405，得 %d", method, rec.Code)
		}
	}
}

func TestRestartForbiddenNonAdmin(t *testing.T) {
	runs := &restartRunsStub{}
	h := restartHandler(t, runs, func(string) error { return nil }, func() bool { return true })
	req := httptest.NewRequest("POST", "/v1/system/restart", nil)
	req.Header.Set(SubjectHeader, subjHeader("ops", "role/devtools-viewer"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("非 admin 应 403，得 %d", rec.Code)
	}
	if len(runs.history) != 0 {
		t.Fatalf("被拒请求不得落留痕： %+v", runs.history)
	}
}

func TestRestart409NoSupervisor(t *testing.T) {
	runs := &restartRunsStub{}
	var exited bool
	h := restartHandler(t, runs, func(string) error { exited = true; return nil }, func() bool { return false })
	req := httptest.NewRequest("POST", "/v1/system/restart", nil)
	req.Header.Set(SubjectHeader, subjHeader("admin-op", "global/admin"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("无 supervisor 应诚实 409，得 %d", rec.Code)
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["code"] != "no-supervisor" {
		t.Fatalf("409 应带 code=no-supervisor，得 %v", body["code"])
	}
	if exited {
		t.Fatal("无 supervisor 不得触发退出")
	}
}

func TestRestartAcceptedWithSnapshotAndTrace(t *testing.T) {
	runs := &restartRunsStub{runs: []workflow.RunRecord{
		{Run: 7, Workflow: "core-workflow", Status: workflow.RunRunning, Phase: "implement"},
		{Run: 8, Workflow: "core-workflow", Status: workflow.RunSuspended, Phase: "approval"},
		{Run: 9, Workflow: "deploy-system-workflow", Status: workflow.RunRunning, Phase: "verify"},
	}}
	shutdownGot := make(chan string, 1)
	h := restartHandler(t, runs, func(reason string) error { shutdownGot <- reason; return nil },
		func() bool { return true })
	req := httptest.NewRequest("POST", "/v1/system/restart", strings.NewReader(`{"reasonRef":"console:scheme-save"}`))
	req.Header.Set(SubjectHeader, subjHeader("admin-op", "global/admin"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("admin+supervisor 应 202，得 %d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["runningRuns"] != float64(2) {
		t.Fatalf("runningRuns 应=2，得 %v", body["runningRuns"])
	}
	// 先落留痕再退出：两running run 各一条 on=config-restart。
	if len(runs.history) != 2 {
		t.Fatalf("应逐 running run 落 2 条留痕，得 %d", len(runs.history))
	}
	for _, hrow := range runs.history {
		if hrow.on != "config-restart" {
			t.Fatalf("留痕 on 词形应=config-restart，得 %q", hrow.on)
		}
		if !contains(hrow.note, "Actor=admin-op") {
			t.Fatalf("留痕应带 Actor=admin-op：%q", hrow.note)
		}
	}
	select {
	case got := <-shutdownGot:
		if got != "console:scheme-save" {
			t.Fatalf("shutdown 应收到因由词，得 %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown 未被触发（异步退出段缺席）")
	}
}

func TestRestartPreflightGetZeroSideEffect(t *testing.T) {
	runs := &restartRunsStub{runs: []workflow.RunRecord{
		{Run: 3, Workflow: "w", Status: workflow.RunRunning, Phase: "p"},
	}}
	h := restartHandler(t, runs, func(string) error { return nil }, func() bool { return true })
	req := httptest.NewRequest("GET", "/v1/system/restart", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET 预读应 200，得 %d", rec.Code)
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["runningRuns"] != float64(1) || body["supervised"] != true {
		t.Fatalf("预读词形不符：%v", body)
	}
	if len(runs.history) != 0 {
		t.Fatal("GET 预读零副作用（不落留痕）")
	}
}
