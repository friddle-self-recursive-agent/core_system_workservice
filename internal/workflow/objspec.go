// objspec.go —— 对象 spec 解析面（v0.27 对象声明表解析首段=表投影；v0.28 相位投影+迁移
// 判定接线，workflows 规则 16 下一段）。
// 规则 14 显式迁移表首段（v0.25）只物化了 builtin 表；平台 Workflow 对象的自声明
// （spec.phases 相位序列+spec.transitions 迁移表，scheme.yaml 声明终态形态）随文档面存在。
// v0.27 把声明表首段落为**投影**；v0.28 把相位序列一并投影——投影即点亮判定：相位投影后
// 受理首步/审批信号/异步推进三条判定路径对 object 源自然生效（判定器零改动——stepByTable
// 纯查表落点通用，推进器已完全表驱动，接表即得全量推进语义）。
//
// 零投影口径不稀释：未声明 phases 的对象=零相位投影（phases 恒空→status 恒 triggered，
// 三条判定路径零动作防御面原样生效）——相位投影的闸门=声明面，不在引擎侧特判。
//
// 解耦口径：引擎不感知文档库——解析实现由装配层注入（RunOptions.Specs），本包只定义
// 解析面契约与声明→投影的纯映射；未注入（nil）或未命中=零投影（既有行为面不变）。
package workflow

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"gopkg.in/yaml.v3"
)

// ExecutorDecl 节点 executor 形态（#418 ref 化）：标量（旧形态 dsh|inner，兼容存量）或
// 映射 {ref: "provider-ops/<scope>/<组件>"}（ref 形态——指到供给端组件对象，swap 零改动口径）。
// 其他形态=解码错误（写路径拒绝，fail-closed）。
type ExecutorDecl struct {
	Scalar string // dsh | inner（旧形态）
	Ref    string // provider-ops/<scope>/<组件>（ref 形态）
}

// UnmarshalYAML 双形态解码（标量/映射；其余=显式错误不静默吞）。
func (e *ExecutorDecl) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		e.Scalar = strings.TrimSpace(value.Value)
		return nil
	case yaml.MappingNode:
		var m struct {
			Ref string `yaml:"ref"`
		}
		if err := value.Decode(&m); err != nil {
			return fmt.Errorf("executor 映射形态不可解析: %w", err)
		}
		e.Ref = strings.TrimSpace(m.Ref)
		return nil
	}
	return fmt.Errorf("executor 形态应为标量（dsh|inner）或 {ref: provider-ops/<scope>/<组件>}") //nolint:stylecheck
}

// Word 投影词：ref 形态优先（#418），旧标量透传；空=未声明。
func (e ExecutorDecl) Word() string {
	if e.Ref != "" {
		return e.Ref
	}
	return e.Scalar
}

// PostActionView 收尾归档动作声明投影（Reporting 相位通用解释器动作：如临时 BugDoc 标记失效 invalidate /
// 删除 delete / 保留不删除 keep，或回写 ServiceInstance.status.phase=InSync；用户可自由添加/删除条目）。
type PostActionView struct {
	ID            string `json:"id" yaml:"id"`
	Kind          string `json:"kind" yaml:"kind"`
	TargetDocType string `json:"targetDocType,omitempty" yaml:"targetDocType"`
	Action        string `json:"action,omitempty" yaml:"action"` // invalidate|delete|keep
	TargetPhase   string `json:"targetPhase,omitempty" yaml:"targetPhase"`
	Enabled       bool   `json:"enabled" yaml:"enabled"`
	Title         string `json:"title,omitempty" yaml:"title"`
}

// ApprovalPolicy 审批策略声明投影（2026-11-28 用户裁定「自动审批实际判决」——spec.approval
// mode/autoCriteria/maxRiskLevel 随对象 spec 一次解析随行；mode=agent 不再是盲放行，
// 引擎按 autoCriteria 拉 ops_core_inner_agent 实际判决决，maxRiskLevel 超限回退人审）。
type ApprovalPolicy struct {
	Mode         string `json:"mode,omitempty"`         // human（缺省）| auto（全自动放行）| agent（实际判决）
	AutoCriteria string `json:"autoCriteria,omitempty"` // agent 模式判决准则（判决小 agent 的 user prompt 输入）
	MaxRiskLevel string `json:"maxRiskLevel,omitempty"` // low|medium|high（缺省 low；超限转人工）
	// FirstGrantMemory 授权记忆开关（T-SEC-01b——spec.approval.firstGrantMemory）：同
	// (workflow, action) 首次人工批准后记住，rv 变更/revoke 自动失效；nil=缺省 true（记忆
	// 是安全便利不是安全降级）；显式 false=该 workflow 每次询问。
	FirstGrantMemory *bool `json:"firstGrantMemory,omitempty"`
	// GrantTtl 审批有效期覆写（permission.md 规则 6/7，2026-12-10 裁定）：秒三态
	// 0=一批一效 / -1=永久 / >0=时长窗；nil=未声明（回落 scheme 缺省）。仅 Workflow spec
	// 声明位——Task 覆写在装配面与 scheme 缺省合成后落到 GrantStore。
	GrantTtl     *int64 `json:"grantTtl,omitempty"`
	DiffEnabled  bool   `json:"diffEnabled,omitempty"`  // spec.approvalDiff.enabled（缺省 true）
	DiffAgent    string `json:"diffAgent,omitempty"`    // spec.approvalDiff.agent（缺省 ops_core_inner_agent）
	DiffProvider string `json:"diffProvider,omitempty"` // spec.approvalDiff.provider（缺省 openai-default）
}

// FanoutView 派发声明投影（2026-11-28 用户裁定第四形态 unit=workflow——节点按
// fanout.from/key 读执行计划，派发 N 个子 run，父 run join 挂起等全部子 run 终态后
// fanout-complete 迁移到 merge-results 汇聚）。
type FanoutView struct {
	From     string `json:"from,omitempty"`     // 执行计划文档名/字段（batch-judge 产物）
	Key      string `json:"key,omitempty"`      // 计划项数组键（缺省 items）
	Entry    string `json:"entry,omitempty"`    // 子 run 入口事件（缺省 sub:plan-item）
	Workflow string `json:"workflow,omitempty"` // 子 run 目标 workflow（缺省父 workflow）
}

// NodeView 节点声明投影（2026-11-27 service session 裁决「builtin 的 service 的 agent 可以用
// session 来解决」——引擎消费的最小字段集）：unit=service 的节点在 run 推进落点触发
// ServiceSpawn session 启动面（serviceexec.go）；其余声明字段（refDocs/contextPassing/…）
// 对象 spec 透传不在本投影（消费方=文档面/前端节点表）。
type NodeView struct {
	AgentWorkRef         string            `json:"agentWorkRef,omitempty"`
	Imports              []string          `json:"imports,omitempty"`
	SchemeVersions       map[string]int64  `json:"schemeVersions,omitempty"`
	Startup              []AgentCapability `json:"startup,omitempty"`
	Title                string            `json:"title,omitempty"`
	Name                 string            `json:"name"`                  // 节点名（富声明 name；标量相位=相位名同词）
	Phase                string            `json:"phase"`                 // 相位锚（run.Phase 同词域）
	Unit                 string            `json:"unit,omitempty"`        // connectops|nodeExecute|agent|service|workflow|gate（空=未声明——旧形态透传）
	Executor             string            `json:"executor,omitempty"`    // dsh（缺省，重型通路）| inner（2026-11-28 用户裁定——引擎内置轻量 LLM 通路 ops_core_inner_agent，不拉 session 零启动开销）；#418 起推荐 ref 形态（ExecutorRef——executor: {ref: "provider-ops/global/<组件>"}，供给端可替换）
	ExecutorRef          string            `json:"executorRef,omitempty"` // #418 executor ref 形态投影（executor: {ref: "provider-ops/<scope>/<组件>"}——指到供给端组件对象；查无对象 fail-closed；与 Executor 互斥，ref 形态优先）
	Provider             string            `json:"provider,omitempty"`    // issue #324：unit=agent 的 provider 形态（openai-cli=本机 CLI 子进程通路 agentcli.go；空=DSH 既有通路——scheme.yaml workflow phases/ConnectorOps flow 既有字段，本投影为 agent-cli 启动面消费新增）
	Pool                 string            `json:"pool,omitempty"`        // R17 池选：unit=agent 节点挂 Pool（pool/<name>）——与直挂 agent 正交；解析结果落 run.Agent（装配层注入 PoolAgentResolver，缺席=诚实空）
	Selector             string            `json:"selector,omitempty"`    // R17 池选：选择规则（selector/<name>，缺省 selector/default）——filter→strategy→fallback 纯规则
	Model                string            `json:"model,omitempty"`       // issue #324：provider=openai-cli 的模型形态（随载荷注入 CLI 会话——scheme flow 节点既有字段）
	ModelTier            string            `json:"modelTier,omitempty"`   // issue #324：provider=openai-cli 的模型档（low|standard|high——scheme flow 节点既有字段）
	DocumentDiffRefs     []string          `json:"documentDiffRefs,omitempty"`
	RefDocs              []string          `json:"refDocs,omitempty"`  // issue #324：文档引用注入（system 附件/文件挂载——语义与 DSH agent 同）
	RefRules             []string          `json:"refRules,omitempty"` // issue #324：规则引用注入（system 附件——语义与 DSH agent 同）
	RefTags              []string          `json:"refTags,omitempty"`  // issue #324：默认 ref tag 注入
	TagRules             []string          `json:"tagRules,omitempty"` // issue #324：tag 规则注入
	Tools                []string          `json:"tools,omitempty"`    // issue #324：随身工具授权（CLI 会话工具白名单注入）
	Service              string            `json:"service,omitempty"`  // unit=service：目标系统名（developer-system…）
	AgentRef             string            `json:"agentRef,omitempty"`
	Prompt               string            `json:"prompt,omitempty"`
	Op                   string            `json:"op,omitempty"`            // 调用 op（develop|acceptance|release…）
	Connector            string            `json:"connector,omitempty"`     // unit=connectops：ops 连接器名（connectops-gh/connectops-docs…——2026-11-28 opsrun.go 执行面消费，新载荷键=代际判别器）
	Dispatch             string            `json:"dispatch,omitempty"`      // unit=connectops：三通道 interface|cli|http（空=interface——builtin 默认）
	NodeExecute          string            `json:"nodeExecute,omitempty"`   // unit=nodeExecute：NodeExecuteOps 名（执行面按名查三型声明）
	Params               map[string]any    `json:"params,omitempty"`        // unit=connectops/nodeExecute：op 静态参数
	Role                 string            `json:"role,omitempty"`          // permissionRole（P7 权限随文档——随载荷透传给执行通路）
	ContextFields        []string          `json:"contextFields,omitempty"` // contextPassing.fields（上一轮上下文声明字段——首轮注入载荷）
	ContextPreviousRound bool              `json:"contextPreviousRound,omitempty"`
	EntryEvents          []string          `json:"entryEvents,omitempty"` // 入口事件（多入口投影，与 entry: 迁移行同源）
	// RuleRefs / GlobalRuleRefs 规则引用投影（issue #93）：节点级 ruleRefs/globalRuleRefs
	// 声明原样随 NodeView 前进，approvaldiff 据此按 ref 读规则正文注入 judge prompt；空=未声明。
	RuleRefs       []string    `json:"ruleRefs,omitempty"`
	GlobalRuleRefs []string    `json:"globalRuleRefs,omitempty"`
	Fanout         *FanoutView `json:"fanout,omitempty"` // unit=workflow 派发声明（第四形态）
	// Outputs plan-design 节点产物声明形态（2026-11-29 用户裁决 workflow.md §9c：apply 后
	// 第一个环节=plan session，node {unit: agent, op: plan-design, executor: dsh, outputs:
	// [PlanDoc, ImplDoc]}——本字段=outputs 投影，run 视图据此出产物原文深链）。空=未声明。
	Outputs []string `json:"outputs,omitempty"`
	// Workflow unit=workflow 内联引用目标 workflow（第四形态引用面，2026-11-29 §1.4——含
	// builtin；非 fanout 单实例嵌套 run）。
	Workflow            string `json:"workflow,omitempty"`
	EntryNode           string `json:"entryNode,omitempty"` // 引用目标入口节点名（解析为子 workflow 该节点 entryEvents → entry:<事件> 切入锚）
	RequireChildSuccess bool   `json:"requireChildSuccess,omitempty"`
	// Rollback 节点级回滚四类声明（workflow.md 规则 19 / issue #42）：节点执行失败时按
	// policy/type 走既有通路（connectops/inner/人审/直修）。零值=未声明（回落 workflow 级）。
	Rollback RollbackView `json:"rollback,omitempty"`

	PrerequisiteRef string `json:"prerequisiteRef,omitempty"`
}

// PlanSessionView plan session Scheme Adapter 声明投影（2026-11-29 用户裁决 workflow.md §9c：
// scheme adapter `planSession: {enabled, agent, outputs}`——装配层据此启动重型 dsh session；
// 引擎只消费最小投影字段，不感知文档库/Provider。
type PlanSessionView struct {
	Enabled bool     `json:"enabled"`           // 缺省 false——显式 enabled=true 才点亮 plan session 面
	Agent   string   `json:"agent,omitempty"`   // 执行 agent 锚（spec.adapters.planSession.agent）
	Outputs []string `json:"outputs,omitempty"` // 产物文档类型（PlanDoc/ImplDoc——run 视图产物链接）
}

// SpecView 对象 spec 投影（v0.28 相位投影段——同一份对象声明的两面一次解析：相位序列
// +声明迁移表；2026-11-27 扩展富节点、多入口 entryPoints、agent/auto 审批、postActions 解释器声明；
// 2026-11-27 service session 裁决再扩 Nodes 节点投影——新载荷键=代际判别器）。
type SpecView struct {
	Services        []string
	BindingError    string
	Imports         []string
	MutableTopology bool
	Scope           string
	Phases          []string        // 声明相位序列投影（spec.phases 原样顺序保留；空=未声明）
	Transitions     []TransitionRow // 声明迁移表投影（spec.transitions 原样顺序保留；空=未声明）
	entryPoints     []entryPoint
	ApprovalMode    string           // 审批策略投影（spec.approval.mode=auto|agent 时闸锚自动通过；空=human 缺省）
	Approval        ApprovalPolicy   // 审批策略全投影（autoCriteria/maxRiskLevel/approvalDiff——自动审批实际判决消费）
	BugDocPolicy    string           // 临时 BugDoc 收尾策略投影（invalidate|delete|keep）
	PostActions     []PostActionView // 解释器通用收尾动作清单
	Nodes           []NodeView       // 节点声明投影（富节点 unit/service/op/role——service session 启动面消费）
	Agent           string           // #16 执行 agent 锚（spec.agent / spec.services.agent / spec.services.involved 归一——对象页 run 反查；空=未声明）
	// PlanSession plan session adapter 投影（workflow.md §9c——spec.planSession；零值=未声明，
	// plan-design 节点不启动 session，执行链零翻转）。
	PlanSession *PlanSessionView
	// 以下四声明面为 #39/#42 + H1/H2/H3 的消费投影（retry42.go）：零值=未声明，
	// 既有行为面零翻转。装配层从对象 spec 一次解析随 run 快照前进，运行期零文件 IO。
	Verification VerificationView // spec.verification（验收 mode/conditions/onFail）
	OnFailed     OnFailedView     // spec.onFailed（backoff/maxAttempts/escalate）
	OnEscalate   OnEscalateView   // spec.onEscalate（pause|finish-tick|continue）
	Rollback     RollbackView     // spec.rollback（workflow 级四类回滚细则；节点级优先）
}

type entryPoint struct {
	phase    string
	events   []string
	docTypes []string
}

// documentEntry selects the first matching declared entry when the event has a document filter.
func (v SpecView) documentEntry(rec TriggerRecord) (phase string, filtered bool) {
	kind, _, valid := strings.Cut(rec.Involved, "/")
	for _, entry := range v.entryPoints {
		if !slices.Contains(entry.events, rec.Type) {
			continue
		}
		filtered = filtered || len(entry.docTypes) != 0
		if phase == "" && (len(entry.docTypes) == 0 || (valid && slices.Contains(entry.docTypes, kind))) {
			phase = entry.phase
		}
	}
	if !filtered {
		return "", false
	}
	return phase, true
}

// SpecResolver 对象 spec 解析面（对象声明表解析 v0.27 首段+相位投影 v0.28，workflows
// 规则 16）：按 workflow 锚名解析平台 Workflow 对象的自声明 spec。可选能力（挂起-恢复
// ResumeSink 同款可选能力范式）：装配层未注入=能力缺席，object 源零投影（相位/表皆空
// ——缺口可见口径保持，既有行为面不变）。
type SpecResolver interface {
	// ResolveSpec 返回对象 spec 投影（零缓存：每次现读现投——文档库 git 后端权威，apply
	// 入库即生效热装载跟随）。零值 SpecView=未命中/损坏文档/未声明。
	ResolveSpec(name string) SpecView
}

// SpecFunc 函数适配器（装配层零样板——Lookup 闭包直接成解析面）。
type SpecFunc func(name string) SpecView

// ResolveSpec 实现 SpecResolver。
func (f SpecFunc) ResolveSpec(name string) SpecView { return f(name) }

// docsSpecDecl 文档原文的对象 spec 声明形态（支持标量相位名或富节点声明 {name, phase, entryEvents, ...}）。
type AgentCapability struct {
	Ref        string   `json:"ref"`
	Invocation string   `json:"invocation"`
	Ops        []string `json:"ops"`
}
type docsSpecDecl struct {
	Metadata struct {
		Scope string `yaml:"scope"`
	} `yaml:"metadata"`
	Spec struct {
		Imports        []string    `yaml:"imports"`
		ImmutableNodes *bool       `yaml:"immutableNodes"`
		Phases         []yaml.Node `yaml:"phases"`
		EntryPoints    []struct {
			Node     string   `yaml:"node"`
			Phase    string   `yaml:"phase"`
			Enabled  *bool    `yaml:"enabled"`
			Events   []string `yaml:"events"`
			DocTypes []string `yaml:"docTypes"`
		} `yaml:"entryPoints"`
		Transitions []struct {
			Bind map[string]string `yaml:"bind"`
			From string            `yaml:"from"`
			On   string            `yaml:"on"`
			To   string            `yaml:"to"`
		} `yaml:"transitions"`
		Approval struct {
			Mode             string `yaml:"mode"` // auto|agent|human（其余形态=未声明，human 缺省）
			AutoCriteria     string `yaml:"autoCriteria"`
			MaxRiskLevel     string `yaml:"maxRiskLevel"`
			FirstGrantMemory *bool  `yaml:"firstGrantMemory"` // T-SEC-01b 授权记忆开关（nil=缺省 true）
			GrantTtl         any    `yaml:"grantTtl"`         // 审批有效期三态（0/时长/-1；nil=未声明回落 scheme 缺省）
		} `yaml:"approval"`
		ApprovalDiff struct {
			Enabled  *bool  `yaml:"enabled"`
			Agent    string `yaml:"agent"`
			Provider string `yaml:"provider"`
		} `yaml:"approvalDiff"`
		Agent string `yaml:"agent"` // #16 执行 agent 锚（与 services 二选一）
		// PlanSession plan session adapter（workflow.md §9c——{enabled, agent, outputs}）。
		PlanSession struct {
			Enabled *bool    `yaml:"enabled"`
			Agent   string   `yaml:"agent"`
			Outputs []string `yaml:"outputs"`
		} `yaml:"planSession"`
		Services struct {
			Agent    string `yaml:"agent"`
			Involved []any  `yaml:"involved"`
		} `yaml:"services"`
		Regression struct {
			BugDocPolicy    string           `yaml:"bugDocPolicy"` // invalidate|delete|keep
			CleanTempBugDoc *bool            `yaml:"cleanTempBugDoc"`
			PostActions     []PostActionView `yaml:"postActions"`
		} `yaml:"regression"`
		// #39/#42 + H1/H2/H3 三声明面 + 回滚细则（scheme.yaml workflow spec 已声明前三面，
		// 解析先行消费随后；零值=未声明——不把空声明谎称配置）。
		Verification struct {
			Mode          string `yaml:"mode"`
			Connector     string `yaml:"connector"`
			Op            string `yaml:"op"`
			OnFail        string `yaml:"onFail"`
			MaxRetryLoops int    `yaml:"maxRetryLoops"` // #39 显式上限（缺省 DefaultMaxRetryLoops）
			// MaxVerifyRetries verify-retry 预算（`maxVerifyRetries: ?int` 缺省 3）——同一
			// error findings 集合连续超预算 → failed + Escalate（verify-retry 死循环治理）。
			MaxVerifyRetries int `yaml:"maxVerifyRetries"`
			Conditions       []struct {
				ID       string `yaml:"id"`
				Kind     string `yaml:"kind"`
				Title    string `yaml:"title"`
				Command  string `yaml:"command"`
				Required *bool  `yaml:"required"`
			} `yaml:"conditions"`
		} `yaml:"verification"`
		OnFailed struct {
			Backoff        string `yaml:"backoff"`
			MaxAttempts    int    `yaml:"maxAttempts"`
			RollbackPolicy string `yaml:"rollbackPolicy"`
			Escalate       struct {
				To     string `yaml:"to"`
				Notify string `yaml:"notify"`
			} `yaml:"escalate"`
		} `yaml:"onFailed"`
		OnEscalate struct {
			Action string `yaml:"action"`
			Notify string `yaml:"notify"`
		} `yaml:"onEscalate"`
		Rollback struct {
			Policy      string `yaml:"policy"`
			Type        string `yaml:"type"`
			Description string `yaml:"description"`
			DocRef      string `yaml:"docRef"`
			InverseOp   string `yaml:"inverseOp"`
		} `yaml:"rollback"`
	} `yaml:"spec"`
}

// agentRefName 归一 spec.services.involved 引用 → agent 名（容忍 "Agent/global/<name>"、
// "<scope>/<name>"、裸名、"agent:<name>" 等形态——取末段去 kind/协议前缀；无字符串=空）。
// #16：仅作 run.agent 反查锚，归一失败=空（不把引用原串当 agent 名谎称）。
func agentRefName(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return AgentRefName(s)
}

// AgentRefName agent 引用形态归一导出面（#458 围栏③档装配层消费——workflow spec.agent →
// Agent 对象名，主体断言 role 现读用；与 run.agent 反查同一归一单点零双源）。
func AgentRefName(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	parts := strings.Split(s, "/")
	name := strings.TrimSpace(parts[len(parts)-1])
	if i := strings.LastIndex(name, ":"); i >= 0 {
		name = strings.TrimSpace(name[i+1:])
	}
	if name == "" || name == "global" || name == "builtin" {
		return ""
	}
	return name
}

// parsePhaseNode 解析单条相位节点（标量字符串或富节点 map）→ NodeView（ok=false=不可投影）。
func parsePhaseNode(n yaml.Node) (NodeView, bool) {
	if n.Kind == yaml.ScalarNode {
		if n.Value == "" {
			return NodeView{}, false
		}
		return NodeView{Name: n.Value, Phase: n.Value}, true
	}
	if n.Kind == yaml.MappingNode {
		var m struct {
			Name           string         `yaml:"name"`
			Phase          string         `yaml:"phase"`
			Title          string         `yaml:"title"`
			Unit           string         `yaml:"unit"`
			Service        string         `yaml:"service"`
			AgentRef       string         `yaml:"agentRef"`
			AgentWorkRef   string         `yaml:"agentWorkRef"`
			Imports        []string       `yaml:"imports"`
			Prompt         string         `yaml:"prompt"`
			Op             string         `yaml:"op"`
			Connector      string         `yaml:"connector"`
			Dispatch       string         `yaml:"dispatch"`
			NodeExecute    string         `yaml:"nodeExecute"`
			Params         map[string]any `yaml:"params"`
			Executor       ExecutorDecl   `yaml:"executor"`
			Provider       string         `yaml:"provider"`  // issue #324：unit=agent 的 provider 形态（openai-cli——scheme flow 节点既有字段，本解析为引擎消费新增投影）
			Pool           string         `yaml:"pool"`      // R17：节点挂 Pool（如 pool/agent-pool）——装配层 pool 解析器消费
			Selector       string         `yaml:"selector"`  // R17：选择规则（如 selector/default；缺省 default）
			Model          string         `yaml:"model"`     // issue #324：模型形态
			ModelTier      string         `yaml:"modelTier"` // issue #324：模型档（low|standard|high）
			RefDocs        []string       `yaml:"refDocs"`
			RefRules       []string       `yaml:"refRules"`
			RefTags        []string       `yaml:"refTags"`
			TagRules       []string       `yaml:"tagRules"`
			Tools          []string       `yaml:"tools"`
			Role           string         `yaml:"permissionRole"`
			ContextPassing struct {
				PreviousRound bool     `yaml:"previousRound"`
				Fields        []string `yaml:"fields"`
			} `yaml:"contextPassing"`
			EntryEvents         []string `yaml:"entryEvents"`
			RuleRefs            []string `yaml:"ruleRefs"`
			GlobalRuleRefs      []string `yaml:"globalRuleRefs"`
			Outputs             []string `yaml:"outputs"`
			Workflow            string   `yaml:"workflow"`  // unit=workflow 内联引用目标（非 fanout——2026-11-29 §1.4）
			EntryNode           string   `yaml:"entryNode"` // 引用目标入口节点（doc-apply 等）
			RequireChildSuccess bool     `yaml:"requireChildSuccess"`
			Fanout              struct {
				From     string `yaml:"from"`
				Key      string `yaml:"key"`
				Entry    string `yaml:"entry"`
				Workflow string `yaml:"workflow"`
			} `yaml:"fanout"`
			Rollback struct {
				Policy      string `yaml:"policy"`
				Type        string `yaml:"type"`
				Description string `yaml:"description"`
				DocRef      string `yaml:"docRef"`
				InverseOp   string `yaml:"inverseOp"`
			} `yaml:"rollback"`

			PrerequisiteRef string `yaml:"prerequisiteRef"`
		}
		if err := n.Decode(&m); err != nil {
			return NodeView{}, false
		}
		p := m.Phase
		if p == "" {
			p = m.Name
		}
		if p == "" {
			p = m.Title
		}
		var fanout *FanoutView
		if m.Fanout.From != "" || m.Fanout.Key != "" || m.Fanout.Entry != "" || m.Fanout.Workflow != "" {
			fanout = &FanoutView{From: m.Fanout.From, Key: m.Fanout.Key, Entry: m.Fanout.Entry, Workflow: m.Fanout.Workflow}
		}
		return NodeView{Name: m.Name, Title: m.Title, Phase: p, Unit: m.Unit, Service: m.Service, Op: m.Op, Connector: m.Connector,
			Dispatch: m.Dispatch, NodeExecute: m.NodeExecute, AgentRef: strings.TrimSpace(m.AgentRef), AgentWorkRef: strings.TrimSpace(m.AgentWorkRef), Imports: m.Imports, Prompt: strings.TrimSpace(m.Prompt),
			Params: m.Params, Role: m.Role, Executor: m.Executor.Word(), ExecutorRef: m.Executor.Ref, Provider: strings.TrimSpace(m.Provider),
			Pool: strings.TrimSpace(m.Pool), Selector: strings.TrimSpace(m.Selector),
			Model: strings.TrimSpace(m.Model), ModelTier: strings.TrimSpace(m.ModelTier),
			PrerequisiteRef: strings.TrimSpace(m.PrerequisiteRef),
			RefDocs:         m.RefDocs, RefRules: m.RefRules, RefTags: m.RefTags, TagRules: m.TagRules, Tools: m.Tools,
			ContextFields: m.ContextPassing.Fields, ContextPreviousRound: m.ContextPassing.PreviousRound,
			EntryEvents: m.EntryEvents, Outputs: m.Outputs, Fanout: fanout,
			RuleRefs: m.RuleRefs, GlobalRuleRefs: m.GlobalRuleRefs,
			Workflow: strings.TrimSpace(m.Workflow), EntryNode: strings.TrimSpace(m.EntryNode),
			RequireChildSuccess: m.RequireChildSuccess,
			Rollback: RollbackView{Policy: m.Rollback.Policy, Type: m.Rollback.Type,
				Description: m.Rollback.Description, DocRef: m.Rollback.DocRef, InverseOp: m.Rollback.InverseOp}}, p != ""
	}
	return NodeView{}, false
}

// DocsSpecs 文档面 spec 解析（装配适配）：lookup 由装配层注入（文档库读面按名取 Workflow
// 对象原文），本包只做 spec.phases/spec.transitions 声明 → 投影的映射（引擎不感知 git
// 后端）。零缓存：每次解析现读现投（单次 lookup——相位与表同源同轮）。防御面：lookup
// 未命中/原文不可解析/未声明=零投影（零值 SpecView）。
type DocsSpecs struct {
	Lookup func(name string) (raw []byte, ok bool)
}

// ResolveSpec 实现 SpecResolver：声明→投影纯映射（相位序列与迁移表行 from/on/to 原样，
// 顺序保留；同时支持富节点 phases 与多入口 entryPoints 解释器投影）。
func (d DocsSpecs) ResolveSpec(name string) SpecView {
	if d.Lookup == nil || name == "" {
		return SpecView{}
	}
	raw, ok := d.Lookup(name)
	if !ok {
		return SpecView{}
	}
	var doc docsSpecDecl
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return SpecView{} // 损坏文档不投影（防御性——scheme 校验是写路径权威闸门）
	}
	view := SpecView{Imports: doc.Spec.Imports, Scope: strings.TrimSpace(doc.Metadata.Scope),
		MutableTopology: doc.Spec.ImmutableNodes != nil && !*doc.Spec.ImmutableNodes}
	switch doc.Spec.Approval.Mode {
	case "auto", "agent":
		view.ApprovalMode = doc.Spec.Approval.Mode
	}
	view.Approval = ApprovalPolicy{
		Mode: doc.Spec.Approval.Mode, AutoCriteria: doc.Spec.Approval.AutoCriteria,
		MaxRiskLevel: doc.Spec.Approval.MaxRiskLevel, DiffEnabled: true,
		FirstGrantMemory: doc.Spec.Approval.FirstGrantMemory,
		DiffAgent:        "ops_core_inner_agent", DiffProvider: "openai-default",
	}
	if ttl, ok := scheme.ParseGrantTtl(doc.Spec.Approval.GrantTtl); ok {
		t := ttl
		view.Approval.GrantTtl = &t // Workflow spec 显式声明=覆写 scheme 缺省
	}
	if view.Approval.MaxRiskLevel == "" && view.Approval.Mode == "agent" {
		view.Approval.MaxRiskLevel = "low" // scheme approvalGate 缺省：low 超险回退人审
	}
	if d := doc.Spec.ApprovalDiff; d.Enabled != nil {
		view.Approval.DiffEnabled = *d.Enabled
	}
	if doc.Spec.ApprovalDiff.Agent != "" {
		view.Approval.DiffAgent = doc.Spec.ApprovalDiff.Agent
	}
	if doc.Spec.ApprovalDiff.Provider != "" {
		view.Approval.DiffProvider = doc.Spec.ApprovalDiff.Provider
	}
	// #16 执行 agent 锚（run 投影随行——Agent 对象页按 agent 反查相关运行）：
	// spec.agent 优先 → spec.services.agent → spec.services.involved 首个可归一引用。
	// 全缺席=空（诚实缺席，不把 workflow 名/Owner 谎称 agent）。
	view.Agent = strings.TrimSpace(doc.Spec.Agent)
	if view.Agent == "" {
		view.Agent = strings.TrimSpace(doc.Spec.Services.Agent)
	}
	if view.Agent == "" {
		for _, ref := range doc.Spec.Services.Involved {
			if a := agentRefName(ref); a != "" {
				view.Agent = a
				break
			}
		}
	}
	for _, ref := range doc.Spec.Services.Involved {
		switch v := ref.(type) {
		case string:
			view.Services = append(view.Services, v)
		case map[string]any:
			for _, k := range []string{"ref", "system", "scope", "serviceRef"} {
				if s, ok := v[k].(string); ok {
					view.Services = append(view.Services, s)
				}
			}
		}
	}
	// plan session adapter 投影（workflow.md §9c）：显式 enabled=true 或声明了 agent/outputs
	// 即视为已声明（缺省 enabled=false=零翻转——不把空声明谎称点亮）。节点侧 outputs 仍以
	// 各 plan-design 节点的 outputs 为准；adapter.outputs=全局缺省产物集。
	if ps := doc.Spec.PlanSession; (ps.Enabled != nil && *ps.Enabled) || ps.Agent != "" || len(ps.Outputs) > 0 {
		enabled := ps.Enabled != nil && *ps.Enabled
		view.PlanSession = &PlanSessionView{Enabled: enabled, Agent: strings.TrimSpace(ps.Agent), Outputs: ps.Outputs}
	}
	nodeToPhase := map[string]string{}
	var entryBindings []entryPoint
	for i := range doc.Spec.Phases {
		nv, ok := parsePhaseNode(doc.Spec.Phases[i])
		if !ok {
			continue
		}
		view.Phases = append(view.Phases, nv.Phase)
		if nv.Name != "" {
			nodeToPhase[nv.Name] = nv.Phase
		}
		view.Nodes = append(view.Nodes, nv)
		if len(nv.EntryEvents) > 0 {
			entryBindings = append(entryBindings, entryPoint{phase: nv.Phase, events: nv.EntryEvents})
		}
	}
	for _, ep := range doc.Spec.EntryPoints {
		if ep.Enabled != nil && !*ep.Enabled {
			continue
		}
		target := ep.Phase
		if target == "" && ep.Node != "" {
			target = nodeToPhase[ep.Node]
			if target == "" && slices.Contains(view.Phases, ep.Node) {
				target = ep.Node
			}
		}
		if target != "" && len(ep.Events) > 0 {
			entry := entryPoint{phase: target, events: ep.Events, docTypes: ep.DocTypes}
			entryBindings = append(entryBindings, entry)
			view.entryPoints = append(view.entryPoints, entry)
		}
	}
	if rows := doc.Spec.Transitions; len(rows) > 0 {
		view.Transitions = make([]TransitionRow, 0, len(rows))
		seen := map[[3]string]bool{}
		for _, r := range rows {
			key := [3]string{r.From, r.On, r.To}
			if strings.HasPrefix(r.On, "entry:") && seen[key] {
				continue
			}
			seen[key] = true
			view.Transitions = append(view.Transitions, TransitionRow{From: r.From, On: r.On, To: r.To, Bind: r.Bind})
		}
	}
	// 多节点入口（entryPoints / entryEvents）补充为显式 entry:<Event> 迁移行（若尚未显式声明）。
	if len(view.Phases) > 0 && len(entryBindings) > 0 {
		first := view.Phases[0]
		existing := map[string]bool{}
		for _, tr := range view.Transitions {
			existing[tr.From+"|"+tr.On] = true
		}
		for _, eb := range entryBindings {
			if eb.phase == "" || eb.phase == first {
				continue
			}
			for _, ev := range eb.events {
				on := "entry:" + ev
				if !existing[first+"|"+on] {
					view.Transitions = append(view.Transitions, TransitionRow{From: first, On: on, To: eb.phase})
					existing[first+"|"+on] = true
				}
			}
		}
	}
	// 收尾策略与 postActions 投影（解释器通用收尾动作）。BugDoc invalidate 语义裁定
	// （T-ENG-01——workflow.md BugDoc invalidate 节）：
	//   - 显式 bugDocPolicy 原样投影（invalidate|delete|keep 三形态）；
	//   - cleanTempBugDoc=true 旧形态曾是 delete——按裁定改投 invalidate（标记失效不删：
	//     证据留存，BugDoc 落 label core/invalidated=true / spec.status=invalidated）；
	//   - cleanTempBugDoc=false → keep（保留原样不标记）；
	//   - 双缺省（都未声明）→ 缺省 invalidate（缺省路径=标记失效，不是删除也不是裸保留）。
	if doc.Spec.Regression.BugDocPolicy != "" {
		view.BugDocPolicy = doc.Spec.Regression.BugDocPolicy
	} else if doc.Spec.Regression.CleanTempBugDoc != nil {
		if *doc.Spec.Regression.CleanTempBugDoc {
			view.BugDocPolicy = "invalidate"
		} else {
			view.BugDocPolicy = "keep"
		}
	} else {
		view.BugDocPolicy = "invalidate"
	}
	if len(doc.Spec.Regression.PostActions) > 0 {
		view.PostActions = doc.Spec.Regression.PostActions
	}
	// #39/#42 + H1/H2/H3 四声明面投影（零值=未声明；三形态 mode/onFail/command 原样保留，
	// 消费在 verifygate/advance，不在解析侧解释语义）。
	if v := doc.Spec.Verification; v.Mode != "" || v.Connector != "" || v.Op != "" || v.OnFail != "" || v.MaxRetryLoops > 0 || v.MaxVerifyRetries > 0 || len(v.Conditions) > 0 {
		view.Verification = VerificationView{Mode: v.Mode, Connector: v.Connector, Op: v.Op,
			OnFail: v.OnFail, MaxRetryLoops: v.MaxRetryLoops, MaxVerifyRetries: v.MaxVerifyRetries}
		for _, c := range v.Conditions {
			required := true // scheme 条件缺省 required=true（缺省即必查，不静默降级为 warn）
			if c.Required != nil {
				required = *c.Required
			}
			view.Verification.Conditions = append(view.Verification.Conditions,
				VerifyConditionView{ID: c.ID, Kind: c.Kind, Title: c.Title, Command: c.Command, Required: required})
		}
	}
	if v := doc.Spec.OnFailed; v.Backoff != "" || v.MaxAttempts > 0 || v.RollbackPolicy != "" || v.Escalate.To != "" || v.Escalate.Notify != "" {
		view.OnFailed = OnFailedView{Backoff: v.Backoff, MaxAttempts: v.MaxAttempts,
			RollbackPolicy: v.RollbackPolicy, EscalateTo: v.Escalate.To, EscalateNotify: v.Escalate.Notify}
	}
	if v := doc.Spec.OnEscalate; v.Action != "" || v.Notify != "" {
		view.OnEscalate = OnEscalateView{Action: v.Action, Notify: v.Notify}
	}
	if v := doc.Spec.Rollback; v.Policy != "" || v.Type != "" || v.Description != "" || v.DocRef != "" || v.InverseOp != "" {
		view.Rollback = RollbackView{Policy: v.Policy, Type: v.Type, Description: v.Description,
			DocRef: v.DocRef, InverseOp: v.InverseOp}
	}
	return view
}

// docsBrakesDecl 文档原文的 spec.brakes 声明形态（scheme.yaml Workflow spec brakes 键——
// cooldown 时长形态+maxMutationsPerTick 计数；avoidRepeatFix 随 DriftReport 回归声明面顺延，
// 本段不解析不投影）。形态合法性由写路径 scheme 校验闸门承担，此处只做声明→收紧值的映射。
type docsBrakesDecl struct {
	Spec struct {
		Brakes struct {
			Cooldown            string `yaml:"cooldown"`
			MaxMutationsPerTick int    `yaml:"maxMutationsPerTick"`
		} `yaml:"brakes"`
	} `yaml:"spec"`
}

// ResolveBrakes 实现 BrakesResolver（v0.32 刹车首段——spec.brakes 声明收紧值的解析面；
// 零缓存口径同 ResolveSpec：每次现读现投）。未挂 Lookup/未命中/损坏文档/未声明=ok=false
// 宽松方向钳定在 clampBrakes（生效值侧），解析面只透传
// 声明值原样。
func (d DocsSpecs) ResolveBrakes(name string) (Brakes, bool) {
	if d.Lookup == nil || name == "" {
		return Brakes{}, false
	}
	raw, ok := d.Lookup(name)
	if !ok {
		return Brakes{}, false
	}
	var doc docsBrakesDecl
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return Brakes{}, false // 损坏文档不投影（防御性同 ResolveSpec 口径）
	}
	decl := doc.Spec.Brakes
	if decl.Cooldown == "" && decl.MaxMutationsPerTick == 0 {
		return Brakes{}, false // 未声明 brakes=强制默认兜底
	}
	var b Brakes
	if decl.Cooldown != "" {
		dur, err := time.ParseDuration(decl.Cooldown)
		if err != nil {
			return Brakes{}, false // 形态非法=未声明口径（写路径校验闸门是形态权威）
		}
		b.Cooldown = dur
	}
	b.MaxMutationsTick = decl.MaxMutationsPerTick
	return b, true
}

// docsCircuitDecl 文档原文的 spec.circuitBreaker 声明形态（scheme.yaml Workflow spec
// circuitBreaker 键——T-ENG-01 workflow.md §9f：maxConsecutiveFailures/action/cooldown）。
type docsCircuitDecl struct {
	Spec struct {
		CircuitBreaker struct {
			MaxConsecutiveFailures int    `yaml:"maxConsecutiveFailures"`
			Action                 string `yaml:"action"`
			Cooldown               string `yaml:"cooldown"`
		} `yaml:"circuitBreaker"`
	} `yaml:"spec"`
}

// ResolveCircuitBreaker 实现 CircuitBreakerResolver（T-ENG-01 §9f 熔断闸——spec.circuitBreaker
// 声明值的解析面；零缓存口径同 ResolveSpec：每次现读现投）。未挂 Lookup/未命中/损坏文档/
// 未声明=ok=false（强制默认兜底：max=3/action=escalate/cooldown=30m——生效值侧钳定见
// effectiveCircuitBreaker）。宽松/非法方向声明由写路径 scheme 校验闸门承担，此处只透传。
func (d DocsSpecs) ResolveCircuitBreaker(name string) (CircuitBreakerSpec, bool) {
	if d.Lookup == nil || name == "" {
		return CircuitBreakerSpec{}, false
	}
	raw, ok := d.Lookup(name)
	if !ok {
		return CircuitBreakerSpec{}, false
	}
	var doc docsCircuitDecl
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return CircuitBreakerSpec{}, false // 损坏文档不投影（防御性同 ResolveSpec 口径）
	}
	decl := doc.Spec.CircuitBreaker
	if decl.MaxConsecutiveFailures == 0 && decl.Action == "" && decl.Cooldown == "" {
		return CircuitBreakerSpec{}, false // 未声明 circuitBreaker=强制默认兜底
	}
	var c CircuitBreakerSpec
	c.MaxConsecutiveFailures = decl.MaxConsecutiveFailures
	c.Action = decl.Action
	if decl.Cooldown != "" {
		if dur, err := time.ParseDuration(decl.Cooldown); err == nil {
			c.Cooldown = dur
		}
	}
	return c, true
}
