// issue_repo_test.go —— timer 触发的 gh-issue-trigger run 必须按 workflow 声明解析 issue 仓库。
//
// 现场（2026-12-04）：每小时 timer run 的 involved=Workflow/global/gh-issue-trigger，
// 旧 issueBatch 取 involved 末段当仓库名 → connectops-gh 拿 "gh-issue-trigger" 查 GitHub
// 必 404 → issue-fetch items=0 → judge 每小时「issue 批缺席」挂起/失败。
package approvaldiff

import (
	"context"
	"errors"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const issueRepoWorkflowYAML = `apiVersion: core/v1
kind: Workflow
metadata: {name: gh-issue-trigger, scope: global}
spec:
  phases:
    - {name: gh-issue-fetch, phase: Idle, unit: connectops, connector: connectops-gh, op: issue-list, params: {repo: core_system_workservice, state: open}}
    - {name: batch-judge, phase: Analyzing, unit: agent, executor: inner, op: judge-issues-batch}
`

type issueRepoFakeRepo struct{ obj *repository.Object }

func (f *issueRepoFakeRepo) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if f.obj != nil && f.obj.Kind == kind && f.obj.Scope == scope && f.obj.Name == name {
		return f.obj, nil
	}
	return nil, repository.ErrNotFound
}
func (f *issueRepoFakeRepo) List(context.Context, string, string) ([]*repository.Object, error) {
	return nil, nil
}
func (f *issueRepoFakeRepo) Write(context.Context, *repository.Object, string, string) (int64, string, error) {
	return 0, "", errors.New("只读假库")
}
func (f *issueRepoFakeRepo) Watch(context.Context) (<-chan string, error) { return nil, nil }
func (f *issueRepoFakeRepo) Close() error                                 { return nil }

func TestIssueRepoCandidatesTimerRun(t *testing.T) {
	repo := &issueRepoFakeRepo{obj: &repository.Object{
		Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger",
		Content: []byte(issueRepoWorkflowYAML),
	}}
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Repo: repo}
	ctx := context.Background()

	// timer run：involved 是 workflow 键——仓库名只能从声明的 issue-list 节点取。
	timer := workflow.RunRecord{Run: 11005, Workflow: "gh-issue-trigger",
		Involved: "Workflow/global/gh-issue-trigger"}
	got := r.issueRepoCandidates(ctx, timer)
	if len(got) != 1 || got[0] != "core_system_workservice" {
		t.Fatalf("timer run 应按 workflow 声明解析仓库，得 %v", got)
	}

	// 事件驱动 run：involved 是 Repository 键——沿用末段（不依赖声明面在场）。
	event := workflow.RunRecord{Run: 7, Involved: "Repository/global/core_system_workservice"}
	got = r.issueRepoCandidates(ctx, event)
	if len(got) != 1 || got[0] != "core_system_workservice" {
		t.Fatalf("event run 应取 involved 末段，得 %v", got)
	}

	// 声明与对象都不在册：诚实退化到 involved 末段，不静默返回空（缺口可见）。
	bare := &Runner{G: &Generator{Logf: func(string, ...any) {}}}
	got = bare.issueRepoCandidates(ctx, event)
	if len(got) != 1 || got[0] != "core_system_workservice" {
		t.Fatalf("无声明退化异常: %v", got)
	}
}
