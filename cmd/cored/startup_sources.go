package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	apiserver "github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/ghwatch"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/heartbeat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/metricsinfo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/patrol"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/poolstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionliveness"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/timersched"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type startupSources struct {
	collectorMetrics *metricsinfo.Store
	liveness         *sessionliveness.Watchdog
	sessionState     string
	metricsFace      apiserver.MetricsFace
}

func (boot *coredStartup) startWorkflowTimers() {
	sch := boot.scheme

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
		} else if w, werr := ghwatch.New(boot.core.bus, sch, list, cfg, seenPath); werr != nil {
			ghWatchState = "state-error(" + werr.Error() + ")"
		} else {
			w.SetCredential(boot.core.ghResolver) // #329 secretRef → secrets-db 凭据面注入
			ghWatchState = "on(" + w.Interval().String() + " repos=" + strings.Join(cfg.Repos, ",") +
				" label=" + cfg.Label + " seen=" + seenPath + " pollTimeout=" + w.PollBudget().String() + ")"
			ghCtx, cancelGhWatch := context.WithCancel(context.Background())
			boot.onClose(cancelGhWatch)
			go w.Run(ghCtx, func(f string, a ...any) {
				fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
			})
		}
	}
	// Workflow timer 调度源（issue #171）：spec.triggers.timer enabled+interval 声明 →
	// 到点定向启动 timer 来源 run（直投 RunSink——不经 dispatch 表，#173 表序 shadowing
	// 零依赖；关断纪律与 patrol/ghwatch 同范式：无声明/无挂接=off，stderr 锚可见不静默）。
	timerState := "off（repo/runs 未挂接）"
	if boot.stores.repo != nil && boot.workflow.runs != nil {
		tsched := timersched.New(boot.stores.repo, boot.workflow.runs, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
		// issue #264：last/next 入库续接（重启不丢节律）+ 每轮到点落触发留痕（受理/
		// 跳过原因可区分）+ 逾期 Escalate。状态/留痕挂在既有运行态存储上，零新文件。
		tsched.SetStateStore(boot.stores.rtStore)
		tsched.SetTriggerSink(boot.workflow.triggers)
		tsched.SetEscalator(boot.core.bus)
		tsched.SetRunStore(boot.stores.rtStore) // #263 定时轮×在途批互斥（同 workflow 非终态 run / 在途批父在场=本轮让路，info 事件可见跳过）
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
		boot.onClose(cancelTimer)
		go tsched.Run(timerCtx)
		timerState = fmt.Sprintf("on(entries=%d tick=30s)", n)
	}
	fmt.Fprintf(os.Stderr, "cored: workflow timer 调度源=%s（spec.triggers.timer enabled+interval 声明到点启动 timer run——timer 声明不再是纯装饰；cron 形态声明接受按 interval 生效；每轮落 trigger 留痕+逾期 Escalate）\n", timerState)
	fmt.Fprintf(os.Stderr, "cored: gh issue 事件源=%s（scheme runtime.ghIssueWatch；内置轮询 connectops-gh issue-list 自产 GhIssueEvent——外部 gh-watch 服务不再需要）\n", ghWatchState)
}

func (boot *coredStartup) startPatrol() {
	sch := boot.scheme
	bus := boot.core.bus

	// R-DOC-11 运行态文档 bounded 清理钩（T-ENG-02 #1）：启动轮 + 每 6h——DocumentDiff
	// 无界增长（1.6 万条撑爆库实证事故）的最小可用治理面；A 类账本不删。
	docCleanupState := "off（repo 未挂接）"
	if boot.stores.repo != nil {
		docCleanupState = startDocCleanup(boot.stores.repo, sch)
	}
	fmt.Fprintf(os.Stderr, "cored: 文档清理=%s\n", docCleanupState)
	// 池成员状态巡检：scheme runtime.pool.statusCheckInterval 声明周期后，每轮复查到期的
	// 池成员（成员类型的复查实现注册后才复查——concepts/pool.md；模型账号见
	// docs/model-providers.md §池成员状态巡检）；缺省关断零翻转。
	poolProbes := &poolstatus.Registry{}
	if boot.stores.secrets != nil {
		poolProbes.Register(schemelib.KindProvider, modelAccountProbe{secrets: boot.stores.secrets, logf: func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		}})
	}
	poolState := "off（repo 未挂接）"
	if boot.stores.repo != nil {
		poolCtx, cancelPool := context.WithCancel(context.Background())
		boot.onClose(cancelPool)
		poolState = startPoolStatusCheck(poolCtx, boot.stores.repo, sch, poolProbes, func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...)
		})
	}
	fmt.Fprintf(os.Stderr, "cored: 池成员巡检=%s（scheme runtime.pool.statusCheckInterval；off=未声明或为 0，观察只随真实调用更新；on=每轮复查已注册复查实现的到期池成员，周期热刷新）\n", poolState)
	patrolState := "off"
	patrolTicker := patrol.New(bus, sch, *boot.flags.ReconcileInterval)
	// #446：patrol 探活读面注入运维域 nodeExecute 工具集（闭包现读——enabled/interval 惰性取值）。
	setOpsPatrolProbe(func() (bool, time.Duration) { return patrolTicker.Enabled(), patrolTicker.Interval() })
	if patrolTicker.Enabled() {
		patrolState = "on(" + patrolTicker.Interval().String() + ")"
		patrolCtx, cancelPatrol := context.WithCancel(context.Background())
		boot.onClose(cancelPatrol)
		go patrolTicker.Run(patrolCtx)
	} else if *boot.flags.ReconcileInterval > 0 {
		patrolState = "unregistered" // interval>0 但类型未注册：闸门前置不启动（缺口可见）
	}
	fmt.Fprintf(os.Stderr, "cored: 触发骨架已按 dispatch 表接线（行数=%d 订阅集合=%v owner解析=v0.13 决策面=/v1/triggers/resolve 执行投影=v0.14 workflow触发面=已接线 对账run投影=/v1/workflows/runs builtin注册表=6项（相位词汇映射已落设计 v0.19）notification送达面=已接线 送达投影=/v1/notifications/deliveries agent唤醒面=已接线 唤醒投影=/v1/agents/wakes 真实出站=%s 派发执行余量=相位推进器（声明面已完备） 事件发布面=v0.20（注入与引擎内部事件同管线零旁路——event.md 规则 8） ApprovalNeeded 自产=v0.21（人审档拒绝路径引擎内部源——event.md 规则 9） 定时巡检源=v0.22（ReconcileTick 自产——event.md 规则 10））\n",
		len(sch.Spec.Dispatch), boot.workflow.triggers.State().Types, boot.workflow.outboundState)
	fmt.Fprintf(os.Stderr, "cored: 定时巡检源=%s（--reconcile-interval；on=到点自产 ReconcileTick source=core 轮点即原因 route=workflows/core-workflow；unregistered=Scheme 未注册该类型——注册表闸门前置）\n", patrolState)
	// 预备器巡检闭环（issue #34，patrol 装配第二半）：到点汇总 runs 失败/挂起 + inbox 积压 +
	// watchdog 日志 → [auto-audit] issue 草稿（经既有 gh ops issue-create 通道）+ 可选
	// GhIssueEvent 预备批次事件。缺省 interval=0 关断、dry-run 草稿、事件 off——零误触发面。
	autoAuditState := setupAutoAuditPatrol(boot.flags, bus, boot.stores.store, boot.workflow.runs)
	fmt.Fprintf(os.Stderr, "cored: 预备器巡检闭环=%s（--auto-audit-interval；off=缺省零草稿零事件；on=每轮三类样本汇总→[auto-audit] needs-triage issue 草稿（--auto-audit-dry-run=true 不写 GitHub）+48h 同签名去重（seen 落部署侧绝对路径）+单轮上限 --auto-audit-max；实际发送与批次事件须显式关 dry-run 并开 --auto-audit-publish）\n", autoAuditState)
	// 底层心跳事件源（BUG-010 第一段，event.md 规则 18 引擎内部源第七段）：装配层定时器
	// 到点自产 Heartbeat 进总线（patrol 同款装配范式；--heartbeat-interval / env
	// CORE_SYSTEM_HEARTBEAT_INTERVAL 显式开启，缺省关断零事件不改行为面）。注册表闸门前置；
	// route=dead-letter 零分发（scheme.dispatch 表行）；level=注册表缺省投影 debug——rule 1b
	// 只进内存队列不入归档（visibility=default-hidden 的双保险——默认流/报告/侦察天然不可见）。
	heartbeatState := "off"
	heartbeatTicker := heartbeat.New(bus, sch, *boot.flags.HeartbeatInterval)
	if heartbeatTicker.Enabled() {
		heartbeatState = "on(" + heartbeatTicker.Interval().String() + ")"
		hbCtx, cancelHeartbeat := context.WithCancel(context.Background())
		boot.onClose(cancelHeartbeat)
		go heartbeatTicker.Run(hbCtx)
	} else if *boot.flags.HeartbeatInterval > 0 {
		heartbeatState = "unregistered" // interval>0 但类型未注册：闸门前置不启动（缺口可见）
	}
	fmt.Fprintf(os.Stderr, "cored: 底层心跳源=%s（--heartbeat-interval / CORE_SYSTEM_HEARTBEAT_INTERVAL；on=到点自产 Heartbeat source=core involved=自身 dedup=heartbeat:<subject>:<轮点> route=dead-letter 零分发；unregistered=Scheme 未注册该类型——注册表闸门前置；off=关断零事件缺省不改行为面）\n", heartbeatState)
}

func (boot *coredStartup) startSessionWatch() {
	sch := boot.scheme
	runs := boot.workflow.runs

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
		// 每轮读取最新 Scheme。只在明确配置正数天数后清理。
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
				// opt-44：顺带归档终态 run（默认永久保留，仅显式声明正数时清理）。
				gov := sch.RunGovernance() // 每轮现读——sch.Replace 热刷新下一轮生效（#270）
				sweepApply = gov.SweepApply
				if days := gov.SweepArchiveDays; days > 0 && days <= int((1<<63-1)/(24*time.Hour)) {
					if n, aerr := rl.ArchiveTerminalRuns(time.Duration(days) * 24 * time.Hour); aerr == nil && n > 0 {
						fmt.Fprintf(os.Stderr, "cored: run 归档 已删终态行=%d（早于 %d 天）\n", n, days)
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
	liveness, sessionState := setupSessionWatchdog(boot.stores.store, boot.core.bus, sch, *boot.flags.SessionWatchInterval, *boot.flags.StallThreshold, *boot.flags.HealRetryLimit, *boot.flags.SelfHealWord)
	// #148 spawn 即登记：watchdog 装配后回接 service 桥——spawn 回执到手即向活性账登记
	// 会话锚（执行期 corectl sessions 可见、前端按 run+node 查锚可读转录）；缺席=noop。
	bindServiceSessionAnchor(boot.bridges.svcBridge, liveness)
	// 通知门链装配锚（v0.35 KI-001 通知段——探针机读判别器）：门恒挂接（修复非选项——
	// apply 写入不触发用户通知）；dedup/minLevel 部署侧可调（<=0/空=关断形态）。
	minLevelWord := *boot.flags.NotifyMinLevel
	if minLevelWord == "" {
		minLevelWord = "off"
	}
	fmt.Fprintf(os.Stderr, "cored: 通知门链=on（阶段门=相位终态——人注意终态族 ApprovalNeeded|Escalate|HeartbeatLost|SessionStalled 恒放行（v0.54 KI-003 收编）∧其余事件须 involved owner 当前 run 相位终态背书；apply 写入不触发用户通知；dedup 窗口=%s minLevel=%s；gated|filtered|deduped 三计数=/v1/notifications/deliveries 可查询）\n",
		*boot.flags.NotifyDedupWindow, minLevelWord)

	boot.sources.liveness = liveness
	boot.sources.sessionState = sessionState
}

func (boot *coredStartup) startMonitoring(ctx context.Context) error {
	sch := boot.scheme
	store := boot.stores.store
	bus := boot.core.bus

	// connector watch 事件桥（v0.30 引擎内部源第三段，event.md 规则 12）：装配层枚举注册表
	// 内 Watch 契约驱动（connectors.Providers——依赖方向不反转：驱动住连接器仓经契约层注册，
	// cored 只消费契约通道），把驱动侧外部变化通道桥接进总线（source 服务侧判定恒 connector；
	// 类型注册闸门前置；level=注册表缺省投影；dedupKey=驱动侧原因声明）。旗标关断（缺省）
	// =零驱动零事件，缺省不改行为面；watch 事件落 run 同轮即轮（workflow.md 规则 15 v0.30
	// 段——轮面驱动源集合扩展，零新开关）。
	innerDevOpsCtx, stopInnerDevOps := context.WithCancel(ctx)
	boot.onClose(stopInnerDevOps)
	if cli := boot.bridges.cliBridge; cli != nil {
		go cli.local.monitorWorkspaces(innerDevOpsCtx)
	}
	var innerDevOpsSecrets secretResolver
	if boot.stores.secrets != nil {
		innerDevOpsSecrets = boot.stores.secrets
	}
	if store != nil {
		go runInnerDevOpsMonitor(innerDevOpsCtx, sch, bus, store, innerDevOpsSecrets)
	} else {
		go runInnerDevOpsMonitor(innerDevOpsCtx, sch, bus, nil, innerDevOpsSecrets)
	}
	watchState := startWatchSource(*boot.flags.WatchSource, bus, sch)
	fmt.Fprintf(os.Stderr, "cored: watch 源=%s（--watch-source；on=装配层 watch 桥驱动 Watch 契约通道自产 ExternalChanged source=connector dedupKey=驱动侧原因——event.md 规则 12；no-driver=已开启但注册表无 Watch 契约驱动；unregistered=Scheme 未注册该类型——注册表闸门前置；off=关断零事件缺省不改行为面）\n", watchState)
	// metrics 阈值事件桥（v0.31 引擎内部源第四段，event.md 规则 13）+ MetricsInfo 数据面
	// （#141 devops 自观测恒定在线）：数据面=进程内样本库（store/queries 投影，可丢弃可重建）
	// + cored 自观测探针（六指标：进程活性/uptime、/proc 资源/事件归档异常计数），样本进既有
	// 样本库、读面 /v1/metrics 恒非空；信号面=阈值桥（契约不变）——解耦口径：数据面零信号面
	// 依赖，信号面不持数据面，装配层持两者经样本通道适配。旗标关断（缺省）=零阈值事件不改
	// 行为面；events.<type> 窗口采样器随旗标。阈值声明面=文档库 WorkService.observation.metrics
	// 告警面（v0.33 随行件：判定谓词落声明面——服务侧桥只判定不发明；逐对象 involved=
	// WorkService/<name> 源级绑定锚）。metrics 事件落 run 同轮即轮（workflow.md 规则 15）。
	metricsState, metricsPlaneState, metricsStore, metricsFace, metricsErr := startMetricsPlane(*boot.flags.MetricsSource, *boot.flags.MetricsWindow, bus, sch, boot.stores.repo, store)
	if metricsErr != nil {
		return metricsErr
	}
	fmt.Fprintf(os.Stderr, "cored: metrics 阈值源=%s（--metrics-source；on(n)=装配层阈值桥数据面样本通道自产 MetricThreshold source=metrics dedupKey=<metric>:<window>，n=绑定数——event.md 规则 13；on(0)=装配期零绑定合法等待态（v0.47 热重绑——apply 入库即激活，no-source 终态退场）；unregistered=Scheme 未注册该类型——注册表闸门前置；off=关断零事件缺省不改行为面）\n", metricsState)
	fmt.Fprintf(os.Stderr, "cored: metrics 数据面=%s（#141 恒定在线；on=MetricsInfo store/queries 投影+cored 自观测探针 devops 六指标（进程活性/uptime、/proc 资源/事件归档异常计数）——首轮即产，/v1/metrics 可查，数据面零信号面依赖；off=--metrics-window<=0 显式关断）\n", metricsPlaneState)

	boot.sources.metricsFace = metricsFace
	boot.sources.collectorMetrics = metricsStore
	return nil
}

func (boot *coredStartup) startAdvancer() error {
	advancer := boot.workflow.advancer

	// run 相位异步推进器（v0.26）：构建已提前（事件轮挂接须先于订阅主干），此处只做
	// 定时轮启动与 stderr 装配锚报告。事件轮（v0.29）已随总闸在挂接点生效。
	advanceState := "off"
	if advancer.Enabled() {
		advanceState = "on(" + advancer.Interval().String() + ")"
		advCtx, cancelAdvance := context.WithCancel(context.Background())
		boot.onClose(cancelAdvance)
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
			if failed := boot.workflow.runs.SuspendedStallSweepTick(); len(failed) > 0 {
				fmt.Fprintf(os.Stderr, "cored: 挂起停滞收口轮=%v（探测纠正不了/纠正后仍停滞——失败终态+父 join）\n", failed)
			}
		}
	}()
	fmt.Fprintf(os.Stderr, "cored: 挂起停滞探测闸=on（suspended 停滞超阈值无进度反馈→stall-probe 主动纠正 respawn→skip→纠正不了=fail；阈值缺省 30m——2026-12-09 用户裁定）\n")
	fmt.Fprintf(os.Stderr, "cored: run 推进器=%s（--advance-interval；on=每轮单步查表推进——落闸锚挂起/落终点锚终态/序列尾零动作停；off=关断缺省不改行为面，受理首步同步推进不受影响；事件轮=v0.29 引擎内部源落 run 同轮全量推进（巡检轮与推进轮合一——总闸同闸不旁路，source=core 三重闸））\n", advanceState)
	brakesState := "off"
	if *boot.flags.BrakesFlag {
		brakesState = "on(" + boot.workflow.brakesResolverState + ")"
	}
	fmt.Fprintf(os.Stderr, "cored: 刹车闸=%s（--brakes；on=受理路径冷却门（同锚同 involved cooldown 窗口内触发不落 run——braked 计数可见；跨 involved 不互踩）+推进轮变更上限（每轮每锚 run 相位变更数受生效刹车值约束——capped 计数可见，超限本轮零动作下轮续推）——workflow.md 规则 17；刹车值=spec.brakes 声明收紧，宽松方向钳回强制默认（可收紧不可关闭）；off=关断零刹车缺省不改行为面）\n", brakesState)
	// 观察面（issue #54）：规则开关判定面与派发别名消解的装配态如实上 stderr——
	// disabled 计数另见 GET /v1/workflows/runs；apply 热替换即生效（闭包现读 scheme/文档库）。
	enabledRulesState := "off（未挂文档库——规则开关判定面缺席，既有行为面零翻转）"
	if boot.workflow.runOpts.EnabledRules != nil {
		enabledRulesState = "on（v0.58b：按 workflow 锚读文档库 Workflow 对象 spec.enabled——系统层 override 优先→global 本体→零对象缺省启用；enabled=false 锚=触发留痕在/run 不落，disabled 计数见 GET /v1/workflows/runs）"
	}
	fmt.Fprintf(os.Stderr, "cored: 规则开关判定面=%s\n", enabledRulesState)
	aliasState := "off（scheme 未声明 runtime.workflows.aliases——对账锚 core-workflow 旧形态零翻转）"
	if len(boot.scheme.WorkflowAliases()) > 0 {
		aliasState = "on（对账锚 owner-workflow→core-workflow 按 scheme aliases 映射到标准名—— 入口边与 enabled 判定锚落 developer-loop 本体）"
	}
	fmt.Fprintf(os.Stderr, "cored: 派发别名消解=%s\n", aliasState)
	fmt.Fprintf(os.Stderr, "cored: 判决文档生成面=%s（ops_core_inner_agent）\n", boot.workflow.diffAgentState)
	fmt.Fprintf(os.Stderr, "cored: 内置轻量agent面=%s（润滑剂——executor=inner 低智商节点引擎内直调 LLM）\n", boot.workflow.innerAgentState)
	fmt.Fprintf(os.Stderr, "cored: 对象声明表投影=%s（对象 spec 解析 v0.27 表投影+v0.28 相位投影与迁移判定接线——object 源 run 相位/声明表按文档库 spec 投影，声明了 phases 的对象参与既有表驱动判定；未声明 phases=零投影既有行为面不变）\n", boot.workflow.objSpecState)
	if boot.core.draftOpts != nil {
		restored, skipped, err := boot.core.drafts.Restore()
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "cored: 草稿恢复 restored=%d skipped=%d（--ops-db 持久化部署，draft 表）\n", restored, skipped)
	}

	return nil
}
