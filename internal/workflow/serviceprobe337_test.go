// serviceprobe337_test.go —— issue #337 service 挂起 pid 探活先行探针验收（对齐 w5svc
// #79 阈值闸测试词形）：
//  1. 挂起超 probeInterval（5m 缺省）∧ 在途投影带 pid:<n> 锚 ∧ pid 已死 → 提前 service-retry
//     （早于阈值闸——不等满 suspendTimeout）；重试额度耗尽 → 提前 service-timeout 终态；
//  2. 进程在场（signal 0 可达）= 零边——阈值闸与探针都不作用（活会话零翻转）；
//  3. 锚缺席（投影未回填）/ 非 pid 锚（session-*）/ 投影读面缺席 / 挂起未超 probeInterval
//     = 探针零作用（不冒充判定；阈值闸照旧兜底）；
//  4. 探活死词形随轨迹行 Evidence 落账（死因由可机读回查）；
//  5. probeInterval 可配（scheme runGovernance.service.probeInterval > opts > 缺省 5m）。
package workflow

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// scheme337Probe 带 runGovernance.service.probeInterval 声明的 scheme（取值优先级验证用）。
func scheme337Probe(interval time.Duration) *scheme.Scheme {
	src := "apiVersion: v1\nkind: Scheme\nmetadata: {name: t, version: \"1\"}\nspec:\n  version: \"1\"\n  kinds: [{kind: Scheme, storage: git}]\n  runtime:\n    runGovernance:\n      service: {probeInterval: " + interval.String() + "}\n"
	s, err := scheme.Load([]byte(src))
	if err != nil {
		panic(err) // 测试词形固定——装载失败即测试作者错误
	}
	return s
}

// svc337DeadPid 起一个真实子进程再杀掉——拿到确定已死的 pid（signal 0=ESRCH 可复现）。
func svc337DeadPid(t *testing.T) (pid int, anchor string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "probe337-*")
	if err != nil {
		t.Fatalf("临时文件构建失败: %v", err)
	}
	_ = f.Close()
	attr := &os.ProcAttr{Files: []*os.File{nil, nil, nil}}
	if len(os.Args) == 0 {
		t.Fatal("os.Args 空——测试进程词形异常")
	}
	p, err := os.StartProcess("/bin/sleep", []string{"sleep", "60"}, attr)
	if err != nil {
		t.Skipf("测试环境无法拉起子进程（跳过死 pid 判据）: %v", err)
	}
	pid = p.Pid
	_ = p.Kill()
	_, _ = p.Wait() // 回收——此后 signal 0 恒 ESRCH
	_ = os.Remove(f.Name())
	return pid, "pid:" + strconv.Itoa(pid)
}

// svc337LivePid 用测试进程自身 pid 当活体（signal 0 恒可达——活着）。
func svc337LivePid(t *testing.T) (pid int, anchor string) {
	t.Helper()
	pid = os.Getpid()
	return pid, "pid:" + strconv.Itoa(pid)
}

// svc337Recs spawn 投影读面假实现（run+node → 单条 spawned 投影带锚）。
func svc337Recs(run int64, node, anchor string) func() []ServiceSpawnRecord {
	return func() []ServiceSpawnRecord {
		return []ServiceSpawnRecord{{Seq: 1, Run: run, Node: node, Status: SpawnSpawned, Session: anchor}}
	}
}

// Test337DeadPidProbeEarlyRetry 主链路：挂起 6m（<阈值 20m）∧ pid 已死 → 探针先行收口
// service-retry（不等满阈值）；再死 → 提前 service-timeout 终态（Evidence 带死因由）。
func Test337DeadPidProbeEarlyRetry(t *testing.T) {
	_, deadAnchor := svc337DeadPid(t)
	spawner := &fakeSpawner{}
	records := map[string]func() []ServiceSpawnRecord{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner})
	runs.StartRun(w5svcRec("t337-dead"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance() // Executing service 落点挂起+首拉
	if len(spawner.seen) != 1 {
		t.Fatalf("首次拉起应 1 次，得 %d", len(spawner.seen))
	}
	runN := runAt(runs, 0).Run
	records["k"] = svc337Recs(runN, "developer-system", deadAnchor)
	runs.opts.ServiceSpawnRecords = records["k"]

	// 挂起 6m（≥probeInterval 5m，<阈值 20m）→ 探针判死提前重试（阈值闸不触发）。
	w5svcAgeAnchor(t, runs, 0, 6*time.Minute)
	runs.Advance()
	last := runAt(runs, 0)
	if last.Status != RunSuspended || last.SuspendWhy != SuspendService {
		t.Fatalf("死会话提前重试应保持挂起，得 %s/%s", last.Status, last.SuspendWhy)
	}
	h, ok := w5svcHistRow(last, EdgeServiceRetry)
	if !ok {
		t.Fatal("死会话应落 service-retry 行（探针先行）")
	}
	if !strings.Contains(h.Note, "探活") || !strings.Contains(h.Note, "#337") {
		t.Fatalf("重试行 Note 应带探活词形，得 %q", h.Note)
	}
	if !strings.Contains(h.Evidence, "已死") {
		t.Fatalf("重试行 Evidence 应带死因由，得 %q", h.Evidence)
	}
	if got := runs.State().ServiceProbeRetried; got != 1 {
		t.Fatalf("ServiceProbeRetried 应 1，得 %d", got)
	}
	if got := runs.State().ServiceTimedOut; got != 0 {
		t.Fatalf("未到阈值不应计超时终态，得 %d", got)
	}

	// 新投影仍带死 pid → 重试额度已耗尽 → 提前 service-timeout 失败终态。
	records["k"] = svc337Recs(runN, "developer-system", deadAnchor)
	runs.opts.ServiceSpawnRecords = records["k"]
	w5svcAgeAnchor(t, runs, 0, 6*time.Minute)
	runs.Advance()
	last = runAt(runs, 0)
	if last.Status != RunFailed || last.SuspendWhy != "" {
		t.Fatalf("死会话重试后仍死应提前失败终态，得 %s/%s", last.Status, last.SuspendWhy)
	}
	th, ok := w5svcHistRow(last, EdgeServiceTimeout)
	if !ok || !strings.Contains(th.Note, "探活") || !strings.Contains(th.Evidence, "已死") {
		t.Fatalf("终态应带探活死词形，得 %+v", th)
	}
	if got := runs.State().ServiceTimedOut; got != 1 {
		t.Fatalf("ServiceTimedOut 应 1，得 %d", got)
	}
	if len(spawner.seen) != 2 {
		t.Fatalf("终态不应再派发（共 2），得 %d", len(spawner.seen))
	}
}

// Test337LivePidProbeNoOp 进程在场=探针零边（活会话零翻转——阈值闸未到也不动作）。
func Test337LivePidProbeNoOp(t *testing.T) {
	_, liveAnchor := svc337LivePid(t)
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner,
		ServiceSpawnRecords: func() []ServiceSpawnRecord {
			return []ServiceSpawnRecord{{Run: 1, Node: "developer-system", Status: SpawnSpawned, Session: liveAnchor}}
		}})
	runs.StartRun(w5svcRec("t337-live"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance()
	runN := runAt(runs, 0).Run
	// 挂起远超 probeInterval（10m）但 < 阈值——活 pid → 探针零边零计数。
	w5svcAgeAnchor(t, runs, 0, 10*time.Minute)
	runs.Advance()
	last := runAt(runs, 0)
	if _, ok := w5svcHistRow(last, EdgeServiceRetry); ok {
		t.Fatal("活 pid 不应提前重试")
	}
	if last.Status != RunSuspended || last.SuspendWhy != SuspendService {
		t.Fatalf("活会话应保持挂起，得 %s/%s", last.Status, last.SuspendWhy)
	}
	if runs.State().ServiceProbeRetried != 0 || runs.State().ServiceTimedOut != 0 {
		t.Fatalf("活会话探针应零计数: probe=%d timeout=%d", runs.State().ServiceProbeRetried, runs.State().ServiceTimedOut)
	}
	_ = runN
}

// Test337ProbeAbsentAnchorsNoOp 锚缺席/非 pid 锚/读面缺席/未超 probeInterval=探针零作用
// （阈值闸照旧兜底——探针不冒充判定不误杀）。
func Test337ProbeAbsentAnchorsNoOp(t *testing.T) {
	cases := []struct {
		name    string
		records func() []ServiceSpawnRecord
	}{
		{"锚缺席", func() []ServiceSpawnRecord {
			return []ServiceSpawnRecord{{Run: 1, Node: "developer-system", Status: SpawnSpawned}}
		}},
		{"非pid锚", func() []ServiceSpawnRecord {
			return []ServiceSpawnRecord{{Run: 1, Node: "developer-system", Status: SpawnSpawned, Session: "session-abc123"}}
		}},
		{"无spawned投影", func() []ServiceSpawnRecord {
			return []ServiceSpawnRecord{{Run: 1, Node: "developer-system", Status: SpawnStale, Session: "pid:999999"}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spawner := &fakeSpawner{}
			runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner,
				ServiceSpawnRecords: tc.records})
			runs.StartRun(w5svcRec("t337-"+tc.name), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
			runs.Advance()
			w5svcAgeAnchor(t, runs, 0, 10*time.Minute) // >probeInterval 5m，<阈值
			runs.Advance()
			last := runAt(runs, 0)
			if _, ok := w5svcHistRow(last, EdgeServiceRetry); ok {
				t.Fatalf("%s：探针不应作用（阈值闸未到）", tc.name)
			}
			if last.Status != RunSuspended {
				t.Fatalf("%s：应保持挂起，得 %s", tc.name, last.Status)
			}
		})
	}
	// 读面缺席（nil）=探针零作用。
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner})
	runs.StartRun(w5svcRec("t337-nil"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance()
	w5svcAgeAnchor(t, runs, 0, 10*time.Minute)
	runs.Advance()
	if _, ok := w5svcHistRow(runAt(runs, 0), EdgeServiceRetry); ok {
		t.Fatal("读面缺席：探针不应作用")
	}
	// 挂起未超 probeInterval（1m）∧ 死 pid=零作用（先行间隔未到——不抢跑）。
	_, deadAnchor := svc337DeadPid(t)
	spawner2 := &fakeSpawner{}
	runs2 := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner2,
		ServiceSpawnRecords: svc337Recs(1, "developer-system", deadAnchor)})
	runs2.StartRun(w5svcRec("t337-early"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs2.Advance()
	w5svcAgeAnchor(t, runs2, 0, time.Minute)
	runs2.Advance()
	if _, ok := w5svcHistRow(runAt(runs2, 0), EdgeServiceRetry); ok {
		t.Fatal("未超 probeInterval：探针不应抢跑")
	}
}

// Test337ProbeIntervalConfigurable probeInterval 取值优先级：opts 显式 > scheme 声明 > 缺省 5m。
func Test337ProbeIntervalConfigurable(t *testing.T) {
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }),
		ServiceSuspendTimeout: -time.Minute, ServiceProbeInterval: 90 * time.Second})
	if got := runs.serviceProbeInterval(); got != 90*time.Second {
		t.Fatalf("opts 显式 90s 应生效，得 %s", got)
	}
	// 零值 → scheme 声明（2m）。
	runs2 := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), Scheme: scheme337Probe(2 * time.Minute)})
	if got := runs2.serviceProbeInterval(); got != 2*time.Minute {
		t.Fatalf("scheme 声明 2m 应生效，得 %s", got)
	}
	// 两处皆缺席 → 缺省 5m（#337 验收：5m 级先行）。
	runs3 := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec })})
	if got := runs3.serviceProbeInterval(); got != 5*time.Minute {
		t.Fatalf("缺省应 5m，得 %s", got)
	}
	if serviceProbeDefaultInterval != 5*time.Minute {
		t.Fatalf("serviceProbeDefaultInterval 应 5m，得 %s", serviceProbeDefaultInterval)
	}
}

// Test337ProbeIntervalDeclaredScheme 词形声明 probeInterval=dead pid 在 90s 即被收口
// （<阈值；声明面热读生效）。
func Test337ProbeIntervalDeclaredScheme(t *testing.T) {
	_, deadAnchor := svc337DeadPid(t)
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner,
		ServiceSpawnRecords: svc337Recs(1, "developer-system", deadAnchor), ServiceProbeInterval: 90 * time.Second})
	runs.StartRun(w5svcRec("t337-90s"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance()
	w5svcAgeAnchor(t, runs, 0, 100*time.Second) // ≥90s 声明先行间隔，远小于阈值
	runs.Advance()
	if _, ok := w5svcHistRow(runAt(runs, 0), EdgeServiceRetry); !ok {
		t.Fatal("声明 90s 先行间隔下 100s 龄死会话应提前重试")
	}
}

// orderingRetiringSpawner 记录 OnServiceDeadProbe / RetireStaleServiceSpawn / SpawnFromRun 严格时序。
type orderingRetiringSpawner struct {
	events *[]string
}

func (s *orderingRetiringSpawner) SpawnFromRun(run RunRecord, node NodeView) {
	*s.events = append(*s.events, "spawn:"+node.Name)
}

func (s *orderingRetiringSpawner) RetireStaleServiceSpawn(run int64, node string) bool {
	*s.events = append(*s.events, "retire:"+node)
	return true
}

// Test337OnServiceDeadProbeOrderingAndFinalRetire #337 验收：
//  1. 探活判死重试：OnServiceDeadProbe 严格先于 RetireStaleServiceSpawn 与 SpawnFromRun（防新会话覆写死会话日志）；
//  2. 重试额度尽直接终态：OnServiceDeadProbe 先落稿、随后 RetireStaleServiceSpawn 收口旧投影，ServiceProbeTimedOut=1；
//  3. 回调 panic 隔离不崩引擎主环。
func Test337OnServiceDeadProbeOrderingAndFinalRetire(t *testing.T) {
	deadPID, deadAnchor := svc337DeadPid(t)
	var order []string
	var gotOutcomes []ProbeOutcome
	spawner := &orderingRetiringSpawner{events: &order}
	runs := NewRunLog(&RunOptions{
		Specs:               SpecFunc(func(string) SpecView { return w5svcDevSpec }),
		ServiceSpawns:       spawner,
		ServiceSpawnRecords: svc337Recs(1, "developer-system", deadAnchor),
		OnServiceDeadProbe: func(run RunRecord, node NodeView, outcome ProbeOutcome, elapsed time.Duration) {
			order = append(order, "dead-probe:"+node.Name)
			gotOutcomes = append(gotOutcomes, outcome)
			if elapsed < 5*time.Minute {
				t.Errorf("elapsed 应 ≥5m，得 %s", elapsed)
			}
		},
	})
	runs.StartRun(w5svcRec("t337-order"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance() // 首次落点 spawn
	order = nil    // 清首次 spawn，聚焦重试与终态拍序

	w5svcAgeAnchor(t, runs, 0, 6*time.Minute)
	runs.Advance() // 死 pid 提前重试
	wantRetry := "dead-probe:developer-system,retire:developer-system,spawn:developer-system"
	if got := strings.Join(order, ","); got != wantRetry {
		t.Fatalf("重试拍序错误（死会话落稿必须先于 retire/spawn）：got=%q want=%q", got, wantRetry)
	}
	if len(gotOutcomes) != 1 || !gotOutcomes[0].Dead || gotOutcomes[0].PID != deadPID || gotOutcomes[0].Anchor != deadAnchor {
		t.Fatalf("回调 ProbeOutcome 应携带真实锚与 pid: %+v", gotOutcomes)
	}
	if runs.State().ServiceProbeRetried != 1 || runs.State().ServiceProbeTimedOut != 0 {
		t.Fatalf("重试后计数错误: probeRetried=%d probeTimedOut=%d", runs.State().ServiceProbeRetried, runs.State().ServiceProbeTimedOut)
	}

	// 重试后仍死：终态拍序=先 dead-probe 落稿、后 retire 收口旧投影（不再 spawn）；ServiceProbeTimedOut 累加。
	order = nil
	w5svcAgeAnchor(t, runs, 0, 6*time.Minute)
	runs.Advance()
	wantFinal := "dead-probe:developer-system,retire:developer-system"
	if got := strings.Join(order, ","); got != wantFinal {
		t.Fatalf("终态拍序错误（落稿后应 retire 旧投影且不 spawn）：got=%q want=%q", got, wantFinal)
	}
	if runs.State().ServiceProbeTimedOut != 1 || runs.State().ServiceTimedOut != 1 {
		t.Fatalf("死会话终态计数应双账一致: probeTimedOut=%d timedOut=%d", runs.State().ServiceProbeTimedOut, runs.State().ServiceTimedOut)
	}

	// panic 隔离：OnServiceDeadProbe panic 不崩 Advance，收口与重试照常完成。
	spawner2 := &orderingRetiringSpawner{events: &order}
	runs2 := NewRunLog(&RunOptions{
		Specs:               SpecFunc(func(string) SpecView { return w5svcDevSpec }),
		ServiceSpawns:       spawner2,
		ServiceSpawnRecords: svc337Recs(1, "developer-system", deadAnchor),
		OnServiceDeadProbe: func(RunRecord, NodeView, ProbeOutcome, time.Duration) {
			panic("simulated companion hook panic")
		},
	})
	runs2.StartRun(w5svcRec("t337-panic"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs2.Advance()
	w5svcAgeAnchor(t, runs2, 0, 6*time.Minute)
	runs2.Advance()
	if runs2.State().ServiceProbeRetried != 1 {
		t.Fatalf("伴随回调 panic 不应阻断重试收口: probeRetried=%d", runs2.State().ServiceProbeRetried)
	}
}

// Test337ThresholdTimeoutRecordsAliveVsAbsentDiagnosis #337 验收 1（死进程 vs 丢回执分账）：
// 进程在场（alive pid）等满阈值收口时，ServiceProbeTimedOut=0、ServiceTimedOut=1，
// 且轨迹 Evidence 明确带 threshold-timeout + 进程在场词形（辅助直判「活着但丢回执」）。
func Test337ThresholdTimeoutRecordsAliveVsAbsentDiagnosis(t *testing.T) {
	aliveAnchor := "pid:" + strconv.Itoa(os.Getpid())
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{
		Specs:                 SpecFunc(func(string) SpecView { return w5svcDevSpec }),
		ServiceSpawns:         spawner,
		ServiceSuspendTimeout: 10 * time.Minute,
		ServiceSpawnRecords:   svc337Recs(1, "developer-system", aliveAnchor),
	})
	runs.StartRun(w5svcRec("t337-alive-to"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance()

	// 超阈值 11m，但 pid 仍在场 → 走阈值闸重试，Evidence 记录「在场」定因词形。
	w5svcAgeAnchor(t, runs, 0, 11*time.Minute)
	runs.Advance()
	if h, ok := w5svcHistRow(runAt(runs, 0), EdgeServiceRetry); !ok || !strings.Contains(h.Evidence, "threshold-timeout:") || !strings.Contains(h.Evidence, "在场") {
		t.Fatalf("活会话阈值重试 Evidence 应带在场诊断: %+v", h)
	}
	// 再超阈值 11m → 走阈值闸终态：ServiceTimedOut=1、ServiceProbeTimedOut=0（与死进程终态分账）。
	w5svcAgeAnchor(t, runs, 0, 11*time.Minute)
	runs.Advance()
	if h, ok := w5svcHistRow(runAt(runs, 0), EdgeServiceTimeout); !ok || !strings.Contains(h.Evidence, "threshold-timeout:") || !strings.Contains(h.Evidence, "在场") {
		t.Fatalf("活会话阈值终态 Evidence 应带在场诊断: %+v", h)
	}
	st := runs.State()
	if st.ServiceTimedOut != 1 || st.ServiceProbeTimedOut != 0 || st.ServiceProbeRetried != 0 {
		t.Fatalf("活会话阈值收口不应计入 probe 计数: timedOut=%d probeTimedOut=%d probeRetried=%d",
			st.ServiceTimedOut, st.ServiceProbeTimedOut, st.ServiceProbeRetried)
	}
}
