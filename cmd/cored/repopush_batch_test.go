// repopush_batch_test.go —— repo-push 并发分诊验收（issue #48）：冲突分支 rebase 冲突→
// defer 且**不调用连接器**（不挂批、不污染其余分支），干净分支逐支 only 合并；回执判断词
// 接 retry-develop loop 且受 maxRetryLoops 约束。git 面用本地 bare 远端全离线构造。
package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fakePushConnector 记录每次 Invoke 的 params（验单支 only 收窄）并可注入失败。
// push=true 时按 connector 语义真做 merge+push（#222 交付核对需要 origin 真落地）。
type fakePushConnector struct {
	calls [][]byte
	err   error
	res   []byte
	dir   string
	push  bool
}

func (f *fakePushConnector) Type() string    { return "fake-repopush" }
func (f *fakePushConnector) Version() string { return "v0" }
func (f *fakePushConnector) Ops() []string   { return []string{"repo-push"} }
func (f *fakePushConnector) Probe(context.Context) error {
	return nil
}
func (f *fakePushConnector) Invoke(_ context.Context, _ string, params []byte) ([]byte, error) {
	f.calls = append(f.calls, append([]byte(nil), params...))
	if f.err != nil {
		return nil, f.err
	}
	if f.push && f.dir != "" {
		var p struct {
			Only []string `json:"only"`
		}
		_ = json.Unmarshal(params, &p)
		if len(p.Only) == 1 {
			for _, args := range [][]string{
				{"merge", "--no-ff", "-m", "merge " + p.Only[0], p.Only[0]},
				{"push", "origin", "main"},
			} {
				cmd := exec.Command("git", args...)
				cmd.Dir = f.dir
				if out, err := cmd.CombinedOutput(); err != nil {
					return nil, &fakeErr{"git " + strings.Join(args, " ") + ": " + err.Error() + "\n" + string(out)}
				}
			}
		}
	}
	if f.res != nil {
		return f.res, nil
	}
	return []byte(`{"merged":["x"],"pushed":true}`), nil
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v 失败: %v\n%s", args, err, out)
	}
	return string(out)
}

// repoPushFixture 两支改同一行、main 先吃 A 的基线漂移现场（B rebase 必冲突）；
// C 为不冲突的净提交支（#222 交付核对成功路径）。
type repoPushFixture struct {
	work, wtA, wtB, wtC string
	file                string
}

func newRepoPushFixture(t *testing.T) repoPushFixture {
	t.Helper()
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	gitT(t, root, "init", "--bare", "--initial-branch=main", origin)
	work := filepath.Join(root, "work")
	gitT(t, root, "clone", origin, work)
	gitT(t, work, "config", "user.email", "repopush@test.local")
	gitT(t, work, "config", "user.name", "repopush-test")

	f := repoPushFixture{work: work, wtA: filepath.Join(root, "wt-a"), wtB: filepath.Join(root, "wt-b"), wtC: filepath.Join(root, "wt-c"), file: "internal/workflow/advance.go"}
	if err := os.MkdirAll(filepath.Join(work, "internal", "workflow"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, f.file), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-m", "base")
	gitT(t, work, "push", "-u", "origin", "main")

	gitT(t, work, "worktree", "add", f.wtA, "-b", "agent/issue-A", "main")
	gitT(t, work, "worktree", "add", f.wtB, "-b", "agent/issue-B", "main")
	if err := os.WriteFile(filepath.Join(f.wtA, f.file), []byte("A\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, f.wtA, "add", "-A")
	gitT(t, f.wtA, "commit", "-m", "fix A")
	if err := os.WriteFile(filepath.Join(f.wtB, f.file), []byte("B\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, f.wtB, "add", "-A")
	gitT(t, f.wtB, "commit", "-m", "fix B")
	// main 前进一步（吃到 A）——B 的基线已漂移，rebase 到 main 时按同文件同区域真冲突。
	gitT(t, work, "merge", "--no-ff", "-m", "merge A", "agent/issue-A")
	// C：不冲突的净提交支（新文件），用于交付核对成功/缺口路径。
	gitT(t, work, "worktree", "add", f.wtC, "-b", "agent/issue-C", "main")
	if err := os.WriteFile(filepath.Join(f.wtC, "delivery-c.txt"), []byte("C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, f.wtC, "add", "-A")
	gitT(t, f.wtC, "commit", "-m", "fix C")
	return f
}

func TestRepoPushWorktreeLocate(t *testing.T) {
	f := newRepoPushFixture(t)
	got, err := repoPushWorktree(context.Background(), f.work, "agent/issue-A")
	if err != nil || got != f.wtA {
		t.Fatalf("worktree 定位=%q err=%v，欲 %q", got, err, f.wtA)
	}
	if _, err := repoPushWorktree(context.Background(), f.work, "agent/issue-404"); err == nil {
		t.Fatal("缺席分支应报错（诚实降级），不得返回路径")
	}
}

// 冲突支：rebase 冲突即 defer，连接器零调用（单冲突不进入合并、不挂批）。
func TestRepoPushOneRebaseConflictDefers(t *testing.T) {
	f := newRepoPushFixture(t)
	fake := &fakePushConnector{}
	b := &opsRunBridge{}
	res := b.repoPushOne(f.work, "main", "agent/issue-B", "repo-push", map[string]any{}, fake)
	if !res.Deferred || res.Merged {
		t.Fatalf("冲突支结果=%+v，欲 Deferred=true Merged=false", res)
	}
	if !strings.Contains(res.Reason, "rebase 冲突") || !strings.Contains(res.Reason, "advance.go") {
		t.Fatalf("defer 因由应含 rebase 冲突与冲突文件，得 %q", res.Reason)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("rebase 冲突不得调用连接器（不挂批不半并），实际 %d 次", len(fake.calls))
	}
	// rebase --abort 已收口：工作树干净，无残留 REBASE_HEAD 半态。
	if out := gitT(t, f.wtB, "status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Fatalf("defer 后 worktree 未复原（半 rebase 态污染）: %s", out)
	}
}

// 干净支：单支 only 收窄到本支（一支冲突不波及其余），连接器正常合并且提交落到 origin
// （#222 交付核对：connector 回执成功 + tip 可达 origin/main 才算 merged）。
func TestRepoPushOneIsolatedInvoke(t *testing.T) {
	f := newRepoPushFixture(t)
	fake := &fakePushConnector{push: true, dir: f.work}
	b := &opsRunBridge{}
	res := b.repoPushOne(f.work, "main", "agent/issue-C", "repo-push", map[string]any{"dir": f.work}, fake)
	if !res.Merged || res.Deferred || res.Gap {
		t.Fatalf("干净支结果=%+v，欲 Merged=true Deferred=false Gap=false", res)
	}
	if !res.Delivered || res.SHA == "" {
		t.Fatalf("合并支应有交付证据（Delivered/SHA），得 %+v", res)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("连接器应只调一次，实际 %d 次", len(fake.calls))
	}
	var p struct {
		Only []string `json:"only"`
	}
	if err := json.Unmarshal(fake.calls[0], &p); err != nil || len(p.Only) != 1 || p.Only[0] != "agent/issue-C" {
		t.Fatalf("单支 only 收窄失败: %s err=%v", fake.calls[0], err)
	}
}

// #222：connector 回执成功但没真落地 origin（push 静默 no-op/网络假成功）→ 交付缺口显式
// 暴露（Gap/Deferred，note 带 [delivery-gap]），不得计 merged 冒充成功。
func TestRepoPushOneDeliveryGap(t *testing.T) {
	f := newRepoPushFixture(t)
	fake := &fakePushConnector{} // 回执 pushed=true，但未真 merge/push
	b := &opsRunBridge{}
	res := b.repoPushOne(f.work, "main", "agent/issue-C", "repo-push", map[string]any{"dir": f.work}, fake)
	if res.Merged || !res.Deferred || !res.Gap {
		t.Fatalf("假成功应判交付缺口: %+v", res)
	}
	if !strings.Contains(res.Reason, "[delivery-gap]") || !strings.Contains(res.Reason, "local-only") {
		t.Fatalf("缺口因由应带 [delivery-gap]/local-only: %q", res.Reason)
	}
	if got := repoPushDeliveryStatus([]repoBranchResult{res}); got != workflow.DeliveryLocalOnly {
		t.Fatalf("有 commit 未落地应投影 local-only，得 %q", got)
	}
}

// #222：子链零提交（分支缺席/分支 tip 已在基线）——无可交付面，跳过 connector 且不计
// 合并/defer（不触 retry-develop，也不误报 delivery-gap）。
func TestRepoPushOneZeroCommitSkips(t *testing.T) {
	f := newRepoPushFixture(t)
	gitT(t, f.work, "branch", "agent/issue-zero", "origin/main")
	fake := &fakePushConnector{}
	b := &opsRunBridge{}
	res := b.repoPushOne(f.work, "main", "agent/issue-zero", "repo-push", map[string]any{"dir": f.work}, fake)
	if !res.Skipped || res.Merged || res.Deferred || res.Gap {
		t.Fatalf("零提交支应 Skipped 且不计合并/defer/gap: %+v", res)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("零提交支不得调用 connector，实际 %d 次", len(fake.calls))
	}
	if got := repoPushDeliveryStatus([]repoBranchResult{res}); got != workflow.DeliveryNone {
		t.Fatalf("零提交支 deliveryStatus 应 none，得 %q", got)
	}
	// 分支完全缺席（失败子链）同口径：不调用 connector、不误报缺口。
	res2 := b.repoPushOne(f.work, "main", "agent/issue-404", "repo-push", map[string]any{"dir": f.work}, fake)
	if !res2.Skipped || res2.Gap || len(fake.calls) != 0 {
		t.Fatalf("缺席分支应 Skipped 且零调用: %+v calls=%d", res2, len(fake.calls))
	}
}

// #222 自愈面：上一拍已把本支并入本地 base、但 push 失败（origin 无该 commit）——
// 重试时桥侧补推基线，补推成功=已交付（skipped 但不冒充缺口）；不重复调 connector。
func TestRepoPushOneMergedLocalUnpushedSelfHeals(t *testing.T) {
	f := newRepoPushFixture(t)
	gitT(t, f.work, "merge", "--no-ff", "-m", "merge C (unpushed)", "agent/issue-C")
	before := strings.TrimSpace(gitT(t, f.work, "rev-parse", "main"))
	if got := strings.TrimSpace(gitT(t, f.work, "rev-parse", "origin/main")); got == before {
		t.Fatal("fixture 前置不成立：本地 main 应领先 origin/main")
	}
	fake := &fakePushConnector{}
	b := &opsRunBridge{}
	res := b.repoPushOne(f.work, "main", "agent/issue-C", "repo-push", map[string]any{"dir": f.work}, fake)
	if !res.Skipped || res.Merged || res.Deferred || res.Gap || !res.Delivered {
		t.Fatalf("本地已并/远端未推应桥侧补推后按已交付 skipped: %+v", res)
	}
	if got := strings.TrimSpace(gitT(t, f.work, "rev-parse", "origin/main")); got != before {
		t.Fatalf("补推后 origin/main=%s，欲 %s", got, before)
	}
	if got := repoPushDeliveryStatus([]repoBranchResult{res}); got != workflow.DeliveryPushed {
		t.Fatalf("补推成功应投影 pushed，得 %q", got)
	}
}

// #222 真缺口面：本地已并但 push 通路坏了（远端不可达）——补推失败必须显式暴露
// [delivery-gap]/local-only，不得静默跳过冒充成功。
func TestRepoPushOneMergedLocalUnpushedGap(t *testing.T) {
	f := newRepoPushFixture(t)
	gitT(t, f.work, "merge", "--no-ff", "-m", "merge C (unpushed)", "agent/issue-C")
	// 远端置为不可达路径：补推必失败，origin/main 跟踪引用仍停在旧值（本地 main 领先）。
	gitT(t, f.work, "remote", "set-url", "origin", filepath.Join(filepath.Dir(f.work), "gone.git"))
	fake := &fakePushConnector{}
	b := &opsRunBridge{}
	res := b.repoPushOne(f.work, "main", "agent/issue-C", "repo-push", map[string]any{"dir": f.work}, fake)
	if res.Merged || res.Skipped || !res.Deferred || !res.Gap || res.Delivered {
		t.Fatalf("补推失败应判交付缺口（不得静默跳过）: %+v", res)
	}
	if !strings.Contains(res.Reason, "[delivery-gap]") || !strings.Contains(res.Reason, "local-only") {
		t.Fatalf("缺口因由应带 [delivery-gap]/local-only: %q", res.Reason)
	}
}

// #222 deliveryStatus 三值投影：全落地=pushed / 部分落地=local-only / 无 commit=none。
func TestRepoPushDeliveryStatus(t *testing.T) {
	cases := []struct {
		name string
		rs   []repoBranchResult
		want string
	}{
		{"all-pushed", []repoBranchResult{{Commit: "a", Delivered: true}, {Commit: "b", Delivered: true}}, workflow.DeliveryPushed},
		{"partial", []repoBranchResult{{Commit: "a", Delivered: true}, {Commit: "b"}}, workflow.DeliveryLocalOnly},
		{"none", []repoBranchResult{{Branch: "agent/issue-x"}}, workflow.DeliveryNone},
	}
	for _, tc := range cases {
		if got := repoPushDeliveryStatus(tc.rs); got != tc.want {
			t.Errorf("%s: deliveryStatus=%q，欲 %q", tc.name, got, tc.want)
		}
	}
}

// 冲突→连接器失败同样 defer（rebase 干净但合并期冲突/网络失败的兜底分诊）。
func TestRepoPushOneInvokeErrorDefers(t *testing.T) {
	f := newRepoPushFixture(t)
	fake := &fakePushConnector{err: errFakeMerge}
	b := &opsRunBridge{}
	res := b.repoPushOne(f.work, "main", "agent/issue-C", "repo-push", map[string]any{}, fake)
	if !res.Deferred || !strings.Contains(res.Reason, "fake merge conflict") {
		t.Fatalf("合并失败应 defer 且带显式错误，得 %+v", res)
	}
}

// 冲突 defer 回评（issue #48 req2）：defer 支回评带「进下一批处理 / issue 保持 open」
// 且账源=op:repo-push 全文；全绿无 defer 不注入（零翻转）。
func TestEnrichFeedbackBodyRepoPushDefer(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &opsRunBridge{memo: memo}
	run := workflow.RunRecord{Run: 77}
	base := "原有模板句"
	if got := b.enrichFeedbackBody(run, base); got != base {
		t.Fatalf("无账不得改写回评，得 %q", got)
	}
	memo.Set(77, "op:repo-push", `{"merged":["agent/issue-1"],"deferred":["agent/issue-2（rebase 冲突（advance.go））"],"pushed":true}`)
	got := b.enrichFeedbackBody(run, base)
	if !strings.Contains(got, "进下一批处理") || !strings.Contains(got, "issue 保持 open") || !strings.Contains(got, "agent/issue-2") || !strings.Contains(got, "advance.go") {
		t.Fatalf("defer 回评应带进下一批处理/issue 保持 open/冲突明细，得 %q", got)
	}
	memo.Set(77, "op:repo-push", `{"merged":["agent/issue-1"],"deferred":[],"pushed":true}`)
	if got := b.enrichFeedbackBody(run, base); got != base {
		t.Fatalf("全绿（无 defer）不得注入冲突回评，得 %q", got)
	}
}

var errFakeMerge = &fakeErr{"fake merge conflict"}

type fakeErr struct{ s string }

func (e *fakeErr) Error() string { return e.s }

func TestRepoPushPartitionAndTriage(t *testing.T) {
	rs := []repoBranchResult{
		{Branch: "agent/issue-1", Merged: true, SHA: "abc1234"},
		{Branch: "agent/issue-2", Deferred: true, Reason: "rebase 冲突（a.go）"},
		{Branch: "agent/issue-3", Merged: true, SHA: "def5678"},
	}
	merged, deferred := repoPushPartition(rs)
	// #129：合并支带 @<sha> 落地证据（回评带 SHA——零提交不得冒充已处理）。
	if len(merged) != 2 || merged[0] != "agent/issue-1@abc1234" || merged[1] != "agent/issue-3@def5678" {
		t.Fatalf("merged=%v（欲带 @sha）", merged)
	}
	if len(deferred) != 1 || !strings.Contains(deferred[0], "a.go") {
		t.Fatalf("deferred=%v", deferred)
	}
	note, decision := repoPushTriage(merged, deferred, 0)
	if decision != "retry-develop" {
		t.Fatalf("首次冲突应发 retry-develop，得 %q（note=%s）", decision, note)
	}
	if !strings.Contains(note, "冲突 defer 1 支") || !strings.Contains(note, "合并 2 支") {
		t.Fatalf("note 应如实列明细: %s", note)
	}
	_, capped := repoPushTriage(merged, deferred, repoPushMaxRetryLoops)
	if capped != "" {
		t.Fatalf("超限不应再发 retry-develop（defer 下批），得 %q", capped)
	}
	allMerged, _ := repoPushPartition([]repoBranchResult{{Branch: "a", Merged: true, SHA: "aaa0001"}})
	if n, d := repoPushTriage(allMerged, nil, 0); d != "" || strings.Contains(n, "defer") {
		t.Fatalf("全绿回执不应带 defer/判断词，得 note=%q decision=%q", n, d)
	}
}

// Test129EnrichFeedbackBodyFixChainWords #129 建议②：fix 回评词形区分——带 commitSha 账
// =「修复链已落地（converged，commit=<sha>）」；零提交=「已下发修复链（终态 failed，零
// 提交）」显式缺口（不得再发旧「已下发自动修复链」handled 词形冒充）。
func Test129EnrichFeedbackBodyFixChainWords(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &opsRunBridge{memo: memo}
	run := workflow.RunRecord{Run: 901, ParentRun: 900}
	base := "模板句"
	memo.Set(901, "planItem", map[string]any{"action": "fix", "key": "108", "title": "t"})
	memo.Set(901, "commitSha", "abc1234")
	got := b.enrichFeedbackBody(run, base)
	if !strings.Contains(got, "修复链已落地") || !strings.Contains(got, "commit=abc1234") {
		t.Fatalf("converged 修复链回评应带 commit SHA 落地词形: %q", got)
	}
	if strings.Contains(got, "终态 failed") {
		t.Fatalf("converged 链不得带失败词形: %q", got)
	}
	// 零提交（无 commitSha 账）：失败链词形——judge 侧不认作 handled。
	memo.Set(902, "planItem", map[string]any{"action": "fix", "key": "112", "title": "t"})
	got2 := b.enrichFeedbackBody(workflow.RunRecord{Run: 902, ParentRun: 900}, base)
	if !strings.Contains(got2, "已下发修复链（终态 failed，零提交）") || !strings.Contains(got2, "无 commit 落地") {
		t.Fatalf("零提交链回评应为失败链词形: %q", got2)
	}
	if strings.Contains(got2, "已下发自动修复链") || strings.Contains(got2, "commit=") {
		t.Fatalf("零提交链不得冒充 handled/落地词形: %q", got2)
	}
	// 词形与 judge 判据同源回归：失败词形命中 hasFixChainFailMarker 且不得被判落地。
	if !approvaldiff.HasFixChainFailMarker(got2) || approvaldiff.HasFixChainCommitMarker(got2) {
		t.Fatalf("零提交词形应命中失败链判据（judge 侧同源）: %q", got2)
	}
	if !approvaldiff.HasFixChainCommitMarker(got) || approvaldiff.HasFixChainFailMarker(got) {
		t.Fatalf("落地词形应命中 commit 判据且不命中失败链判据: %q", got)
	}
}

// Test129EnrichFeedbackBodyDeferUnchanged defer 回评词形零翻转（#129 只改 fix 分支）。
func Test129EnrichFeedbackBodyDeferUnchanged(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &opsRunBridge{memo: memo}
	run := workflow.RunRecord{Run: 903, ParentRun: 900}
	memo.Set(903, "planItem", map[string]any{"action": "defer", "reason": "在途滤重"})
	got := b.enrichFeedbackBody(run, "模板句")
	if !strings.Contains(got, "本次未下发修复") || strings.Contains(got, "终态 failed") || strings.Contains(got, "commit=") {
		t.Fatalf("defer 回评词形应零翻转: %q", got)
	}
}
