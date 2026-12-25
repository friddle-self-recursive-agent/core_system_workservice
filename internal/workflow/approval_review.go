package workflow

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ApprovalBrief is display policy declared on an approval gate. It grants no
// capabilities and cannot change the transition graph or the selected agent.
type ApprovalBrief struct {
	SourceSystem string `json:"sourceSystem,omitempty"`
	TargetSystem string `json:"targetSystem,omitempty"`
	Action       string `json:"action"`
	Scope        string `json:"scope"`
	Advice       string `json:"advice"`
	Risk         string `json:"risk"`
	ApproveWhen  string `json:"approveWhen"`
	RejectWhen   string `json:"rejectWhen"`
}

type ApprovalReview struct {
	Text    string `json:"text,omitempty"`
	request scheme.PermissionReview
	ApprovalBrief
	Run      int64  `json:"run"`
	Workflow string `json:"workflow"`
	Trigger  string `json:"trigger"`
	Target   string `json:"target"`
	Evidence string `json:"evidence"`
	Ticket   string `json:"ticket,omitempty"`
	Gate     string `json:"gate"`
	Executor string `json:"executor,omitempty"`
	After    string `json:"after"`
	Rejected string `json:"rejected"`
	Complete bool   `json:"complete"`
}

var approvalIdentifier = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._:/#-]{0,159}$`)

func approvalID(s string) string {
	if !approvalIdentifier.MatchString(s) || strings.Contains(s, "://") {
		return ""
	}
	return s
}

func approvalLabel(s string) string {
	if len(s) > 720 || len([]rune(s)) > 180 || strings.ContainsAny(s, "<>") || strings.Contains(strings.ToLower(s), "/approve") || strings.Contains(strings.ToLower(s), "/reject") {
		return ""
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ""
		}
	}
	return strings.TrimSpace(s)
}

// Explicit allowlist: neither arbitrary gate params nor agent text, raw logs
// and tool inputs may become part of a notification or the trace outline.
func gateBriefs(n NodeView) map[string]ApprovalBrief {
	if n.Phase != string(AwaitingApproval) || n.Unit != schemelib.NodeUnitGate {
		return nil
	}
	raw, ok := n.Params["approvalBriefs"]
	if !ok {
		return nil
	}
	data, err := json.Marshal(raw)
	var policies map[string]ApprovalBrief
	if err != nil || len(data) > 32768 || json.Unmarshal(data, &policies) != nil || len(policies) > 32 {
		return nil
	}
	for key, p := range policies {
		if approvalID(key) == "" {
			return nil
		}
		policies[key] = ApprovalBrief{
			SourceSystem: approvalID(p.SourceSystem), TargetSystem: approvalID(p.TargetSystem),
			Action: approvalLabel(p.Action), Scope: approvalLabel(p.Scope), Advice: approvalLabel(p.Advice),
			Risk: approvalLabel(p.Risk), ApproveWhen: approvalLabel(p.ApproveWhen), RejectWhen: approvalLabel(p.RejectWhen),
		}
	}
	return policies
}

func approvalOutline(n NodeView) map[string]any {
	if b := gateBriefs(n); len(b) > 0 {
		return map[string]any{"approvalBriefs": b}
	}
	return nil
}

func approvalNext(edges []TransitionRow, phase, on string) string {
	next := ""
	for _, e := range edges {
		if e.From != phase || e.On != on {
			continue
		}
		if next != "" && next != e.To {
			return ""
		}
		next = e.To
	}
	return next
}

// ReviewForRun projects the same decision into the console and the two
// outbound transports. Never infer a permission request from a fault rule.
func ReviewForRun(run RunRecord) *ApprovalReview {
	if run.Run <= 0 || run.Status != RunSuspended || run.Phase != string(AwaitingApproval) || run.SuspendWhy == SuspendSelfApprove || approvalID(run.Workflow) == "" {
		return nil
	}
	return reviewAtGate(run)
}

// Historical text is read-only. Use the recorded gate, never a later Workflow
// definition or the terminal status to infer what was authorized.
func RecordedApprovalText(run RunRecord, sch *scheme.Scheme) string {
	if run.Run <= 0 || approvalID(run.Workflow) == "" {
		return ""
	}
	for _, n := range run.TraceNodes {
		if n.Phase == string(AwaitingApproval) && n.Unit == schemelib.NodeUnitGate {
			run.Nodes = nil
			v := reviewAtGate(run)
			return sch.RenderPermissionReview(v.request)
		}
	}
	return ""
}

func (v *ApprovalReview) Format(sch *scheme.Scheme) {
	if v != nil {
		v.Text = sch.RenderPermissionReview(v.request)
	}
}

func reviewAtGate(run RunRecord) *ApprovalReview {
	nodes := run.TraceNodes
	if len(nodes) == 0 {
		nodes = run.Nodes
	}
	byPhase := make(map[string]NodeView, len(nodes))
	for _, n := range nodes {
		byPhase[n.Phase] = n
	}
	gate := byPhase[string(AwaitingApproval)]
	v := &ApprovalReview{Run: run.Run, Workflow: run.Workflow, Gate: approvalLabel(gate.Title), Trigger: approvalID(run.Type)}
	if approvalID(run.WorkflowScope) != "" {
		v.Workflow = run.WorkflowScope + "/" + v.Workflow
	}
	rule := v.collectEvidence(run)
	policies := gateBriefs(gate)
	// Legacy outlines did not keep the display policy. Use a live brief only
	// for an unchanged gate. The recorded graph remains the source of effects.
	if len(policies) == 0 && len(run.TraceNodes) > 0 {
		for _, n := range run.Nodes {
			if n.Name == gate.Name && n.Title == gate.Title && n.Op == gate.Op && n.Phase == gate.Phase && n.Unit == gate.Unit {
				policies = gateBriefs(n)
				break
			}
		}
	}
	var ok bool
	if rule != "" {
		v.ApprovalBrief, ok = policies[rule]
	}
	if !ok {
		v.ApprovalBrief = policies["default"]
	}
	phase, on := string(AwaitingApproval), SignalResume
	seen := map[string]bool{phase: true}
	var steps []string
	reached := false
	for len(seen) <= len(nodes) {
		next := approvalNext(run.Transitions, phase, on)
		n, exists := byPhase[next]
		if !exists || seen[next] {
			break
		}
		seen[next] = true
		label := approvalLabel(n.Title)
		if label == "" {
			label = approvalID(n.Op)
		}
		if label == "" {
			label = approvalID(next)
		}
		if label != "" {
			steps = append(steps, label)
		}
		if n.Unit != schemelib.NodeUnitGate {
			v.Executor = approvalID(n.AgentRef)
			v.request.Agent = v.Executor
			if v.Executor == "" {
				v.Executor = approvalID(n.Connector)
			}
			reached = label != "" && n.Unit != "" && (n.Unit != schemelib.NodeUnitAgent || v.Executor != "")
			break
		}
		phase, on = next, EdgeAdvance
	}
	v.After = strings.Join(steps, " → ")
	v.Rejected = approvalID(approvalNext(run.Transitions, string(AwaitingApproval), SignalReject))
	if v.Rejected == string(Failed) {
		v.Rejected = "本次运行结束（Failed）"
	}
	v.Complete = reached && v.Rejected != "" && v.Target != "" && v.Evidence != "" && v.Trigger != "" && v.Gate != "" && v.Action != "" && v.Scope != "" && v.Risk != "" && v.Advice != "" && v.ApproveWhen != "" && v.RejectWhen != ""
	if v.Action == "" {
		v.Action = v.Gate
	}
	if v.Action == "" {
		v.Action = "审批范围待补充"
	}
	if v.request.Agent == "" {
		v.request.Agent = approvalID(run.Agent)
	}
	v.request.Initiator = fmt.Sprintf("%s #%d", v.Workflow, run.Run)
	v.request.SourceSystem = v.SourceSystem
	if v.request.SourceSystem == "" {
		if parts := strings.Split(v.request.Agent, "/"); len(parts) == 3 && parts[0] == "Agent" {
			v.request.SourceSystem = parts[1]
		}
	}
	if scope := approvalID(run.WorkflowScope); scope != "" && scope != "global" && (v.request.SourceSystem == "" || v.request.SourceSystem == "global") {
		v.request.SourceSystem = joinReviewFields(v.request.SourceSystem, "流程所属 "+scope)
	}
	v.request.Task = joinReviewFields(v.Ticket, approvalLabel(run.Title), v.Evidence)
	if v.request.Task == "" {
		v.request.Task = joinReviewFields(v.Trigger, v.Gate)
	}
	v.request.TargetSystem = joinReviewFields(v.TargetSystem, v.Target)
	v.request.Permission = joinReviewFields(v.Action, v.Scope)
	v.Format(nil)
	return v
}

func joinReviewFields(values ...string) string {
	var parts []string
	for _, v := range values {
		if v != "" && (len(parts) == 0 || parts[len(parts)-1] != v) {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " · ")
}

func (v *ApprovalReview) collectEvidence(run RunRecord) string {
	for i := len(run.NodeArtifacts) - 1; i >= 0; i-- {
		a := run.NodeArtifacts[i]
		if a.Kind != schemelib.ArtifactKindNodeResult || (a.Role != "result" && a.Role != "planItem") || len(a.Summary) > 65536 {
			continue
		}
		var c struct {
			Kind, Env, Namespace, Service, Rule, Ticket, Source, SourceRef, ObservedAt string
			Environment, Workload, Event, Project, Branch                              string
			Manual                                                                     bool
			Count                                                                      int
		}
		if json.Unmarshal([]byte(a.Summary), &c) != nil {
			continue
		}
		switch {
		case c.Kind == "Collector" && a.Role == "result":
			if c.SourceRef != "" && c.SourceRef != run.DedupKey {
				return ""
			}
			if c.Count <= 0 || approvalID(c.Env) == "" || approvalID(c.Namespace) == "" || approvalID(c.Service) == "" || approvalID(c.Ticket) == "" || approvalID(c.Rule) == "" {
				return ""
			}
			v.Ticket = c.Ticket
			v.Target = strings.Join([]string{c.Env, c.Namespace, c.Service}, " / ")
			v.Evidence = fmt.Sprintf("%s × %d", c.Rule, c.Count)
			if t, err := time.Parse(time.RFC3339Nano, c.ObservedAt); err == nil {
				v.Evidence += " · " + t.UTC().Format("2006-01-02 15:04:05 UTC")
			}
			if approvalID(c.Source) != "" {
				v.Evidence += " · " + c.Source
			}
			return c.Rule
		case c.Manual && c.Event != "" && c.Event == run.EventID && approvalID(c.Environment) != "" && approvalID(c.Namespace) != "" && approvalID(c.Workload) != "" && approvalID(c.Rule) != "" && approvalID(c.Ticket) != "":
			v.Target = strings.Join([]string{c.Environment, c.Namespace, c.Workload}, " / ")
			v.Ticket = c.Ticket
			v.Evidence = c.Rule
			return c.Rule
		case a.Role == "planItem" && approvalID(c.Service) != "" && strings.HasPrefix(c.Service, "ServiceInstance/"):
			v.Target = c.Service
			if approvalID(c.Project) != "" {
				v.Evidence = "项目 " + c.Project
			}
			if approvalID(c.Branch) != "" {
				v.Evidence = strings.TrimSpace(v.Evidence + " 分支 " + c.Branch)
			}
			return ""
		}
	}
	v.Target = approvalID(run.Involved)
	return ""
}
