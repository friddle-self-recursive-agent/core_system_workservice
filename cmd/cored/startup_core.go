package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/aliyunsystemone"
	feishuconn "github.com/friddle-self-recursive-agent/core_system_workservice/connectors/feishu"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/jev" // connectops-jev 注册（2026-11-28 用户裁定判定域缺省形态——judge 经 connectops 到 jev）
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/magpie"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/ghcred"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/outbound"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pageaudit"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type startupCore struct {
	notifyPushEvents string
	nodeExecuteRun   string
	connectOpsRun    string
	skillStore       *skill.FileStore
	bus              *eventbus.Bus
	semanticBus      *eventbus.SemanticBus
	dlOpts           *workflow.DeliveryOptions
	draftOpts        *draft.Options
	drafts           *draft.Store
	secStore         connectors.SecretStore
	ghSecretRef      string
	ghResolver       ghcred.Resolver
	systemOne        *aliyunsystemone.Connector
}

func (boot *coredStartup) readCommittedScheme(ctx context.Context) error {
	if boot.stores.repo != nil {
		scope, name := boot.scheme.RootObjectKey()
		committed, err := boot.stores.repo.Get(ctx, schemelib.KindScheme, scope, name)
		if err == nil {
			next, err := scheme.Load(committed.Content)
			if err != nil {
				return fmt.Errorf("加载仓库中的根 Scheme: %w", err)
			}
			boot.scheme.Replace(next)
		} else if !errors.Is(err, repository.ErrNotFound) && !errors.Is(err, repository.ErrNotRegistered) {
			return fmt.Errorf("读取仓库中的根 Scheme: %w", err)
		}
	}

	if err := boot.seedBuiltins(ctx); err != nil {
		return err
	}
	if boot.stores.ctxIndex != nil {
		if err := boot.stores.ctxIndex.Build(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "cored: context index build: %v\n", err)
		}
	}

	return nil
}

func (boot *coredStartup) applyRuntimeDefaults() {
	fl := boot.flags
	sch := boot.scheme

	// #270 B2：调度/巡逻与会话活性参数 scheme 声明覆盖（runtime.scheduler / runtime.sessionWatch
	// 声明在册的叶子逐字段覆盖 flag 值——取值优先级单点 sch.SchedulerOver/SessionWatchOver，
	// 此处即覆盖后唯一装配基线；全部消费点为装配期读一次，改声明需重启；flag 形态兼容窗口
	// 内继续生效——scheme 未声明叶子原值透传零翻转）。
	b2Sched := sch.SchedulerOver(scheme.SchedulerConfig{
		ReconcileInterval: *fl.ReconcileInterval,
		AdvanceInterval:   *fl.AdvanceInterval,
		AutoAudit: scheme.AutoAuditConfig{
			Interval: *fl.AutoAuditInterval, Max: *fl.AutoAuditMax, MinCount: *fl.AutoAuditMinCount,
			Dedup: *fl.AutoAuditDedup, Repo: *fl.AutoAuditRepo, Owner: *fl.AutoAuditOwner,
			Publish: *fl.AutoAuditPublish, DryRun: *fl.AutoAuditDryRun, State: *fl.AutoAuditState,
		},
	})
	*fl.ReconcileInterval, *fl.AdvanceInterval = b2Sched.ReconcileInterval, b2Sched.AdvanceInterval
	*fl.AutoAuditInterval, *fl.AutoAuditMax, *fl.AutoAuditMinCount = b2Sched.AutoAudit.Interval, b2Sched.AutoAudit.Max, b2Sched.AutoAudit.MinCount
	*fl.AutoAuditDedup, *fl.AutoAuditRepo, *fl.AutoAuditOwner = b2Sched.AutoAudit.Dedup, b2Sched.AutoAudit.Repo, b2Sched.AutoAudit.Owner
	*fl.AutoAuditPublish, *fl.AutoAuditDryRun, *fl.AutoAuditState = b2Sched.AutoAudit.Publish, b2Sched.AutoAudit.DryRun, b2Sched.AutoAudit.State
	b2Watch := sch.SessionWatchOver(scheme.SessionWatchConfig{
		Interval: *fl.SessionWatchInterval, Heartbeat: *fl.HeartbeatInterval,
		StallThreshold: *fl.StallThreshold, HealRetryLimit: *fl.HealRetryLimit, HealWord: *fl.SelfHealWord,
	})
	*fl.SessionWatchInterval, *fl.HeartbeatInterval = b2Watch.Interval, b2Watch.Heartbeat
	*fl.StallThreshold, *fl.HealRetryLimit, *fl.SelfHealWord = b2Watch.StallThreshold, b2Watch.HealRetryLimit, b2Watch.HealWord

	// #270 B3：通知面 scheme 声明覆盖（runtime.notify——dedupWindow/minLevel 覆盖 flag 值；
	// pushEvents/wake.{cooldown,types} env 兜底在 NotifyOver 内收拢，声明在册=env 不覆盖）。
	b3Notify := sch.NotifyOver(scheme.NotifyConfig{DedupWindow: *fl.NotifyDedupWindow, MinLevel: *fl.NotifyMinLevel})
	*fl.NotifyDedupWindow, *fl.NotifyMinLevel = b3Notify.DedupWindow, b3Notify.MinLevel
	boot.core.notifyPushEvents = b3Notify.PushEvents
	// #270 B5：面/能力开关与采样 scheme 声明覆盖（metrics/ghIssueWatch/outbound 段）。
	b5Faces := sch.FacesOver(scheme.FacesConfig{
		MetricsSource: *fl.MetricsSource, MetricsWindow: *fl.MetricsWindow, WatchSource: *fl.WatchSource,
		IssueScanPerPage: *fl.IssueScanPerPage, OutboundTimeout: *fl.OutboundTimeout,
	})
	*fl.MetricsSource, *fl.MetricsWindow, *fl.WatchSource, *fl.OutboundTimeout =
		b5Faces.MetricsSource, b5Faces.MetricsWindow, b5Faces.WatchSource, b5Faces.OutboundTimeout
	boot.core.connectOpsRun, boot.core.nodeExecuteRun = b5Faces.ConnectOpsRun, b5Faces.NodeExecuteRun

	// #270 B4：审批/内判 scheme 声明覆盖（runtime.approval——approval.timeout 全局缺省 TTL /
	// proposalAutoApprove 分流清单；innerJudge 两叶经 approvaldiff.SetScheme 注入声明面，
	// Generator/Runner 每次判决现读=热刷新；env 形态 2026-12-17 用户令起作废）。
	b4Approval := sch.ApprovalOver(scheme.ApprovalConfig{Timeout: *fl.ApprovalTimeout, ProposalAutoApprove: *fl.ProposalAutoApprove})
	*fl.ApprovalTimeout, *fl.ProposalAutoApprove = b4Approval.Timeout, b4Approval.ProposalAutoApprove
	approvaldiff.SetScheme(sch)

	// 诊断开关走声明面（runGovernance.debug——2026-12-17 用户令「没有 env 不读 env」：
	// CORE_SYSTEM_FANOUT_JOIN_DEBUG / CORE_SYSTEM_RUN_SWEEP_DEBUG env 形态作废）。
	workflow.SetDebugFlags(sch.RunGovernance().DebugFanoutJoin, sch.RunGovernance().DebugSweep)

	// pageAudit chrome 并发闸走声明面（runtime.pageAudit.maxChrome——env 形态作废）。
	pageaudit.ApplyScheme(sch)
}

func (boot *coredStartup) openSkills(ctx context.Context) {
	fl := boot.flags

	if boot.stores.managed != nil {
		stopManaged := boot.stores.managed.Start(ctx, boot.stores.repo, 2*time.Second, func(err error) {
			fmt.Fprintf(os.Stderr, "cored: 运行对象对账失败: %v\n", err)
		})
		boot.onClose(stopManaged)
	}
	// #261 控制台 Skill 面：全局技能目录（--skills-dir；缺省随 ops DB 落同目录 skills/，
	// 技能是部署侧人写/对话沉淀的文本，不随可丢弃的 ops DB 表走、也不进公开仓）。
	skillDir := strings.TrimSpace(*fl.SkillsDir)
	if skillDir == "" && *fl.OpsDB != "" {
		skillDir = filepath.Join(filepath.Dir(*fl.OpsDB), "skills")
	}
	var skillStore *skill.FileStore
	if skillDir != "" {
		skillStore = skill.NewFileStore(skillDir)
		fmt.Fprintf(os.Stderr, "cored: Skill 面=on(dir=%s；/v1/skills 清单/草稿/启停/dry-run——启用技能进 agent ContextPack 注入段)\n", skillDir)
	} else {
		fmt.Fprintf(os.Stderr, "cored: Skill 面=off（--skills-dir 未给且无 --ops-db；/v1/skills 503 诚实缺席）\n")
	}

	boot.core.skillStore = skillStore
}

func (boot *coredStartup) startEventBus(ctx context.Context) {
	ctxIndex := boot.stores.ctxIndex
	skillStore := boot.core.skillStore

	// 2026-11-28 用户裁决「git提交这个不是功能。删掉功能。做成workflow的一个节点」：常驻
	// docs 导出器（maybeStartDocsExporter/旧三 env 键）已删——导出=connectops-docs 连接器的
	// git-push/release-publish op（workflow 节点执行时拍一发一；过滤=scheme docTypes 声明）。

	// 事件总线 + 写路径引擎（--allow-apply 才暴露；缺省只读）。
	// LoopRequested 自循环点火同源 1min 窗口（issue #49——dedup 已有但 cli-loop:<unixnano>
	// 每次唯一绕过窗口，风暴烧配额无产出；同源键 + 类型窗口覆盖让窗口真正生效）。
	bus := eventbus.NewBus(&eventbus.Options{
		Ops:              boot.stores.store,
		TypeDedupWindows: map[string]time.Duration{workflow.LoopType: time.Minute},
	})
	// #88 语义去重总线（Escalate 风暴）：runGovernance.ingest.semanticDedup 显式开启才给
	// publisher 注入（缺省 nil=零翻转，老调用方行为不变；#270 B1 迁移——env 形态
	// CORE_SYSTEM_SEMANTIC_DEDUP 兼容窗口兜底）。开启后 POST /v1/events 与引擎内所有
	// Escalate 事件走稳定键 dedup，同因窗口内合并不刷屏；窗口取 --notify-dedup-window
	//（缺省走 SemanticBus 默认）。装配期读一次（总线构造），非热刷新。
	var semanticBus *eventbus.SemanticBus
	if boot.scheme.RunGovernance().IngestSemanticDedup {
		semanticBus = eventbus.NewSemanticBus(bus, *boot.flags.NotifyDedupWindow)
		fmt.Fprintf(os.Stderr, "cored: Escalate 语义 dedup=on（#88 稳定键同因合并，窗口 %s）\n", *boot.flags.NotifyDedupWindow)
	}
	if ctxIndex != nil {
		if *boot.flags.DocsBackend == "sqlite" || *boot.flags.DocsBackend == "mariadb" {
			go ctxIndex.StartDesignUpdates(ctx, bus)
		} else {
			go ctxIndex.Start(ctx, bus)
		}
	}
	// #449（2026-12-09 用户裁决）：Provider 自动缓存先 disable——启动时一次性把现存
	// origin=provider-cache 条目标 stale（reason=disabled-by-decree-2026-12-09，不删文件、
	// 证据留存），PromptSection 随即停注；手写/对话沉淀不受影响。自动沉淀入口已在装配面断开，
	// 服务能力回归 Provider 直供。重做缓存需按 provider.md 规则 8 新设计文档再议。
	if skillStore != nil && skillStore.Configured() {
		if n, err := skillStore.DisableProviderCache(); err != nil {
			fmt.Fprintf(os.Stderr, "cored: #449 Provider 缓存退役标 stale 失败: %v\n", err)
		} else if n > 0 {
			fmt.Fprintf(os.Stderr, "cored: #449 Provider 自动缓存已停用（%d 条旧缓存标 stale，证据留存，改由 Provider 直供）\n", n)
		}
	}
	// Provider 契约变更 → 该 Provider 沉淀的 Skill 缓存默认作废（provider.md 规则 8；
	// 缓存目录未接线=零动作）。失效=标 stale 不删文件（证据留存），PromptSection 立即停注。
	// #449 后缓存已退役：本订阅仅对遗留条目兜底（不会与退役 reason 冲突——已 stale 不覆盖）。
	startSkillCacheInvalidation(ctx, bus, skillStore)

	boot.core.bus = bus
	boot.core.semanticBus = semanticBus
}

func (boot *coredStartup) configureDelivery() error {
	// 触发骨架（dispatch 接线：第二段 v0.12 订阅面动态化 → 第三段 v0.13 引擎主体第一段
	// → 第四段 v0.14 引擎主体第二段：派发执行投影 → 第五段 v0.15 引擎主体第三段
	// 真实启动第一子段：workflow 触发面接线 → 第六段 v0.16 引擎主体第四段
	// 真实启动第二子段：notification 送达面接线 → 第四段收尾 v0.17：受理后真实通道出站挂接
	// → 第七段 v0.18 引擎主体第五段：agent 唤醒面接线）：
	// 订阅集合由 scheme.dispatch 表推导（on: 类型集合/通配 *→全类型一条；含通配坍缩），
	// 留痕携命中行投影 route/cc/for/owner（owner 字面量谓词随解析激活：involved scope 根
	// systems/<s>→<s>，global/builtin 同名）+ 执行绑定投影 executor/target/wired，
	// 全表未命中=dead-letter 兜底可见
	// （GET /v1/triggers；eventId/dedupKey 与 apply 回执/event_log 同源）；
	// 派发决策可查询（GET /v1/triggers/resolve：对齐快照回答「若到达路由到哪、由谁执行」，
	// 零副作用；execution 投影=route/cc 目标执行面绑定，未知目标=unbound 缺口可见）。
	// 随总线装配、查询面恒开（写面关断时不产生事件，received=0 照常 200）。
	// workflow 触发面接线（v0.15）：run 投影落点挂接 + 执行面登记——route 目标执行面=workflow
	// 的留痕推进为一次对账 run 投影（对账锚→core-workflow；直接引用→按 builtin 注册表解析，
	// 未命中=平台对象引用可见；GET /v1/workflows/runs 查询）。run=触发已受理+声明起点，
	// 相位态机不推进（deferred）。
	// notification 送达面接线（v0.16）：送达投影落点挂接 + 执行面登记——执行面=notification
	// 的绑定（route 主路与 cc 旁路，origin 维度留痕）推进为一条送达投影
	// （GET /v1/notifications/deliveries 查询）。
	// 真实通道出站注入（v0.17）：--outbound-exec 给定时受理后异步出站（exec 桥→实现侧出站
	// 命令，信封协议 connectors.OutboundEnvelope），送达投影 status 翻转 accepted→sent/failed
	// （sent/failed 计数可查；一次尝试，重试/降级/静默 declared-deferred）。
	// agent 唤醒面接线（v0.18）：唤醒投影落点挂接 + 执行面登记——执行面=agent（`<p>-agent`
	// 族：Escalate→root-agent、HeartbeatLost→parent-agent）的绑定（route 主路与 cc 旁路，
	// origin 维度留痕）推进为一条唤醒投影（GET /v1/agents/wakes 查询）。唤醒投影出现 ≠
	// agent 会话已启动（真实启动=agent-session 域，declared-deferred）。
	// 相位态机→刹车→冷却→minLevel 仍 declared-deferred（cored-bridge.md §2.3）。
	dlOpts := &workflow.DeliveryOptions{Store: boot.stores.rtStore} // 送达投影写穿透+恢复（G-01）
	if boot.stores.repo != nil {
		// 通道投影真值（issue #286 ①）：通配 notification/* 落到具体用户 → 通道投影
		// approvalChannel（im/feishu）真值，im 路由与飞书 open_id 解析据此入库可查；
		// 未绑定保留 "*" 诚实形态。
		dlOpts.AssigneeChannel = approvalChannel
	}
	if *boot.flags.OutboundExec != "" {
		argv, err := outbound.ParseCommand(*boot.flags.OutboundExec)
		if err != nil {
			return fmt.Errorf("--outbound-exec 解析失败: %w", err)
		}
		bridge, err := outbound.NewCommand(argv)
		if err != nil {
			return fmt.Errorf("--outbound-exec 构建失败: %w", err)
		}
		if boot.stores.secrets != nil {
			// 部署装配锚经子进程 env 注入（凭据值本身永不跨进程边界——实现侧经引用式
			// 取值自行解析 secret:<name>，依赖方向声明不变，provider.md 规则 6）。
			bridge.ExtraEnv = []string{"CORE_SYSTEM_SECRETS_DB=" + boot.stores.secrets.Path()}
		}
		dlOpts.Outbound = execOutbound{cmd: bridge}
		dlOpts.OutboundTimeout = *boot.flags.OutboundTimeout
		fmt.Fprintf(os.Stderr, "cored: 真实出站已注入（exec 桥 argv=%d 令牌 超时=%s；送达受理后异步出站 status=accepted→sent/failed）\n",
			len(argv), *boot.flags.OutboundTimeout)
	}

	boot.core.dlOpts = dlOpts
	return nil
}

func (boot *coredStartup) registerConnectors(ctx context.Context) {
	// 对象 spec 解析接线（v0.27 表投影首段+v0.28 相位投影与迁移判定接线，workflows 规则
	// 16）：文档库挂载即注入对象 spec 解析面（object 源 run 相位序列/声明表按文档库 spec
	// 投影，零缓存=apply 入库即生效；相位投影即点亮既有表驱动判定——判定器零改动）。未挂
	// 文档库=能力缺席，既有行为面不变。
	// 草稿缓存（apply.md §1 编辑与发布分离）：进程内存为底，读面恒开，写操作随写面开关。
	// --ops-db 给定=持久化部署：写入/弃稿写穿 ops DB draft 表 + 启动恢复（ops-log.md §2）；
	// 缺省纯内存语义不变（重启即清，草稿可重放）。
	var draftOpts *draft.Options
	if *boot.flags.OpsDB != "" {
		draftOpts = &draft.Options{Persistence: draftOpsStore{boot.stores.store}}
	}
	drafts := draft.NewStore(draftOpts)
	// 审批判决文档生成面（2026-11-28 用户裁定 ops_core_inner_agent——「审批裁定的时候走一个小内置 agent[调用 llm 即可]整理下 DocumentDiff。生成 Diff 文档。告诉我改了什么」）：
	// 文档库在册即挂接（读稿+现值→Provider low 档调 LLM 整理→DocumentDiff 入库，workflow-engine writer；同名幂等防重复）；
	// 秘密库缺席=secret: 引用解析缺口可见（判决降级为缺席注记不编造）。声明面=scheme docTypes DocumentDiff+
	// Workflow.spec.approval.diffSummary（diffAgent=ops_core_inner_agent 形态）。
	var secStore connectors.SecretStore
	if boot.stores.secrets != nil {
		secStore = boot.stores.secrets // 真 nil 接口——typed-nil 指针会让 ResolveSecret 误入 store.Secret panic
	}
	// #329 GH 凭据面统一解析：scheme runtime.ghIssueWatch.secretRef（缺席时回查 Provider/global/gh）
	// → provider/secrets-db 解析 → 内存持有；声明缺席=env 降级兼容期（显式注记）。一处构建，
	// connectops-gh（全 op 含读/评/关+mode=cli 无 gh CLI REST 直连+owner/repo 推导）/ghwatch/
	// ghIssueText/approvaldiff 全消费点共享同一 Resolver（零散落 os.Getenv("GH_TOKEN")）。
	ghSecretRef := ghcred.SecretRefFromRuntime(boot.scheme.Spec.Runtime)
	if ghSecretRef == "" && boot.stores.repo != nil {
		if provObj, perr := boot.stores.repo.Get(ctx, schemelib.KindProvider, "global", "gh"); perr == nil && provObj != nil {
			ghSecretRef = ghcred.SecretRefFromProviderYAML(provObj.Content)
		}
	}
	ghResolver := ghcred.Resolver{SecretRef: ghSecretRef, Secrets: secStore}
	SetGHTokenResolver(ghResolver)
	if baseGH, ok := connectors.LookupOpsConnector("connectops-gh"); ok {
		ghDefaultOwner, ghDefaultRepo := ghcred.DefaultRepoFromRuntime(boot.scheme.Spec.Runtime)
		connectors.RegisterOpsConnector(ghcred.WrapOpsConnector(baseGH, ghResolver, ghDefaultOwner, ghDefaultRepo))
	}
	// connectops-feishu（飞书通知/通讯录）：注册实例注入秘密库（secret:feishu/app-id|app-secret
	// 的 http 通道解析；cli 通道由 lark-cli 子进程按同一引用口径解析）。对象 spec.config 经
	// applyConnectorConfigs 后续注入 mode/binary/defaultTo 等声明值。
	feishuDriver := feishuconn.New(feishuconn.Config{})
	feishuDriver.SetSecretStore(secStore)
	connectors.RegisterOpsConnector(feishuDriver)
	systemOne := aliyunsystemone.New(secStore, nil)
	connectors.RegisterOpsConnector(systemOne)
	// connectops-jev（判定域 http 通道）：secretRef 声明面凭据解析需要秘密库（R-ENG-15 禁 env 直读——
	// tokenEnv 仅存量声明兼容降级）。
	jev.SetSecretStore(secStore)
	// #255：connectops-magpie install 的容器 env 凭据引用（secret:magpie-*）在安装时解析；
	// 秘密库缺席=install 显式报缺口，绝不把 "secret:..." 字面量注进容器。
	magpie.SetSecretStore(secStore)
	// issue #402 律五残留收口：usage plugin 凭据单源对账——secret: 引用命中 + env 裸键残留告警。
	reconcileUsageSecret(secStore)

	boot.core.draftOpts = draftOpts
	boot.core.drafts = drafts
	boot.core.secStore = secStore
	boot.core.ghSecretRef = ghSecretRef
	boot.core.ghResolver = ghResolver
	boot.core.systemOne = systemOne
}
