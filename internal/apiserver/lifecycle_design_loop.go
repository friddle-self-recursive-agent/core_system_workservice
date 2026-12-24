package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/timersched"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const loopRef = "Workflow/global/" + nodeexecute.DesignLoop
const loopNode = "NodeExecuteOps/global/" + nodeexecute.DesignLoop

func WithDesignLoop(r *nodeexecute.Runner) Option {
	return func(o *options) { o.designRunner = r }
}

// Read the current switch at admission and before each new dispatch. Never
// use caller-supplied node params to grant permission or increase a budget.
func (l *systemLifecycle) cycleConfig(ctx context.Context) (int, int64, error) {
	if l.o.designRunner == nil || l.o.lifecycleCtx == nil || l.applier == nil || !l.sch.ReadAdmitted(schemelib.KindChangePlan) || !l.sch.WorkflowInstalled(nodeexecute.DesignLoop, false) {
		return 0, 0, errors.New("请先安装 workflow-design-loop 并启用 NodeExecute 和系统同步")
	}
	w, err := l.objects.Get(ctx, schemelib.KindWorkflow, "global", nodeexecute.DesignLoop)
	if err != nil || w == nil {
		return 0, 0, errors.New("未安装 " + loopRef)
	}
	var cfg struct {
		Enabled bool
		Phases  []struct {
			Name, Unit, Op string
			Node           string `yaml:"nodeExecute"`
			Params         struct {
				Limit *int `yaml:"maxRepairs"`
			}
		}
	}
	_, timer := timersched.ParseTimerDecl(w.Content)
	if repository.DecodeObjectSpec(w.Content, &cfg) != nil || !cfg.Enabled || !timer {
		return 0, 0, errors.New("请先启用 workflow-design-loop 和定时触发")
	}
	obj, err := l.objects.Get(ctx, schemelib.KindNodeExecuteOps, "global", nodeexecute.DesignLoop)
	var spec nodeexecute.NodeExecuteOps
	if err != nil || obj == nil || repository.DecodeObjectSpec(obj.Content, &spec) != nil || spec.Validate() != nil ||
		spec.Name != nodeexecute.DesignLoop || spec.Implementation.Type != schemelib.NodeExecuteOpsSpecImplementationTypeBuiltin || spec.Remote != nil || spec.Container != nil || !spec.HasOp("reconcile") {
		return 0, 0, errors.New("缺少本机内置执行节点 " + loopNode)
	}
	for _, n := range cfg.Phases {
		if n.Name == "reconcile" && n.Op == "reconcile" && n.Unit == schemelib.NodeUnitNodeExecute && n.Node == loopNode && n.Params.Limit != nil && *n.Params.Limit >= 0 && *n.Params.Limit <= 10 {
			return *n.Params.Limit, w.ResourceVersion, nil
		}
	}
	return 0, 0, errors.New("请检查 reconcile 节点和 maxRepairs（0 到 10）")
}

func checkCyclePlan(p lc.Plan) error {
	if p.Loop == nil || p.Loop.Cycle == nil || p.Loop.Mode == schemelib.DesignLoopModeHuman || len(p.Stages) == 0 || p.Stages[len(p.Stages)-1].Kind != schemelib.StageKindVerification {
		return errors.New("设计循环需要可自动推进的开发和复验阶段，最后一步须为复验")
	}
	developed := map[string]bool{}
	for _, s := range p.Stages {
		if s.System != p.Loop.System || s.Workflow == loopRef {
			return errors.New("不能跨系统或递归调用设计循环")
		}
		if s.Kind == schemelib.StageKindDevelopment {
			developed[s.Unit] = true
		}
		if s.Kind == schemelib.StageKindVerification && !developed[s.Unit] {
			return errors.New("复验必须有对应的开发阶段")
		}
	}
	c := p.Loop.Cycle
	if v := nodeexecute.CheckDesign(nodeexecute.DesignEvidence{Checks: c.Checks, Passed: c.Checks, Verified: true, Limit: c.Limit}); v.Action != "verified" {
		return errors.New(v.Reason)
	}
	if p.Delivery != nil && len(p.Delivery.Units) > 0 {
		for _, key := range c.Checks {
			if !slices.ContainsFunc(p.Delivery.Units, func(u delivery.Unit) bool { return slices.Contains(u.AcceptanceRefs, key) }) {
				return fmt.Errorf("未绑定交付单元的验收编号 %s", key)
			}
		}
	}
	return nil
}

func (l *systemLifecycle) enrollCycle(ctx context.Context, p *lc.Plan, q lc.Request) error {
	if q.Operation != "state" || q.State != "syncing" || p.Loop == nil {
		return errors.New("设计循环只适用于发起同步")
	}
	limit, rev, err := l.cycleConfig(ctx)
	if err != nil {
		return err
	}
	p.Loop.Cycle = &lc.DesignCycle{Checks: q.DesignLoop.Checks, Redeploy: q.DesignLoop.Redeploy, Limit: limit, Waiting: true}
	if err = checkCyclePlan(*p); err != nil {
		return err
	}
	p.Digest = lc.Hash([]any{p.Digest, loopRef, rev, p.Loop.Cycle})
	return nil
}

func (l *systemLifecycle) registerDesignLoop() {
	if l.o.designRunner != nil {
		l.o.designRunner.RegisterBuiltin(nodeexecute.DesignLoop, "reconcile", l.cycleTick)
	}
}

// Only the workflow engine can release a waiting cycle. Inputs are read from
// the latest authorized receipt, never a system name supplied to a node.
func (l *systemLifecycle) cycleTick(ctx context.Context, _ string, raw json.RawMessage) (json.RawMessage, error) {
	var args struct {
		Run            int64
		Workflow, Node string
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	row, ok := findRunForTrace(l.runs, nil, args.Run)
	if !ok || args.Run <= 0 || args.Node != "reconcile" || args.Workflow != nodeexecute.DesignLoop || row.Workflow != args.Workflow || row.WorkflowScope != "global" ||
		row.Involved != loopRef || row.Status != workflow.RunSuspended || row.SuspendWhy != workflow.SuspendNodeExecute || row.ParentRun != 0 || row.ReplayOf != 0 ||
		(row.Type != timersched.TickType && row.Type != schemelib.TriggerTypeManualRun) ||
		!slices.ContainsFunc(row.Nodes, func(n workflow.NodeView) bool {
			return n.Phase == row.Phase && n.Name == args.Node && n.NodeExecute == loopNode && n.Op == "reconcile"
		}) {
		return nil, errors.New("仅受理设计循环自身的定时或手动运行")
	}
	ctx = repository.WithDocumentAccess(ctx, "system-channel", func(_, a string) bool { return a == "read" || a == "write" })
	l.mu.Lock()
	defer l.mu.Unlock()
	var result struct {
		Started int    `json:"started"`
		Active  int    `json:"active"`
		Plan    string `json:"plan,omitempty"`
		Reason  string `json:"reason,omitempty"`
	}
	finish := func(err error) (json.RawMessage, error) {
		d := "advance"
		if err != nil {
			d = "blocked"
			result.Reason = err.Error()
		}
		return json.Marshal(lc.Map{"decision": d, "result": result})
	}
	limit, _, err := l.cycleConfig(ctx)
	if err != nil {
		return finish(err)
	}
	repo, ok := l.objects.(repository.Repository)
	if !ok {
		return finish(errors.New("只读实例"))
	}
	states, err := lc.Statuses(ctx, repo)
	if err != nil {
		return finish(errors.New("无法读取系统状态"))
	}
	for _, state := range states {
		if state.State != "syncing" {
			continue
		}
		key := strings.Split(state.Receipt, "/")
		if len(key) != 3 {
			continue
		}
		o, err := repo.Get(ctx, key[0], key[1], key[2])
		if err != nil {
			return finish(errors.New("无法读取同步计划"))
		}
		p, err := lc.ReadPlan(o)
		if err != nil {
			return finish(err)
		}
		if p.Loop == nil || p.Loop.Cycle == nil || p.Phase == schemelib.ChangePhaseExecuting {
			continue
		}
		result.Active++
		c := p.Loop.Cycle
		if !c.Waiting || c.Tick >= row.Run {
			continue
		}
		if err = checkCyclePlan(p); err != nil {
			return finish(err)
		}
		if c.Repairs > limit {
			return finish(errors.New("返工预算已下调，需重新确认计划"))
		}
		c.Waiting = false
		c.Tick = row.Run
		if _, _, err = repo.Write(ctx, p.Record(o.Scope, o.ResourceVersion), loopRef, p.Receipt); err != nil {
			return finish(errors.New("计划已改变，待下次检查"))
		}
		result.Started++
		result.Plan = p.Receipt
	}
	return finish(nil)
}

// Verify only the run attached to this stage, including its original version
// and assignment. A missing receipt is not a failed check that permits replay.
func designOutcome(p lc.Plan, index int, row workflow.RunRecord) nodeexecute.DesignVerdict {
	c := p.Loop.Cycle
	s := p.Stages[index]
	hold := func(reason string) nodeexecute.DesignVerdict {
		return nodeexecute.DesignVerdict{Action: "hold", Reason: reason}
	}
	if !cycleRunMatches(p, index, row) {
		return hold("复验运行与计划不匹配或已经人工干预")
	}
	v := row.Verify
	if v == nil || v.Unbound != 0 {
		return hold("缺少可用的验收证据")
	}
	if row.Status != workflow.RunConverged && row.Status != workflow.RunFailed {
		return hold("等待复验终态")
	}
	checks := c.Checks
	rejected := confirmedRejection(row)
	if a := p.Assignment(index); a != nil {
		if v.InputDigest != a.Digest || (!rejected && !verifiedDeliveryStage(row, p.Receipt, a)) {
			return hold("复验输入或工作区回执不匹配")
		}
		checks = nil
		for _, id := range a.Unit.AcceptanceRefs {
			for _, key := range a.Acceptance[id].Evidence {
				if !slices.Contains(checks, key) {
					checks = append(checks, key)
				}
			}
		}
	}
	in := nodeexecute.DesignEvidence{Checks: checks, Limit: c.Limit, Repairs: c.Repairs,
		Verified: row.Status == workflow.RunConverged && v.OK && v.ErrorFindings == 0 && v.PassChecks > 0}
	for _, f := range v.Findings {
		switch f.Severity {
		case "pass":
			in.Passed = append(in.Passed, f.Rule)
		case "error":
			in.Failed = append(in.Failed, f.Rule)
		}
	}
	developed, deploy := false, false
	for _, prev := range p.Stages[:index] {
		if prev.State != schemelib.StageStateSucceeded || prev.Uncertain {
			return hold("前置阶段未确认完成")
		}
		if prev.Kind == schemelib.StageKindDevelopment && prev.Unit == s.Unit && prev.Run > 0 {
			developed = true
		}
		if prev.Kind == schemelib.StageKindDeployment {
			deploy = true
		}
	}
	safe := rejected || (row.Status == workflow.RunConverged && v.RejectedAttempt == "") || (!row.HasReviewedInputs() && row.Worker == nil)
	in.CanRework = developed && safe && (c.Redeploy || !deploy) && !v.OK && v.ErrorFindings > 0 && !s.Uncertain && p.Loop.Mode != schemelib.DesignLoopModeHuman
	if v.PassChecks < len(checks) {
		in.Verified = false
	}
	return nodeexecute.CheckDesign(in)
}

func cycleRunMatches(p lc.Plan, index int, row workflow.RunRecord) bool {
	s := p.Stages[index]
	return row.Run == s.Run && s.Run > 0 && row.Involved == p.Receipt && s.Workflow == "Workflow/"+row.WorkflowScope+"/"+row.Workflow &&
		strings.HasPrefix(row.DedupKey, fmt.Sprintf("change:%s:%d:", p.Digest, index)) && row.ParentRun == 0 && row.ReplayOf == 0 && !row.RecoveryIntervened()
}

func confirmedRejection(row workflow.RunRecord) bool {
	return row.Status == workflow.RunFailed && row.Verify != nil && !row.Verify.OK && row.Verify.RejectedAttempt != "" && row.Worker != nil &&
		row.Verify.RejectedAttempt == row.Worker.Attempt && row.Worker.Plan == row.Involved && row.Worker.Run == row.Run &&
		row.Worker.Process == "exited" && row.Worker.WorkspaceLock == "released"
}

func (l *systemLifecycle) machineRejection(p lc.Plan, index int, row workflow.RunRecord) bool {
	if p.Loop == nil || p.Stages[index].Kind != schemelib.StageKindVerification || !cycleRunMatches(p, index, row) || !confirmedRejection(row) {
		return false
	}
	if a := p.Assignment(index); a != nil && (row.Delivery == nil || row.Delivery.Unit.Name != a.Unit.Name || row.Delivery.Digest != a.Digest || row.Delivery.Stage != a.Stage || row.Verify.InputDigest != a.Digest) {
		return false
	}
	if store := l.o.agentQuestions; store != nil {
		if store.Get(fmt.Sprintf("%s%s-%d", recoveryPrefix, p.Digest[:24], row.Run)) != nil {
			return false
		}
		for _, q := range store.Pending(0) {
			if q.Run == row.Run {
				return false
			}
		}
	}
	return true
}

// An ordinary automatic plan can re-enter development once. Explicit design
// cycles own their own redeployment policy and repair budget.
func verificationRepair(p lc.Plan, index int, row workflow.RunRecord) (stageDecision, bool) {
	var none stageDecision
	loop, step, v := p.Loop, p.Stages[index], row.Verify
	if loop == nil || loop.Cycle != nil || loop.ReworkOf != 0 || loop.State != "syncing" ||
		(loop.Mode != "auto" && loop.Mode != schemelib.DesignLoopModeAgent) ||
		step.System != loop.System || step.Kind != schemelib.StageKindVerification ||
		!cycleRunMatches(p, index, row) || !confirmedRejection(row) || !workflow.RecoveryReady(row) ||
		v.Unbound != 0 || v.ErrorFindings < 1 || step.Uncertain {
		return none, false
	}
	developed := false
	for _, prev := range p.Stages[:index] {
		if prev.System != step.System || prev.State != schemelib.StageStateSucceeded || prev.Uncertain {
			return none, false
		}
		if prev.Kind == schemelib.StageKindDevelopment && prev.Unit == step.Unit && prev.Run > 0 {
			developed = true
		}
	}
	var failed []string
	for _, f := range v.Findings {
		if f.Severity == "error" && f.Rule != "" {
			failed = append(failed, f.Rule)
		}
	}
	if !developed || len(failed) != v.ErrorFindings {
		return none, false
	}
	return stageDecision{action: replan, reason: fmt.Sprintf("验证 #%d · %s 失败，交回开发修复 %s", row.Run, row.Worker.Node, strings.Join(failed, "、")), failedChecks: failed}, true
}

func hasRepairStages(p lc.Plan, failed lc.Stage) bool {
	developed := false
	for _, s := range p.Stages {
		if s.System != failed.System || s.Unit != failed.Unit {
			continue
		}
		if s.Kind == schemelib.StageKindDevelopment {
			developed = true
		}
		if s.Kind == schemelib.StageKindVerification {
			return developed
		}
	}
	return false
}

func carryCycle(p lc.Plan, next *lc.Plan, repair bool) {
	if p.Loop == nil || p.Loop.Cycle == nil {
		return
	}
	c := *p.Loop.Cycle
	c.Waiting = true
	if repair {
		c.Repairs++
	}
	next.Loop.Cycle = &c
	if err := checkCyclePlan(*next); err != nil {
		next.Blockers = append(next.Blockers, err.Error())
	}
	if c.Repairs > c.Limit {
		next.Blockers = append(next.Blockers, "已达到自动返工上限")
	}
	if repair && !c.Redeploy && slices.ContainsFunc(next.Stages, func(s lc.Stage) bool { return s.Kind == schemelib.StageKindDeployment }) {
		next.Blockers = append(next.Blockers, "本计划未授权返工后重新部署")
	}
}
