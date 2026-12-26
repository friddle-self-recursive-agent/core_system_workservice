// Package assistance implements cross-system assistance requests (AssistantReport)
// and the permission-aware direct-edit policy used by the system lifecycle.
//
// A pending report adds a dependency edge target -> source: the target system
// waits for the source system to complete the requested assistance version.
// Versions are monotonic per (target, source) edge, bounded by the configurable
// maxVersion, and resolution is cumulative: a completed version V satisfies all
// pending requests on that edge with version <= V.
package assistance

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const (
	KindAssistantReport = schemelib.KindAssistantReport

	StatusPending   = schemelib.AssistantReportSpecStatusPending
	StatusCompleted = schemelib.AssistantReportSpecStatusCompleted

	FieldManagerAuto = "assistance:auto"
	ReasonRefAuto    = "assistance:auto"
	AutoApprover     = "assistance:auto"
)

// Spec is the typed projection of an AssistantReport spec.
type Spec struct {
	Target        string   `json:"target" yaml:"target"`
	Source        string   `json:"source" yaml:"source"`
	Version       int      `json:"version" yaml:"version"`
	Status        string   `json:"status" yaml:"status"`
	Summary       string   `json:"summary" yaml:"summary"`
	Priority      string   `json:"priority,omitempty" yaml:"priority,omitempty"`
	RequestRef    string   `json:"requestRef,omitempty" yaml:"requestRef,omitempty"`
	Evidence      []string `json:"evidence,omitempty" yaml:"evidence,omitempty"`
	WorkflowScope string   `json:"workflowScope,omitempty" yaml:"workflowScope,omitempty"`
}

// Report is a persisted AssistantReport with its object identity.
type Report struct {
	Name  string `json:"name"`
	Scope string `json:"scope"`
	Ref   string `json:"ref"`
	Spec
}

// Dependency is one pending assistance edge on a target system.
type Dependency struct {
	System  string `json:"system"`
	Version int    `json:"version"`
	Report  string `json:"report,omitempty"`
}

type reportDoc struct {
	Metadata struct {
		Name  string `yaml:"name"`
		Scope string `yaml:"scope"`
	} `yaml:"metadata"`
	Spec Spec `yaml:"spec"`
}

// Parse extracts the report spec from raw YAML content. Reports without a
// target/source/status are not accepted as assistance intents.
func Parse(raw []byte) (Spec, bool) {
	var doc reportDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return Spec{}, false
	}
	s := doc.Spec
	s.Target = strings.TrimSpace(s.Target)
	s.Source = strings.TrimSpace(s.Source)
	s.Status = strings.TrimSpace(s.Status)
	s.Summary = strings.TrimSpace(s.Summary)
	s.Priority = strings.TrimSpace(s.Priority)
	s.RequestRef = strings.TrimSpace(s.RequestRef)
	s.WorkflowScope = strings.TrimSpace(s.WorkflowScope)
	if s.Target == "" || s.Source == "" || s.Status == "" {
		return s, false
	}
	return s, true
}

// ParseObject projects a repository object into a Report.
func ParseObject(o *repository.Object) (Report, bool) {
	if o == nil || o.Kind != KindAssistantReport {
		return Report{}, false
	}
	spec, ok := Parse(o.Content)
	if !ok {
		return Report{}, false
	}
	return Report{Name: o.Name, Scope: o.Scope, Ref: KindAssistantReport + "/" + o.Scope + "/" + o.Name, Spec: spec}, true
}

// Body builds a persisted AssistantReport object.
func Body(scope, name string, spec Spec) *repository.Object {
	doc := map[string]any{
		schemelib.EnvelopeFieldApiVersion: "core/v1",
		schemelib.EnvelopeFieldKind:       KindAssistantReport,
		schemelib.EnvelopeFieldMetadata:   map[string]any{"scope": scope, "name": name},
		schemelib.EnvelopeFieldSpec:       spec,
	}
	raw, _ := yaml.Marshal(doc)
	return &repository.Object{Kind: KindAssistantReport, Scope: scope, Name: name, Content: raw}
}

var slug = regexp.MustCompile(`^[a-z0-9]([a-z0-9_.-]{0,110}[a-z0-9])?$`)

// ValidateSpec validates local fields and the configured maximum version.
func ValidateSpec(spec Spec, cfg scheme.AssistanceConfig) error {
	spec.Target = strings.TrimSpace(spec.Target)
	spec.Source = strings.TrimSpace(spec.Source)
	if !slug.MatchString(spec.Target) {
		return errors.New("协助目标系统名无效")
	}
	if !slug.MatchString(spec.Source) {
		return errors.New("协助上报系统名无效")
	}
	if spec.Target == spec.Source {
		return errors.New("协助目标与上报系统不能相同")
	}
	if spec.Version < 1 {
		return errors.New("协助版本必须是正整数")
	}
	if cfg.MaxVersion > 0 && spec.Version > cfg.MaxVersion {
		return fmt.Errorf("协助版本 %d 超过上限 %d（可在 scheme spec.runtime.assistance.maxVersion 调整）", spec.Version, cfg.MaxVersion)
	}
	if spec.Status != StatusPending && spec.Status != StatusCompleted {
		return fmt.Errorf("协助报告状态 %q 不在 pending|completed", spec.Status)
	}
	if strings.TrimSpace(spec.Summary) == "" {
		return errors.New("协助报告需要摘要 summary")
	}
	switch spec.Priority {
	case "", "low", "normal", "high", "critical":
	default:
		return fmt.Errorf("协助优先级 %q 不在 low|normal|high|critical", spec.Priority)
	}
	return nil
}

// FindCycle returns one deterministic dependency cycle in target -> source
// edges, if any. The returned path repeats the starting node at the end.
func FindCycle(edges map[string][]string) []string {
	nodes := make([]string, 0, len(edges))
	for n := range edges {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	state := map[string]int{} // 0 unvisited, 1 active, 2 done
	var stack []string
	var visit func(string) []string
	visit = func(n string) []string {
		state[n] = 1
		stack = append(stack, n)
		next := append([]string(nil), edges[n]...)
		sort.Strings(next)
		for _, m := range next {
			switch state[m] {
			case 1:
				i := slices.Index(stack, m)
				if i < 0 {
					i = 0
				}
				cyc := append([]string(nil), stack[i:]...)
				return append(cyc, m)
			case 0:
				if cyc := visit(m); len(cyc) > 0 {
					return cyc
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[n] = 2
		return nil
	}
	for _, n := range nodes {
		if state[n] == 0 {
			if cyc := visit(n); len(cyc) > 0 {
				return cyc
			}
		}
	}
	return nil
}

func edgeKey(scope, name string) string { return scope + "/" + name }

// ValidateReport checks a candidate report against existing reports: version
// monotonicity per (target, source) edge and dependency-cycle prevention.
func ValidateReport(existing []Report, candidate Report) error {
	key := edgeKey(candidate.Scope, candidate.Name)
	maxVersion := 0
	var edges = map[string][]string{}
	for _, r := range existing {
		sameObject := edgeKey(r.Scope, r.Name) == key
		sameEdge := r.Target == candidate.Target && r.Source == candidate.Source
		if sameObject && sameEdge && r.Version == candidate.Version && r.Status == candidate.Status {
			continue // idempotent re-apply of the same request version
		}
		if sameEdge && r.Version > maxVersion {
			maxVersion = r.Version
		}
		if r.Status == StatusPending && !(sameObject && sameEdge) {
			if r.Target != r.Source {
				edges[r.Target] = append(edges[r.Target], r.Source)
			}
		}
	}
	if candidate.Status == StatusPending {
		if candidate.Version <= maxVersion {
			return fmt.Errorf("协助版本必须按依赖边严格递增：%s ← %s 已有版本 %d，本次版本 %d", candidate.Target, candidate.Source, maxVersion, candidate.Version)
		}
		if candidate.Target != candidate.Source {
			edges[candidate.Target] = append(edges[candidate.Target], candidate.Source)
		}
		if cycle := FindCycle(edges); len(cycle) > 0 {
			return fmt.Errorf("协助依赖成环：%s", strings.Join(cycle, " → "))
		}
	}
	return nil
}

// State is the deterministic projection of all persisted reports and completed
// versioned runs.
type State struct {
	CompletedPlans map[string]int            `json:"completedPlans,omitempty"`
	CompletedEdges map[string]map[string]int `json:"completedEdges,omitempty"`
	Pending        map[string][]Dependency   `json:"pending,omitempty"`
	Obligations    map[string]int            `json:"obligations,omitempty"`
	Cycle          []string                  `json:"cycle,omitempty"`
}

// Resolve computes pending dependencies and cycles. skip, when non-nil, drops
// reports that are directly allowed (for example systems sharing a system tree scope).
func Resolve(reports []Report, completedPlans map[string]int, skip func(Report) bool) State {
	st := State{CompletedPlans: map[string]int{}, CompletedEdges: map[string]map[string]int{}, Pending: map[string][]Dependency{}, Obligations: map[string]int{}}
	for k, v := range completedPlans {
		if v > 0 {
			st.CompletedPlans[k] = v
		}
	}
	active := make([]Report, 0, len(reports))
	for _, r := range reports {
		if skip != nil && skip(r) {
			continue
		}
		active = append(active, r)
	}
	for _, r := range active {
		if r.Status != StatusCompleted {
			continue
		}
		m := st.CompletedEdges[r.Target]
		if m == nil {
			m = map[string]int{}
			st.CompletedEdges[r.Target] = m
		}
		if r.Version > m[r.Source] {
			m[r.Source] = r.Version
		}
	}
	type candidate struct {
		version int
		report  string
	}
	best := map[string]map[string]candidate{} // target -> source -> best pending
	for _, r := range active {
		if r.Status != StatusPending || r.Target == r.Source {
			continue
		}
		done := st.CompletedPlans[r.Source]
		if edge := st.CompletedEdges[r.Target][r.Source]; edge > done {
			done = edge
		}
		if r.Version <= done {
			continue // cumulative completion satisfies lower/equal versions
		}
		bySource := best[r.Target]
		if bySource == nil {
			bySource = map[string]candidate{}
			best[r.Target] = bySource
		}
		if cur, ok := bySource[r.Source]; !ok || r.Version > cur.version || (r.Version == cur.version && r.Ref < cur.report) {
			bySource[r.Source] = candidate{version: r.Version, report: r.Ref}
		}
	}
	edges := map[string][]string{}
	for target, bySource := range best {
		sources := make([]string, 0, len(bySource))
		for source := range bySource {
			sources = append(sources, source)
		}
		sort.Strings(sources)
		for _, source := range sources {
			c := bySource[source]
			st.Pending[target] = append(st.Pending[target], Dependency{System: source, Version: c.version, Report: c.report})
			if c.version > st.Obligations[source] {
				st.Obligations[source] = c.version
			}
			edges[target] = append(edges[target], source)
		}
	}
	st.Cycle = FindCycle(edges)
	return st
}

// Reader is the object read face used by the apply validator.
type Reader interface {
	List(ctx context.Context, kind, scope string) ([]*repository.Object, error)
}

// LoadReports reads every persisted AssistantReport.
func LoadReports(ctx context.Context, src Reader) ([]Report, error) {
	if src == nil {
		return nil, nil
	}
	rows, err := src.List(ctx, KindAssistantReport, "")
	if err != nil {
		if errors.Is(err, repository.ErrNotRegistered) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]Report, 0, len(rows))
	for _, o := range rows {
		if r, ok := ParseObject(o); ok {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ref < out[j].Ref })
	return out, nil
}

// Validator returns the apply spec-semantics validator for AssistantReport.
// It enforces field validity, the configured maximum version, monotonic
// per-edge versions, and rejects dependency cycles.
func Validator(src Reader, sch *scheme.Scheme) func([]byte) error {
	return func(raw []byte) error {
		var doc reportDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("AssistantReport 无法解析: %w", err)
		}
		spec, ok := Parse(raw)
		if !ok {
			return errors.New("AssistantReport 缺少 target、source 或 status")
		}
		cfg := scheme.DefaultAssistanceConfig()
		if sch != nil {
			cfg = sch.AssistanceConfig()
		}
		if err := ValidateSpec(spec, cfg); err != nil {
			return err
		}
		if src == nil {
			return nil
		}
		existing, err := LoadReports(context.Background(), src)
		if err != nil {
			return fmt.Errorf("无法读取既有协助报告: %w", err)
		}
		name := doc.Metadata.Name
		scope := doc.Metadata.Scope
		return ValidateReport(existing, Report{Name: name, Scope: scope, Spec: spec})
	}
}

// DirectEdit reads the ServiceDesc spec.directEdit opt-in flag. Default false.
func DirectEdit(raw []byte) bool {
	var doc struct {
		Spec struct {
			DirectEdit bool `yaml:"directEdit"`
		} `yaml:"spec"`
	}
	_ = yaml.Unmarshal(raw, &doc)
	return doc.Spec.DirectEdit
}

// AccessDecision is the permission-aware cross-system edit policy result.
type AccessDecision struct {
	Direct     bool   `json:"direct"`
	Action     string `json:"action"`
	Reason     string `json:"reason"`
	DirectEdit bool   `json:"directEdit,omitempty"`
}

const (
	ActionDirect   = "direct"
	ActionProposal = "proposal"
)

func workflowScopeName(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "Workflow/") || strings.HasPrefix(v, "workflow/") {
		parts := strings.Split(v, "/")
		if len(parts) >= 3 {
			return parts[1]
		}
	}
	return v
}

// WorkflowCovers reports whether a workflow declared at a system scope covers
// the target system. The workflow scope must be the target system itself or
// one of its ancestors.
func WorkflowCovers(workflowScope string, scopes []string) bool {
	scope := workflowScopeName(workflowScope)
	return scope != "" && slices.Contains(scopes, scope)
}

// EvaluateAccess decides whether a requester may modify target directly.
// Permission grants on the target system or any of its ancestor systems cover
// the whole subtree, a workflow bound at one of those system scopes covers the
// target, and the ServiceDesc directEdit exception allows direct edits.
// Otherwise a Proposal/AssistantReport is required.
func EvaluateAccess(sub *permission.Subject, perm *permission.System, target string, scopes []string, workflowScope string, directEdit bool) AccessDecision {
	if directEdit && target != "" {
		return AccessDecision{Direct: true, Action: ActionDirect, DirectEdit: true,
			Reason: fmt.Sprintf("目标系统 %s 声明 directEdit，按框架/共享库例外允许直接修改", target)}
	}
	if sub != nil && perm != nil {
		for i, scope := range scopes {
			if scope == "" {
				continue
			}
			if err := perm.Check(*sub, "systems/"+scope, "write", permission.ByRole); err == nil {
				if scope == target || i == 0 {
					return AccessDecision{Direct: true, Action: ActionDirect,
						Reason: fmt.Sprintf("主体拥有系统 %s 的写权限，可直接修改", target)}
				}
				return AccessDecision{Direct: true, Action: ActionDirect,
					Reason: fmt.Sprintf("主体拥有上级系统 %s 的写权限，覆盖子树内的系统 %s，可直接修改", scope, target)}
			}
		}
	}
	if WorkflowCovers(workflowScope, scopes) {
		return AccessDecision{Direct: true, Action: ActionDirect,
			Reason: fmt.Sprintf("工作流作用域覆盖目标系统 %s，可直接修改", target)}
	}
	scope := target
	if len(scopes) > 1 {
		scope += "（上级 " + strings.Join(scopes[1:], " → ") + "）"
	}
	return AccessDecision{Action: ActionProposal,
		Reason: fmt.Sprintf("当前主体没有系统 %s 的直接修改权限；请提交 Proposal 或 AssistantReport 请求协助", scope)}
}
