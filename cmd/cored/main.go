// cored Core 常驻进程（v0.3）：Scheme 载入自检 + 只读查询面 + 显式开启的 Apply 写入口。
// 设计依据：core_system_instance/impl/self-recursive-core.md（cored=冷启动入口与调试用途）
// 与 runtime/cored-bridge.md（plugin↔cored 桥：CORED_READY 就绪行 + /v1 查询面）。
// 部署锚点一律经参数/环境注入（--scheme/--docs/--ops-db / CORE_SYSTEM_*），不内置真实路径。
// 写面缺省关闭（缺省只读暴露）；--allow-apply 显式开启后 POST /v1/apply 是唯一写端点，
// 内部收敛 apply.Engine 三步闸门（scheme 准入=kind 注册+spec 结构校验→权限准入→乐观锁入库→DocApplied 事件）。
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	_ "github.com/friddle-self-recursive-agent/connectops-gh/gh" // connectops-gh 注册（init 自注册——2026-11-28 opsrun.go 执行面消费）
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/aliyunsystemone"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/docsdocs"
	feishuconn "github.com/friddle-self-recursive-agent/core_system_workservice/connectors/feishu"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/jev" // connectops-jev 注册（2026-11-28 用户裁定判定域缺省形态——judge 经 connectops 到 jev）
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/magpie"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/usersysso" // #254 connectops-user-system-sso（四 op：login-url/exchange/whoami/logout）
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	apiserver "github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/certauth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docimport"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docmedia"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docwatch"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/ghcred"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/ghwatch"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/heartbeat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/hostprog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/intake"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lessongap"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/outbound"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pageaudit"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/patrol"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheduler"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/timersched"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
)

func main() {
	// 单实例锁已移至 run() 旗标解析后（R-ENG-24：锁文件按 ops-db 派生——headless 会话
	// 实例（core-headless.db）与产线实例（core-system.db）各持各锁，headless 不再抢
	// 产线锁把主服务顶死（2026-12-10 产线实证：headless 持 ~/.dsh/cored.lock → :36711 起不来）。

	// workservice #29：`cored version` 子命令只回内建 commit 行，不装配常驻服务
	// （watchdog 替换部署判据读面——线上版本 vs main HEAD 自收敛）。非该子命令零翻转。
	if maybeVersion(os.Args[1:]) {
		return
	}
	// #243：自升级助手子命令（一次性容器内执行固定切换序列，不装配常驻服务）。
	if maybeSetupSwap(os.Args[1:]) {
		return
	}
	// #269：客户端证书子命令族（ca/issue/revoke/list-revoked——一次性命令，不装配常驻服务）。
	if maybeCertCommand(os.Args[1:]) {
		if err := runCertCommand(os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "cored:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "documents" {
		if err := runDocumentsCommand(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "cored:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cored:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()
	fl, sch, err := parseCoredFlags()
	if err != nil {
		return err
	}
	// 单实例锁（2026-12-04 根治项；锁路径按 ops-db 派生——同库互斥、异库并存）：
	// CORE_SYSTEM_SINGLE_INSTANCE=0 可关闭（仅排障用）；锁路径无 env 形态（R-ENG-24）。
	if os.Getenv("CORE_SYSTEM_SINGLE_INSTANCE") != "0" {
		lockPath, err := singleInstancePath(*fl.OpsDB)
		if err != nil {
			return err
		}
		release, lerr := acquireSingleInstance(lockPath)
		if lerr != nil {
			// 既有口径：被守护重复启动时的正常拒绝以 0 退出（非错误）。
			fmt.Fprintf(os.Stderr, "cored: 单实例锁拒绝启动：%v（CORE_SYSTEM_SINGLE_INSTANCE=0 可绕过）\n", lerr)
			os.Exit(0)
		}
		defer release()
	}
	addr := fl.Addr
	_ = fl.DocsRoot
	_ = fl.DocsBackend
	_ = fl.DocsDB // 消费面在 stores.go（文档库开装）
	allowApply, outboundExec, outboundTimeout, approvalTimeout := fl.AllowApply, fl.OutboundExec, fl.OutboundTimeout, fl.ApprovalTimeout
	_ = fl.OpsDB
	_ = fl.SecretsDB // 消费面在 stores.go
	reconcileInterval, advanceInterval, watchSource, metricsSource, metricsWindow := fl.ReconcileInterval, fl.AdvanceInterval, fl.WatchSource, fl.MetricsSource, fl.MetricsWindow
	brakesFlag, notifyDedupWindow, notifyMinLevel, proposalAutoApprove := fl.BrakesFlag, fl.NotifyDedupWindow, fl.NotifyMinLevel, fl.ProposalAutoApprove
	// #270 B3/B5 覆盖后生效值（装配期单点——见下方 NotifyOver/FacesOver 覆盖块）。
	var notifyPushEvents, connectOpsRun, nodeExecuteRun string
	sessionWatchInterval, heartbeatInterval, stallThreshold, healRetryLimit := fl.SessionWatchInterval, fl.HeartbeatInterval, fl.StallThreshold, fl.HealRetryLimit
	selfHealWord, verifyTarget := fl.SelfHealWord, fl.VerifyTarget
	_ = fl.RuntimeStoreDriver
	_ = fl.RuntimeDB // 消费面在 stores.go
	designRepos := fl.DesignRepos

	// Open the repository before consuming the runtime declarations. The committed
	// root Scheme supersedes the initial Scheme file when a root has been applied.
	sts, err := openStores(fl, sch)
	if err != nil {
		return err
	}
	defer sts.closeFn()
	store, store2, repo, rtStore, secrets, ctxIndex :=
		sts.store, sts.store2, sts.repo, sts.rtStore, sts.secrets, sts.ctxIndex
	if repo != nil {
		scope, name := sch.RootObjectKey()
		committed, err := repo.Get(ctx, "Scheme", scope, name)
		if err == nil {
			next, err := scheme.Load(committed.Content)
			if err != nil {
				return fmt.Errorf("加载仓库中的根 Scheme: %w", err)
			}
			sch.Replace(next)
		} else if !errors.Is(err, repository.ErrNotFound) && !errors.Is(err, repository.ErrNotRegistered) {
			return fmt.Errorf("读取仓库中的根 Scheme: %w", err)
		}
	}

	if ctxIndex != nil {
		if err := ctxIndex.Build(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "cored: context index build: %v\n", err)
		}
	}

	// #270 B2：调度/巡逻与会话活性参数 scheme 声明覆盖（runtime.scheduler / runtime.sessionWatch
	// 声明在册的叶子逐字段覆盖 flag 值——取值优先级单点 sch.SchedulerOver/SessionWatchOver，
	// 此处即覆盖后唯一装配基线；全部消费点为装配期读一次，改声明需重启；flag 形态兼容窗口
	// 内继续生效——scheme 未声明叶子原值透传零翻转）。
	b2Sched := sch.SchedulerOver(scheme.SchedulerConfig{
		ReconcileInterval: *reconcileInterval,
		AdvanceInterval:   *advanceInterval,
		AutoAudit: scheme.AutoAuditConfig{
			Interval: *fl.AutoAuditInterval, Max: *fl.AutoAuditMax, MinCount: *fl.AutoAuditMinCount,
			Dedup: *fl.AutoAuditDedup, Repo: *fl.AutoAuditRepo, Owner: *fl.AutoAuditOwner,
			Publish: *fl.AutoAuditPublish, DryRun: *fl.AutoAuditDryRun, State: *fl.AutoAuditState,
		},
	})
	*reconcileInterval, *advanceInterval = b2Sched.ReconcileInterval, b2Sched.AdvanceInterval
	*fl.AutoAuditInterval, *fl.AutoAuditMax, *fl.AutoAuditMinCount = b2Sched.AutoAudit.Interval, b2Sched.AutoAudit.Max, b2Sched.AutoAudit.MinCount
	*fl.AutoAuditDedup, *fl.AutoAuditRepo, *fl.AutoAuditOwner = b2Sched.AutoAudit.Dedup, b2Sched.AutoAudit.Repo, b2Sched.AutoAudit.Owner
	*fl.AutoAuditPublish, *fl.AutoAuditDryRun, *fl.AutoAuditState = b2Sched.AutoAudit.Publish, b2Sched.AutoAudit.DryRun, b2Sched.AutoAudit.State
	b2Watch := sch.SessionWatchOver(scheme.SessionWatchConfig{
		Interval: *sessionWatchInterval, Heartbeat: *heartbeatInterval,
		StallThreshold: *stallThreshold, HealRetryLimit: *healRetryLimit, HealWord: *selfHealWord,
	})
	*sessionWatchInterval, *heartbeatInterval = b2Watch.Interval, b2Watch.Heartbeat
	*stallThreshold, *healRetryLimit, *selfHealWord = b2Watch.StallThreshold, b2Watch.HealRetryLimit, b2Watch.HealWord

	// #270 B3：通知面 scheme 声明覆盖（runtime.notify——dedupWindow/minLevel 覆盖 flag 值；
	// pushEvents/wake.{cooldown,types} env 兜底在 NotifyOver 内收拢，声明在册=env 不覆盖）。
	b3Notify := sch.NotifyOver(scheme.NotifyConfig{DedupWindow: *notifyDedupWindow, MinLevel: *notifyMinLevel})
	*notifyDedupWindow, *notifyMinLevel = b3Notify.DedupWindow, b3Notify.MinLevel
	notifyPushEvents = b3Notify.PushEvents
	// #270 B5：面/能力开关与采样 scheme 声明覆盖（metrics/ghIssueWatch/outbound 段）。
	b5Faces := sch.FacesOver(scheme.FacesConfig{
		MetricsSource: *metricsSource, MetricsWindow: *metricsWindow, WatchSource: *watchSource,
		IssueScanPerPage: *fl.IssueScanPerPage, OutboundTimeout: *outboundTimeout,
	})
	*metricsSource, *metricsWindow, *watchSource, *outboundTimeout =
		b5Faces.MetricsSource, b5Faces.MetricsWindow, b5Faces.WatchSource, b5Faces.OutboundTimeout
	connectOpsRun, nodeExecuteRun = b5Faces.ConnectOpsRun, b5Faces.NodeExecuteRun

	// #270 B4：审批/内判 scheme 声明覆盖（runtime.approval——approval.timeout 全局缺省 TTL /
	// proposalAutoApprove 分流清单；innerJudge 两叶经 approvaldiff.SetScheme 注入声明面，
	// Generator/Runner 每次判决现读=热刷新；env 形态 2026-12-17 用户令起作废）。
	b4Approval := sch.ApprovalOver(scheme.ApprovalConfig{Timeout: *approvalTimeout, ProposalAutoApprove: *proposalAutoApprove})
	*approvalTimeout, *proposalAutoApprove = b4Approval.Timeout, b4Approval.ProposalAutoApprove
	approvaldiff.SetScheme(sch)

	// 诊断开关走声明面（runGovernance.debug——2026-12-17 用户令「没有 env 不读 env」：
	// CORE_SYSTEM_FANOUT_JOIN_DEBUG / CORE_SYSTEM_RUN_SWEEP_DEBUG env 形态作废）。
	workflow.SetDebugFlags(sch.RunGovernance().DebugFanoutJoin, sch.RunGovernance().DebugSweep)

	// pageAudit chrome 并发闸走声明面（runtime.pageAudit.maxChrome——env 形态作废）。
	pageaudit.ApplyScheme(sch)

	if sts.managed != nil {
		stopManaged := sts.managed.Start(ctx, repo, 2*time.Second, func(err error) {
			fmt.Fprintf(os.Stderr, "cored: 运行对象对账失败: %v\n", err)
		})
		defer stopManaged()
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

	// 2026-11-28 用户裁决「git提交这个不是功能。删掉功能。做成workflow的一个节点」：常驻
	// docs 导出器（maybeStartDocsExporter/旧三 env 键）已删——导出=connectops-docs 连接器的
	// git-push/release-publish op（workflow 节点执行时拍一发一；过滤=scheme docTypes 声明）。

	// 事件总线 + 写路径引擎（--allow-apply 才暴露；缺省只读）。
	// LoopRequested 自循环点火同源 1min 窗口（issue #49——dedup 已有但 cli-loop:<unixnano>
	// 每次唯一绕过窗口，风暴烧配额无产出；同源键 + 类型窗口覆盖让窗口真正生效）。
	bus := eventbus.NewBus(&eventbus.Options{
		Ops:              store,
		TypeDedupWindows: map[string]time.Duration{workflow.LoopType: time.Minute},
	})
	// #88 语义去重总线（Escalate 风暴）：runGovernance.ingest.semanticDedup 显式开启才给
	// publisher 注入（缺省 nil=零翻转，老调用方行为不变；#270 B1 迁移——env 形态
	// CORE_SYSTEM_SEMANTIC_DEDUP 兼容窗口兜底）。开启后 POST /v1/events 与引擎内所有
	// Escalate 事件走稳定键 dedup，同因窗口内合并不刷屏；窗口取 --notify-dedup-window
	//（缺省走 SemanticBus 默认）。装配期读一次（总线构造），非热刷新。
	var semanticBus *eventbus.SemanticBus
	if sch.RunGovernance().IngestSemanticDedup {
		semanticBus = eventbus.NewSemanticBus(bus, *notifyDedupWindow)
		fmt.Fprintf(os.Stderr, "cored: Escalate 语义 dedup=on（#88 稳定键同因合并，窗口 %s）\n", *notifyDedupWindow)
	}
	if ctxIndex != nil {
		if *fl.DocsBackend == "sqlite" || *fl.DocsBackend == "mariadb" {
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
	dlOpts := &workflow.DeliveryOptions{Store: rtStore} // 送达投影写穿透+恢复（G-01）
	if repo != nil {
		// 通道投影真值（issue #286 ①）：通配 notification/* 落到具体用户 → 通道投影
		// approvalChannel（im/feishu）真值，im 路由与飞书 open_id 解析据此入库可查；
		// 未绑定保留 "*" 诚实形态。
		dlOpts.AssigneeChannel = approvalChannel
	}
	if *outboundExec != "" {
		argv, err := outbound.ParseCommand(*outboundExec)
		if err != nil {
			return fmt.Errorf("--outbound-exec 解析失败: %w", err)
		}
		bridge, err := outbound.NewCommand(argv)
		if err != nil {
			return fmt.Errorf("--outbound-exec 构建失败: %w", err)
		}
		if secrets != nil {
			// 部署装配锚经子进程 env 注入（凭据值本身永不跨进程边界——实现侧经引用式
			// 取值自行解析 secret:<name>，依赖方向声明不变，provider.md 规则 6）。
			bridge.ExtraEnv = []string{"CORE_SYSTEM_SECRETS_DB=" + secrets.Path()}
		}
		dlOpts.Outbound = execOutbound{cmd: bridge}
		dlOpts.OutboundTimeout = *outboundTimeout
		fmt.Fprintf(os.Stderr, "cored: 真实出站已注入（exec 桥 argv=%d 令牌 超时=%s；送达受理后异步出站 status=accepted→sent/failed）\n",
			len(argv), *outboundTimeout)
	}
	// 对象 spec 解析接线（v0.27 表投影首段+v0.28 相位投影与迁移判定接线，workflows 规则
	// 16）：文档库挂载即注入对象 spec 解析面（object 源 run 相位序列/声明表按文档库 spec
	// 投影，零缓存=apply 入库即生效；相位投影即点亮既有表驱动判定——判定器零改动）。未挂
	// 文档库=能力缺席，既有行为面不变。
	// 草稿缓存（apply.md §1 编辑与发布分离）：进程内存为底，读面恒开，写操作随写面开关。
	// --ops-db 给定=持久化部署：写入/弃稿写穿 ops DB draft 表 + 启动恢复（ops-log.md §2）；
	// 缺省纯内存语义不变（重启即清，草稿可重放）。
	var draftOpts *draft.Options
	if *fl.OpsDB != "" {
		draftOpts = &draft.Options{Persistence: draftOpsStore{store}}
	}
	drafts := draft.NewStore(draftOpts)
	// 审批判决文档生成面（2026-11-28 用户裁定 ops_core_inner_agent——「审批裁定的时候走一个小内置 agent[调用 llm 即可]整理下 DocumentDiff。生成 Diff 文档。告诉我改了什么」）：
	// 文档库在册即挂接（读稿+现值→Provider low 档调 LLM 整理→DocumentDiff 入库，workflow-engine writer；同名幂等防重复）；
	// 秘密库缺席=secret: 引用解析缺口可见（判决降级为缺席注记不编造）。声明面=scheme docTypes DocumentDiff+
	// Workflow.spec.approval.diffSummary（diffAgent=ops_core_inner_agent 形态）。
	var secStore connectors.SecretStore
	if secrets != nil {
		secStore = secrets // 真 nil 接口——typed-nil 指针会让 ResolveSecret 误入 store.Secret panic
	}
	// #329 GH 凭据面统一解析：scheme runtime.ghIssueWatch.secretRef（缺席时回查 Provider/global/gh）
	// → provider/secrets-db 解析 → 内存持有；声明缺席=env 降级兼容期（显式注记）。一处构建，
	// connectops-gh（全 op 含读/评/关+mode=cli 无 gh CLI REST 直连+owner/repo 推导）/ghwatch/
	// ghIssueText/approvaldiff 全消费点共享同一 Resolver（零散落 os.Getenv("GH_TOKEN")）。
	ghSecretRef := ghcred.SecretRefFromRuntime(sch.Spec.Runtime)
	if ghSecretRef == "" && repo != nil {
		if provObj, perr := repo.Get(ctx, "Provider", "global", "gh"); perr == nil && provObj != nil {
			ghSecretRef = ghcred.SecretRefFromProviderYAML(provObj.Content)
		}
	}
	ghResolver := ghcred.Resolver{SecretRef: ghSecretRef, Secrets: secStore}
	SetGHTokenResolver(ghResolver)
	if baseGH, ok := connectors.LookupOpsConnector("connectops-gh"); ok {
		ghDefaultOwner, ghDefaultRepo := ghcred.DefaultRepoFromRuntime(sch.Spec.Runtime)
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
	diffGen := &approvaldiff.Generator{Repo: nil, Drafts: drafts, Secrets: secStore, GhSecretRef: ghSecretRef, Timeout: 240 * time.Second, Events: bus, Logf: func(f string, a ...any) { // #198 判决 LLM 大 prompt（120 traces）+ reasoning 模型 >30s 缺省超时——batch-judge 无回复反复 inner-retry 的根因；Events=issue #231 inner judge 超时 Escalate 可见面
		fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
	}}
	diffAgentState := "off（未挂文档库——人审挂起不生成判决文档）"
	if repo != nil {
		diffAgentState = "on（ops_core_inner_agent：人审挂起即读稿+现值调 LLM 生成 DocumentDiff）"
	}
	runOpts := &workflow.RunOptions{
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
	runOpts.RingSize = 512
	runOpts.ApprovalSuspendTimeout = *approvalTimeout // issue #26：审批挂起 TTL 回收闸（<=0=引擎缺省）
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
		runOpts.OnApprovalVerdict = approvalVerdictHook(bus, sch, store, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
	}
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
	var runtimeDocPermission atomic.Pointer[permission.System]
	var workDocSource atomic.Pointer[apiserver.DesignDocs]
	bundled := apiserver.WithBundledDesignDocs(nil)
	workDocSource.Store(&bundled)
	var workflowDesignSource atomic.Pointer[workflowDesignReader]
	unconfiguredWorkflowDesign := workflowDesignReader(func(run workflow.RunRecord) (string, error) {
		return workflowDesignInput(sch, nil, run)
	})
	workflowDesignSource.Store(&unconfiguredWorkflowDesign)
	innerRunner := &approvaldiff.Runner{G: diffGen, Memo: runMemo, WaveConcurrency: sch.GhIssueWatchWaveConcurrency()} // #461 波内并发（缺省 1=串行）
	innerRunner.WorkflowDesign = func(run workflow.RunRecord) (string, error) {
		return (*workflowDesignSource.Load())(run)
	}
	innerRunner.AgentDocumentAccess = func(ctx context.Context, agent *repository.Object) context.Context {
		return agentDocumentContext(ctx, agent, sch, runtimeDocPermission.Load())
	}
	// #349 跨仓口径收口：--code-repo name=path 声明映射先装进 approvaldiff 单点，
	// handled 落地校验与外部修复 commit 实证共用同一「仓→检出目录」解析——core_system
	// 这类仓名与本地目录不同名的检出不因裸名拼路径被误判「不可查」。
	codeRepoDirs := map[string]string{}
	for _, spec := range fl.CodeRepos {
		if eq := strings.Index(spec, "="); eq > 0 {
			codeRepoDirs[spec[:eq]] = spec[eq+1:]
		}
	}
	approvaldiff.SetRepoDirResolver(codeRepoDirResolver(codeRepoDirs))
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
	innerRunner.ApprovalLookup = bindApprovalLookupFor(store)
	// #380：同内容提案已 apply 登记表读面（源头减产半边——同指纹提案已入库即不再派链产稿；
	// store/repo 缺席=nil 零翻转，诚实缺口）。
	innerRunner.ProposalAppliedLookup = proposalLedgerLookup380(repo, store)
	// issue #32：join 收敛→merge-results 派发前把子流程终态快照落到父 run 投影（零即时查询）；
	// 装饰器后置注入 Runs（构造序解环，同其它桥的写法）。
	joinAgent := &approvaldiff.JoinSnapshotAgent{Inner: innerRunner}
	runOpts.InnerAgent = joinAgent
	innerAgentState := "off（未挂文档库——inner 节点零翻转）"
	if repo != nil {
		innerAgentState = "on（ops_core_inner_agent：executor=inner 节点引擎内直调 LLM）"
	}
	runOpts.Store = rtStore                      // 运行态投影写穿透+启动恢复（G-01——六类投影第一段：run/触发/送达/唤醒）
	runOpts.Brakes.Enabled = *brakesFlag         // 刹车闸挂接态（缺省关断=零刹车既有行为面零翻转）
	runOpts.CircuitBreaker.Enabled = *brakesFlag // 熔断闸挂接态（T-ENG-01 §9f——与刹车闸同一装配开关：闸族一致挂接/关断）
	// 派发别名消解面（issue #54）：对账锚 owner-workflow 解析到 core-workflow 后，按 scheme
	// runtime.workflows.aliases 映射到标准名（core-system-developer-loop）——DocApplied 的
	// entry:DocApplied 入口边与 enabled 判定锚落到 developer-loop 本体。闭包现读 scheme：
	// Scheme.Replace（apply Scheme 对象）热替换即生效，零缓存无失效窗口；缺席=旧形态零翻转。
	runOpts.RouteAlias = func(name string) (string, bool) {
		target, ok := sch.WorkflowAliases()[name]
		return target, ok
	}
	// service 节点 session 启动面（2026-11-27 用户裁决「builtin 的 service 的 agent 可以用
	// session 来解决。突破下限制」——workflow.md §1.3）：CORE_SYSTEM_SERVICE_SPAWN_ADDR 配置
	// 即挂接桥（run 落 unit=service 节点挂起+为 service 的 agent 开执行 session；完成信号
	// ServiceSessionCompleted 续行）；缺席=零翻转口径（service 节点照旧纯查表推进不挂起）。
	// 启动投影落点恒构建（ServiceSpawnLog 写穿透+恢复——桥缺席时面在账零行为翻转）。
	spawnLog := workflow.NewServiceSpawnLog(&workflow.ServiceSpawnOptions{Store: rtStore})
	var svcBridge *serviceSpawnBridge
	asm := newAgentCtxAssembler(ctxIndex, repo, sch)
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
	if skillStore != nil {
		asm.skills = func() []skill.Entry {
			rows, err := skillStore.List()
			if err != nil {
				return nil
			}
			return rows
		}
	}
	innerRunner.ContextPack = asm.Pack
	svcSpawnState := "off（零翻转——service 节点照旧纯查表推进；CORE_SYSTEM_SERVICE_SPAWN_ADDR 缺席）"
	// 2026-12-10 用户裁定：spawn 桥地址走 scheme 直配（runtime.serviceSpawn.addr/addrFile），
	// env 退居末位兜底（新部署零 env）——scheme/spawnaddr.go 解析序单点。
	if addr := sch.SpawnAddr("service"); addr != "" {
		svcBridge = newServiceSpawnBridge(spawnLog, addr, serviceAgentLookup(repo), repo, runMemo, func(f string, a ...any) {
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
		svcBridge.SetEscalator(serviceSpawnEscalator(bus, sch, func(f string, a ...any) {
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
	cliSpawnLog := workflow.NewAgentCLISpawnLog(&workflow.AgentCLISpawnOptions{Store: rtStore})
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
			dlOpts.Outbound = connectorOutbound{Conn: c, Repo: repo}
			if *outboundTimeout > 0 {
				dlOpts.OutboundTimeout = *outboundTimeout
			}
			fmt.Fprintf(os.Stderr, "cored: 通知出站=ConnectorOps/%s（Provider feishu 进程内 http 通道；按 User 飞书绑定发到本人——未绑定显式 failed，不回落默认收件人）\n", feishuconn.TypeName)
		}
		if connectOpsRun == "on" { // #270 B5：runtime.connectops.run（env 兼容窗口兜底在 FacesOver 内）
			opsBridge = &opsRunBridge{bus: bus, memo: runMemo, logf: func(f string, a ...any) {
				fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
			}}
			if secrets != nil {
				opsBridge.secrets = secrets
			}
			// #341 参数缺口：repo-push 的 dir 解析源=--code-repo name=path 本地检出映射
			//（映射缺席=连接器显式缺口形态保留，不猜测检出位置）。#349 与跨仓 verify
			// 共用上面解析出的同一份映射，零双份解析漂移。
			opsBridge.codeRepos = codeRepoDirs
			if len(opsBridge.codeRepos) > 0 {
				names := make([]string, 0, len(opsBridge.codeRepos))
				for n := range opsBridge.codeRepos {
					names = append(names, n)
				}
				sort.Strings(names)
				fmt.Fprintf(os.Stderr, "cored: repo-push dir 解析面=on（--code-repo %s——按 repo 名映射本地检出，缺失走显式缺口形态）\n", strings.Join(names, ","))
			}
			opsBridge.managed = sts.managed
			// 能力→Provider→Skill 缓存（provider.md 规则 8）：op 成功即把「这个能力在这里
			// 怎么用成」沉淀为该 Provider 名下的缓存技能（幂等命名，按 connector→Provider 解析）。
			opsBridge.skills = skillStore
			opsBridge.providerOfConnector = providerResolver(repo)
			runOpts.ConnectOpsRunner = opsBridge
			runOpts.ResumeInterruptedInspect = monitorRestartAllowed
			opsSpawnState = "on（run 落 connectops 节点挂起+三通道 Invoke；ConnectorScheme 契约对账；回执续行 connectops-resume/error）"
		}
	}
	if opsBridge != nil {
		if cliBridge == nil {
			cliBridge = newAgentCLIBridge(cliSpawnLog, nil, "", nil)
			cliSpawnState = "on（ConnectorOps CLI）"
		}
		runOpts.ConnectorAgentSpawns = cliBridge
		cliBridge.local = &connectorAgentRuntime{
			repo: repo, ops: opsBridge, events: &eventpub.Publisher{Sch: sch, Bus: bus}, context: asm, workflowDesign: &workflowDesignSource, workDocs: &workDocSource, access: innerRunner.AgentDocumentAccess,
		}
	}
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
	if repo != nil && nodeExecuteRun == "on" { // #270 B5：runtime.nodeExecute.run
		archive := sch.RuntimeString("nodeExecute", "archive") // scheme 直配；缺席=缺省常量（单通路无兜底）
		if archive == "" {
			archive = "storages/node-executes"
		}
		neRunner := nodeexecute.NewRunner(archive)
		auditState = &nodeExecuteAuditState{rtStore: rtStore}
		// 内置动作装配：page-audit 的报告入库面=文档库（repo），VLM 判定面=Provider 多模态 chat
		// （diffGen 复用同一 Provider 解析/密钥/重试通路，taskModelMapping["page-audit"] 选模型），
		// 引擎状态注入面=auditState（#327 盲区 3——runs 后注入解环）。
		registerBuiltinNodeExecutes(neRunner, builtinDeps{
			Sch:              sch,
			Repo:             repo,
			Judge:            visionJudge{g: diffGen},
			State:            auditState,
			Logf:             func(f string, a ...any) { fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...) },
			Chrome:           sch.RuntimeString("chrome", "bin"), // scheme 直配；缺席=off（探测面自报缺口，无兜底）
			Secrets:          secStore,
			WorkflowDecision: systemOne,
		})
		// #446 系统运维域工具集声明化注册（selfupgrade/hostmetrics/timersched/patrol 的
		// 只读探活/读数面收拢为一张 builtin 表——既有派发/触发面零翻转，见 nodeexecute_ops_tools.go）。
		registerOpsNodeExecuteTools(neRunner, opsToolDeps{Logf: func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		}})
		neBridge = &nodeExecuteBridge{repo: repo, memo: runMemo, runner: neRunner, sch: sch, documentSecrets: documentSecrets, logf: func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		}}
		if store != nil {
			neBridge.events = store
		}
		if secrets != nil {
			neBridge.secrets = secrets
		}
		registerMonitors(neBridge, &eventpub.Publisher{Sch: sch, Bus: bus})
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
		fanBridge = &fanoutBridge{repo: repo, memo: runMemo, logf: func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		}}
		runOpts.FanoutLauncher = fanBridge
		fanoutSpawnState = "on（run 落 fanout 节点读计划派发子 run；零项 FanoutZero 放行）"
	}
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
		runOpts.OnDeliveryPushed = deliveryPushedHook(bus, sch, &opsBridge, func(f string, a ...any) {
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
			// The legacy task engine remains available to ordinary chat/task entry points.
			if name == "default-task" {
				return true, true
			}
			return false, true
		})
	}
	var prerequisites *nodePrerequisites
	if repo != nil {
		prerequisites = &nodePrerequisites{repo: repo, events: &eventpub.Publisher{Sch: sch, Bus: bus}}
		if secrets != nil {
			prerequisites.secrets = secrets
		}
		if cliBridge != nil {
			prerequisites.agent = cliBridge.local
		}
		runOpts.NodePrerequisites = prerequisites
	}
	runs := workflow.NewRunLog(runOpts)
	if prerequisites != nil {
		prerequisites.runs = runs
	}
	if svcBridge != nil {
		svcBridge.runs = runs // 完成信号续行面注入（构造序：runOpts 需桥、桥需 runs——后注入解环）
	}
	// R17 chat 直触发桥晚绑定（chatSvc 装配段挂接同一变量；声明须早于 runOpts 构建段——
	// runOpts.PoolAgent 与本桥同段装配）。
	chatWfBridge := &chatWorkflowBridge{runs: runs, repo: repo}
	if planBridge != nil {
		planBridge.runs = runs // plan 完成信号续行面注入（同上解环）
	}
	if opsBridge != nil {
		opsBridge.runs = runs // connectops 回执续行面注入（同上解环；opsrun.go/ops_bridge.go）
	}
	if neBridge != nil {
		neBridge.runs = runs // nodeExecute 回执续行面注入（同上解环；nodeexecuterun.go）
	}
	if auditState != nil {
		auditState.runs = runs // #327 page-audit 引擎侧状态注入面（同上解环；nodeexecute_bridge.go）
	}
	if fanBridge != nil {
		fanBridge.runs = runs // FanoutZero 零项直通面注入（同上解环；fanout.go/fanout_bridge.go）
	}
	if cliBridge != nil {
		cliBridge.runs = runs // openai CLI 完成信号/登录超时收口面注入（issue #324——同上解环）
	}
	innerRunner.Runs = runs // merge-results 子流程读面（同上解环——runner 构造早于 RunLog；快照缺席降级 State() 即时查询）
	joinAgent.Runs = runs   // issue #32：join 收敛点子流程终态快照落定面（同上解环）
	diffGen.Runs = runs     // #111 波次合并判据（审批闸读 runs 投影：短窗内旧波 ApprovalRejected→Failed 收口）
	// 通知门链接线（v0.35 KI-001 通知段——阶段门+dedup/minLevel 落地）：判定器
	// NotifyPhaseGate（人注意终态族放行 ∧ 其余事件须 involved owner 当前 run 相位终态背书
	// ——Report 序列尾/终点锚；无 run 面=fail-closed 拦）注入送达面；dedup 窗口缺省 10m
	// （notification.md 声明面缺省——同因聚合防轰炸）；minLevel 缺省不过滤。
	// apply 写入（DocApplied 等进度事实）不再触发用户通知——通知只由相位终态事实触发。
	// 用户推送白名单（2026-12-04「默认不推送 event」）：空=不推任何事件。
	// #270 B3：runtime.notify.pushEvents 声明（env 形态 CORE_SYSTEM_NOTIFY_PUSH_EVENTS
	// 兼容窗口兜底——NotifyOver 内收拢，此处只用覆盖后生效值）。
	pushTypes := strings.Split(notifyPushEvents, ",")
	workflow.SetNotifyPushTypes(pushTypes)
	fmt.Fprintf(os.Stderr, "cored: 用户推送白名单=%v（空=默认不推送任何事件；CORE_SYSTEM_NOTIFY_PUSH_EVENTS 显式开启）\n", workflow.NotifyPushTypes())
	dlOpts.PhaseGate = workflow.NotifyPhaseGate(runs)
	dlOpts.DedupWindow = *notifyDedupWindow
	dlOpts.MinLevel = *notifyMinLevel
	if repo != nil {
		dlOpts.ResolveAssignees = notificationAssignees(repo, runtimeDocPermission.Load, runs.RunOf)
	}
	deliveries := workflow.NewDeliveryLog(dlOpts)
	wakes := workflow.NewWakeLog(&workflow.WakeOptions{Store: rtStore}) // 唤醒投影写穿透+恢复（G-01）
	wakeSink := workflow.WakeSink(wakes)
	if addr := sch.SpawnAddr("wake"); addr != "" { // scheme 直配（2026-12-10 env 退役面）
		wakeSink = newWakeNotifier(wakes, runs, wakes, addr, bus, sch)
		fmt.Fprintf(os.Stderr, "cored: wake 桥=on(%s)（白名单事件→宿主 /wake/spawn，显式事件启动自循环）\n", addr)
	} else {
		fmt.Fprintln(os.Stderr, "cored: wake 桥=off（纯投影；scheme runtime.spawnBridges.wakeSpawn/addrFile/env 全缺席——2026-12-10 env 退役面）")
	}
	fmt.Fprintf(os.Stderr, "cored: service 桥=%s（2026-11-27 session 裁决——builtin service 的 agent 用 session 执行；投影面恒在 GET /v1/workflows/service-spawns）\n", svcSpawnState)
	fmt.Fprintf(os.Stderr, "cored: plan session 桥=%s（2026-11-29 workflow.md §9c——apply 后 plan-design 节点重型 dsh session；产出 PlanDoc/ImplDoc 可见）\n", planSpawnState)
	fmt.Fprintf(os.Stderr, "cored: openai CLI agent 桥=%s（issue #324 feat(agent)——provider=openai-cli 的 unit=agent 节点启动 openai CLI 子进程会话：登录态检测/登录 URL 透出（OpenAILoginRequired 事件）/轮询超时闸/凭据 secret 引用；投影面恒在 GET /v1/workflows/agent-cli-spawns）\n", cliSpawnState)
	fmt.Fprintf(os.Stderr, "cored: connectops 执行=%s（2026-11-28 用户裁决「做成workflow的一个节点」——unit=connectops 实际执行：三通道 interface/cli/http + ConnectorScheme 契约对账；调试面 POST /v1/connectops/{name}/{op}）\n", opsSpawnState)
	fmt.Fprintf(os.Stderr, "cored: nodeExecute 执行=%s（node-execute.md v2——unit=nodeExecute 与 connectops 零复用：三型 builtin/generated/script + 产物 sha 归档复用）\n", nodeExecuteState)
	fmt.Fprintf(os.Stderr, "cored: fanout 执行=%s（2026-11-28 批量 fan-out——unit=workflow 真派发：读执行计划每项一子 run+计划项绑定，零项直通；父 run join 等全部子流程终态）\n", fanoutSpawnState)
	defer deliveries.Close() // 先于 stopTriggers 退场（LIFO）——停机期不再有新送达入队
	outboundState := "off（送达止于受理投影）"
	if dlOpts.Outbound != nil {
		outboundState = "on（exec 桥）"
	}
	// run 相位异步推进器（v0.26 相位推进器异步推进首段，workflow.md 规则 15）：装配层定时器
	// 每轮对每当前 run 单步查表推进（stepByTable 复用，判定器不动）——落闸锚挂起、落终点锚
	// 终态、序列尾零动作停；triggered/suspended/failed 零动作防御。interval=0 关断（缺省不改
	// 既有行为面——受理首步同步推进 v0.23 口径恒在；与巡检保险机制同款装配范式）。
	// v0.29 提前构建：事件驱动推进面的挂接（BindEventAdvance）须先于订阅主干 AttachDispatch
	// （同 Bind* 口径——事件开始流入后无接线窗口）；定时轮 goroutine 仍在下方启动。
	advancer := workflow.NewAdvancer(runs, *advanceInterval)
	// Verify 硬 gate 接线（G-09/G-12——R-TYPE-3）：--verify-target 声明被审目录即恒挂接
	// （connectops-code-audit 真实审核；findings 非空/unbound=卡 Verify+Escalate；缺席=
	// gate 缺席缺口可见）。判定在推进轮锁外执行（checker 时长不阻塞订阅主干）。
	// 优先级：CLI/env（--verify-target）> scheme runtime.verify.target > 空（gate 关）。
	verifyTargetResolved := strings.TrimSpace(*verifyTarget)
	if verifyTargetResolved == "" && sch != nil {
		verifyTargetResolved = sch.VerifyTarget()
	}
	if vg := newVerifyGate(verifyGateConfig{sch: sch, target: verifyTargetResolved,
		schemeDir: filepath.Dir(sch.Source)}); vg != nil {
		// VerifyGate 装配后挂接（RunLog 已构建——setter 是权威挂接点，旧 runOpts 赋值不生效）。
		runs.SetVerifyGate(vg, verifyEscalatePublisher(bus, sch, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		}))
		apiserver.SetVerifyGateState(true, verifyTargetResolved)
		// #323 验收分支接线：外部修复声明 commit 的实证面=面向该 commit 检出态跑既有
		// verify gate。
		if innerRunner != nil {
			innerRunner.VerifyCommit = extFixVerifyCommit(vg)
		}
		fmt.Fprintf(os.Stderr, "cored: Verify 硬 gate=on（--verify-target %s；connectops-code-audit audit op 真实审核—— "+
			"error findings/unbound=卡 Verify 不放行+Escalate source=core；R-TYPE-3 ruleChecks 三行接线；#323 验收分支同源挂接）\n", *verifyTarget)
	} else {
		apiserver.SetVerifyGateState(false, "")
		fmt.Fprintf(os.Stderr, "cored: Verify 硬 gate=off（--verify-target 缺席——缺口可见不静默；R-TYPE-3 接线面待部署声明）\n")
	}
	triggers := workflow.NewTriggerHub(&workflow.TriggerOptions{Store: rtStore,
		OnSignalMissed: signalMissHook(bus, sch, func(f string, a ...any) { // issue #295：dispatch 全未命中 dead-letter 回执（缺口可见不静默）
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})}) // 触发留痕写穿透+恢复（G-01）
	triggers.BindRuns(runs)
	if neBridge != nil {
		neBridge.triggers.Store(triggers)
	}
	triggers.BindDeliveries(deliveries)
	triggers.BindAgents(wakeSink)
	if svcBridge != nil {
		triggers.BindServiceSignals(svcBridge) // service 完成信号面（SessionCompleted→翻终态+续行）
	}
	if planBridge != nil {
		triggers.BindPlanSignals(planBridge) // plan session 完成信号面（PlanSessionCompleted→续行+产物可见）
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
	// Task watchdog 规则14c 启动遍历之自动审批清理挂起（2026-11-28 用户裁定「builtin workflow 的
	// llm agent 全自己审批」/ workservice #4）：装配完成后扫一遍存量 agent 模式闸锚挂起 run
	// 逐条派发实际判决（重启孤儿/历史积压清理挂起；human 模式挂起不碰——人工闸语义不变）。
	if runOpts.ApprovalJudge != nil {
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
	triggers.WireExecutor(workflow.ExecWorkflow, workflow.ExecNotification, workflow.ExecAgent) // 机械判别器：resolve execution.wired false→true（三执行面）
	// 事件驱动推进源挂接（v0.29 事件轮——巡检轮与推进轮合一，workflow.md 规则 15 v0.29 段）：
	// **只在推进总闸开启时挂接**（推进总闸旗标 interval>0）——总闸关断=事件轮缺席，事件驱动源
	// 不旁路总闸（推进=一个行为面一个总闸，关断语义单一可预期；巡检-only 部署行为面零翻转）。
	// 事件轮面=引擎内部源事件（source=core）落 run 的同轮全量单步推进（与定时轮同一查表落点）。
	if advancer.Enabled() {
		triggers.BindEventAdvance(runs)
	}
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
		if objs, err := repo.List(context.Background(), "Workflow", ""); err == nil {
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
	defer stopTriggers()
	runs.RecoverNodeExecutions()
	runs.RecoverNodePrerequisites()
	// issue #295：workflow 对象 apply 入库后 dispatch 表热刷新——隐式子订阅行随对象进表
	//（DocApplied kind=Workflow 前缀过滤驱动；启动轮初值之上免重启续接，失败保旧表自愈）。
	dispatchCtx, cancelDispatchRefresh := context.WithCancel(context.Background())
	defer cancelDispatchRefresh()
	startDispatchHotRefresh(dispatchCtx, bus, triggers, sch, workflowDocsFromRepo(repo),
		func(f string, a ...any) { fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...) })
	// #228 启动自检：connectops=off 且 workflow 声明里有交付类节点 → Escalate 可见事件
	// （可见性靠事件，不靠人读日志；落点 fail-closed 由引擎侧保证）。发布时机=dispatch
	// 订阅挂接之后，保证事件走全量派发/唤醒链路而不仅入归档。
	if opsBridge == nil {
		connectOpsStartupCheck(repo, bus, sch, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
	}
	// 定时巡检源（v0.22 引擎内部源第二段，event.md 规则 10）：装配层定时器到点自产
	// ReconcileTick 进总线（与注入/引擎内部事件同一条主干零旁路——窗口去重/订阅派发/
	// event_log 归档），route=workflows/core-workflow 推进为一次全量对账 run 投影。
	// 注册表闸门前置：未注册即不启动；interval=0 关断零事件（缺省行为面不变）。
	// GitHub Issue 事件源内置化（2026-11-30 用户裁决：gh 改成 cored 内置 scheme 读取配置，
	// cored 自动启动 event，经 connectops-gh issue-list 获取数据，workflow 内部遍历事件；
	// service systemctl 管理的外部 gh-watch 不再需要）：scheme runtime.ghIssueWatch 声明
	// （interval/repos/label/state/seenPath）在案才启动——任一判据缺席不启动且 stderr 锚可见；
	// 事件进总线同一条主干零旁路（source=connector、dedupKey=gh-issue:<repo>:<num> 与外部桥
	// 同形态）；seen 幂等账缺省 $HOME/.dsh/gh-watch-seen.json（与外部桥同文件可迁移）。
	ghWatchState := "off（scheme runtime.ghIssueWatch 缺席）"
	if cfg, list, ok := ghwatch.Enabled(sch.Spec.Runtime, sch, connectors.LookupOpsConnector); ok {
		seenPath := cfg.SeenPath
		if strings.HasPrefix(seenPath, "~/") {
			if hd, herr := os.UserHomeDir(); herr == nil && hd != "" {
				seenPath = filepath.Join(hd, strings.TrimPrefix(seenPath, "~/"))
			}
		}
		if seenPath == "" {
			if hd, herr := os.UserHomeDir(); herr == nil && hd != "" {
				seenPath = filepath.Join(hd, ".dsh", "gh-watch-seen.json")
			}
		}
		if seenPath == "" {
			ghWatchState = "off(seen-path-missing)"
		} else if w, werr := ghwatch.New(bus, sch, list, cfg, seenPath); werr != nil {
			ghWatchState = "state-error(" + werr.Error() + ")"
		} else {
			w.SetCredential(ghResolver) // #329 secretRef → secrets-db 凭据面注入
			ghWatchState = "on(" + w.Interval().String() + " repos=" + strings.Join(cfg.Repos, ",") +
				" label=" + cfg.Label + " seen=" + seenPath + " pollTimeout=" + w.PollBudget().String() + ")"
			ghCtx, cancelGhWatch := context.WithCancel(context.Background())
			defer cancelGhWatch()
			go w.Run(ghCtx, func(f string, a ...any) {
				fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
			})
		}
	}
	// Workflow timer 调度源（issue #171）：spec.triggers.timer enabled+interval 声明 →
	// 到点定向启动 timer 来源 run（直投 RunSink——不经 dispatch 表，#173 表序 shadowing
	// 零依赖；关断纪律与 patrol/ghwatch 同范式：无声明/无挂接=off，stderr 锚可见不静默）。
	timerState := "off（repo/runs 未挂接）"
	if repo != nil && runs != nil {
		tsched := timersched.New(repo, runs, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		// issue #264：last/next 入库续接（重启不丢节律）+ 每轮到点落触发留痕（受理/
		// 跳过原因可区分）+ 逾期 Escalate。状态/留痕挂在既有运行态存储上，零新文件。
		tsched.SetStateStore(rtStore)
		tsched.SetTriggerSink(triggers)
		tsched.SetEscalator(bus)
		tsched.SetRunStore(rtStore) // #263 定时轮×在途批互斥（同 workflow 非终态 run / 在途批父在场=本轮让路，info 事件可见跳过）
		// #413 第 7 项：冲刺模式轮间隔（scheme runGovernance.sprint——sprint:true 时
		// gh-issue-trigger 轮间隔 30m→5m；结束翻回 enabled=false 恢复既有声明节律）。
		tsched.SetSprintLookup(func() (time.Duration, bool) {
			g := sch.RunGovernance()
			return g.SprintTickInterval, g.SprintEnabled
		})
		n := tsched.Scan()
		tsched.LogNext()
		// #446：timersched 探活读面注入运维域 nodeExecute 工具集（probe 只读——entries 为
		// 启动扫描快照，state 沿用装配状态词；不触发扫描不启动）。
		setOpsTimersProbe(func() (int, string) { return n, timerState })
		// 扫描失败/启动瞬间零声明也照常启动循环：下一轮重扫可恢复，不能因为首扫返回 0
		// 就把 timer 入口永久判 off（issue #264 的静默停摆正是这个形状）。
		timerCtx, cancelTimer := context.WithCancel(context.Background())
		defer cancelTimer()
		go tsched.Run(timerCtx)
		timerState = fmt.Sprintf("on(entries=%d tick=30s)", n)
	}
	fmt.Fprintf(os.Stderr, "cored: workflow timer 调度源=%s（spec.triggers.timer enabled+interval 声明到点启动 timer run——timer 声明不再是纯装饰；cron 形态声明接受按 interval 生效；每轮落 trigger 留痕+逾期 Escalate）\n", timerState)
	fmt.Fprintf(os.Stderr, "cored: gh issue 事件源=%s（scheme runtime.ghIssueWatch；内置轮询 connectops-gh issue-list 自产 GhIssueEvent——外部 gh-watch 服务不再需要）\n", ghWatchState)
	// R-DOC-11 运行态文档 bounded 清理钩（T-ENG-02 #1）：启动轮 + 每 6h——DocumentDiff
	// 无界增长（1.6 万条撑爆库实证事故）的最小可用治理面；A 类账本不删。
	docCleanupState := "off（repo 未挂接）"
	if repo != nil {
		docCleanupState = startDocCleanup(repo, sch)
	}
	fmt.Fprintf(os.Stderr, "cored: 文档清理=%s\n", docCleanupState)
	patrolState := "off"
	patrolTicker := patrol.New(bus, sch, *reconcileInterval)
	// #446：patrol 探活读面注入运维域 nodeExecute 工具集（闭包现读——enabled/interval 惰性取值）。
	setOpsPatrolProbe(func() (bool, time.Duration) { return patrolTicker.Enabled(), patrolTicker.Interval() })
	if patrolTicker.Enabled() {
		patrolState = "on(" + patrolTicker.Interval().String() + ")"
		patrolCtx, cancelPatrol := context.WithCancel(context.Background())
		defer cancelPatrol()
		go patrolTicker.Run(patrolCtx)
	} else if *reconcileInterval > 0 {
		patrolState = "unregistered" // interval>0 但类型未注册：闸门前置不启动（缺口可见）
	}
	fmt.Fprintf(os.Stderr, "cored: 触发骨架已按 dispatch 表接线（行数=%d 订阅集合=%v owner解析=v0.13 决策面=/v1/triggers/resolve 执行投影=v0.14 workflow触发面=已接线 对账run投影=/v1/workflows/runs builtin注册表=6项（相位词汇映射已落设计 v0.19）notification送达面=已接线 送达投影=/v1/notifications/deliveries agent唤醒面=已接线 唤醒投影=/v1/agents/wakes 真实出站=%s 派发执行余量=相位推进器（声明面已完备） 事件发布面=v0.20（注入与引擎内部事件同管线零旁路——event.md 规则 8） ApprovalNeeded 自产=v0.21（人审档拒绝路径引擎内部源——event.md 规则 9） 定时巡检源=v0.22（ReconcileTick 自产——event.md 规则 10））\n",
		len(sch.Spec.Dispatch), triggers.State().Types, outboundState)
	fmt.Fprintf(os.Stderr, "cored: 定时巡检源=%s（--reconcile-interval；on=到点自产 ReconcileTick source=core 轮点即原因 route=workflows/core-workflow；unregistered=Scheme 未注册该类型——注册表闸门前置）\n", patrolState)
	// 预备器巡检闭环（issue #34，patrol 装配第二半）：到点汇总 runs 失败/挂起 + inbox 积压 +
	// watchdog 日志 → [auto-audit] issue 草稿（经既有 gh ops issue-create 通道）+ 可选
	// GhIssueEvent 预备批次事件。缺省 interval=0 关断、dry-run 草稿、事件 off——零误触发面。
	autoAuditState := setupAutoAuditPatrol(fl, bus, store, runs)
	fmt.Fprintf(os.Stderr, "cored: 预备器巡检闭环=%s（--auto-audit-interval；off=缺省零草稿零事件；on=每轮三类样本汇总→[auto-audit] needs-triage issue 草稿（--auto-audit-dry-run=true 不写 GitHub）+48h 同签名去重（seen 落部署侧绝对路径）+单轮上限 --auto-audit-max；实际发送与批次事件须显式关 dry-run 并开 --auto-audit-publish）\n", autoAuditState)
	// 底层心跳事件源（BUG-010 第一段，event.md 规则 18 引擎内部源第七段）：装配层定时器
	// 到点自产 Heartbeat 进总线（patrol 同款装配范式；--heartbeat-interval / env
	// CORE_SYSTEM_HEARTBEAT_INTERVAL 显式开启，缺省关断零事件不改行为面）。注册表闸门前置；
	// route=dead-letter 零分发（scheme.dispatch 表行）；level=注册表缺省投影 debug——rule 1b
	// 只进内存队列不入归档（visibility=default-hidden 的双保险——默认流/报告/侦察天然不可见）。
	heartbeatState := "off"
	heartbeatTicker := heartbeat.New(bus, sch, *heartbeatInterval)
	if heartbeatTicker.Enabled() {
		heartbeatState = "on(" + heartbeatTicker.Interval().String() + ")"
		hbCtx, cancelHeartbeat := context.WithCancel(context.Background())
		defer cancelHeartbeat()
		go heartbeatTicker.Run(hbCtx)
	} else if *heartbeatInterval > 0 {
		heartbeatState = "unregistered" // interval>0 但类型未注册：闸门前置不启动（缺口可见）
	}
	fmt.Fprintf(os.Stderr, "cored: 底层心跳源=%s（--heartbeat-interval / CORE_SYSTEM_HEARTBEAT_INTERVAL；on=到点自产 Heartbeat source=core involved=自身 dedup=heartbeat:<subject>:<轮点> route=dead-letter 零分发；unregistered=Scheme 未注册该类型——注册表闸门前置；off=关断零事件缺省不改行为面）\n", heartbeatState)
	// 会话活性 watchdog（KI-003，event.md 规则 14/14b 引擎内部源第六段；agent-session.md §7）：
	// 装配层定时扫描 ops DB session_heartbeat——超阈值无心跳自产 SessionStalled（判定态词=
	// SuspectedStall；dedupKey=session:<id>）→自愈固定顺序（第一动作=注入固定 prompt「继续」，
	// 恢复记 SessionHealed）→诊断分诊（权限类 ApprovalNeeded 向上提交/人工类 bind 通道上报、
	// 未配置=零通知零外发/长任务 LongTaskRunning 显式汇报）→连续无效达 --heal-retry-limit 合成
	// Escalate 停自动处置。注册表闸门前置（SessionStalled 未注册=unregistered 不启动）；
	// interval=0 关断零事件零扫描（缺省不改行为面）。与注入面同一条主干零旁路。
	// 挂起 run 超时归宿（2026-12-04 req-stale-run-sweeper）：默认**只统计不写**（dry-run），
	// 置 runGovernance.sweep.apply=true（或兼容窗口 env CORE_SYSTEM_RUN_SWEEP_APPLY=1）才真收敛。
	// 间隔默认 10 分钟，阈值默认 30 分钟。
	{
		_, sweepOK := any(runs).(interface {
			SweepStaleSuspended(time.Duration, time.Time, bool) (int, int)
		})
		_, sweepStoreOK := any(runs).(interface {
			SweepStaleSuspendedStore(time.Duration, time.Time, bool) (int, int)
		})
		fmt.Fprintf(os.Stderr, "cored: run 超时扫描 持久层=%v\n", sweepStoreOK)
		fmt.Fprintf(os.Stderr, "cored: run 超时扫描 装配=%v apply=%v（%T）\n", sweepOK,
			sch.RunGovernance().SweepApply, runs)
	}
	if rl, ok := any(runs).(interface {
		SweepStaleSuspended(time.Duration, time.Time, bool) (int, int)
		SweepStaleSuspendedStore(time.Duration, time.Time, bool) (int, int)
		ArchiveTerminalRuns(time.Duration) (int, error)
	}); ok {
		sweepEvery := 10 * time.Minute
		sweepTtl := 30 * time.Minute
		// #270 B1：sweep.apply/archiveDays 走 scheme runGovernance 声明（每轮现读热刷新；
		// env 形态 CORE_SYSTEM_RUN_SWEEP_APPLY/_RUN_ARCHIVE_DAYS 兼容窗口兜底）。
		sweepApply := sch.RunGovernance().SweepApply
		go func() {
			time.Sleep(20 * time.Second) // 启动首扫：让部署后立刻能看到候选规模
			// 先 dry-run 量规模（只统计），再按 apply 决定是否真写——先量再动手。
			if dc, _ := rl.SweepStaleSuspendedStore(sweepTtl, time.Now(), true); dc > 0 {
				fmt.Fprintf(os.Stderr, "cored: run 超时扫描 dry-run 候选=%d（apply=%v）\n", dc, sweepApply)
			}
			for {
				// 注意：先扫再睡——上一版把 Sleep 放在循环开头，导致首扫要等 10 分钟（实测教训）。
				// 先扫持久层（库里有全量 5,897 条 suspended），再扫内存环（新代 run）。
				// opt-44：顺带归档终态 run（默认 7 天，runGovernance.sweep.archiveDays 可调，0=关闭）。
				gov := sch.RunGovernance() // 每轮现读——sch.Replace 热刷新下一轮生效（#270）
				sweepApply = gov.SweepApply
				if days := gov.SweepArchiveDays; days != 0 {
					if days > 0 {
						if n, aerr := rl.ArchiveTerminalRuns(time.Duration(days) * 24 * time.Hour); aerr == nil && n > 0 {
							fmt.Fprintf(os.Stderr, "cored: run 归档 已删终态行=%d（早于 %d 天）\n", n, days)
						}
					}
				}
				cand, done := rl.SweepStaleSuspendedStore(sweepTtl, time.Now(), !sweepApply)
				cand2, done2 := rl.SweepStaleSuspended(sweepTtl, time.Now(), !sweepApply)
				cand += cand2
				done += done2
				fmt.Fprintf(os.Stderr, "cored: run 挂起超时扫描 候选=%d 收敛=%d apply=%v\n", cand, done, sweepApply)
				time.Sleep(sweepEvery)
			}
		}()
	}
	liveness, sessionState := setupSessionWatchdog(store, bus, sch, *sessionWatchInterval, *stallThreshold, *healRetryLimit, *selfHealWord)
	// #148 spawn 即登记：watchdog 装配后回接 service 桥——spawn 回执到手即向活性账登记
	// 会话锚（执行期 corectl sessions 可见、前端按 run+node 查锚可读转录）；缺席=noop。
	bindServiceSessionAnchor(svcBridge, liveness)
	// 通知门链装配锚（v0.35 KI-001 通知段——探针机读判别器）：门恒挂接（修复非选项——
	// apply 写入不触发用户通知）；dedup/minLevel 部署侧可调（<=0/空=关断形态）。
	minLevelWord := *notifyMinLevel
	if minLevelWord == "" {
		minLevelWord = "off"
	}
	fmt.Fprintf(os.Stderr, "cored: 通知门链=on（阶段门=相位终态——人注意终态族 ApprovalNeeded|Escalate|HeartbeatLost|SessionStalled 恒放行（v0.54 KI-003 收编）∧其余事件须 involved owner 当前 run 相位终态背书；apply 写入不触发用户通知；dedup 窗口=%s minLevel=%s；gated|filtered|deduped 三计数=/v1/notifications/deliveries 可查询）\n",
		*notifyDedupWindow, minLevelWord)
	// connector watch 事件桥（v0.30 引擎内部源第三段，event.md 规则 12）：装配层枚举注册表
	// 内 Watch 契约驱动（connectors.Providers——依赖方向不反转：驱动住连接器仓经契约层注册，
	// cored 只消费契约通道），把驱动侧外部变化通道桥接进总线（source 服务侧判定恒 connector；
	// 类型注册闸门前置；level=注册表缺省投影；dedupKey=驱动侧原因声明）。旗标关断（缺省）
	// =零驱动零事件，缺省不改行为面；watch 事件落 run 同轮即轮（workflow.md 规则 15 v0.30
	// 段——轮面驱动源集合扩展，零新开关）。
	innerDevOpsCtx, stopInnerDevOps := context.WithCancel(ctx)
	defer stopInnerDevOps()
	var innerDevOpsSecrets secretResolver
	if secrets != nil {
		innerDevOpsSecrets = secrets
	}
	if store != nil {
		go runInnerDevOpsMonitor(innerDevOpsCtx, sch, bus, store, innerDevOpsSecrets, repo)
	} else {
		go runInnerDevOpsMonitor(innerDevOpsCtx, sch, bus, nil, innerDevOpsSecrets, repo)
	}
	watchState := startWatchSource(*watchSource, bus, sch)
	fmt.Fprintf(os.Stderr, "cored: watch 源=%s（--watch-source；on=装配层 watch 桥驱动 Watch 契约通道自产 ExternalChanged source=connector dedupKey=驱动侧原因——event.md 规则 12；no-driver=已开启但注册表无 Watch 契约驱动；unregistered=Scheme 未注册该类型——注册表闸门前置；off=关断零事件缺省不改行为面）\n", watchState)
	// metrics 阈值事件桥（v0.31 引擎内部源第四段，event.md 规则 13）+ MetricsInfo 数据面
	// （#141 devops 自观测恒定在线）：数据面=进程内样本库（store/queries 投影，可丢弃可重建）
	// + cored 自观测探针（六指标：进程活性/uptime、/proc 资源/事件归档异常计数），样本进既有
	// 样本库、读面 /v1/metrics 恒非空；信号面=阈值桥（契约不变）——解耦口径：数据面零信号面
	// 依赖，信号面不持数据面，装配层持两者经样本通道适配。旗标关断（缺省）=零阈值事件不改
	// 行为面；events.<type> 窗口采样器随旗标。阈值声明面=文档库 WorkService.observation.metrics
	// 告警面（v0.33 随行件：判定谓词落声明面——服务侧桥只判定不发明；逐对象 involved=
	// WorkService/<name> 源级绑定锚）。metrics 事件落 run 同轮即轮（workflow.md 规则 15）。
	metricsState, metricsPlaneState, _, metricsFace, metricsErr := startMetricsPlane(*metricsSource, *metricsWindow, bus, sch, repo, store)
	if metricsErr != nil {
		return metricsErr
	}
	fmt.Fprintf(os.Stderr, "cored: metrics 阈值源=%s（--metrics-source；on(n)=装配层阈值桥数据面样本通道自产 MetricThreshold source=metrics dedupKey=<metric>:<window>，n=绑定数——event.md 规则 13；on(0)=装配期零绑定合法等待态（v0.47 热重绑——apply 入库即激活，no-source 终态退场）；unregistered=Scheme 未注册该类型——注册表闸门前置；off=关断零事件缺省不改行为面）\n", metricsState)
	fmt.Fprintf(os.Stderr, "cored: metrics 数据面=%s（#141 恒定在线；on=MetricsInfo store/queries 投影+cored 自观测探针 devops 六指标（进程活性/uptime、/proc 资源/事件归档异常计数）——首轮即产，/v1/metrics 可查，数据面零信号面依赖；off=--metrics-window<=0 显式关断）\n", metricsPlaneState)
	// run 相位异步推进器（v0.26）：构建已提前（事件轮挂接须先于订阅主干），此处只做
	// 定时轮启动与 stderr 装配锚报告。事件轮（v0.29）已随总闸在挂接点生效。
	advanceState := "off"
	if advancer.Enabled() {
		advanceState = "on(" + advancer.Interval().String() + ")"
		advCtx, cancelAdvance := context.WithCancel(context.Background())
		defer cancelAdvance()
		go advancer.Run(advCtx)
	}
	// 挂起停滞主动探测轮（2026-12-09 用户裁定兜底闸——suspendedstall460.go）：每 5min 扫
	// 环内停滞 suspended（无进度反馈超阈值，缺省 30m）→ 留 stall-probe 介入点 + ManualResume
	// 自动纠正（respawn→skip）→ 纠正不了或纠正后仍停滞=失败终态+父 join。分型闸之外的
	// 无主 suspended 统一收口（僵尸靠人工 DB 手术的时代到此为止）。
	go func() {
		defer func() { _ = recover() }()
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for range t.C {
			if failed := runs.SuspendedStallSweepTick(); len(failed) > 0 {
				fmt.Fprintf(os.Stderr, "cored: 挂起停滞收口轮=%v（探测纠正不了/纠正后仍停滞——失败终态+父 join）\n", failed)
			}
		}
	}()
	fmt.Fprintf(os.Stderr, "cored: 挂起停滞探测闸=on（suspended 停滞超阈值无进度反馈→stall-probe 主动纠正 respawn→skip→纠正不了=fail；阈值缺省 30m——2026-12-09 用户裁定）\n")
	fmt.Fprintf(os.Stderr, "cored: run 推进器=%s（--advance-interval；on=每轮单步查表推进——落闸锚挂起/落终点锚终态/序列尾零动作停；off=关断缺省不改行为面，受理首步同步推进不受影响；事件轮=v0.29 引擎内部源落 run 同轮全量推进（巡检轮与推进轮合一——总闸同闸不旁路，source=core 三重闸））\n", advanceState)
	brakesState := "off"
	if *brakesFlag {
		brakesState = "on(" + brakesResolverState + ")"
	}
	fmt.Fprintf(os.Stderr, "cored: 刹车闸=%s（--brakes；on=受理路径冷却门（同锚同 involved cooldown 窗口内触发不落 run——braked 计数可见；跨 involved 不互踩）+推进轮变更上限（每轮每锚 run 相位变更数受生效刹车值约束——capped 计数可见，超限本轮零动作下轮续推）——workflow.md 规则 17；刹车值=spec.brakes 声明收紧，宽松方向钳回强制默认（可收紧不可关闭）；off=关断零刹车缺省不改行为面）\n", brakesState)
	// 观察面（issue #54）：规则开关判定面与派发别名消解的装配态如实上 stderr——
	// disabled 计数另见 GET /v1/workflows/runs；apply 热替换即生效（闭包现读 scheme/文档库）。
	enabledRulesState := "off（未挂文档库——规则开关判定面缺席，既有行为面零翻转）"
	if runOpts.EnabledRules != nil {
		enabledRulesState = "on（v0.58b：按 workflow 锚读文档库 Workflow 对象 spec.enabled——系统层 override 优先→global 本体→零对象缺省启用；enabled=false 锚=触发留痕在/run 不落，disabled 计数见 GET /v1/workflows/runs）"
	}
	fmt.Fprintf(os.Stderr, "cored: 规则开关判定面=%s\n", enabledRulesState)
	aliasState := "off（scheme 未声明 runtime.workflows.aliases——对账锚 core-workflow 旧形态零翻转）"
	if len(sch.WorkflowAliases()) > 0 {
		aliasState = "on（对账锚 owner-workflow→core-workflow 按 scheme aliases 映射到标准名——DocApplied 的 entry:DocApplied 入口边与 enabled 判定锚落 developer-loop 本体）"
	}
	fmt.Fprintf(os.Stderr, "cored: 派发别名消解=%s\n", aliasState)
	fmt.Fprintf(os.Stderr, "cored: 判决文档生成面=%s（ops_core_inner_agent）\n", diffAgentState)
	fmt.Fprintf(os.Stderr, "cored: 内置轻量agent面=%s（润滑剂——executor=inner 低智商节点引擎内直调 LLM）\n", innerAgentState)
	fmt.Fprintf(os.Stderr, "cored: 对象声明表投影=%s（对象 spec 解析 v0.27 表投影+v0.28 相位投影与迁移判定接线——object 源 run 相位/声明表按文档库 spec 投影，声明了 phases 的对象参与既有表驱动判定；未声明 phases=零投影既有行为面不变）\n", objSpecState)
	if draftOpts != nil {
		restored, skipped, err := drafts.Restore()
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "cored: 草稿恢复 restored=%d skipped=%d（--ops-db 持久化部署，draft 表）\n", restored, skipped)
	}
	var applier apiserver.Applier
	var publisher apiserver.PublisherFace
	var dispLog *flowbind.DispatchLog        // 派单受理投影（v0.50 R-8；--allow-apply 装配，nil=面缺席 503）
	var approvalSync *flowbind.SyncApprovals // ask 批准动作面（v0.56 R-10；--allow-apply 装配，nil=面缺席 503）

	// 设计文档面（v0.52 能力 A——cored-bridge.md §2.4）：--design-repo 注册白名单仓（读面=
	// git HEAD 权威），写面引擎随 --allow-apply 装配（白名单→R-PUB-1 lint→乐观锁 baseSha 三检查
	// +权限准入 + git commit 本地落盘不 push）。缺省不注册=面缺席 503（读/写同口径）。
	var designDocs *docrepo.Set
	if len(designRepos) > 0 {
		designDocs, err = docrepo.NewSet(designRepos...)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "cored: 设计文档面=on(%d:%s)（--design-repo；读面权威=git HEAD 零缓存，写面=%s——白名单 .md→R-PUB-1 lint→乐观锁 baseSha 三检查+权限准入 core/design-docs+git commit 本地落盘不 push；草稿=与对象草稿同一缓存 kind=DesignDoc——能力 A，cored-bridge.md §2.4）\n",
			len(designDocs.Names()), strings.Join(designDocs.Names(), ","),
			map[bool]string{true: "on（引擎随 --allow-apply 装配）", false: "off（写路由 405——引擎未装配）"}[*allowApply])
		// #200 索引扩源：--design-repo 不只喂 /v1/design-docs 读面，rule/**、concepts/**、
		// systems/**/docs/** markdown 同时并入 RAG 索引（kind=Doc，scope=design/<repo>）——
		// rule_eng.md R-ENG-7「≤800 行」由此进 agent 上下文装配 Rules 段与关键词检索。
		readWorkflowDesign := workflowDesignReader(func(run workflow.RunRecord) (string, error) {
			return workflowDesignInput(sch, designDocs, workflowDesignParent(run, runs.RunOf))
		})
		workflowDesignSource.Store(&readWorkflowDesign)
		withBundled := apiserver.WithBundledDesignDocs(designDocs)
		workDocSource.Store(&withBundled)
		attachDesignIndex(ctxIndex, designDocs)
		// #335 缺口 1 记忆降权对账面：读面就绪即挂接（不依赖 --allow-apply），合入规则文档的
		// rule-gap lesson 在下一次上下文装配自动降权。
		if asm != nil {
			for _, name := range designDocs.Names() {
				if _, err := designDocs.Read(name, lessongap.DefaultTargetDoc); err == nil {
					asm.SetLessonDocReader(name, designDocs)
					break
				}
			}
		}
	}
	// #218 代码索引扩源（2026-12-01 用户令「针对代码模块 ref 到代码文件的建议系统」）：
	// --code-repo name=path 热点源码（git 近 30 天 touched ∪ 上限 300 文件，>800 行跳过）
	// 并入 RAG 索引（kind=Doc scope=code/<repo>，keywords=路径+符号+包名，digest=包+头注释）。
	// find?q=<符号> 直查；装配 packCache 给 code ref。缺席=零条（不编造）。
	if len(designRepos) > 0 || len(fl.CodeRepos) > 0 {
		total := 0
		var names []string
		for _, spec := range fl.CodeRepos {
			eq := strings.Index(spec, "=")
			if eq <= 0 {
				continue
			}
			name, path := spec[:eq], spec[eq+1:]
			n, err := ctxIndex.BuildCodeDocs(name, path, 300)
			if err != nil {
				fmt.Fprintf(os.Stderr, "cored: 代码索引 %s 跳过（%v）\n", name, err)
				continue
			}
			total += n
			names = append(names, name)
		}
		fmt.Fprintf(os.Stderr, "cored: 代码索引扩源=%d 条 code/<repo> Doc（--code-repo %s；热点白名单 git 近 30 天 touched 上限 300——find 符号直查，装配 code ref 可见）\n", total, strings.Join(names, ","))
	}
	// 权限系统外提（connectops 读/调路由 G-03 权限门与 apply/eventpub 同源同一授权面；
	// --allow-apply 关断时保持 nil——apiserver 侧零值 System 空授权面 fail-closed 兜底）。
	var permSys *permission.System
	if *allowApply {
		// 权限对象装载（v0.9 对象准入）：Role/Group 文档对象是授权面唯一来源——
		// 主体断言的 role 名必须对上 global/roles、global/groups 里的对象才产生权限。
		// 启动装载=权威快照（失败=拒绝启动，授权面宁拒不降级）；其后事件驱动热装载（见下）。
		perm := &permission.System{}
		permSys = perm
		objs, err := permDocs(ctx, repo)
		if err != nil {
			return err
		}
		if err := perm.LoadObjects(objs); err != nil {
			return fmt.Errorf("权限对象装载失败（授权面宁拒不降级）: %w", err)
		}
		runtimeDocPermission.Store(perm)
		if neBridge != nil {
			neBridge.runtimePermission.Store(perm)
		}
		snap := perm.Snapshot()
		fmt.Fprintf(os.Stderr, "cored: 权限对象装载 roles=%d groups=%d gen=%d（global/roles、global/groups）\n",
			len(snap.Roles), len(snap.Groups), snap.Gen)

		// 热装载（v0.10 免重启）：repository.Watch 变更信号（轮询 HEAD）→ 重投影 → 快照整体替换。
		// 失败语义（declared，cored-bridge.md §1）：保旧快照 + stderr 告警 + 定时重试自愈；
		// 不半装载、不打死运行中授权面（投影读与写面串行队列不互斥，暂态撕读/坏对象都不放大为停摆）。
		runCtx, cancelWatch := context.WithCancel(context.Background())
		defer cancelWatch()
		src, err := repo.Watch(runCtx)
		if err != nil {
			return fmt.Errorf("权限热装载订阅文档库变更: %w", err)
		}
		changes := make(chan struct{}, 1)
		go func() {
			defer close(changes)
			for range src { // sha 信号无载荷：连续变更合并，一次重投影装到最新面
				select {
				case changes <- struct{}{}:
				default:
				}
			}
		}()
		ref := &permission.Refresher{
			Sys:  perm,
			Load: func() ([]permission.ObjectDoc, error) { return permDocs(runCtx, repo) },
			Reloaded: func(res permission.RefreshResult) {
				if res.Ok {
					fmt.Fprintf(os.Stderr, "cored: 权限热装载 gen=%d roles=%d groups=%d（文档面变更→快照替换）\n",
						res.Gen, res.Roles, res.Groups)
				} else {
					fmt.Fprintf(os.Stderr, "cored: 权限热装载失败（保旧快照+定时重试自愈）: %v\n", res.Err)
				}
			},
		}
		go func() {
			if err := ref.Run(runCtx, changes); err != nil && !errors.Is(err, context.Canceled) {
				fmt.Fprintf(os.Stderr, "cored: 权限热装载异常退场: %v\n", err)
			}
		}()

		// #458 service 资格围栏（规则 24 作业口径 2）：workflow scope 只收窄「本 workflow
		// 调该 service op」的 operator 类资格——P7 条目形（role/系统层形态）逐条 ∩ 收敛域，
		// 全不触达=拒绝（围栏注记可查）；service 内部 agent 权限仍随 ServiceDesc.permissionRole
		// （围栏不外溢进 service）。svcBridge 已建才挂接（spawn 通路缺席=围栏零落点零翻转）。
		if svcBridge != nil && repo != nil {
			permSnap := perm
			svcBridge.SetFenceCheck(func(run workflow.RunRecord, node workflow.NodeView) (bool, string) {
				scope, ok := workflowFenceScopeLookup(repo)(run.Workflow)
				if !ok || workflow.FenceDomain(scope) == "global" {
					return true, "" // 无围栏面（对象缺席/global——上限缺席=不收窄）
				}
				domain := workflow.FenceDomain(scope)
				roles := serviceFenceRoles(repo, run.Workflow)
				if len(roles) == 0 {
					return true, "" // 无主体断言=程序化通路（无围栏面语义）
				}
				for _, r := range roles {
					if permSnap.RoleTouchesDomain(r, domain) {
						return true, ""
					}
				}
				return false, workflow.FenceNote(run.Workflow, scope) + "；roles=" + strings.Join(roles, ",")
			})
			fmt.Fprintf(os.Stderr, "cored: #458 service 资格围栏=on（workflow.scope 收窄 operator 类资格——agent.role∩workflow.scope；围栏不外溢进 service）\n")
		}

		// 主体（v0.9 请求级）：HTTP 写面按请求解析（subject 字段/X-Core-Subject 头，匿名=照判拒绝）；
		// 进程级本地信任退化为引擎缺省 fallback（程序化调用，如 bootstrap/工作流自写）。
		engine := &apply.Engine{
			Sch: sch, Repo: repo, Bus: bus, Ops: store, Drafts: drafts,
			Perm:             perm,
			Subject:          permission.Subject{User: "cored:local", Roles: []string{permission.DefaultAdmin}},
			RequiresResolver: connectOpsRequireResolver(repo),
			// #406 auth 型依赖探活（enable preflight）——部署侧秘密库解析面注入；缺席=auth
			// 依赖提示不阻塞（缺口可见）。
			SecretResolve: secretResolveOf(secrets),
			// design 先行闸读面（issue #277 三批②）：--design-repo 装配的 Set 即清单源；
			// 缺席（未注册设计仓）=闸缺席零翻转。
			DesignDocs: apiserver.WithBundledDesignDocs(designDocs),
		}
		applier = engine
		// #104：rv=0 出厂对象 Apply 准入（builtin/default scheme 库 rv=0 可更新，
		// rv>0 乐观锁与陈旧冲突语义零翻转）——engine 构造后挂包装（幂等）。
		apiserver.RVAdmitApplyEngine(engine)
		// 声明语义准入（2026-11-28 用户令「apply 文档的时候 validate scheme 了吗？没有就实现下」
		// ——admit 闸 ③b 注册制）：Workflow 五面一致性（phases 起点/transitions 引用/节点 unit
		// 词汇与声明完备性/entryPoints/triggers 事件注册/approval 词——run127 卡 triggered 实证）+
		// 引用循环静态检查（2026-11-29 §1.4：unit=workflow 的 workflow: 引用图 A→B→A=拒绝）。
		// OpsInterface 声明准入（#212 R1/R2/R3/R4——concepts/ops-interface.md 判据 1-4）：
		// ConnectorOps implements 完备闸 + ServiceDesc requires must 满足闸 + Workflow
		// service/connectops 节点引用的 service 依赖闸（判定核心复用
		// repository.ConnectorOpsShapeGaps/RequiresGaps/ListIfaceSatisfiers 单点——Lint 与准入零双实现漂移）。
		for _, kind := range []string{"ChatScheme", "WorkScheme", "RuleScheme", "MemoryScheme"} {
			engine.SetSpecSemantics(kind, sessionpolicy.Validator(repo, kind))
		}
		engine.SetSpecSemantics("ConnectorOps", opsIfaceConnectorAdmit(repo))
		engine.SetSpecSemantics("ServiceDesc", opsIfaceServiceAdmit(repo))
		engine.SetSpecSemantics("Workflow", func(raw []byte) error {
			if err := workflow.ValidateDecl(raw, sch); err != nil {
				return err
			}
			if err := workflow.ValidateRefCycle(raw, workflowDocLookup(repo)); err != nil {
				return err
			}
			specs := workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return raw, true }}
			if v := bindWorkflow(context.Background(), repo, specs.ResolveSpec("preview")); v.BindingError != "" {
				return fmt.Errorf("%s", v.BindingError)
			}
			return opsIfaceWorkflowAdmit(repo)(raw)
		})
		// workflow 执行模型绑定面（v0.49 R-7，workflow-runtime.md §11.1——apply 即实现骨架）：
		// 写面开启时装配（绑定物化=一次普通 apply，同闸门同审计零旁路）。存量枚举=初值
		// （metrics 阈值桥 v0.47 同款范式）+ DocApplied×Workflow 订阅热路径（积压合并一次
		// 枚举装到最新面；失败=保旧面+stderr 告警+下次 apply 重试自愈）。所有面=只写
		// origin=workflow-bind 标注对象，人/agent 实现零盲写。
		// 派单受理投影（v0.50 R-8，§11.2 启动形态首段）：一次真实物化动作（created|updated）
		// 即一条 apply-workflow 锚派单受理（autoLevel=ask 数据面在册；noop/skipped 不派单）。
		// #170 C3：system 安装翻译器（ServiceDesc=安装清单）——启动即把 declared
		// defaultWorkflows 物化为 Workflow 对象、system domains/scope 注册进运行时注册表。
		// 必须早于 flowbind 存量枚举，后续 materializer 才能看到新物化对象；失败=跳过并
		// stderr 可见（单 system 不阻塞启动）。
		docsRootForTranslate := strings.TrimSpace(*fl.DocsRoot)
		if docsRootForTranslate == "" {
			docsRootForTranslate = os.Getenv("CORE_DOCS_ROOT")
		}
		tRep := translateSystemImports(ctx, repo, engine, sch, instanceRootOf(docsRootForTranslate))
		if len(tRep.Skipped) > 0 {
			fmt.Fprintf(os.Stderr, "cored: system 安装翻译跳过 %d 项: %s\n", len(tRep.Skipped), strings.Join(tRep.Skipped, "; "))
		}
		fmt.Fprintf(os.Stderr, "cored: system 安装翻译=on(systems=%d scopes=%d workflows=%d)（#170 C3：system.yaml defaultWorkflows→Workflow 对象物化；domains→Scope 注册表）\n", tRep.Systems, tRep.Scopes, tRep.Workflows)
		dispLog = flowbind.NewDispatchLog(&flowbind.DispatchOptions{Store: rtStore}) // 派单投影写穿透+恢复（G-01）
		flowMat := &flowbind.Materializer{Repo: repo, Apply: engine, Dispatch: dispLog}
		// 派单 ask 批准动作面（v0.56 R-10——workflow-runtime.md §11.4 第一段）：派单受理同轮
		// 记 pending 批准投影（autoLevel=ask 的派单默认挂批准——ask=Planning 后挂起等批）；
		// 人批/驳回=Apply 判定（fieldManager=workflow:approve|workflow:reject 的 ok 行）→
		// 投影翻转 approved|rejected（审批同步器=apply_log 行集匹配——零新写路径零旁路）。
		// **approved 派单投影 ≠ spawn 已启动**（红线 a：真实启动/执行仍 observe）。
		approvalLog := flowbind.NewApprovalLog(nil)
		approvalSync = &flowbind.SyncApprovals{Log: approvalLog, Channel: approvalChannel,
			Assignee: dispatchAssignee(repo), Resolve: approvalAssigneeResolver(repo)}
		if store != nil {
			// 判定先于派单受理的异步窗口重扫（2026-12-16）：apply_log 权威行集——
			// 新挂起投影当场收敛，杜绝「已批准仍显示待批」幽灵行。
			approvalSync.JudgmentSource = store
		}
		dispLog.Approvals = approvalSync
		fmt.Fprintf(os.Stderr, "cored: 派单批准动作面=on（autoLevel=ask 派单默认挂批准投影——ApprovalNeeded→人批=Apply workflow:approve→approved；审批绑定用户=proposal-proposer→role-holder，通道=%s；spawn 接线=agent-session 域 declared-deferred，真实执行仍 observe）\n", approvalChannel)
		fbCtx, cancelFlowBind := context.WithCancel(context.Background())
		defer cancelFlowBind()
		n0, fails0 := flowMat.EnsureAll(ctx)
		for _, f := range fails0 {
			fmt.Fprintf(os.Stderr, "cored: workflow 绑定存量物化失败 %s/%s（保旧面）: %v\n", f.Scope, f.Name, f.Err)
		}
		fmt.Fprintf(os.Stderr, "cored: workflow 绑定=on(%d)（--allow-apply；apply 即实现骨架物化——同名/spec.connector 覆写 ConnectorOps+flow.nodes 节点接线，origin=workflow-bind 所有面；实现代码=apply-workflow agent 余量；存量初值=%d 热路径=DocApplied×Workflow 订阅）\n", n0, n0)
		fmt.Fprintf(os.Stderr, "cored: workflow 派单=on（agent=apply-workflow autoLevel=ask——骨架物化即派单受理投影 GET /v1/agents/dispatches；受理≠启动，真实启动 deferred——workflow-runtime.md §11.2）\n")
		// 需求提案分流/派单 watcher（v0.51 能力 B，concepts/proposal.md——派单面第二触发源）：
		// DocApplied×Proposal 订阅——submitted∧高危=ApprovalNeeded 自产（source=core，event.md 规则 15）；
		// submitted∧低危命中 --proposal-auto-approve 清单=引擎自写批准（proposal:auto，granted 行随行）；
		// approved=apply-workflow 派单受理（kind=proposal 行——载荷带提案名/目标/验收，eventId 同源）；
		// rejected 不派单。全部写动作走 apply 引擎同一闸门；批准只产受理投影不启动（红线）。
		autoList := []string{}
		for _, p := range strings.Split(*proposalAutoApprove, ",") {
			if p = strings.TrimSpace(p); p != "" {
				autoList = append(autoList, p)
			}
		}
		propWatcher := &proposal.Watcher{
			Repo: repo, Apply: engine, Bus: bus, Sch: sch, Dispatch: dispLog,
			Approvals: store, AutoApprove: autoList,
		}
		propCtx, cancelProp := context.WithCancel(context.Background())
		defer cancelProp()
		go propWatcher.Start(propCtx, bus,
			func(action string) {
				fmt.Fprintf(os.Stderr, "cored: proposal 分流动作=%s（DocApplied×Proposal→审批分流/派单受理——concepts/proposal.md）\n", action)
			},
			func(err error) {
				fmt.Fprintf(os.Stderr, "cored: proposal 分流失败（保对象面，下次 apply 重试自愈）: %v\n", err)
			})
		triageState := "off（全人审）"
		if len(autoList) > 0 {
			triageState = "on(" + strings.Join(autoList, ",") + ")"
		}
		fmt.Fprintf(os.Stderr, "cored: proposal 分流=%s 派单=on（--proposal-auto-approve；高危提交 ApprovalNeeded 自产 source=core，批准即 apply-workflow 派单受理 kind=proposal——受理≠启动）\n", triageState)
		// #345 bind-friddle 审批项闭环：批准→按所选方案派修复链；驳回→回帖原因停止 defer 空运行。
		bindWatcher := &bindFriddleWatcher{
			Repo: repo, Runs: runs, Memo: runMemo,
			IssueComment: approvaldiff.CommentIssueViaOps,
			Logf:         func(f string, a ...any) { fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...) },
		}
		go bindWatcher.Start(propCtx, bus)
		fmt.Fprintf(os.Stderr, "cored: #345 bind-friddle 裁决执行面=on（DocApplied×Proposal/bind-friddle-* → 批准派修复 / 驳回回帖）\n")
		go flowMat.Start(fbCtx, bus,
			func(n int) {
				fmt.Fprintf(os.Stderr, "cored: workflow 绑定热路径 n=%d（DocApplied×Workflow→骨架物化/更新——apply 即实现 §11.1）\n", n)
			},
			func(fails []flowbind.Fail) {
				for _, f := range fails {
					fmt.Fprintf(os.Stderr, "cored: workflow 绑定热路径失败 %s/%s（保旧面+下次 apply 重试自愈）: %v\n", f.Scope, f.Name, f.Err)
				}
			})
		// 事件注入面（v0.20 发布面首段，event.md 规则 8）：与 apply 写面同门控（--allow-apply），
		// 发布权限域与 apply 写权限域分立（publish × events 资源域）；注入走与引擎内部事件
		// 同一条总线主干（去重/订阅派发/event_log 归档零旁路）；source 服务侧判定恒 human。
		publisher = &eventpub.Publisher{Sch: sch, Bus: bus, Perm: perm, Semantic: semanticBus}
		// issue #451 经典文档更新链观察闸（default-task-design.md §6）：DocApplied→
		// Relevance(更新文档, 代码索引条目)≥阈值标 dirty 账→CodeDiffReport 触发事件→
		// doc-update-loop workflow（agent 判断 needs-code-update/no-code-impact，需要则
		// 内联 builtin-devops-core）。enabled≠on=不启动（规则 10 保险机制；scheme
		// runtime.docUpdateWatch 声明面；索引/发布面缺席=不启动 off 形态可见）。
		if cfgDW, on := docwatch.Enabled(ghwatch.RuntimeMap(sch), sch, ctxIndex, bus); on {
			if ep, okPub := publisher.(*eventpub.Publisher); okPub && ep != nil {
				dw := docwatch.New(bus, ctxIndex, ep, cfgDW, func(f string, a ...any) {
					fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
				})
				go dw.Start(ctx)
				fmt.Fprintf(os.Stderr, "cored: docwatch=on（threshold=%d——DocApplied→dirty→CodeDiffReport→doc-update-loop）\n", dw.Threshold())
			}
		} else {
			fmt.Fprintf(os.Stderr, "cored: docwatch=off（runtime.docUpdateWatch.enabled≠on 或索引缺席——文档更新链观察闸关断）\n")
		}
		// 设计文档写面引擎（v0.52 能力 A）：写设计文档=permission.md 机读判定（core/design-docs
		// 资源域——scheme.yaml Role 声明词汇 core/*），审计=apply_log 行+DocApplied 事件。
		if designDocs != nil { // 防御：--design-repo 未注册（Set 为 nil）时零盲调——2026-11-26 实际实证 nil 接收器 panic
			designDocs.BindEngine(&docrepo.Engine{Bus: bus, Ops: store, Perm: perm, Domain: "core/design-docs"})
			// #335 缺口 1：rule-gap lesson → 文档补全提案面挂接（草稿→apply 由 designAck 策略
			// 收口；目标文档按其实际注册仓现读探测，缺席=零挂接零翻转）。
			gapRepo := ""
			for _, name := range designDocs.Names() {
				if _, err := designDocs.Read(name, lessongap.DefaultTargetDoc); err == nil {
					gapRepo = name
					break
				}
			}
			if gapRepo != "" && svcBridge != nil {
				svcBridge.SetLessonGapSink(&lessongap.DraftProposalSink{
					Repo: gapRepo, Docs: designDocs, Drafts: drafts,
					Logf: func(f string, a ...any) { fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...) },
				})
				fmt.Fprintf(os.Stderr, "cored: #335 rule-gap 文档补全提案面已挂接（repo=%s target=%s）\n", gapRepo, lessongap.DefaultTargetDoc)
			}
		}
		fmt.Fprintf(os.Stderr, "cored: apply 写面已开启（POST /v1/apply；请求级主体判定，匿名拒绝；本地信任仅作引擎 fallback）\n")
		fmt.Fprintf(os.Stderr, "cored: 事件注入面已开启（POST /v1/events；动作=publish × 域=events 与 apply 写面分立；注入通道 source=human——v0.20）\n")
		// AwaitingApproval 僵尸 run 回收闸（issue #33：等待对象已终态/失效仍挂起）：
		// 判定面=approval_log 最近判定 + 对象现值（已删除=invalid）；上报钩子走既有 Publisher
		// 发 NeedsHuman（同一事件主干：窗口去重/订阅派发/event_log 归档零旁路）。挂接后每轮
		// Advance 顺带扫面——≥24h rejected/invalid 终态化（原因如实留痕）、≥72h 无记录
		// NeedsHuman 保持挂起待人工裁决。写面未开启（publisher=nil）或 ops 面缺席=零挂接零翻转。
		if store != nil {
			staleLookup := func(involved string) (workflow.ApprovalState, error) {
				rows, err := store.QueryApprovals(opslog.ApprovalQuery{Obj: involved})
				if err != nil {
					return workflow.ApprovalNone, err
				}
				if len(rows) > 0 {
					switch rows[0].Decision {
					case opslog.DecisionRejected:
						return workflow.ApprovalRejected, nil
					case opslog.DecisionGranted:
						return workflow.ApprovalGranted, nil
					}
				}
				segs := strings.Split(involved, "/")
				if store2 != nil && len(segs) >= 3 && segs[0] != "" && segs[1] != "" && segs[2] != "" {
					if _, err := store2.Get(context.Background(), segs[0], segs[1], segs[2]); err != nil {
						if errors.Is(err, repository.ErrNotFound) {
							return workflow.ApprovalInvalid, nil // 等待对象已删除/失效
						}
						return workflow.ApprovalNone, err // 其他读失败=保守不终态
					}
				}
				return workflow.ApprovalNone, nil
			}
			runs.SetStaleApproval(workflow.StaleApprovalOptions{Get: staleLookup}, func(d workflow.StaleDecision) {
				involved := d.Involved
				if involved == "" {
					involved = "Workflow/builtin/" + d.Workflow
				}
				if _, err := publisher.Publish(eventpub.Request{
					Type: "NeedsHuman", Involved: involved,
					DedupKey: "stale-reap:" + fmt.Sprint(d.Run) + ":" + d.Action,
				}, &permission.Subject{User: "cored:local", Roles: []string{permission.DefaultAdmin}}); err != nil {
					fmt.Fprintf(os.Stderr, "cored: 僵尸 run #%d NeedsHuman 上报失败（非权威，不翻转回收）: %v\n", d.Run, err)
					return
				}
				fmt.Fprintf(os.Stderr, "cored: 僵尸 run #%d 上报 NeedsHuman（%s）\n", d.Run, d.Reason)
			})
			fmt.Fprintln(os.Stderr, "cored: AwaitingApproval 僵尸回收闸=on（issue #33：≥24h rejected/失效终态化；≥72h 无记录 NeedsHuman 保持挂起）")
		}
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("监听 %s: %w", *addr, err)
	}
	// #297 HTTP 与 HTTPS(mTLS) 双监听并存：--cert-dir 给定=既有 HTTP 明文面（--addr，
	// token/SSO 通路）**保留**，另起一个 HTTPS mTLS 面（--tls-addr，缺席=--addr 端口+1
	// 派生；#269 证书授权=CA 装配 + 吊销账本 + cert 认证中间件选项 + RequireAndVerify
	// ClientCert——fail-closed 不回退）。两个 listener 各挂同一 handler 的各自中间件语义：
	// cert 通路判定依赖 r.TLS——HTTP 面上零命中（token/SSO 形态不变），HTTPS 面上
	// cert+token+SSO 三通路并存。--cert-dir 缺席=单 HTTP 面，零翻转。
	var certOpts []apiserver.Option
	var tlsLn net.Listener
	certDir := strings.TrimSpace(*fl.CertDir)
	if certDir != "" {
		ca, cerr := certauth.LoadOrCreate(certDir)
		if cerr != nil {
			return fmt.Errorf("cert-dir CA 装配失败: %w", cerr)
		}
		rv := certauth.NewRevocations(filepath.Join(certDir, "revoked.json"))
		certOpts = append(certOpts, apiserver.WithClientCertAuth(ca, rv))
		tlsCert, tlsKey := strings.TrimSpace(*fl.TLSCert), strings.TrimSpace(*fl.TLSKey)
		if tlsCert == "" || tlsKey == "" {
			// 自举：cert-dir 内 server.crt/server.key 缺席=从 CA 签发（SAN=--cert-server-hosts）。
			scrt, skey := filepath.Join(certDir, "server.crt"), filepath.Join(certDir, "server.key")
			if _, e1 := os.Stat(scrt); e1 != nil {
				if _, e2 := os.Stat(skey); e2 != nil {
					hosts := certauth.SplitCSV(*fl.CertServerHosts)
					pemCrt, pemKey, _, ierr := ca.IssueServerCert(hosts, certauth.MaxValidity)
					if ierr != nil {
						return fmt.Errorf("server cert 自举签发失败: %w", ierr)
					}
					if werr := os.WriteFile(scrt, pemCrt, 0o644); werr != nil {
						return werr
					}
					if werr := os.WriteFile(skey, pemKey, 0o600); werr != nil {
						return werr
					}
					fmt.Fprintf(os.Stderr, "cored: server cert 自举签发 %s（SAN=%v，有效期≤99 年）\n", scrt, hosts)
				}
			}
			tlsCert, tlsKey = scrt, skey
		}
		tlsCfg, terr := apiserver.TLSConfigClientCert(tlsCert, tlsKey, filepath.Join(certDir, "ca.crt"))
		if terr != nil {
			return fmt.Errorf("TLS 装配失败: %w", terr)
		}
		tlsAddr := deriveTLSAddr(*fl.TLSAddr, ln.Addr().String())
		tcpLn, lerr := net.Listen("tcp", tlsAddr)
		if lerr != nil {
			return fmt.Errorf("HTTPS 监听 %s: %w", tlsAddr, lerr)
		}
		tlsLn = tls.NewListener(tcpLn, tlsCfg)
		certOpts = append(certOpts, apiserver.WithFaceInfo(ln.Addr().String(), tcpLn.Addr().String()))
		fmt.Fprintf(os.Stderr, "cored: 双面监听=on（issue #297）HTTP=%s（token/SSO 通路，原面保留） HTTPS=%s（mTLS client-cert，ClientAuth=RequireAndVerify——fail-closed；cert-dir=%s）\n",
			ln.Addr(), tcpLn.Addr(), certDir)
	}
	// 任务调度器（多任务并发调度首段——concepts/task-scheduler.md，runtime/task-scheduler.md §1-§4）：
	// 装配层 tick goroutine 每轮读全部 Task（跨 scope）→ 取消/租约/Apply 关口冲突链 → 依赖/冲突/
	// 上限（plan 纯函数）→ 写 status=running（repository 系统写 fieldManager=task-scheduler——P2
	// status 单一写者）+ TaskStateChanged（source=core，dedup=task:<id>:<phase>）→ POST 宿主
	// /task/spawn（CORE_SYSTEM_TASK_SPAWN_ADDR 回填；缺席=spawn 关断保持 ready，lastError 可见
	// 退避重试不热循环）。租约回收/取消迁移/applyConflictGate 裁决两路同轮。配置=scheme
	// runtime.taskScheduler 每轮热读（Apply 即时生效）；enabled=false 或未挂文档库=不启动。
	schedCfg := scheduler.ConfigOf(sch)
	// 调度器装配闸（loop-89：X 面破案随行——多代 cored 共享同一 docs WAL 易失层实证后，
	// 零 apply 权限进程（执行会话自带 headless cored 等）一律不进调度写面：调度器 status 写
	// 是权威写面动作，与 --allow-apply 同一权限语义；scheme runtime.taskScheduler.enabled
	// 仍是第一开关（热读），本闸=部署面硬闸（第二开关））。
	schedState := "off（scheme runtime.taskScheduler.enabled=false、未挂文档库、或进程无 --allow-apply）"
	if schedCfg.Enabled && repo != nil && *allowApply {
		sched := scheduler.New(repo, bus, sch, store, store, scheduler.Options{
			SpawnAddr: sch.SpawnAddr("task"), // scheme 直配（runtime.taskSpawn），env 末位兜底
			Sessions:  store,                 // 会话终结信号（G-08 done 判定——SessionEnded 形态→done+agentSession 回填）
		})
		schedCtx, cancelSched := context.WithCancel(context.Background())
		defer cancelSched()
		go sched.Run(schedCtx)
		spawnWord := "off（CORE_SYSTEM_TASK_SPAWN_ADDR 缺席——保持 ready，lastError 可见退避重试）"
		if sched.SpawnEnabled() {
			spawnWord = "on(" + sch.SpawnAddr("task") + "/task/spawn)"
		}
		schedState = fmt.Sprintf("on(tick=%s maxConcurrent=%d perService=%d perRepo=%d leaseTtl=%s maxAttempts=%d spawn=%s conflictGate=%s)",
			sched.Interval(), schedCfg.MaxConcurrent, schedCfg.PerService, schedCfg.PerRepo,
			schedCfg.LeaseTTL, schedCfg.MaxAttempts, spawnWord, schedCfg.ApplyConflictGate)
	}
	fmt.Fprintf(os.Stderr, "cored: 任务调度器=%s（runtime.taskScheduler 每轮热读——无关任务并发/相关任务串行；status 写面=task-scheduler；事件=TaskStateChanged source=core；spawn 桥与 wake 桥同族固定载荷不进 shell；applyConflictGate=ask(pause-first|abort-current) 裁决事件 TaskConflictResolved dedup 尾段判别）\n", schedState)
	// intake 会话投影写穿透（G-01 第六类——face 侧构造零迁移的注入面：apiserver intake face
	// 在 apiserver.New 内构造 Engine，cored 经包级装配锚承接——须先于 apiserver.New 设定）。
	intake.SetDefaultStore(rtStore)
	// #254 用户系统 + 控制台 SSO：会话账本恒建；文档入库/凭据/主体投影随文档库装配；
	// authentik 声明每次登录发起现读 User.spec.auth.idp（apply 即生效，group→role 表同处）。
	// stand-user-system#3：connector: 形态实时认证桥随文档库装配（cli 通道；缺席=该形态
	// 一律不命中 fail-closed，不影响 secret:/env: 既有形态）。
	connectorAuth := newConnectorAuthBridge(store2, secrets)
	if connectorAuth != nil {
		connectorAuth.managed = sts.managed
		connectorAuth.scheme = sch
	}
	usersOptions := []usersys.Option{usersys.WithConnectorAuth(connectorAuth)}
	if store != nil {
		usersOptions = append(usersOptions, usersys.WithSessionPersistence(store))
	}
	usersLedger := usersys.New(usersOptions...)
	var usersResolver usersys.SecretResolver
	if secrets != nil {
		usersResolver = secrets // 真 nil 接口——typed-nil 会让 secret: 引用解析 panic
	}
	authn := usersys.NewAuthentik(usersResolver, usersys.AuthentikConfig{})
	authnCfg := authentikConfigFn(store2)
	// issue #221 首启向导：scheme 缺席/不存在时 cored 以内置默认 scheme 起服务，
	// 控制台落 #/setup——key/指南/目标/规模/组件/安装全部在页面上完成。
	setupSvc := assembleSetup(fl, secrets, applier, store2, &installRuns{rl: runs})
	if setupSvc != nil {
		setupSvc.ProjectGuide = assembleProjectGuide(fl, sch, setupSvc, runs)
		if secrets != nil {
			setupSvc.ProjectGuide.CheckDecision = func(ctx context.Context, kind, address, key string, save bool) error {
				return checkChatDecision(ctx, secrets, kind, address, key, save)
			}
			setupSvc.ProjectGuide.ConfigureSystemOne = func(ctx context.Context, address, key string) error {
				return configureChatSystemOne(ctx, secrets, address, key)
			}
		}
	}
	// issue #236 内置会话：独立部署（无 dsh 宿主）时首页对话框/会话屏的真实通路。
	chatSvc := assembleSessionChat(fl, store2, secrets)
	chatSvc.Schemes = true
	if setupSvc != nil {
		chatSvc.DefaultAgentRef = setupSvc.DefaultAgentRef
	}
	chatSvc.Index = ctxIndex
	chatSvc.JudgeMode = chatModeSystemOne(systemOne, secrets)
	if designDocs != nil && store2 != nil {
		chatSvc.ReferenceReply = jevReferenceReply(store2, designDocs)
	}
	// 智能体提问持久账（人机协同 → 智能体提问；--questions-dir 装配，缺省=--ops-db 同目录）。
	questionsDir := strings.TrimSpace(*fl.QuestionsDir)
	if questionsDir == "" && fl.OpsDB != nil {
		questionsDir = filepath.Join(filepath.Dir(strings.TrimSpace(*fl.OpsDB)), "agent-questions")
	}
	var questionsStore *agentquestions.Store
	if questionsDir != "" {
		questionsStore = agentquestions.New(questionsDir)
		// 人机协同透传（human-collab.md §4 缺口收口——2026-12-17 用户令）：智能体提问挂起登记
		// 自产 AgentQuestionAsked 进总线（route notification/*——声明面 registry 注册随行），
		// 送达会话 bind 用户/任务属主；bus 在此之前已装配（L254）。类型注册闸门前置——
		// 未注册即不发布；发布失败不阻断记账（事件是通知不是事实，human-collab.md §3.5）。
		questionsStore.OnPending = func(rec *agentquestions.Record) {
			if sch == nil || bus == nil {
				return
			}
			et, err := sch.LookupEventType("AgentQuestionAsked")
			if err != nil {
				return // 未注册不发布（注册表是引擎内部源的唯一开关）
			}
			evt := eventbus.Event{
				Type: "AgentQuestionAsked", Source: "core",
				Involved: "AgentQuestion/" + rec.CallID,
				DedupKey: "agent-question:" + rec.CallID,
				Level:    et.DefaultLevel,
			}
			_ = bus.Publish(&evt)
		}
	}
	// connector 答案投递器的两个装配句柄（connector_questions.go 消费）：
	// 文档库=ConnectorOps spec.config.binary 现读源（repo=repository.Repository 本体）；
	// 账=MarkResumed 回写目标。
	assembledDocsRepo = repo
	assembledQuestionsStore = questionsStore
	var mediaStore *docmedia.Store
	if *fl.MediaRoot != "" {
		mediaStore, err = docmedia.Open(*fl.MediaRoot)
		if err != nil {
			return fmt.Errorf("cored: open media store: %w", err)
		}
		defer mediaStore.Close()
		if source, ok := repo.(docimport.Documents); ok && applier != nil {
			staging := filepath.Join(*fl.MediaRoot, "incoming")
			if err := os.MkdirAll(staging, 0o700); err != nil {
				return fmt.Errorf("cored: open document upload staging: %w", err)
			}
			service := &docimport.Service{Documents: source, Media: mediaStore}
			if documentSecrets != nil {
				service.Secrets = documentSecrets
			}
			chatSvc.DocumentImport, chatSvc.DocumentStaging = service, staging
		}
	}
	chatSvc.ModeScopeOwner = func(scope string) string {
		if decl, ok := sch.LookupScope(scope); ok && decl.System != "" {
			return decl.System
		}
		return scope
	}
	// issue #423 会话确认→对象入库通路：--allow-apply（Apply 引擎已装）时挂对话录入
	// 引擎——创建句式建草稿、确认形态 Generate+Apply 入库；缺席=通道关断（纯聊天照旧，
	// 回话如实说明）。
	if applier != nil && sch != nil {
		chatSvc.AttachIntake(intake.NewEngine(sch, store2, applier, nil))
	}
	// issue #451 default-task v2 chat M2 直达：ChatTaskSubmitted 发布桥挂接（任务句式→
	// 事件→workflows/default-task chat-direct 序列无审批闸执行；publisher/scheme 缺席=
	// 通道关断诚实形态——装配锚 stderr 可见）。
	if ep, okPub := publisher.(*eventpub.Publisher); okPub && ep != nil {
		chatBridge := newChatTaskBridge(ep, sch, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		if chatBridge != nil {
			chatBridge.runs = runs
			if neBridge != nil {
				neBridge.designDocs = designDocs
			}
			chatBridge.check = projectCheck(neBridge, designDocs)
		}
		chatSvc.AttachChatTaskPublisher(chatBridge)
		chatSvc.AttachBugReportPublisher(chatBridge)
	}
	// R17 chat 直触发 workflow：点名命令「跑个workflow <名>」→ manual 同源 StartRunOutcome
	// （桥变量在 runs 构建前声明；此处挂接，runs 构建后回填 .runs——构造序解环）。
	chatSvc.AttachChatWorkflowRunner(chatWfBridge)
	// gracefulRestartExit issue #432 重启退出闭包（http server 装配后回填——见下方赋值点）。
	var gracefulRestartExit func(reason string) error
	apiserverOpts := func() []apiserver.Option {
		opts := apiserverOpts(metricsFace, secrets, store, dispLog, approvalSync, designDocs)
		if secrets != nil {
			opts = append(opts, apiserver.WithBuiltinRootSecretResolver(secrets))
		}
		opts = append(opts, apiserver.WithManagedObjects(sts.managed), apiserver.WithInnerDevOpsOverview(innerDevOpsOverview(sch)))
		if sts.managed != nil {
			opts = append(opts, apiserver.WithUserPortal(userPortalReader(sch), connectorAuth.ChangePassword))
			opts = append(opts, apiserver.WithUserDirectory(connectorAuth.ReadDirectory))
			opts = append(opts, apiserver.WithLDAPAdmin(connectorAuth.LDAPRoles, connectorAuth.LDAPAdminGroupExists))
		}
		// issue #432 配置保存+自动重启通路：优雅退出闭包在 http server 装配后回填
		// （gracefulRestartExit 前置声明——重启请求到达时 server 已在听；未就绪=诚实报错不盲退）。
		// supervisor 判定走 env（CORE_SYSTEM_RESTART_SUPERVISED——start-cored.sh 导出），
		// 显式探测面缺席=nil。
		opts = append(opts, apiserver.WithSystemRestart(func(reason string) error {
			if gracefulRestartExit == nil {
				return fmt.Errorf("重启通路未就绪（http server 尚未装配）——进程未退，请重试或手动重启")
			}
			return gracefulRestartExit(reason)
		}, nil))
		// issue #394：受控文件服务白名单根（--asset-root 逗号分隔；缺席=apiserver 出厂根）。
		if roots := parseAssetRoots(*fl.AssetRoot); len(roots) > 0 {
			opts = append(opts, apiserver.WithAssetRoots(roots))
		}
		opts = append(opts, certOpts...)
		opts = append(opts, apiserver.WithAuthorizationGrants(authGrantsShared)) // T-SEC-01b 同实例（闸门判定零双源）
		opts = append(opts, apiserver.WithServiceSpawnFace(spawnLog))            // service 启动投影面（GET /v1/workflows/service-spawns）
		opts = append(opts, apiserver.WithAgentCLISpawnFace(cliSpawnLog))        // openai CLI 启动投影面（issue #324——GET /v1/workflows/agent-cli-spawns，登录 URL 随投影可查）
		if cliBridge != nil && cliBridge.local != nil {
			opts = append(opts, apiserver.WithAgentTerminal(cliBridge.local.openTerminal))
		}
		// #254 用户系统三面 + 控制台 SSO（文档库挂载才装配；缺席=路由诚实 503）。
		if store2 != nil {
			var userDocs userObjectSource = store2
			if sts.managed != nil {
				userDocs = managedUserObjects{manager: sts.managed}
			}
			opts = append(opts, apiserver.WithUsers(
				usersLedger,
				apiserver.NewUsersStore(store2, applier, publisher, sch),
				userTokenRefsFn(userDocs, usersResolver),
				userAccountFn(userDocs),
			))
			opts = append(opts, apiserver.WithAuthentik(authn, authnCfg))
		}
		// #247 桥端口活性/一致性读面（同端点 bridge 键——巡检/控制台一眼可见 addr 漂移）。
		if svcBridge != nil {
			opts = append(opts, apiserver.WithServiceSpawnHealth(svcBridge.BridgeHealth))
		}
		// #182 run 持久投影读面（GET /v1/workflows/runs?source=store 分页全量）：
		// rt_run_records 写穿透+启动装载已有，读面接本口面——内存环只留新代的断源课题补本。
		if rtStore != nil {
			opts = append(opts, apiserver.WithRunRecordStore(rtStore))
		}
		if sessionState != "off" && sessionState != "unregistered" {
			opts = append(opts, apiserver.WithSessionLiveness(liveness))
		}
		// 历史 rv 正文读面（v0.63 rev-content diff 面，§1.40——历史 tab 点行 diff 上一版读半边）
		// 与逐次正文历史清单面（R-DOC-7 规则 4 doc_history 落地面，GET /v1/doc-history）按后端
		// 分立装配：git 后端=rev-content 恒装配（裸库考古，source=git-backend）、doc-history
		// 缺席 503；sqlite 后端=两 face 恒装配
		// （rev-content 数据源=doc_history 逐次账，source=sqlite-doc-history——503 升级为可用）。
		switch src := store2.(type) {
		case *repository.GitRepo:
			opts = append(opts, apiserver.WithRevContent(src))
		case *repository.SQLiteRepo:
			opts = append(opts, apiserver.WithRevContent(src), apiserver.WithDocHistory(src))
		}
		// 上下文读面（v0.65 context P0 数据面 + trace 1:N 追踪——/v1/context/* 与 /v1/trace/*）：
		// 索引=读侧派生内存结构（零 DocType/零入库/零写路径）；挂文档库即装配，face 缺席=503。
		if store2 != nil {
			opts = append(opts, apiserver.WithContextIdx(ctxIndex))
		}
		// connectops {op} 调用面权限门（G-03）：与 apply/publish 同一 *permission.System——
		// 域 ops/<name> × 动作 call 按 Role 对象判定；未注入=face 零值 System 空授权面 fail-closed。
		if permSys != nil {
			opts = append(opts, apiserver.WithPerm(permSys))
		}
		// #456 权限模式四态注入（permission.md 规则 6）：scheme runtime.permission.mode/
		// authLevel 为权威声明面——注入 ops 调用点按 CheckMode 判定并落审计行。缺省 auto+1
		// 时 auto 低敏仍走既有 role 判定零翻转（不放大不翻转），高敏且档>=3 升级 ask。
		if permMode, permAuthLevel, declared := sch.PermissionModeAndAuthLevel(); declared {
			opts = append(opts, apiserver.WithPermissionMode(permMode, permAuthLevel))
		}
		// #458 围栏①段：connectops/ghissues call 判定挂 workflow scope 收敛解析面
		// （X-Core-Workflow/subject.workflow 形态声明所在 workflow 时 agent.role ∩
		// workflow.scope；nil=解析缺席=无围栏零翻转——手动 run/无上下文面不收窄）。
		if wfFenceLookup != nil {
			opts = append(opts, apiserver.WithFenceScope(wfFenceLookup))
		}
		// stream 变更感知（G-02）：注入事件总线=变更即推 patch；缺席=仅 5s 兜底重算（延迟可见）。
		opts = append(opts, apiserver.WithEventBus(bus))
		if setupSvc != nil {
			opts = append(opts, apiserver.WithSetup(setupSvc)) // /v1/setup/*（issue #221）
		}
		if mediaStore != nil {
			opts = append(opts, apiserver.WithDocumentMedia(mediaStore))
		}
		if chatSvc != nil {
			opts = append(opts, apiserver.WithSessionChat(chatSvc), apiserver.WithWorkflowAuthoring()) // /v1/chat/*（issue #236）
		}
		// 智能体提问面（人机协同 → 智能体提问，2026-12-17 用户令「这个逻辑一定要走通」）：
		// store=--questions-dir 持久账；token=CORE_SYSTEM_QUESTIONS_TOKEN（机械 webhook 闸）；
		// sink=session 来源续行（sessionchat.AnswerQuestion——既有 messages 链）；
		// answerer=connector 来源续行（webhook reply 拉模式回灌 worker——零新增命令）。
		if questionsStore != nil {
			opts = append(opts, apiserver.WithAgentQuestions(questionsStore,
				os.Getenv("CORE_SYSTEM_QUESTIONS_TOKEN"), chatSvc, connectorQuestionAnswerer))
		}
		if skillStore != nil {
			opts = append(opts, apiserver.WithSkills(skillStore)) // #261 /v1/skills*
		}
		// #255：usage plugin 的只读 invoker 接到 connectops-magpie 注册表（缺省关；
		// 开启后 session-* 才出网，写面 install 不经过此通路）。
		opts = append(opts, apiserver.WithUsagePlugin(newMagpieUsagePlugin()))
		opts = append(opts, apiserver.WithManualRun(runs))  // 人工触发面（POST /v1/workflows/{name}/runs；runs 恒构造）
		opts = append(opts, apiserver.WithRunMemo(runMemo)) // #278 计划项编辑→planItems 同轮覆写（重派会话 briefing 读源）
		return opts
	}
	handler := observeHTTPPanics(apiserver.New(sch, store2, applier, drafts, triggers, runs, deliveries, wakes, publisher, apiserverOpts()...),
		&eventpub.Publisher{Sch: sch, Bus: bus})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	// issue #432 优雅退出通路回填：Shutdown 收尾后进程内 self-exit（os.Exit(0)）——
	// 由外部 start-cored.sh 循环启动新进程（env CORE_SYSTEM_RESTART_SUPERVISED 在场才受理）。
	gracefulRestartExit = func(reason string) error {
		fmt.Fprintf(os.Stderr, "cored: config-restart 优雅退出（原因=%s）——退出后由 start-cored.sh 启动新进程\n", reason)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx) // 退出码 0 与信号退场同段；锁清理由既有 SIGTERM 收尾形态对齐（锁内容清空=start-cored.sh stale-lock 闸免重复清）
		fmt.Println("CORED_EXIT reason=config-restart")
		os.Exit(0)
		return nil
	}
	serveErr := make(chan error, 2)
	go func() { serveErr <- srv.Serve(ln) }()

	if tlsLn != nil {
		// #297：HTTPS mTLS 面与 HTTP 面并存同 handler（cert 通路按 r.TLS 判定面）。
		tlsSrv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
		go func() { serveErr <- tlsSrv.Serve(tlsLn) }()
		defer func() {
			sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer scancel()
			_ = tlsSrv.Shutdown(sctx)
		}()
	}

	// 就绪行（stdout，机器可读；plugin 桥解析 addr 完成转发查询）。
	// apply=on|off 尾随令牌：写面状态机可读（旧桥解析宽松，不受尾随字段影响）。
	// tls= 尾随令牌（issue #297）：HTTPS 面实际监听地址（双面并存；缺席=旧形态零翻转）。
	applyState := "off"
	if applier != nil {
		applyState = "on"
	}
	readyTail := ""
	if tlsLn != nil {
		readyTail = " tls=" + tlsLn.Addr().String()
	}
	fmt.Printf("CORED_READY addr=%s scheme_version=%s kinds=%d apply=%s%s\n", ln.Addr(), sch.Summary().Version, sch.Summary().KindCount, applyState, readyTail)
	// hostprog 宿主程序监护器（2026-12-01 用户令「core 为主，dsh 是被 scheme 启动来的程序」）：
	// scheme runtime.hostPrograms[] 每轮热读——cored 启动/守护 dsh 等宿主程序（崩溃退避重启、
	// 健康探针连续 3 败杀掉重拉、restart-loop 升级告警不自愈）。缺席声明=零启动零翻转。
	hp := hostprog.New(func() []hostprog.ProgramDecl {
		if sch == nil {
			return nil
		}
		return hostprog.ParseDecls(sch.Spec.Runtime)
	}, func(f string, a ...any) { fmt.Fprintf(os.Stderr, "cored: hostprog: "+f+"\n", a...) })
	go hp.Start(ctx)
	fmt.Fprintf(os.Stderr, "cored: 宿主程序监护器=on（scheme runtime.hostPrograms 每轮热读——core 为主，宿主程序由 scheme 启动）\n")

	// #165 自循环会话启动自检（重启后自循环 session 不自动启动）：scheme 声明
	// runtime.selfLoop.autoStartOnBoot=true ∧ wake 桥在场 ∧ 无 hold ∧ 无活自循环会话 ⇒
	// 延迟一次 LoopRequested 走既有 bus→dispatch→wake 桥点火（非阻塞，不挡就绪行/主循环）。
	maybeAutoStartSelfLoop(sch, bus, liveness, wakes, func(f string, a ...any) {
		fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
	})

	// #372 cored 自动升级启动对账（触发面 B）：CORE_SYSTEM_SELF_UPGRADE=on 装配才动作
	// （缺省零翻转）——最近一次执行件结果 failed → Escalate；线上 bin commit 落后
	// origin/main → 补派升级执行件（missed/failed 升级跨重启自愈；事件只在 repo-push
	// 轮发，重启打断的升级走本面兜底——鸡生蛋保险的 boot 重派半边）。
	go bootSelfUpgrade372(selfUpgradeConfig372Of(), bus, sch, func(f string, a ...any) {
		fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
	})

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case s := <-sig:
		fmt.Fprintf(os.Stderr, "cored: 收到 %s，开始退场\n", s)
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http serve: %w", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// connectorMode ConnectorOps 声明面 mode 快照（可配置连接器才有；不可读=空=不覆写既有出站）。
func connectorMode(c connectors.OpsConnector) string {
	if c == nil {
		return ""
	}
	if snap, ok := c.(interface{ ConfigSnapshot() map[string]any }); ok {
		if m, _ := snap.ConfigSnapshot()["mode"].(string); m != "" {
			return m
		}
	}
	return ""
}

// secretResolveOf 部署侧秘密库解析面（#406 auth 依赖探活——secretstore.Resolve 直通；
// nil 库=nil 面=auth 提示不阻塞，缺口可见不误杀）。
func secretResolveOf(s *secretstore.Store) func(string) (string, error) {
	if s == nil {
		return nil
	}
	return s.Resolve
}
