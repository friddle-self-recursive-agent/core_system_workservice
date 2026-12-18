package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"gopkg.in/yaml.v3"
)

type connectorAgentRuntime struct {
	repo           repository.Repository
	ops            *opsRunBridge
	events         *eventpub.Publisher
	context        workflow.AgentContextAssembler
	workflowDesign *atomic.Pointer[workflowDesignReader]
	workDocs       *atomic.Pointer[apiserver.DesignDocs]
	access         func(context.Context, *repository.Object) context.Context
}

var codexRuntimeModelLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

type connectorAgentReceipt struct {
	ResumeKey       string   `json:"resumeKey,omitempty"`
	SessionID       string   `json:"sessionId"`
	Status          string   `json:"status"`
	Decision        string   `json:"decision"`
	Summary         string   `json:"summary"`
	Model           string   `json:"model"`
	ReasoningEffort string   `json:"reasoningEffort"`
	Messages        []string `json:"messages"`
	MessagesOmitted int      `json:"messagesOmitted"`
	Delivery        *struct {
		Branch, Commit, Bundle string
	} `json:"delivery,omitempty"`
}

type codexCheckout struct {
	Repository string `json:"repository"`
	Base       string `json:"base"`
	Branch     string `json:"branch"`
	Companion  string `json:"companion,omitempty"`
}

type connectorAgentRequest struct {
	Prompt          string                     `json:"prompt"`
	Startup         []workflow.AgentCapability `json:"startup,omitempty"`
	Model           string                     `json:"model"`
	ReasoningEffort string                     `json:"reasoningEffort,omitempty"`
	IncludeMessages bool                       `json:"includeMessages"`
	Checkout        *codexCheckout             `json:"checkout,omitempty"`
}

func (p agentCLIProvider) sessionRequest(prompt, model string) connectorAgentRequest {
	model = strings.TrimSpace(model)
	if model == "" {
		model = strings.TrimSpace(p.Spec.Config.DefaultModel)
	}
	return connectorAgentRequest{
		Prompt: prompt, Model: model, IncludeMessages: true,
		ReasoningEffort: strings.TrimSpace(p.Spec.Config.ReasoningEffort),
	}
}

func (r connectorAgentReceipt) applyRuntimeModel(snapshot *workflow.LLMSnapshot) {
	if r.SessionID == "" || !codexRuntimeModelLabel.MatchString(r.Model) || workflow.RedactSecrets(r.Model) != r.Model {
		return
	}
	snapshot.Model = r.Model
	snapshot.ModelSource = "codex-session"
	if codexRuntimeModelLabel.MatchString(r.ReasoningEffort) && workflow.RedactSecrets(r.ReasoningEffort) == r.ReasoningEffort {
		snapshot.ReasoningEffort = r.ReasoningEffort
	}
}

func (b *agentCLIBridge) spawnConnectorAgent(run workflow.RunRecord, node workflow.NodeView, req workflow.AgentCLISpawnRecord) {
	rec := b.spawns.Dispatch(req)
	if rec.Seq == 0 {
		return
	}
	event := eventpub.Request{Type: workflow.SignalAgentCLIDone, Run: run.Run,
		Involved: "Workflow/global/" + run.Workflow, DedupKey: fmt.Sprintf("agent-cli:%d:%s:%d", run.Run, node.Name, rec.Seq)}
	if b.local == nil {
		b.failConnectorAgent(run, node, event, "ConnectorOps Agent 执行器未启用")
		return
	}
	session, decision, err := b.local.invoke(run, node)
	if err != nil {
		b.failConnectorAgent(run, node, event, err.Error())
		return
	}
	b.spawns.AttachSession(rec.Seq, session, "")
	b.runs.AttachAgentCLISessionID(run.Run, session)
	event.SessionID, event.Decision = session, decision
	if _, err := b.local.events.PublishAs(event, eventpub.SourceAgent); err != nil {
		b.failConnectorAgent(run, node, event, "Agent CLI 完成事件无法归档")
	}
}

func (b *agentCLIBridge) failConnectorAgent(run workflow.RunRecord, node workflow.NodeView, event eventpub.Request, note string) {
	if b.runs == nil {
		return
	}
	b.runs.AppendHistory(run.Run, "agentcli-receipt", truncateNote(note))
	event.Level, event.Note = "error", truncateNote(note)
	if b.local != nil {
		if _, err := b.local.events.PublishAs(event, eventpub.SourceAgent); err == nil {
			return
		}
	}
	b.spawns.MarkCompleted(run.Run, node.Name, workflow.SpawnAgentCLIFailed)
	b.runs.AgentCLISignal(workflow.TriggerRecord{Type: event.Type, TargetRun: run.Run,
		Involved: event.Involved, Level: event.Level}, event.SessionID)
}

func (r *connectorAgentRuntime) invoke(run workflow.RunRecord, node workflow.NodeView) (string, string, error) {
	return r.invokeContext(context.Background(), run, node)
}

func (r *connectorAgentRuntime) invokeContext(parent context.Context, run workflow.RunRecord, node workflow.NodeView) (string, string, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()
	return r.invokeRound(ctx, run, node, nil)
}

func (r *connectorAgentRuntime) invokeRound(ctx context.Context, run workflow.RunRecord, node workflow.NodeView, answers []workflowClarification) (string, string, error) {
	original := node
	var policy sessionpolicy.Effective
	bound := node.AgentWorkRef != "" || len(node.Imports) > 0
	if bound {
		var err error
		policy, err = resolveWorker(ctx, r.repo, run.WorkflowScope, &node)
		if err != nil {
			return "", "", err
		}
	}
	if strings.TrimSpace(node.Prompt) == "" {
		return "", "", fmt.Errorf("ConnectorOps Agent 缺有效 prompt")
	}
	provider, config, privateConfig, files, err := r.prepareRuntime(ctx, node)
	if err != nil {
		return "", "", err
	}
	inputs := workflowAgentInputs(run, node, r.ops.memo)
	askEnabled, _ := node.Params["agentQuestions"].(bool)
	if askEnabled {
		if repo, _ := node.Params["checkoutRepository"].(string); repo != "" {
			return "", "", fmt.Errorf("有写入副作用的检出节点不支持问答重入")
		}
		node.Prompt += "\n" + questionContract
		inputs["clarifications"] = answers
	}
	if r.events != nil {
		policies, refs, err := workflowRuleInputs(r.events.Sch, run)
		if err != nil {
			return "", "", err
		}
		if len(policies) > 0 {
			inputs["workflowRules"] = policies
			node.RefRules = append(append([]string(nil), node.RefRules...), refs...)
		}
	}
	if !bound && len(provider.imports) > 0 {
		scope := run.WorkflowScope
		if scope == "" {
			scope = "global"
		}
		versions := map[string]int64{}
		for _, ref := range provider.imports {
			capability, err := loadCapability(ctx, r.repo, scope, ref, versions)
			if err != nil {
				return "", "", err
			}
			node.Startup = append(node.Startup, capability)
		}
		inputs["startup"] = node.Startup
	}
	if r.workflowDesign != nil {
		design, err := (*r.workflowDesign.Load())(run)
		if err != nil {
			return "", "", err
		}
		if design != "" {
			inputs["workflowDesign"] = design
		}
	}
	var checkout *codexCheckout
	if repo, _ := node.Params["checkoutRepository"].(string); repo != "" {
		base, _ := node.Params["checkoutBase"].(string)
		if r.ops.runs == nil || run.ParentRun == 0 || base == "" || len(files) != 0 {
			return "", "", fmt.Errorf("Codex 开发检出需要已判断的父运行、基础分支和独立开发 Provider")
		}
		parent, ok := r.ops.runs.RunOf(run.ParentRun)
		var judgment struct {
			Route    string
			PlanItem map[string]any
		}
		err := json.Unmarshal(nodeExecutionOutput(parent, "result"), &judgment)
		plan := judgment.PlanItem
		if !ok || err != nil || judgment.Route != "development" || plan["repo"] != repo || plan["action"] != "fix" {
			return "", "", fmt.Errorf("Codex 开发检出未匹配父流程确认的仓库和执行计划")
		}
		companion, _ := node.Params["checkoutCompanion"].(string)
		checkout = &codexCheckout{Repository: repo, Base: base, Branch: fmt.Sprintf("agent/run-%d", run.Run), Companion: companion}
		inputs["planItem"] = plan
		inputs["checkout"] = checkout
	}
	var pack map[string]any
	var partition string
	if bound {
		partition, pack, err = r.workerContext(ctx, run, node, policy, inputs)
		if err != nil {
			return "", "", err
		}
		if policy.Memory.Enabled && policy.Memory.Writeback {
			inputs["experienceFormat"] = "Return a JSON object with declared output keys plus verdict (done or blocked), filesTouched (path array) and lessons (short reusable facts only, no secrets)."
		}
	}
	raw, err := json.Marshal(inputs)
	if err != nil {
		return "", "", fmt.Errorf("Agent 节点输入无法编码")
	}
	if !bound && r.context != nil {
		pack = r.context.Pack(run.Involved, node.Prompt+" "+string(raw))
	}
	prompt := node.Prompt + "\n\nWorkflow context (JSON):\n" + string(raw)
	if text, _ := pack["prompt"].(string); strings.TrimSpace(text) != "" {
		text = workflow.RedactSecrets(text)
		pack["prompt"] = text
		prompt += "\n\n" + text
	}
	request := provider.sessionRequest(prompt, node.Model)
	request.Checkout = checkout
	request.Startup = node.Startup
	params, err := json.Marshal(request)
	if err != nil {
		return "", "", fmt.Errorf("Codex Agent 请求无法编码")
	}
	snapshot := workflow.NewLLMSnapshot(node.Name, node.Phase, node.Op, "connector-agent", node.Prompt, string(raw),
		request.Model, provider.ref, pack, append(append([]string{node.AgentRef, "ConnectorOps/global/" + node.Connector}, node.RefDocs...), node.RefRules...))
	if request.Model != "" {
		snapshot.ModelSource = "configured"
		snapshot.RequestedModel = snapshot.Model
	}
	if workflow.RedactSecrets(request.ReasoningEffort) == request.ReasoningEffort {
		snapshot.RequestedReasoningEffort = request.ReasoningEffort
	}
	reply, err := invokeConnectorRuntime(ctx, r.repo, r.ops.secrets, config, node.Op, params, privateConfig)
	var result connectorAgentReceipt
	validReceipt := err == nil && len(reply) <= 512<<10 && json.Unmarshal(reply, &result) == nil && result.SessionID != ""
	compact := reply
	response := result.Summary
	if validReceipt && len(result.Messages) > 0 {
		response = result.Messages[len(result.Messages)-1]
		var fields map[string]json.RawMessage
		if json.Unmarshal(reply, &fields) == nil {
			delete(fields, "messages")
			compact, _ = json.Marshal(fields)
		}
	}

	if validReceipt && (len(result.Messages) > 0 || result.ResumeKey != "") && r.ops.runs != nil {
		resume := agentResumeReference(node, provider.ref, config, result)
		ref, err := r.archiveConnectorConversation(ctx, run, node, prompt, result, resume)
		if err != nil {
			r.ops.runs.AppendHistory(run.Run, "agentcli-transcript", "Codex 会话正文归档失败")
			fmt.Fprintf(os.Stderr, "cored: Agent 会话归档失败（run=%d node=%s）: %v\n", run.Run, node.Name, err)
		} else {
			snapshot.Refs = append(snapshot.Refs, ref.DocKind+"/"+ref.DocScope+"/"+ref.DocName)
		}
	}

	if r.ops.runs != nil {
		if err == nil {
			if validReceipt {
				result.applyRuntimeModel(&snapshot)
			}
			if validReceipt && response != "" {
				r.ops.runs.AttachLLMSnapshot(run.Run, snapshot.WithResponse(response).WithAgentReply(response))
			} else {
				r.ops.runs.AttachLLMSnapshot(run.Run, snapshot.WithResponseAbsent("connector-conversation-unavailable"))
			}
		} else {
			r.ops.runs.AttachLLMSnapshot(run.Run, snapshot.WithResponseAbsent("connector-call-failed"))
		}
	}
	if err != nil {
		return "", "", err
	}
	if contract := r.ops.schemeFor(ctx, node); contract != nil {
		if err := contract.ValidateResponse(node.Op, reply, 0); err != nil {
			return "", "", err
		}
	}
	if !validReceipt {
		return "", "", fmt.Errorf("Codex ConnectorOps 缺少完成会话锚")
	}

	// Archive a session receipt independently of the node's downstream output contract.
	if r.ops.runs != nil && !r.ops.runs.RecordArtifact(run.Run, workflow.NodeArtifact{
		Node: node.Name, Phase: node.Phase, Kind: "AgentSessionReceipt",
		Name: node.Name + ":" + result.SessionID, Role: "session", Summary: workflow.RedactSecrets(string(compact)),
	}) {
		return "", "", fmt.Errorf("Agent 会话回执无法归档")
	}
	if checkout != nil && result.Decision == "advance" &&
		(result.Delivery == nil || result.Delivery.Branch != checkout.Branch || result.Delivery.Commit == "" || result.Delivery.Bundle == "") {
		return "", "", fmt.Errorf("Codex 开发未交付已核验的分支提交")
	}
	if result.Status != "completed" {
		return "", "", fmt.Errorf("Codex 会话执行失败，详见节点会话回执")
	}
	if askEnabled {
		q, err := explicitQuestion(response, result.Decision)
		if err != nil {
			return "", "", err
		}
		if q != "" {
			if len(answers) >= 3 || r.ops.runs == nil {
				return "", "", fmt.Errorf("超过节点提问上限或运行不可用")
			}
			store := assembledQuestionsStore
			detail, err := waitForWorkflowDetail(ctx, store, run, node, result.SessionID, q)
			if err != nil {
				return "", "", err
			}
			current, ok := r.ops.runs.RunOf(run.Run)
			if !ok || current.Status != workflow.RunSuspended || current.SuspendWhy != workflow.SuspendAgentCLI || current.Phase != node.Phase || !workflow.LastSuspendedAt(current).Equal(workflow.LastSuspendedAt(run)) || ctx.Err() != nil {
				_ = store.MarkResumed(detail.CallID, false, "节点等待已结束")
				return "", "", fmt.Errorf("节点已变化，拒绝向其他节点投递答案")
			}
			if err := store.MarkResumed(detail.CallID, true, ""); err != nil {
				return "", "", err
			}
			return r.invokeRound(ctx, run, original, append(answers, detail))
		}
	}
	if len(node.Outputs) > 0 {
		output, err := connectorAgentOutputs(node.Outputs, compact, response, result.Decision, bound)
		if err == nil && bound {
			var out map[string]json.RawMessage
			err = json.Unmarshal(output, &out)
			for _, key := range policy.Rules.RequiredOutputs {
				if len(out[key]) == 0 || string(out[key]) == "null" || string(out[key]) == `""` {
					return "", "", fmt.Errorf("缺少规则要求的工作产物 %s", key)
				}
			}
		}
		if err != nil {
			return "", "", fmt.Errorf("Agent 会话结果无法编码")
		}
		if err := recordExecutionOutputs(r.ops.runs, run, node, output); err != nil {
			return "", "", err
		}
	}
	if bound {
		r.writeExperience(ctx, run, node, policy, partition, result, response)
	}
	return result.SessionID, result.Decision, nil
}

func connectorAgentOutputs(outputs []string, receipt json.RawMessage, summary, decision string, strict ...bool) ([]byte, error) {
	result := map[string]json.RawMessage{"result": receipt}
	var structured map[string]json.RawMessage
	for _, key := range outputs {
		if key == "result" || (len(strict) == 0 || !strict[0]) && key != "planItem" && key != "diff" {
			continue
		}
		if structured == nil {
			value := workResponse(summary, decision)
			if err := json.Unmarshal([]byte(value), &structured); err != nil || structured == nil {
				return nil, fmt.Errorf("Codex Agent 未按节点声明返回结构化结果")
			}
		}
		result[key] = structured[key]
	}
	return json.Marshal(result)
}

type agentCLIProvider struct {
	imports []string
	ref     string
	proxy   string
	machine string
	Spec    struct {
		Connector string `yaml:"connector"`
		Auth      struct {
			Scheme string `yaml:"scheme"`
			Secret struct {
				Source string `yaml:"source"`
			} `yaml:"secret"`
		} `yaml:"auth"`
		Config struct {
			BaseURL         string            `yaml:"baseUrl"`
			DefaultModel    string            `yaml:"defaultModel"`
			ReasoningEffort string            `yaml:"reasoningEffort"`
			CredentialFiles map[string]string `yaml:"credentialFiles"`
		} `yaml:"config"`
	} `yaml:"spec"`
}

func (r *connectorAgentRuntime) prepareRuntime(ctx context.Context, node workflow.NodeView) (provider agentCLIProvider,
	config connectorAuthConfig, private json.RawMessage, files map[string]string, err error) {
	obj, err := r.repo.Get(ctx, "ConnectorOps", "global", node.Connector)
	if err != nil {
		return provider, config, nil, nil, fmt.Errorf("Agent ConnectorOps 声明不可读")
	}
	config, err = parseConnectorAuthConfig(obj)
	if err != nil || config.cli == nil || config.value("chrootImage") == "" {
		return provider, config, nil, nil, fmt.Errorf("Agent ConnectorOps 缺 CLI 或 chroot 镜像声明")
	}
	authScheme := config.value("agentAuthScheme")
	if authScheme == "" {
		authScheme = "codex-auth-file"
	}
	provider, err = r.provider(ctx, node, authScheme)
	if err != nil {
		return provider, config, nil, nil, err
	}
	value, err := r.ops.secrets.Resolve(provider.Spec.Auth.Secret.Source)
	if err != nil || strings.TrimSpace(value) == "" {
		return provider, config, nil, nil, fmt.Errorf("Agent Provider 授权不可用")
	}
	auth, err := agentRuntimeAuth(authScheme, provider.Spec.Config.BaseURL, value)
	if err != nil {
		return provider, config, nil, nil, err
	}
	files = map[string]string{}
	for name, ref := range provider.Spec.Config.CredentialFiles {
		if (name != "kubeconfig" && name != "gitCredentials") || !strings.HasPrefix(ref, "secret:") {
			return provider, config, nil, nil, fmt.Errorf("Agent Provider 工具凭据配置不可用")
		}
		file, err := r.ops.secrets.Resolve(ref)
		if err != nil || file == "" {
			return provider, config, nil, nil, fmt.Errorf("Agent Provider 工具授权文件不可用")
		}
		files[name] = file
	}
	if provider.machine != "" {
		config.Spec.Remote.Provider = provider.machine
	}
	privateConfig, err := json.Marshal(map[string]any{
		"image": config.value("chrootImage"), "auth": auth,
		"credentialFiles": files, "proxy": provider.proxy,
		"enableResume": config.value("terminalOp") != "",
	})
	if err != nil {
		return provider, config, nil, nil, fmt.Errorf("Agent Provider 运行配置无法编码")
	}
	return provider, config, privateConfig, files, nil
}

func agentRuntimeAuth(scheme, baseURL, value string) (json.RawMessage, error) {
	switch scheme {
	case "bearer":
		return json.Marshal(struct {
			APIKey  string `json:"apiKey"`
			BaseURL string `json:"baseUrl"`
		}{strings.TrimSpace(value), strings.TrimSpace(baseURL)})
	case "codex-auth-file", "opencode-auth-file", "pi-auth-file":
		if json.Valid([]byte(value)) {
			return json.RawMessage(value), nil
		}
	}
	return nil, fmt.Errorf("Agent Provider 授权格式不可用")
}

func (r *connectorAgentRuntime) provider(ctx context.Context, node workflow.NodeView, authScheme string) (agentCLIProvider, error) {
	var provider agentCLIProvider
	scope, name := serviceAgentKey(node.AgentRef)
	if scope == "" || name == "" || r.ops.secrets == nil {
		return provider, fmt.Errorf("ConnectorOps Agent 缺有效 Agent 引用或秘密库")
	}
	obj, err := r.repo.Get(ctx, "Agent", scope, name)
	if err != nil {
		return provider, fmt.Errorf("ConnectorOps Agent 引用不可读")
	}
	var agent struct {
		Spec struct {
			Provider string `yaml:"defaultProvider"`
			Startup  struct {
				Imports []string `yaml:"imports"`
			} `yaml:"startup"`
			ProxyProvider string `yaml:"proxyProvider"`
			Remote        struct {
				Provider string `yaml:"provider"`
			} `yaml:"remote"`
		} `yaml:"spec"`
	}
	if yaml.Unmarshal(obj.Content, &agent) != nil {
		return provider, fmt.Errorf("ConnectorOps Agent 声明不可读")
	}
	ref := globalProviderName(agent.Spec.Provider)
	if ref == "" {
		return provider, fmt.Errorf("ConnectorOps Agent 缺全局 Provider 引用")
	}
	obj, err = r.repo.Get(ctx, "Provider", "global", ref)
	if err != nil || yaml.Unmarshal(obj.Content, &provider) != nil {
		return provider, fmt.Errorf("ConnectorOps Agent Provider 不可读")
	}
	connectorRef := strings.TrimPrefix(provider.Spec.Connector, "ConnectorOps/global/")
	if connectorRef != node.Connector || provider.Spec.Auth.Scheme != authScheme ||
		!strings.HasPrefix(provider.Spec.Auth.Secret.Source, "secret:") {
		return provider, fmt.Errorf("ConnectorOps Agent Provider 缺匹配的连接器及授权 Secret 引用")
	}
	if agent.Spec.ProxyProvider != "" {
		proxy, err := r.proxy(ctx, agent.Spec.ProxyProvider)
		if err != nil {
			return provider, err
		}
		provider.proxy = proxy
	}
	provider.imports = agent.Spec.Startup.Imports
	provider.machine = agent.Spec.Remote.Provider
	provider.ref = "Provider/global/" + ref
	return provider, nil
}

func globalProviderName(ref string) string {
	ref = strings.TrimSpace(ref)
	if prefix, rest, ok := strings.Cut(ref, "/"); ok && strings.EqualFold(prefix, "provider") {
		ref = strings.TrimPrefix(rest, "global/")
	}
	if strings.Contains(ref, "/") {
		return ""
	}
	return ref
}

func (r *connectorAgentRuntime) proxy(ctx context.Context, ref string) (string, error) {
	name := globalProviderName(ref)
	if name == "" {
		return "", fmt.Errorf("Agent 的代理需要全局 Provider 引用")
	}
	obj, err := r.repo.Get(ctx, "Provider", "global", name)
	var doc struct {
		Spec map[string]any `yaml:"spec"`
	}
	if err != nil || yaml.Unmarshal(obj.Content, &doc) != nil {
		return "", fmt.Errorf("Agent 的代理 Provider 不可读")
	}
	typ, err := scheme.ProviderSubtypeOf(doc.Spec)
	if err != nil || typ != scheme.ProviderSubtypeProxy {
		return "", fmt.Errorf("Agent 的代理 Provider 需要 type=proxy")
	}
	endpoint, _ := doc.Spec["endpoint"].(string)
	if err := scheme.ValidateProxyEndpoint(endpoint); err != nil {
		return "", err
	}
	return endpoint, nil
}
