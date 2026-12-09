// session_dead_probe337_test.go —— issue #337 死会话 transcript 提前落稿验收：
//  1. 载荷词形解析（合法/残缺拒收）；
//  2. 探活死证据落稿=SessionLog 对象（doc 名幂等、rv 覆写、note 带 [dead-session-probe] 词形）；
//  3. 侧车在账=transcript 真捕获（format=raw）；全源缺席=显式未捕获词形照落稿不冒充 raw；
//  4. 无投影定位锚/无 repo/run=0=noop 零翻转（伴随动作不越权）。
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/klauspost/compress/zstd"
)

// t337MemRepo 内存对象库假实现（Get/Write 最小面——SessionLog 落稿验收）。
type t337MemRepo struct {
	objs map[string]*repository.Object
}

// Close Repository 关停面（假实现 noop——接口满足用）。
func (r *t337MemRepo) Close() error { return nil }

// List Repository 列举面（假实现空集——本测不消费）。
func (r *t337MemRepo) List(_ context.Context, _, _ string) ([]*repository.Object, error) {
	return nil, nil
}

// Watch Repository 变更通知面（假实现零通道——本测不消费）。
func (r *t337MemRepo) Watch(_ context.Context) (<-chan string, error) {
	return nil, nil
}

func (r *t337MemRepo) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if o, ok := r.objs[kind+"/"+scope+"/"+name]; ok {
		return o, nil
	}
	return nil, repository.ErrNotFound
}

func (r *t337MemRepo) Write(_ context.Context, o *repository.Object, _ string, _ string) (int64, string, error) {
	key := o.Kind + "/" + o.Scope + "/" + o.Name
	prev, existed := r.objs[key]
	if existed {
		o.ResourceVersion = prev.ResourceVersion + 1
	} else {
		o.ResourceVersion = 1
	}
	cp := *o
	r.objs[key] = &cp
	action := "create"
	if existed {
		action = "update"
	}
	return o.ResourceVersion, action, nil
}

func newT337Bridge(repo *t337MemRepo, recs []workflow.ServiceSpawnRecord) *serviceSpawnBridge {
	return &serviceSpawnBridge{
		repo:   repo,
		spawns: spawnLogWithRecords(recs),
		logf:   func(string, ...any) {},
	}
}

// Test337DeadProbeParsePayload 载荷词形解析（合法收；残缺/非 map 拒——不冒充判定）。
func Test337DeadProbeParsePayload(t *testing.T) {
	p, ok := parseDeadSessionProbePayload(map[string]any{"anchor": "pid:123", "pid": float64(123), "reason": "pid=123 已死", "note": "挂起 6m"})
	if !ok || p.Anchor != "pid:123" || p.PID != 123 || p.Note != "挂起 6m" {
		t.Fatalf("合法载荷应解析: ok=%v %+v", ok, p)
	}
	if _, ok := parseDeadSessionProbePayload(map[string]any{"anchor": "pid:123"}); ok {
		t.Fatal("reason 缺席应拒收")
	}
	if _, ok := parseDeadSessionProbePayload("pid:123"); ok {
		t.Fatal("非 map 词形应拒收")
	}
}

// Test337DeadProbeArchiveWithTranscript 侧车在账=transcript 真捕获落 raw 格式 + note 词形。
func Test337DeadProbeArchiveWithTranscript(t *testing.T) {
	repo := &t337MemRepo{objs: map[string]*repository.Object{}}
	spawnRec := workflow.ServiceSpawnRecord{Seq: 1, Run: 337, Workflow: "builtin-devops-core", Node: "developer-system", Phase: "Executing", Status: workflow.SpawnSpawned, Session: "pid:123"}
	bridge := newT337Bridge(repo, []workflow.ServiceSpawnRecord{spawnRec})
	// #331 侧车（pid 锚 transcript 来源）写入真 zstd 内容——宿主 service-session.mjs 同产物词形。
	writeT337Sidecar(t, spawnRec)
	bridge.ReportDeadSessionProbe(337, "developer-system", deadSessionProbePayload{
		Anchor: "pid:123", PID: 123, Reason: "pid=123 已死（kill 0=进程不存在）", Note: "挂起 6m 探活先行",
	})
	o, err := repo.Get(context.Background(), "SessionLog", "global", sessionRawDocName(337, "developer-system"))
	if err != nil || o == nil {
		t.Fatalf("死会话 SessionLog 应落稿: %v", err)
	}
	s := string(o.Content)
	if !strings.Contains(s, "[dead-session-probe]") || !strings.Contains(s, "pid=123 已死") {
		t.Fatalf("note 应带死探活词形: %.400s", s)
	}
	if !strings.Contains(s, "format: raw") || !strings.Contains(s, "死前最后输出") {
		t.Fatalf("侧车 transcript 应真捕获（format=raw）: %.400s", s)
	}
	// 幂等覆写：再次上报=同对象 rv 递增（不重复建对象）。
	bridge.ReportDeadSessionProbe(337, "developer-system", deadSessionProbePayload{Anchor: "pid:123", PID: 123, Reason: "pid=123 已死"})
	o2, _ := repo.Get(context.Background(), "SessionLog", "global", sessionRawDocName(337, "developer-system"))
	if o2.ResourceVersion != o.ResourceVersion+1 {
		t.Fatalf("重复上报应 rv 覆写: %d → %d", o.ResourceVersion, o2.ResourceVersion)
	}
}

// Test337DeadProbeAbsentSourcesStillLands 全源缺席=显式未捕获词形照落稿（不冒充 raw，
// run 视图可读死因由——#312 同口径）。
func Test337DeadProbeAbsentSourcesStillLands(t *testing.T) {
	repo := &t337MemRepo{objs: map[string]*repository.Object{}}
	spawnRec := workflow.ServiceSpawnRecord{Seq: 1, Run: 338, Workflow: "builtin-devops-core", Node: "verify", Phase: "Verifying", Status: workflow.SpawnSpawned, Session: "pid:456"}
	bridge := newT337Bridge(repo, []workflow.ServiceSpawnRecord{spawnRec})
	bridge.ReportDeadSessionProbe(338, "verify", deadSessionProbePayload{Anchor: "pid:456", PID: 456, Reason: "pid=456 已死"})
	o, err := repo.Get(context.Background(), "SessionLog", "global", sessionRawDocName(338, "verify"))
	if err != nil || o == nil {
		t.Fatalf("全源缺席也应落稿（显式未捕获词形）: %v", err)
	}
	s := string(o.Content)
	if !strings.Contains(s, sessionTranscriptUncapturedPrefix) {
		t.Fatalf("应带显式未捕获词形: %.300s", s)
	}
	if strings.Contains(s, "format: raw") {
		t.Fatal("全源缺席不得冒充 raw")
	}
	if !strings.Contains(s, "pid=456 已死") {
		t.Fatal("死因由应随 note 在案")
	}
}

// Test337DeadProbeNoopGuards 无投影定位锚 / run=0 / node 空 / repo 缺席 / 载荷残缺=noop。
func Test337DeadProbeNoopGuards(t *testing.T) {
	repo := &t337MemRepo{objs: map[string]*repository.Object{}}
	bridge := newT337Bridge(repo, []workflow.ServiceSpawnRecord{{Seq: 1, Run: 9, Node: "other-node", Status: workflow.SpawnSpawned}})
	bridge.ReportDeadSessionProbe(337, "developer-system", deadSessionProbePayload{Anchor: "pid:1", Reason: "已死"}) // 无同 run+node 投影
	bridge.ReportDeadSessionProbe(0, "developer-system", deadSessionProbePayload{Anchor: "pid:1", Reason: "已死"})  // run=0
	bridge.ReportDeadSessionProbe(337, "", deadSessionProbePayload{Anchor: "pid:1", Reason: "已死"})                // node 空
	nilRepo := &serviceSpawnBridge{spawns: spawnLogWithRecords([]workflow.ServiceSpawnRecord{{Seq: 1, Run: 337, Node: "developer-system", Status: workflow.SpawnSpawned}}), logf: func(string, ...any) {}}
	nilRepo.ReportDeadSessionProbe(337, "developer-system", deadSessionProbePayload{Anchor: "pid:1", Reason: "已死"}) // repo 缺席
	if len(repo.objs) != 0 {
		t.Fatalf("守卫词形应全部 noop，得 %v", repo.objs)
	}
}

// spawnLogWithRecords 带预置投影的 ServiceSpawnLog（deadProbeSpawnRecord 定位读面）——
// Dispatch 落 spawned 投影后回填锚（AttachSession 同词形）。
func spawnLogWithRecords(recs []workflow.ServiceSpawnRecord) *workflow.ServiceSpawnLog {
	log := workflow.NewServiceSpawnLog(nil)
	for _, r := range recs {
		placed := log.Dispatch(workflow.ServiceSpawnRecord{Run: r.Run, Workflow: r.Workflow, Node: r.Node, Phase: r.Phase})
		if placed.Seq > 0 && r.Session != "" {
			log.AttachSession(placed.Seq, r.Session)
		}
	}
	return log
}

// writeT337Sidecar 把 dsh 会话导出 jsonl 压成 zstd 侧车（宿主 service-session.mjs 同产物词形）。
func writeT337Sidecar(t *testing.T, rec workflow.ServiceSpawnRecord) {
	t.Helper()
	p := sessionTranscriptSidecarPath(rec)
	if p == "" {
		t.Skip("HOME 缺席——侧车路径无从拼起")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	zw, err := zstd.NewWriter(f)
	if err != nil {
		t.Fatal(err)
	}
	jsonl := strings.Join([]string{
		`{"type":"session","id":"s-337","cwd":"/home/x/repo"}`,
		`{"type":"user/message","data":{"content":[{"type":"text","text":"修复 #337"}]}}`,
		`{"type":"assistant/message","data":{"message":{"content":[{"type":"text","text":"死前最后输出：go build 绿"}]}}}`,
		"",
	}, "\n")
	if _, err := zw.Write([]byte(jsonl)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(p) })
}

// Test337EndToEndDeadProbeToSessionLog 端到端接线验收：RunLog.Advance 探活判死 →
// OnServiceDeadProbe → serviceSpawnBridge.ReportDeadSessionProbe → SessionLog 落稿 +
// receiptStats.DeadProbesReported 计数（真实退出的子进程 pid）。
func Test337EndToEndDeadProbeToSessionLog(t *testing.T) {
	cmd := exec.Command("/bin/true")
	if err := cmd.Run(); err != nil {
		t.Skipf("无法运行 /bin/true: %v", err)
	}
	deadPID := cmd.Process.Pid
	deadAnchor := fmt.Sprintf("pid:%d", deadPID)

	repo := &t337MemRepo{objs: map[string]*repository.Object{}}
	spawns := workflow.NewServiceSpawnLog(nil)
	bridge := &serviceSpawnBridge{
		repo:   repo,
		spawns: spawns,
		logf:   func(string, ...any) {},
	}
	spec := workflow.SpecView{
		Phases: []string{"Idle", "Executing", "Reporting"},
		Transitions: []workflow.TransitionRow{
			{From: "Idle", On: workflow.EdgeAdvance, To: "Executing"},
			{From: "Executing", On: workflow.EdgeAdvance, To: "Reporting"},
		},
		Nodes: []workflow.NodeView{
			{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
			{Name: "report", Phase: "Reporting", Unit: "agent", Op: "archive-report"},
		},
	}
	// 用轻量假 spawner 记落点并立刻把真实死 pid 回填进 spawns（模拟宿主 ack 返回 pid 后进程崩溃）。
	var spawned int
	var runs *workflow.RunLog
	runs = workflow.NewRunLog(&workflow.RunOptions{
		Specs: workflow.SpecFunc(func(string) workflow.SpecView { return spec }),
		ServiceSpawns: t337SpawnerFunc(func(run workflow.RunRecord, node workflow.NodeView) {
			spawned++
			rec := spawns.Dispatch(workflow.ServiceSpawnRecord{
				Run: run.Run, Workflow: run.Workflow, Node: node.Name, Phase: node.Phase,
				Service: node.Service, Op: node.Op,
			})
			if rec.Seq > 0 {
				spawns.AttachSession(rec.Seq, deadAnchor)
				writeT337Sidecar(t, rec)
			}
		}),
		ServiceSpawnRecords: func() []workflow.ServiceSpawnRecord { return spawns.State().Records },
		ServiceProbeInterval: 10 * time.Millisecond,
		OnServiceDeadProbe: func(run workflow.RunRecord, node workflow.NodeView, outcome workflow.ProbeOutcome, elapsed time.Duration) {
			bridge.ReportDeadSessionProbe(run.Run, node.Name, deadSessionProbePayload{
				Anchor: outcome.Anchor, PID: outcome.PID, Reason: outcome.Reason,
				Note: fmt.Sprintf("挂起 %s 探活判死", elapsed.Round(time.Millisecond)),
			})
		},
	})
	bridge.runs = runs
	runs.StartRun(workflow.TriggerRecord{
		Seq: 1, EventID: "e337-e2e", Type: "ReconcileTick", DedupKey: "e337-e2e",
		At: time.Now(), ReceivedAt: time.Now(), Route: "workflows/w337-e2e",
		Involved: "Repository/global/core_system_workservice#337",
		Exec:     workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/w337-e2e"},
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/w337-e2e"})
	runs.Advance()
	if spawned != 1 {
		t.Fatalf("应首次拉起 1 次，得 %d", spawned)
	}
	time.Sleep(25 * time.Millisecond) // 超过 10ms probeInterval
	runs.Advance()                    // 探活判死 → 落 SessionLog + 提前重试
	if runs.State().ServiceProbeRetried != 1 {
		t.Fatalf("应触发探活提前重试，得 %d", runs.State().ServiceProbeRetried)
	}
	o, err := repo.Get(context.Background(), "SessionLog", "global", sessionRawDocName(1, "developer-system"))
	if err != nil || o == nil {
		t.Fatalf("死会话探活应自动落 SessionLog: %v", err)
	}
	if !strings.Contains(string(o.Content), "[dead-session-probe]") || !strings.Contains(string(o.Content), "死前最后输出") {
		t.Fatalf("SessionLog 应含死探活词形与侧车正文: %.400s", string(o.Content))
	}
	if got := bridge.receiptStatsSnapshot().DeadProbesReported; got != 1 {
		t.Fatalf("receiptStats.DeadProbesReported 应 1，得 %d", got)
	}
}

type t337SpawnerFunc func(run workflow.RunRecord, node workflow.NodeView)

func (f t337SpawnerFunc) SpawnFromRun(run workflow.RunRecord, node workflow.NodeView) { f(run, node) }

// Test337ServiceSignalTargetRunWithoutWorkflowAnchorAndReceiptStats #337 回执链修补与监控位：
//  1. involved=Repository/<repo>#<N> 但带 TargetRun>0 时，ServiceSignal 不再静默丢弃而是正常续行；
//  2. 无锚无 TargetRun / 无匹配 run / 无在途 spawn 分别精确落入 receiptStats 监控计数。
func Test337ServiceSignalTargetRunWithoutWorkflowAnchorAndReceiptStats(t *testing.T) {
	spawns := workflow.NewServiceSpawnLog(nil)
	spec := workflow.SpecView{
		Phases: []string{"Idle", "Executing", "Reporting"},
		Transitions: []workflow.TransitionRow{
			{From: "Idle", On: workflow.EdgeAdvance, To: "Executing"},
			{From: "Executing", On: workflow.EdgeAdvance, To: "Reporting"},
		},
		Nodes: []workflow.NodeView{
			{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
			{Name: "report", Phase: "Reporting", Unit: "agent", Op: "archive-report"},
		},
	}
	runs := workflow.NewRunLog(&workflow.RunOptions{
		Specs: workflow.SpecFunc(func(string) workflow.SpecView { return spec }),
		ServiceSpawns: t337SpawnerFunc(func(run workflow.RunRecord, node workflow.NodeView) {
			rec := spawns.Dispatch(workflow.ServiceSpawnRecord{
				Run: run.Run, Workflow: run.Workflow, Node: node.Name, Phase: node.Phase,
				Service: node.Service, Op: node.Op,
			})
			if rec.Seq > 0 {
				spawns.AttachSession(rec.Seq, "pid:777")
			}
		}),
	})
	bridge := &serviceSpawnBridge{
		spawns: spawns,
		runs:   runs,
		logf:   func(string, ...any) {},
	}
	runs.StartRun(workflow.TriggerRecord{
		Seq: 1, EventID: "e337-sig", Type: "ReconcileTick", DedupKey: "e337-sig",
		At: time.Now(), ReceivedAt: time.Now(), Route: "workflows/w337-sig",
		Involved: "Task/global/t-337",
		Exec:     workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/w337-sig"},
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/w337-sig"})
	runs.Advance() // 挂起在 Executing

	// 1. 既无 Workflow 锚又无 TargetRun → droppedNoAnchor
	bridge.ServiceSignal(workflow.TriggerRecord{
		Type: workflow.SignalServiceDone, Involved: "Repository/global/core_system_workservice#337", TargetRun: 0,
	})
	// 2. 定向不存在的 run → droppedNoRun
	bridge.ServiceSignal(workflow.TriggerRecord{
		Type: workflow.SignalServiceDone, Involved: "Repository/global/core_system_workservice#337", TargetRun: 999,
	})
	// 3. involved=Repository 词形但带真实 TargetRun=1 → 成功匹配续行（修复此前静默 return 丢回执）
	bridge.ServiceSignal(workflow.TriggerRecord{
		Type: workflow.SignalServiceDone, Involved: "Repository/global/core_system_workservice#337", TargetRun: 1,
	})
	// 4. 重复信号（run 已续行非挂起态）→ droppedNoRun
	bridge.ServiceSignal(workflow.TriggerRecord{
		Type: workflow.SignalServiceDone, Involved: "Workflow/global/w337-sig", TargetRun: 1,
	})

	rs := runs.State().Runs
	if len(rs) != 1 || rs[0].Status != workflow.RunRunning {
		t.Fatalf("带 TargetRun 的 Repository 词形完成信号应续行 run，得 %+v", rs)
	}
	stats := bridge.receiptStatsSnapshot()
	if stats.Received != 4 || stats.Matched != 1 || stats.DroppedNoAnchor != 1 || stats.DroppedNoRun != 2 {
		t.Fatalf("receiptStats 计数不符: %+v", stats)
	}
}
