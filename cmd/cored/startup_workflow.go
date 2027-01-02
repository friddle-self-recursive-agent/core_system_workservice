package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	apiserver "github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type startupWorkflow struct {
	diffGen              *approvaldiff.Generator
	diffAgentState       string
	runOpts              *workflow.RunOptions
	runMemo              *workflow.RunMemo
	approvalSource       atomic.Pointer[flowbind.SyncApprovals]
	runtimeDocPermission atomic.Pointer[permission.System]
	workDocSource        atomic.Pointer[apiserver.DesignDocs]
	workflowDesignSource atomic.Pointer[workflowDesignReader]
	innerRunner          *approvaldiff.Runner
	codeRepoDirs         map[string]string
	joinAgent            *approvaldiff.JoinSnapshotAgent
	innerAgentState      string
	objSpecState         string
	brakesResolverState  string
	wfFenceLookup        func(string) (string, bool)
	authGrantsShared     *apiserver.GrantStore
	prerequisites        *nodePrerequisites
	runs                 *workflow.RunLog
	chatWfBridge         *chatWorkflowBridge
	deliveries           *workflow.DeliveryLog
	wakes                *workflow.WakeLog
	wakeSink             workflow.WakeSink
	outboundState        string
	advancer             *workflow.Advancer
	triggers             *workflow.TriggerHub
}

func (boot *coredStartup) configureRunOptions() {
	sch := boot.scheme
	repo := boot.stores.repo
	bus := boot.core.bus

	diffGen := &approvaldiff.Generator{Repo: nil, Drafts: boot.core.drafts, Secrets: boot.core.secStore, GhSecretRef: boot.core.ghSecretRef, Timeout: 240 * time.Second, Events: bus, Logf: func(f string, a ...any) { // #198 判决 LLM 大 prompt（120 traces）+ reasoning 模型 >30s 缺省超时——batch-judge 无回复反复 inner-retry 的根因；Events=issue #231 inner judge 超时 Escalate 可见面
		fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
	}}
	diffAgentState := "off（未挂文档库——人审挂起不生成判决文档）"
	if repo != nil {
		diffAgentState = "on（ops_core_inner_agent：人审挂起即读稿+现值调 LLM 生成 DocumentDiff）"
	}
	runOpts := &workflow.RunOptions{
		Scheme: sch,
		ApprovalDefaults: func() workflow.ApprovalPolicy {
			mode, risk, criteria := sch.ApprovalDefaults()
			if mode == "auto" {
				mode = "agent"
			}
			if mode != "human" && mode != "agent" {
				mode = ""
			}
			return workflow.ApprovalPolicy{Mode: mode, MaxRiskLevel: risk, AutoCriteria: criteria}
		},
	}
	// #360 deploy 证据可查面：GhDeployEvent 的 run 记账必须超出默认环存活——judge 处理状态
	// 查询（#231 预算 45s）依赖 runs 投影读 deploy 事实，替换部署轮与 judge 轮之间隔一整批
	// 运行（256 深度的环会被挤掉=证据查不到、needs-deploy 恒挂起）。512=双倍既有容量。
	if repo != nil {
		if boot.flags != nil && boot.flags.AllowApply != nil && *boot.flags.AllowApply && sch.ReadAdmitted(schemelib.KindReport) {
			runOpts.OnTerminal = apiserver.StandaloneRunReporter(repo)
		}
		runOpts.ChatRequest = func(rec workflow.TriggerRecord) (*workflow.RunRequest, error) {
			return chatRequest(context.Background(), repo, rec.Note)
		}
		runOpts.SystemGuard = func(rec workflow.TriggerRecord, v workflow.SpecView, name string) string {
			// A disabled built-in cannot be bypassed by a manual start. The
			// onboarding guide uses its own synthetic phases and no template executor.
			if rec.Source == "manual" && !(rec.Type == workflow.ProjectGuideEvent && name == "simple-task") {
				if db, ok := repo.(*repository.SQLiteRepo); ok && db.IsBuiltin(schemelib.KindWorkflow, "global", name) {
					if enabled, found := workflowEnabledResolver(repo).Enabled(name); !found || !enabled {
						return workflow.StartReasonDisabled
					}
				}
			}
			refs := append([]string{v.Scope, rec.ReplayWorkflowScope, rec.Owner, rec.Scope}, v.Services...)
			if v.Scope == "" || v.Scope == "global" {
				refs = append(refs, "Workflow/global/"+name)
			}
			return lc.Admission(context.Background(), repo, sch, rec.ChangeSystem, rec.Involved, rec.Type, refs...)
		}
	}
	runOpts.RingSize = 512
	runOpts.ApprovalSuspendTimeout = *boot.flags.ApprovalTimeout // issue #26：审批挂起 TTL 回收闸（<=0=引擎缺省）
	// run 任务名（issue #339）：issue 标题缓存解析（受理同步路径零网络——缓存命中才 true）
	// + 现读/LLM 摘要两面（仅引擎异步补名路径调用）。连接器/Provider 缺席=自动降级留空，
	// 读侧回退 workflow@target（前端 runDisplayName），不阻塞受理。
	runOpts.IssueTitle = diffGen.IssueTitleResolver()
	runOpts.IssueTitleFetch = func(repo string, num int64) (string, bool) {
		return diffGen.IssueTitleFetch(context.Background(), repo, num)
	}
	runOpts.TitleSummarizer = diffGen.RunTitleSummarizer()
	// 审批信号零作用上报（issue #65）：无锚/targetRun 无此挂起 run/锚不符时 warn 回执
	// （dedup=eventId）+ stderr 可见，缺口不静默（批准不再静默丢失挂到超时闸）。
	runOpts.OnSignalMissed = signalMissHook(bus, sch, func(f string, a ...any) {
		fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
	})
	// 闸锚挂起 ApprovalNeeded 自产（issue #168）：run 落/重落 AwaitingApproval 挂起同轮发布
	// ApprovalNeeded（involved=Workflow 锚、run=<runNo>、dedup=approval-needed:<runNo>）——
	// 审批中心 pendingItems/批闸锚按 run 锚建卡不再依赖 proposal 老事件；未挂钩子（无总线）=零翻转。
	runOpts.OnApprovalNeeded = approvalNeededHook(bus, sch, func(f string, a ...any) {
		fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
	})
	if repo != nil {
		diffGen.Repo = repo
		runOpts.DiffSummarizer = diffGen
		// 自动审批实际判决面（2026-11-28 #4）：mode=agent 闸锚挂起后由 ops_core_inner_agent 按
		// autoCriteria 实际判决+DocumentDiff 留痕（inneragent-approval-run<N>），超险回退人审。
		// nil=旧形态零翻转（未挂文档库时 agent 仍盲放行，缺口可见）。
		runOpts.ApprovalJudge = diffGen
		// 自动审批判决审计留痕（workservice #30）：agent 判决进 approval_log（--by agent 可过滤）
		// + 审批事件 source=agent（不再全 human）；judge.go 的 DocumentDiff 入库仍是判决有效性
		// 权威（落失败=失败收敛回人审），本钩子只补观测面，零翻转迁移语义。
		runOpts.OnApprovalVerdict = approvalVerdictHook(bus, sch, boot.stores.store, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
	}

	boot.workflow.diffGen = diffGen
	boot.workflow.diffAgentState = diffAgentState
	boot.workflow.runOpts = runOpts
}

func (boot *coredStartup) configureInnerAgent() {
	sch := boot.scheme
	runOpts := boot.workflow.runOpts

	// run 上下文账（2026-11-28 批量 fan-out——E3 context 实体传递：op 结果全文/计划项/结论
	// 按 run 键入账，下游 judge/merge/会话 briefing 读真内容——内存账，持久实体=入库文档）。
	runMemo := workflow.NewRunMemo()
	// #363 会话预算分档 + 收割点 checkpoint 续跑（声明面全在 scheme.runGovernance.service.budget）：
	// 受理/超时闸按计划项规模现读档位，大件 120m 不被 60m 固定预算收割；每次收割写一份草稿
	// 进上下文账，重派会话 briefing 据此续跑而不是从头重写。两者皆可选读面——nil=零翻转。
	runOpts.ServiceBudgetOf = func(run workflow.RunRecord) (workflow.ServiceBudget, bool) {
		plan := runMemo.GetMap(run.Run, "planItem")
		if plan == nil {
			return workflow.ServiceBudget{}, false // 计划项缺席=不猜规模，走既有全局阈值
		}
		return workflow.ServiceBudgetFor(plan, sch.RunGovernance()), true
	}
	runOpts.ServiceCheckpointWriter = func(run workflow.RunRecord, checkpoint map[string]any) {
		runMemo.Set(run.Run, "serviceCheckpoint", checkpoint)
	}
	// 内置轻量 agent 执行面（2026-11-28 用户裁定「doc-apply 的审批以及部分服务运行起来可以
	// 使用内置的 agent 来做润滑剂。即低智商要求的可以使用内置 agent」）：executor=inner 的
	// agent/service 节点挂接 Runner（引擎内直调 Provider——不拉 session；产物 DocumentDiff
	// inneragent-* 入库，完成 InnerDone 续行；2026-11-28 op 化——judge-issues-batch 出
	// WorkflowPlan 实体/apply-doc 读计划项/merge-results 汇总子流程）。缺席=零翻转。
	bundled := apiserver.WithBundledDesignDocs(nil)
	boot.workflow.workDocSource.Store(&bundled)
	unconfiguredWorkflowDesign := workflowDesignReader(func(run workflow.RunRecord) (string, error) {
		return workflowDesignInput(sch, nil, run)
	})
	boot.workflow.workflowDesignSource.Store(&unconfiguredWorkflowDesign)
	innerRunner := &approvaldiff.Runner{G: boot.workflow.diffGen, Memo: runMemo, WaveConcurrency: sch.GhIssueWatchWaveConcurrency()} // #461 波内并发（缺省 1=串行）
	innerRunner.WorkflowDesign = func(run workflow.RunRecord) (string, error) {
		return (*boot.workflow.workflowDesignSource.Load())(run)
	}
	innerRunner.AgentDocumentAccess = func(ctx context.Context, agent *repository.Object) context.Context {
		return agentDocumentContext(ctx, agent, sch, boot.workflow.runtimeDocPermission.Load())
	}
	// #349 跨仓口径收口：--code-repo name=path 声明映射先装进 approvaldiff 单点，
	// handled 落地校验与外部修复 commit 实证共用同一「仓→检出目录」解析——core_system
	// 这类仓名与本地目录不同名的检出不因裸名拼路径被误判「不可查」。
	codeRepoDirs := map[string]string{}
	for _, spec := range boot.flags.CodeRepos {
		if eq := strings.Index(spec, "="); eq > 0 {
			codeRepoDirs[spec[:eq]] = spec[eq+1:]
		}
	}
	approvaldiff.SetRepoDirResolver(codeRepoDirResolver(codeRepoDirs))
	// Audit explicit external repair claims against their own repository.
	// This is independent of workflow phase names and of the server's checkout.
	if rows, _ := sch.Spec.Runtime["ruleChecks"].([]any); len(rows) > 0 && len(codeRepoDirs) > 0 {
		audit := newRepoAudit(repoAuditConfig{sch: sch, schemeDir: filepath.Dir(sch.Source)})
		innerRunner.VerifyCommit = func(ctx context.Context, repo, sha string) (bool, string, bool) {
			name := repo[strings.LastIndex(repo, "/")+1:]
			if codeRepoDirs[name] == "" {
				return false, "", false
			}
			return extFixVerifyCommit(audit)(ctx, repo, sha)
		}
	}
	// #259：judge 拣选前自查 origin/main 是否已有锚定该 issue 的修复提交——已合入则直接
	// 关闭 issue、不建空 worktree 子 run（跨批已修但未关闭的 issue 不再拖父 join 51min）。
	innerRunner.IssueMergedLookup = approvaldiff.MainIssueFixCommit
	// #367：产线版本探针证据面（本进程 buildCommit，与 GET /v1/version 同源）——judge 侧
	// close 前置校验（DeployEvidence360→VersionCoversFix）与 repo-push 对账闸同一真值。
	innerRunner.ProdBuildCommit = buildCommit
	innerRunner.IssueClose = approvaldiff.CloseIssueViaOps
	// #360 close-on-merge 分型：merged commit 触碰运行时面且无 deploy 实证 → needs-deploy
	// 标签转 deploy 待办（issue-label 数据面；缺席=标签缺口留日志，挂起判定不受阻）。
	innerRunner.IssueLabel = approvaldiff.LabelIssueViaOps
	// #323：无草稿收敛静默告警/验收回帖数据面（connectops-gh issue-comment）。
	innerRunner.IssueComment = approvaldiff.CommentIssueViaOps
	// #345：bind-friddle 审批判定账面查询（识别直接弃稿驳回，防下一轮重产稿）。
	innerRunner.ApprovalLookup = bindApprovalLookupFor(boot.stores.store)
	// #380：同内容提案已 apply 登记表读面（源头减产半边——同指纹提案已入库即不再派链产稿；
	// store/repo 缺席=nil 零翻转，诚实缺口）。
	innerRunner.ProposalAppliedLookup = proposalLedgerLookup380(boot.stores.repo, boot.stores.store)
	// issue #32：join 收敛→merge-results 派发前把子流程终态快照落到父 run 投影（零即时查询）；
	// 装饰器后置注入 Runs（构造序解环，同其它桥的写法）。
	joinAgent := &approvaldiff.JoinSnapshotAgent{Inner: innerRunner}
	runOpts.InnerAgent = joinAgent
	innerAgentState := "off（未挂文档库——inner 节点零翻转）"
	if boot.stores.repo != nil {
		innerAgentState = "on（ops_core_inner_agent：executor=inner 节点引擎内直调 LLM）"
	}
	runOpts.Store = boot.stores.rtStore                     // 运行态投影写穿透+启动恢复（G-01——六类投影第一段：run/触发/送达/唤醒）
	runOpts.Brakes.Enabled = *boot.flags.BrakesFlag         // 刹车闸挂接态（缺省关断=零刹车既有行为面零翻转）
	runOpts.CircuitBreaker.Enabled = *boot.flags.BrakesFlag // 熔断闸挂接态（T-ENG-01 §9f——与刹车闸同一装配开关：闸族一致挂接/关断）
	// 派发别名消解面（issue #54）：对账锚 owner-workflow 解析到 core-workflow 后，按 scheme
	// runtime.workflows.aliases 映射到标准名（core-system-developer-loop）——SystemChannel 的
	// 按声明匹配 入口边与 enabled 判定锚落到 developer-loop 本体。闭包现读 scheme：
	// Scheme.Replace（apply Scheme 对象）热替换即生效，零缓存无失效窗口；缺席=旧形态零翻转。
	runOpts.RouteAlias = func(name string) (string, bool) {
		target, ok := sch.WorkflowAliases()[name]
		return target, ok
	}

	boot.workflow.runMemo = runMemo
	boot.workflow.innerRunner = innerRunner
	boot.workflow.codeRepoDirs = codeRepoDirs
	boot.workflow.joinAgent = joinAgent
	boot.workflow.innerAgentState = innerAgentState
}

func (boot *coredStartup) configureWorkflowPolicy() {
	sch := boot.scheme
	repo := boot.stores.repo
	bus := boot.core.bus
	runOpts := boot.workflow.runOpts

	objSpecState := "off（未挂文档库——object 源表不投影）"
	brakesResolverState := "defaults"
	// T-SEC-01b 授权记忆单实例：闸门判定（runOpts.Authorizations）与 /v1/authorizations/*
	// API（WithAuthorizationGrants）共用同一 GrantStore——零双源。缺席=零授权记忆零翻转。
	grantTtlDefault := sch.GrantTtlDefault()                                                               // 审批有效期三态缺省（permission.md 规则 6/7——0 缺省）
	authGrants := apiserver.NewGrantStoreWithTtl(sch.RuntimeString("authGrants", "file"), grantTtlDefault) // scheme 直配；缺席=零授权记忆面（既有零翻转口径）
	// #458 围栏③档：workflow 对象 scope 解析面（workflowDocObjects 同 precedence——系统层
	// override 优先→global 本体→首个）注入授权记忆判定，agent.role ∩ workflow.scope 收敛
	// 后才放行 remembered；nil（未挂库）=无围栏面=①段既有行为零翻转。
	wfFenceLookup := workflowFenceScopeLookup(repo)
	authChecker, authGrantsShared := grantMemoryCheckerForFenced(repo, authGrants, grantTtlDefault, wfFenceLookup)
	runOpts.Authorizations = authChecker
	if repo != nil {
		docsSpecs := workflow.DocsSpecs{Lookup: workflowDocLookup(repo)}
		runOpts.Specs = workflow.SpecFunc(func(name string) workflow.SpecView {
			return bindWorkflow(context.Background(), repo, docsSpecs.ResolveSpec(name))
		})
		runOpts.ReviewedStageSpec = func(scope, name, system, stage string, inputs *delivery.Bindings) workflow.SpecView {
			ctx := context.Background()
			obj, err := lc.ReviewedStage(ctx, repo, scope, name, system, stage, inputs.StageScheme, inputs.Versions)
			if err != nil {
				return workflow.SpecView{BindingError: err.Error()}
			}
			return boundStageObject(ctx, repo, obj, system)
		}
		runOpts.ReviewedSpec = func(scope, name string) workflow.SpecView {
			ctx := context.Background()
			obj, err := repo.Get(ctx, schemelib.KindWorkflow, scope, name)
			if err != nil {
				return workflow.SpecView{BindingError: "已确认的工作流不可读取"}
			}
			return boundWorkflowObject(ctx, repo, obj)
		}
		runOpts.PoolAgent = newPoolAgentBridge(repo, func(f string, a ...any) { // R17 节点池选（concepts/pool.md——unit=agent 节点 {pool, selector}）
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		runOpts.Brakes.Resolver = docsSpecs         // spec.brakes 声明收紧（未命中=强制默认兜底）
		runOpts.CircuitBreaker.Resolver = docsSpecs // spec.circuitBreaker 声明（T-ENG-01 §9f——未命中=强制默认）
		runOpts.OnCircuitBroken = circuitBrokenHook(bus, sch, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		runOpts.OnRunBatch = runBatchDoneHook(bus, sch, func(f string, a ...any) { // 每 10 条 run 终态→RunBatchDone（2026-12-05 用户令 workflow-session-analysis 触发面）
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		// #367 交付落地即记：repo-push 桥核对 origin 落地写穿透 pushed 时同轮回调——
		// ①子流程 FanoutSignal 上行（父 run 的 repo-push 即刻执行，不等 join 补扫/下一轮推进；
		//   converged→push 段从「批次节拍等待」收敛为「落地即记」——修法方向②事件驱动收口）；
		// ②RunBatchDone 事件（既有事件路，交付完成即时可观测；dedup 尾段 run 号防风暴）。
		// 回调在 RunLog 锁外（OnRunBatch 同范式）；runs 注入解环见下方 opsBridge.runs = runs。
		runOpts.OnDeliveryPushed = deliveryPushedHook(bus, sch, &boot.bridges.opsBridge, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		runOpts.OnBugDocInvalidate = bugDocInvalidateHook(repo, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		runOpts.EnabledRules = workflowEnabledResolver(repo) // 规则开关判定面（v0.58b enabled honoring——E3 余量段收口）
		objSpecState = "on"
		brakesResolverState = "docs"
	}
	runOpts.Installed = sch.WorkflowInstalled
	if sch.FactoryWorkflowCatalog() {
		enabled := runOpts.EnabledRules
		runOpts.EnabledRules = workflow.EnabledFunc(func(name string) (bool, bool) {
			if enabled != nil {
				if on, ok := enabled.Enabled(name); ok {
					return on, true
				}
			}
			// Keep installation and ordinary tasks separate. Explicit switches win.
			if name == "install-task" || name == "simple-task" {
				return true, true
			}
			return false, true
		})
	}
	var prerequisites *nodePrerequisites
	if repo != nil {
		prerequisites = &nodePrerequisites{repo: repo, events: &eventpub.Publisher{Sch: sch, Bus: bus}}
		if boot.stores.secrets != nil {
			prerequisites.secrets = boot.stores.secrets
		}
		if boot.bridges.cliBridge != nil {
			prerequisites.agent = boot.bridges.cliBridge.local
		}
		runOpts.NodePrerequisites = prerequisites
	}

	boot.workflow.objSpecState = objSpecState
	boot.workflow.brakesResolverState = brakesResolverState
	boot.workflow.wfFenceLookup = wfFenceLookup
	boot.workflow.authGrantsShared = authGrantsShared
	boot.workflow.prerequisites = prerequisites
}

func (boot *coredStartup) createRunLog() {
	runs := workflow.NewRunLog(boot.workflow.runOpts)
	if boot.workflow.prerequisites != nil {
		boot.workflow.prerequisites.runs = runs
	}
	if boot.bridges.svcBridge != nil {
		boot.bridges.svcBridge.runs = runs // 完成信号续行面注入（构造序：runOpts 需桥、桥需 runs——后注入解环）
	}
	// R17 chat 直触发桥晚绑定（chatSvc 装配段挂接同一变量；声明须早于 runOpts 构建段——
	// runOpts.PoolAgent 与本桥同段装配）。
	chatWfBridge := &chatWorkflowBridge{runs: runs, repo: boot.stores.repo}
	if boot.bridges.planBridge != nil {
		boot.bridges.planBridge.runs = runs // plan 完成信号续行面注入（同上解环）
	}
	if boot.bridges.opsBridge != nil {
		boot.bridges.opsBridge.runs = runs // connectops 回执续行面注入（同上解环；opsrun.go/ops_bridge.go）
	}

	boot.workflow.runs = runs
	boot.workflow.chatWfBridge = chatWfBridge
}

func (boot *coredStartup) bindRunConsumers() {
	runs := boot.workflow.runs

	if boot.bridges.neBridge != nil {
		boot.bridges.neBridge.runs = runs // nodeExecute 回执续行面注入（同上解环；nodeexecuterun.go）
	}
	if boot.bridges.auditState != nil {
		boot.bridges.auditState.runs = runs // #327 page-audit 引擎侧状态注入面（同上解环；nodeexecute_bridge.go）
	}
	if boot.bridges.fanBridge != nil {
		boot.bridges.fanBridge.runs = runs // FanoutZero 零项直通面注入（同上解环；fanout.go/fanout_bridge.go）
	}
	if boot.bridges.cliBridge != nil {
		boot.bridges.cliBridge.runs = runs // openai CLI 完成信号/登录超时收口面注入（issue #324——同上解环）
	}
	boot.workflow.innerRunner.Runs = runs // merge-results 子流程读面（同上解环——runner 构造早于 RunLog；快照缺席降级 State() 即时查询）
	boot.workflow.joinAgent.Runs = runs   // issue #32：join 收敛点子流程终态快照落定面（同上解环）
	boot.workflow.diffGen.Runs = runs     // #111 波次合并判据（审批闸读 runs 投影：短窗内旧波 ApprovalRejected→Failed 收口）
}

func (boot *coredStartup) startDelivery() {
	dlOpts := boot.core.dlOpts
	runs := boot.workflow.runs

	// 通知门链接线（v0.35 KI-001 通知段——阶段门+dedup/minLevel 落地）：判定器
	// NotifyPhaseGate（人注意终态族放行 ∧ 其余事件须 involved owner 当前 run 相位终态背书
	// ——Report 序列尾/终点锚；无 run 面=fail-closed 拦）注入送达面；dedup 窗口缺省 10m
	// （notification.md 声明面缺省——同因聚合防轰炸）；minLevel 缺省不过滤。
	// apply 写入（SystemChannel 等进度事实）不再触发用户通知——通知只由相位终态事实触发。
	// 用户推送白名单（2026-12-04「默认不推送 event」）：空=不推任何事件。
	// #270 B3：runtime.notify.pushEvents 声明（env 形态 CORE_SYSTEM_NOTIFY_PUSH_EVENTS
	// 兼容窗口兜底——NotifyOver 内收拢，此处只用覆盖后生效值）。
	pushTypes := strings.Split(boot.core.notifyPushEvents, ",")
	workflow.SetNotifyPushTypes(pushTypes)
	fmt.Fprintf(os.Stderr, "cored: 用户推送白名单=%v（空=默认不推送任何事件；CORE_SYSTEM_NOTIFY_PUSH_EVENTS 显式开启）\n", workflow.NotifyPushTypes())
	dlOpts.ApprovalSummary = func(rec workflow.TriggerRecord) *workflow.ApprovalReview {
		review := approvalSummary(rec, runs.RunOf)
		review.Format(boot.scheme)
		return review
	}
	dlOpts.PhaseGate = workflow.NotifyPhaseGate(runs)
	dlOpts.DedupWindow = *boot.flags.NotifyDedupWindow
	dlOpts.MinLevel = *boot.flags.NotifyMinLevel
	if boot.stores.repo != nil {
		dlOpts.ResolveAssignees = notificationAssignees(boot.stores.repo, boot.workflow.runtimeDocPermission.Load, runs.RunOf)
	}
	// Both exec and connector (Feishu) deliveries consult the same inbox
	// as the UI. The apply subsystem starts after workflow assembly.
	dlOpts.StillPending = func(rec workflow.DeliveryRecord) bool {
		source := boot.workflow.approvalSource.Load()
		if source == nil || boot.stores.store == nil {
			return true
		}
		return apiserver.PendingNotification(boot.stores.store2, boot.core.drafts, source, boot.stores.store, runs, boot.stores.rtStore, rec)
	}
	deliveries := workflow.NewDeliveryLog(dlOpts)
	wakes := workflow.NewWakeLog(&workflow.WakeOptions{Store: boot.stores.rtStore}) // 唤醒投影写穿透+恢复（G-01）
	wakeSink := workflow.WakeSink(wakes)
	if addr := boot.scheme.SpawnAddr("wake"); addr != "" { // scheme 直配（2026-12-10 env 退役面）
		wakeSink = newWakeNotifier(wakes, runs, wakes, addr, boot.core.bus, boot.scheme)
		fmt.Fprintf(os.Stderr, "cored: wake 桥=on(%s)（白名单事件→宿主 /wake/spawn，显式事件启动自循环）\n", addr)
	} else {
		fmt.Fprintln(os.Stderr, "cored: wake 桥=off（纯投影；scheme runtime.spawnBridges.wakeSpawn/addrFile/env 全缺席——2026-12-10 env 退役面）")
	}
	fmt.Fprintf(os.Stderr, "cored: service 桥=%s（2026-11-27 session 裁决——builtin service 的 agent 用 session 执行；投影面恒在 GET /v1/workflows/service-spawns）\n", boot.bridges.svcSpawnState)
	fmt.Fprintf(os.Stderr, "cored: plan session 桥=%s（2026-11-29 workflow.md §9c——apply 后 plan-design 节点重型 dsh session；产出 PlanDoc/ImplDoc 可见）\n", boot.bridges.planSpawnState)
	fmt.Fprintf(os.Stderr, "cored: openai CLI agent 桥=%s（issue #324 feat(agent)——provider=openai-cli 的 unit=agent 节点启动 openai CLI 子进程会话：登录态检测/登录 URL 透出（OpenAILoginRequired 事件）/轮询超时闸/凭据 secret 引用；投影面恒在 GET /v1/workflows/agent-cli-spawns）\n", boot.bridges.cliSpawnState)
	fmt.Fprintf(os.Stderr, "cored: connectops 执行=%s（2026-11-28 用户裁决「做成workflow的一个节点」——unit=connectops 实际执行：三通道 interface/cli/http + ConnectorScheme 契约对账；调试面 POST /v1/connectops/{name}/{op}）\n", boot.bridges.opsSpawnState)
	fmt.Fprintf(os.Stderr, "cored: nodeExecute 执行=%s（node-execute.md v2——unit=nodeExecute 与 connectops 零复用：三型 builtin/generated/script + 产物 sha 归档复用）\n", boot.bridges.nodeExecuteState)
	fmt.Fprintf(os.Stderr, "cored: fanout 执行=%s（2026-11-28 批量 fan-out——unit=workflow 真派发：读执行计划每项一子 run+计划项绑定，零项直通；父 run join 等全部子流程终态）\n", boot.bridges.fanoutSpawnState)
	boot.onClose(deliveries.Close) // 先于 stopTriggers 退场（LIFO）——停机期不再有新送达入队
	outboundState := "off（送达止于受理投影）"
	if dlOpts.Outbound != nil {
		outboundState = "on（exec 桥）"
	}

	boot.workflow.deliveries = deliveries
	boot.workflow.wakes = wakes
	boot.workflow.wakeSink = wakeSink
	boot.workflow.outboundState = outboundState
}

func (boot *coredStartup) configureAdvancer() {

	// run 相位异步推进器（v0.26 相位推进器异步推进首段，workflow.md 规则 15）：装配层定时器
	// 每轮对每当前 run 单步查表推进（stepByTable 复用，判定器不动）——落闸锚挂起、落终点锚
	// 终态、序列尾零动作停；triggered/suspended/failed 零动作防御。interval=0 关断（缺省不改
	// 既有行为面——受理首步同步推进 v0.23 口径恒在；与巡检保险机制同款装配范式）。
	// v0.29 提前构建：事件驱动推进面的挂接（BindEventAdvance）须先于订阅主干 AttachDispatch
	// （同 Bind* 口径——事件开始流入后无接线窗口）；定时轮 goroutine 仍在下方启动。
	advancer := workflow.NewAdvancer(boot.workflow.runs, *boot.flags.AdvanceInterval)
	boot.workflow.advancer = advancer
}

func (boot *coredStartup) createTriggers() {
	cliBridge := boot.bridges.cliBridge

	triggers := workflow.NewTriggerHub(&workflow.TriggerOptions{Store: boot.stores.rtStore,
		OnSignalMissed: signalMissHook(boot.core.bus, boot.scheme, func(f string, a ...any) { // issue #295：dispatch 全未命中 dead-letter 回执（缺口可见不静默）
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})}) // 触发留痕写穿透+恢复（G-01）
	triggers.BindRuns(boot.workflow.runs)
	if boot.bridges.neBridge != nil {
		boot.bridges.neBridge.triggers.Store(triggers)
	}
	triggers.BindDeliveries(boot.workflow.deliveries)
	triggers.BindAgents(boot.workflow.wakeSink)
	if boot.bridges.svcBridge != nil {
		triggers.BindServiceSignals(boot.bridges.svcBridge) // service 完成信号面（SessionCompleted→翻终态+续行）
	}
	if boot.bridges.planBridge != nil {
		triggers.BindPlanSignals(boot.bridges.planBridge) // plan session 完成信号面（PlanSessionCompleted→续行+产物可见）
	}
	if cliBridge != nil {
		triggers.BindAgentCLISignals(cliBridge) // openai CLI 完成信号面（issue #324——OpenAICLISessionCompleted→翻终态+续行）
		// 登录等待超时扫描（issue 需求 1④/#299 不空等——宿主 loginRequired 回执后超阈值无
		// 完成信号即显式失败终态「等待 openai 登录超时」）。
		go func() {
			defer func() { _ = recover() }()
			t := time.NewTicker(30 * time.Second)
			defer t.Stop()
			for range t.C {
				cliBridge.LoginWaitOverdue()
			}
		}()
	}

	boot.workflow.triggers = triggers
}

func (boot *coredStartup) bindTriggerExecutors() {
	runs := boot.workflow.runs

	// Task watchdog 规则14c 启动遍历之自动审批清理挂起（2026-11-28 用户裁定「builtin workflow 的
	// llm agent 全自己审批」/ workservice #4）：装配完成后扫一遍存量 agent 模式闸锚挂起 run
	// 逐条派发实际判决（重启孤儿/历史积压清理挂起；human 模式挂起不碰——人工闸语义不变）。
	if boot.workflow.runOpts.ApprovalJudge != nil {
		go func() {
			defer func() { _ = recover() }()
			time.Sleep(3 * time.Second) // 订阅面/恢复重放先落位再清理挂起
			d, skip := runs.JudgeSuspendedApprovals(50)
			fmt.Fprintf(os.Stderr, "cored: 自动审批启动清理挂起=派发 %d 跳过 %d（存量 agent 模式挂起 run 实际判决——DocumentDiff 判决留痕）\n", d, skip)
		}()
		// #229 判决代次/TTL 重判轮：不只在重启时清理挂起——判决规则代次/审批策略变化或
		// escalate 超 TTL 后，旧 run 由本轮自动失效重判（有效 escalate 由实现侧时效面
		// 跳过，不重复挂卡/刷事件）；无人处置仍有 6h 审批挂起超时兜底。
		go func() {
			defer func() { _ = recover() }()
			t := time.NewTicker(5 * time.Minute)
			defer t.Stop()
			for range t.C {
				d, _ := runs.JudgeSuspendedApprovals(50)
				if d > 0 {
					fmt.Fprintf(os.Stderr, "cored: 自动审批重判轮=派发 %d（判决代次/策略/TTL 过期的存量挂起 run）\n", d)
				}
			}
		}()
	}
	boot.workflow.triggers.WireExecutor(workflow.ExecWorkflow, workflow.ExecNotification, workflow.ExecAgent) // 机械判别器：resolve execution.wired false→true（三执行面）
	// 事件驱动推进源挂接（v0.29 事件轮——巡检轮与推进轮合一，workflow.md 规则 15 v0.29 段）：
	// **只在推进总闸开启时挂接**（推进总闸旗标 interval>0）——总闸关断=事件轮缺席，事件驱动源
	// 不旁路总闸（推进=一个行为面一个总闸，关断语义单一可预期；巡检-only 部署行为面零翻转）。
	// 事件轮面=引擎内部源事件（source=core）落 run 的同轮全量单步推进（与定时轮同一查表落点）。
	if boot.workflow.advancer.Enabled() {
		boot.workflow.triggers.BindEventAdvance(runs)
	}
}

func (boot *coredStartup) subscribeDispatch() {
	sch := boot.scheme
	repo := boot.stores.repo
	bus := boot.core.bus
	triggers := boot.workflow.triggers

	// Agent 投递 scope 闸（BUG-010，event.md 规则 19③ 派发闸——挂文档库即接线；解析器见 scope_resolver.go）：
	var agentScopeResolver flowbind.AgentEventScopes
	if repo != nil {
		agentScopeResolver = agentScopeResolverFor(repo)
		triggers.BindScopeGate(&flowbind.AgentScopeGate{
			Resolver: agentScopeResolver,
			// T-ENG-01 两级隔离（scope-system.md §5.1）：scheme.Isolation 同源闭包——soft
			// （缺省/未注册）scope 事件只作订阅路由放行（debug 计数可见），hard 走既有拦阻。
			Isolation: sch,
			OnBlocked: func(b flowbind.ScopeBlockedBlock) {
				fmt.Fprintf(os.Stderr, "cored: %s（scope 闸拦截不投递——event.md 规则 19③）\n", b.BlockedNote())
			},
		})
		fmt.Fprintf(os.Stderr, "cored: agent scope 闸=on（派发闸 BindScopeGate+消费闸 /v1/events?agent= 同一 Resolver——Agent 未声明 eventScopes=只收 global/自身 scope 保守缺省；越界不投递告警可见）\n")
	} else {
		fmt.Fprintf(os.Stderr, "cored: agent scope 闸=off（未挂文档库——闸缺席既有行为面零翻转）\n")
	}
	// 声明式子订阅（issue #173）：workflow 文档 spec.triggers.events.types → 隐式 dispatch 行
	// 追加在显式表**之后**（显式表=覆盖/优先级在前；多目标路由+同目标去重在 hub.record——
	// owner 谓词分流行与 any 兜底行/隐式行各路由各目标，同目标同事件只启动一次）。
	dispatchRules := sch.DispatchRules()
	if repo != nil {
		if objs, err := repo.List(context.Background(), schemelib.KindWorkflow, ""); err == nil {
			docs := make([]workflow.WorkflowDoc, 0, len(objs))
			for _, o := range objs {
				docs = append(docs, workflow.WorkflowDoc{Scope: o.Scope, Name: o.Name, Raw: o.Content})
			}
			if implicit := workflow.ImplicitDispatchRules(docs); len(implicit) > 0 {
				dispatchRules = append(dispatchRules, implicit...)
				fmt.Fprintf(os.Stderr, "cored: dispatch 隐式子订阅行=%d（workflow triggers.events.types 声明推导，追加显式表后——显式表仍做覆盖/优先级）\n", len(implicit))
			}
		} else {
			fmt.Fprintf(os.Stderr, "cored: dispatch 隐式子订阅推导失败=%v（本轮只按显式表路由）\n", err)
		}
	}
	stopTriggers := triggers.AttachDispatch(bus, dispatchRules)
	boot.onClose(stopTriggers)
	boot.workflow.runs.RecoverNodeExecutions()
	boot.workflow.runs.RecoverNodePrerequisites()
	// issue #295：workflow 对象 apply 入库后 dispatch 表热刷新——隐式子订阅行随对象进表
	//（SystemChannel kind=Workflow 前缀过滤驱动；启动轮初值之上免重启续接，失败保旧表自愈）。
	dispatchCtx, cancelDispatchRefresh := context.WithCancel(context.Background())
	boot.onClose(cancelDispatchRefresh)
	startDispatchHotRefresh(dispatchCtx, bus, triggers, sch, workflowDocsFromRepo(repo),
		func(f string, a ...any) { fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...) })
	// #228 启动自检：connectops=off 且 workflow 声明里有交付类节点 → Escalate 可见事件
	// （可见性靠事件，不靠人读日志；落点 fail-closed 由引擎侧保证）。发布时机=dispatch
	// 订阅挂接之后，保证事件走全量派发/唤醒链路而不仅入归档。
	if boot.bridges.opsBridge == nil {
		connectOpsStartupCheck(repo, bus, sch, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
	}
}
