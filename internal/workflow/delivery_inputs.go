package workflow

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
)

// Includes resolved node bindings. The same resolver runs at preview and dispatch.
func ExecutionSpecDigest(view SpecView) string {
	raw, _ := json.Marshal(view)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (run RunRecord) ReviewedInputs() *delivery.Bindings {
	if run.Delivery != nil {
		return &run.Delivery.Bindings
	}
	return run.PlanInputs
}
func (r *RunLog) restoreRunNodes(run *RunRecord) {
	inputs := run.ReviewedInputs()
	if inputs == nil {
		var view SpecView
		if run.WorkflowScope != "" && r.opts.ReviewedSpec != nil {
			view = r.opts.ReviewedSpec(run.WorkflowScope, run.Workflow)
		} else {
			view = r.opts.Specs.ResolveSpec(run.Workflow)
		}
		if req := run.RunRequest; req != nil && req.Stage == "" && (view.WorkflowRevision != req.WorkflowRevision || view.Scope != run.WorkflowScope || view.BindingError != "" || !acceptsRequest(view)) {
			if !IsTerminalRunStatus(run.Status) {
				run.Status, run.SuspendWhy = RunFailed, ""
				histAppend(run, run.Phase, run.Phase, "one-shot-version-mismatch")
				run.History[len(run.History)-1].Note = "恢复失败，原工作流版本或运行绑定不可用，请重新核对意图和上下文"
				persistAppend("restore one-shot", r.opts.Store.AppendRun(runToRow(*run)))
			}
			return
		}
		if run.WorkflowScope != "" && run.WorkflowScope != view.Scope || view.BindingError != "" {
			return
		}
		run.Nodes = view.Nodes
		return
	}
	var view SpecView
	if r.opts.ReviewedSpec != nil {
		view = r.opts.ReviewedSpec(run.WorkflowScope, run.Workflow)
	} else {
		view = r.opts.Specs.ResolveSpec(run.Workflow)
	}
	if ExecutionSpecDigest(view) == inputs.WorkflowDigest {
		run.Nodes = view.Nodes
		return
	}
	// The historical outline identifies the worker. It is insufficient to execute.
	run.Nodes = run.TraceNodes
	if run.Status == RunRunning || run.Status == RunSuspended {
		run.Status, run.SuspendWhy = RunFailed, ""
		histAppend(run, run.Phase, run.Phase, "plan-inputs-changed")
		run.History[len(run.History)-1].Note = "恢复时工作流已偏离确认版本，请核对原执行记录并重新规划"
		persistAppend("restore reviewed plan", r.opts.Store.AppendRun(runToRow(*run)))
	}
}
