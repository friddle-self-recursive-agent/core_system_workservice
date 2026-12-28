// cored Core 常驻进程（v0.3）：Scheme 载入自检 + 只读查询面 + 显式开启的 Apply 写入口。
// 设计依据：core_system_instance/impl/self-recursive-core.md（cored=冷启动入口与调试用途）
// 与 runtime/cored-bridge.md（plugin↔cored 桥：CORED_READY 就绪行 + /v1 查询面）。
// 部署锚点一律经参数/环境注入（--scheme/--docs/--ops-db / CORE_SYSTEM_*），不内置真实路径。
// 写面缺省关闭（缺省只读暴露）；--allow-apply 显式开启后 POST /v1/apply 是唯一写端点，
// 内部收敛 apply.Engine 三步闸门（scheme 准入=kind 注册+spec 结构校验→权限准入→乐观锁入库→SystemChannel 事件）。
package main

import (
	"context"
	"fmt"
	"os"

	_ "github.com/friddle-self-recursive-agent/connectops-gh/gh" // connectops-gh 注册（init 自注册——2026-11-28 opsrun.go 执行面消费）
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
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

	// Open the repository before consuming the runtime declarations. The committed
	// root Scheme supersedes the initial Scheme file when a root has been applied.
	sts, err := openStores(fl, sch)
	if err != nil {
		return err
	}
	defer sts.closeFn()

	boot := &coredStartup{flags: fl, scheme: sch, stores: sts}
	defer boot.close()
	return boot.start(context.Background())
}

func (boot *coredStartup) start(ctx context.Context) error {
	if err := boot.startCore(ctx); err != nil {
		return err
	}
	if err := boot.startWorkflows(ctx); err != nil {
		return err
	}
	if err := boot.startSources(ctx); err != nil {
		return err
	}
	if err := boot.startApply(ctx); err != nil {
		return err
	}
	return boot.startHTTP(ctx)
}

// coredStartup contains handles shared between startup stages. All fields are
// initialized in run order. The three atomic readers are populated in later
// stages, after the consumers have been constructed.
type coredStartup struct {
	flags    *coredFlags
	scheme   *scheme.Scheme
	stores   *coredStores
	cleanup  []func()
	core     startupCore
	workflow startupWorkflow
	bridges  startupBridges
	sources  startupSources
	apply    startupApply
	http     startupHTTP
}

// Shutdown runs in reverse registration order on success and partial startup
// failure. In particular, detach dispatch before closing the delivery log.
func (boot *coredStartup) onClose(closeFn func()) {
	boot.cleanup = append(boot.cleanup, closeFn)
}

func (boot *coredStartup) close() {
	for _, cleanup := range boot.cleanup {
		defer cleanup()
	}
	boot.cleanup = nil
}

func (boot *coredStartup) startCore(ctx context.Context) error {
	if err := boot.readCommittedScheme(ctx); err != nil {
		return err
	}
	boot.applyRuntimeDefaults()
	// Timers and watches may dispatch before HTTP starts. The very first
	// selection must see the same persisted observations as later requests.
	if err := boot.openProviderHealth(&providerhealth.Current); err != nil {
		return err
	}
	boot.openSkills(ctx)
	boot.startEventBus(ctx)
	if err := boot.configureDelivery(); err != nil {
		return err
	}
	boot.registerConnectors(ctx)
	return nil
}

func (boot *coredStartup) startWorkflows(ctx context.Context) error {
	boot.configureRunOptions()
	boot.configureInnerAgent()
	boot.configureServiceBridge(ctx)
	if err := boot.configurePlanAndOpsBridges(); err != nil {
		return err
	}
	if err := boot.configureNodeExecutors(); err != nil {
		return err
	}
	boot.configureWorkflowPolicy()
	boot.createRunLog()
	boot.bindRunConsumers()
	boot.startDelivery()
	boot.configureAdvancer()
	boot.createTriggers()
	boot.bindTriggerExecutors()
	boot.subscribeDispatch()
	return nil
}

func (boot *coredStartup) startSources(ctx context.Context) error {
	boot.startWorkflowTimers()
	boot.startPatrol()
	boot.startSessionWatch()
	if err := boot.startMonitoring(ctx); err != nil {
		return err
	}
	return boot.startAdvancer()
}

func (boot *coredStartup) startApply(ctx context.Context) error {
	if err := boot.openDesignDocs(); err != nil {
		return err
	}
	if !*boot.flags.AllowApply {
		return nil
	}
	if err := boot.loadPermissions(ctx); err != nil {
		return err
	}
	boot.wireApplyEngine(ctx)
	boot.wirePublisher(ctx)
	// DesignDoc write engine is bound inside wirePublisher; run the self-approval
	// sweep only after it exists so work-context proposals can be applied.
	boot.wireWorkProposalSelfApprove(boot.apply.engine)
	return nil
}

func (boot *coredStartup) startHTTP(ctx context.Context) error {
	if err := boot.openListeners(); err != nil {
		return err
	}
	boot.startTaskScheduler()
	boot.configureUsers()
	if err := boot.configureChat(); err != nil {
		return err
	}
	if err := boot.bindChatServices(); err != nil {
		return err
	}
	return boot.serve(ctx)
}

// connectorMode ConnectorOps 声明面 mode 快照（可配置连接器才有；不可读=空=不覆写既有出站）。
func connectorMode(c connectors.OpsConnector) string {
	if c == nil {
		return ""
	}
	if snap, ok := c.(interface{ ConfigSnapshot() map[string]any }); ok {
		if m, _ := snap.ConfigSnapshot()[schemelib.ConnectorOpsFieldMode].(string); m != "" {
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
