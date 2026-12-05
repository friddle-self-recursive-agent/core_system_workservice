// trace_helpers.go —— #276 approvaldiff → RunLog 节点产物与 issue 关联登记辅助。
// 通过可选能力接口回调 RunLog，避免破坏测试替身契约。
package approvaldiff

import (
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func (r *Runner) recordArtifact(run workflow.RunRecord, node workflow.NodeView, kind, name, role, summary string) {
	if r == nil || r.Runs == nil || strings.TrimSpace(name) == "" {
		return
	}
	if sink, ok := r.Runs.(interface {
		RecordArtifact(runID int64, art workflow.NodeArtifact) bool
	}); ok {
		sink.RecordArtifact(run.Run, workflow.NodeArtifact{
			Node:    node.Name,
			Phase:   node.Phase,
			Kind:    kind,
			Scope:   "global",
			Name:    name,
			Role:    role,
			Summary: summary,
		})
	}
}

func (r *Runner) recordPlanIssues(run workflow.RunRecord, items []planItem) {
	if r == nil || r.Runs == nil || len(items) == 0 {
		return
	}
	sink, ok := r.Runs.(interface {
		RecordIssues(runID int64, issues []workflow.RunIssueRef) bool
	})
	if !ok {
		return
	}
	repo := involvedRepo(run.Involved)
	var refs []workflow.RunIssueRef
	for _, it := range items {
		num, _ := strconv.ParseInt(strings.TrimSpace(it.Key), 10, 64)
		refs = append(refs, workflow.RunIssueRef{
			Repo:     repo,
			Number:   num,
			Key:      it.Key,
			Title:    it.Title,
			Action:   it.Action,
			Involved: it.Involved,
		})
		for _, m := range it.Cluster {
			if m.Key == it.Key {
				continue
			}
			mnum, _ := strconv.ParseInt(strings.TrimSpace(m.Key), 10, 64)
			refs = append(refs, workflow.RunIssueRef{
				Repo:     repo,
				Number:   mnum,
				Key:      m.Key,
				Title:    m.Title,
				Action:   it.Action,
				Involved: m.Involved,
			})
		}
	}
	sink.RecordIssues(run.Run, refs)
}
