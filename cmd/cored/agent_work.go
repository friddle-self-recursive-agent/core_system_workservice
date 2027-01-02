package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type agentStartup struct {
	ContextCompactTokens *int                       `yaml:"contextCompactTokens"`
	ModelSelections      modelSelections            `yaml:",inline"`
	Runtime              string                     `yaml:"runtime"`
	Provider             string                     `yaml:"defaultProvider"`
	Startup              schemelib.AgentStartupSpec `yaml:"startup"`
	ProxyProvider        string                     `yaml:"proxyProvider"`
	Remote               schemelib.AgentSpecRemote  `yaml:"remote"`
}

func (a agentStartup) compactTokens() (int, error) {
	if a.ContextCompactTokens == nil {
		return 800_000, nil
	}
	if *a.ContextCompactTokens < 1 {
		return 0, fmt.Errorf("Agent contextCompactTokens 必须是正整数")
	}
	return *a.ContextCompactTokens, nil
}

// Bind before creating the run. Persist concrete execution details and the
// referenced object versions in the run, leaving the declaration untouched.
func boundWorkflowObject(ctx context.Context, src repository.Repository, obj *repository.Object) workflow.SpecView {
	return boundStageObject(ctx, src, obj, "")
}

func boundStageObject(ctx context.Context, src repository.Repository, obj *repository.Object, system string) workflow.SpecView {
	if system != "" {
		if err := workflow.ValidateDecl(obj.Content, nil); err != nil {
			return workflow.SpecView{BindingError: err.Error()}
		}
	}
	docs := workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return obj.Content, true }}
	view := docs.ResolveSpec(obj.Name)
	view.Scope = obj.Scope
	view.WorkflowRevision = obj.ResourceVersion
	if system != "" {
		view.Scope = system
	}
	view = bindWorkflow(ctx, src, view)
	view.Scope = obj.Scope
	for i := range view.Nodes {
		n := &view.Nodes[i]
		if n.NodeExecute == "" {
			continue
		}
		op, found, err := readNodeExecuteOps(ctx, src, n.NodeExecute)
		if err != nil {
			view.BindingError = err.Error()
			return view
		}
		// A zero revision identifies a compiled, unqualified declaration.
		ref := schemelib.KindNodeExecuteOps + "/global/" + n.NodeExecute
		if found {
			ref = schemelib.KindNodeExecuteOps + "/" + op.Scope + "/" + op.ObjectName
		}
		n.SchemeVersions = map[string]int64{ref: op.ResourceVersion}
	}
	return view
}

func bindWorkflow(ctx context.Context, src sessionpolicy.Reader, v workflow.SpecView) workflow.SpecView {
	scope := v.Scope
	if scope == "" {
		scope = "global"
	}
	consumers := 0
	for i := range v.Nodes {
		n := &v.Nodes[i]
		if n.PrerequisiteRef != "" {
			if err := pinInitializer(ctx, src, scope, n); err != nil {
				v.BindingError = fmt.Sprintf("%s 前置检查: %v", n.Name, err)
				return v
			}
		}
		if n.AgentWorkRef == "" && len(n.Imports) == 0 && (len(v.Imports) == 0 || n.Unit != schemelib.NodeUnitAgent) {
			continue
		}
		if n.Unit != schemelib.NodeUnitAgent || n.AgentWorkRef == "" && (n.Provider != workflow.ProviderOpenAICLI || n.Connector == "") {
			v.BindingError = fmt.Sprintf("%s 不支持工作方案导入", n.Name)
			return v
		}
		consumers++
		n.Imports = append(slices.Clone(v.Imports), n.Imports...)
		if _, err := resolveWorker(ctx, src, scope, n); err != nil {
			v.BindingError = fmt.Sprintf("%s: %v", n.Name, err)
			return v
		}
	}
	if len(v.Imports) > 0 && consumers == 0 {
		v.BindingError = "工作流没有可导入方案的 Agent 节点"
	}
	if err := v.ValidateHandoffs(); err != nil {
		v.BindingError = err.Error()
	}
	return v
}

func resolveWorker(ctx context.Context, src sessionpolicy.Reader, scope string, n *workflow.NodeView) (sessionpolicy.Effective, error) {
	var e sessionpolicy.Effective
	var err error
	if scope == "" {
		scope = "global"
	}
	if n.AgentWorkRef != "" {
		if !sessionpolicy.IsWork(n.AgentWorkRef) {
			return e, fmt.Errorf("需要 AgentWorkScheme 引用")
		}
		e, err = sessionpolicy.Resolve(ctx, src, scope, n.AgentWorkRef, n.Imports)
	} else {
		e, err = sessionpolicy.Imports(ctx, src, scope, n.Imports)
	}
	if err != nil {
		return e, err
	}
	k, s, _, err := sessionpolicy.Split(n.AgentRef)
	if err != nil || k != schemelib.KindAgent || s != "global" && s != scope {
		return e, fmt.Errorf("不可引用 %q", n.AgentRef)
	}
	var agent agentStartup
	rv, err := sessionpolicy.Read(ctx, src, n.AgentRef, &agent)
	if err != nil {
		return e, err
	}
	if _, err := agent.compactTokens(); err != nil {
		return e, err
	}
	e.Versions[n.AgentRef] = rv
	n.Startup = nil
	n.DocumentDiffRefs = nil
	if e.Rules.DocumentDiffsEnabled() {
		n.DocumentDiffRefs = slices.Clone(e.Rules.DocumentDiffRefs)
	}
	if n.AgentWorkRef != "" {
		n.Prompt = e.Plan.Prompt
		n.RefDocs, n.RefRules = slices.Clone(e.Plan.RefDocs), slices.Clone(e.Plan.RefRules)
		n.RefTags, n.TagRules = e.Plan.RefTags, e.Plan.TagRules
		n.Tools, n.Outputs = e.Plan.Tools, e.Plan.Stages["s2"].Outputs
		n.Provider, n.Dispatch = workflow.ProviderOpenAICLI, schemelib.NodeDispatchCli
		// defaultProvider 可以是别名（concepts/alias.md）：展开到实际 Provider 后照常读取。
		provider := agent.Provider
		if name := globalProviderName(provider); name != "" {
			provider = schemelib.KindProvider + "/global/" + name
		}
		provider, _, err = aliasResolve(ctx, src, e.Versions, provider)
		if err != nil {
			return e, err
		}
		if k, s, _, err := sessionpolicy.Split(provider); err != nil || k != schemelib.KindProvider || s != "global" {
			return e, fmt.Errorf("defaultProvider 须为 Provider/global 引用或其别名")
		}
		var p struct {
			Connector string `yaml:"connector"`
		}
		rv, err = sessionpolicy.Read(ctx, src, provider, &p)
		if err != nil {
			return e, err
		}
		e.Versions[provider] = rv
		accounts, err := agent.ModelSelections.modelPool(ctx, src, provider)
		if err != nil {
			return e, err
		}
		if accounts != nil {
			if accounts.versions[provider] != rv {
				return e, fmt.Errorf("模型 Provider 已变化，请重新预览")
			}
			maps.Copy(e.Versions, accounts.versions)
		}
		n.Connector = strings.TrimPrefix(p.Connector, schemelib.KindConnectorOps+"/global/")
		cli := schemelib.KindConnectorOps + "/global/" + n.Connector
		if strings.Contains(n.Connector, "/") || agent.Startup.CLIRef != "" && agent.Startup.CLIRef != cli {
			return e, fmt.Errorf("Agent 启动 CLI 与 Provider 不匹配")
		}
		n.Op = agent.Startup.Operation
		if n.Op == "" {
			n.Op = agent.Runtime + "-exec"
		}
		cap, err := loadCapability(ctx, src, scope, cli, e.Versions)
		if err != nil {
			return e, err
		}
		if !slices.Contains(cap.Ops, n.Op) {
			return e, fmt.Errorf("%s 未提供 %s", cli, n.Op)
		}
	}
	// 任务契约（concepts/task-template.md）：Params.task 指定模板与键值，绑定即校验，
	// 契约随工作载荷下发；模板版本或摘要变化使装配失效。
	if raw, ok := n.Params["task"]; ok && raw != nil {
		spec, ref, digest, rv, err := resolveTaskTemplate(ctx, src, scope, raw)
		if err != nil {
			return e, err
		}
		values, err := sessionpolicy.ValidateTaskValues(spec, taskValues(raw))
		if err != nil {
			return e, err
		}
		n.Task = &workflow.TaskBinding{Ref: ref, Digest: digest, Values: values, Spec: spec,
			Prompt: sessionpolicy.RenderTaskPrompt(spec, values)}
		if rv > 0 {
			e.Versions[ref] = rv
		}
		if n.Task.Prompt != "" {
			n.Prompt = strings.TrimSpace(strings.TrimSpace(n.Prompt) + "\n\n" + n.Task.Prompt)
		}
	}
	// Pin dependencies before dispatch. Only the reference and its revision are
	// safe to show to the worker. Resolution here grants no invocation rights.
	for _, ref := range e.Plan.ProviderRefs {
		kind, owner, _, err := sessionpolicy.Split(ref)
		if err != nil || kind != schemelib.KindProvider || (owner != "global" && owner != scope) {
			return e, fmt.Errorf("不可引用 %q", ref)
		}
		var dep struct {
			Enabled *bool `yaml:"enabled"`
		}
		revision, err := sessionpolicy.Read(ctx, src, ref, &dep)
		if err != nil || dep.Enabled != nil && !*dep.Enabled {
			return e, fmt.Errorf("工作依赖 %s 不可用", ref)
		}
		e.Versions[ref] = revision
	}
	for _, ref := range agent.Startup.Imports {
		cap, err := loadCapability(ctx, src, scope, ref, e.Versions)
		if err != nil {
			return e, err
		}
		cap.Ops = slices.DeleteFunc(cap.Ops, func(op string) bool { return slices.Contains(e.Rules.DeniedTools, op) })
		if len(n.Tools) > 0 && n.AgentWorkRef != "" {
			cap.Ops = slices.DeleteFunc(cap.Ops, func(op string) bool { return !slices.Contains(n.Tools, op) })
		}
		if len(cap.Ops) > 0 {
			n.Startup = append(n.Startup, cap)
		}
	}
	for _, tool := range n.Tools {
		if slices.Contains(e.Rules.DeniedTools, tool) {
			return e, fmt.Errorf("工具 %s 被禁止", tool)
		}
		if n.AgentWorkRef != "" && !slices.ContainsFunc(n.Startup, func(c workflow.AgentCapability) bool { return slices.Contains(c.Ops, tool) }) {
			return e, fmt.Errorf("启动导入缺少工具 %s", tool)
		}
	}
	for _, key := range e.Rules.RequiredInputs {
		if !slices.Contains(n.ContextFields, key) && !slices.Contains([]string{"run", "workflow", "node", "workflowDesign", "checkout", "planItem"}, key) && !(key == "previousRound" && n.ContextPreviousRound) {
			return e, fmt.Errorf("规则要求通过 contextPassing.fields 提供 %s", key)
		}
	}
	for _, key := range e.Rules.RequiredOutputs {
		if !slices.Contains(n.Outputs, key) {
			return e, fmt.Errorf("规则要求工作产物 %s", key)
		}
	}
	for _, ref := range e.Rules.RefRules {
		if !slices.Contains(n.RefRules, ref) {
			n.RefRules = append(n.RefRules, ref)
		}
	}
	if n.SchemeVersions != nil && !maps.Equal(n.SchemeVersions, e.Versions) {
		return e, fmt.Errorf("运行引用版本已变化，请重新启动")
	}
	n.SchemeVersions = e.Versions
	return e, nil
}

// Expose operation names and invocation channels only. Credentials and private
// connector configuration never enter the prompt or the persisted capability.
func loadCapability(ctx context.Context, src sessionpolicy.Reader, scope, ref string, versions map[string]int64) (workflow.AgentCapability, error) {
	c := workflow.AgentCapability{Ref: ref}
	k, s, n, err := sessionpolicy.Split(ref)
	if err != nil || k != schemelib.KindInterface && k != schemelib.KindConnectorOps || s != "global" && s != scope {
		return c, fmt.Errorf("无效启动导入 %q", ref)
	}
	obj, err := src.Get(ctx, k, s, n)
	if err != nil || obj == nil {
		return c, fmt.Errorf("启动导入不可读 %s", ref)
	}
	if k == schemelib.KindInterface {
		d, err := repository.ParseInterfaceDecl(obj.Content)
		if err != nil {
			return c, err
		}
		c.Invocation, c.Ops = d.Invocation, d.Ops
		if c.Invocation == "" {
			c.Invocation = "api"
		}
	} else {
		var d struct {
			Mode string `yaml:"mode"`
		}
		if repository.DecodeObjectSpec(obj.Content, &d) != nil || d.Mode != schemelib.ConnectorOpsSpecModeCli {
			return c, fmt.Errorf("%s 需要 CLI 模式", ref)
		}
		decl, err := repository.ParseConnectorOpsDecl(obj.Content)
		if err != nil {
			return c, err
		}
		c.Invocation, c.Ops = d.Mode, decl.Ops
		// Machine-only workers rely on this remote instead of a model login.
		// Freeze the actual SSH destination alongside the operation declaration.
		if cfg, err := parseConnectorAuthConfig(obj); err == nil && cfg.settings.AgentAuthScheme == machineAuth {
			machine := globalProviderName(cfg.Spec.Remote.Provider)
			remote, err := src.Get(ctx, schemelib.KindProvider, "global", machine)
			if err != nil || remote == nil || machine == "" || remote.ResourceVersion < 1 {
				return c, fmt.Errorf("%s 缺固定执行机", ref)
			}
			versions["Provider/global/"+machine] = remote.ResourceVersion
		}
	}
	if len(c.Ops) == 0 {
		return c, fmt.Errorf("%s 缺少操作声明", ref)
	}
	versions[ref] = obj.ResourceVersion
	return c, nil
}

func (r *connectorAgentRuntime) workerContext(ctx context.Context, run workflow.RunRecord, n workflow.NodeView, e sessionpolicy.Effective, inputs map[string]any) (string, map[string]any, error) {
	for _, key := range e.Rules.RequiredInputs {
		if value, ok := inputs[key]; !ok || value == nil || value == "" {
			return "", nil, fmt.Errorf("缺少工作输入 %s", key)
		}
	}
	var attachment string
	frozen := run.ReviewedInputs()
	if frozen != nil && frozen.QueuedDocument != "" {
		ref := frozen.QueuedDocument
		if run.RunRequest == nil || run.RunRequest.Stage == "" || run.RunRequest.System == "" || run.WorkScope() != run.RunRequest.System ||
			!strings.HasPrefix(run.Involved, "ChangePlan/"+run.RunRequest.System+"/") ||
			!strings.HasPrefix(ref, "Doc/"+run.RunRequest.System+"/") || frozen.Documents[ref] == "" {
			return "", nil, fmt.Errorf("排队文档与当前执行计划不匹配")
		}
		// Existing work references always retain their original ACL and
		// history semantics. An attachment can only supply the extra input.
		if !slices.Contains(n.RefDocs, ref) && !slices.Contains(e.Rules.DocumentDiffRefs, ref) && !slices.Contains(n.RefRules, ref) {
			var err error
			attachment, err = queuedAttachment(run, n)
			if err != nil {
				return "", nil, err
			}
		}
		n.RefDocs = sessionpolicy.Union(n.RefDocs, []string{ref})
	}
	refs := append(slices.Clone(n.RefDocs), n.RefRules...)
	docs := map[string]workcontext.Source{}
	_, scope, name, _ := sessionpolicy.Split(n.AgentRef)
	if r.access != nil {
		agent, err := r.repo.Get(ctx, schemelib.KindAgent, scope, name)
		if err != nil {
			return "", nil, err
		}
		ctx = r.access(ctx, agent)
	}
	var total int
	diffBudget := 12 << 10
	diffs := map[string]workDocumentDiff{}
	deliveryRefs := refs
	if e.Rules.DocumentDiffsEnabled() {
		deliveryRefs = sessionpolicy.Union(e.Rules.DocumentDiffRefs, refs)
	}
	for _, ref := range deliveryRefs {
		full := slices.Contains(refs, ref)
		includeDiff := e.Rules.DocumentDiffsEnabled() && (slices.Contains(n.RefDocs, ref) || slices.Contains(e.Rules.DocumentDiffRefs, ref))
		// Never attach a raw patch to a compressed or selector-limited reference.
		for _, part := range e.Plan.Template.Parts {
			for _, slot := range part.Slots {
				if slot.Ref == ref && (slot.View != "full" || slot.Selector != "") {
					includeDiff = false
				}
			}
		}
		var text, revision string
		if attachment != "" && ref == frozen.QueuedDocument {
			text, revision = attachment, "attachment"
		} else if path, ok := strings.CutPrefix(ref, "DesignDoc/"); ok && r.workDocs != nil {
			repo, path, _ := strings.Cut(path, "/")
			store := r.workDocs.Load()
			if store == nil {
				return "", nil, fmt.Errorf("design source unavailable")
			}
			doc, err := (*store).Read(repo, path)
			if err != nil {
				return "", nil, fmt.Errorf("无法读取工作引用 %s", ref)
			}
			text, revision = doc.ContentStr, doc.Sha
			if includeDiff {
				change := workDocumentDiff{After: revision, Status: "unavailable"}
				if old, err := apiserver.PreviousDesignDocument(ctx, *store, doc); err == nil {
					var base, previous string
					if old != nil {
						base, previous = old.Sha, old.ContentStr
					}
					change = documentDiff(ref, base, revision, previous, text, &diffBudget)
				}
				diffs[ref] = change
			}
		} else {
			k, s, key, err := sessionpolicy.Split(ref)
			if err != nil || k != "Rule" && k != schemelib.KindDoc || s != "global" && s != run.WorkScope() || k == schemelib.KindDoc && !repository.DocumentAllowed(ctx, s, "read") {
				return "", nil, fmt.Errorf("不可读取工作引用 %s", ref)
			}
			obj, err := r.repo.Get(ctx, k, s, key)
			if err != nil {
				return "", nil, err
			}
			text, revision = string(obj.Content), fmt.Sprint(obj.ResourceVersion)
			if includeDiff && k == schemelib.KindDoc {
				diffs[ref] = objectDocumentDiff(ctx, r.repo, obj, ref, text, &diffBudget)
			}
		}
		hash := workcontext.Hash(text)
		if frozen != nil && frozen.Documents[ref] != hash {
			return "", nil, fmt.Errorf("工作引用与确认的计划不符 %s", ref)
		}
		total += len(text)
		if text == "" || total > 32<<20 {
			return "", nil, fmt.Errorf("empty or oversized reference source: %s", ref)
		}
		if full {
			docs[ref] = workcontext.Source{RawHash: hash, Revision: revision, Body: workflow.RedactSecrets(text)}
		}
	}
	scope = run.WorkScope()
	if scope == "" {
		scope = "global"
	}
	repo, stage := workIdentity(run, n)
	work := n.AgentWorkRef
	if work == "" {
		work = "Workflow/" + scope + "/" + run.Workflow + "/" + n.Name
	}
	partition := e.Partition(scope, work, repo)
	// Handoff belongs to one task, not to every plan sharing its repo.
	// A task without a stable identity can still recover in its own run.
	task := run.Involved
	if !strings.HasPrefix(task, "ChangePlan/") && !strings.Contains(task, "#") {
		task = fmt.Sprintf("run/%d", run.Run)
	}
	key := workcontext.ID([]any{scope, task, repo, work, n.Name, stage, e.Plan.Template, n.RefTags})
	if strings.HasPrefix(task, "ChangePlan/") && partition != "" {
		partition = e.Partition(scope, work, workcontext.ID([]any{task, repo}))
	}
	assembled, err := r.library.Assemble(e.Plan.Template, stage, key, n.RefDocs, n.RefRules, docs)
	if err != nil {
		return "", nil, err
	}
	hashes := map[string]string{}
	if (partition != "" || e.Memory.Uses(sessionpolicy.GraphitiSource)) && len(docs) > 0 {
		for ref, d := range docs {
			hashes[ref] = d.RawHash
		}
		if partition != "" {
			partition = e.Partition(scope, work, workcontext.ID([]any{partition, hashes}))
		}
	}

	var ix *contextidx.Index
	if asm, ok := r.context.(*agentCtxAssembler); ok {
		ix = asm.ix
	}
	var reader sessionpolicy.Reader = r.repo
	if ledger, ok := r.repo.(sessionpolicy.Ledger); ok && e.Memory.Uses(sessionpolicy.GraphitiSource) && run.Delivery != nil && r.library != nil {
		reader = &graphWorkerMemory{Reader: r.repo, Ledger: ledger, lib: r.library, run: run, memory: e.MemoryRef, hashes: hashes}
	}
	recalled, usage := e.RecallPinnedWorker(ctx, reader, ix, partition, n.Prompt, refs, n.RefTags, assembled.Favored, time.Now(), hashes)
	providers := make(map[string]int64)
	for ref, rev := range e.Versions {
		if strings.HasPrefix(ref, schemelib.KindProvider+"/") {
			providers[ref] = rev
		}
	}
	workInput := map[string]any{"ref": work, "providers": providers, "capabilities": workCapabilities(ctx, r.repo, e.Versions), "task": n.Task, "refDocs": n.RefDocs, "refRules": n.RefRules, "references": assembled.References, "contextPack": assembled, "refTags": n.RefTags, "tagRules": n.TagRules, "tools": n.Tools, "startup": n.Startup, "outputs": n.Outputs, "deniedTools": e.Rules.DeniedTools, "memory": recalled}
	if len(diffs) > 0 {
		workInput["documentDiffs"] = diffs
	}
	inputs["work"] = workInput
	return partition, map[string]any{"memory": usage, "versions": e.Versions, "manifest": assembled.Manifest, "contextBytes": assembled.Bytes, "contextBudgetBytes": assembled.Budget, "changes": assembled.Changes}, nil
}

func (r *connectorAgentRuntime) writeExperience(ctx context.Context, run workflow.RunRecord, n workflow.NodeView, e sessionpolicy.Effective, partition string, result connectorAgentReceipt, response string, verified bool) {
	if !e.Memory.Enabled || !e.Memory.Writeback {
		return
	}
	var data struct {
		Lessons []string `json:"lessons"`
		Files   []string `json:"filesTouched"`
		Verdict string   `json:"verdict"`
	}
	parseErr := json.Unmarshal([]byte(workResponse(response, result.Decision)), &data)
	if result.Decision == "blocked" || data.Verdict == "blocked" {
		data.Verdict = "blocked"
		data.Lessons = nil
	} else if e.Memory.Uses(sessionpolicy.GraphitiSource) && (!verified || result.Decision != "advance") {
		// Only the independent connector verdict may promote a Graphiti
		// lesson. Unverified handoff remains in the run's context record.
		return
	} else if parseErr != nil || data.Verdict != "done" {
		// An execution receipt alone cannot attest a lesson or a business result.
		return
	}
	clean := func(items []string) []string {
		out := []string{}
		for _, item := range items {
			if item = strings.TrimSpace(item); item != "" && len(item) <= 2048 && workflow.RedactSecrets(item) == item {
				out = append(out, item)
			}
			if len(out) >= 20 {
				break
			}
		}
		return out
	}
	wb := repository.SessionWriteback{Mode: "work-memory", Note: "work-event/" + workcontext.ID([]any{run.Run, n.Name, workflow.AttemptID(run), result.SessionID}), At: time.Now().UTC().Format(time.RFC3339Nano), Resource: partition, SessionID: result.SessionID, Subject: n.AgentRef, Verdict: data.Verdict, FilesTouched: clean(data.Files), Lessons: clean(data.Lessons)}
	// Without a repository binding retain the receipt privately for this run only.
	if partition == "" {
		wb.Resource = fmt.Sprintf("run/%d/%s", run.Run, n.Name)
	}
	store, ok := r.repo.(repository.SessionConfigStore)
	if !ok || store.AppendSessionWriteback(ctx, wb) != nil {
		if r.ops != nil && r.ops.runs != nil {
			r.ops.runs.AppendHistory(run.Run, "work-memory", "经验未写入，工作已完成")
		}
	}
}

func workResponse(summary, decision string) string {
	value := strings.TrimSpace(summary)
	if decision != "" {
		value = strings.TrimSpace(strings.TrimSuffix(value, "[decision:"+decision+"]"))
	}
	if strings.HasPrefix(value, "```json\n") && strings.HasSuffix(value, "```") {
		value = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(value, "```json\n"), "```"))
	}
	return value
}

// Only prior, admitted WorkSchemes are visible within a dry-run. In particular
// a bootstrap template can never stand in for an Agent, Provider or rule.
type workPreview struct {
	sessionpolicy.Reader
	works []*repository.Object
}

func (p workPreview) Get(ctx context.Context, kind, scope, name string) (*repository.Object, error) {
	if kind == schemelib.KindWorkScheme || kind == schemelib.KindAgentWorkScheme {
		for _, o := range p.works {
			if o != nil && o.Kind == kind && o.Scope == scope && o.Name == name {
				return o, nil
			}
		}
	}
	return p.Reader.Get(ctx, kind, scope, name)
}

// resolveTaskTemplate 解析节点 Params.task 的模板引用：对象（global/系统域）优先，
// 内置常见契约（defaults TaskTemplates）按名兜底；返回契约、规范引用、摘要与对象版本。
func resolveTaskTemplate(ctx context.Context, src sessionpolicy.Reader, scope string, raw any) (*schemelib.TaskTemplateSpec, string, string, int64, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, "", "", 0, fmt.Errorf("Params.task 须为 {template, values} 映射")
	}
	refText, _ := m["template"].(string)
	refText = strings.TrimSpace(refText)
	if refText == "" {
		return nil, "", "", 0, fmt.Errorf("Params.task.template 缺席")
	}
	ref := refText
	if !strings.Contains(refText, "/") {
		ref = schemelib.KindTaskTemplate + "/global/" + refText
	}
	kind, tmplScope, name, err := sessionpolicy.Split(ref)
	if err != nil || kind != schemelib.KindTaskTemplate || name == "" || strings.ContainsAny(name, `/\`) {
		return nil, "", "", 0, fmt.Errorf("任务模板引用无效 %q", refText)
	}
	if tmplScope != "global" && tmplScope != scope {
		return nil, "", "", 0, fmt.Errorf("任务模板 %s 不在本次工作域", ref)
	}
	var doc struct {
		Spec *schemelib.TaskTemplateSpec `yaml:"spec"`
	}
	rv, rerr := sessionpolicy.Read(ctx, src, ref, &doc)
	if rerr == nil && doc.Spec != nil {
		if err := sessionpolicy.ValidateTaskContract(doc.Spec); err != nil {
			return nil, "", "", 0, fmt.Errorf("任务模板 %s 契约无效: %w", ref, err)
		}
		return doc.Spec, ref, sessionpolicy.TaskTemplateDigest(doc.Spec), rv, nil
	}
	builtin := sessionpolicy.DefaultTaskTemplates()[name]
	if builtin == nil {
		return nil, "", "", 0, fmt.Errorf("任务模板 %s 不在册", ref)
	}
	if err := sessionpolicy.ValidateTaskContract(builtin); err != nil {
		return nil, "", "", 0, fmt.Errorf("内置任务模板 %s 契约无效: %w", name, err)
	}
	return builtin, ref, sessionpolicy.TaskTemplateDigest(builtin), 0, nil
}

// taskValues 取 Params.task.values（缺席=空表）。
func taskValues(raw any) map[string]any {
	m, _ := raw.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	values, _ := m["values"].(map[string]any)
	if values == nil {
		return map[string]any{}
	}
	return values
}
