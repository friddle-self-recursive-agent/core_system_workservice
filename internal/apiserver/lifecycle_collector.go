package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type collectorInput struct{}

const collectorNode = "NodeExecuteOps/global/" + nodeexecute.CollectorIntake

func (l *systemLifecycle) registerCollectorIntake() {
	if l.o.designRunner != nil {
		l.o.designRunner.RegisterBuiltin(nodeexecute.CollectorIntake, "route", l.routeCollector)
	}
}

func (l *systemLifecycle) routeCollector(ctx context.Context, op string, raw json.RawMessage) (json.RawMessage, error) {
	var a struct {
		Run            int64
		Workflow, Node string
	}
	if json.Unmarshal(raw, &a) != nil || a.Run <= 0 || op != "route" || l.o.eventLog == nil {
		return nil, errors.New("采集事件不可用")
	}
	row, ok := findRunForTrace(l.runs, nil, a.Run)
	if !ok || row.Workflow != a.Workflow || row.EventID == "" || row.ParentRun != 0 || row.Status != workflow.RunSuspended || row.SuspendWhy != workflow.SuspendNodeExecute || !slices.ContainsFunc(row.Nodes, func(n workflow.NodeView) bool {
		return n.Name == a.Node && n.Phase == row.Phase && n.Unit == schemelib.NodeUnitNodeExecute && n.NodeExecute == collectorNode && n.Op == op
	}) {
		return nil, errors.New("缺少当前采集阶段的运行身份")
	}
	origin := row
	if row.ReplayOf != 0 {
		origin, ok = findRunForTrace(l.runs, l.o.runStore, row.ReplayOf)
		if !ok || origin.Status != workflow.RunFailed || origin.ReplayOf != 0 || origin.ParentRun != 0 || origin.EventID != row.EventID || origin.Type != row.Type || origin.Involved != row.Involved || origin.Workflow != row.Workflow || origin.WorkflowScope != row.WorkflowScope {
			return nil, errors.New("重放与原始采集运行不一致")
		}
	}
	events, err := l.o.eventLog.QueryEvents(opslog.EventQuery{EventID: origin.EventID, Limit: 2, ShowInfra: true})
	if err != nil || len(events) != 1 {
		return nil, errors.New("无法唯一读取采集事件")
	}
	return l.acceptCollectedEvent(ctx, origin, events[0])
}

func (l *systemLifecycle) acceptCollectedEvent(ctx context.Context, row workflow.RunRecord, ev opslog.EventLog) (json.RawMessage, error) {
	return l.admitObservation(ctx, row, ev, nil)
}

func (l *systemLifecycle) admitObservation(ctx context.Context, row workflow.RunRecord, ev opslog.EventLog, held *report.Spec) (json.RawMessage, error) {
	if ev.Source != "connector" || ev.EventID == "" || ev.EventID != row.EventID || ev.Type != row.Type || ev.Involved != row.Involved || ev.DedupKey != row.DedupKey || row.ParentRun != 0 || row.ReplayOf != 0 || row.Run <= 0 {
		return nil, errors.New("运行和归档事件不匹配")
	}
	p, err := l.sch.CollectorPolicy()
	if err != nil {
		return nil, err
	}
	at := time.Now()
	if held != nil {
		if row.StartedAt.IsZero() || row.StartedAt.After(at) {
			return nil, errors.New("无效采集时间")
		}
		at = row.StartedAt // retention applies at collection; held reports are durable
	}
	o, route, ticket, err := p.VerifyEvent(ev.Note, ev.Involved, ev.Type, ev.DedupKey, "Workflow/"+row.WorkflowScope+"/"+row.Workflow, at)
	if err != nil {
		return nil, err
	}
	source, stamp, err := collectorEvidence(ev.Note, o.At)
	if err != nil {
		return nil, err
	}
	r := lc.Map{"kind": "Collector", "ticket": ticket, "service": o.Service, "env": o.Environment, "namespace": o.Namespace, "source": source, "sourceRef": ev.DedupKey, "rule": o.Rule, "count": o.Count, "frame": o.Frame, "observedAt": stamp, "route": route, "deliveryVerified": false}
	ret := func(decision, reason string) (json.RawMessage, error) {
		if reason != "" {
			r["reason"] = reason
		}
		return json.Marshal(lc.Map{"decision": decision, "result": r})
	}
	prod := p.Environments[o.Environment].Class == "production"
	if prod && route == "ops" {
		r["route"] = "manual"
		return ret("manual", "仅生成生产排查手册")
	}
	ctx = repository.WithDocumentAccess(ctx, "collector-system", func(_, action string) bool { return action == "read" || action == "write" })
	l.mu.Lock()
	defer l.mu.Unlock()
	repo, ok := l.objects.(repository.Repository)
	if !ok {
		return nil, errors.New("报告库只读")
	}
	instances, e := l.objects.List(ctx, schemelib.KindServiceInstance, "")
	if e != nil {
		return nil, e
	}
	inst, e := lc.CollectorOwner(instances, o)
	if e != nil {
		if prod {
			r["route"] = "manual"
			return ret("manual", e.Error())
		}
		return ret("unsupported", e.Error())
	}
	g, e := l.graph(ctx)
	if e != nil {
		return nil, e
	}
	s, e := g.CollectorReport(inst, o, route, ticket, ev.EventID, row.Run)
	if e != nil {
		return ret("unsupported", e.Error())
	}
	r["system"] = s.System
	r["instance"] = s.Source
	if held != nil {
		ref := "Report/global/" + report.NameOf(*held)
		current, exists := report.Object(g.Object(ref))
		if !exists || report.NameOf(current) != report.NameOf(s) || report.NameOf(*held) != report.NameOf(s) || !slices.Equal(s.Evidence, current.Evidence) || !wasHeld(row, current, ref) {
			return nil, errors.New("暂缓报告、实例版本或采集证据不再匹配")
		}
	}
	ref, e := report.Record(ctx, repo, s)
	if e != nil {
		return nil, e
	}
	r["report"] = ref
	g, e = l.graph(ctx)
	if e != nil {
		return nil, e
	}
	sys, ok := g.System(s.System)
	if !ok {
		return nil, errors.New("登记系统已变更")
	}
	// Receipts belong to the original observation. Replays reuse it. A later
	// occurrence joins an open ticket, never an unrelated approved change.
	var previous string
	var seq int64
	for _, prior := range g.Plans {
		if prior.Loop == nil || prior.Loop.System != sys.Name {
			continue
		}
		if slices.Contains(prior.Reports, ref) || (prior.Receipt == sys.Receipt && prior.Target == s.Target && (sys.State == "syncing" || sys.State == "waiting")) {
			if previous == "" || int64(prior.Loop.Sequence) > seq {
				previous = prior.Receipt
				seq = int64(prior.Loop.Sequence)
			}
		}
	}
	if previous != "" {
		r["plan"] = previous
		r["reused"] = true
		return ret("advance", "已关联原计划")
	}
	rule, valid := scheme.SystemRule(sys.State)
	if !valid || !slices.Contains([]string{"plan", "retry"}, rule.OnChange) {
		return ret("held", "保留证据，系统当前状态 "+sys.State+" 不可直接启动新计划")
	}
	if e = g.CheckCollectorPlan(s); e != nil {
		return ret("unsupported", e.Error())
	}
	plan := l.planInput(context.WithValue(ctx, collectorInput{}, true), g, eventbus.Event{Type: schemelib.EventTypeSystemChannel, Source: "collector", Involved: ref, Ref: ref, Revision: s.Revision, Action: "report"})
	name, ok := strings.CutPrefix(plan, "ChangePlan/"+sys.Scope+"/")
	if !ok || name == "" {
		return nil, fmt.Errorf("系统未接收报告 %s: %s", ref, plan)
	}
	obj, e := repo.Get(ctx, schemelib.KindChangePlan, sys.Scope, name)
	if e != nil {
		return nil, e
	}
	actual, e := lc.ReadPlan(obj)
	if e != nil || actual.Loop == nil || actual.Loop.System != s.System || !verifiedCollectorPlan(actual, s, ref) {
		return nil, errors.New("计划与原始报告未能相互核验")
	}
	r["plan"] = plan
	return ret("advance", "已提交系统计划，后续阶段以独立回执为准")
}

// The runbook checks the original observation byte-for-byte. Parsing the
// timestamp is required for routing, but marshaling time.Time can change
// both its offset and precision. Retain the verified event spelling here.
func collectorEvidence(note string, instant time.Time) (string, string, error) {
	var meta struct {
		Source  string
		Finding struct{ ObservedAt string }
	}
	if err := json.Unmarshal([]byte(note), &meta); err != nil {
		return "", "", err
	}
	at, err := time.Parse(time.RFC3339Nano, meta.Finding.ObservedAt)
	if err != nil || !instant.Equal(at) || meta.Source == "" {
		return "", "", errors.New("采集证据与原始事件时间或来源不符")
	}
	return meta.Source, meta.Finding.ObservedAt, nil
}

// A waiting plan has no executable stages. Approval policy gets bound
// when the scheduler promotes it; validate the pending target meanwhile.
func verifiedCollectorPlan(p lc.Plan, s report.Spec, ref string) bool {
	if p.Loop == nil || p.Loop.System != s.System || p.Target != s.Target || !slices.Contains(p.Reports, ref) {
		return false
	}
	if p.Loop.State == "waiting" {
		return len(p.Stages) == 0 && p.Loop.Pending[s.Target] == ref
	}
	return p.Loop.State == "syncing" && p.Loop.Mode == "human" && len(p.Stages) > 0 && len(p.Blockers) == 0
}
