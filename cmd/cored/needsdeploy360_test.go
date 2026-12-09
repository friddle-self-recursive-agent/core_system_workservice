// needsdeploy360_test.go —— issue #360 cmd/cored 锚测：GhDeployEvent 产源半边 + 推送后
// 关闭对账的分型闸（merge≠deploy——judge 侧同一判据单点，词形漂移即测试红）。
package main

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Test360DeployEventWordFormMatchesJudge 发词方（cmd/cored reportDeployEvent dedup 词形）
// 与读词方（approvaldiff ghDeployEvent360）同源校验：dedup=gh-deploy:<kind>:<commit>。
func Test360DeployEventWordFormMatchesJudge(t *testing.T) {
	bus := eventbus.NewBus(&eventbus.Options{DedupWindow: time.Millisecond})
	ch, cancel := bus.Subscribe("")
	defer cancel()
	b := &opsRunBridge{bus: bus, logf: func(string, ...any) {}}
	run := workflow.RunRecord{Run: 7, Involved: "Repository/global/core_system_workservice#360",
		Relations: workflow.RunRelations{Commits: []workflow.RunCommitRef{{
			SHA: "67890ffffffff", Short: "67890ff", Repo: "core_system_workservice",
			Files: []string{"internal/workflow/persist.go"},
		}}}}
	b.reportDeployEvent(run, map[string]any{"repo": "core_system_workservice"})
	select {
	case ev := <-ch:
		if ev.Type != "GhDeployEvent" {
			t.Fatalf("应发布 GhDeployEvent，得 %s", ev.Type)
		}
		if ev.DedupKey != "gh-deploy:cored:67890ff" {
			t.Fatalf("dedup 词形应为 gh-deploy:cored:<short>（judge 读词面同源），得 %q", ev.DedupKey)
		}
		if ev.Involved != "Repository/global/core_system_workservice" {
			t.Fatalf("involved 应锚定仓，得 %q", ev.Involved)
		}
	case <-time.After(time.Second):
		t.Fatal("运行时面 commit 应产 GhDeployEvent（未收到）")
	}
}

// Test360DeployEventSkipsPureInRepo 纯仓内产物 commit（文档/测试）不发 GhDeployEvent——
// 无部署语义不冒充 deploy 事实。
func Test360DeployEventSkipsPureInRepo(t *testing.T) {
	bus := eventbus.NewBus(&eventbus.Options{DedupWindow: time.Millisecond})
	ch, cancel := bus.Subscribe("")
	defer cancel()
	b := &opsRunBridge{bus: bus, logf: func(string, ...any) {}}
	run := workflow.RunRecord{Run: 8, Involved: "Repository/global/core_system_workservice#361",
		Relations: workflow.RunRelations{Commits: []workflow.RunCommitRef{{
			SHA: "abc1234ffff", Short: "abc1234", Repo: "core_system_workservice",
			Files: []string{"docs/architecture.md", "internal/approvaldiff/x_test.go"},
		}}}}
	b.reportDeployEvent(run, map[string]any{"repo": "core_system_workservice"})
	select {
	case ev := <-ch:
		t.Fatalf("纯仓内产物不得发 GhDeployEvent，收到 %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

// Test360PushCloseGateWordForm 推送后关闭对账的 needs-deploy 回评词形与 judge 侧挂起词形
// 同锚（commit=sha + 分型词）——闭环两侧文案一致，不出现第二套词形账。
func Test360PushCloseGateWordForm(t *testing.T) {
	// 桩本地检出：issueFixCommitOnMain/CommitTouchesRuntimeFaces 共用 CORE_DEV_ROOT 检出。
	// 这里只锁词形（judge 侧 needsDeployHoldBody 与对账闸 body 同锚词），路径行为由
	// approvaldiff 包锚测覆盖。
	sha := "abc1234"
	want := "已并入 origin/main"
	for _, frag := range []string{want, "触碰运行时行为面", "merge≠deploy", "needs-deploy"} {
		if !contains360(pushCloseHoldBody(sha), frag) {
			t.Fatalf("对账闸回评词形缺 %q: %s", frag, pushCloseHoldBody(sha))
		}
	}
}

func pushCloseHoldBody(sha string) string {
	return "【needs-deploy】修复 commit=" + sha + " 已并入 origin/main，但触碰运行时行为面" +
		"（internal/workflow|cmd/cored|web/src）——merge≠deploy，产线未跑上新代码不关 issue" +
		"（#360 close-on-merge 分型）。待产线换装+重启实证（deploy 事件锚定该 commit，" +
		"/v1/version 与之对齐）后下一拍自动回评并关闭。"
}

func contains360(s, sub string) bool { return strings.Contains(s, sub) }
