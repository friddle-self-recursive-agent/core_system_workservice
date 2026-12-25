// flags.go —— cored 旗标段（R-ENG-7 main.go 行数收口纯搬家：旗标声明/校验/scheme 自检
// ——零语义变化；声明与缺省注记原词迁移，校验与自检改为 fl.* 字段同值判定。
// parseCoredFlags 返回已自检的 scheme（载入失败=error，run() 终止——原行为不变）。2026-11-29 拆分）。
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/patrol"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionliveness"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// coredFlags run() 旗标桶（R-ENG-7 纯搬家：原 run() 局部旗标原词迁移；字段=旗标名导出驼峰）。
type coredFlags struct {
	SchemePath           *string
	DocsRoot             *string
	DocsBackend          *string
	DocsDB               *string
	SkillsDir            *string
	QuestionsDir         *string
	AssetRoot            *string
	MediaRoot            *string
	Addr                 *string
	AllowApply           *bool
	ApprovalTimeout      *time.Duration
	OpsDB                *string
	SecretsDB            *string
	OutboundExec         *string
	OutboundTimeout      *time.Duration
	ReconcileInterval    *time.Duration
	AutoAuditInterval    *time.Duration
	AutoAuditMax         *int
	AutoAuditMinCount    *int
	AutoAuditDedup       *time.Duration
	AutoAuditState       *string
	AutoAuditRepo        *string
	AutoAuditOwner       *string
	AutoAuditDryRun      *bool
	AutoAuditPublish     *bool
	IncubatorLiveness    *bool
	AdvanceInterval      *time.Duration
	WatchSource          *bool
	MetricsSource        *bool
	MetricsWindow        *time.Duration
	BrakesFlag           *bool
	NotifyDedupWindow    *time.Duration
	NotifyMinLevel       *string
	ProposalAutoApprove  *string
	SessionWatchInterval *time.Duration
	HeartbeatInterval    *time.Duration
	StallThreshold       *time.Duration
	HealRetryLimit       *int
	SelfHealWord         *string
	RuntimeStoreDriver   *string
	RuntimeDB            *string
	DesignRepos          repoSpecs
	DesignDocsInternal   *bool
	CodeRepos            repoSpecs // #218 代码索引扩源（热点源码进 RAG）
	InstallExec          *string
	InstallSocket        *string
	// #269 客户端证书授权面（TLS server cert + client CA 目录——字段=旗标名导出驼峰）。
	TLSCert         *string
	TLSKey          *string
	TLSAddr         *string
	CertDir         *string
	CertServerHosts *string
	// SetupMode 首启未初始化（--scheme 缺席或文件不存在）：用内置默认 scheme 起服务，
	// 控制台落 #/setup 向导（issue #221）。初始化提交后写盘，下次启动即普通模式。
	SetupMode     bool
	InitGuide     *bool
	GuideState    *string
	GuideGitHosts *string
	// issue #103：issuescan 范围 / fanout 并发旋钮（缺省 50 / 0 = 既有行为零翻转）。
	IssueScanPerPage  *int
	FanoutConcurrency *int
}

// parseCoredFlags 旗标解析+校验+scheme 自检（原 run() 段原词搬家——返回值即自检产物）。
func parseCoredFlags() (*coredFlags, *scheme.Scheme, error) {
	fl := &coredFlags{}
	fl.InitGuide = flag.Bool("init", false, "打开首次项目导入对话")
	fl.GuideState = flag.String("guide-state", "", "项目导入对话状态路径")
	fl.GuideGitHosts = flag.String("guide-git-hosts", "", "允许导入文档的附加 HTTPS Git 主机（逗号分隔）")

	fl.SchemePath = flag.String("scheme", os.Getenv("CORE_SYSTEM_SCHEME"),
		"core/scheme.yaml 路径（缺省读 CORE_SYSTEM_SCHEME 环境变量）")
	fl.DocsRoot = flag.String("docs", os.Getenv("CORE_SYSTEM_DOCS"),
		"文档库根目录（缺省读 CORE_SYSTEM_DOCS；sqlite 后端=种子导入/导出格式来源（空库一次性导入，非空库不导入）；"+
			"git 后端=兼容权威布局根（需显式 --docs-backend git））")
	fl.DocsBackend = flag.String("docs-backend", "sqlite",
		"文档存储后端（git|sqlite|mariadb|mongodb；缺省 sqlite=root 默认）。sqlite=docs DB 为权威内容面（--docs-db 必配），"+
			"git 布局降级为导出/公开格式（定时导出+push 远程；--docs 给定时作空库种子导入）；"+
			"git=兼容后端（既有行为面，非 root 部署显式选择）；"+
			"mongodb=文档存入 MongoDB 副本集（CORE_SYSTEM_MONGODB_URI），"+
			"mariadb=docs 库落 MariaDB database docs（issue #268——--docs-db 给 DSN 或 CORE_SYSTEM_DB_DSN，每 sqlite 库对应一个 database：docs/ops/secrets）")
	// issue #394：受控文件服务白名单根（/v1/assets；逗号分隔多根；缺席=出厂根
	// /home/friddle/core-ops/page-audit——daily-page-audit 截图落盘根）。
	fl.MediaRoot = flag.String("media-root", os.Getenv("CORE_SYSTEM_MEDIA_ROOT"), "cored document media directory on a persistent volume")
	fl.AssetRoot = flag.String("asset-root", "",
		"受控文件服务白名单根（issue #394 GET /v1/assets；逗号分隔；相对路径拒绝；缺省 /home/friddle/core-ops/page-audit）")
	fl.SkillsDir = flag.String("skills-dir", os.Getenv("CORE_SYSTEM_SKILLS"),
		"global skill 目录（SKILL.md 文件；缺省=--ops-db 同目录/skills；空=技能面未接线——/v1/skills 503）")
	fl.QuestionsDir = flag.String("questions-dir", os.Getenv("CORE_SYSTEM_QUESTIONS_DIR"),
		"智能体提问账目录（人机协同；缺省=--ops-db 同目录/agent-questions；空=提问面未装配——/v1/agent-questions 503）")
	fl.DocsDB = flag.String("docs-db", "",
		"docs DB 文件路径（sqlite 后端）或 MariaDB DSN（mariadb 后端；尾段 database=docs，亦可只配 "+
			"CORE_SYSTEM_DB_DSN）；--docs-backend sqlite 必配；文档内容权威，不可丢弃——与 ops DB "+
			"可丢弃口径分立，秘密库再分离，见 --secrets-db）")
	fl.Addr = flag.String("addr", os.Getenv("CORE_SYSTEM_ADDR"),
		"监听地址（缺省 127.0.0.1:0，即本机回环随机端口）")
	fl.AllowApply = flag.Bool("allow-apply", false,
		"显式开启写面（POST /v1/apply）；缺省 false=只读暴露。git 后端需同时配置 --docs；sqlite 后端只需 --docs-db")
	fl.OpsDB = flag.String("ops-db", "",
		"ops DB 文件路径；或 mariadb:<dsn>（issue #268——ops 库落 MariaDB database ops，DSN 亦可经 "+
			"CORE_SYSTEM_DB_DSN）；为空=进程内存库（DB 非权威可重建，ops-log.md；持久化部署显式传路径）")
	fl.SecretsDB = flag.String("secrets-db", "",
		"秘密库文件路径；或 mariadb:<dsn>（issue #268——secrets 库落 MariaDB database secrets；"+
			"为空=秘密面关断。凭据真实值只落本库（sqlite=0600 权限独立文件；mariadb=database secrets，"+
			"TLS 由 DSN 决策）——秘密=权威运行时值非缓存，不随可丢弃的 ops DB 走；公开仓只见引用，"+
			"任何查询面只出名称零值出（脱敏红线，provider.md 规则 2/6）")
	fl.OutboundExec = flag.String("outbound-exec", "",
		"真实出站 exec 桥命令行（v0.17 进程内自动投递注入；空白分隔+引号段；空=关，送达止于受理投影。"+
			"实现侧出站命令由部署侧装配注入——依赖方向不反转，cored 不 import 连接器仓）")
	fl.OutboundTimeout = flag.Duration("outbound-timeout", 60*time.Second,
		"单次出站超时（--outbound-exec 注入时生效）[deprecated #270 B3/B5] 参数已迁 scheme（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.ReconcileInterval = flag.Duration("reconcile-interval", 0,
		"定时巡检事件源间隔（v0.22 引擎内部源第二段，event.md 规则 10；0=关断零事件，缺省不改行为面；"+
			"开启需 Scheme 注册 ReconcileTick——注册表是引擎内部源唯一开关）[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	// 预备器巡检闭环（issue #34）：到点汇总 runs 失败/挂起 + inbox 积压 + watchdog 日志 →
	// [auto-audit] issue 草稿（needs-triage）+ 可选 GhIssueEvent 预备批次事件。缺省全关/草稿/不发布。
	fl.AutoAuditInterval = flag.Duration("auto-audit-interval", 0,
		"预备器巡检作业间隔（issue #34；0=关断零草稿零事件，缺省不改行为面。每轮汇总 runs 失败/挂起样本+"+
			"inbox 积压+watchdog 日志→结构化优化项，经既有 gh ops issue-create 通道提 [auto-audit] issue；"+
			"缺省 dry-run 只留草稿不写 GitHub）[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.AutoAuditMax = flag.Int("auto-audit-max", patrol.AutoAuditDefaultMax,
		"单轮巡检最多提交 issue 条数（issue #34 防刷闸；<=0=缺省，超限留下轮）[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.AutoAuditMinCount = flag.Int("auto-audit-min-count", patrol.AutoAuditDefaultMinCount,
		"同类样本成项门槛（issue #34 防误触发；缺省 2=单次抖动不成项）[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.AutoAuditDedup = flag.Duration("auto-audit-dedup", patrol.AutoAuditDefaultDedup,
		"同一去重签名不重复提 issue 的窗口（issue #34 建议 3；缺省 48h）[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.AutoAuditState = flag.String("auto-audit-state", "",
		"seen 去重状态文件绝对路径（部署侧路径，默认 $HOME/.dsh/patrol-auto-seen.json；绝不落公开仓。"+
			"相对路径显式拒绝）[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.AutoAuditRepo = flag.String("auto-audit-repo", "core_system_workservice",
		"预备 issue 目标仓名（--auto-audit-owner 指定 org）[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.AutoAuditOwner = flag.String("auto-audit-owner", "friddle-self-recursive-agent",
		"预备 issue 目标 org[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.AutoAuditDryRun = flag.Bool("auto-audit-dry-run", true,
		"草稿模式（缺省 true=只留草稿不写 GitHub）；显式 false 才经 connectops-gh issue-create 实际发送[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.AutoAuditPublish = flag.Bool("auto-audit-publish", false,
		"实际发送成功后是否发布 GhIssueEvent 预备批次事件（缺省 false=防误触发闸；dry-run 下恒不发布）[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.IncubatorLiveness = flag.Bool("incubator-liveness", false,
		"预备循环第四方活性探针（issue #128；缺省 false=零事件零外部调用。开启后每巡检轮检查 open needs-triage>0 "+
			"且 RunState.Started 连续 2 轮不变 → 补发一次 GhIssueEvent + 显式 Escalate（有界、稳定 dedup key）；"+
			"需 connectops-gh issue-list op 与 run 投影，读失败只告警零补发）")
	fl.AdvanceInterval = flag.Duration("advance-interval", 10*time.Second,
		"run 相位异步推进间隔（v0.26 相位推进器异步推进首段，workflow.md 规则 15；G-13 收口：缺省 10s= "+
			"issue #332 用户裁决：相位推进量化轮 30s→10s（模拟人节奏）——单链 9 相位纯等待 ~4.5m→~1.5m，inner spawn/resume "+
			"各步轮等待 30s→10s；相位推进语义/刹车 cooldown/maxMutationsTick 口径不动；粒度可配置（scheme "+
			"runtime.scheduler.advanceInterval 声明在册覆盖/flag 兜底）；成本量级：tick 循环对每当前 run 单步查表推进 "+
			"（纯内存投影+挂起面零动作），3 倍轮密≈每 run 每分钟 6 次~微秒级查表，DB 写只在真迁移时发生（逐段承接不跳步）"+
			"——写放大只随真实迁移数走，不随轮数线性涨。 "+
			"tick 驱动相位推进缺省开启——RunRecord advances 随 tick 增长、相位机走完声明序列；"+
			"每轮对每当前 run 单步查表推进（stepByTable 复用）：落闸锚挂起、落终点锚终态、序列尾零动作停；"+
			"按工作流声明处理节点回执。[deprecated #270 B2] 参数已迁 scheme runtime.scheduler（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.ApprovalTimeout = flag.Duration("approval-timeout", 6*time.Hour,
		"审批挂起超时（workservice #26——AwaitingApproval 挂起无 TTL 的回收闸；缺省 6h。"+
			"批量派发下每子 run 各挂一条审批且无人批长期悬停，inbox ApprovalNeeded 越滚越大；"+
			"超阈值无人批→失败终态（缺口可见）+ notifyParent，history 落 approval-timeout 行。"+
			"<=0=用引擎缺省；计数=/v1/workflows/runs approvalTimedOut）[deprecated #270 B4] 参数已迁 scheme runtime.approval（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.WatchSource = flag.Bool("watch-source", false,
		"connector watch 事件桥（v0.30 引擎内部源第三段，event.md 规则 12；缺省 false=关断零事件不改行为面。"+
			"开启时装配层枚举注册表内 Watch 契约驱动，把驱动侧外部变化通道桥接进总线——source 服务侧判定恒 connector，"+
			"watch 事件落 run 同轮即轮（workflow.md 规则 15 v0.30 段，零新开关）[deprecated #270 B3/B5] 参数已迁 scheme（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.MetricsSource = flag.Bool("metrics-source", false,
		"metrics 阈值事件桥（v0.31 引擎内部源第四段，event.md 规则 13；缺省 false=关断零事件不改行为面。"+
			"开启时装配层桥接数据面指标样本通道并按声明面阈值绑定做服务侧判定，越限自产 MetricThreshold 进总线——"+
			"source 服务侧判定恒 metrics，metrics 事件落 run 同轮即轮（workflow.md 规则 15，零新开关）；"+
			"阈值声明面=文档库 WorkService.observation.metrics（v0.33 数据面首段随行件；v0.47 起 apply 事件驱动热重绑——声明面入库即生效免重启，零声明=on(0) 等待态 apply 后热激活）[deprecated #270 B3/B5] 参数已迁 scheme（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.MetricsWindow = flag.Duration("metrics-window", 30*time.Second,
		"MetricsInfo 数据面采样窗口（#141 cored 自观测探针恒定在线——每窗口产 devops 六指标：进程"+
			"活性/uptime、/proc CPU·内存/事件归档异常计数进样本库，首轮即产 /v1/metrics 可查；"+
			"events.<type> 窗口采样器仍随 --metrics-source 生效；<=0=数据面关断零样本）[deprecated #270 B3/B5] 参数已迁 scheme（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.BrakesFlag = flag.Bool("brakes", false,
		"刹车闸（v0.32 刹车首段，workflow.md 规则 17；缺省 false=关断零刹车不改行为面。"+
			"开启时两路生效：受理路径冷却门（同锚同 involved cooldown 窗口内触发不落 run，braked 计数可见；"+
			"跨 involved 不互踩——防震荡语义粒度=同一对象）+推进轮变更上限（每轮每锚 run 相位变更数受生效刹车值约束，"+
			"capped 计数可见；超限本轮零动作下轮续推）。刹车值=spec.brakes 声明收紧（宽松方向钳回强制默认——"+
			"可收紧不可关闭）；文档库未挂载=全锚强制默认）")
	fl.NotifyDedupWindow = flag.Duration("notify-dedup-window", 10*time.Minute,
		"通知去重窗口（v0.35 KI-001 通知段——dedup.window 落地；缺省 10m=notification.md 声明面缺省。"+
			"窗口内同 dedupKey 至多一封送达受理，其余 deduped 计数可查询不投影（同因聚合防轰炸）；"+
			"<=0=不去重。判别器：同 dedupKey 窗口内 N 次注入 → 实发 1、deduped=N-1）[deprecated #270 B3/B5] 参数已迁 scheme（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.NotifyMinLevel = flag.String("notify-min-level", "",
		"通知等级下限（v0.35 KI-001 通知段——minLevel 落地；缺省空=不过滤。debug|info|warn|error|fatal，"+
			"低于下限的事件零受理零投影 filtered 计数可查询；声明面=Notification on.levels/severity 过滤）[deprecated #270 B3/B5] 参数已迁 scheme（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.ProposalAutoApprove = flag.String("proposal-auto-approve", "",
		"Proposal 低危自动批准分流（v0.51 能力 B，concepts/proposal.md 规则 3；缺省空=全人审宁慢勿越。"+
			"priority 逗号清单如 low——命中清单的提案提交即自动批准（引擎自写 fieldManager=proposal:auto，"+
			"approval_log granted 行 judgedBy=引擎主体）+派单照常；未命中=人审（提交自产 ApprovalNeeded——"+
			"event.md 规则 15 source=core）。批准只产派单受理投影，不 enable 任何 workflow 不自动执行代码）[deprecated #270 B4] 参数已迁 scheme runtime.approval（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.SessionWatchInterval = flag.Duration("session-watch-interval", 10*time.Minute,
		"会话活性 watchdog 扫描轮间隔（KI-003，event.md 规则 14 引擎内部源第六段；0=关断零事件零扫描，"+
			"缺省 10m=产线实证值升为出厂缺省（2026-12-10 用户裁定「默认值搞定的默认值搞定」）。开启需 Scheme 注册 SessionStalled——注册表是引擎内部源唯一开关。停滞判定→自愈固定顺序"+
			"（第一动作=注入固定 prompt「继续」→SessionHealed）→诊断分诊（权限类 ApprovalNeeded 向上提交/人工类按 "+
			"bind 通道上报未配置=零通知零外发/长任务 LongTaskRunning 显式汇报）→连续无效达 --heal-retry-limit 升级 Escalate）[deprecated #270 B2] 参数已迁 scheme runtime.sessionWatch（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.HeartbeatInterval = flag.Duration("heartbeat-interval", envDuration("CORE_SYSTEM_HEARTBEAT_INTERVAL", 0),
		"底层心跳事件源轮间隔（BUG-010，event.md 规则 18 引擎内部源第七段；缺省读 CORE_SYSTEM_HEARTBEAT_INTERVAL，"+
			"0=关断零事件不发，缺省不改行为面。开启需 Scheme 注册 Heartbeat——注册表是引擎内部源唯一开关。"+
			"到点自产 Heartbeat source=core involved=自身 dedup=heartbeat:<subject>:<轮点>；level=注册表缺省投影 "+
			"debug——rule 1b 只进内存队列不入归档；route=dead-letter 零分发（scheme.dispatch 表行）[deprecated #270 B2] 参数已迁 scheme runtime.sessionWatch（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.StallThreshold = flag.Duration("stall-threshold", sessionliveness.DefaultStallThreshold,
		"会话停滞判定阈值（KI-003；缺省 10m=event.md 规则 14② 声明缺省。updated_at 早于 now-阈值=停滞候选）[deprecated #270 B2] 参数已迁 scheme runtime.sessionWatch（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.HealRetryLimit = flag.Int("heal-retry-limit", sessionliveness.DefaultHealRetryLimit,
		"同会话连续自愈无效升级阈值（KI-003；缺省 2=event.md 规则 14⑤——达阈值合成 Escalate 停自动处置升级，不静默重试）[deprecated #270 B2] 参数已迁 scheme runtime.sessionWatch（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	// SelfHeal 真实接线（v0.56 R-10——agent-session.md §7 自愈第一动作执行面：dsh 宿主侧
	// 装配，cored 只持桥口面+注入词声明；旗标=注入词单点声明，桥回填走插件装配段 env 旁路）。
	fl.SelfHealWord = flag.String("self-heal-word", sessionliveness.DefaultHealWord,
		"自愈第一动作注入词（v0.56；缺省「继续」——agent-session.md §7 固定 prompt 单点声明。"+
			"真实注入执行=dsh 宿主 plugin 侧 sessionController.prompt 面（桥回填）；nil 桥=纯观测装配形态不变）[deprecated #270 B2] 参数已迁 scheme runtime.sessionWatch（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.RuntimeStoreDriver = flag.String("runtime-store", envOr("CORE_SYSTEM_RUNTIME_STORE", ""),
		"运行态投影存储驱动（G-01，R-ENG §1/perf-lint-baseline.md §2.2；sqlite|memory；缺省判定= "+
			"sqlite 当 --ops-db 给定（rt_* 表族建在 ops DB 同库），否则 memory（进程内既有语义）——"+
			"cored 启动时全量装载重建投影：写入→重启→GET /v1/runs 等读面数据仍在）")
	fl.RuntimeDB = flag.String("runtime-db", "",
		"运行态投影独立 DB 文件路径（可选非缺省路径；缺省 rt_* 表族与 ops DB 同库；memory 驱动忽略）")
	fl.DesignRepos = repoSpecs{}
	flag.Var(&fl.DesignRepos, "design-repo",
		"设计文档仓 name=path（可重复——/v1/design-docs 读面+RAG 索引扩源，#200）")
	fl.DesignDocsInternal = flag.Bool("design-docs-internal", false,
		"设计文档面=内部 DB 文档库（agent.inner/k8s/sybran 等非公开实例）：跳过写面 R-PUB-1 lint"+
			"（内网域名/IP/部署路径是内部文档合法内容，无公开暴露面）；缺省 false=公开仓=lint 开，行为不变")
	fl.CodeRepos = repoSpecs{}
	flag.Var(&fl.CodeRepos, "code-repo",
		"设计文档白名单仓（v0.52 能力 A——console 屏幕 6 直接编辑设计文档 md → Apply → git commit；"+
			"形 name=<仓工作树根>，可重复。注册仓的 *.md 进读面（权威=git HEAD）与写面（白名单→R-PUB-1 lint→"+
			"乐观锁 baseSha 三检查 + 权限准入 + git commit 本地落盘不 push）。缺省不注册=设计文档面 503（面缺席）")
	// issue #103：issuescan 范围与派发并发可配（缺省保持既有行为：per_page=50、fanout 无界）。
	fl.IssueScanPerPage = flag.Int("issuescan-per-page", workflow.DefaultIssueScanPerPage,
		"GitHub issue 扫描每页条数（issue #103；缺省 50=ghListIssues 既有硬编码值零翻转；"+
			"1..100，GitHub REST per_page 上限；非法值启动拒绝）[deprecated #270 B3/B5] 参数已迁 scheme（旗标保留解析；scheme 声明在册的叶子以 scheme 为准，改声明需重启）")
	fl.FanoutConcurrency = flag.Int("fanout-concurrency", workflow.DefaultFanoutMaxConcurrent,
		"单父 run 派发并发上限（issue #103；缺省 0=既有 dispatchFanout 无界语义零翻转；"+
			"1..64=每波最多 N 条子 run 在飞、超出排队、完成一个补一个；非法值启动拒绝）")
	fl.InstallExec = flag.String("install-exec", "mock",
		"安装执行面：mock=模拟（缺省，mock=true 诚实标注）| docker=真拉镜像/起容器/健康探查"+
			"（走 Docker Engine API unix socket，零 shell；需挂 /var/run/docker.sock）")
	fl.InstallSocket = flag.String("install-socket", "/var/run/docker.sock",
		"Docker Engine socket 路径（--install-exec=docker 时用）")
	// #269 类 k8s 客户端证书授权（mTLS）：
	fl.TLSCert = flag.String("tls-cert", envOr("CORE_SYSTEM_TLS_CERT", ""),
		"TLS server 证书 PEM 路径（#269——与 --tls-key 同给即启用 HTTPS；缺席且 --cert-dir 给定"+
			"=自动从 CA 签发自举 server cert 落 cert-dir/server.crt|key）")
	fl.TLSKey = flag.String("tls-key", envOr("CORE_SYSTEM_TLS_KEY", ""),
		"TLS server 私钥 PEM 路径（#269）")
	fl.CertDir = flag.String("cert-dir", envOr("CORE_SYSTEM_CERT_DIR", ""),
		"客户端证书 CA 目录（#269——给出即启用 client-cert 认证：ca.crt/ca.key 缺席=自签生成；"+
			"吊销账本=该目录 revoked.json；server cert 自举同目录）")
	fl.TLSAddr = flag.String("tls-addr", envOr("CORE_SYSTEM_TLS_ADDR", ""),
		"HTTPS(mTLS) 监听地址（issue #297——--cert-dir 启用时双面并存：HTTP 面=--addr 保留；"+
			"缺席=从 --addr 端口+1 派生）")
	fl.CertServerHosts = flag.String("cert-server-hosts", envOr("CORE_SYSTEM_CERT_SERVER_HOSTS", "localhost"),
		"自举 server cert 的 DNS/IP SAN（逗号分隔；--tls-cert 缺席且 --cert-dir 给定时用）")
	flag.Parse()

	// 约定缺省推导（2026-12-10 用户裁定「默认值搞定的默认值搞定，启动项越少越好」）：
	// 显式旗标/env 永不被覆盖，只补空值；推导逐条 stderr 可见（缺口可审计）。
	for _, note := range fl.applyConventionalDefaults() {
		fmt.Fprintf(os.Stderr, "cored: 约定缺省 %s\n", note)
	}

	if *fl.SchemePath == "" {
		// issue #221：首启不再「缺少 scheme」退出——用镜像约定路径作落盘目标，
		// 内存基线=内置默认 scheme，控制台落初始化向导。
		*fl.SchemePath = "/data/scheme/scheme.yaml"
		fl.SetupMode = true
	}
	if *fl.Addr == "" {
		*fl.Addr = "127.0.0.1:0"
	}
	// issue #268：mariadb 后端与 sqlite 同判据——--docs-db（DSN/路径）即满足写面装配。
	if *fl.AllowApply && *fl.DocsRoot == "" && *fl.DocsBackend == "git" {
		return nil, nil, errors.New("--allow-apply 需要文档库：git 后端同时给 --docs（布局即权威）；sqlite/mariadb 后端给 --docs-db 即可")
	}
	switch *fl.DocsBackend {
	case "git", "sqlite", "mariadb", "mongodb": // issue #268：mariadb=docs 库落 database docs
	default:
		return nil, nil, fmt.Errorf("--docs-backend 只允许 git|sqlite|mariadb|mongodb（实得 %q）", *fl.DocsBackend)
	}
	if *fl.DocsBackend == "mongodb" && strings.TrimSpace(os.Getenv("CORE_SYSTEM_MONGODB_URI")) == "" {
		return nil, nil, errors.New("--docs-backend mongodb 需要 CORE_SYSTEM_MONGODB_URI")
	}
	if *fl.DocsBackend == "sqlite" && *fl.DocsDB == "" {
		return nil, nil, errors.New("--docs-backend sqlite 需要 docs DB：同时给 --docs-db（文档内容权威，不可丢内存）")
	}
	if *fl.DocsBackend == "mariadb" && strings.TrimSpace(*fl.DocsDB) == "" &&
		strings.TrimSpace(os.Getenv("CORE_SYSTEM_DB_DSN")) == "" {
		return nil, nil, errors.New("--docs-backend mariadb 需要 DSN：给 --docs-db（尾段 database=docs）或环境变量 CORE_SYSTEM_DB_DSN")
	}

	// 启动自检：scheme 载入校验失败即退出（非 0），桥接方据退出码判定。
	// 首启（文件不存在）=载入内置默认 scheme 并在 stderr 诚实标注，落盘由向导提交时完成。
	var sch *scheme.Scheme
	var err error
	if _, statErr := os.Stat(*fl.SchemePath); statErr != nil {
		fl.SetupMode = true
		sch, err = scheme.Load(setup.DefaultScheme())
		if err != nil {
			return nil, nil, err
		}
		fmt.Fprintf(os.Stderr, "cored: 首启未初始化（%s 不存在）——载入内置默认 scheme，控制台落 #/setup 向导\n", *fl.SchemePath)
	} else {
		sch, err = scheme.LoadFile(*fl.SchemePath)
		if err != nil {
			return nil, nil, err
		}
	}
	sum := sch.Summary()
	fmt.Fprintf(os.Stderr, "cored: scheme %s/%s 载入通过（kinds=%d doctypes=%d eventtypes=%d dispatch=%d）来自 %s\n",
		sum.APIVersion, sum.Version, sum.KindCount, sum.DocTypeCount, sum.EventTypeCount, sum.DispatchCount, sch.Source)

	// issue #103 装配消费：旗标 → 配置准入 → workflow 包生效配置（消费面 IssueListURL / FanoutGate）。
	// 非法值在启动期拒绝（非 0 退出）；stderr 投影生效值供进程日志核对（issue 验收 1）。
	// #270 B5：runtime.ghIssueWatch.perPage 声明覆盖 flag 值（ FacesOver 单点——env 无兜底形态）。
	if faces := sch.FacesOver(scheme.FacesConfig{IssueScanPerPage: *fl.IssueScanPerPage}); faces.IssueScanPerPage != *fl.IssueScanPerPage {
		*fl.IssueScanPerPage = faces.IssueScanPerPage
	}
	scanOpts, err := workflow.ParseIssueScanOptions(*fl.IssueScanPerPage, *fl.FanoutConcurrency)
	if err != nil {
		return nil, nil, err
	}
	if err := workflow.ConfigureIssueScan(scanOpts); err != nil {
		return nil, nil, err
	}
	fmt.Fprintf(os.Stderr, "cored: issuescan per_page=%d fanout-concurrency=%d（0=无界）\n",
		scanOpts.PerPage, scanOpts.FanoutMaxConcurrent)
	return fl, sch, nil
}
