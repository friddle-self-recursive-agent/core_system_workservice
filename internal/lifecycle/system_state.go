package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// The latest lifecycle receipt is the state authority. Historical responses
// and user-editable declarations cannot change an active plan's outcome.
type SystemStatus struct {
	WaitingFor      string                  `json:"waitingFor,omitempty"`
	Preapproved     bool                    `json:"preapproved,omitempty"`
	PlanPhase       string                  `json:"planPhase,omitempty"`
	StageKind       string                  `json:"stageKind,omitempty"`
	StageState      string                  `json:"stageState,omitempty"`
	StageRun        int64                   `json:"stageRun,omitempty"`
	State           string                  `json:"state,omitempty"`
	Reason          string                  `json:"reason,omitempty"`
	Sequence        int64                   `json:"sequence,omitempty"`
	Receipt         string                  `json:"stateReceipt,omitempty"`
	Legacy          bool                    `json:"legacy,omitempty"`
	AssistVersion   int                     `json:"assistVersion,omitempty"`
	AssistDependsOn []assistance.Dependency `json:"assistDependsOn,omitempty"`
	Environments    []EnvironmentStatus     `json:"environments,omitempty"`
	Wave            string                  `json:"wave,omitempty"`
	QueuePosition   int                     `json:"queuePosition,omitempty"`
	QueuedRevisions int                     `json:"queuedRevisions,omitempty"`
	LatestRevision  string                  `json:"latestRevision,omitempty"`
}
type DesignCycle struct {
	Checks   []string `json:"checks"`
	Redeploy bool     `json:"redeploy,omitempty"`
	Limit    int      `json:"maxRepairs" yaml:"maxRepairs"`
	Repairs  int      `json:"repairs"`
	Waiting  bool     `json:"waiting"`
	Tick     int64    `json:"tick,omitempty"`
	Missing  []string `json:"missing,omitempty"`
}

type SystemLoop struct {
	// Manual admission of one queued document pins its version. Deferred
	// inputs are not part of this review and cannot invalidate its stages.
	DocumentRevision int64             `json:"documentRevision,omitempty" yaml:"documentRevision,omitempty"`
	Deferred         map[string]string `json:"deferred,omitempty" yaml:"deferred,omitempty"`

	Cycle           *DesignCycle            `json:"designLoop,omitempty" yaml:"designLoop,omitempty"`
	System          string                  `json:"system"`
	From            string                  `json:"from"`
	State           string                  `json:"state"`
	Reason          string                  `json:"reason,omitempty"`
	Sequence        int64                   `json:"sequence"`
	Mode            string                  `json:"mode"`
	Level           int                     `json:"authLevel" yaml:"authLevel"`
	Risk            string                  `json:"maxRiskLevel,omitempty" yaml:"maxRiskLevel,omitempty"`
	Actor           string                  `json:"actor,omitempty"`
	PendingDiff     []string                `json:"pendingDiff,omitempty" yaml:"pendingDiff,omitempty"`
	Pending         map[string]string       `json:"pending,omitempty"`
	FailedChecks    []string                `json:"failedChecks,omitempty" yaml:"failedChecks,omitempty"`
	ReworkOf        int64                   `json:"reworkOf,omitempty" yaml:"reworkOf,omitempty"`
	LaunchRetries   int                     `json:"launchRetries,omitempty" yaml:"launchRetries,omitempty"`
	RetryAt         string                  `json:"retryAt,omitempty" yaml:"retryAt,omitempty"`
	AssistVersion   int                     `json:"assistVersion,omitempty" yaml:"assistVersion,omitempty"`
	AssistDependsOn []assistance.Dependency `json:"assistDependsOn,omitempty" yaml:"assistDependsOn,omitempty"`
	// Deterministic sync flow metadata: wave id, queue position, coalesced
	// revision count and latest revision while a system waits for admission.
	Wave            string `json:"wave,omitempty" yaml:"wave,omitempty"`
	QueuePosition   int    `json:"queuePosition,omitempty" yaml:"queuePosition,omitempty"`
	QueuedRevisions int    `json:"queuedRevisions,omitempty" yaml:"queuedRevisions,omitempty"`
	LatestRevision  string `json:"latestRevision,omitempty" yaml:"latestRevision,omitempty"`
	QueuedAt        string `json:"queuedAt,omitempty" yaml:"queuedAt,omitempty"`
}

// RetryDelay is how much longer the system waits before its next dispatch.
// A launcher failure is replaced without an operator decision, never at once.
func (a *SystemLoop) RetryDelay(now time.Time) time.Duration {
	if a == nil || a.RetryAt == "" {
		return 0
	}
	at, err := time.Parse(time.RFC3339, a.RetryAt)
	if err != nil || !at.After(now) {
		return 0
	}
	return at.Sub(now)
}

func InitialStatus(s Map) SystemStatus {
	rules := scheme.LifecycleRuleset()
	if _, ok := s[schemelib.ServiceDescFieldInitialState]; ok {
		return SystemStatus{State: rules.Initial}
	}
	return SystemStatus{State: rules.Legacy, Legacy: true}
}
func (s *SystemStatus) Observe(name string, p Plan) {
	a := p.Loop
	if a == nil || a.System != name || a.Sequence <= s.Sequence {
		return
	}
	*s = SystemStatus{State: a.State, Reason: a.Reason, Sequence: a.Sequence, Receipt: p.Receipt, PlanPhase: p.Phase,
		AssistVersion: a.AssistVersion, AssistDependsOn: append([]assistance.Dependency(nil), a.AssistDependsOn...),
		Environments: append([]EnvironmentStatus(nil), p.Environments...),
		Wave:         a.Wave, QueuePosition: a.QueuePosition, QueuedRevisions: a.QueuedRevisions, LatestRevision: a.LatestRevision}
	if p.AssistVersion > s.AssistVersion {
		s.AssistVersion = p.AssistVersion
	}
	if a.State != "syncing" {
		return
	}
	for _, step := range p.Stages {
		if step.State == schemelib.StageStateSucceeded {
			continue
		}
		s.StageKind, s.StageState, s.StageRun = step.Kind, step.State, step.Run
		s.WaitingFor = step.WaitingFor
		s.Preapproved = step.PreapprovedBy != ""
		break
	}
}
func Statuses(ctx context.Context, r Reader) (map[string]SystemStatus, error) {
	return statusesCached(ctx, r)
}

func (g *Graph) HasPolicy(sys System) bool {
	for _, n := range g.Nodes {
		if n.Owner == sys.Name && (n.Kind == schemelib.KindSystemScheme || n.Kind == schemelib.KindChangeScheme) {
			return true
		}
	}
	return false
}
func (g *Graph) configureLoop(p *Plan, sys System, to string) {
	def := scheme.LifecycleRuleset().Approval
	a := &SystemLoop{System: sys.Name, Sequence: sys.Sequence + 1, From: sys.State, State: to, Mode: def.Mode, Level: def.AuthLevel}
	p.Loop = a
	if to != "syncing" {
		return
	}
	g.policy(p, p.Scheme)
	id := text(g.specs[sys.Root][schemelib.ServiceDescFieldSchemeRef])
	if id == "" {
		id = "default"
	}
	if !strings.Contains(id, "/") {
		id = schemelib.KindSystemScheme + "/" + sys.Name + "/" + id
	}
	if text(g.specs[sys.Root][schemelib.ServiceDescFieldSchemeRef]) == "" {
		var candidates []string
		for _, n := range g.Manifest(sys.Name) {
			if n.Kind == schemelib.KindSystemScheme && g.specs[n.ID][schemelib.SystemSchemeFieldDelivery] != nil {
				candidates = append(candidates, n.ID)
			}
		}
		if len(candidates) > 1 {
			p.Blockers = append(p.Blockers, "请选择一个包含交付单元的 SystemScheme")
		} else if len(candidates) == 1 {
			id = candidates[0]
		}
	}
	g.prepareBootstrap(p, sys, id)
	if g.bootstrapMissing && to == "syncing" {
		p.Warnings = append(p.Warnings, "未安装初始化配置 "+sys.Name+".json（CORED_LIFECYCLE_BOOTSTRAP_DIR），按已登记的绑定检查")
	}
	g.configureDelivery(p, id)
	for _, ref := range []string{id, p.Scheme} {
		v := mapping(g.specs[ref][schemelib.SystemSchemeFieldApproval])
		if mode := text(v["mode"]); mode != "" {
			a.Mode = mode
		}
		if l, ok := v["authLevel"]; ok {
			a.Level, _ = l.(int)
		}
		if risk := text(v["maxRiskLevel"]); risk != "" {
			a.Risk = risk
		}
	}
	if !slices.Contains([]string{"auto", "agent", "human"}, a.Mode) || a.Level < 1 || a.Level > 5 || !slices.Contains([]string{"", "low", "medium", "high"}, a.Risk) {
		p.Blockers = append(p.Blockers, "审批策略无效，检查 mode、authLevel 和 maxRiskLevel")
	}
	if v := g.PendingObligationVersion(sys.Name); v > 0 {
		a.AssistVersion = v
		if p.AssistVersion < v {
			p.AssistVersion = v
		}
	}
	for _, st := range p.Stages {
		if st.State == schemelib.StageStateAwaitingBinding {
			p.Blockers = append(p.Blockers, sys.Name+" 缺少 "+st.Kind+" 工作流绑定")
		}
	}
	if len(p.Stages) == 0 {
		p.Blockers = append(p.Blockers, "没有可执行阶段")
	}
}
func (g *Graph) transition(p *Plan, q Request, sys System) error {
	to := q.State
	if q.Operation == "delete" {
		to = "delete"
	}
	if sys.Source != schemelib.KindServiceDesc || !scheme.SystemTransition(sys.State, to) {
		return fmt.Errorf("系统不能从 %s 切换到 %s，请查看状态规则", sys.State, to)
	}
	p.Event = schemelib.EventTypeSystemChannel
	if to == "syncing" {
		p.Scheme = q.Scheme
	}
	p.Impact = g.Impact(sys.Root)
	if to == "delete" || to == "predelete" {
		for _, n := range g.Manifest(sys.Name) {
			p.Impact = append(p.Impact, g.Impact(n.ID)...)
		}
		p.Impact = unique(p.Impact)
		if to == "delete" {
			for _, id := range p.Impact {
				if n := g.Index[id]; n != nil && n.Owner != sys.Name {
					p.Blockers = append(p.Blockers, "请先迁移引用 "+id)
				}
			}
			p.Warnings = append(p.Warnings, "逻辑删除后不能恢复。保留声明、历史、仓库与外部资源。")
		}
	}
	p.Changes = []string{sys.Name + " · " + sys.State + " → " + to}
	g.configureLoop(p, sys, to)
	if q.QueuedDocument != "" {
		return g.selectQueuedDocument(p, sys, q.QueuedDocument)
	}
	return nil
}

// An incoming revision never bypasses planning, even in automatic mode.
func (g *Graph) RevisionPlan(sys System, target, version string, selectedScheme string) Plan {
	p := Plan{Operation: "update", Scheme: selectedScheme, Target: target, Event: schemelib.EventTypeSystemChannel, Phase: schemelib.ChangePhaseNeedsReview, Systems: []string{sys.Name}, Changes: []string{target + " @ " + version}, Impact: g.Impact(target)}
	g.configureLoop(&p, sys, "syncing")
	g.attachEnvironments(&p)
	p.Digest = Hash(p)
	return p
}
func (p *Plan) MarkFailed(reason string) {
	p.Phase = schemelib.ChangePhaseFailed
	p.Finish("outofsync", reason)
}
func (p *Plan) Finish(to, reason string) {
	rule, ok := scheme.SystemRule(p.Loop.State)
	if !ok || !slices.Contains(rule.Outcomes, to) {
		return
	}
	p.Loop.State = to
	p.Loop.Reason = reason
}

func (g *Graph) StageAllowed(p Plan, s Stage) error {

	if p.Loop != nil {
		active, _ := g.System(p.Loop.System)
		if active.Receipt != p.Receipt || active.State != "syncing" {
			return errors.New("计划已过期或系统已暂停，请重新预览")
		}
	}
	for _, name := range p.Systems {
		sys, ok := g.System(name)
		if !ok || sys.Source != schemelib.KindServiceDesc {
			continue
		}
		rule, _ := scheme.SystemRule(sys.State)
		if rule.Execution == "normal" && (p.Loop != nil || sys.Legacy || p.Operation == "replace") || (p.Loop != nil && name == p.Loop.System && rule.Execution == "change") {
			continue
		}
		return fmt.Errorf("系统 %s 当前为 %s，禁止执行", name, sys.State)
	}
	return nil
}
