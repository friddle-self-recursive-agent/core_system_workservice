package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/docsdocs"
	feishuconn "github.com/friddle-self-recursive-agent/core_system_workservice/connectors/feishu"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/usersysso" // #254 connectops-user-system-sso（四 op：login-url/exchange/whoami/logout）
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
	"gopkg.in/yaml.v3"
)

type startupBridges struct {
	spawnLog         *workflow.ServiceSpawnLog
	svcBridge        *serviceSpawnBridge
	asm              *agentCtxAssembler
	svcSpawnState    string
	planBridge       *planSpawnBridge
	planSpawnState   string
	cliSpawnLog      *workflow.AgentCLISpawnLog
	cliBridge        *agentCLIBridge
	cliSpawnState    string
	opsBridge        *opsRunBridge
	opsSpawnState    string
	documentSecrets  *secretstore.DocumentSecrets
	neBridge         *nodeExecuteBridge
	auditState       *nodeExecuteAuditState
	nodeExecuteState string
	fanoutSpawnState string
	fanBridge        *fanoutBridge
}

func (boot *coredStartup) configureServiceBridge(ctx context.Context) {
	sch := boot.scheme
	repo := boot.stores.repo
	runOpts := boot.workflow.runOpts

	// service 节点 session 启动面（2026-11-27 用户裁决「builtin 的 service 的 agent 可以用
	// session 来解决。突破下限制」——workflow.md §1.3）：CORE_SYSTEM_SERVICE_SPAWN_ADDR 配置
	// 即挂接桥（run 落 unit=service 节点挂起+为 service 的 agent 开执行 session；完成信号
	// ServiceSessionCompleted 续行）；缺席=零翻转口径（service 节点照旧纯查表推进不挂起）。
	// 启动投影落点恒构建（ServiceSpawnLog 写穿透+恢复——桥缺席时面在账零行为翻转）。
	spawnLog := workflow.NewServiceSpawnLog(&workflow.ServiceSpawnOptions{Store: boot.stores.rtStore})
	var svcBridge *serviceSpawnBridge
	asm := newAgentCtxAssembler(boot.stores.ctxIndex, repo, sch)
	asm.SetProviderTemplates(providerTemplateLookup(repo))
	// 完全体记忆方案热读（60s 缓存——MemoryScheme/global/full 对象为准，缺席=内置 full 兜底；
	// mode=full 时 maxDocs 驱动 agent 装配 TopK。2026-12-17 用户令「完全体记忆 scheme」）。
	var memCfgMu sync.Mutex
	memCfgCache, memCfgAt := sessionpolicy.Memory{}, time.Time{}
	asm.SetMemCfg(func() sessionpolicy.Memory {
		memCfgMu.Lock()
		defer memCfgMu.Unlock()
		if time.Since(memCfgAt) < time.Minute {
			return memCfgCache
		}
		var m sessionpolicy.Memory
		if _, err := sessionpolicy.Read(ctx, repo, "MemoryScheme/global/full", &m); err != nil {
			var spec map[string]any
			if spec = sessionpolicy.DefaultSpecFull(); spec == nil {
				return memCfgCache
			}
			b, _ := yaml.Marshal(spec)
			_ = yaml.Unmarshal(b, &m)
		}
		memCfgCache, memCfgAt = m, time.Now()
		return m
	})
	if boot.core.skillStore != nil {
		asm.skills = func() []skill.Entry {
			rows, err := boot.core.skillStore.List()
			if err != nil {
				return nil
			}
			return rows
		}
	}
	boot.workflow.innerRunner.ContextPack = asm.Pack
	svcSpawnState := "off（零翻转——service 节点照旧纯查表推进；CORE_SYSTEM_SERVICE_SPAWN_ADDR 缺席）"
	// 2026-12-10 用户裁定：spawn 桥地址走 scheme 直配（runtime.serviceSpawn.addr/addrFile），
	// env 退居末位兜底（新部署零 env）——scheme/spawnaddr.go 解析序单点。
	if addr := sch.SpawnAddr("service"); addr != "" {
		svcBridge = newServiceSpawnBridge(spawnLog, addr, serviceAgentLookup(repo), repo, boot.workflow.runMemo, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		runOpts.ServiceSpawns = svcBridge
		// 在途并发上限（scheme 直配——runtime.spawnBridges.serviceSpawn.maxInflight；
		// 2026-12-10 用户裁定并发收敛：50 验收会话同飞打爆内存/load 实证）。
		svcBridge.SetMaxInflight(scheme.SchemeMaxInt(sch, "spawnBridges", "serviceSpawn", "maxInflight", 2))
		// #337 pid 探活先行探针数据源：在途启动投影读面挂接（ServiceSpawnLog.State 形态）——
		// 引擎 service 挂起超 probeInterval（缺省 5m）时对 pid:<n> 锚探活，死会话早于阈值
		// 收口（死会话回执永不到达，等满阈值纯属烧时间）；读面缺席=探针零作用零翻转。
		runOpts.ServiceSpawnRecords = func() []workflow.ServiceSpawnRecord {
			return spawnLog.State().Records
		}
		// #337 死会话探活判死伴随回调：先于重试 retire/新会话覆盖日志把死会话最后输出
		// （侧车/宿主日志/prompt）按 #331 同形态落 SessionLog（note 带 [dead-session-probe]）。
		runOpts.OnServiceDeadProbe = func(run workflow.RunRecord, node workflow.NodeView, outcome workflow.ProbeOutcome, elapsed time.Duration) {
			svcBridge.ReportDeadSessionProbe(run.Run, node.Name, deadSessionProbePayload{
				Anchor: outcome.Anchor,
				PID:    outcome.PID,
				Reason: outcome.Reason,
				Note:   fmt.Sprintf("挂起 %s 探活判死（早于挂起阈值收口）", elapsed.Round(time.Second)),
			})
		}
		svcSpawnState = "on(" + addr + ")（run 落 service 节点挂起+session 启动；完成信号 ServiceSessionCompleted 续行；#337 pid 探活先行探针+死会话 transcript 写入=on）"
		// #317 部署面指纹对账：~/bin 宿主会话执行件 vs 仓内 connectors/dsh 逐文件 sha256
		// （单一权威源=仓内；漂移=告警日志不阻断启动零翻转——对账形态 [deploy-fingerprint]）。
		checkDeployFingerprint317(func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		svcBridge.SetContextAssembler(asm.Pack)
		// #247 桥不可达立即升级：投递前 1s 活性探测失败即发 Escalate（不等 20min
		// service-timeout 才可见）；bus/sch 缺席=nil 零翻转，spawn-error 投影照落。
		svcBridge.SetEscalator(serviceSpawnEscalator(boot.core.bus, sch, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		}))
		// #217 结构化改动账回写源注入（wbStore=SQLiteRepo 的 SessionConfigStore 面——
		// git 后端不实现=诚实缺席零翻转；完成回执三词随 ServiceSessionCompleted 入库）。
		if s, ok := repo.(repository.SessionConfigStore); ok && s != nil {
			svcBridge.SetWritebackStore(s)
		}
		// #392 ServiceInstance 现实面接线（docs DB 就绪即可注入——spawn 受理/完成信号
		// upsert ServiceInstance + lastHeartbeat 续命；repo 缺席=零翻转）。
		bindServiceInstanceWiring(svcBridge, repo, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
	}

	boot.bridges.spawnLog = spawnLog
	boot.bridges.svcBridge = svcBridge
	boot.bridges.asm = asm
	boot.bridges.svcSpawnState = svcSpawnState
}

func (boot *coredStartup) configurePlanAndOpsBridges() error {
	sch := boot.scheme
	secrets := boot.stores.secrets
	repo := boot.stores.repo
	runOpts := boot.workflow.runOpts

	// plan session 启动面（2026-11-29 用户裁决 workflow.md §9c：apply 后第一个环节=plan session，
	// unit=agent/op=plan-design/executor=dsh，产出 PlanDoc/ImplDoc 可见）——Scheme adapter
	// planSession.enabled=true 且宿主 spawn 地址在场才挂接（零翻转口径：缺席 plan-design 节点
	// 照旧纯查表推进不挂起）。启动投影落点恒构建（缺席时面在账零行为翻转）。
	planLog := workflow.NewPlanSessionLog(nil)
	var planBridge *planSpawnBridge
	planSpawnState := "off（零翻转——plan-design 节点照旧纯查表推进；scheme adapters.planSession.enabled=false 或缺席）"
	if pa, ok := func() (string, bool) {
		if sch == nil {
			return "", false
		}
		adapter, found := sch.PlanSessionAdapter()
		return adapter.Agent, found && adapter.Enabled
	}(); ok {
		planBridge = newPlanSpawnBridge(planLog, sch.SpawnAddr("plan"), pa, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		runOpts.PlanSessions = planBridge
		planSpawnState = "on（run 落 plan-design 节点挂起+重型 dsh session 启动；完成信号 PlanSessionCompleted 续行+产物可见）"
	}
	// openai CLI agent 会话启动面（issue #324 feat(agent)——agent 执行单元支持 openai CLI
	// （codex 类）作为 LLM provider）：CORE_SYSTEM_AGENTCLI_SPAWN_ADDR 配置即挂接桥（run 落
	// provider=openai-cli 的 unit=agent 节点挂起+启动 openai CLI 子进程会话；登录态检测/
	// 登录 URL 透出/轮询/凭据 secret 引用解析都在宿主侧——本桥零命令零拼接）；缺席=零翻转
	// 口径（openai-cli 形态节点照旧纯查表推进不挂起）。启动投影落点恒构建（写穿透+恢复——
	// 桥缺席时面在账零行为翻转）。
	cliSpawnLog := workflow.NewAgentCLISpawnLog(&workflow.AgentCLISpawnOptions{Store: boot.stores.rtStore})
	if err := cliSpawnLog.RestoreError(); err != nil {
		return fmt.Errorf("恢复 agent-cli 启动记录: %w", err)
	}
	var cliBridge *agentCLIBridge
	cliAddr := sch.SpawnAddr("agentcli") // scheme 直配；缺席=off（无兜底——缺口显式可见）
	cliSpawnState := "off（零翻转——openai-cli 形态节点照旧纯查表推进；runtime.spawnBridges.agentcliSpawn 全缺席）"
	if cliAddr != "" {
		cliSpawnState = "on(" + cliAddr + ")（run 落 provider=openai-cli 节点挂起+openai CLI 会话启动；完成信号 OpenAICLISessionCompleted 续行）"
		cliBridge = newAgentCLIBridge(cliSpawnLog, nil, cliAddr, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		runOpts.OpenAICLISpawns = cliBridge
	}
	// connectops 节点 op 执行面（2026-11-28 用户裁决「做成workflow的一个节点。即gh-release
	// 包括git push/release[scheme调用]」——opsrun.go/ops_bridge.go）：CORE_SYSTEM_CONNECTOPS_RUN=on
	// 即挂接（run 落 unit=connectops 节点挂起+按 node.Connector 查注册表 Invoke；回执直接续行
	// on=connectops-resume / 失败 on=connectops-error 留挂起）；缺席=非交付节点纯查表推进，
	// 交付类 op（#228：issue-comment/issue-close/repo-push/release-publish）fail-closed 显式失败
	// ——外部世界零变化不得谎称 converged。docs 域连接器（connectops-docs——git-push/
	// release-publish）随注册在位；ConnectorOps 对象 spec.config 声明值经 ApplyConfig 注入
	// （registry 可配置契约）。
	var opsBridge *opsRunBridge
	opsSpawnState := "off（交付类 op fail-closed——issue-comment/issue-close/repo-push/release-publish 落点显式失败；其余 connectops 节点纯查表推进；CORE_SYSTEM_CONNECTOPS_RUN 缺席）"
	if repo != nil && sch != nil {
		connectors.RegisterOpsConnector(docsdocs.New(repo, sch))
		// #254 connectops-user-system-sso：注入秘密库（client_secret 引用式取值）；
		// 同型覆盖 init 缺省实例（后到生效）。
		var ssoStore connectors.SecretStore
		if secrets != nil {
			ssoStore = secrets
		}
		connectors.RegisterOpsConnector(usersysso.New(ssoStore))
		applyConnectorConfigs(repo)
		// 通知出站优先走 ConnectorOps（req-approval-bind-user-feishu：Provider feishu → connectops-feishu
		// → User 绑定 → 本人）。声明非 http/文档库缺席=保留 --outbound-exec 跨进程桥（既有行为面）。
		if c, ok := connectors.LookupOpsConnector(feishuconn.TypeName); ok && connectorMode(c) == "http" {
			boot.core.dlOpts.Outbound = connectorOutbound{Conn: c, Repo: repo}
			if *boot.flags.OutboundTimeout > 0 {
				boot.core.dlOpts.OutboundTimeout = *boot.flags.OutboundTimeout
			}
			fmt.Fprintf(os.Stderr, "cored: 通知出站=ConnectorOps/%s（Provider feishu 进程内 http 通道；按 User 飞书绑定发到本人——未绑定显式 failed，不回落默认收件人）\n", feishuconn.TypeName)
		}
		if boot.core.connectOpsRun == "on" { // #270 B5：runtime.connectops.run（env 兼容窗口兜底在 FacesOver 内）
			opsBridge = &opsRunBridge{repo: repo, bus: boot.core.bus, memo: boot.workflow.runMemo, logf: func(f string, a ...any) {
				fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
			}}
			// #544：agent-cli 会话预算热读面（runGovernance.agentCli.sessionTimeout——
			// invokeContext 与 connectops-codex envelope 同源；缺省 6h）。
			opsBridge.scheme = sch
			if secrets != nil {
				opsBridge.secrets = secrets
			}
			// #341 参数缺口：repo-push 的 dir 解析源=--code-repo name=path 本地检出映射
			//（映射缺席=连接器显式缺口形态保留，不猜测检出位置）。#349 与跨仓 verify
			// 共用上面解析出的同一份映射，零双份解析漂移。
			opsBridge.codeRepos = boot.workflow.codeRepoDirs
			if len(opsBridge.codeRepos) > 0 {
				names := make([]string, 0, len(opsBridge.codeRepos))
				for n := range opsBridge.codeRepos {
					names = append(names, n)
				}
				sort.Strings(names)
				fmt.Fprintf(os.Stderr, "cored: repo-push dir 解析面=on（--code-repo %s——按 repo 名映射本地检出，缺失走显式缺口形态）\n", strings.Join(names, ","))
			}
			opsBridge.managed = boot.stores.managed
			// 能力→Provider→Skill 缓存（provider.md 规则 8）：op 成功即把「这个能力在这里
			// 怎么用成」沉淀为该 Provider 名下的缓存技能（幂等命名，按 connector→Provider 解析）。
			opsBridge.skills = boot.core.skillStore
			opsBridge.providerOfConnector = providerResolver(repo)
			runOpts.ConnectOpsRunner = opsBridge
			opsSpawnState = "on（run 落 connectops 节点挂起+三通道 Invoke；ConnectorScheme 契约对账；回执续行 connectops-resume/error）"
		}
	}
	if opsBridge != nil {
		if cliBridge == nil {
			cliBridge = newAgentCLIBridge(cliSpawnLog, nil, "", nil)
			cliSpawnState = "on（ConnectorOps CLI）"
		}
		runOpts.ConnectorAgentSpawns = cliBridge
		library := newWorkLibrary(repo, boot.stores.ctxIndex)
		workspaces, _ := boot.stores.rtStore.(runtimestore.WorkspaceStore)
		var workSecrets workSecretStore
		if boot.stores.secrets != nil {
			workSecrets = boot.stores.secrets
		}
		cliBridge.local = &connectorAgentRuntime{
			workspaces: workspaces, workspaceWake: make(chan struct{}, 1),
			library: library, drafts: boot.core.drafts, relay: &workcontext.Relay{},
			repo: repo, ops: opsBridge, events: &eventpub.Publisher{Sch: sch, Bus: boot.core.bus}, context: boot.bridges.asm, workflowDesign: &boot.workflow.workflowDesignSource, workDocs: &boot.workflow.workDocSource, access: boot.workflow.innerRunner.AgentDocumentAccess, secrets: workSecrets,
		}
	}

	boot.bridges.planBridge = planBridge
	boot.bridges.planSpawnState = planSpawnState
	runOpts.RunsRemoved = runResourceCleanup(cliBridge, cliSpawnLog, boot.bridges.spawnLog, boot.workflow.runMemo)
	boot.bridges.cliSpawnLog = cliSpawnLog
	boot.bridges.cliBridge = cliBridge
	boot.bridges.cliSpawnState = cliSpawnState
	boot.bridges.opsBridge = opsBridge
	boot.bridges.opsSpawnState = opsSpawnState
	return nil
}

func (boot *coredStartup) configureNodeExecutors() error {
	var err error
	sch := boot.scheme
	secrets := boot.stores.secrets
	repo := boot.stores.repo
	runOpts := boot.workflow.runOpts

	// nodeExecute 节点执行面（core_design/concepts/node-execute.md v2——与 connectops 零复用的
	// 独立执行单元）：CORE_SYSTEM_NODEEXECUTE_RUN=on 即挂接（三型 builtin/generated/script；
	// 产物归档 storages/node-executes/<name>/<sha> 幂等复用，sha 入 run 上下文账）。
	// 缺席=零翻转口径（nodeExecute 节点照旧纯查表推进）。
	var documentSecrets *secretstore.DocumentSecrets
	if key := strings.TrimSpace(os.Getenv("CORE_SYSTEM_DOCUMENT_SECRET_KEY")); key != "" {
		documentSecrets, err = secretstore.NewDocumentSecrets(secrets, key)
		if err != nil {
			return err
		}
	}
	var neBridge *nodeExecuteBridge
	var auditState *nodeExecuteAuditState
	nodeExecuteState := "off（零翻转——nodeExecute 节点照旧纯查表推进；CORE_SYSTEM_NODEEXECUTE_RUN 缺席）"
	if repo != nil && boot.core.nodeExecuteRun == "on" { // #270 B5：runtime.nodeExecute.run
		archive := sch.RuntimeString("nodeExecute", "archive") // scheme 直配；缺席=缺省常量（单通路无兜底）
		if archive == "" {
			archive = "storages/node-executes"
		}
		neRunner := nodeexecute.NewRunner(archive)
		auditState = &nodeExecuteAuditState{rtStore: boot.stores.rtStore}
		// 内置动作装配：page-audit 的报告入库面=文档库（repo），VLM 判定面=Provider 多模态 chat
		// （diffGen 复用同一 Provider 解析/密钥/重试通路，taskModelMapping["page-audit"] 选模型），
		// 引擎状态注入面=auditState（#327 盲区 3——runs 后注入解环）。
		registerBuiltinNodeExecutes(neRunner, builtinDeps{
			Sch:              sch,
			Repo:             repo,
			Judge:            visionJudge{g: boot.workflow.diffGen},
			State:            auditState,
			Logf:             func(f string, a ...any) { fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...) },
			Chrome:           sch.RuntimeString("chrome", "bin"), // scheme 直配；缺席=off（探测面自报缺口，无兜底）
			Secrets:          boot.core.secStore,
			WorkflowDecision: boot.core.systemOne,
		})
		// #446 系统运维域工具集声明化注册（selfupgrade/hostmetrics/timersched/patrol 的
		// 只读探活/读数面收拢为一张 builtin 表——既有派发/触发面零翻转，见 nodeexecute_ops_tools.go）。
		registerOpsNodeExecuteTools(neRunner, opsToolDeps{Logf: func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		}})
		neBridge = &nodeExecuteBridge{designReady: make(chan struct{}), repo: repo, memo: boot.workflow.runMemo, runner: neRunner, sch: sch, documentSecrets: documentSecrets, logf: func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		}}
		if boot.stores.store != nil {
			neBridge.events = boot.stores.store
		}
		if secrets != nil {
			neBridge.secrets = secrets
		}
		registerMonitors(neBridge, &eventpub.Publisher{Sch: sch, Bus: boot.core.bus})
		runOpts.NodeExecuteRunner = neBridge
		runOpts.DeferNodeExecuteRecovery = true
		nodeExecuteState = "on（run 落 nodeExecute 节点挂起+三型执行；产物 sha 归档复用）"
	}
	// 批量 fan-out 执行桥（2026-11-28 用户令「issuse是一批的。judge判断哪些要下发…走多个子流程条。
	// 最后聚合汇总」——fanout.go 第四形态装配半边）：run 落 unit=workflow ∧ fanout 节点挂起
	// 后由本桥读执行计划（run 上下文账/WorkflowPlan 实体）派发子 run（每项一链）+ ChildStarted
	// 计划项绑定；零项 FanoutZero 放行。缺席=零翻转（fanout 节点照旧纯查表推进）。
	fanoutSpawnState := "off（零翻转——fanout 节点照旧纯查表推进）"
	var fanBridge *fanoutBridge
	if repo != nil {
		fanBridge = &fanoutBridge{repo: repo, memo: boot.workflow.runMemo, logf: func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		}}
		runOpts.FanoutLauncher = fanBridge
		fanoutSpawnState = "on（run 落 fanout 节点读计划派发子 run；零项 FanoutZero 放行）"
	}

	boot.bridges.documentSecrets = documentSecrets
	boot.bridges.neBridge = neBridge
	boot.bridges.auditState = auditState
	boot.bridges.nodeExecuteState = nodeExecuteState
	boot.bridges.fanoutSpawnState = fanoutSpawnState
	boot.bridges.fanBridge = fanBridge
	return nil
}
