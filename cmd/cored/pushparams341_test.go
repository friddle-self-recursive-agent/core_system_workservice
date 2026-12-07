// pushparams341_test.go —— repo-push 参数缺口上卷验收（#341 后续）：dir 从 --code-repo
// 映射解析；number 从链锚（Relations/issues → involved #n 词形 → SubRuns 数值 itemKey）
// 解析；两者解析不到=保持缺席（显式缺口词形保留，不猜测不编造）。
package main

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestResolvePushDirFromCodeRepoMapping(t *testing.T) {
	b := &opsRunBridge{codeRepos: map[string]string{"core_system_workservice": "/home/friddle/Project/self-recursive-agent/core_system_workservice"}}
	params := map[string]any{"repo": "core_system_workservice", "branchPrefix": "agent/"}
	run := workflow.RunRecord{Involved: "Repository/global/core_system_workservice"} // 批词形无 #n
	b.resolvePushParams(run, params)
	if params["dir"] != "/home/friddle/Project/self-recursive-agent/core_system_workservice" {
		t.Fatalf("dir 未从 --code-repo 映射解析: %v", params)
	}
}

func TestResolvePushDirFallsBackToInvolvedRepo(t *testing.T) {
	b := &opsRunBridge{codeRepos: map[string]string{"core_system_workservice": "/ws"}}
	params := map[string]any{} // 声明无 repo 键
	run := workflow.RunRecord{Involved: "Repository/global/core_system_workservice"}
	b.resolvePushParams(run, params)
	if params["dir"] != "/ws" {
		t.Fatalf("involved 批词形仓库名未解析 dir: %v", params)
	}
}

func TestResolvePushNumberFromChainAnchors(t *testing.T) {
	// ① Relations.issues 在册号优先。
	b := &opsRunBridge{}
	run := workflow.RunRecord{
		Involved: "Repository/global/core_system_workservice",
		Relations: workflow.RunRelations{Issues: []workflow.RunIssueRef{
			{Repo: "core_system_workservice", Number: 341},
			{Repo: "core_system_workservice", Number: 340},
		}},
		SubRuns: []workflow.SubRunRef{{ItemKey: "999"}},
	}
	params := map[string]any{}
	b.resolvePushParams(run, params)
	if params["number"] != int64(341) {
		t.Fatalf("Relations.issues 号未解析: %v", params)
	}
	// ② involved #<n> 词形次之。
	run = workflow.RunRecord{Involved: "Repository/global/core_system_workservice#341", SubRuns: []workflow.SubRunRef{{ItemKey: "999"}}}
	params = map[string]any{}
	b.resolvePushParams(run, params)
	if params["number"] != int64(341) {
		t.Fatalf("involved #n 词形号未解析: %v", params)
	}
	// ③ SubRuns 数值 itemKey 兜底。
	run = workflow.RunRecord{Involved: "Repository/global/core_system_workservice", SubRuns: []workflow.SubRunRef{{ItemKey: "341"}, {ItemKey: "fix-plan"}}}
	params = map[string]any{}
	b.resolvePushParams(run, params)
	if params["number"] != int64(341) {
		t.Fatalf("SubRuns itemKey 号未解析: %v", params)
	}
}

func TestResolvePushExplicitGapPreserved(t *testing.T) {
	// 映射缺席/号链全缺席=两键保持缺席——连接器显式缺口词形原样保留（不猜测不编造）。
	b := &opsRunBridge{} // 无 --code-repo 映射
	run := workflow.RunRecord{Involved: "Repository/global/core_system_workservice"}
	params := map[string]any{"repo": "core_system_workservice"}
	b.resolvePushParams(run, params)
	if _, has := params["dir"]; has {
		t.Fatalf("映射缺席不应猜 dir: %v", params)
	}
	if _, has := params["number"]; has {
		t.Fatalf("链锚全缺席不应编造 number: %v", params)
	}
	// 声明值优先：已带 dir/number 不覆盖。
	b2 := &opsRunBridge{codeRepos: map[string]string{"core_system_workservice": "/ws"}}
	params2 := map[string]any{"repo": "core_system_workservice", "dir": "/declared", "number": int64(1)}
	b2.resolvePushParams(run, params2)
	if params2["dir"] != "/declared" || params2["number"] != int64(1) {
		t.Fatalf("声明值被覆盖: %v", params2)
	}
}
