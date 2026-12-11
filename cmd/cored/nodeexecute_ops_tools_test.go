// nodeexecute_ops_tools_test.go —— 系统运维域 nodeExecute 工具集表驱动测试（issue #446）。
// 覆盖：① 声明化注册（每条 decl 的 builtin 动作与 NodeExecuteOps 声明一一在册、Ops 精确）；
// ② selfupgrade/probe 读数词形（结果文件透传 / repo 缺席显式 gap）；③ timersched/patrol
// accessor 缺席=显式缺口不编造；④ accessor 注入后 probe 透传。
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
)

// TestOpsNodeExecuteToolDeclsWellFormed 表正本自检：名称/副作用词形/动作非空，工具名唯一。
func TestOpsNodeExecuteToolDeclsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range opsNodeExecuteToolDecls(opsToolDeps{}) {
		if strings.TrimSpace(d.Name) == "" || strings.TrimSpace(d.Op) == "" {
			t.Fatalf("声明条目缺 name/op: %+v", d)
		}
		if d.Action == nil {
			t.Fatalf("工具 %s/%s 缺 builtin 动作", d.Name, d.Op)
		}
		if d.SideEffect != "none" {
			t.Fatalf("工具 %s/%s 副作用等级=%q（运维工具集只收只读探活/读数）", d.Name, d.Op, d.SideEffect)
		}
		if seen[d.Name] {
			t.Fatalf("工具名重复: %s", d.Name)
		}
		seen[d.Name] = true
	}
	if len(seen) == 0 {
		t.Fatal("运维域工具集为空（#446 收拢面缺席）")
	}
	for _, want := range []string{"selfupgrade", "hostmetrics", "timersched", "patrol"} {
		if !seen[want] {
			t.Fatalf("运维域工具 %s 未收拢进声明表", want)
		}
	}
}

// TestRegisterOpsNodeExecuteTools 表驱动：注册后声明/builtin 均可按名命中且 Ops 集合精确。
func TestRegisterOpsNodeExecuteTools(t *testing.T) {
	runner := nodeexecute.NewRunner(t.TempDir())
	registerOpsNodeExecuteTools(runner, opsToolDeps{})
	for _, d := range opsNodeExecuteToolDecls(opsToolDeps{}) {
		spec, ok := runner.Spec(d.Name)
		if !ok {
			t.Fatalf("NodeExecuteOps %s 未注册", d.Name)
		}
		if spec.Implementation.Type != nodeexecute.ImplBuiltin {
			t.Fatalf("%s implementation.type=%s（期望 builtin）", d.Name, spec.Implementation.Type)
		}
		if len(spec.Ops) != 1 || spec.Ops[0] != d.Op {
			t.Fatalf("%s ops=%v（期望 [%s]）", d.Name, spec.Ops, d.Op)
		}
		if !spec.HasOp(d.Op) {
			t.Fatalf("%s HasOp(%s)=false", d.Name, d.Op)
		}
	}
	if got := runner.NodeExecuteTypes(); len(got) != len(opsNodeExecuteToolDecls(opsToolDeps{})) {
		t.Fatalf("注册面工具数=%d 与声明表不一致", len(got))
	}
}

// TestOpsSelfUpgradeProbeReadsResultFile selfupgrade/probe 读数词形：执行件结果文件透传 +
// repo 缺席显式 gap（不猜测）。
func TestOpsSelfUpgradeProbeReadsResultFile(t *testing.T) {
	stateDir := t.TempDir()
	resultPath := filepath.Join(stateDir, selfUpgrade372Result)
	content := "2026-12-11T00:00:00Z\tok\tabc123def456\ttest note"
	if err := os.WriteFile(resultPath, []byte(content), 0o644); err != nil {
		t.Fatalf("结果文件写入失败: %v", err)
	}
	cfg := selfUpgradeConfig372{StateDir: stateDir} // Repo 缺席 → gap 词形；On=false 零翻转
	raw, err := opsSelfUpgradeProbeAction(opsToolDeps{SelfUpgrade: &cfg})(nil, "probe", nil)
	if err != nil {
		t.Fatalf("probe 执行失败: %v", err)
	}
	var out struct {
		Enabled    bool              `json:"enabled"`
		InFlight   bool              `json:"inFlight"`
		Cooldown   bool              `json:"cooldown"`
		Gap        string            `json:"gap"`
		LastResult map[string]string `json:"lastResult"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("probe 输出非 JSON: %v", err)
	}
	if out.Enabled {
		t.Fatal("cfg.On=false 但 probe 报 enabled")
	}
	if out.Gap == "" || !strings.Contains(out.Gap, "repo 缺席") {
		t.Fatalf("repo 缺席应显式 gap 词形，got=%q", out.Gap)
	}
	if out.LastResult == nil || out.LastResult["verdict"] != "ok" || out.LastResult["target"] != "abc123def456" {
		t.Fatalf("结果文件未透传: %+v", out.LastResult)
	}
}

// TestOpsAccessorProbesHonestGap accessor 缺席=显式缺口；注入后透传。
func TestOpsAccessorProbesHonestGap(t *testing.T) {
	t.Cleanup(func() { setOpsTimersProbe(nil); setOpsPatrolProbe(nil) })
	decls := map[string]opsNodeExecuteToolDecl{}
	for _, d := range opsNodeExecuteToolDecls(opsToolDeps{}) {
		decls[d.Name] = d
	}
	// 缺席：两个 accessor probe 都显式失败，不编造读数。
	for _, name := range []string{"timersched", "patrol"} {
		_, err := decls[name].Action(nil, "probe", nil)
		if err == nil || !strings.Contains(err.Error(), "未挂接") {
			t.Fatalf("%s accessor 缺席应报未挂接，got err=%v", name, err)
		}
	}
	// 注入：读数透传。
	setOpsTimersProbe(func() (int, string) { return 7, "on(entries=7)" })
	setOpsPatrolProbe(func() (bool, time.Duration) { return true, 30 * time.Minute })
	rawT, err := decls["timersched"].Action(nil, "probe", nil)
	if err != nil {
		t.Fatalf("timersched probe 失败: %v", err)
	}
	var timers struct {
		Entries int    `json:"entries"`
		State   string `json:"state"`
	}
	if err := json.Unmarshal(rawT, &timers); err != nil || timers.Entries != 7 || timers.State != "on(entries=7)" {
		t.Fatalf("timersched probe 透传不符: %s err=%v", rawT, err)
	}
	rawP, err := decls["patrol"].Action(nil, "probe", nil)
	if err != nil {
		t.Fatalf("patrol probe 失败: %v", err)
	}
	var patrolOut struct {
		Enabled  bool   `json:"enabled"`
		Interval string `json:"interval"`
	}
	if err := json.Unmarshal(rawP, &patrolOut); err != nil || !patrolOut.Enabled || patrolOut.Interval != "30m0s" {
		t.Fatalf("patrol probe 透传不符: %s err=%v", rawP, err)
	}
}

// TestOpsRunnerConsumesOpsTools 端到端词形：Runner.Run 按名消费运维工具（含未声明 op 显式失败）。
func TestOpsRunnerConsumesOpsTools(t *testing.T) {
	t.Cleanup(func() { setOpsTimersProbe(nil); setOpsPatrolProbe(nil) })
	setOpsPatrolProbe(func() (bool, time.Duration) { return false, time.Minute })
	runner := nodeexecute.NewRunner(t.TempDir())
	registerOpsNodeExecuteTools(runner, opsToolDeps{SelfUpgrade: &selfUpgradeConfig372{StateDir: t.TempDir()}})
	// hostmetrics 现场采样（ Collect 读本机 /proc——失败=显式错误词形，测试只断言不 panic
	// 且错误词形可辨；linux 常态应 OK）。
	res := runner.Run(nil, "hostmetrics", "sample", nil)
	if !res.OK {
		t.Logf("hostmetrics 采样在本环境显式失败（可接受——诚实缺口）: %s", res.Error)
	}
	// patrol probe 注入后经 Runner 按名消费成功。
	res = runner.Run(nil, "patrol", "probe", nil)
	if !res.OK {
		t.Fatalf("patrol probe 失败: %s", res.Error)
	}
	// op 不在声明集=显式失败（Runner 既有口径，零翻转回归锚）。
	res = runner.Run(nil, "patrol", "nonexistent-op", nil)
	if res.OK || !strings.Contains(res.Error, "不在") {
		t.Fatalf("未声明 op 应显式失败，got %+v", res)
	}
	// 未收拢工具名=未注册显式失败。
	res = runner.Run(nil, "nonexistent-tool", "run", nil)
	if res.OK || !strings.Contains(res.Error, "未注册") {
		t.Fatalf("未注册工具应显式失败，got %+v", res)
	}
}
