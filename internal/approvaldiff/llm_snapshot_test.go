package approvaldiff

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// stubSink 快照落账收口桩（记录 AttachLLMSnapshot 调用）。
type stubSink struct {
	ChildRunReader
	snaps []workflow.LLMSnapshot
	runs  []int64
}

func (s *stubSink) State() workflow.RunState { return workflow.RunState{} }
func (s *stubSink) AttachLLMSnapshot(run int64, snap workflow.LLMSnapshot) bool {
	s.runs = append(s.runs, run)
	s.snaps = append(s.snaps, snap)
	return true
}

// plainReader 只实现 ChildRunReader（不实现 LLMSnapshotSink）——零翻转路径。
type plainReader struct{}

func (plainReader) State() workflow.RunState { return workflow.RunState{} }
func (plainReader) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) {
	return workflow.ChildOutcomeSnapshot{}, false
}

func TestLandLLMSnapshotWritesRedactedPromptAndRefs(t *testing.T) {
	sink := &stubSink{}
	r := &Runner{Runs: sink}
	run := workflow.RunRecord{Run: 579, Workflow: "gh-issue-trigger", Involved: "Repository/global/x"}
	node := workflow.NodeView{
		Name: "batch-judge", Phase: "Analyzing", Op: "judge-issues-batch",
		GlobalRuleRefs: []string{"rule/issue-judge"}, RuleRefs: []string{"rule/issue-judge"},
	}
	r.landLLMSnapshot(run, node, "judge", "sys prompt token: sk-abcdef1234567890abcdef", "user 段", "magpie")
	if len(sink.snaps) != 1 {
		t.Fatalf("快照未落账：%d", len(sink.snaps))
	}
	s := sink.snaps[0]
	if s.Node != "batch-judge" || s.Kind != "judge" {
		t.Fatalf("快照字段漂移：%+v", s)
	}
	if len(sink.runs) != 1 || sink.runs[0] != 579 {
		t.Fatalf("run 序号漂移：%v", sink.runs)
	}
	if strings.Contains(s.Prompt, "sk-abcdef1234567890") {
		t.Fatalf("prompt 落账前未脱敏：%s", s.Prompt)
	}
	if len(s.Refs) != 1 || s.Refs[0] != "rule/issue-judge" {
		t.Fatalf("refs 去重失败：%v", s.Refs)
	}
	if s.Model != "magpie" || s.Provider != "" {
		t.Fatalf("model/provider 词形不符：%s/%s", s.Model, s.Provider)
	}
}

func TestLandLLMSnapshotAbsentSinkZeroFlip(t *testing.T) {
	// Runs 缺席（nil）=零翻转。
	r := &Runner{}
	r.landLLMSnapshot(workflow.RunRecord{Run: 1}, workflow.NodeView{Name: "n"}, "judge", "p", "u", "m")
	// 只实现 ChildRunReader（无 sink 能力）=零翻转。
	r2 := &Runner{Runs: plainReader{}}
	r2.landLLMSnapshot(workflow.RunRecord{Run: 1}, workflow.NodeView{Name: "n"}, "judge", "p", "u", "m")
}

func TestProviderNameOfDefaultWord(t *testing.T) {
	if providerNameOf("") != "openai-default" {
		t.Fatalf("缺省 provider 词形漂移：%s", providerNameOf(""))
	}
	if providerNameOf("prov-x") != "prov-x" {
		t.Fatalf("显式 provider 原样：%s", providerNameOf("prov-x"))
	}
}
