package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	apiserver "github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/certauth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docimport"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docmedia"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/hostprog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/intake"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheduler"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfacebridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type startupHTTP struct {
	ln               net.Listener
	certOpts         []apiserver.Option
	tlsLn            net.Listener
	connectorAuth    *connectorAuthBridge
	usersLedger      *usersys.Ledger
	usersResolver    usersys.SecretResolver
	authn            *usersys.Authentik
	authnCfg         func() (*usersys.AuthentikConfig, error)
	setupSvc         *setup.Service
	chatSvc          *sessionchat.Service
	questionsDir     string
	questionsStore   *agentquestions.Store
	mediaStore       *docmedia.Store
	surfaceMgr       *surfaces.Manager
	surfaceBridge    *surfacebridge.Bridge
	surfaceHostToken string
}

func (boot *coredStartup) openListeners() error {
	fl := boot.flags

	ln, err := net.Listen("tcp", *fl.Addr)
	if err != nil {
		return fmt.Errorf("监听 %s: %w", *fl.Addr, err)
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

	boot.http.ln = ln
	boot.http.certOpts = certOpts
	boot.http.tlsLn = tlsLn
	return nil
}

func (boot *coredStartup) startTaskScheduler() {
	sch := boot.scheme
	store := boot.stores.store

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
	if schedCfg.Enabled && boot.stores.repo != nil && *boot.flags.AllowApply {
		sched := scheduler.New(boot.stores.repo, boot.core.bus, sch, store, store, scheduler.Options{
			SpawnAddr: sch.SpawnAddr("task"), // scheme 直配（runtime.taskSpawn），env 末位兜底
			Sessions:  store,                 // 会话终结信号（G-08 done 判定——SessionEnded 形态→done+agentSession 回填）
		})
		schedCtx, cancelSched := context.WithCancel(context.Background())
		boot.onClose(cancelSched)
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
	intake.SetDefaultStore(boot.stores.rtStore)
}

func (boot *coredStartup) configureUsers() {
	store2 := boot.stores.store2
	secrets := boot.stores.secrets

	// #254 用户系统 + 控制台 SSO：会话账本恒建；文档入库/凭据/主体投影随文档库装配；
	// authentik 声明每次登录发起现读 User.spec.auth.idp（apply 即生效，group→role 表同处）。
	// stand-user-system#3：connector: 形态实时认证桥随文档库装配（cli 通道；缺席=该形态
	// 一律不命中 fail-closed，不影响 secret:/env: 既有形态）。
	connectorAuth := newConnectorAuthBridge(store2, secrets)
	if connectorAuth != nil {
		connectorAuth.managed = boot.stores.managed
		connectorAuth.scheme = boot.scheme
	}
	usersOptions := []usersys.Option{usersys.WithConnectorAuth(connectorAuth)}
	if boot.stores.store != nil {
		usersOptions = append(usersOptions, usersys.WithSessionPersistence(boot.stores.store))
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
	setupSvc := assembleSetup(boot.flags, secrets, boot.apply.applier, store2, &installRuns{rl: boot.workflow.runs})
	if setupSvc != nil {
		setupSvc.ProjectGuide = assembleProjectGuide(boot.flags, boot.scheme, setupSvc, boot.workflow.runs)
		if secrets != nil {
			setupSvc.ProjectGuide.CheckDecision = func(ctx context.Context, kind, address, key string, save bool) error {
				return checkChatDecision(ctx, secrets, kind, address, key, save)
			}
			setupSvc.ProjectGuide.ConfigureSystemOne = func(ctx context.Context, address, key string) error {
				return configureChatSystemOne(ctx, secrets, address, key)
			}
		}
	}

	boot.http.connectorAuth = connectorAuth
	boot.http.usersLedger = usersLedger
	boot.http.usersResolver = usersResolver
	boot.http.authn = authn
	boot.http.authnCfg = authnCfg
	boot.http.setupSvc = setupSvc
}

func (boot *coredStartup) configureChat() error {
	fl := boot.flags
	store2 := boot.stores.store2

	// issue #236 内置会话：独立部署（无 dsh 宿主）时首页对话框/会话屏的真实通路。
	chatSvc := assembleSessionChat(fl, store2, boot.stores.secrets)
	chatSvc.Schemes = true
	if boot.http.setupSvc != nil {
		chatSvc.DefaultAgentRef = boot.http.setupSvc.DefaultAgentRef
	}
	chatSvc.Index = boot.stores.ctxIndex
	chatSvc.RefreshChatSessionIndex() // 会话索引派生：已加载对话会话进入 context.find（保存时增量跟随）
	// 只读工具执行面（2026-12-25 接线）：ChatMode.tools 声明 ∩ 进程内读面支持才下发 LLM
	//（context.find/run.read/event.read/log.read/provider.read/secret.status——chat 档零执行不变）。
	chatTools := assembleChatTools(boot.stores)
	if chatSvc.Dir != "" {
		chatTools.workspaceRoot = filepath.Join(chatSvc.Dir, "workspaces")
	}
	chatSvc.ChatTools = chatTools
	chatSvc.JudgeMode = chatModeSystemOne(boot.core.systemOne, boot.stores.secrets)
	if boot.apply.designDocs != nil && store2 != nil {
		chatSvc.ReferenceReply = jevReferenceReply(store2, boot.apply.designDocs)
	}
	// 智能体提问持久账（人机协同 → 智能体提问；--questions-dir 装配，缺省=--ops-db 同目录）。
	var questionsStore *agentquestions.Store
	if questionsDir := boot.http.questionsDir; questionsDir != "" {
		questionsStore = agentquestions.New(questionsDir)
		// 人机协同透传（human-collab.md §4 缺口收口——2026-12-17 用户令）：智能体提问挂起登记
		// 自产 AgentQuestionAsked 进总线（route notification/*——声明面 registry 注册随行），
		// 送达会话 bind 用户/任务属主；bus 在此之前已装配（L254）。类型注册闸门前置——
		// 未注册即不发布；发布失败不阻断记账（事件是通知不是事实，human-collab.md §3.5）。
		questionsStore.OnPending = func(rec *agentquestions.Record) {
			if boot.scheme == nil || boot.core.bus == nil {
				return
			}
			et, err := boot.scheme.LookupEventType(schemelib.EventTypeAgentQuestionAsked)
			if err != nil {
				return // 未注册不发布（注册表是引擎内部源的唯一开关）
			}
			evt := eventbus.Event{
				Type: schemelib.EventTypeAgentQuestionAsked, Source: "core",
				Involved: "AgentQuestion/" + rec.CallID,
				DedupKey: "agent-question:" + rec.CallID,
				Level:    et.DefaultLevel,
			}
			_ = boot.core.bus.Publish(&evt)
		}
	}
	// connector 答案投递器的两个装配句柄（connector_questions.go 消费）：
	// 文档库=ConnectorOps spec.config.binary 现读源（repo=repository.Repository 本体）；
	// 账=MarkResumed 回写目标。
	assembledDocsRepo = boot.stores.repo
	assembledQuestionsStore = questionsStore

	boot.http.chatSvc = chatSvc
	boot.http.questionsStore = questionsStore
	boot.initSurfaces()
	return nil
}

func (boot *coredStartup) bindChatServices() error {
	var err error
	fl := boot.flags
	sch := boot.scheme
	applier := boot.apply.applier
	chatSvc := boot.http.chatSvc

	var mediaStore *docmedia.Store
	if *fl.MediaRoot != "" {
		mediaStore, err = docmedia.Open(*fl.MediaRoot)
		if err != nil {
			return fmt.Errorf("cored: open media store: %w", err)
		}
		boot.onClose(func() { _ = mediaStore.Close() })
		if source, ok := boot.stores.repo.(docimport.Documents); ok && applier != nil {
			staging := filepath.Join(*fl.MediaRoot, "incoming")
			if err := os.MkdirAll(staging, 0o700); err != nil {
				return fmt.Errorf("cored: open document upload staging: %w", err)
			}
			service := &docimport.Service{Documents: source, Media: mediaStore}
			if boot.bridges.documentSecrets != nil {
				service.Secrets = boot.bridges.documentSecrets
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
		chatSvc.AttachIntake(intake.NewEngine(sch, boot.stores.store2, applier, nil))
	}
	// Ordinary task submission follows the installed Scheme and the approved one-shot rule.
	if ep, okPub := boot.apply.publisher.(*eventpub.Publisher); okPub && ep != nil {
		chatBridge := newChatTaskBridge(ep, sch, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		if chatBridge != nil {
			chatBridge.runs = boot.workflow.runs
			chatBridge.repo = boot.stores.repo
		}
		chatSvc.AttachChatTaskPublisher(chatBridge)
		chatSvc.AttachBugReportPublisher(chatBridge)
	}
	// R17 chat 直触发 workflow：点名命令「跑个workflow <名>」→ manual 同源 StartRunOutcome
	// （桥变量在 runs 构建前声明；此处挂接，runs 构建后回填 .runs——构造序解环）。
	chatSvc.AttachChatWorkflowRunner(boot.workflow.chatWfBridge)

	boot.http.mediaStore = mediaStore
	return nil
}

func (boot *coredStartup) baseOptions(ctx context.Context, restart func(string) error) []apiserver.Option {
	secrets := boot.stores.secrets
	cliBridge := boot.bridges.cliBridge
	connectorAuth := boot.http.connectorAuth

	opts := apiserverOpts(boot.sources.metricsFace, secrets, boot.stores.store, boot.apply.dispLog, boot.apply.approvalSync, boot.apply.designDocs)
	if secrets != nil {
		opts = append(opts, apiserver.WithBuiltinRootSecretResolver(secrets))
	}
	opts = append(opts, apiserver.WithManagedObjects(boot.stores.managed), apiserver.WithInnerDevOpsOverview(innerDevOpsOverview(boot.scheme)))
	if boot.stores.managed != nil {
		opts = append(opts, apiserver.WithUserPortal(userPortalReader(boot.scheme), connectorAuth.ChangePassword))
		opts = append(opts, apiserver.WithUserDirectory(connectorAuth.ReadDirectory))
		opts = append(opts, apiserver.WithLDAPAdmin(connectorAuth.LDAPRoles, connectorAuth.LDAPAdminGroupExists))
	}
	// issue #432 配置保存+自动重启通路：优雅退出闭包在 http server 装配后回填
	// （gracefulRestartExit 前置声明——重启请求到达时 server 已在听；未就绪=诚实报错不盲退）。
	// supervisor 判定走 env（CORE_SYSTEM_RESTART_SUPERVISED——start-cored.sh 导出），
	// 显式探测面缺席=nil。
	opts = append(opts, apiserver.WithSystemRestart(restart, nil))
	// issue #394：受控文件服务白名单根（--asset-root 逗号分隔；缺席=apiserver 出厂根）。
	if roots := parseAssetRoots(*boot.flags.AssetRoot); len(roots) > 0 {
		opts = append(opts, apiserver.WithAssetRoots(roots))
	}
	opts = append(opts, boot.http.certOpts...)
	opts = append(opts, apiserver.WithAuthorizationGrants(boot.workflow.authGrantsShared)) // T-SEC-01b 同实例（闸门判定零双源）
	opts = append(opts, apiserver.WithServiceSpawnFace(boot.bridges.spawnLog))             // service 启动投影面（GET /v1/workflows/service-spawns）
	opts = append(opts, apiserver.WithAgentCLISpawnFace(boot.bridges.cliSpawnLog))         // openai CLI 启动投影面（issue #324——GET /v1/workflows/agent-cli-spawns，登录 URL 随投影可查）
	if cliBridge != nil {
		opts = append(opts, apiserver.WithCLILogin(cliBridge))
	}
	if cliBridge != nil && cliBridge.local != nil {
		opts = append(opts, apiserver.WithSessionLibrary(cliBridge.local.library), apiserver.WithLessonReplay(cliBridge.local.replayLessons), apiserver.WithAgentTerminal(cliBridge.local.openTerminal), apiserver.WithProviderProbe(ctx, cliBridge.local.probeProvider), apiserver.WithModelListCLI(cliBridge.local.listModels))
	}

	return opts
}

func (boot *coredStartup) userRunOptions(opts []apiserver.Option) []apiserver.Option {
	store2 := boot.stores.store2

	// #254 用户系统三面 + 控制台 SSO（文档库挂载才装配；缺席=路由诚实 503）。
	if store2 != nil {
		var userDocs userObjectSource = store2
		if boot.stores.managed != nil {
			userDocs = managedUserObjects{manager: boot.stores.managed}
		}
		opts = append(opts, apiserver.WithUsers(
			boot.http.usersLedger,
			apiserver.NewUsersStore(store2, boot.apply.applier, boot.apply.publisher, boot.scheme),
			userTokenRefsFn(userDocs, boot.http.usersResolver),
			userAccountFn(userDocs),
		))
		opts = append(opts, apiserver.WithAuthentik(boot.http.authn, boot.http.authnCfg))
	}
	// #247 桥端口活性/一致性读面（同端点 bridge 键——巡检/控制台一眼可见 addr 漂移）。
	if boot.bridges.svcBridge != nil {
		opts = append(opts, apiserver.WithServiceSpawnHealth(boot.bridges.svcBridge.BridgeHealth))
	}
	// #182 run 持久投影读面（GET /v1/workflows/runs?source=store 分页全量）：
	// rt_run_records 写穿透+启动装载已有，读面接本口面——内存环只留新代的断源课题补本。
	if boot.stores.rtStore != nil {
		opts = append(opts, apiserver.WithRunRecordStore(boot.stores.rtStore))
	}
	if boot.sources.sessionState != "off" && boot.sources.sessionState != "unregistered" {
		opts = append(opts, apiserver.WithSessionLiveness(boot.sources.liveness))
	}

	return opts
}

func (boot *coredStartup) documentOptions(opts []apiserver.Option) []apiserver.Option {
	// 历史 rv 正文读面（v0.63 rev-content diff 面，§1.40——历史 tab 点行 diff 上一版读半边）
	// 与逐次正文历史清单面（R-DOC-7 规则 4 doc_history 落地面，GET /v1/doc-history）按后端
	// 分立装配：git 后端=rev-content 恒装配（裸库考古，source=git-backend）、doc-history
	// 缺席 503；sqlite 后端=两 face 恒装配
	// （rev-content 数据源=doc_history 逐次账，source=sqlite-doc-history——503 升级为可用）。
	switch src := boot.stores.store2.(type) {
	case *repository.GitRepo:
		opts = append(opts, apiserver.WithRevContent(src))
	case *repository.SQLiteRepo:
		opts = append(opts, apiserver.WithRevContent(src), apiserver.WithDocHistory(src))
	}
	// 上下文读面（v0.65 context P0 数据面 + trace 1:N 追踪——/v1/context/* 与 /v1/trace/*）：
	// 索引=读侧派生内存结构（零 DocType/零入库/零写路径）；挂文档库即装配，face 缺席=503。
	if boot.stores.store2 != nil {
		opts = append(opts, apiserver.WithContextIdx(boot.stores.ctxIndex))
	}
	// connectops {op} 调用面权限门（G-03）：与 apply/publish 同一 *permission.System——
	// 域 ops/<name> × 动作 call 按 Role 对象判定；未注入=face 零值 System 空授权面 fail-closed。
	if boot.apply.permSys != nil {
		opts = append(opts, apiserver.WithPerm(boot.apply.permSys))
	}
	// #456 权限模式四态注入（permission.md 规则 6）：scheme runtime.permission.mode/
	// authLevel 为权威声明面——注入 ops 调用点按 CheckMode 判定并落审计行。缺省 auto+1
	// 时 auto 低敏仍走既有 role 判定零翻转（不放大不翻转），高敏且档>=3 升级 ask。
	if permMode, permAuthLevel, declared := boot.scheme.PermissionModeAndAuthLevel(); declared {
		opts = append(opts, apiserver.WithPermissionMode(permMode, permAuthLevel))
	}
	// #458 围栏①段：connectops/ghissues call 判定挂 workflow scope 收敛解析面
	// （X-Core-Workflow/subject.workflow 形态声明所在 workflow 时 agent.role ∩
	// workflow.scope；nil=解析缺席=无围栏零翻转——手动 run/无上下文面不收窄）。
	if boot.workflow.wfFenceLookup != nil {
		opts = append(opts, apiserver.WithFenceScope(boot.workflow.wfFenceLookup))
	}
	// stream 变更感知（G-02）：注入事件总线=变更即推 patch；缺席=仅 5s 兜底重算（延迟可见）。

	return opts
}

func (boot *coredStartup) serviceOptions(opts []apiserver.Option) []apiserver.Option {
	chatSvc := boot.http.chatSvc

	opts = append(opts, apiserver.WithEventBus(boot.core.bus))
	if boot.http.setupSvc != nil {
		opts = append(opts, apiserver.WithSetup(boot.http.setupSvc)) // /v1/setup/*（issue #221）
	}
	if boot.http.mediaStore != nil {
		opts = append(opts, apiserver.WithDocumentMedia(boot.http.mediaStore))
	}
	if chatSvc != nil {
		opts = append(opts, apiserver.WithSessionChat(chatSvc), apiserver.WithWorkflowAuthoring()) // /v1/chat/*（issue #236）
	}
	// 智能体提问面（人机协同 → 智能体提问，2026-12-17 用户令「这个逻辑一定要走通」）：
	// store=--questions-dir 持久账；token=CORE_SYSTEM_QUESTIONS_TOKEN（机械 webhook 闸）；
	// sink=session 来源续行（sessionchat.AnswerQuestion——既有 messages 链）；
	// answerer=connector 来源续行（webhook reply 拉模式回灌 worker——零新增命令）。
	if boot.http.questionsStore != nil {
		opts = append(opts, apiserver.WithAgentQuestions(boot.http.questionsStore,
			os.Getenv("CORE_SYSTEM_QUESTIONS_TOKEN"), chatSvc, connectorQuestionAnswerer))
	}
	if boot.http.surfaceMgr != nil && boot.http.surfaceBridge != nil {
		opts = append(opts, apiserver.WithSurfaces(boot.http.surfaceMgr, boot.http.surfaceBridge, boot.http.surfaceHostToken))
		opts = append(opts, apiserver.WithBrowserSessions(func() string { return browserCdpEndpointOf(boot.scheme) }, func() string { return browserConnectorOf(boot.scheme) }))
	}
	if boot.core.skillStore != nil {
		opts = append(opts, apiserver.WithSkills(boot.core.skillStore)) // #261 /v1/skills*
	}
	// #255：usage plugin 的只读 invoker 接到 connectops-magpie 注册表（缺省关；
	// 开启后 session-* 才出网，写面 install 不经过此通路）。
	opts = append(opts, apiserver.WithUsagePlugin(newMagpieUsagePlugin()))
	opts = append(opts, apiserver.WithManualRun(boot.workflow.runs))  // 人工触发面（POST /v1/workflows/{name}/runs；runs 恒构造）
	opts = append(opts, apiserver.WithRunMemo(boot.workflow.runMemo)) // #278 计划项编辑→planItems 同轮覆写（重派会话 briefing 读源）
	return opts
}

func (boot *coredStartup) serve(ctx context.Context) error {
	if chat, runs := boot.http.chatSvc, boot.workflow.runs; chat != nil && runs != nil {
		go chat.WatchTasks(ctx, chatTaskNotifications(runs))
	}
	if s, g := boot.http.questionsStore, boot.workflow.diffGen; s != nil && g != nil && g.Repo != nil {
		go s.SummarizePending(ctx, g.QuestionSummary)
	}
	sch := boot.scheme
	bus := boot.core.bus
	tlsLn := boot.http.tlsLn
	if ne := boot.bridges.neBridge; ne != nil {
		go ne.runCollectors(ctx, &eventpub.Publisher{Sch: sch, Bus: bus}, boot.sources.collectorMetrics)
	}

	var gracefulRestartExit func(reason string) error
	opts := boot.baseOptions(ctx, func(reason string) error {
		if gracefulRestartExit == nil {
			return fmt.Errorf("重启通路未就绪（http server 尚未装配）——进程未退，请重试或手动重启")
		}
		return gracefulRestartExit(reason)

	})
	opts = boot.userRunOptions(opts)
	opts = boot.documentOptions(opts)
	opts = boot.serviceOptions(opts)
	if boot.bridges.neBridge != nil {
		opts = append(opts, apiserver.WithDesignLoop(boot.bridges.neBridge.runner))
	}
	opts = append(opts, apiserver.WithDeliveryWorkflow(func(ctx context.Context, obj *repository.Object, system string) workflow.SpecView {
		return boundStageObject(ctx, boot.stores.repo, obj, system)
	}), apiserver.WithLifecycleWorker(ctx), apiserver.WithLifecycleBootstrap(os.Getenv("CORED_LIFECYCLE_BOOTSTRAP_DIR")), apiserver.WithLifecycleRepos(boot.workflow.codeRepoDirs, &providerhealth.Current))
	handler := observeHTTPPanics(apiserver.New(sch, boot.stores.store2, boot.apply.applier, boot.core.drafts, boot.workflow.triggers, boot.workflow.runs, boot.workflow.deliveries, boot.workflow.wakes, boot.apply.publisher, opts...),
		&eventpub.Publisher{Sch: sch, Bus: bus})
	// Register the shared composer and its access checks before consuming any queued messages.
	if err := boot.startFeishuTalk(ctx); err != nil {
		return fmt.Errorf("cored: start ChatBridge: %w", err)
	}
	if b := boot.bridges.cliBridge; b != nil && b.local != nil && b.local.relay != nil {
		handler = b.local.relay.Wrap(handler)
	}
	if b := boot.bridges.neBridge; b != nil && b.designReady != nil {
		close(b.designReady)
	}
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
	go func() { serveErr <- srv.Serve(boot.http.ln) }()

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
	if boot.apply.applier != nil {
		applyState = "on"
	}
	readyTail := ""
	if tlsLn != nil {
		readyTail = " tls=" + tlsLn.Addr().String()
	}
	fmt.Printf("CORED_READY addr=%s scheme_version=%s kinds=%d apply=%s%s\n", boot.http.ln.Addr(), sch.Summary().Version, sch.Summary().KindCount, applyState, readyTail)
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
	maybeAutoStartSelfLoop(sch, bus, boot.sources.liveness, boot.workflow.wakes, func(f string, a ...any) {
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
