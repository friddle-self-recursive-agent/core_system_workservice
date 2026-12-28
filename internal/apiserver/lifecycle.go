package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func WithLifecycleWorker(ctx context.Context) Option {
	return func(o *options) { o.lifecycleCtx = ctx }
}
func WithLifecycleBootstrap(dir string) Option {
	return func(o *options) { o.bootstrapDir = dir }
}
func WithLifecycleRepos(m map[string]string, health *providerhealth.Registry) Option {
	return func(o *options) { o.lifecycleRepos = m; o.health = health }
}

type systemLifecycle struct {
	*deps
	mu      sync.Mutex
	backlog collectorQueue

	envMu    sync.Mutex
	envKey   string
	envCache map[string][]lc.EnvironmentDoc

	conceptsMu    sync.Mutex
	conceptsKey   string
	conceptsBody  []byte
	conceptsGzip  []byte
	conceptsUntil time.Time
}

func (l *systemLifecycle) admin(r *http.Request) bool {
	if !authenticatedSubject(r) || subjectFrom(r, nil) == nil || l.o.perm == nil {
		return false
	}
	for _, role := range l.o.perm.ResolvedRoles(*subjectFrom(r, nil)) {
		if role.Holds("*", "*") {
			return true
		}
	}
	return false
}
func (l *systemLifecycle) context(r *http.Request) context.Context {
	return repository.WithDocumentAccess(r.Context(), subjectFrom(r, nil).ID(), func(_, a string) bool { return a == "read" || a == "write" })
}
func registerLifecycle(d *deps, mux *http.ServeMux) {
	if d.sch == nil || d.objects == nil {
		return
	}
	l := &systemLifecycle{deps: d}
	if d.o != nil {
		d.o.designBatchPlan = func(ctx context.Context, events []eventbus.Event) []string {
			return l.batchPlan(ctx, events)
		}
	}
	if engine, ok := d.applier.(*apply.Engine); ok && engine != nil {
		engine.SetSpecSemantics(schemelib.KindAssistantReport, assistance.Validator(d.objects, d.sch))
		engine.ObjectPolicy = l.assistantReportPolicy
	}
	mux.HandleFunc("GET /v1/system/lifecycle/design-loop", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		limit, rv, err := l.cycleConfig(r.Context())
		if err != nil {
			writeJSON(w, 200, lc.Map{"ready": false, "reason": err.Error()})
			return
		}
		writeJSON(w, 200, lc.Map{"ready": true, "maxRepairs": limit, "revision": rv})
	})
	mux.HandleFunc("GET /v1/system/lifecycle/scheme", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, lc.Map{schemelib.EnvelopeFieldApiVersion: "core/v1", schemelib.EnvelopeFieldKind: "SystemLifecycleScheme", schemelib.EnvelopeFieldMetadata: lc.Map{"scope": "builtin", "name": "default"}, schemelib.EnvelopeFieldSpec: scheme.LifecycleRuleset()})
	})
	if d.o.bus != nil {
		d.o.bus.OnSystemChannel(l.channel)
	}
	if d.o.lifecycleCtx != nil && d.applier != nil && d.sch.ReadAdmitted(schemelib.KindChangePlan) {
		l.registerDesignLoop()
		l.registerCollectorIntake()
		go l.follow(d.o.lifecycleCtx)
	}
	mux.HandleFunc("GET /v1/system/lifecycle/collector-queue", l.collectorQueueView)
	mux.HandleFunc("GET /v1/system/observations", l.observations)
	mux.HandleFunc("GET /v1/concepts", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if !l.admin(r) {
			writeJSON(w, 200, lc.Graph{Kinds: d.sch.ListKinds(), Events: d.sch.EventTypeNames()})
			return
		}
		l.serveConcepts(w, r)
	})
	mux.HandleFunc("POST /v1/system/lifecycle", func(w http.ResponseWriter, r *http.Request) {
		var q lc.Request
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		dec.DisallowUnknownFields()
		if dec.Decode(&q) != nil {
			writeJSON(w, 400, lc.Map{"error": "无效的生命周期请求"})
			return
		}
		l.respond(w, r, q)
	})
	mux.HandleFunc("POST /v1/system/lifecycle/advance", l.advance)
	mux.HandleFunc("POST /v1/system/lifecycle/worker-failure", l.workerFailure)
	mux.HandleFunc("POST /v1/system/lifecycle/assistant-report", l.assistantReport)
	mux.HandleFunc("POST /v1/system/lifecycle/report", l.reportIntake)
	mux.HandleFunc("POST /v1/system/lifecycle/schedule", l.schedule)
	mux.HandleFunc("POST /v1/system/lifecycle/edit-access", l.editAccess)
	if d.o.chat != nil {
		d.o.chat.Lifecycle = func(r *http.Request, q lc.Request) (string, error) {
			p, e := l.run(r, q)
			if e != nil {
				return "", e
			}
			var b strings.Builder
			fmt.Fprintf(&b, "**%s · %s** · %s\n\n涉及 %d 个系统、%d 个上游引用。", p.Operation, p.Target, p.Phase, len(p.Systems), len(p.Impact))
			if p.Delivery != nil {
				for _, u := range p.Delivery.Units {
					fmt.Fprintf(&b, "\n- %s · %s · 可写 %s", u.Name, u.Repo, strings.Join(u.WritePaths, "、"))
					for _, ref := range u.AcceptanceRefs {
						c := p.Delivery.Acceptance[ref]
						fmt.Fprintf(&b, "\n  - %s · %s · %s", ref, c.Level, strings.Join(c.Evidence, "、"))
					}
				}
				for _, s := range p.Stages {
					if a, _ := p.Delivery.Binding(s.Workflow, s.Kind); len(a.Operations) > 0 {
						fmt.Fprintf(&b, "\n%s · %s", s.Kind, strings.Join(a.Operations, "、"))
					}
				}
				fmt.Fprintf(&b, "\n输入摘要 %s", p.Delivery.Digest)
			}
			if p.Sync != nil {
				fmt.Fprintf(&b, "新增 %d 页，更新 %d 页，未变 %d 页。", p.Sync.Create, p.Sync.Update, p.Sync.Same)
			}
			for _, v := range append(append(p.Changes, p.Blockers...), p.Warnings...) {
				fmt.Fprintf(&b, "\n- %s", v)
			}
			if p.Receipt != "" {
				fmt.Fprintf(&b, "\n\n[查看变更](#/obj/%s)", p.Receipt)
			}
			if p.TaskRef != "" {
				fmt.Fprintf(&b, " · [查看任务](#/obj/%s)", p.TaskRef)
			}
			if q.Confirm == "" && len(p.Blockers) == 0 {
				fmt.Fprintf(&b, "\n\n尚未执行。确认后可在原命令第一行使用 \u0060--confirm=%s\u0060 替换 \u0060--plan\u0060。", p.Digest)
			}
			return b.String(), nil
		}
		d.o.chat.SystemFileChanged = l.imported
	}
	if a, ok := d.applier.(*apply.Engine); ok && a != nil {

		if d.o.health != nil {
			d.o.health.OnTransition(func(ref string, obs providerhealth.Observation) {
				parts := strings.Split(ref, "/")
				if len(parts) < 3 || parts[0] != schemelib.KindProvider {
					return
				}
				transition := "ProviderUnavailable"
				if obs.Status == "ok" {
					transition = "ProviderRecovered"
				}
				if l.o.bus != nil {
					_ = l.o.bus.Publish(&eventbus.Event{Type: schemelib.EventTypeSystemChannel, Source: "system", Action: transition, Involved: ref, Revision: fmt.Sprint(obs.Revision), DedupKey: transition + ":" + ref + ":" + obs.CheckedAt.Format(time.RFC3339Nano)})
				}
			})
		}
	}
}
func (l *systemLifecycle) respond(w http.ResponseWriter, r *http.Request, q lc.Request) {
	if !l.admin(r) {
		writeJSON(w, 403, lc.Map{"error": "需要系统管理权限"})
		return
	}
	p, err := l.run(r, q)
	if err != nil {
		writeJSON(w, 409, lc.Map{"error": err.Error(), "plan": p})
		return
	}
	writeJSON(w, 200, p)
}
func (l *systemLifecycle) run(r *http.Request, q lc.Request) (lc.Plan, error) {
	var zero lc.Plan
	if !l.admin(r) {
		return zero, errors.New("需要系统管理权限")
	}
	ctx := l.context(r)
	sub := subjectFrom(r, nil)
	if q.Confirm != "" {
		l.mu.Lock()
		defer l.mu.Unlock()
	}
	// A committed rename removes the old ServiceDesc, so look up its atomic
	// receipt before attempting a new graph preview on a retried confirmation.
	if q.Operation == "rename" && len(q.Confirm) == 64 {
		if repo, ok := l.objects.(repository.Repository); ok {
			name := "change-" + q.Confirm[:24]
			if rec, err := repo.Get(ctx, schemelib.KindChangePlan, q.System, name); err == nil {
				prior, err := lc.ReadPlan(rec)
				if err != nil || prior.Digest != q.Confirm || prior.Operation != "rename" || prior.Phase != schemelib.ChangePhaseCompleted || prior.Replacement != q.Replacement || prior.Target != schemelib.KindServiceDesc+"/"+q.System+"/"+q.System {
					return prior, errors.New("更名回执与请求不匹配")
				}
				return prior, nil
			} else if !errors.Is(err, repository.ErrNotFound) {
				return zero, errors.New("无法核查历史回执")
			}
		}
	}
	g, err := l.graph(ctx)
	if err != nil {
		return zero, errors.New("对象读取失败，未执行")
	}
	if q.Operation == "state" && q.State == "syncing" {
		if err := g.LoadBootstrap(l.o.bootstrapDir, q.System); err != nil {
			return zero, err
		}
	}
	p, err := g.Plan(ctx, q, l.o.lifecycleRepos)
	if err != nil {
		return zero, err
	}
	if q.Operation == "rename" {
		return l.runRename(ctx, q, p, sub.ID())
	}
	if q.DesignLoop != nil {
		if err := l.enrollCycle(ctx, &p, q); err != nil {
			return p, err
		}
	}
	if l.applier == nil && q.Confirm != "" {
		return p, errors.New("当前实例为只读")
	}
	var previews []*repository.Object
	for _, o := range p.Objects() {
		if l.applier == nil {
			p.Blockers = append(p.Blockers, "当前实例为只读")
			break
		}
		if _, err := l.applier.Apply(apply.WithChangePlan(ctx), o, apply.Options{Subject: sub, DryRun: true, PreviewWorks: previews, DesignAck: true, FieldManager: "lifecycle:check"}); err != nil {
			p.Blockers = append(p.Blockers, lc.ID(o)+" 未通过准入检查")
		} else if (o.Kind == schemelib.KindWorkScheme || o.Kind == schemelib.KindAgentWorkScheme) && o.Scope == p.Target && p.Operation == "state" {
			previews = append(previews, o)
		}
	}
	if len(p.Blockers) > 0 {
		p.Phase = schemelib.ChangePhaseBlocked
	}
	if q.Confirm == "" {
		return p, nil
	}
	if p.Digest != q.Confirm || p.Phase == schemelib.ChangePhaseBlocked {
		return p, errors.New("计划已变化或存在阻塞项，请重新预览")
	}
	repo, ok := l.objects.(repository.Repository)
	if !ok {
		return p, errors.New("对象库不可写")
	}
	// Do not turn a second sync into another write or a workflow notification.
	if p.Sync != nil && p.Sync.Update+p.Sync.Create == 0 {
		p.Phase = schemelib.ChangePhaseDocumentsSynced
		return p, nil
	}
	scope := "global"
	if len(p.Systems) == 1 && p.Systems[0] != "" {
		scope = p.Systems[0]
		if sys, ok := g.System(p.Systems[0]); ok {
			scope = sys.Scope
		}
	}
	rec := p.Record(scope, 0)
	if old, e := repo.Get(ctx, rec.Kind, scope, rec.Name); e == nil {
		return lc.ReadPlan(old)
	} else if !errors.Is(e, repository.ErrNotFound) {
		return p, errors.New("无法核查历史回执")
	}
	if p.Loop != nil {
		p.Loop.Actor = sub.ID()
	}
	p.Phase = schemelib.ChangePhaseExecuting
	rec = p.Record(scope, 0)
	rv, _, err := repo.Write(ctx, rec, "lifecycle:"+sub.ID(), p.Digest)
	if err != nil {
		return p, fmt.Errorf("无法记录变更计划: %w", err)
	}
	p.Receipt = lc.ID(rec)
	fail := func(e error) (lc.Plan, error) {
		p.Phase = schemelib.ChangePhaseFailed
		if p.Loop != nil && p.Loop.State == "syncing" {
			p.MarkFailed(e.Error())
		}
		p.Warnings = append(p.Warnings, e.Error())
		if _, _, werr := repo.Write(ctx, p.Record(scope, rv), "lifecycle:"+sub.ID(), p.Digest); werr != nil {
			return p, errors.New("执行异常，回执更新失败，请核对已提交版本")
		}
		return p, e
	}
	p.Phase = schemelib.ChangePhaseCompleted
	switch p.Operation {
	case "sync":
		batch, ok := l.objects.(lc.Batch)
		if !ok {
			return fail(errors.New("当前后端不支持事务文档同步"))
		}
		if e := p.Sync.Apply(ctx, batch, p.Sync.Digest); e != nil {
			return fail(e)
		}
		p.Phase = schemelib.ChangePhaseDocumentsSynced
	case "delete":
		if q.Provider == "" {
			break
		}
		o := g.Object(p.Target)
		del, ok := l.objects.(repository.ObjectDeleter)
		if o == nil || !ok {
			return fail(errors.New("无法解除登记"))
		}
		if q.Provider != "" {
			if e := l.emit(p.Event, p.Target, p.Digest); e != nil {
				return fail(e)
			}
			p.Event = "ProviderDeleted"
		}
		if _, e := del.Delete(o.Kind, o.Scope, o.Name, o.ResourceVersion, "lifecycle:"+sub.ID(), p.Receipt); e != nil {
			return fail(e)
		}
	case "publish":
		if e := p.Git.Publish(ctx); e != nil {
			return fail(e)
		}
		p.Phase = schemelib.ChangePhasePublished
	case "replace":
		p.Phase = schemelib.ChangePhaseNeedsMigration
	case "refresh":
		if e := l.refresh(ctx, repo, g, &p, sub.ID(), q.Force); e != nil {
			return fail(e)
		}
		p.Phase = schemelib.ChangePhaseCompleted
	default:
		for _, o := range p.Objects() {
			if old := g.Object(lc.ID(o)); old != nil && lc.Equivalent(old, o) {
				continue
			}
			result, e := l.applier.Apply(apply.WithChangePlan(ctx), o, apply.Options{Subject: sub, DesignAck: true, FieldManager: "lifecycle:" + sub.ID(), ReasonRef: p.Receipt})
			if e != nil {
				return fail(fmt.Errorf("%s 写入中断，请按当前版本重试", lc.ID(o)))
			}
			if o.Kind == schemelib.KindWorkflow && p.Loop != nil {
				if result == nil || result.RV < 1 {
					return fail(errors.New("未收到初始化工作流版本"))
				}
				for i := range p.Stages {
					if p.Stages[i].Workflow == lc.ID(o) {
						p.Stages[i].WorkflowRevision = result.RV
					}
				}
			}
			if o.Kind == schemelib.KindServiceDesc {
				// Use the same scope ownership rules as startup translation.
				if _, err := l.sch.BindScopeSystem(scheme.ScopeDecl{Name: o.Scope, System: o.Name}); err != nil {
					p.Warnings = append(p.Warnings, err.Error())
				}
			}
		}
		if len(p.Stages) > 0 {
			p.Phase = schemelib.ChangePhaseNeedsReview
		}
	}
	if q.Operation == "update" && len(p.Objects()) > 0 {
		graph, err := l.graph(ctx)
		if err != nil {
			return fail(errors.New("更新后无法核查系统"))
		}
		for _, o := range p.Objects() {
			if old := g.Object(lc.ID(o)); old != nil && lc.Equivalent(old, o) {
				continue
			}
			p.Ref = l.planInput(ctx, graph, eventbus.Event{Involved: lc.ID(o), Ref: p.Receipt, Action: "update", Revision: p.Digest})
		}
	}
	if err := l.emit(p.Event, p.Receipt, p.Digest); err != nil {
		p.Warnings = append(p.Warnings, err.Error())
	}
	// Every confirmed state transition leaves one runtime report linked to the
	// ChangePlan (plan orchestration only references the report).
	if p.Loop != nil && p.Receipt != "" {
		typ := report.TypeState
		if p.Loop.State == "insync" || p.Phase == schemelib.ChangePhaseDocumentsSynced || p.Phase == schemelib.ChangePhasePublished {
			typ = report.TypeConvergence
		}
		if ref := l.recordReport(ctx, report.Spec{
			Type: typ, System: p.Loop.System, Target: p.Target, Action: "state:" + p.Operation,
			Plan: p.Receipt, Loop: p.Loop.State, Revision: p.Digest, Outcome: p.Loop.State,
			Summary: fmt.Sprintf("系统状态：%s → %s", p.Loop.From, p.Loop.State), Evidence: []string{p.Receipt},
		}); ref != "" {
			p.Reports = appendUniqueRef(p.Reports, ref)
		}
	}
	if q.Task {
		task := p.Task(scope, 0)
		if _, _, err = repo.Write(ctx, task, "lifecycle:"+sub.ID(), p.Receipt); err != nil {
			return fail(errors.New("操作已落地，任务回执入库失败"))
		}
		p.TaskRef = lc.ID(task)
	}
	if _, _, err = repo.Write(ctx, p.Record(scope, rv), "lifecycle:"+sub.ID(), p.Digest); err != nil {
		return p, errors.New("操作已落地，计划回执写入失败")
	}
	return p, nil
}

// runRename uses one object-store transaction for every current object and
// the completed ChangePlan receipt. A failed transaction leaves no partial
// rename or Executing receipt; the same preview can be confirmed again.
func (l *systemLifecycle) runRename(ctx context.Context, q lc.Request, p lc.Plan, actor string) (lc.Plan, error) {
	if l.applier == nil {
		p.Blockers = append(p.Blockers, "当前实例为只读")
	}
	renamer, ok := l.objects.(repository.SystemRenamer)
	if !ok || !renamer.RenameSupported() {
		p.Blockers = append(p.Blockers, "当前对象仓不支持原子系统更名")
	}
	if q.Task || q.DesignLoop != nil || q.Repository != "" || q.Scheme != "" {
		p.Blockers = append(p.Blockers, "更名操作不支持附加任务、设计循环或其他变更方案")
	}
	p.Blockers = append(p.Blockers, l.sch.RenameDeclarationBlockers(q.System, q.Replacement)...)
	if d, exists := l.sch.LookupScope(q.Replacement); exists && d.Name != q.System {
		p.Blockers = append(p.Blockers, "新系统名与已登记作用域冲突")
	}
	if l.o != nil {
		if path := l.o.lifecycleRepos[q.System]; path != "" {
			p.Blockers = append(p.Blockers, "旧系统仍有代码仓绑定，请先将 --code-repo 配置迁移到新系统名")
		}
		if l.o.secrets != nil {
			infos, err := l.o.secrets.List()
			if err != nil {
				p.Blockers = append(p.Blockers, "无法核查系统凭据归属")
			} else {
				for _, info := range infos {
					if info.System == q.System {
						p.Blockers = append(p.Blockers, "秘密 "+info.Name+" 仍归属旧系统，请先迁移凭据归属")
					}
				}
			}
		}
	}
	if configStore, ok := l.objects.(repository.SessionConfigStore); ok {
		cfg, err := configStore.GetSessionConfig(ctx)
		if err != nil {
			p.Blockers = append(p.Blockers, "无法核查会话方案配置")
		} else {
			p.Blockers = append(p.Blockers, repository.SessionConfigRenameBlockers(cfg, q.System)...)
		}
	}
	if l.drafts != nil {
		for _, pending := range l.drafts.List() {
			if pending == nil {
				continue
			}
			if pending.Scope == q.System || strings.HasPrefix(pending.Scope, q.System+"/") {
				p.Blockers = append(p.Blockers, "旧系统仍有未处理草稿 "+pending.Kind+"/"+pending.Scope+"/"+pending.Name)
				continue
			}
			if refs, err := sysref.StaleRenameDeclarations(pending.Content, q.System); err == nil && len(refs) > 0 {
				p.Blockers = append(p.Blockers, "草稿仍声明旧系统引用 "+pending.Kind+"/"+pending.Scope+"/"+pending.Name)
			}
		}
	}
	planned := map[string]bool{}
	for _, change := range p.RenameChanges() {
		planned[lc.ID(&change.From)] = true
	}
	for _, kind := range l.sch.ListKinds() {
		if sysref.Historical(kind.Name) {
			continue
		}
		rows, err := l.objects.List(ctx, kind.Name, "")
		if err != nil {
			p.Blockers = append(p.Blockers, "无法完整核查 "+kind.Name+" 的旧系统对象")
			continue
		}
		for _, obj := range rows {
			if obj == nil {
				continue
			}
			if planned[lc.ID(obj)] {
				continue
			}
			if obj.Scope == q.System || strings.HasPrefix(obj.Scope, q.System+"/") ||
				obj.Kind == schemelib.KindScope && obj.Name == q.System {
				p.Blockers = append(p.Blockers, "旧系统对象未纳入更名计划 "+lc.ID(obj))
			}
			refs, err := sysref.StaleRenameDeclarations(obj.Content, q.System)
			if err != nil {
				p.Blockers = append(p.Blockers, "无法核查更名引用 "+lc.ID(obj))
			} else if len(refs) > 0 {
				p.Blockers = append(p.Blockers, "旧系统引用未纳入更名计划 "+lc.ID(obj))
			}
		}
	}
	if l.o != nil && l.o.designDocs != nil {
		files, err := l.o.designDocs.List()
		if err != nil {
			p.Blockers = append(p.Blockers, "无法核查设计仓文档路径")
		} else {
			for _, file := range files {
				if strings.Contains("/"+file.Path, "/systems/"+q.System+"/") {
					p.Blockers = append(p.Blockers, "设计仓仍有旧系统路径 "+file.Repo+"/"+file.Path)
				}
			}
		}
	}
	if l.runs != nil {
		for _, run := range l.runs.State().Runs {
			if run.Status != workflow.RunTriggered && run.Status != workflow.RunRunning && run.Status != workflow.RunSuspended {
				continue
			}
			if run.WorkflowScope == q.System || run.RunRequest != nil && run.RunRequest.System == q.System ||
				strings.Contains(run.Workflow, "/"+q.System+"/") || strings.HasPrefix(run.Involved, "ServiceDesc/"+q.System+"/") {
				p.Blockers = append(p.Blockers, fmt.Sprintf("旧系统仍有在途运行 #%d", run.Run))
			}
		}
	}
	if len(p.Blockers) > 0 {
		p.Phase = schemelib.ChangePhaseBlocked
	}
	sort.Strings(p.Blockers)
	p.Digest = lc.Hash([]any{p.Digest, p.Blockers})
	if q.Confirm == "" {
		return p, nil
	}
	if p.Digest != q.Confirm || p.Phase == schemelib.ChangePhaseBlocked {
		return p, errors.New("计划已变化或存在阻塞项，请重新预览")
	}
	repo, ok := l.objects.(repository.Repository)
	if !ok {
		return p, errors.New("对象库不可写")
	}
	p.Phase = schemelib.ChangePhaseCompleted
	if p.Loop != nil {
		p.Loop.Actor = actor
	}
	rec := p.Record(q.System, 0)
	p.Receipt = lc.ID(rec)
	if existing, err := repo.Get(ctx, rec.Kind, rec.Scope, rec.Name); err == nil {
		prior, readErr := lc.ReadPlan(existing)
		if readErr != nil || prior.Digest != q.Confirm || prior.Operation != "rename" || prior.Phase != schemelib.ChangePhaseCompleted || prior.Replacement != q.Replacement || prior.Target != p.Target {
			return p, errors.New("更名回执与请求不匹配")
		}
		return prior, nil
	} else if !errors.Is(err, repository.ErrNotFound) {
		return p, errors.New("无法核查历史回执")
	}
	if err := renamer.RenameSystem(ctx, q.System, q.Replacement, p.RenameChanges(), *rec, "lifecycle:"+actor); err != nil {
		return p, fmt.Errorf("系统更名未提交: %w", err)
	}
	l.sch.RenameRuntimeSystem(q.System, q.Replacement)
	if err := l.emit(p.Event, p.Receipt, p.Digest); err != nil {
		p.Warnings = append(p.Warnings, err.Error())
	}
	return p, nil
}
func (l *systemLifecycle) emit(event, target, digest string) error {
	publisher, ok := l.publisher.(interface {
		PublishAs(eventpub.Request, string) (*eventbus.Event, error)
	})
	if !ok {
		return errors.New("未接入事件发布器")
	}
	_, err := publisher.PublishAs(eventpub.Request{Type: schemelib.EventTypeSystemChannel, Involved: target, DedupKey: event + ":" + digest, Note: event + " · ChangePlan " + digest}, eventpub.SourceSystem)
	if err != nil {
		return errors.New("事件未送达，请核对变更记录")
	}
	return nil
}

// Batch chat imports use the same channel as Apply and design-repo commits.
func (l *systemLifecycle) imported(ctx context.Context, scope, path, version string) string {
	if l.o.bus == nil {
		return ""
	}
	e := eventbus.Event{Type: schemelib.EventTypeSystemChannel, Source: "apply", Involved: "Doc/" + scope + "/" + path, Revision: version, Action: "import", DedupKey: "import:" + scope + ":" + version}
	if l.o.bus.Publish(&e) != nil {
		return "导入事件未送达"
	}
	return e.ChangePlan
}

// Runtime health is observable on SystemChannel but does not change the
// reviewed provider declaration. Apply events include real enable/disable edits.
func isProviderObservation(e eventbus.Event) bool {
	return e.Source == "system" && strings.HasPrefix(e.Involved, schemelib.KindProvider+"/") &&
		(e.Action == "ProviderUnavailable" || e.Action == "ProviderRecovered")
}

func (l *systemLifecycle) channel(e eventbus.Event) string {
	kind, _, _ := strings.Cut(e.Involved, "/")
	if kind == schemelib.KindAssistantReport {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ctx = repository.WithDocumentAccess(ctx, "system-channel", func(_, a string) bool { return a == "read" || a == "write" })
		l.mu.Lock()
		defer l.mu.Unlock()
		actions, err := l.resolveAssistanceLocked(ctx)
		if err != nil {
			log.Printf("SystemChannel: 协助状态更新失败: %v", err)
			return ""
		}
		if len(actions) > 0 {
			return actions[0].Receipt
		}
		return ""
	}
	// Keep the DocApply receipt and index notification, without planning or
	// appending a pending revision to a running loop. Use the event's committed
	// type/status even if HEAD has advanced when an event is replayed.
	// Reference status (sidecar or legacy docType ReferenceDoc) and disabled
	// documents never trigger a system ChangePlan; switching back to active
	// emits another event that does trigger one.
	if kind == "DesignDoc" || kind == schemelib.KindDoc {
		status := e.DocStatus
		if status == "" && scheme.IsReferenceDoc(e.DocType) {
			// Legacy events without committed classification fall back to docType.
			status = docstatus.Reference
		}
		if status == docstatus.Reference || status == docstatus.Disabled || e.DocScope == "devops" {
			return ""
		}
	}
	if e.DeferPlan {
		return ""
	}
	if isProviderObservation(e) || !scheme.SystemInput(kind) {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ctx = repository.WithDocumentAccess(ctx, "cored-change", func(_, a string) bool { return a == "read" || a == "write" })
	l.mu.Lock()
	defer l.mu.Unlock()
	g, err := l.graph(ctx)
	if err != nil {
		return "无法建立变更计划"
	}
	return l.planInput(ctx, g, e)
}

func (l *systemLifecycle) planInput(ctx context.Context, g *lc.Graph, e eventbus.Event) string {
	repo, ok := l.objects.(repository.Repository)
	if !ok {
		return "对象库只读"
	}
	kind, _, _ := strings.Cut(e.Involved, "/")
	involved, revision, action, ref := e.Involved, e.Revision, e.Action, e.Ref
	reportRef := reportEventRef(e)
	var names []string
	var spec report.Spec
	isReport := kind == report.Kind
	if isReport {
		obj := g.Object(e.Involved)
		if obj == nil {
			return ""
		}
		parsed, valid := report.Object(obj)
		if !valid {
			return ""
		}
		spec = parsed
		if !drivingReport(spec.Type) && !(ctx.Value(collectorInput{}) == true && spec.Type == "IncidentReport") {
			l.attachPlanReport(ctx, spec, e.Involved)
			return ""
		}
		names = reportSystems(g, spec)
		if len(names) == 0 {
			return ""
		}
		involved = spec.Target
		if involved == "" {
			involved = e.Involved
		}
		revision = spec.Revision
		if revision == "" {
			revision = spec.Summary
		}
		action = "report:" + spec.Type
		ref = e.Involved
		reportRef = e.Involved
	} else {
		key := g.ResolveSystem(lc.SystemOf(e.Involved), l.sch)
		names = g.SystemsFor(g.Impact(e.Involved))
		if key != "" && key != "global" && key != "builtin" {
			names = append([]string{key}, names...)
		}
	}
	seen := map[string]bool{}
	first := ""
	for _, name := range names {
		name = g.ResolveSystem(name, l.sch)
		if seen[name] {
			continue
		}
		seen[name] = true
		sys, ok := g.System(name)
		if !ok || sys.Source != schemelib.KindServiceDesc {
			continue
		}
		baseRefs := []string{}
		if reportRef != "" {
			baseRefs = append(baseRefs, reportRef)
		}
		rule, _ := scheme.SystemRule(sys.State)
		// A state may opt into replanning on a committed revision ("retry").
		// Without a new revision nothing restarts, so a failure cannot loop.
		policy := g.SyncFlowPolicy(name)
		switch rule.OnChange {
		case "queue":
			for i := range g.Plans {
				entry := g.Plans[i]
				if entry.Receipt != sys.Receipt {
					continue
				}
				a := entry.Loop
				if a.Pending == nil {
					a.Pending = map[string]string{}
				}
				a.Pending[involved] = ref
				a.PendingDiff = g.DeliveryChanges(entry.Plan, sys)
				a.LatestRevision = revision
				a.QueuedRevisions = len(a.Pending)
				if a.State == "waiting" {
					changeText := action + " " + involved + " @ " + revision
					entry.Plan.Changes = appendUniqueString(entry.Plan.Changes, changeText)
				}
				stateRef := l.stateReport(ctx, name, involved, action, revision, a.State, "queued",
					fmt.Sprintf("新修订排队：%s @ %s", involved, revision), baseRefs...)
				entry.Plan.Reports = appendUniqueRef(entry.Plan.Reports, append(baseRefs, stateRef)...)
				if _, _, err := repo.Write(ctx, entry.Record(sys.Scope, entry.Revision), "system-channel", ref); err != nil {
					return "新版本排队失败"
				}
				if first == "" {
					first = sys.Receipt
				}
				break
			}
		case "plan", "retry":
			if policy != nil && policy.EnabledPolicy() {
				receipt, err := l.enqueueWaiting(ctx, repo, g, sys, involved, action, revision, "update", "",
					map[string]string{involved: ref}, []string{action + " " + involved + " @ " + revision}, baseRefs)
				if err != nil {
					return "无法保存等待队列"
				}
				if first == "" {
					first = receipt
				}
				continue
			}
			plan := g.RevisionPlan(sys, involved, action+" "+revision, "")
			for _, prior := range g.Plans {
				if prior.Receipt == sys.Receipt && prior.Loop != nil && prior.Loop.Cycle != nil {
					carryCycle(prior.Plan, &plan, false)
					c := plan.Loop.Cycle
					c.Repairs, c.Missing = 0, nil
					break
				}
			}
			plan.Ref = ref
			plan.Loop.Actor = "system-channel"
			outcome := "planned"
			if len(plan.Blockers) > 0 {
				outcome = "blocked"
				if sys.Legacy && !g.HasPolicy(sys) {
					// Preserve existing service availability until migration. The blocked
					// review receipt still records each change and the missing bindings.
					plan.Phase = schemelib.ChangePhaseBlocked
					plan.Loop = nil
				} else {
					plan.MarkFailed(strings.Join(plan.Blockers, "；"))
					outcome = "failed"
				}
			}
			loopState := "syncing"
			if plan.Loop != nil {
				loopState = plan.Loop.State
			}
			stateRef := l.stateReport(ctx, name, involved, action, revision, loopState, outcome,
				fmt.Sprintf("计划输入：%s @ %s（%s）", involved, revision, action), baseRefs...)
			plan.Reports = appendUniqueRef(plan.Reports, append(baseRefs, stateRef)...)
			plan.Digest = lc.Hash(plan)
			rec := plan.Record(sys.Scope, 0)
			if _, _, err := repo.Write(ctx, rec, "system-channel", ref); err != nil {
				return "无法保存系统变更计划"
			}
			if first == "" {
				first = lc.ID(rec)
			}
		}
	}
	return first
}
