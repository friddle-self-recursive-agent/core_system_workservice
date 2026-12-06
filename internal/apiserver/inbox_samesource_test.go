package apiserver

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fakeObjSrc ObjectSource 假仓库（只挂一份待批 Proposal——issue #283 夹具）。
type fakeObjSrc struct{ objs []*repository.Object }

func (f *fakeObjSrc) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	for _, o := range f.objs {
		if o.Kind == kind && (o.Scope == scope || (scope == "" && o.Scope == "global")) && o.Name == name {
			return o, nil
		}
	}
	return nil, repository.ErrNotFound
}
func (f *fakeObjSrc) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	out := []*repository.Object{}
	for _, o := range f.objs {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out, nil
}

// TestInboxApprovalsPendingCountsProposal #283：items 有 1 条 class=Proposal 待批时
// approvals.pending 必须=1（与审批屏同源），不再只数派单批准投影得 0。
func TestInboxApprovalsPendingCountsProposal(t *testing.T) {
	content := "---\napiVersion: core/v1\nkind: Proposal\nmetadata: {name: prop-45, scope: global}\nspec:\n  title: 待批提案\n  status: submitted\n---\n正文\n"
	if _, ok := proposal.Parse([]byte(content)); !ok {
		t.Fatalf("夹具 Proposal 解析失败——词形漂移")
	}
	objs := &fakeObjSrc{objs: []*repository.Object{{Kind: "Proposal", Scope: "global", Name: "prop-45", Content: []byte(content)}}}
	sch := &scheme.Scheme{}
	sync := &flowbind.SyncApprovals{Log: flowbind.NewApprovalLog(nil)}
	ts := httptest.NewServer(New(sch, objs, nil, nil, workflow.NewTriggerHub(nil), nil, nil, nil, nil,
		WithInboxFace(sync)))
	defer ts.Close()
	code, box := get(t, ts, "/v1/inbox")
	if code != 200 {
		t.Fatalf("inbox 应 200，得 %d", code)
	}
	ap, _ := box["approvals"].(map[string]any)
	if ap == nil {
		t.Fatalf("approvals 桶缺席: %v", box)
	}
	if p, _ := ap["pending"].(float64); int(p) != 1 {
		t.Fatalf("#283 approvals.pending=%v（期望 1——items 里的待批 Proposal 同源计数）", ap["pending"])
	}
	_ = time.Now
}
