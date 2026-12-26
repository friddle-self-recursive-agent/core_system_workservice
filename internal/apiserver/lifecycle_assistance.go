package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type assistanceAction struct {
	System       string                  `json:"system"`
	Action       string                  `json:"action"` // depending | resume
	Version      int                     `json:"version,omitempty"`
	Receipt      string                  `json:"receipt,omitempty"`
	Dependencies []assistance.Dependency `json:"dependencies,omitempty"`
}

type assistantReportRequest struct {
	Name          string   `json:"name,omitempty"`
	Target        string   `json:"target"`
	Source        string   `json:"source"`
	Version       int      `json:"version"`
	Status        string   `json:"status,omitempty"`
	Summary       string   `json:"summary"`
	Priority      string   `json:"priority,omitempty"`
	RequestRef    string   `json:"requestRef,omitempty"`
	Evidence      []string `json:"evidence,omitempty"`
	WorkflowScope string   `json:"workflowScope,omitempty"`
}

type editAccessRequest struct {
	System        string `json:"system"`
	Source        string `json:"source,omitempty"`
	WorkflowScope string `json:"workflowScope,omitempty"`
}

// assistantReportPolicy enforces the same permission-aware direct-edit rule
// for AssistantReport writes through POST /v1/apply. A subject with direct
// access never creates a depending dependency from a pending report.
func (l *systemLifecycle) assistantReportPolicy(sub permission.Subject, o *repository.Object) error {
	if o == nil || o.Kind != schemelib.KindAssistantReport {
		return nil
	}
	spec, ok := assistance.Parse(o.Content)
	if !ok || spec.Status != assistance.StatusPending {
		return nil
	}
	if sub.ID() == "anonymous" && sub.User == "" && len(sub.Roles) == 0 && len(sub.Groups) == 0 {
		return nil // programmatic engine writes have no request subject
	}
	g, err := l.graph(repository.WithDocumentAccess(context.Background(), "assistance-policy", func(_, a string) bool { return a == "read" || a == "write" }))
	if err != nil {
		return nil
	}
	if _, exists := g.System(spec.Target); !exists {
		return nil
	}
	workflowScope := spec.WorkflowScope
	if workflowScope == "" {
		workflowScope = sub.Workflow
	}
	decision := assistance.EvaluateAccess(&sub, l.o.perm, spec.Target, g.GroupOf(spec.Target), workflowScope, g.DirectEditSystem(spec.Target))
	if !decision.Direct && g.GroupOf(spec.Target) != "" && g.GroupOf(spec.Target) == g.GroupOf(spec.Source) {
		decision = assistance.AccessDecision{Direct: true, Action: assistance.ActionDirect,
			Reason: "目标与来源系统属于同一系统组 " + g.GroupOf(spec.Target) + "，同组内可直接修改"}
	}
	if decision.Direct {
		return errors.New("无需协助：" + decision.Reason + "；请直接修改，不进入 depending")
	}
	return nil
}

func (l *systemLifecycle) assistanceConfig() scheme.AssistanceConfig {
	cfg := scheme.DefaultAssistanceConfig()
	if l.sch != nil {
		cfg = l.sch.AssistanceOver(cfg)
	}
	return cfg
}

// resolveAssistance updates target systems for pending assistance dependencies
// and releases systems whose dependencies completed. It is deterministic and
// idempotent: repeated calls with no new facts write nothing.
func (l *systemLifecycle) resolveAssistance(ctx context.Context) ([]assistanceAction, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.resolveAssistanceLocked(ctx)
}

func (l *systemLifecycle) resolveAssistanceLocked(ctx context.Context) ([]assistanceAction, error) {
	repo, ok := l.objects.(repository.Repository)
	if !ok {
		return nil, errors.New("对象库不可写")
	}
	g, err := l.graph(ctx)
	if err != nil {
		return nil, errors.New("对象读取失败")
	}
	st := g.AssistanceState()
	if len(st.Cycle) > 0 {
		return nil, fmt.Errorf("协助依赖成环：%s", strings.Join(st.Cycle, " → "))
	}
	var out []assistanceAction
	for _, sys := range g.SortedSystems() {
		if sys.Source != schemelib.KindServiceDesc {
			continue
		}
		deps := st.Pending[sys.Name]
		switch {
		case sys.State == "depending":
			if len(deps) > 0 {
				version := lc.DependencyVersion(deps)
				if sys.AssistVersion == version && slices.Equal(sys.AssistDependsOn, deps) {
					continue // already recorded
				}
				p := g.DependingPlan(sys, deps, version, "assistance")
				l.attachAssistanceReport(ctx, &p, sys, "depending", deps)
				receipt, err := writeAssistancePlan(ctx, repo, &p, sys.Scope, "assistance")
				if err != nil {
					return out, err
				}
				out = append(out, assistanceAction{System: sys.Name, Action: "depending", Version: version, Receipt: receipt, Dependencies: deps})
				continue
			}
			resolved := lc.DependencyVersion(sys.AssistDependsOn)
			if resolved == 0 {
				resolved = sys.AssistVersion
			}
			p := g.ResumeAssistPlan(sys, resolved, "assistance")
			l.attachAssistanceReport(ctx, &p, sys, "resume", sys.AssistDependsOn)
			receipt, err := writeAssistancePlan(ctx, repo, &p, sys.Scope, "assistance")
			if err != nil {
				return out, err
			}
			out = append(out, assistanceAction{System: sys.Name, Action: "resume", Version: p.AssistVersion, Receipt: receipt})
		case sys.State == "insync" || sys.State == "outofsync":
			if len(deps) == 0 {
				continue
			}
			version := lc.DependencyVersion(deps)
			p := g.DependingPlan(sys, deps, version, "assistance")
			l.attachAssistanceReport(ctx, &p, sys, "depending", deps)
			receipt, err := writeAssistancePlan(ctx, repo, &p, sys.Scope, "assistance")
			if err != nil {
				return out, err
			}
			out = append(out, assistanceAction{System: sys.Name, Action: "depending", Version: version, Receipt: receipt, Dependencies: deps})
		}
	}
	return out, nil
}

// attachAssistanceReport records the runtime AssistantReport evidence linked to
// the depending/resume ChangePlan (state changes always have a report).
func (l *systemLifecycle) attachAssistanceReport(ctx context.Context, p *lc.Plan, sys lc.System, action string, deps []assistance.Dependency) {
	if p == nil || p.Loop == nil {
		return
	}
	receipt := lc.ID(p.Record(sys.Scope, 0))
	p.Receipt = receipt
	evidence := make([]string, 0, len(deps))
	source := ""
	for _, d := range deps {
		if d.Report != "" {
			evidence = append(evidence, d.Report)
		}
		if source == "" {
			source = d.System
		}
	}
	summary := fmt.Sprintf("%s：%s", sys.Name, action)
	if len(deps) > 0 {
		summary = fmt.Sprintf("%s %s ← %s（v%d）", sys.Name, action, deps[0].System, lc.DependencyVersion(deps))
	}
	ref := l.recordReport(ctx, report.Spec{
		Type: report.TypeAssistant, System: sys.Name, Target: sys.Root, Source: source,
		Plan: receipt, Loop: p.Loop.State, Action: action, Outcome: action,
		Summary: summary, Evidence: evidence,
	})
	p.Reports = appendUniqueRef(p.Reports, ref)
}

func writeAssistancePlan(ctx context.Context, repo repository.Repository, p *lc.Plan, scope, reason string) (string, error) {
	rec := p.Record(scope, 0)
	receipt := lc.ID(rec)
	p.Receipt = receipt
	if _, _, err := repo.Write(ctx, rec, "system-channel", reason); err != nil {
		return "", errors.New("无法记录系统协助状态")
	}
	return receipt, nil
}

func defaultAssistantReportName(req assistantReportRequest) string {
	base := "assist-" + req.Target + "-" + req.Source + "-v" + fmt.Sprint(req.Version)
	if len(base) > 100 {
		sum := sha256.Sum256([]byte(base))
		base = base[:88] + "-" + hex.EncodeToString(sum[:4])
	}
	return base
}

func (l *systemLifecycle) editAccess(w http.ResponseWriter, r *http.Request) {
	var q editAccessRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&q) != nil || strings.TrimSpace(q.System) == "" {
		writeJSON(w, 400, lc.Map{"error": "需要目标系统"})
		return
	}
	sub := subjectFrom(r, nil)
	if sub == nil || sub.ID() == "anonymous" {
		writeJSON(w, 403, lc.Map{"error": "需要已认证主体"})
		return
	}
	ctx := repository.WithDocumentAccess(r.Context(), sub.ID(), func(_, a string) bool { return a == "read" || a == "write" })
	g, err := l.graph(ctx)
	if err != nil {
		writeJSON(w, 503, lc.Map{"error": "无法读取系统依赖"})
		return
	}
	sys, ok := g.System(q.System)
	if !ok || sys.Source != schemelib.KindServiceDesc {
		writeJSON(w, 404, lc.Map{"error": "未找到目标系统"})
		return
	}
	workflowScope := q.WorkflowScope
	if workflowScope == "" {
		workflowScope = sub.Workflow
	}
	decision := assistance.EvaluateAccess(sub, l.o.perm, q.System, g.GroupOf(q.System), workflowScope, g.DirectEditSystem(q.System))
	if !decision.Direct && q.Source != "" && g.GroupOf(q.System) != "" && g.GroupOf(q.System) == g.GroupOf(q.Source) {
		decision = assistance.AccessDecision{Direct: true, Action: assistance.ActionDirect,
			Reason: "目标与来源系统属于同一系统组 " + g.GroupOf(q.System) + "，同组内可直接修改"}
	}
	writeJSON(w, 200, lc.Map{
		"system": q.System, "system_group": g.GroupOf(q.System), "directEdit": g.DirectEditSystem(q.System),
		"direct": decision.Direct, "action": decision.Action, "reason": decision.Reason,
	})
}

func (l *systemLifecycle) assistantReport(w http.ResponseWriter, r *http.Request) {
	if l.applier == nil {
		writeJSON(w, 405, lc.Map{"error": "当前实例为只读"})
		return
	}
	var req assistantReportRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if dec.Decode(&req) != nil {
		writeJSON(w, 400, lc.Map{"error": "无效的协助报告"})
		return
	}
	req.Target = strings.TrimSpace(req.Target)
	req.Source = strings.TrimSpace(req.Source)
	req.Summary = strings.TrimSpace(req.Summary)
	req.Status = strings.TrimSpace(req.Status)
	if req.Status == "" {
		req.Status = assistance.StatusPending
	}
	if req.Target == "" || req.Source == "" || req.Summary == "" {
		writeJSON(w, 400, lc.Map{"error": "需要 target、source 和 summary"})
		return
	}
	sub := subjectFrom(r, nil)
	if sub == nil || sub.ID() == "anonymous" {
		writeJSON(w, 403, lc.Map{"error": "需要已认证主体"})
		return
	}
	ctx := repository.WithDocumentAccess(r.Context(), sub.ID(), func(_, a string) bool { return a == "read" || a == "write" })
	g, err := l.graph(ctx)
	if err != nil {
		writeJSON(w, 503, lc.Map{"error": "无法读取系统依赖"})
		return
	}
	targetSys, ok := g.System(req.Target)
	if !ok || targetSys.Source != schemelib.KindServiceDesc {
		writeJSON(w, 404, lc.Map{"error": "未找到目标系统 " + req.Target})
		return
	}
	if srcSys, ok := g.System(req.Source); !ok || srcSys.Source != schemelib.KindServiceDesc {
		writeJSON(w, 404, lc.Map{"error": "未找到上报系统 " + req.Source})
		return
	}
	spec := assistance.Spec{
		Target: req.Target, Source: req.Source, Version: req.Version, Status: req.Status,
		Summary: req.Summary, Priority: req.Priority, RequestRef: req.RequestRef,
		Evidence: req.Evidence, WorkflowScope: req.WorkflowScope,
	}
	if err := assistance.ValidateSpec(spec, l.assistanceConfig()); err != nil {
		writeJSON(w, 400, lc.Map{"error": err.Error()})
		return
	}
	workflowScope := req.WorkflowScope
	if workflowScope == "" {
		workflowScope = sub.Workflow
	}
	decision := assistance.EvaluateAccess(sub, l.o.perm, req.Target, g.GroupOf(req.Target), workflowScope, g.DirectEditSystem(req.Target))
	spec.WorkflowScope = workflowScope
	if !decision.Direct && g.GroupOf(req.Target) != "" && g.GroupOf(req.Target) == g.GroupOf(req.Source) {
		decision = assistance.AccessDecision{Direct: true, Action: assistance.ActionDirect,
			Reason: "目标与来源系统属于同一系统组 " + g.GroupOf(req.Target) + "，同组内可直接修改"}
	}
	if decision.Direct && req.Status == assistance.StatusPending {
		writeJSON(w, 409, lc.Map{
			"error":    "无需协助：" + decision.Reason + "；请直接修改，不进入 depending",
			"decision": decision, "system": req.Target,
		})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = defaultAssistantReportName(req)
	}
	obj := assistance.Body(req.Source, name, spec)
	if old, err := l.objects.Get(ctx, schemelib.KindAssistantReport, req.Source, name); err == nil && old != nil {
		obj.ResourceVersion = old.ResourceVersion
	} else if err != nil && !errors.Is(err, repository.ErrNotFound) && !errors.Is(err, repository.ErrNotRegistered) {
		writeJSON(w, 503, lc.Map{"error": "无法读取既有协助报告"})
		return
	}
	res, err := l.applier.Apply(ctx, obj, apply.Options{
		Subject: sub, FieldManager: "assistance:" + sub.ID(), ReasonRef: "assistant-report:" + req.Target,
	})
	if err != nil {
		writeApplyErr(w, err)
		return
	}
	actions, derr := l.resolveAssistance(ctx)
	if derr != nil {
		log.Printf("apiserver: 协助状态更新失败: %v", derr)
	}
	status := lc.SystemStatus{}
	if statuses, serr := lc.Statuses(ctx, l.objects); serr == nil {
		status = statuses[req.Target]
	}
	payload := lc.Map{
		"ok": true, "report": schemelib.KindAssistantReport + "/" + req.Source + "/" + name,
		"request": req, "rv": res.RV, "action": res.Action, "event": res.Event,
		"state": status, "assistActions": actions,
	}
	if derr != nil {
		payload["warning"] = derr.Error()
	}
	writeJSON(w, 200, payload)
}

// recordAssistAutoApproval writes the existing approval ledger row and emits
// the existing ApprovalGranted event when assistance auto-approval applies.
func (l *systemLifecycle) recordAssistAutoApproval(p lc.Plan, index int, rv int64) {
	version := 0
	if p.Loop != nil {
		version = p.Loop.AssistVersion
	}
	id := fmt.Sprintf("assistance:%s:%d", p.Receipt, index)
	row := opslog.ApprovalLog{
		Ts: time.Now(), ApprovalID: id, Obj: p.Receipt, Decision: opslog.DecisionGranted,
		JudgedBy: "cored:assistance", FieldManager: assistance.FieldManagerAuto,
		ResourceVersion: rv, ReasonRef: fmt.Sprintf("%s:v%d", assistance.ReasonRefAuto, version),
	}
	if l.logApproval != nil {
		l.logApproval(row)
	} else if l.o != nil && l.o.approval != nil {
		if err := l.o.approval.AppendApproval(row); err != nil {
			log.Printf("apiserver: 协助自动审批记账失败（账面非权威）: %v", err)
		}
	}
	if l.publisher == nil || l.sch == nil {
		return
	}
	et, err := l.sch.LookupEventType(schemelib.EventTypeApprovalGranted)
	if err != nil {
		return
	}
	pub, ok := l.publisher.(interface {
		PublishAs(eventpub.Request, string) (*eventbus.Event, error)
	})
	if !ok {
		return
	}
	if _, err := pub.PublishAs(eventpub.Request{
		Type: schemelib.EventTypeApprovalGranted, Involved: p.Receipt, DedupKey: "assistance:" + id,
		Level: et.DefaultLevel, Actor: "cored:assistance",
		Note: fmt.Sprintf("assistance auto-approve v%d", version),
	}, eventpub.SourceSystem); err != nil {
		log.Printf("apiserver: 协助自动审批事件未送达（判定结果不变）: %v", err)
	}
}
