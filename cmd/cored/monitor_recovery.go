package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/monitor"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const testOpsWorkflow = "sybran-test-operations"
const testRecoveryWorkflow = "sybran-test-coin-recover"

// Only the original event and the inspect node can select a remedy.
// The later agent response is deliberately excluded from this check.
func recoverySource(ops, parent, sample workflow.RunRecord, event opslog.EventLog, now time.Time) bool {
	if ops.Workflow != testOpsWorkflow || ops.WorkflowScope != monitorScope || ops.Run <= 0 ||
		ops.Type != "sub:plan-item" || ops.ParentRun != parent.Run || parent.Run <= 0 ||
		parent.Workflow != "sybran-service-monitor" || parent.WorkflowScope != monitorScope ||
		parent.ParentRun != 0 || parent.Type != "MetricThreshold" || parent.DedupKey != event.DedupKey ||
		event.Type != parent.Type || event.EventID == "" || ops.EventID != event.EventID ||
		parent.EventID != event.EventID || event.Source != "connector" || event.Involved != monitorService ||
		ops.Involved != monitorService || parent.Involved != monitorService ||
		sample.WorkflowScope != monitorScope || sample.Workflow != monitorWorkflow ||
		sample.Run <= 0 || sample.ParentRun != 0 || sample.Type != "TimerTick" ||
		now.Before(event.Ts) || now.Sub(event.Ts) > 15*time.Minute {
		return false
	}
	var note struct {
		Connector string
		SampleRun int64
		Finding   monitor.Finding
	}
	if json.Unmarshal([]byte(event.Note), &note) != nil || note.Connector != "connectops-elk" || note.SampleRun != sample.Run {
		return false
	}
	f := note.Finding
	if f.Environment != "test" || f.Namespace != "dev" || f.Service != "codie-coin-service" || f.Rule != "rabbitmq-password-rejected" || f.Count < 5 {
		return false
	}
	sum := sha256.Sum256([]byte("elk|test|dev|codie-coin-service|rabbitmq-password-rejected|" + f.Frame))
	if event.DedupKey != fmt.Sprintf("sybran.upstream:%x", sum[:12]) {
		return false
	}
	var verified struct {
		Route, SourceRef, Env, Namespace, Service, Rule, Frame string
		SampleRun                                              int64
		Count                                                  int
	}
	for _, a := range ops.NodeArtifacts {
		if a.Node == "inspect" && a.Kind == "NodeResult" && a.Role == "result" && json.Unmarshal([]byte(a.Summary), &verified) == nil {
			return verified.Route == "test-ops" && verified.SourceRef == event.DedupKey &&
				verified.SampleRun == sample.Run && verified.Env == f.Environment && verified.Namespace == f.Namespace &&
				verified.Service == f.Service && verified.Rule == f.Rule && verified.Count == f.Count && verified.Frame == f.Frame
		}
	}
	return false
}

func (b *nodeExecuteBridge) canRecover(ops workflow.RunRecord) bool {
	if b.runs == nil || ops.EventID == "" || ops.ParentRun <= 0 {
		return false
	}
	event, ok := b.nodeTrigger(ops.EventID)
	if !ok {
		return false
	}
	var note struct{ SampleRun int64 }
	if json.Unmarshal([]byte(event.Note), &note) != nil {
		return false
	}
	parent, ok := b.runs.RunOf(ops.ParentRun)
	if !ok {
		return false
	}
	sample, ok := b.runs.RunOf(note.SampleRun)
	return ok && recoverySource(ops, parent, sample, event, time.Now())
}

func (b *nodeExecuteBridge) routeTestRecovery(ctx context.Context) ([]byte, error) {
	ops, ok := ctx.Value(monitorRunKey{}).(workflow.RunRecord)
	if !ok || ops.WorkflowScope != monitorScope || ops.Workflow != testOpsWorkflow || ops.Run <= 0 {
		return nil, errors.New("test operations workflow required")
	}
	if !b.canRecover(ops) {
		return []byte(`{"decision":"advance","result":{"recovery":"not-applicable"}}`), nil
	}
	return []byte(`{"decision":"recover","result":{"recovery":"verified-test-binding"}}`), nil
}

func (b *nodeExecuteBridge) recoveryEntry(run workflow.RunRecord) bool {
	if run.WorkflowScope != monitorScope || run.Workflow != testRecoveryWorkflow || run.Run <= 0 {
		return false
	}
	if run.Type == "ManualRun" && run.ParentRun == 0 {
		return true
	}
	if run.Type != "sub:plan-item" || run.ParentRun <= 0 || b.runs == nil || run.Involved != monitorService {
		return false
	}
	ops, ok := b.runs.RunOf(run.ParentRun)
	if !ok || ops.EventID != run.EventID || !b.canRecover(ops) {
		return false
	}
	var decision struct{ Recovery string }
	return json.Unmarshal(nodeExecutionOutput(ops, "result"), &decision) == nil && decision.Recovery == "verified-test-binding"
}
