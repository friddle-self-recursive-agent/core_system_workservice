// deferledger275_test.go —— issue #275 回归：defer 判定产物三面收口。
//   - llmSnapshots 留判决快照（apply-doc defer 项 / judge 无批可判两路）；
//   - 专用 defer 账跨 run 累积计数（重复搁置第 N 拍词形落判定稿与产物摘要）；
//   - 同 run 重放幂等（账不重复 +1）。
package approvaldiff

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// deferSink 快照+产物双面桩。
type deferSink struct {
	ChildRunReader
	snaps     []workflow.LLMSnapshot
	artifacts []workflow.NodeArtifact
}

func (s *deferSink) State() workflow.RunState { return workflow.RunState{} }
func (s *deferSink) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) {
	return workflow.ChildOutcomeSnapshot{}, false
}
func (s *deferSink) AttachLLMSnapshot(run int64, snap workflow.LLMSnapshot) bool {
	s.snaps = append(s.snaps, snap)
	return true
}
func (s *deferSink) RecordArtifact(_ int64, art workflow.NodeArtifact) bool {
	s.artifacts = append(s.artifacts, art)
	return true
}

func deferTestRunner(repo repository.Repository, runs *deferSink, runID int64) (*Runner, workflow.RunRecord, workflow.NodeView) {
	memo := workflow.NewRunMemo()
	memo.Set(runID, "planItem", map[string]any{"key": "263", "action": "defer", "title": "修复", "reason": "在途收敛"})
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Memo: memo, Repo: repo, Runs: runs}
	run := workflow.RunRecord{Run: runID, Involved: "Repository/global/core_system_workservice#263"}
	node := workflow.NodeView{Name: "doc-apply", Phase: "Planning", Op: "apply-doc"}
	return r, run, node
}

// defer 项：判决快照落账（kind=defer、继承转发词形——不冒充 LLM 调用）+ 判定稿带计数词形。
func TestDeferItemLandsVerdictSnapshotAndLedger(t *testing.T) {
	repo := newMemPlanRepo()
	sink := &deferSink{}
	r, run, node := deferTestRunner(repo, sink, 27501)
	dec, err := r.runApplyDoc(run, node)
	if err != nil || dec != "defer" {
		t.Fatalf("defer 项应收束 defer: dec=%q err=%v", dec, err)
	}
	if len(sink.snaps) != 1 || sink.snaps[0].Kind != "defer" {
		t.Fatalf("defer 判决快照未落账: %+v", sink.snaps)
	}
	if sink.snaps[0].Provider != "" || !strings.Contains(sink.snaps[0].Model, "继承转发") {
		t.Fatalf("快照词形应明示继承转发不冒充调用: %q/%q", sink.snaps[0].Model, sink.snaps[0].Provider)
	}
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", "inneragent-doc-apply-repository-global-core-system-workservice-263-263")
	if err != nil {
		t.Fatalf("defer 判定稿应在册: %v", err)
	}
	if !strings.Contains(string(obj.Content), "action: defer") || !strings.Contains(string(obj.Content), "deferCount: 1") {
		t.Fatalf("判定稿缺 defer 词形/计数:\n%s", string(obj.Content))
	}
	if len(sink.artifacts) != 1 || sink.artifacts[0].Role != "defer" {
		t.Fatalf("产物应挂 run: %+v", sink.artifacts)
	}
}

// 同一 issue 下一拍再 defer：账累积 +1，「重复搁置第 2 拍」词形落到新 run 的产物摘要。
func TestDeferRepeatRunAccumulatesCount(t *testing.T) {
	repo := newMemPlanRepo()
	sink := &deferSink{}
	r, run, node := deferTestRunner(repo, sink, 27501)
	if _, err := r.runApplyDoc(run, node); err != nil {
		t.Fatalf("首拍 defer 失败: %v", err)
	}
	sink2 := &deferSink{}
	r2, run2, node2 := deferTestRunner(repo, sink2, 27599) // 同锚同项、新 run
	dec, err := r2.runApplyDoc(run2, node2)
	if err != nil || dec != "defer" {
		t.Fatalf("次拍 defer 应收束: %v", err)
	}
	if len(sink2.artifacts) != 1 || !strings.Contains(sink2.artifacts[0].Summary, "重复搁置第 2 拍") {
		t.Fatalf("次拍产物摘要应带累积词形: %+v", sink2.artifacts)
	}
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", "inneragent-defer-ledger-repository-global-core-system-workservice-263-263")
	if err != nil || !strings.Contains(string(obj.Content), "deferCount: 2") || !strings.Contains(string(obj.Content), "run27599") {
		t.Fatalf("defer 账应累积 +1 并留痕双 run: obj=%v err=%v", obj, err)
	}
}

// 同 run 重放：账不重复 +1（判定稿已存在=幂等跳过，计数回读现值）。
func TestDeferReplayLedgerIdempotent(t *testing.T) {
	repo := newMemPlanRepo()
	sink := &deferSink{}
	r, run, node := deferTestRunner(repo, sink, 27501)
	if _, err := r.runApplyDoc(run, node); err != nil {
		t.Fatalf("首拍失败: %v", err)
	}
	if _, err := r.runApplyDoc(run, node); err != nil {
		t.Fatalf("重放应幂等成功: %v", err)
	}
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", "inneragent-defer-ledger-repository-global-core-system-workservice-263-263")
	if err != nil || !strings.Contains(string(obj.Content), "deferCount: 1") || strings.Count(string(obj.Content), "run27501") != 1 {
		t.Fatalf("重放不应重复 +1: obj=%v err=%v", obj, err)
	}
}

// judge 无批可判：defer 收束也留判决快照（此前该路 llmSnapshots=0）。
func TestJudgeEmptyBatchDeferLandsSnapshot(t *testing.T) {
	repo := newMemPlanRepo()
	sink := &deferSink{}
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Runs: sink, Memo: workflow.NewRunMemo()}
	run := workflow.RunRecord{Run: 2762, Workflow: "gh-issue-trigger", Involved: "Workflow/global/gh-issue-trigger"}
	node := workflow.NodeView{Name: "batch-judge", Phase: "Analyzing", Op: "judge-issues-batch"}
	dec, err := r.runJudge(run, node)
	if err != nil || dec != "defer" {
		t.Fatalf("空批应 defer 收束: %v", err)
	}
	if len(sink.snaps) != 1 || sink.snaps[0].Kind != "defer" {
		t.Fatalf("无批可判 defer 快照未落账: %+v", sink.snaps)
	}
}
