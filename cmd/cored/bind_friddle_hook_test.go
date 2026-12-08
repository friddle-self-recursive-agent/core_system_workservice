// bind_friddle_hook_test.go —— issue #345 执行闭环锚测：DocApplied×Proposal/bind-friddle-*
// 的批准/驳回语义（批准=记录裁决→下一拍 judge 按已批 Proposal 转 fix；驳回=回评原因收敛）。
package main

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type bindFriddleRepoStub struct {
	repository.Repository
	obj *repository.Object
}

func (s *bindFriddleRepoStub) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if s.obj != nil && s.obj.Kind == kind && s.obj.Scope == scope && s.obj.Name == name {
		return s.obj, nil
	}
	return nil, repository.ErrNotFound
}

func TestBindFriddleRejectedCommentsReason(t *testing.T) {
	name := approvaldiff.BindFriddleProposalName("core_system_workservice", "336")
	content := approvaldiff.RenderBindFriddleProposal(approvaldiff.BindFriddleMeta{
		Name: name, Status: proposal.StatusRejected, Repo: "core_system_workservice", Issue: "336",
		Involved: "Repository/global/core_system_workservice#336", RulingPoint: "分叉策略",
		DecisionReason: "无需改码，配置层解决",
	})
	var comments []string
	w := &bindFriddleWatcher{
		Repo: &bindFriddleRepoStub{obj: &repository.Object{Kind: "Proposal", Scope: "global", Name: name, Content: []byte(content)}},
		IssueComment: func(_ context.Context, repo, key, body string) error {
			comments = append(comments, repo+"#"+key+" "+body)
			return nil
		},
	}
	action, err := w.handleProposal(context.Background(), name)
	if err != nil || action != "rejected-commented" {
		t.Fatalf("驳回闭环异常: action=%s err=%v", action, err)
	}
	if len(comments) != 1 || !strings.Contains(comments[0], "无需改码，配置层解决") {
		t.Fatalf("驳回原因未回评: %v", comments)
	}
	// 幂等：同一 rv/status 不重复回评。
	if _, err := w.handleProposal(context.Background(), name); err != nil || len(comments) != 1 {
		t.Fatalf("重复消费不应重复回评: %v err=%v", comments, err)
	}
}

func TestBindFriddleApprovedRecordsAndComments(t *testing.T) {
	name := approvaldiff.BindFriddleProposalName("core_system_workservice", "336")
	content := approvaldiff.RenderBindFriddleProposal(approvaldiff.BindFriddleMeta{
		Name: name, Status: proposal.StatusApproved, Repo: "core_system_workservice", Issue: "336",
		Involved: "Repository/global/core_system_workservice#336", RulingPoint: "分叉策略",
		Options: []string{"rebase 远端", "以本地为准强推"},
	})
	var comments []string
	w := &bindFriddleWatcher{
		Repo: &bindFriddleRepoStub{obj: &repository.Object{Kind: "Proposal", Scope: "global", Name: name, Content: []byte(content)}},
		IssueComment: func(_ context.Context, repo, key, body string) error {
			comments = append(comments, body)
			return nil
		},
	}
	action, err := w.handleProposal(context.Background(), name)
	if err != nil || action != "approved-recorded" {
		t.Fatalf("批准闭环异常: action=%s err=%v", action, err)
	}
	if len(comments) != 1 || !strings.Contains(comments[0], "rebase 远端") {
		t.Fatalf("批准回评应携带所选方案: %v", comments)
	}
}
