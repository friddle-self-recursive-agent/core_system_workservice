// service_bridge_341_test.go —— issue #341 断点锚（end-to-end）：嵌套 dev-flow 子 run 的
// developer-system 会话回执 done + 本地 worktree 分支 commit 在册后，①commit 必须上卷
// fanout 子 run/批次父 run（chainsWithCommits/ judge briefing 的链锚读面）；②续行正常
// （不误标 zero-commit-gap）。对照组：零 commit 回执 → 祖先链保持零 commit（缺口不上卷
// 不冒充）。push 失败诚实词形已有 #222/[delivery-gap] 锚（repopush_batch_test.go/
// delivery_test.go），此处不重复。
package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// newIssueBranchRepo341 造一个带 agent/issue-331 分支（含真实 commit）的临时检出，
// 充 CORE_SYSTEM_DEV_ROOT/<repo>（service 桥 collectBranchCommits 同款锚）。
func newIssueBranchRepo341(t *testing.T, repo string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git 不可用")
	}
	devRoot := t.TempDir()
	dir := filepath.Join(devRoot, repo)
	if err := mkDirAll341(dir); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.email", "t@example.com")
	run("config", "user.name", "t")
	if err := writeFile341(dir, "README.md", "# base\n"); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "base")
	run("checkout", "-qb", "agent/issue-331")
	if err := writeFile341(dir, "fix.txt", "fix #331\n"); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "fix(workflow): done 链 push 收口——Fixes #341")
	t.Setenv("CORE_SYSTEM_DEV_ROOT", devRoot)
	return dir
}

func mkDirAll341(dir string) error { return os.MkdirAll(dir, 0o755) }
func writeFile341(dir, name, body string) error {
	return os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
}

// seedRollupRuns341 种批次父 A → fanout 子 B(331) → dev-flow 嵌套子 C（service 挂起态）。
func seedRollupRuns341(t *testing.T) *workflow.RunLog {
	t.Helper()
	store, err := runtimestore.Open("memory", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	phases, _ := json.Marshal([]string{"Idle", "Executing", "Verifying", "Reporting"})
	spec, _ := json.Marshal(map[string]string{"suspendWhy": workflow.SuspendService})
	seed := func(run int64, wf string) {
		if err := store.AppendRun(runtimestore.RunRow{
			Run: run, Workflow: wf, SpecSource: "object",
			PhasesJSON: string(phases), Phase: "Executing",
			Status: workflow.RunSuspended, SpecJSON: string(spec),
			Involved:  "Repository/global/core_system_workservice#331",
			StartedAt: time.Now().UTC().Format(time.RFC3339Nano), HistoryJSON: "[]",
		}); err != nil {
			t.Fatal(err)
		}
	}
	seed(200, "gh-issue-trigger")
	seed(201, "gh-issue-trigger")
	seed(202, "builtin-devops-core")
	runs := workflow.NewRunLog(&workflow.RunOptions{Store: store, Specs: devSpecs330{}})
	runs.AttachSubRuns(200, []workflow.SubRunRef{{Run: 201, ItemKey: "331", Status: workflow.SubRunSpawned}})
	runs.AttachSubRuns(201, []workflow.SubRunRef{{Run: 202, ItemKey: "ref-dev-flow", Status: workflow.SubRunSpawned}})
	return runs
}

// 主锚：done 回执 + 分支 commit → 上卷祖先链（A/B/C HasCommits 全真）+ 嵌套子 run 正常续行。
func TestBridgeCompletionRollsCommitsToChainAnchors341(t *testing.T) {
	newIssueBranchRepo341(t, "core_system_workservice")
	runs := seedRollupRuns341(t)
	spawns := workflow.NewServiceSpawnLog(nil)
	b := &serviceSpawnBridge{spawns: spawns, runs: runs, logf: func(string, ...any) {}}
	if rec := spawns.Dispatch(workflow.ServiceSpawnRecord{
		Run: 202, Workflow: "builtin-devops-core", Node: "developer-system",
		Phase: "Executing", Service: "developer-system", Op: "develop", Status: workflow.SpawnSpawned,
	}); rec.Seq == 0 {
		t.Fatal("拉起投影受理失败")
	}
	b.ServiceSignal(workflow.TriggerRecord{
		Type: workflow.SignalServiceDone, Involved: "Workflow/global/builtin-devops-core",
		TargetRun: 202, ReceivedAt: time.Now(),
	})
	for _, id := range []int64{202, 201, 200} {
		if !runs.HasCommits(id) {
			t.Fatalf("commit 应上卷至链锚 run%d（HasCommits=true——否则 judge 误标 zero-commit-gap）", id)
		}
	}
	r := runs.State().Runs[2]
	if r.Run != 202 {
		t.Fatalf("run 顺序漂移: %+v", r.Run)
	}
	if r.Status != workflow.RunRunning {
		t.Fatalf("嵌套子 run 有 commit 佐证应正常续行，得 %s", r.Status)
	}
	if !strings.Contains(r.Relations.Commits[0].Branch, "agent/issue-331") {
		t.Fatalf("commit 分支词形应锚 agent/issue-331: %+v", r.Relations.Commits[0])
	}
}

// 对照锚：零 commit 回执 → 嵌套子 run 挂起（exec-evidence-gap），祖先链保持零 commit
// （缺口不上卷、不冒充修复证据）。
func TestBridgeZeroCommitLeavesAnchorsEmpty341(t *testing.T) {
	t.Setenv("CORE_SYSTEM_DEV_ROOT", t.TempDir()) // 空开发根=零 commit 可提取
	runs := seedRollupRuns341(t)
	spawns := workflow.NewServiceSpawnLog(nil)
	b := &serviceSpawnBridge{spawns: spawns, runs: runs, logf: func(string, ...any) {}}
	if rec := spawns.Dispatch(workflow.ServiceSpawnRecord{
		Run: 202, Workflow: "builtin-devops-core", Node: "developer-system",
		Phase: "Executing", Service: "developer-system", Op: "develop", Status: workflow.SpawnSpawned,
	}); rec.Seq == 0 {
		t.Fatal("拉起投影受理失败")
	}
	b.ServiceSignal(workflow.TriggerRecord{
		Type: workflow.SignalServiceDone, Involved: "Workflow/global/builtin-devops-core",
		TargetRun: 202, ReceivedAt: time.Now(),
	})
	r := runs.State().Runs[2]
	if r.Status != workflow.RunSuspended {
		t.Fatalf("零 commit 回执应保持挂起，得 %s", r.Status)
	}
	gap := false
	for _, h := range r.History {
		if h.On == "exec-evidence-gap" && strings.Contains(h.Note, "[zero-commit-gap]") {
			gap = true
		}
	}
	if !gap {
		t.Fatalf("应落 exec-evidence-gap 轨迹行: %+v", r.History)
	}
	for _, id := range []int64{202, 201, 200} {
		if runs.HasCommits(id) {
			t.Fatalf("零 commit 回执不得给 run%d 挂 commit", id)
		}
	}
}
