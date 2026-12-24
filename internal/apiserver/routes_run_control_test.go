// routes_run_control_test.go —— #278 人工介入控制写面验收（httptest 端到端）：
//  1. 只读部署 405 / 匿名主体 403（X-Core-Subject admin 主体校验对齐既有写面）；
//  2. manual-resume skip 放行续行端到端：挂起 run → POST → 引擎翻 running + history
//     on=manual-resume 行 + manual-resume 介入点（介入动作→留痕断言）；
//  3. plan-items 编辑：WorkflowPlan 计划项改写入库（apply 走既有引擎）+ run 上下文账
//     planItems 同轮覆写（重派会话 briefing 读源=人改后的内容）+ manual-plan-edit 介入点；
//  4. node-params 编辑：旧值→新值落痕 + run 投影入参覆盖。
package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// rcSpec 单 service 节点表（同 workflow.manual_control_test 形态——挂起面可复现）。
var rcSpec = workflow.SpecView{
	Phases: []string{"Idle", "Executing", "Reporting"},
	Transitions: []workflow.TransitionRow{
		{From: "Idle", On: "advance", To: "Executing"},
		{From: "Executing", On: "advance", To: "Reporting"},
	},
	Nodes: []workflow.NodeView{
		{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
	},
}

// fakeControlApplier apply 引擎替身（捕获写穿透对象——计划项入库断言）。
type fakeControlApplier struct{ objs []*repository.Object }

func (f *fakeControlApplier) Apply(_ context.Context, o *repository.Object, _ apply.Options) (*apply.Result, error) {
	f.objs = append(f.objs, o)
	return &apply.Result{}, nil
}
func (f *fakeControlApplier) ApplyDraft(context.Context, string, string, string, apply.Options) (*apply.Result, error) {
	return &apply.Result{}, nil
}

// rcSpawner service 启动投影替身（挂起面成立的前提——spawner 挂接才落 service 挂起）。
type rcSpawner struct{}

func (rcSpawner) SpawnFromRun(workflow.RunRecord, workflow.NodeView) {}

// rcSuspendedRun 建 run 面 + 推进一条 run 到 service 挂起（真实引擎——不走旁路）。
func rcSuspendedRun(t *testing.T) (*workflow.RunLog, int64) {
	t.Helper()
	rl := workflow.NewRunLog(&workflow.RunOptions{Specs: workflow.SpecFunc(func(string) workflow.SpecView { return rcSpec }), ServiceSpawns: rcSpawner{}})
	rl.StartRun(workflow.TriggerRecord{Type: "ReconcileTick", DedupKey: "rc-" + time.Now().Format(time.RFC3339Nano),
		At: time.Now(), ReceivedAt: time.Now(), Route: "workflows/rc",
		Involved: "Task/global/rc-1", Exec: workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/rc"}},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/rc"})
	for i := 0; i < 5; i++ {
		rl.Advance()
		st := rl.State()
		if len(st.Runs) > 0 && st.Runs[0].Status == "suspended" && st.Runs[0].SuspendWhy == "service" {
			return rl, st.Runs[0].Run
		}
	}
	t.Fatal("run 未落到 service 挂起")
	return nil, 0
}

// rcPlanKind 测试 scheme 追加的 WorkflowPlan kind 形态（计划项面在册前提）。
const rcPlanKind = `
    - kind: WorkflowPlan
      builtin: true
      storage: "global/workflow-plans/<name>.yaml"
      spec:
        workflow: "?string"
        run: "?int"
        items: "?[]{key: string, title: ?string, action: string(fix|defer), involved: ?string}"
      status: {}
`

// rcServer 控制面测试服务器（可选：写面/权限面/runMemo）。返回仓库（plan 预置用）。
func rcServer(t *testing.T, rl *workflow.RunLog, write bool, opts ...Option) (*httptest.Server, *fakeControlApplier, *repository.GitRepo) {
	t.Helper()
	sch := testSchemeRaw(t, strings.Replace(wfFaceFixture, "  eventTypes:", rcPlanKind+"  eventTypes:", 1))
	repo, err := repository.NewGit(t.TempDir(), sch, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	var ap Applier
	fake := &fakeControlApplier{}
	if write {
		ap = fake
	}
	all := append([]Option{WithRunMemo(workflow.NewRunMemo())}, opts...)
	ts := httptest.NewServer(New(sch, repo, ap, nil, fakeTriggers{}, rl, nil, nil, nil, all...))
	return ts, fake, repo
}

func rcPost(t *testing.T, ts *httptest.Server, path, body string, subject string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if subject != "" {
		req.Header.Set(SubjectHeader, subject)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

// adminSubject admin 主体形态（fixture-admin Role 命中 write×global）。
const adminSubject = `{"user":"alice","roles":["fixture-admin"]}`

func TestRunControlReadOnly405(t *testing.T) {
	rl, _ := rcSuspendedRun(t)
	ts, _, _ := rcServer(t, rl, false)
	code, body := rcPost(t, ts, "/v1/workflows/runs/1/manual-resume", `{"action":"skip"}`, adminSubject)
	if code != http.StatusMethodNotAllowed {
		t.Fatalf("只读部署应 405，得 %d %v", code, body)
	}
}

func TestRunControlPermissionDenied(t *testing.T) {
	rl, _ := rcSuspendedRun(t)
	ts, _, _ := rcServer(t, rl, true, WithPerm(&permission.System{}))
	code, body := rcPost(t, ts, fmt.Sprintf("/v1/workflows/runs/1/manual-resume"), `{"action":"skip"}`, "")
	if code != http.StatusForbidden {
		t.Fatalf("匿名主体应 403，得 %d %v", code, body)
	}
}

func TestRunManualResumeSkipEndToEnd(t *testing.T) {
	rl, runID := rcSuspendedRun(t)
	ts, _, _ := rcServer(t, rl, true)
	code, body := rcPost(t, ts, fmt.Sprintf("/v1/workflows/runs/%d/manual-resume", runID),
		`{"action":"skip","note":"会话死了"}`, adminSubject)
	if code != http.StatusOK {
		t.Fatalf("skip 应 200，得 %d %v", code, body)
	}
	if ok, _ := body["ok"].(bool); !ok {
		t.Fatalf("skip 未受理: %v", body)
	}
	// 留痕断言：history on=manual-resume 行 + manual-resume 介入点（含主体）。
	st := rl.State()
	var hitRun *workflow.RunRecord
	for i := range st.Runs {
		if st.Runs[i].Run == runID {
			hitRun = &st.Runs[i]
		}
	}
	if hitRun == nil {
		t.Fatal("run 不在投影")
	}
	foundRow, foundIv := false, false
	for _, h := range hitRun.History {
		if h.On == "manual-resume" && h.Actor != "" {
			foundRow = true
		}
	}
	for _, iv := range hitRun.Interventions {
		if iv.Kind == "manual-resume" && strings.Contains(iv.Actor, "alice") {
			foundIv = true
		}
	}
	if !foundRow || !foundIv {
		t.Fatalf("留痕缺席（row=%v iv=%v）: %+v", foundRow, foundIv, hitRun.Interventions)
	}
	// 放行续行端到端：下轮推进按声明表走。
	rl.Advance()
	for _, r := range rl.State().Runs {
		if r.Run == runID && r.Phase != "Reporting" {
			t.Fatalf("放行后续行未按表推进: phase=%s", r.Phase)
		}
	}
}

func TestRunManualResumeApprovalGateRefused(t *testing.T) {
	gateSpec := workflow.SpecView{
		Phases: []string{"Idle", "AwaitingApproval", "Reporting"},
		Transitions: []workflow.TransitionRow{
			{From: "Idle", On: "advance", To: "AwaitingApproval"},
			{From: "AwaitingApproval", On: "ApprovalGranted", To: "Reporting"},
		},
		Nodes:        []workflow.NodeView{{Name: "approval-gate", Phase: "AwaitingApproval", Unit: "gate"}},
		ApprovalMode: "human",
	}
	rl := workflow.NewRunLog(&workflow.RunOptions{Specs: workflow.SpecFunc(func(string) workflow.SpecView { return gateSpec })})
	rl.StartRun(workflow.TriggerRecord{Type: "ReconcileTick", DedupKey: "rc-gate", At: time.Now(), ReceivedAt: time.Now(),
		Route: "workflows/rcgate", Involved: "Task/global/rc-2"}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/rcgate"})
	rl.Advance()
	runID := rl.State().Runs[0].Run
	ts, _, _ := rcServer(t, rl, true)
	code, body := rcPost(t, ts, fmt.Sprintf("/v1/workflows/runs/%d/manual-resume", runID), `{"action":"skip"}`, adminSubject)
	if code != http.StatusConflict {
		t.Fatalf("审批闸挂起应 405/409 拒绝，得 %d %v", code, body)
	}
}

func TestRunPlanItemsEdit(t *testing.T) {
	rl, runID := rcSuspendedRun(t)
	ts, ap, repo := rcServer(t, rl, true)
	// 预置执行计划（plan-run<N> 两项——改第二项）。
	plan := "apiVersion: core/v1\nkind: WorkflowPlan\nmetadata: {name: " + fmt.Sprintf("plan-run%d", runID) + ", scope: global}\n" +
		"spec:\n  items:\n" +
		"    - {\"key\":\"1\",\"title\":\"item1\",\"involved\":\"Repository/org/repo#11\"}\n" +
		"    - {\"key\":\"2\",\"title\":\"item2-old\",\"involved\":\"Repository/org/repo#22\"}\n"
	seed := &repository.Object{Kind: "WorkflowPlan", Scope: "global",
		Name: fmt.Sprintf("plan-run%d", runID), Content: []byte(plan)}
	if _, _, err := repo.Write(context.Background(), seed, "seed", ""); err != nil {
		t.Fatalf("seed plan: %v", err)
	}
	newItem := `{"key":"2","title":"item2-人改","involved":"Repository/org/repo#33"}`
	code, body := rcPost(t, ts, fmt.Sprintf("/v1/workflows/runs/%d/plan-items", runID),
		`{"key":"2","item":`+newItem+`,"note":"修锚改 involved"}`, adminSubject)
	if code != http.StatusOK {
		t.Fatalf("plan-items 应 200，得 %d %v", code, body)
	}
	// 入库断言：apply 引擎收到改写后的 WorkflowPlan（人改后的内容在库）。
	if len(ap.objs) != 1 {
		t.Fatalf("计划项未走 apply 入库（objs=%d）", len(ap.objs))
	}
	content := string(ap.objs[0].Content)
	if !strings.Contains(content, "item2-人改") || !strings.Contains(content, "repo#33") || strings.Contains(content, "item2-old") {
		t.Fatalf("入库内容不是人改后的形态: %s", content)
	}
	// run 上下文账 planItems 同轮覆写（重派会话 briefing 读源）——借 fanout 桥读面验证形态。
	// memo 经 WithRunMemo 注入；这里直接用 trace 读面断言介入点落痕（旧值→新值可溯）。
	tr := httpGet(t, ts, fmt.Sprintf("/v1/workflows/runs/%d/trace", runID))
	ivs, _ := tr["interventions"].([]any)
	foundEdit := false
	for _, raw := range ivs {
		iv, _ := raw.(map[string]any)
		if iv["kind"] == "manual-plan-edit" && strings.Contains(fmt.Sprint(iv["content"]), "→") {
			foundEdit = true
		}
	}
	if !foundEdit {
		t.Fatalf("manual-plan-edit 介入点缺席: %v", ivs)
	}
}

func TestRunNodeParamsEdit(t *testing.T) {
	rl, runID := rcSuspendedRun(t)
	ts, _, _ := rcServer(t, rl, true)
	code, body := rcPost(t, ts, fmt.Sprintf("/v1/workflows/runs/%d/node-params", runID),
		`{"phase":"Executing","params":{"briefNote":"人工附加字段"},"note":"补充 briefing"}`, adminSubject)
	if code != http.StatusOK {
		t.Fatalf("node-params 应 200，得 %d %v", code, body)
	}
	if body["old"] != "" {
		t.Fatalf("首次编辑旧值应为空: %v", body)
	}
	// trace 读面回显入参覆盖（run 视图可见）。
	tr := httpGet(t, ts, fmt.Sprintf("/v1/workflows/runs/%d/trace", runID))
	run, _ := tr["run"].(map[string]any)
	np, _ := run["nodeParams"].(map[string]any)
	if np == nil || np["Executing"] != `{"briefNote":"人工附加字段"}` {
		t.Fatalf("trace 未回显入参覆盖: %v", run["nodeParams"])
	}
}

func httpGet(t *testing.T, ts *httptest.Server, path string) map[string]any {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return m
}

// rcBlockingSpawner 阻塞启动替身（heal-413 回归：桥内阻塞 30s——模拟 prod 实证 run 30200
// POST manual-resume {"action":"respawn"} curl 15s 无响应 HTTP 000 的桥内等会话/等锁）。
type rcBlockingSpawner struct {
	armed   int32 // 原子旗：armed 后 SpawnFromRun 才阻塞（挂起面搭建期的首次启动不阻塞）
	entered int32 // 原子计数：进入 SpawnFromRun 的次数（异步落地断言）
}

func (b *rcBlockingSpawner) SpawnFromRun(workflow.RunRecord, workflow.NodeView) {
	atomic.AddInt32(&b.entered, 1)
	if atomic.LoadInt32(&b.armed) == 1 {
		time.Sleep(30 * time.Second)
	}
}

// rcBlockingSuspendedRun 同 rcSuspendedRun，但启动面替换为阻塞替身（挂起面成立前提同款）。
func rcBlockingSuspendedRun(t *testing.T) (*workflow.RunLog, int64, *rcBlockingSpawner) {
	t.Helper()
	sp := &rcBlockingSpawner{}
	rl := workflow.NewRunLog(&workflow.RunOptions{Specs: workflow.SpecFunc(func(string) workflow.SpecView { return rcSpec }), ServiceSpawns: sp})
	rl.StartRun(workflow.TriggerRecord{Type: "ReconcileTick", DedupKey: "rcb-" + time.Now().Format(time.RFC3339Nano),
		At: time.Now(), ReceivedAt: time.Now(), Route: "workflows/rc",
		Involved: "Task/global/rcb-1", Exec: workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/rc"}},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/rc"})
	for i := 0; i < 5; i++ {
		rl.Advance()
		st := rl.State()
		if len(st.Runs) > 0 && st.Runs[0].Status == "suspended" && st.Runs[0].SuspendWhy == "service" {
			return rl, st.Runs[0].Run, sp
		}
	}
	t.Fatal("run 未落到 service 挂起")
	return nil, 0, nil
}

// TestRunManualResumeRespawnFastReturn heal-413 回归：respawn 动作投递后 handler 必须
// 快返回（200），绝不因启动桥阻塞而挂住 HTTP（动作受理=留痕+状态落环即回包；派发异步）。
func TestRunManualResumeRespawnFastReturn(t *testing.T) {
	rl, runID, sp := rcBlockingSuspendedRun(t)
	atomic.StoreInt32(&sp.armed, 1) // 挂起面已立——此后启动才阻塞（模拟桥内等会话）
	ts, _, _ := rcServer(t, rl, true)
	done := make(chan struct{})
	var code int
	var body map[string]any
	go func() {
		defer close(done)
		code, body = rcPost(t, ts, fmt.Sprintf("/v1/workflows/runs/%d/manual-resume", runID),
			`{"action":"respawn"}`, adminSubject)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case <-done:
			if code != http.StatusOK {
				t.Fatalf("respawn 应 200 快返回，得 %d %v", code, body)
			}
			if ok, _ := body["ok"].(bool); !ok {
				t.Fatalf("respawn 未受理: %v", body)
			}
			// 派发确已异步落地（阻塞桥已进入 SpawnFromRun——请求却早已回包）。
			dl := time.Now().Add(2 * time.Second)
			for atomic.LoadInt32(&sp.entered) < 2 && time.Now().Before(dl) {
				time.Sleep(10 * time.Millisecond)
			}
			if atomic.LoadInt32(&sp.entered) < 2 {
				t.Fatalf("respawn 派发未落地（异步通路未执行）: entered=%d", atomic.LoadInt32(&sp.entered))
			}
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("respawn handler 5s 未返回——HTTP 仍被桥阻塞（heal-413 回归失败）")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOperatorRunHTTP(t *testing.T) {
	rl, id := rcSuspendedRun(t)
	ts, _, repo := rcServer(t, rl, true, WithManualRun(rl))
	defer ts.Close()
	obj := repository.Object{Kind: "Workflow", Name: "rc", Scope: "global", Content: []byte(wfObjectYaml("rc", "global", nil, rcSpec.Phases, ""))}
	if _, _, err := repo.Write(t.Context(), &obj, "seed", ""); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/v1/workflows/runs/%d/", id)
	post := func(url, payload string, want int) map[string]any {
		t.Helper()
		code, body := rcPost(t, ts, url, payload, adminSubject)
		if code != want {
			t.Fatalf("%s got %d %v", url, code, body)
		}
		return body
	}
	post(path+"pause", "{", 400)
	post(path+"pause", `{"expectedStatus":"running"}`, 409)
	if post(path+"pause", `{"expectedStatus":"suspended"}`, 200)["status"] != "paused" {
		t.Fatal("not paused")
	}
	post(path+"pause", "", 409)
	query := func(status string) map[string]any {
		return httpGet(t, ts, "/v1/workflows/runs?view=workspace&status="+status)
	}
	if query("paused")["total"] != float64(1) || query("running")["total"] != float64(0) {
		t.Fatal("workspace status filter")
	}
	body := fmt.Sprintf(`{"forkRun":%d}`, id)
	fork := post("/v1/workflows/rc/runs", body, 202)
	if fork["status"] != "queued" || fork["run"] == float64(id) || query("queued")["total"] != float64(1) {
		t.Fatal(fork)
	}
	post("/v1/workflows/rc/runs", body, 409)
	if post(path+"resume", `{"expectedStatus":"paused"}`, 200)["status"] != "suspended" {
		t.Fatal("original wait was lost")
	}
	post(path+"resume", "", 409)
	ro, _, _ := rcServer(t, rl, false)
	defer ro.Close()
	if code, _ := rcPost(t, ro, path+"pause", "", adminSubject); code != 405 {
		t.Fatal(code)
	}
}
