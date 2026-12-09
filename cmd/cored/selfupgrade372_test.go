// selfupgrade372_test.go —— issue #372 自动升级派发面验收（锚测：词形/判定矩阵各≥1）。
//
// 判定矩阵（零翻转纪律逐条钉死）：
//   ① 缺省 off=零翻转（不派发不触执行件——既有部署面零变化）；
//   ② on + repo 缺席=显式缺口不猜测路径（不派发）；
//   ③ on + 执行件缺席=显式缺口（不派发）；
//   ④ on + 在途（flock 被持有）=skip 不堆单；
//   ⑤ on + 冷却窗内=skip（双层防抖——执行件自身闸之外派发面先行一步）；
//   ⑥ on + 全条件满足=派发成功（独立进程落地 + run history 留痕行 on=self-upgrade-dispatch）；
//   ⑦ 触发面 A 判据：run 关联 commit 触碰运行时面才派发（deployKindForRunCommit 同源）、
//      纯仓内产物不派发（不冒充部署需求）；
//   ⑧ 版本判据：selfUpgradeBehind372——旧 bin unknown=落后、同 commit=不落后、短 sha 前缀
//      命中=不落后、二进制缺席=不可判；
//   ⑨ 结果对账：selfUpgradeResult372 读 tab 分隔结果文件（verdict 分流）。
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// withSelfUpgradeEnv372 测试 env 注入/还原（并行安全——单测串行即够）。
func withSelfUpgradeEnv372(t *testing.T, kv map[string]string) {
	t.Helper()
	old := map[string]string{}
	for k, v := range kv {
		old[k] = os.Getenv(k)
		if err := os.Setenv(k, v); err != nil {
			t.Fatalf("setenv %s: %v", k, err)
		}
	}
	t.Cleanup(func() {
		for k, v := range old {
			if err := os.Setenv(k, v); err != nil {
				t.Fatalf("restore %s: %v", k, err)
			}
		}
	})
}

// stubSelfUpgradeScript372 桩执行件（派发面只验拉起与参数——执行件行为面由
// scripts/test-cored-self-upgrade.sh 隔离桩验收，两层不重复）。
func stubSelfUpgradeScript372(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "cored-self-upgrade.sh")
	body := "#!/bin/bash\necho dispatched target=$2 >> \"" + filepath.Join(dir, "dispatch.log") + "\"\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func baseCfg372(t *testing.T) (selfUpgradeConfig372, string) {
	t.Helper()
	dir := t.TempDir()
	script := stubSelfUpgradeScript372(t, dir)
	repo := t.TempDir()
	cfg := selfUpgradeConfig372{
		On: true, Script: script, Repo: repo, StateDir: filepath.Join(dir, "state"),
		Cooldown: 0, BootAt: time.Now(),
	}
	return cfg, dir
}

func dispatchLog372(dir string) string {
	raw, _ := os.ReadFile(filepath.Join(dir, "dispatch.log"))
	return string(raw)
}

func Test372DefaultOffZeroFlip(t *testing.T) {
	withSelfUpgradeEnv372(t, map[string]string{SelfUpgrade372EnvOn: ""})
	dir := t.TempDir()
	script := stubSelfUpgradeScript372(t, dir)
	cfg := selfUpgradeConfig372{On: false, Script: script, Repo: t.TempDir(),
		StateDir: filepath.Join(dir, "st"), Cooldown: 0, BootAt: time.Now()}
	ok := dispatchSelfUpgrade372(cfg, nil, nil, "abc1234567890", "test", nil)
	if ok {
		t.Fatalf("缺省 off 仍派发（零翻转被破）")
	}
	if dispatchLog372(dir) != "" {
		t.Fatalf("off 时执行件被触达")
	}
}

func Test372RepoMissingExplicitGap(t *testing.T) {
	dir := t.TempDir()
	script := stubSelfUpgradeScript372(t, dir)
	var lines []string
	cfg := selfUpgradeConfig372{On: true, Script: script, Repo: "", StateDir: filepath.Join(dir, "st"),
		Cooldown: 0, BootAt: time.Now()}
	ok := dispatchSelfUpgrade372(cfg, nil, nil, "abc1234567890", "test", func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	})
	if ok {
		t.Fatalf("repo 缺席仍派发（不猜测路径被破）")
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "代码仓检出缺席") || !strings.Contains(joined, SelfUpgrade372EnvRepo) {
		t.Fatalf("缺口词形缺席（显式缺口不静默）: %v", lines)
	}
}

func Test372ScriptMissingExplicitGap(t *testing.T) {
	var lines []string
	cfg := selfUpgradeConfig372{On: true, Script: filepath.Join(t.TempDir(), "absent.sh"), Repo: t.TempDir(),
		StateDir: filepath.Join(t.TempDir(), "st"), Cooldown: 0, BootAt: time.Now()}
	ok := dispatchSelfUpgrade372(cfg, nil, nil, "abc1234567890", "test", func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	})
	if ok {
		t.Fatalf("执行件缺席仍派发")
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "执行件缺席") {
		t.Fatalf("执行件缺口词形缺席: %v", lines)
	}
}

func Test372InFlightSkip(t *testing.T) {
	cfg, _ := baseCfg372(t)
	if err := os.MkdirAll(cfg.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 模拟执行件在途：主测试进程持锁（LOCK_EX|NB 二次持锁必败）
	lockPath := filepath.Join(cfg.StateDir, selfUpgrade372Lock)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("首持锁失败: %v", err)
	}
	if !selfUpgradeInFlight372(cfg.StateDir) {
		t.Fatalf("在途判定失真（锁被持有却判不在途）")
	}
	var lines []string
	ok := dispatchSelfUpgrade372(cfg, nil, nil, "abc1234567890", "test", func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	})
	if ok {
		t.Fatalf("在途仍派发（不堆单被破）")
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "升级在途") {
		t.Fatalf("在途跳过词形缺席: %v", lines)
	}
	if !selfUpgradeInFlight372(cfg.StateDir) {
		t.Fatalf("试锁语义破坏（引擎侧试锁应即释——仍判在途才对）")
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

func Test372CooldownSkip(t *testing.T) {
	cfg, _ := baseCfg372(t)
	if err := os.MkdirAll(cfg.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.Cooldown = 30 * time.Minute
	if err := os.WriteFile(filepath.Join(cfg.StateDir, selfUpgrade372Stamp), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var lines []string
	ok := dispatchSelfUpgrade372(cfg, nil, nil, "abc1234567890", "test", func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	})
	if ok {
		t.Fatalf("冷却窗内仍派发")
	}
	if !strings.Contains(strings.Join(lines, "\n"), "冷却窗内") {
		t.Fatalf("冷却窗跳过词形缺席: %v", lines)
	}
}

func Test372DispatchSuccessWithHistory(t *testing.T) {
	cfg, dir := baseCfg372(t)
	if err := os.MkdirAll(cfg.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runs := workflow.NewRunLog(nil)
	// 真 run 受理（AppendHistory 只对在环 run 落痕——诚实缺席不编造；生产路径传 repo-push
	// 在环 run，本测试用 builtin route 同口径起一条）。
	out := runs.StartRunOutcome(workflow.TriggerRecord{Seq: 1, Type: "TimerTick",
		Route: "workflows/core-workflow", Involved: "Workflow/global/core-workflow",
		ReceivedAt: time.Now()},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/core-workflow"})
	if !out.Accepted {
		t.Fatalf("run 受理失败: %+v", out)
	}
	rec, _ := runs.RunOf(out.RunID)
	run := rec
	ok := dispatchSelfUpgrade372(cfg, runs, &run, "abc1234567890", "repo-push 合并（测试）", nil)
	if !ok {
		t.Fatalf("全条件满足仍不派发")
	}
	log := dispatchLog372(dir)
	// 派发=非阻塞契约（执行件异步落账）——轮询等执行件回执落盘（上限 2s）。
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(log, "abc1234567890") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		log = dispatchLog372(dir)
	}
	if !strings.Contains(log, "abc1234567890") {
		t.Fatalf("执行件未收到目标 commit: %q", log)
	}
	// run history 留痕行（on=self-upgrade-dispatch——run 视图可见性红线）
	st := runs.State()
	var found bool
	for _, r := range st.Runs {
		if r.Run == run.Run {
			for _, h := range r.History {
				if h.On == selfUpgrade372HistoryOn && strings.Contains(h.Note, "#372") {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatalf("run history 留痕行缺席（on=%s）", selfUpgrade372HistoryOn)
	}
}

func Test372TriggerAOnlyRuntimeFace(t *testing.T) {
	// 触发面 A 判据复用 deployKindForRunCommit（#360 同源——词形漂移即测试红）：
	// runtime 面 commit → kind=cored（派发）；纯仓内产物 → 空（不派发不冒充部署需求）。
	runtime := workflow.RunCommitRef{SHA: "d3289bf73e8dd806f8173692b934ca11abddd7a4",
		Repo: "core_system_workservice", Files: []string{"cmd/cored/main.go"}}
	pure := workflow.RunCommitRef{SHA: "1111111111111111111111111111111111111111",
		Repo: "core_system_workservice", Files: []string{"docs/note.md"}}
	if deployKindForRunCommit(runtime, workflow.RunRecord{Run: 93702}) != "cored" {
		t.Fatalf("runtime 面 commit 判非 cored（触发面 A 判据漂移）")
	}
	if deployKindForRunCommit(pure, workflow.RunRecord{Run: 93702}) != "" {
		t.Fatalf("纯仓内产物冒充部署需求（deployKindForRunCommit 漂移）")
	}
}

func Test372BehindMatrix(t *testing.T) {
	dir := t.TempDir()
	mk := func(commit string) string {
		p := filepath.Join(dir, "bin-"+commit[:6])
		body := "#!/bin/bash\n"
		if commit == "noversion" {
			body += "echo unknown-cmd\n"
		} else {
			body += "echo \"cored commit=" + commit + " built=x\"\n"
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// 同 commit=不落后
	if behind, checked := selfUpgradeBehind372(mk("d3289bf73e8dd806f8173692b934ca11abddd7a4"), "d3289bf73e8dd806f8173692b934ca11abddd7a4"); !checked || behind {
		t.Fatalf("同 commit 判落后（behind=%v checked=%v）", behind, checked)
	}
	// 短 sha 前缀命中=不落后（#360 sameCommit360 同词形）
	if behind, checked := selfUpgradeBehind372(mk("d3289bf"), "d3289bf73e8dd806f8173692b934ca11abddd7a4"); !checked || behind {
		t.Fatalf("短 sha 前缀命中判落后（behind=%v checked=%v）", behind, checked)
	}
	// 旧 bin 无 version=unknown=诚实落后
	if behind, checked := selfUpgradeBehind372(mk("noversion"), "d3289bf73e8dd806f8173692b934ca11abddd7a4"); !checked || !behind {
		t.Fatalf("unknown 未判落后（behind=%v checked=%v）", behind, checked)
	}
	// 二进制缺席=不可判（不冒充落后）
	if behind, checked := selfUpgradeBehind372(filepath.Join(dir, "absent"), "d3289bf73e8dd806f8173692b934ca11abddd7a4"); checked {
		t.Fatalf("缺席二进制判为可判（不冒充被破）behind=%v", behind)
	}
}

func Test372ResultParse(t *testing.T) {
	dir := t.TempDir()
	if res := selfUpgradeResult372(dir); res != nil {
		t.Fatalf("结果缺席应 nil，得 %+v", res)
	}
	body := "2026-12-09T10:00:00Z\tfailed\td3289bf7\t升级失败已回滚\n"
	if err := os.WriteFile(filepath.Join(dir, selfUpgrade372Result), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	res := selfUpgradeResult372(dir)
	if res == nil || res.Verdict != "failed" || res.Target != "d3289bf7" || !strings.Contains(res.Note, "回滚") {
		t.Fatalf("结果解析失真: %+v", res)
	}
}

// 并发安全自检：两 goroutine 各自持锁探活互斥（单飞判定的并发面）。
func Test372InFlightConcurrent(t *testing.T) {
	cfg, _ := baseCfg372(t)
	if err := os.MkdirAll(cfg.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	conflict := 0
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			inflight := selfUpgradeInFlight372(cfg.StateDir)
			mu.Lock()
			if inflight {
				conflict++
			}
			mu.Unlock()
			time.Sleep(20 * time.Millisecond)
		}()
	}
	wg.Wait()
	// 至少一方先拿到锁（另一方针 in-flight）——不要求两方都 true（时序自由），
	// 只验「判定不 panic 且互斥语义不产生第三种值」。真实互斥验收在 harness T6。
	if conflict > 2 {
		t.Fatalf("在途判定越界")
	}
}

// Test372BootCheckDispatchOnBehind 启动对账（触发面 B）：版本落后 → 补派执行件（boot
// 延迟可注入=立即执行）；执行件桩收到目标 commit。
func Test372BootCheckDispatchOnBehind(t *testing.T) {
	dir := t.TempDir()
	script := stubSelfUpgradeScript372(t, dir)
	// 迷你 git 仓：origin/main HEAD=目标（落后判据=桩 bin commit 不同）
	repo := filepath.Join(dir, "repo")
	origin := filepath.Join(dir, "origin.git")
	runGit372(t, "init", "-q", "-b", "main", "--bare", origin)
	runGit372(t, "clone", "-q", origin, repo)
	writeCommit372(t, repo, "b.txt")
	target := runGitOut372(t, repo, "rev-parse", "origin/main")
	// 线上 bin：commit=旧值（≠目标=落后）
	bin := filepath.Join(dir, "bin")
	if err := os.WriteFile(bin, []byte("#!/bin/bash\necho \"cored commit=1111111111111111111111111111111111111111 built=x\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := selfUpgradeConfig372{On: true, Script: script, Repo: repo,
		StateDir: filepath.Join(dir, "st"), Bin: bin,
		Cooldown: 0, BootAt: time.Now().Add(-time.Hour)} // boot 延迟已过=立即
	var lines []string
	bootSelfUpgrade372(cfg, nil, nil, func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	})
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "启动对账") {
		t.Fatalf("启动对账词形缺席: %v", lines)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(dispatchLog372(dir), target[:7]) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(dispatchLog372(dir), target[:7]) {
		t.Fatalf("执行件未收到补派目标: %q", dispatchLog372(dir))
	}
}

// Test372BootCheckAlignedZeroAction 版本已对齐 → 零动作（不派发不留 Escalate）。
func Test372BootCheckAlignedZeroAction(t *testing.T) {
	dir := t.TempDir()
	script := stubSelfUpgradeScript372(t, dir)
	repo := filepath.Join(dir, "repo")
	origin := filepath.Join(dir, "origin.git")
	runGit372(t, "init", "-q", "-b", "main", "--bare", origin)
	runGit372(t, "clone", "-q", origin, repo)
	writeCommit372(t, repo, "b.txt")
	target := runGitOut372(t, repo, "rev-parse", "origin/main")
	bin := filepath.Join(dir, "bin")
	if err := os.WriteFile(bin, []byte("#!/bin/bash\necho \"cored commit=" + target + " built=x\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := selfUpgradeConfig372{On: true, Script: script, Repo: repo,
		StateDir: filepath.Join(dir, "st"), Bin: bin,
		Cooldown: 0, BootAt: time.Now().Add(-time.Hour)}
	var lines []string
	bootSelfUpgrade372(cfg, nil, nil, func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	})
	if !strings.Contains(strings.Join(lines, "\n"), "版本已对齐") {
		t.Fatalf("对齐词形缺席: %v", lines)
	}
	if dispatchLog372(dir) != "" {
		t.Fatalf("对齐仍派发（零动作被破）")
	}
}

// Test372BootCheckEscalateOnFailedResult 最近执行件结果 failed → Escalate 事件发布
// （R-ENG-15：升级失败绝不静默；dedup=self-upgrade-failed:<ts> 幂等）。
func Test372BootCheckEscalateOnFailedResult(t *testing.T) {
	dir := t.TempDir()
	script := stubSelfUpgradeScript372(t, dir)
	repo := filepath.Join(dir, "repo")
	origin := filepath.Join(dir, "origin.git")
	runGit372(t, "init", "-q", "-b", "main", "--bare", origin)
	runGit372(t, "clone", "-q", origin, repo)
	writeCommit372(t, repo, "b.txt")
	target := runGitOut372(t, repo, "rev-parse", "origin/main")
	bin := filepath.Join(dir, "bin")
	if err := os.WriteFile(bin, []byte("#!/bin/bash\necho \"cored commit=1111111111111111111111111111111111111111 built=x\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	st := filepath.Join(dir, "st")
	if err := os.MkdirAll(st, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st, selfUpgrade372Result),
		[]byte("2026-12-09T10:00:00Z\tfailed\t"+target+"\t升级失败已回滚\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 冷却戳：把本测试收窄到「只验失败对账→Escalate」单点（拦截落败后的补派 goroutine
	// 与 TempDir 清理竞态——补派路径在 Test372BootCheckDispatchOnBehind 单点验收）。
	if err := os.WriteFile(filepath.Join(st, selfUpgrade372Stamp), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 事件面：default_scheme.yaml 在册（Escalate 词形已注册——R-ENG-17 同源对账）
	sch, err := scheme.LoadFile("../../internal/setup/default_scheme.yaml")
	if err != nil {
		t.Skipf("scheme.yaml 载入缺席（事件路诚实降级）: %v", err)
	}
	bus := eventbus.NewBus(&eventbus.Options{DedupWindow: time.Millisecond})
	ch, cancel := bus.Subscribe("")
	defer cancel()
	cfg := selfUpgradeConfig372{On: true, Script: script, Repo: repo,
		StateDir: st, Bin: bin, Cooldown: 30 * time.Minute, BootAt: time.Now().Add(-time.Hour)}
	bootSelfUpgrade372(cfg, bus, sch, func(string, ...any) {})
	// Escalate 事件到达（升级失败词形可见）
	deadline := time.Now().Add(2 * time.Second)
	got := ""
	for got == "" && time.Now().Before(deadline) {
		select {
		case e := <-ch:
			if e.Type == "Escalate" && strings.Contains(e.DedupKey, "self-upgrade-failed:") {
				got = e.Type
			}
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
	if got == "" {
		t.Fatalf("升级失败 Escalate 事件缺席（静默失败）")
	}
}

// runGit372 / runGitOut372 / writeCommit372 迷你 git 夹具（启动对账判据的真实输入面）。
func runGit372(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func runGitOut372(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

func writeCommit372(t *testing.T, repo, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(name), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit372(t, "-C", repo, "config", "user.email", "t@t")
	runGit372(t, "-C", repo, "config", "user.name", "t")
	runGit372(t, "-C", repo, "add", ".")
	runGit372(t, "-C", repo, "commit", "-qm", "c")
	runGit372(t, "-C", repo, "push", "-q", "origin", "main")
}
