package approvaldiff

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type stubTraceRuns struct {
	artifacts []workflow.NodeArtifact
}

func (s *stubTraceRuns) State() workflow.RunState                                { return workflow.RunState{} }
func (s *stubTraceRuns) InnerDone(int64, string, string)                         {}
func (s *stubTraceRuns) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) {
	return workflow.ChildOutcomeSnapshot{}, false
}
func (s *stubTraceRuns) RecordArtifact(_ int64, art workflow.NodeArtifact) bool {
	s.artifacts = append(s.artifacts, art)
	return true
}

func TestRunJudgeEmptyBatchWritesDeferDecisionArtifact(t *testing.T) {
	repo := newMemPlanRepo()
	runs := &stubTraceRuns{}
	r := &Runner{
		G:    &Generator{Repo: repo, Logf: func(string, ...any) {}},
		Runs: runs,
		Memo: workflow.NewRunMemo(),
	}
	run := workflow.RunRecord{
		Run:      2761,
		Workflow: "gh-issue-trigger",
		Involved: "Workflow/global/gh-issue-trigger",
	}
	node := workflow.NodeView{Name: "batch-judge", Phase: "Analyzing", Op: "judge-issues-batch"}

	dec, err := r.runJudge(run, node)
	if err != nil {
		t.Fatalf("空批 defer 不应返回错误: %v", err)
	}
	if dec != "defer" {
		t.Fatalf("空批应返回 defer，得 %q", dec)
	}
	obj, err := repo.Get(context.Background(), "WorkflowPlan", "global", "plan-run2761")
	if err != nil || obj == nil {
		t.Fatalf("defer 决策节点必须落 WorkflowPlan 判定文档: err=%v", err)
	}
	if !strings.Contains(string(obj.Content), "decision: defer") {
		t.Fatalf("defer 判定文档缺少 decision: defer:\n%s", string(obj.Content))
	}
	if len(runs.artifacts) != 1 || runs.artifacts[0].Role != "defer" || runs.artifacts[0].Name != "plan-run2761" {
		t.Fatalf("defer 产物应同步登记到 RunLog.RecordArtifact: %+v", runs.artifacts)
	}
}

type memPlanRepo struct {
	repository.Repository
	objs map[string]*repository.Object
}

func newMemPlanRepo() *memPlanRepo { return &memPlanRepo{objs: map[string]*repository.Object{}} }

func (m *memPlanRepo) key(k, s, n string) string { return k + "/" + s + "/" + n }
func (m *memPlanRepo) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if o, ok := m.objs[m.key(kind, scope, name)]; ok {
		return o, nil
	}
	return nil, repository.ErrNotFound
}
func (m *memPlanRepo) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	var out []*repository.Object
	for _, o := range m.objs {
		if (kind == "" || o.Kind == kind) && (scope == "" || o.Scope == scope) {
			out = append(out, o)
		}
	}
	return out, nil
}
func (m *memPlanRepo) Write(_ context.Context, obj *repository.Object, _ string, _ string) (int64, string, error) {
	cp := *obj
	cp.ResourceVersion++
	m.objs[m.key(obj.Kind, obj.Scope, obj.Name)] = &cp
	return cp.ResourceVersion, "ok", nil
}
func (m *memPlanRepo) Delete(string, string, string, int64, string, string) (int64, error) {
	return 0, nil
}
func (m *memPlanRepo) Close() error { return nil }
