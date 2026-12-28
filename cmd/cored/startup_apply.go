package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	apiserver "github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lessongap"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type startupApply struct {
	designDocs   *docrepo.Set
	permSys      *permission.System
	applier      apiserver.Applier
	engine       *apply.Engine
	dispLog      *flowbind.DispatchLog
	approvalSync *flowbind.SyncApprovals
	publisher    apiserver.PublisherFace
}

func (boot *coredStartup) openDesignDocs() error {
	var err error

	// 设计文档面（v0.52 能力 A——cored-bridge.md §2.4）：--design-repo 注册白名单仓（读面=
	// git HEAD 权威），写面引擎随 --allow-apply 装配（白名单→R-PUB-1 lint→乐观锁 baseSha 三检查
	// +权限准入 + git commit 本地落盘不 push）。缺省不注册=面缺席 503（读/写同口径）。
	var designDocs *docrepo.Set
	db, stored := boot.stores.repo.(*repository.SQLiteRepo)
	if len(boot.flags.DesignRepos) > 0 || stored {
		designDocs, err = docrepo.NewSet(boot.flags.DesignRepos...)
		if err != nil {
			return err
		}
		if stored {
			files, err := apiserver.BuiltinFiles()
			if err != nil {
				return err
			}
			if err = designDocs.MountBuiltins(db, files); err != nil {
				return err
			}
		}
		// 内部 DB 文档库（--design-docs-internal）跳过 R-PUB-1 lint：内网域名/IP/部署路径
		// 是内部文档合法内容，无公开暴露面可保护（agent.inner/k8s/sybran 等实例）。
		designDocs.SetPublicLint(!*boot.flags.DesignDocsInternal)
		designDocs.SetHierarchyDepth(func() int { return boot.scheme.TreeLimits().DocMaxDepth })
		fmt.Fprintf(os.Stderr, "cored: 设计文档面=on(%d:%s)（--design-repo；读面权威=git HEAD 零缓存，写面=%s——白名单 .md→%s→乐观锁 baseSha 三检查+权限准入 core/design-docs+git commit 本地落盘不 push；草稿=与对象草稿同一缓存 kind=DesignDoc——能力 A，cored-bridge.md §2.4）\n",
			len(designDocs.Names()), strings.Join(designDocs.Names(), ","),
			map[bool]string{true: "on（引擎随 --allow-apply 装配）", false: "off（写路由 405——引擎未装配）"}[*boot.flags.AllowApply],
			map[bool]string{true: "R-PUB-1 lint", false: "内部库跳过 R-PUB-1 lint（--design-docs-internal）"}[!*boot.flags.DesignDocsInternal])
		// #200 索引扩源：--design-repo 不只喂 /v1/design-docs 读面，rule/**、concepts/**、
		// systems/**/docs/** markdown 同时并入 RAG 索引（kind=Doc，scope=design/<repo>）——
		// rule_eng.md R-ENG-7「≤800 行」由此进 agent 上下文装配 Rules 段与关键词检索。
		readWorkflowDesign := workflowDesignReader(func(run workflow.RunRecord) (string, error) {
			return workflowDesignInput(boot.scheme, designDocs, workflowDesignParent(run, boot.workflow.runs.RunOf))
		})
		boot.workflow.workflowDesignSource.Store(&readWorkflowDesign)
		withBundled := apiserver.WithBundledDesignDocs(designDocs)
		boot.workflow.workDocSource.Store(&withBundled)
		attachDesignIndex(boot.stores.ctxIndex, designDocs)
		// #335 缺口 1 记忆降权对账面：读面就绪即挂接（不依赖 --allow-apply），合入规则文档的
		// rule-gap lesson 在下一次上下文装配自动降权。
		if boot.bridges.asm != nil {
			for _, name := range designDocs.Names() {
				if _, err := designDocs.Read(name, lessongap.DefaultTargetDoc); err == nil {
					boot.bridges.asm.SetLessonDocReader(name, designDocs)
					break
				}
			}
		}
	}
	// #218 代码索引扩源（2026-12-01 用户令「针对代码模块 ref 到代码文件的建议系统」）：
	// --code-repo name=path 热点源码（git 近 30 天 touched ∪ 上限 300 文件，>800 行跳过）
	// 并入 RAG 索引（kind=Doc scope=code/<repo>，keywords=路径+符号+包名，digest=包+头注释）。
	// find?q=<符号> 直查；装配 packCache 给 code ref。缺席=零条（不编造）。
	if len(boot.flags.DesignRepos) > 0 || len(boot.flags.CodeRepos) > 0 {
		total := 0
		var names []string
		for _, spec := range boot.flags.CodeRepos {
			eq := strings.Index(spec, "=")
			if eq <= 0 {
				continue
			}
			name, path := spec[:eq], spec[eq+1:]
			n, err := boot.stores.ctxIndex.BuildCodeDocs(name, path, 300)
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

	boot.apply.designDocs = designDocs
	return nil
}

func (boot *coredStartup) loadPermissions(ctx context.Context) error {
	repo := boot.stores.repo

	// 权限对象装载（v0.9 对象准入）：Role/Group 文档对象是授权面唯一来源——
	// 主体断言的 role 名必须对上 global/roles、global/groups 里的对象才产生权限。
	// 启动装载=权威快照（失败=拒绝启动，授权面宁拒不降级）；其后事件驱动热装载（见下）。
	perm := &permission.System{}
	boot.apply.permSys = perm
	objs, err := permDocs(ctx, repo)
	if err != nil {
		return err
	}
	if err := perm.LoadObjects(objs); err != nil {
		return fmt.Errorf("权限对象装载失败（授权面宁拒不降级）: %w", err)
	}
	boot.workflow.runtimeDocPermission.Store(perm)
	if boot.bridges.neBridge != nil {
		boot.bridges.neBridge.runtimePermission.Store(perm)
	}
	snap := perm.Snapshot()
	fmt.Fprintf(os.Stderr, "cored: 权限对象装载 roles=%d groups=%d gen=%d（global/roles、global/groups）\n",
		len(snap.Roles), len(snap.Groups), snap.Gen)

	// 热装载（v0.10 免重启）：repository.Watch 变更信号（轮询 HEAD）→ 重投影 → 快照整体替换。
	// 失败语义（declared，cored-bridge.md §1）：保旧快照 + stderr 告警 + 定时重试自愈；
	// 不半装载、不打死运行中授权面（投影读与写面串行队列不互斥，暂态撕读/坏对象都不放大为停摆）。
	runCtx, cancelWatch := context.WithCancel(context.Background())
	boot.onClose(cancelWatch)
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
	if boot.bridges.svcBridge != nil && repo != nil {
		permSnap := perm
		boot.bridges.svcBridge.SetFenceCheck(func(run workflow.RunRecord, node workflow.NodeView) (bool, string) {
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

	return nil
}

func (boot *coredStartup) wireApplyEngine(ctx context.Context) {
	sch := boot.scheme
	store := boot.stores.store
	repo := boot.stores.repo
	bus := boot.core.bus

	// 主体（v0.9 请求级）：HTTP 写面按请求解析（subject 字段/X-Core-Subject 头，匿名=照判拒绝）；
	// 进程级本地信任退化为引擎缺省 fallback（程序化调用，如 bootstrap/工作流自写）。
	engine := &apply.Engine{
		Sch: sch, Repo: repo, Bus: bus, Ops: store, Drafts: boot.core.drafts,
		Perm:             boot.apply.permSys,
		Subject:          permission.Subject{User: "cored:local", Roles: []string{permission.DefaultAdmin}},
		RequiresResolver: connectOpsRequireResolver(repo),
		// #406 auth 型依赖探活（enable preflight）——部署侧秘密库解析面注入；缺席=auth
		// 依赖提示不阻塞（缺口可见）。
		SecretResolve: secretResolveOf(boot.stores.secrets),
		// design 先行闸读面（issue #277 三批②）：--design-repo 装配的 Set 即清单源；
		// 缺席（未注册设计仓）=闸缺席零翻转。
		DesignDocs: apiserver.WithBundledDesignDocs(boot.apply.designDocs),
	}
	boot.apply.applier = engine
	boot.apply.engine = engine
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
	for _, kind := range sessionpolicy.Kinds() {
		engine.SetSpecSemantics(kind, sessionpolicy.Validator(repo, kind))
	}
	engine.SetSpecSemantics(schemelib.KindConnectorOps, opsIfaceConnectorAdmit(repo))
	engine.SetSpecSemantics(schemelib.KindServiceDesc, func(raw []byte) error {
		if err := opsIfaceServiceAdmit(repo)(raw); err != nil {
			return err
		}
		return lifecycle.SystemTreeValidator(func() (map[string]string, map[string]bool, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			rows, err := repo.List(ctx, schemelib.KindServiceDesc, "")
			if err != nil {
				return nil, nil, err
			}
			parents := map[string]string{}
			registered := map[string]bool{}
			for _, o := range rows {
				if o == nil || o.Kind != schemelib.KindServiceDesc || o.Name == "" {
					continue
				}
				registered[o.Name] = true
				parents[o.Name] = lifecycle.ServiceParent(o.Content)
			}
			return parents, registered, nil
		}, sch.TreeLimits().SystemMaxDepth)(raw)
	})
	engine.ExpandWorkflow = workflow.ExpandNodeRefs
	engine.PreviewWorkflow = func(raw []byte, works []*repository.Object) error {
		if err := lifecycle.CheckWorkflowOwner(context.Background(), repo, raw); err != nil {
			return err
		}
		if err := workflow.ValidateDecl(raw, sch); err != nil {
			return err
		}
		if err := workflow.ValidateRefCycle(raw, workflowDocLookup(repo)); err != nil {
			return err
		}
		if err := previewWorkflowBindings(raw, sch, workPreview{repo, works}); err != nil {
			return err
		}
		return opsIfaceWorkflowAdmit(repo)(raw)
	}
	engine.SetSpecSemantics(schemelib.KindWorkflow, func(raw []byte) error { return engine.PreviewWorkflow(raw, nil) })
	// workflow 执行模型绑定面（v0.49 R-7，workflow-runtime.md §11.1——apply 即实现骨架）：
	// 写面开启时装配（绑定物化=一次普通 apply，同闸门同审计零旁路）。存量枚举=初值
	// （metrics 阈值桥 v0.47 同款范式）+ SystemChannel×Workflow 订阅热路径（积压合并一次
	// 枚举装到最新面；失败=保旧面+stderr 告警+下次 apply 重试自愈）。所有面=只写
	// origin=workflow-bind 标注对象，人/agent 实现零盲写。
	// 派单受理投影（v0.50 R-8，§11.2 启动形态首段）：一次真实物化动作（created|updated）
	// 即一条 apply-workflow 锚派单受理（autoLevel=ask 数据面在册；noop/skipped 不派单）。
	// #170 C3：system 安装翻译器（ServiceDesc=安装清单）——启动即把 declared
	// defaultWorkflows 物化为 Workflow 对象、system domains/scope 注册进运行时注册表。
	// 必须早于 flowbind 存量枚举，后续 materializer 才能看到新物化对象；失败=跳过并
	// stderr 可见（单 system 不阻塞启动）。
	docsRootForTranslate := strings.TrimSpace(*boot.flags.DocsRoot)
	if docsRootForTranslate == "" {
		docsRootForTranslate = os.Getenv("CORE_DOCS_ROOT")
	}
	tRep := translateSystemImports(ctx, repo, engine, sch, instanceRootOf(docsRootForTranslate))
	if len(tRep.Skipped) > 0 {
		fmt.Fprintf(os.Stderr, "cored: system 安装翻译跳过 %d 项: %s\n", len(tRep.Skipped), strings.Join(tRep.Skipped, "; "))
	}
	fmt.Fprintf(os.Stderr, "cored: system 安装翻译=on(systems=%d scopes=%d workflows=%d)（#170 C3：system.yaml defaultWorkflows→Workflow 对象物化；domains→Scope 注册表）\n", tRep.Systems, tRep.Scopes, tRep.Workflows)
	boot.apply.dispLog = flowbind.NewDispatchLog(&flowbind.DispatchOptions{Store: boot.stores.rtStore}) // 派单投影写穿透+恢复（G-01）
	flowMat := &flowbind.Materializer{Repo: repo, Apply: engine, Dispatch: boot.apply.dispLog}
	// 派单 ask 批准动作面（v0.56 R-10——workflow-runtime.md §11.4 第一段）：派单受理同轮
	// 记 pending 批准投影（autoLevel=ask 的派单默认挂批准——ask=Planning 后挂起等批）；
	// 人批/驳回=Apply 判定（fieldManager=workflow:approve|workflow:reject 的 ok 行）→
	// 投影翻转 approved|rejected（审批同步器=apply_log 行集匹配——零新写路径零旁路）。
	// **approved 派单投影 ≠ spawn 已启动**（红线 a：真实启动/执行仍 observe）。
	approvalLog := flowbind.NewApprovalLog(nil)
	boot.apply.approvalSync = &flowbind.SyncApprovals{Log: approvalLog, Channel: approvalChannel,
		Assignee: dispatchAssignee(repo), Resolve: approvalAssigneeResolver(repo)}
	if store != nil {
		// 判定先于派单受理的异步窗口重扫（2026-12-16）：apply_log 权威行集——
		// 新挂起投影当场收敛，杜绝「已批准仍显示待批」幽灵行。
		boot.apply.approvalSync.JudgmentSource = store
	}
	boot.apply.dispLog.Approvals = boot.apply.approvalSync
	boot.workflow.approvalSource.Store(boot.apply.approvalSync)
	fmt.Fprintf(os.Stderr, "cored: 派单批准动作面=on（autoLevel=ask 派单默认挂批准投影——ApprovalNeeded→人批=Apply workflow:approve→approved；审批绑定用户=proposal-proposer→role-holder，通道=%s；spawn 接线=agent-session 域 declared-deferred，真实执行仍 observe）\n", approvalChannel)
	fbCtx, cancelFlowBind := context.WithCancel(context.Background())
	boot.onClose(cancelFlowBind)
	n0, fails0 := flowMat.EnsureAll(ctx)
	for _, f := range fails0 {
		fmt.Fprintf(os.Stderr, "cored: workflow 绑定存量物化失败 %s/%s（保旧面）: %v\n", f.Scope, f.Name, f.Err)
	}
	fmt.Fprintf(os.Stderr, "cored: workflow 绑定=on(%d)（--allow-apply；apply 即实现骨架物化——同名/spec.connector 覆写 ConnectorOps+flow.nodes 节点接线，origin=workflow-bind 所有面；实现代码=apply-workflow agent 余量；存量初值=%d 热路径=SystemChannel×Workflow 订阅）\n", n0, n0)
	fmt.Fprintf(os.Stderr, "cored: workflow 派单=on（agent=apply-workflow autoLevel=ask——骨架物化即派单受理投影 GET /v1/agents/dispatches；受理≠启动，真实启动 deferred——workflow-runtime.md §11.2）\n")
	// 需求提案分流/派单 watcher（v0.51 能力 B，concepts/proposal.md——派单面第二触发源）：
	// SystemChannel×Proposal 订阅——submitted∧高危=ApprovalNeeded 自产（source=core，event.md 规则 15）；
	// submitted∧低危命中 --proposal-auto-approve 清单=引擎自写批准（proposal:auto，granted 行随行）；
	// approved=apply-workflow 派单受理（kind=proposal 行——载荷带提案名/目标/验收，eventId 同源）；
	// rejected 不派单。全部写动作走 apply 引擎同一闸门；批准只产受理投影不启动（红线）。
	autoList := []string{}
	for _, p := range strings.Split(*boot.flags.ProposalAutoApprove, ",") {
		if p = strings.TrimSpace(p); p != "" {
			autoList = append(autoList, p)
		}
	}
	propWatcher := &proposal.Watcher{
		Repo: repo, Apply: engine, Bus: bus, Sch: sch, Dispatch: boot.apply.dispLog,
		Approvals: store, AutoApprove: autoList,
	}
	propCtx, cancelProp := context.WithCancel(context.Background())
	boot.onClose(cancelProp)
	go propWatcher.Start(propCtx, bus,
		func(action string) {
			fmt.Fprintf(os.Stderr, "cored: proposal 分流动作=%s（SystemChannel×Proposal→审批分流/派单受理——concepts/proposal.md）\n", action)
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
		Repo: repo, Runs: boot.workflow.runs, Memo: boot.workflow.runMemo,
		IssueComment: approvaldiff.CommentIssueViaOps,
		Logf:         func(f string, a ...any) { fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...) },
	}
	go bindWatcher.Start(propCtx, bus)
	fmt.Fprintf(os.Stderr, "cored: #345 bind-friddle 裁决执行面=on（SystemChannel×Proposal/bind-friddle-* → 批准派修复 / 驳回回帖）\n")
	go flowMat.Start(fbCtx, bus,
		func(n int) {
			fmt.Fprintf(os.Stderr, "cored: workflow 绑定热路径 n=%d（SystemChannel×Workflow→骨架物化/更新——apply 即实现 §11.1）\n", n)
		},
		func(fails []flowbind.Fail) {
			for _, f := range fails {
				fmt.Fprintf(os.Stderr, "cored: workflow 绑定热路径失败 %s/%s（保旧面+下次 apply 重试自愈）: %v\n", f.Scope, f.Name, f.Err)
			}
		})
}

func (boot *coredStartup) wirePublisher(ctx context.Context) {
	sch := boot.scheme
	store := boot.stores.store
	bus := boot.core.bus
	designDocs := boot.apply.designDocs

	// 事件注入面（v0.20 发布面首段，event.md 规则 8）：与 apply 写面同门控（--allow-apply），
	// 发布权限域与 apply 写权限域分立（publish × events 资源域）；注入走与引擎内部事件
	// 同一条总线主干（去重/订阅派发/event_log 归档零旁路）；source 服务侧判定恒 human。
	boot.apply.publisher = &eventpub.Publisher{Sch: sch, Bus: bus, Perm: boot.apply.permSys, Semantic: boot.core.semanticBus}
	// 设计文档写面引擎（v0.52 能力 A）：写设计文档=permission.md 机读判定（core/design-docs
	// 资源域——scheme.yaml Role 声明词汇 core/*），审计=apply_log 行+SystemChannel 事件。
	if designDocs != nil { // 防御：--design-repo 未注册（Set 为 nil）时零盲调——2026-11-26 实际实证 nil 接收器 panic
		designDocs.BindEngine(&docrepo.Engine{Bus: bus, Ops: store, Perm: boot.apply.permSys, Domain: "core/design-docs"})
		// #335 缺口 1：rule-gap lesson → 文档补全提案面挂接（草稿→apply 由 designAck 策略
		// 收口；目标文档按其实际注册仓现读探测，缺席=零挂接零翻转）。
		gapRepo := ""
		for _, name := range designDocs.Names() {
			if _, err := designDocs.Read(name, lessongap.DefaultTargetDoc); err == nil {
				gapRepo = name
				break
			}
		}
		if gapRepo != "" && boot.bridges.svcBridge != nil {
			boot.bridges.svcBridge.SetLessonGapSink(&lessongap.DraftProposalSink{
				Repo: gapRepo, Docs: designDocs, Drafts: boot.core.drafts,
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
			if boot.stores.store2 != nil && len(segs) >= 3 && segs[0] != "" && segs[1] != "" && segs[2] != "" {
				if _, err := boot.stores.store2.Get(context.Background(), segs[0], segs[1], segs[2]); err != nil {
					if errors.Is(err, repository.ErrNotFound) {
						return workflow.ApprovalInvalid, nil // 等待对象已删除/失效
					}
					return workflow.ApprovalNone, err // 其他读失败=保守不终态
				}
			}
			return workflow.ApprovalNone, nil
		}
		boot.workflow.runs.SetStaleApproval(workflow.StaleApprovalOptions{Get: staleLookup}, func(d workflow.StaleDecision) {
			involved := d.Involved
			if involved == "" {
				involved = "Workflow/builtin/" + d.Workflow
			}
			if _, err := boot.apply.publisher.Publish(eventpub.Request{
				Type: schemelib.EventTypeNeedsHuman, Involved: involved,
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

func previewWorkflowBindings(raw []byte, sch *scheme.Scheme, src sessionpolicy.Reader) error {
	return lifecycle.ValidateWorkflowProfiles(raw, func(profile []byte) error {
		if err := workflow.ValidateDecl(profile, sch); err != nil {
			return err
		}
		specs := workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return profile, true }}
		if v := bindWorkflow(context.Background(), src, specs.ResolveSpec("preview")); v.BindingError != "" {
			return fmt.Errorf("%s", v.BindingError)
		}
		return nil
	})
}
