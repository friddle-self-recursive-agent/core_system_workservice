package apiserver

import (
	"errors"
	"fmt"
	"strings"

	aq "github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const (
	recoveryPrefix = "system-recovery-"
	replan         = "按最新资料重新派发"
	retryStage     = "确认没有重复执行风险，重试本阶段"
	stopPlan       = "停止并保留失败记录"
)

type exitCloser interface {
	CloseSystemExit(workflow.RunRecord, workflow.SystemExit, []workflow.AgentCLISpawnRecord) (bool, error)
}

func recoveryChoice(rec *aq.Record, answers []aq.AnswerItem) string {
	if len(answers) != 1 || len(rec.Questions) != 1 || answers[0].ID != "recovery" || len(answers[0].Selected) != 1 || answers[0].Custom != "" {
		return ""
	}
	for _, o := range rec.Questions[0].Options {
		if o.Label == answers[0].Selected[0] {
			return o.Label
		}
	}
	return ""
}

// Never infer a successful deployment from process exit. Only a confirmed
// rejection with changed inputs may return to development automatically.
func judgeExit(p lc.Plan, index int, exit workflow.SystemExit) string {
	step := p.Stages[index]
	// A confirmed launcher failure created no session, so nothing ran and
	// nothing was delivered. Replace it from current inputs within the retry
	// budget instead of spending an operator decision.
	if exit.LaunchFailed && !exit.SessionReviewed && p.Loop != nil && p.Loop.Mode != schemelib.DesignLoopModeHuman {
		if _, ok := scheme.LaunchRetry(p.Loop.LaunchRetries); ok {
			return replan
		}
	}
	if exit.SessionReviewed || !exit.Blocked || len(p.Loop.Pending) == 0 || p.Loop.ReworkOf != 0 || p.Loop.Mode == schemelib.DesignLoopModeHuman ||
		(step.Kind != schemelib.StageKindDeployment && step.Kind != schemelib.StageKindVerification) {
		return "ask"
	}
	for _, prev := range p.Stages[:index] {
		if prev.System == step.System && prev.Kind == schemelib.StageKindDevelopment && prev.State == schemelib.StageStateSucceeded && prev.Run > 0 {
			return replan
		}
	}
	return "ask"
}

type stageDecision struct {
	action, reason, callID string
	failedChecks           []string
	launchFailure          bool
}

// Only observe the run claimed by this exact plan and stage. Poll both
// runtime status and archived evidence, including after a controller restart.
func (l *systemLifecycle) judge(p lc.Plan, index int, row workflow.RunRecord) (stageDecision, error) {
	var none stageDecision
	step := p.Stages[index]
	if p.Loop == nil || step.System != p.Loop.System || row.Involved != p.Receipt || row.Run != step.Run ||
		step.Workflow != "Workflow/"+row.WorkflowScope+"/"+row.Workflow ||
		!strings.HasPrefix(row.DedupKey, fmt.Sprintf("change:%s:%d:", p.Digest, index)) {
		return none, nil
	}
	if row.Status == workflow.RunFailed && workflow.QueueRejection(row) {
		return stageDecision{action: stopPlan, reason: fmt.Sprintf("运行 #%d · %s", row.Run, workflow.QueueRejectedReason)}, nil
	}
	var records []workflow.AgentCLISpawnRecord
	if l.o.cliSpawns != nil {
		records = l.o.cliSpawns.State().Records
	}
	exit, ok := workflow.PollSystemExit(row, records)
	if !ok {
		return none, nil
	}
	if row.HasReviewedInputs() && !workflow.RecoveryReady(row) && !((exit.LaunchFailed || exit.SessionReviewed) && step.Unit == "") {
		return stageDecision{action: "inspect", reason: "等待本次执行的退出、工作区解锁和终态回执"}, nil
	}
	if row.Status == workflow.RunSuspended {
		closer, ok := l.runs.(exitCloser)
		if !ok {
			return none, errors.New("无法确认执行器退出，保留原运行")
		}
		if done, err := closer.CloseSystemExit(row, exit, records); !done || err != nil {
			return none, err
		}
	}
	d := stageDecision{action: judgeExit(p, index, exit), reason: fmt.Sprintf("%s #%d · %s · %s", row.Workflow, row.Run, exit.Node, exit.Reason), launchFailure: exit.LaunchFailed}
	store := l.o.agentQuestions
	if store == nil {
		if d.action != "ask" {
			return d, nil
		}
		d.action = stopPlan
		d.reason += "。询问服务不可用，需人工核查"
		return d, nil
	}
	id := fmt.Sprintf("%s%s-%d", recoveryPrefix, p.Digest[:24], row.Run)
	q := store.Get(id)
	if q == nil {
		// A change arriving while a user owns the decision must not turn
		// their outstanding question into an automatic dispatch.
		for _, pending := range store.Pending(0) {
			if pending.Run == row.Run && pending.Workflow == row.Workflow && pending.Node == exit.Node {
				d.action = "ask"
				d.reason += "。等待当前节点的询问得到答复"
				return d, nil
			}
		}
		if d.action != "ask" {
			return d, nil
		}
		options := []aq.QuestionOption{{Label: replan, Description: "重新规划并检查依赖及审批，保留旧运行记录"}}
		if len(p.Loop.Pending) == 0 {
			options = append(options, aq.QuestionOption{Label: retryStage, Description: "先核对原单和发布记录，重试可能重复产生副作用"})
		}
		options = append(options, aq.QuestionOption{Label: stopPlan})
		agent := row.Agent
		for _, n := range row.Nodes {
			if n.Name == exit.Node && n.Phase == row.Phase && n.AgentRef != "" {
				agent = n.AgentRef
				break
			}
		}
		q = &aq.Record{CallID: id, Source: aq.SourceLifecycle, Run: row.Run, Workflow: row.Workflow, Node: exit.Node, Agent: agent, AgentSessionID: exit.Session,
			Questions: []aq.Question{{ID: "recovery", Header: "工作流执行失败", Question: fmt.Sprintf("%s #%d 的 %s 节点已退出。下一步如何处理？", row.Workflow, row.Run, exit.Node),
				Detail: fmt.Sprintf("%s。排队变更 %d 项。请核对本节点的会话与交付回执。", exit.Reason, len(p.Loop.Pending)), Options: options}}}
		q.Plan = p.Receipt
		q.Stage = step.Kind
		q.Attempt = exit.Attempt
		q.Executor = agent
		q.Target = step.Workflow
		q.Action = "恢复工作流"
		if w := row.Worker; w != nil && w.Attempt == exit.Attempt {
			q.Pod = w.Pod
		}
		if err := store.Put(q); err != nil {
			return none, err
		}
	}
	if q.Attempt != "" && q.Attempt != exit.Attempt || q.Source != aq.SourceLifecycle || q.Run != row.Run || q.Workflow != row.Workflow || q.Node != exit.Node {
		return none, errors.New("恢复询问与当前执行记录不匹配")
	}
	if !q.Settled() {
		d.reason += "。正在等待管理员选择恢复操作"
		return d, nil
	}
	d.action = recoveryChoice(q, q.Answers)
	if q.AnsweredBy == "" || d.action == "" {
		return none, errors.New("恢复操作缺少有效的审批人或选项")
	}
	if d.action == retryStage && len(p.Loop.Pending) > 0 {
		d.action = replan
	}
	d.callID = id
	return d, nil
}
