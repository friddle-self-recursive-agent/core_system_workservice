package lifecycle

import (
	"errors"
	"fmt"
	"maps"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// A manual waiting -> syncing transition normally rebuilds the whole system.
// Allow an operator to bring just one queued document to human review instead.
// This is not an approval and must not replace an in-flight run or wave gate.
func (g *Graph) selectQueuedDocument(p *Plan, sys System, ref string) error {
	entries := g.activePlans([]string{sys.Name})
	if sys.State != "waiting" || len(entries) != 1 || entries[0].Loop == nil || entries[0].Loop.State != "waiting" ||
		entries[0].Loop.System != sys.Name || entries[0].Operation != "update" || entries[0].Phase != schemelib.ChangePhaseNeedsReview ||
		len(entries[0].Stages) != 0 || len(entries[0].Blockers) != 0 || entries[0].Scheme != "" {
		return errors.New("需要当前系统待处理的普通修订队列")
	}
	entry := entries[0]
	doc := g.Index[ref]
	if _, ok := entry.Loop.Pending[ref]; !ok || doc == nil || doc.Kind != schemelib.KindDoc || doc.Scope != sys.Name || doc.Owner != sys.Name || doc.Managed || doc.Revision < 1 {
		return errors.New("只能选择当前队列内本系统的非受管文档")
	}
	policy := g.SyncFlowPolicy(sys.Name)
	if policy == nil || len(policy.Waves) > 0 || p.Loop.Mode != schemelib.DesignLoopModeHuman || p.Loop.AssistVersion > 0 || len(p.Objects()) != 0 {
		return errors.New("仅支持无波次、人工逐阶段审批的普通同步队列")
	}
	// Match document-specific schemes as in scheduler admission. A special
	// scheme must not be silently replaced with the whole-system default.
	original := g.RevisionPlan(sys, ref, "", "")
	if original.Scheme != p.Scheme || len(original.Blockers) > 0 || original.Loop.Mode != p.Loop.Mode {
		return errors.New("文档变更方案与系统同步不一致，请按原队列处理")
	}
	p.Ref = entry.Receipt
	p.Target = ref
	p.Impact = g.Impact(ref)
	p.Loop.DocumentRevision = doc.Revision
	p.Loop.Deferred = maps.Clone(entry.Loop.Pending)
	delete(p.Loop.Deferred, ref)
	p.Changes = []string{fmt.Sprintf("优先审核 %s @ %d，其余 %d 项另行排队，不在本次审批范围内", ref, doc.Revision, len(p.Loop.Deferred))}
	return nil
}
