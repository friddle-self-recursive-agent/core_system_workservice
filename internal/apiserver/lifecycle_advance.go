package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type stepRequest struct {
	Ref        string
	Revision   int64
	Step       int
	Retry      bool
	ApproveAll bool
}

// Approval of the remaining stages is one versioned write. Only the normal
// reconciler can consume it, one stage at a time, after the preceding receipt.
func (l *systemLifecycle) advance(w http.ResponseWriter, r *http.Request) {
	if !l.admin(r) || l.applier == nil {
		writeJSON(w, 403, lc.Map{"error": "需要写入权限"})
		return
	}
	var q stepRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&q) != nil || q.Revision < 1 {
		writeJSON(w, 400, lc.Map{"error": "需要计划和版本"})
		return
	}
	out, err := l.progress(l.context(r), subjectFrom(r, nil), q)
	if err != nil {
		writeJSON(w, 409, lc.Map{"error": err.Error()})
		return
	}
	writeJSON(w, 200, out)
}

// A nil subject denotes the internal worker. Only current committed plans
// bearing a systemLoop are eligible. Never sweep historical NeedsReview rows.
func (l *systemLifecycle) progress(ctx context.Context, sub *permission.Subject, q stepRequest) (lc.Map, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	repo, ok := l.objects.(repository.Repository)
	parts := strings.Split(q.Ref, "/")

	if !ok || len(parts) != 3 || parts[0] != schemelib.KindChangePlan {
		return nil, errors.New("无效的变更记录")
	}
	obj, e := repo.Get(ctx, parts[0], parts[1], parts[2])
	if e != nil || obj.ResourceVersion != q.Revision {
		return nil, errors.New("版本已改变，请刷新")
	}
	p, e := lc.ReadPlan(obj)
	if e != nil || len(p.Blockers) > 0 || q.Step < 0 || q.Step >= len(p.Stages) {
		return nil, errors.New("阶段不可执行")
	}
	for i := 0; i < q.Step; i++ {
		if p.Stages[i].State != schemelib.StageStateSucceeded {
			return nil, errors.New("上一步尚未通过")
		}
	}
	step := &p.Stages[q.Step]
	origStepState := step.State
	origLoopState := ""
	if p.Loop != nil {
		origLoopState = p.Loop.State
	}
	if step.State == schemelib.StageStateSucceeded || step.State == schemelib.ChangePhaseBlocked || step.State == schemelib.StageStateFailed && !q.Retry {
		return nil, errors.New("阶段已结束或被阻塞")
	}
	actor := "auto"
	if sub != nil {
		actor = sub.ID()
	} else if p.Loop == nil {
		return nil, errors.New("历史计划不自动执行")
	}
	g, e := l.graph(ctx)
	if e != nil {
		return nil, errors.New("无法核查当前依赖")
	}
	if err := g.StageAllowed(p, *step); err != nil {
		return nil, err
	}
	if wait := p.Loop.RetryDelay(time.Now()); wait > 0 {
		// Only the poll waits. An administrator may still read the plan.
		if sub == nil {
			return nil, nil
		}
		return nil, fmt.Errorf("启动失败后自动重新派发，约 %s 后继续", wait.Round(time.Second))
	}
	if p.Loop != nil && p.Loop.DocumentRevision > 0 && !step.Claimed() && len(p.Loop.Pending) == 0 {
		doc := g.Index[p.Target]
		if doc == nil || doc.Revision != p.Loop.DocumentRevision || doc.Kind != schemelib.KindDoc || doc.Scope != p.Loop.System {
			return nil, errors.New("排队文档版本已改变，请重新核对计划")
		}
	}
	if q.ApproveAll {
		if sub == nil || q.Retry || p.Phase != schemelib.ChangePhaseNeedsReview || p.Loop == nil ||
			len(p.Loop.Pending) != 0 || len(p.Systems) != 1 || p.Systems[0] != p.Loop.System ||
			len(p.Stages)-q.Step < 2 {
			return nil, errors.New("只能审核当前计划中尚未执行的多个阶段")
		}
		for _, st := range p.Stages[q.Step:] {
			if st.System != p.Loop.System || st.Run != 0 || st.Uncertain || st.PreapprovedBy != "" ||
				st.ApprovedBy != "" || st.WaitingFor != "" {
				return nil, errors.New("阶段已处理或不属于当前系统，请刷新")
			}
			if st.State == schemelib.StageStateSyncRequired && st.Kind == schemelib.StageKindDocument && st.Workflow == "" {
				continue
			}
			n := g.Index[st.Workflow]
			if st.State != schemelib.StageStateAwaitingApproval || !g.AcceptsWorkflow(st.System, n) ||
				n.Revision != st.WorkflowRevision || !g.Enabled(n.ID) {
				return nil, errors.New("阶段不可审核或工作流已变更，请重新核对计划")
			}
		}
	}
	if p.Loop != nil && p.Loop.Cycle != nil && !step.Claimed() {
		c := p.Loop.Cycle
		limit, _, configErr := l.cycleConfig(ctx)
		if c.Waiting || configErr != nil || c.Repairs > limit {
			if sub == nil {
				return nil, nil
			}
			if configErr != nil {
				return nil, configErr
			}
			return nil, errors.New("请核对返工预算并等待设计循环启动本轮")
		}
	}
	if p.Delivery != nil && p.Loop != nil && len(p.Loop.Pending) == 0 {
		sys, _ := g.System(step.System)
		if diff := g.DeliveryChanges(p, sys); len(diff) > 0 {
			p.Loop.PendingDiff = diff
			p.Loop.Pending = map[string]string{sys.Root: "delivery-" + lc.Hash(diff)}
			// The running worker can outlive this poll, including on the final stage.
			// Persist the new inputs before returning to wait for its receipt.
			rv, _, err := repo.Write(ctx, p.Record(obj.Scope, q.Revision), "system-channel", p.Receipt)
			if err != nil {
				return nil, err
			}
			q.Revision = rv
			if q.ApproveAll {
				return nil, errors.New("交付输入已改变，未批准任何阶段，请刷新")
			}
		}
	}
	if p.Loop != nil && !step.Claimed() && len(p.Loop.Pending) == 0 {
		if sub == nil && l.o.perm != nil && step.PreapprovedBy == "" && p.Loop.AssistVersion > 0 && l.assistanceConfig().AutoApprove &&
			step.Run == 0 && (step.State == schemelib.StageStateAwaitingApproval || step.State == schemelib.StageStateSyncRequired) {
			step.PreapprovedBy = assistance.AutoApprover
			l.recordAssistAutoApproval(p, q.Step, obj.ResourceVersion)
		}
		mode, level, _ := l.sch.PermissionModeAndAuthLevel()
		if mode == "deny" {
			return nil, errors.New("平台权限策略禁止执行")
		}
		if q.ApproveAll {
			for i := q.Step; i < len(p.Stages); i++ {
				p.Stages[i].PreapprovedBy = actor
			}
			rv, _, err := repo.Write(ctx, p.Record(obj.Scope, q.Revision), "lifecycle:"+actor, p.Receipt)
			return lc.Map{"plan": p, "revision": rv}, err
		}
		if step.PreapprovedBy != "" {
			if sub != nil || l.o.perm == nil || step.Run != 0 ||
				(step.State != schemelib.StageStateAwaitingApproval && step.State != schemelib.StageStateSyncRequired) {
				return nil, errors.New("此阶段已审核，请等待系统按顺序执行")
			}
			actor = step.PreapprovedBy
		} else if sub == nil {
			if l.o.perm == nil || p.Loop.Mode == schemelib.DesignLoopModeHuman || !l.o.perm.CheckMode(permission.Subject{}, p.Loop.System, "apply", permission.ByAgent, permission.ModeAsk, max(level, p.Loop.Level)).Allow {
				return nil, nil
			}
			if p.Loop.Mode == schemelib.DesignLoopModeAgent && step.Workflow != "" {
				actor = "agent"
			}
		}
	}
	reason := ""
	var decision stageDecision
	if p.Delivery != nil && step.State == schemelib.StageStateDispatching {
		id, err := l.dispatchedStage(p, q.Step)
		if err != nil {
			return nil, err
		}
		if id == 0 {
			if sub != nil {
				return nil, errors.New("派发尚无匹配回执，保留仓库占用")
			}
			return nil, nil
		}
		step.Run = id
		step.State = schemelib.StageStateRunning
		rv, _, err := repo.Write(ctx, p.Record(obj.Scope, q.Revision), "system-channel", p.Receipt)
		return lc.Map{"plan": p, "revision": rv}, err
	}
	if step.State == schemelib.StageStateDispatching {
		step.Uncertain = step.Unit != ""
		reason = "上次派发中断，无法确认是否已执行，请核对运行记录再重试"
	} else if step.TrackingRun() {
		step.Uncertain = step.Unit != ""
		reason = fmt.Sprintf("未找到运行 #%d，可能已中断，请核对后重试", step.Run)
		if row, found := findRunForTrace(l.runs, l.o.runStore, step.Run); found {
			step.Uncertain = step.Unit != "" && !workflow.RecoveryReady(row) && !(row.Status == workflow.RunConverged && verifiedDeliveryStage(row, p.Receipt, p.Assignment(q.Step)))
			rejected := l.machineRejection(p, q.Step, row)
			if repair, ok := verificationRepair(p, q.Step, row); rejected && ok {
				step.Uncertain, decision = false, repair
			} else if rejected && p.Loop.Cycle != nil {
				step.Uncertain = false
			} else if row.Status == workflow.RunSuspended || row.Status == workflow.RunFailed {
				decision, e = l.judge(p, q.Step, row)
				if e != nil {
					return nil, e
				}
			}
			if p.Loop != nil && p.Loop.Cycle != nil && step.Kind == schemelib.StageKindVerification &&
				(row.Status == workflow.RunFailed || row.Status == workflow.RunConverged) && decision.action == "" {
				verdict := designOutcome(p, q.Step, row)
				p.Loop.Cycle.Missing = verdict.Missing
				if verdict.Action != "verified" {
					decision = stageDecision{action: stopPlan, reason: fmt.Sprintf("复验 #%d · %s", row.Run, verdict.Reason)}
					if len(verdict.Missing) > 0 {
						decision.reason += " · " + strings.Join(verdict.Missing, "、")
					}
					if verdict.Action == "repair" {
						decision.action = replan
					}
				}
			}
			switch {
			case decision.action == "ask" || decision.action == "inspect":
				waiting := lc.AwaitingRecovery
				if decision.action == "inspect" {
					waiting = lc.AwaitingEvidence
				}
				if p.Loop.Reason == decision.reason && step.State == waiting && p.Phase == waiting {
					return nil, nil
				}
				reason = ""
				step.State = waiting
				p.Loop.Reason = decision.reason
			case decision.action == retryStage:
				reason = ""
				step.State = schemelib.StageStateAwaitingApproval
				p.Loop.Reason = ""
				p.Warnings = append(p.Warnings, decision.reason+"。"+decision.action)
			case decision.action == replan:
				reason = ""
				step.State = schemelib.StageStateFailed
				p.Warnings = append(p.Warnings, decision.reason+"。"+decision.action)
			case decision.action == stopPlan:
				reason = decision.reason
			case row.Status == workflow.RunConverged:
				reason = ""
				step.State = schemelib.StageStateSucceeded
				if a := p.Assignment(q.Step); a != nil && !verifiedDeliveryStage(row, p.Receipt, a) {
					reason = "运行缺少本交付单元的工作区回执"
				}
				if p.Loop != nil && step.Kind == schemelib.StageKindVerification && (row.Verify == nil || !row.Verify.OK || row.Verify.PassChecks == 0) {
					reason = fmt.Sprintf("运行 #%d 缺少通过的验证证据", step.Run)
				} else if a := p.Assignment(q.Step); a != nil && step.Kind == schemelib.StageKindVerification {
					if row.Verify == nil || row.Verify.InputDigest != a.Digest {
						reason = "复验缺少已固定输入的回执"
					} else {
						passed := map[string]bool{}
						for _, f := range row.Verify.Findings {
							if f.Severity == "pass" {
								passed[f.Rule] = true
							}
						}
						if err := a.Verify(row.Verify.Proofs, passed); err != nil {
							reason = err.Error()
						}
					}
				}
			case row.Status == workflow.RunFailed:
				reason = fmt.Sprintf("%s 阶段运行 #%d 失败或已被拒绝", step.Kind, step.Run)
			default:
				if sub == nil {
					return nil, nil
				}
				return nil, errors.New("运行尚未返回终态")
			}
		}
	} else if p.Loop != nil && len(p.Loop.Pending) > 0 {
		// Nothing from the obsolete revision is dispatched below.
	} else if step.Kind == schemelib.StageKindRebind {
		objects, err := g.Rebind(p)
		if err != nil {
			return nil, errors.New(err.Error())
		}
		for _, dryRun := range []bool{true, false} {
			for _, obj := range objects {
				if _, err = l.applier.Apply(apply.WithChangePlan(ctx), obj, apply.Options{DryRun: dryRun, Subject: sub, DesignAck: true, FieldManager: "lifecycle:" + actor, ReasonRef: p.Receipt}); err != nil {
					return nil, errors.New("迁移中断，请核对 " + lc.ID(obj) + " 及已写入版本，原 Provider 仍保留")
				}
			}
		}
		if err = l.emit("ProviderDependencyChanged", p.Target, p.Digest); err != nil {
			p.Warnings = append(p.Warnings, err.Error())
		}
		step.State = schemelib.StageStateSucceeded
	} else {
		if step.Kind == schemelib.StageKindDocument && step.Workflow == "" {
			step.ApprovedBy, step.PreapprovedBy = actor, ""
			batch, ok := l.objects.(lc.Batch)
			sp, e := g.PlanSync(step.System)
			if !ok || e != nil || len(sp.Warnings) > 0 || sp.Apply(ctx, batch, sp.Digest) != nil {
				reason = "同步被阻止，请核对文档差异与写入权限"
			} else {
				step.State = schemelib.StageStateSucceeded
			}
		} else {
			// Wait before reserving a repository or starting an attempt clock.
			if p.Loop != nil {
				scope, err := g.FullSubtree(p.Loop.System)
				if err != nil {
					return nil, err
				}
				if scope != "" {
					if step.Run != 0 || step.State != schemelib.StageStateAwaitingApproval {
						return nil, fmt.Errorf("等待系统 %s 子树的并发名额，请稍后再试", scope)
					}
					wait := "system_capacity/" + scope
					if sub == nil && step.WaitingFor == wait {
						return nil, nil
					}
					step.WaitingFor = wait
					if sub != nil {
						step.PreapprovedBy = actor
					}
					rv, _, err := repo.Write(ctx, p.Record(obj.Scope, q.Revision), "lifecycle:"+actor, p.Digest)
					return lc.Map{"plan": p, "revision": rv}, err
				}
			}
			if holder, err := l.reserveDelivery(ctx, repo, p, q.Step); err != nil {
				return nil, err
			} else if holder != "" {
				if step.WaitingFor != holder {
					step.WaitingFor = holder
					if _, _, err := repo.Write(ctx, p.Record(obj.Scope, q.Revision), "system-channel", p.Receipt); err != nil {
						return nil, err
					}
				}
				if sub != nil {
					return nil, fmt.Errorf("等待仓库释放 · %s", holder)
				}
				return nil, nil
			}
			step.WaitingFor = ""
			step.ApprovedBy, step.PreapprovedBy = actor, ""
			// Persist the claim before the external call. A restart cannot blindly
			// dispatch a second job when its first response went missing.
			step.State = schemelib.StageStateDispatching
			rv, action, e := repo.Write(ctx, p.Record(obj.Scope, q.Revision), "lifecycle:"+actor, p.Digest)
			if e != nil {
				return nil, errors.New("派发版本冲突")
			}
			if action == "noop" {
				return nil, nil
			}
			q.Revision = rv
			if err := l.startStage(ctx, &p, q.Step, g, actor); err != nil {
				reason = err.Error()
			}
		}
	}
	if reason != "" {
		step.State = schemelib.StageStateFailed
		p.Warnings = append(p.Warnings, reason)
	}
	// Recovery, failed attempts and replacement plans require their own decision.
	if reason != "" || decision.action != "" || p.Loop != nil && len(p.Loop.Pending) > 0 {
		for i := range p.Stages {
			p.Stages[i].PreapprovedBy = ""
		}
	}
	p.Phase = schemelib.ChangePhaseNeedsReview
	if step.TrackingRun() {
		p.Phase = step.State
	}
	if step.State == schemelib.StageStateFailed {
		p.Phase = schemelib.ChangePhaseFailed
	}
	if step.State == schemelib.StageStateSucceeded && q.Step == len(p.Stages)-1 {
		p.Phase = schemelib.ChangePhaseCompleted
		if p.Operation == "replace" && len(g.Impact(p.Target)) > 0 {
			p.Phase = schemelib.ChangePhaseNeedsMigration
		}
		if (step.Kind == schemelib.StageKindVerification || p.BindingDigest != "") && p.Phase == schemelib.ChangePhaseCompleted && (p.Loop == nil || len(p.Loop.Pending) == 0) {
			if err := l.emit("ChangeVerified", p.Receipt, p.Digest); err != nil {
				p.Warnings = append(p.Warnings, err.Error())
			}
		}
	}
	if a := p.Loop; a != nil {
		switch {
		case reason != "":
			p.MarkFailed(reason)
		case (len(a.Pending) > 0 || decision.action == replan) && !step.Claimed():
			sys, _ := g.System(a.System)
			// A new revision supersedes the focused review. Keep both the
			// selected input and all deferred items, with newer revisions winning.
			if a.DocumentRevision > 0 && len(a.Pending) > 0 {
				merged := map[string]string{p.Target: p.Ref}
				maps.Copy(merged, a.Deferred)
				maps.Copy(merged, a.Pending)
				a.Pending = merged
			}
			var refs []string
			for k, v := range a.Pending {
				refs = append(refs, k+" @ "+v)
			}
			sort.Strings(refs)
			if len(refs) == 0 {
				refs = []string{sys.Root + " @ " + p.Receipt}
			}
			target := strings.SplitN(refs[0], " @ ", 2)[0]
			for _, v := range refs[1:] {
				if strings.SplitN(v, "/", 2)[0] != strings.SplitN(target, "/", 2)[0] {
					target = sys.Root
					break
				}
			}
			policy := g.SyncFlowPolicy(sys.Name)
			if policy != nil && policy.EnabledPolicy() && len(a.Pending) > 0 && decision.action != replan {
				pending := map[string]string{}
				for k, v := range a.Pending {
					pending[k] = v
				}
				reports := append([]string(nil), p.Reports...)
				if _, err := l.enqueueWaiting(ctx, repo, g, sys, target, "replan-pending", strings.Join(refs, "；"), p.Operation, p.Scheme, pending, refs, reports); err != nil {
					return nil, err
				}
				p.Phase = schemelib.ChangePhaseSuperseded
			} else {
				if a.DocumentRevision > 0 && len(a.Pending) == 0 {
					target = p.Target
				}
				next := g.RevisionPlan(sys, target, strings.Join(refs, "；"), p.Scheme)
				if a.DocumentRevision > 0 && len(a.Pending) == 0 {
					next.Loop.DocumentRevision = a.DocumentRevision
					next.Loop.Deferred = maps.Clone(a.Deferred)
					next.Changes = append([]string(nil), p.Changes...)
				}
				next.Ref = p.Receipt
				next.Loop.Actor = "system-channel"
				next.Loop.ReworkOf = a.ReworkOf
				next.Loop.FailedChecks = a.FailedChecks
				if decision.action == replan && decision.launchFailure {
					// Nothing ran, so there is no attempt to rework from.
					noteLaunchRetry(p, &next, decision.reason)
				} else if decision.action == replan {
					next.Loop.ReworkOf = step.Run
					next.Loop.FailedChecks = decision.failedChecks
					if len(decision.failedChecks) > 0 && !hasRepairStages(next, *step) {
						next.Blockers = append(next.Blockers, "返工计划缺少对应的开发或复验阶段")
					}
					next.Warnings = append(next.Warnings, decision.reason+"。"+decision.action)
				}
				carryCycle(p, &next, decision.action == replan && !decision.launchFailure)
				if len(next.Blockers) > 0 {
					next.MarkFailed(strings.Join(next.Blockers, "；"))
				}
				next.Reports = appendUniqueRef(next.Reports, p.Reports...)
				next.Digest = lc.Hash(next)
				if _, _, err := repo.Write(ctx, next.Record(sys.Scope, 0), "system-channel", p.Receipt); err != nil {
					return nil, err
				}
				p.Phase = schemelib.ChangePhaseSuperseded
			}
		case p.Phase == schemelib.ChangePhaseCompleted:
			if len(a.Deferred) > 0 {
				sys, _ := g.System(a.System)
				refs := pendingChangesFromWaiting(lc.Plan{Loop: &lc.SystemLoop{Pending: a.Deferred}})
				target := sys.Root
				if len(refs) == 1 {
					target, _, _ = strings.Cut(refs[0], " @ ")
				}
				if _, err := l.enqueueWaiting(ctx, repo, g, sys, target, "deferred", p.Receipt, "update", "", a.Deferred, refs, []string{p.Receipt}); err != nil {
					return nil, err
				}
			}
			p.Finish("insync", "")
		}
	}
	// Evidence for every workflow-caused state change: stage reports, verification
	// acceptance/precheck reports and convergence/loop state reports are runtime
	// artifacts attached to the plan (never document status).
	if step.State != origStepState {
		typ := report.TypeStage
		outcome := step.State
		summary := fmt.Sprintf("%s 阶段 %s：%s", step.Kind, step.State, step.System)
		if step.Kind == schemelib.StageKindVerification {
			switch step.State {
			case schemelib.StageStateSucceeded:
				typ = report.TypeAcceptance
				outcome, summary = "passed", fmt.Sprintf("验收通过：%s 运行 #%d", step.System, step.Run)
			case schemelib.StageStateFailed:
				typ = report.TypeAcceptance
				outcome, summary = "failed", fmt.Sprintf("验收未通过：%s 运行 #%d", step.System, step.Run)
			default:
				// Starting/running verification is a stage transition, not a
				// failed acceptance verdict. Only terminal outcomes create the
				// AcceptanceReport so reports do not contradict each other.
				summary = fmt.Sprintf("验收阶段 %s：%s 运行 #%d", step.State, step.System, step.Run)
			}
		}
		if step.State == schemelib.StageStateFailed && reason != "" {
			summary += " · " + reason
		}
		if ref := l.recordReport(ctx, report.Spec{
			Type: typ, System: step.System, Target: step.System, Stage: step.Kind, Action: "stage:" + step.State,
			Run: step.Run, Plan: p.Receipt, Loop: func() string {
				if p.Loop != nil {
					return p.Loop.State
				}
				return ""
			}(), Revision: p.Digest, Outcome: outcome, Summary: summary, Evidence: []string{p.Receipt},
		}); ref != "" {
			p.Reports = appendUniqueRef(p.Reports, ref)
		}
	}
	if p.Loop != nil && p.Loop.State != origLoopState {
		typ := report.TypeState
		if p.Loop.State == "insync" {
			typ = report.TypeConvergence
		}
		if ref := l.recordReport(ctx, report.Spec{
			Type: typ, System: p.Loop.System, Target: p.Target, Action: "state:" + p.Operation,
			Plan: p.Receipt, Loop: p.Loop.State, Revision: p.Digest, Outcome: p.Loop.State,
			Summary: fmt.Sprintf("系统状态 %s → %s", origLoopState, p.Loop.State), Evidence: []string{p.Receipt},
		}); ref != "" {
			p.Reports = appendUniqueRef(p.Reports, ref)
		}
	}
	if p.Phase == schemelib.ChangePhaseCompleted && p.Loop != nil && p.Loop.State == "insync" {
		if ref := l.recordReport(ctx, report.Spec{
			Type: report.TypeConvergence, System: p.Loop.System, Target: p.Target, Action: "converge",
			Plan: p.Receipt, Loop: "insync", Revision: p.Digest, Outcome: "insync",
			Summary: "系统同步收敛（insync）", Evidence: []string{p.Receipt},
		}); ref != "" {
			p.Reports = appendUniqueRef(p.Reports, ref)
		}
	}
	rv, _, err := repo.Write(ctx, p.Record(obj.Scope, q.Revision), "lifecycle:"+actor, p.Digest)
	if err != nil {
		return nil, errors.New("阶段已处理，回执有冲突，请核查运行编号")
	}
	if decision.callID != "" {
		if err := l.o.agentQuestions.MarkResumed(decision.callID, true, ""); err != nil {
			return nil, err
		}
	}
	if p.TaskRef != "" {
		if t, e := repo.Get(ctx, schemelib.KindTask, obj.Scope, obj.Name); e == nil {
			_, _, e = repo.Write(ctx, p.Task(obj.Scope, t.ResourceVersion), "lifecycle:"+actor, p.Receipt)
			if e != nil {
				p.Warnings = append(p.Warnings, "任务回执未更新")
			}
		}
	}
	if p.Phase == schemelib.ChangePhaseCompleted {
		if _, e := l.resolveAssistanceLocked(ctx); e != nil {
			p.Warnings = append(p.Warnings, e.Error())
		}
	}
	return lc.Map{"plan": p, "revision": rv}, nil
}

// noteLaunchRetry carries the automatic replacement of a confirmed launcher
// failure into the next plan: one more counted attempt, after a backoff, so a
// broken launcher cannot spin. judgeExit has already checked the budget.
func noteLaunchRetry(p lc.Plan, next *lc.Plan, reason string) {
	next.Loop.LaunchRetries = p.Loop.LaunchRetries + 1
	if delay, ok := scheme.LaunchRetry(p.Loop.LaunchRetries); ok && delay > 0 {
		next.Loop.RetryAt = time.Now().Add(delay).UTC().Format(time.RFC3339)
	}
	next.Warnings = append(next.Warnings, fmt.Sprintf("%s。第 %d 次自动重新派发", reason, next.Loop.LaunchRetries))
}

func (l *systemLifecycle) startStage(ctx context.Context, p *lc.Plan, index int, g *lc.Graph, actor string) error {
	s := &p.Stages[index]
	if s.Workflow == "" || l.o.manualRun == nil {
		return errors.New("请先绑定可运行的标准工作流并重新生成计划")
	}
	n := g.Index[s.Workflow]
	if !g.AcceptsWorkflow(s.System, n) || n.Revision != s.WorkflowRevision || !g.Enabled(n.ID) {
		return errors.New("工作流已修改或停用，需要重新规划")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	now := time.Now().UTC()
	rec := workflow.TriggerRecord{Type: schemelib.TriggerTypeManualRun, DedupKey: fmt.Sprintf("change:%s:%d:%d", p.Digest, index, s.Run), Source: "manual", Involved: p.Receipt, Level: "info", At: now, ReceivedAt: now, Route: "workflows/" + n.Name, For: "manual", Actor: actor, Note: fmt.Sprintf("%s %s %s → %s (%s)", s.System, s.Kind, p.Target, p.Replacement, p.Receipt)}
	if p.Loop != nil {
		if p.Loop.DocumentRevision > 0 {
			rec.Note += fmt.Sprintf("。仅处理本次审核的文档 %s @ %d。其余排队修订另行审核。", p.Target, p.Loop.DocumentRevision)
		}
		rec.Delivery = p.Assignment(index)
		if p.Delivery != nil && rec.Delivery == nil {
			b, ok := p.Delivery.Binding(s.Workflow, s.Kind)
			if !ok {
				return errors.New("计划缺少固定的工作流输入")
			}
			rec.PlanInputs = &b
		}
		if p.Loop.DocumentRevision > 0 {
			// Bind a read through the worker's normal document ACL. Neither
			// the trigger nor the plan stores a copy of the document body.
			b := rec.PlanInputs
			if rec.Delivery != nil {
				b = &rec.Delivery.Bindings
			}
			doc := g.Object(p.Target)
			if b == nil || doc == nil || doc.Scope != s.System || doc.Kind != schemelib.KindDoc || doc.ResourceVersion != p.Loop.DocumentRevision {
				return errors.New("缺少已审核的文档版本或工作流输入")
			}
			hashes := map[string]string{}
			maps.Copy(hashes, b.Documents)
			hashes[p.Target] = fmt.Sprintf("%x", sha256.Sum256(doc.Content))
			b.Documents = hashes
			b.QueuedDocument = p.Target
		}
		rec.ChangeSystem = s.System
		rec.ChangeStage = s.Kind
		if p.Loop.ReworkOf > 0 {
			rec.Note += fmt.Sprintf("。返工前读取运行 #%d 的节点失败回执，核对最新资料和已执行的副作用", p.Loop.ReworkOf)
		}
		if len(p.Loop.FailedChecks) > 0 {
			rec.Note += "。优先修复并复验 " + strings.Join(p.Loop.FailedChecks, "、")
		}
		if c := p.Loop.Cycle; c != nil {
			rec.Note += "。按验收编号复核 " + strings.Join(c.Checks, "、")
			if len(c.Missing) > 0 {
				rec.Note += "，优先修复 " + strings.Join(c.Missing, "、")
			}
		}
		rec.ChangeApproval = p.Loop.Mode
		rec.ChangeRisk = p.Loop.Risk
		if rec.ChangeApproval == "human" {
			rec.ChangeApproval = "auto"
		} // this stage was approved by the operator
	}
	if p.Loop != nil || n.Scope != "global" || rec.Delivery != nil || rec.PlanInputs != nil {
		rec.ReplayWorkflowScope = n.Scope
	}
	out := l.o.manualRun.StartRunOutcome(rec, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: n.Name})
	if !out.Accepted || out.RunID < 1 {
		if out.Reason == "agent-approval-gate-missing" {
			return errors.New("Agent 审批缺少 AwaitingApproval 节点")
		}
		return errors.New("工作流未受理，请核查预算、授权和去重状态")
	}
	s.Run = out.RunID
	s.State = schemelib.StageStateRunning
	if p != nil {
		typ := report.TypeStage
		summary := fmt.Sprintf("%s 阶段开始：%s 运行 #%d", s.Kind, s.System, s.Run)
		if s.Kind == schemelib.StageKindVerification {
			typ = report.TypePrecheck
			summary = fmt.Sprintf("预验开始：%s 运行 #%d", s.System, s.Run)
		}
		loop := ""
		if p.Loop != nil {
			loop = p.Loop.State
		}
		if ref := l.recordReport(ctx, report.Spec{
			Type: typ, System: s.System, Target: s.Workflow, Stage: s.Kind, Action: "run",
			Run: s.Run, Plan: p.Receipt, Loop: loop, Revision: p.Digest, Outcome: "running",
			Summary: summary, Evidence: []string{p.Receipt},
		}); ref != "" {
			p.Reports = appendUniqueRef(p.Reports, ref)
		}
	}
	return nil
}

func (l *systemLifecycle) follow(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	ctx = repository.WithDocumentAccess(ctx, "system-channel", func(_, a string) bool { return a == "read" || a == "write" })
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := l.reconcile(ctx); err != nil {
				log.Printf("SystemChannel: %v", err)
			}
		}
	}
}
func (l *systemLifecycle) reconcile(ctx context.Context) error {
	// Deterministic admission: promote waiting systems before advancing running
	// plans, so one reconcile tick can admit and dispatch within limits.
	if repo, ok := l.objects.(repository.Repository); ok {
		ctx = repository.WithDocumentAccess(ctx, "scheduler", func(_, a string) bool { return a == "read" || a == "write" })
		l.mu.Lock()
		g, e := l.graph(ctx)
		if e == nil {
			if _, err := l.scheduleWaitingLocked(ctx, repo, g); err != nil {
				log.Printf("SystemChannel: 等待队列调度失败: %v", err)
			}
		}
		l.mu.Unlock()
		if e == nil {
			l.recoverCollectors(ctx, g)
		}
	}
	states, err := lc.Statuses(ctx, l.objects)
	if err != nil {
		return err
	}
	var errs []error
	for _, st := range states {
		if st.State != "syncing" {
			continue
		}
		parts := strings.Split(st.Receipt, "/")
		if len(parts) != 3 {
			continue
		}
		o, err := l.objects.Get(ctx, parts[0], parts[1], parts[2])
		if err != nil {
			errs = append(errs, err)
			continue
		}
		p, err := lc.ReadPlan(o)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if p.Phase == schemelib.ChangePhaseExecuting {
			l.mu.Lock()
			p.MarkFailed("提交中断，请核对回执并重试")
			if repo, ok := l.objects.(repository.Repository); ok {
				_, _, _ = repo.Write(ctx, p.Record(o.Scope, o.ResourceVersion), "system-channel", p.Digest)
			}
			l.mu.Unlock()
			continue
		}
		if p.Loop != nil && p.Loop.Cycle != nil && p.Loop.Cycle.Waiting {
			continue
		}
		for i, s := range p.Stages {
			if s.State == schemelib.StageStateSucceeded {
				continue
			}
			if _, err := l.progress(ctx, nil, stepRequest{Ref: p.Receipt, Revision: o.ResourceVersion, Step: i}); err != nil {
				errs = append(errs, err)
			}
			break
		}
	}
	l.mu.Lock()
	if _, e := l.resolveAssistanceLocked(ctx); e != nil {
		errs = append(errs, e)
	}
	l.mu.Unlock()
	return errors.Join(errs...)
}
