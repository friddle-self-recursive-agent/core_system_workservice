// assemble.go —— cored 装配辅助件（R-ENG-7 行数收口纯搬家：样本通道适配/权限对象投影/
// workflow 声明解析查找/draft ops 持久化适配/旗标收集/环境时长/API 装配选项/自愈注入桥——
// 零语义变化，main.go 拆分伴生件）。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	apiserver "github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/metricsinfo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/metricsrc"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionliveness"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/watchsrc"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
	"gopkg.in/yaml.v3"
)

// metricsSamplePump 数据面→信号面样本通道适配（装配层持两者——metricsinfo 与 metricsrc
// 两包零互依，解耦口径的机械落点；字段直投不改造——窗口标签由样本侧声明服务侧透传同口径）。
func metricsSamplePump(in <-chan metricsinfo.Sample) <-chan metricsrc.Sample {
	out := make(chan metricsrc.Sample)
	go func() {
		for smp := range in { // 反压即丢由数据面分发侧承担（订阅缓冲满即丢）——此处直投
			out <- metricsrc.Sample{Metric: smp.Metric, Value: smp.Value, Window: smp.Window}
		}
		close(out)
	}()
	return out
}

// permDocs 投影权限对象（Role/Group，global scope——permission.md §1 作用域 Global）。
// permission 包不反向依赖存储层：这里把文档对象投影成它的装载输入。
// workflowDocLookup 对象声明表解析首段（v0.27）装配侧查找：按 workflow 锚名在文档库全
// scope 取 Workflow 对象原文（List 跨 scope 通配；global 同名优先——作用域覆盖语义的确定性
// 投影）。零缓存：每次现读（git 后端权威，apply 入库即生效）。未挂库/未命中=nil。
func workflowDocLookup(repo repository.Repository) func(string) ([]byte, bool) {
	return func(name string) ([]byte, bool) {
		objs := workflowDocObjects(repo, name)
		if len(objs) == 0 {
			return nil, false
		}
		for _, o := range objs {
			if o.Scope == "global" {
				return o.Content, true // global 同名优先（确定性投影）
			}
		}
		return objs[0].Content, true // 无 global=首个对象行（List 序）
	}
}

// workflowEnabledResolver 规则开关判定面（v0.58b enabled honoring——E3 余量段收口）装配侧
// 注入：按 workflow 锚名取文档库对象行集 → workflow.EnabledOf 生效值纯映射（系统层 override
// 优先字典序首个 → global 本体 → 零对象=缺省启用——与 /v1/workflows 聚合面 effectiveObject
// 同 precedence 口径，判定面与聚合面无双源漂移）。零缓存=apply 入库即生效（Specs 同款热装载
// 语义天然跟随）。未命中=ok=false 放行（builtin 锚零对象=注册表缺省启用；缺口可见不静默拦）。
func workflowEnabledResolver(repo repository.Repository) workflow.EnabledResolver {
	return workflow.EnabledFunc(func(name string) (bool, bool) {
		objs := workflowDocObjects(repo, name)
		if len(objs) == 0 {
			return true, false
		}
		rows := make([]workflow.EnabledObject, 0, len(objs))
		for _, o := range objs {
			rows = append(rows, workflow.EnabledObject{Scope: o.Scope, Content: o.Content})
		}
		return workflow.EnabledOf(rows)
	})
}

// workflowDocObjects 按 workflow 锚名在文档库全 scope 取 Workflow 对象行集（enabled.go
// 判定面与既有 workflowDocLookup 共用的装配侧查找单点——List 跨 scope 通配，零缓存现读）。
func workflowDocObjects(repo repository.Repository, name string) []repository.Object {
	if repo == nil || name == "" {
		return nil
	}
	objs, err := repo.List(context.Background(), schemelib.KindWorkflow, "")
	if err != nil {
		return nil
	}
	var out []repository.Object
	for _, o := range objs {
		if o.Name == name {
			out = append(out, *o)
		}
	}
	return out
}

func permDocs(ctx context.Context, repo repository.Repository) ([]permission.ObjectDoc, error) {
	if repo == nil {
		return nil, errors.New("权限对象装载需文档库（--allow-apply 依附 --docs）")
	}
	var out []permission.ObjectDoc
	for _, kind := range []string{schemelib.KindRole, schemelib.KindGroup} {
		objs, err := repo.List(ctx, kind, "global")
		if err != nil {
			return nil, fmt.Errorf("枚举 %s 对象: %w", kind, err)
		}
		for _, o := range objs {
			out = append(out, permission.ObjectDoc{Kind: kind, Name: o.Name, Scope: o.Scope, Content: o.Content})
		}
	}
	return out, nil
}

// draftOpsStore draft.Persistence 的 ops DB 实现（装配层适配器）：draft 与 opslog 两包
// 保持叶子解耦，字段映射只在此处发生（draft.Draft ↔ opslog.DraftRow）。
type draftOpsStore struct{ s *opslog.SQLiteStore }

func (a draftOpsStore) PutDraft(d *draft.Draft) error {
	return a.s.UpsertDraft(opslog.DraftRow{
		Kind: d.Kind, Scope: d.Scope, Name: d.Name, Content: d.Content,
		FieldManager: d.FieldManager, ReasonRef: d.ReasonRef, Summary: d.Summary, BaseRV: d.BaseRV, BaseSHA: d.BaseSHA,
		Anchor: d.Anchor, SupersededBy: d.SupersededBy, SupersededAt: d.SupersededAt,
		SupersedeReason: d.SupersedeReason, SupersedeBy: d.SupersedeBy,
		CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
	})
}

func (a draftOpsStore) DeleteDraft(kind, scope, name string) error {
	return a.s.DeleteDraft(kind, scope, name)
}

func (a draftOpsStore) ListDrafts() ([]*draft.Draft, error) {
	rows, err := a.s.ListDrafts()
	if err != nil {
		return nil, err
	}
	out := make([]*draft.Draft, 0, len(rows))
	for _, r := range rows {
		out = append(out, &draft.Draft{
			Kind: r.Kind, Scope: r.Scope, Name: r.Name, Content: r.Content,
			FieldManager: r.FieldManager, ReasonRef: r.ReasonRef, Summary: r.Summary, BaseRV: r.BaseRV, BaseSHA: r.BaseSHA,
			Anchor: r.Anchor, SupersededBy: r.SupersededBy, SupersededAt: r.SupersededAt,
			SupersedeReason: r.SupersedeReason, SupersedeBy: r.SupersedeBy,
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		})
	}
	return out, nil
}

// repoSpecs 可重复旗标收集（--design-repo name=<仓根>）。
type repoSpecs []string

// envDuration 读环境变量时长（部署锚点经环境注入的旗标缺省面——CORE_SYSTEM_HEARTBEAT_
// INTERVAL 同款口径）：空/未设=缺省值；不可解析=0（启动校验 envDurationValid 另行显式
// 报错——配置错误可见不静默，不在旗标缺省面静默吞）。
func envDuration(key string, def time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	if d, err := time.ParseDuration(raw); err == nil {
		return d
	}
	return 0
}

// envDurationValid 环境变量时长形态前置校验（空/未设=合法；不可解析=false——调用方拒绝
// 启动，与 --flag 解析失败同口径的可见失败）。
func envDurationValid(key string) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return true
	}
	_, err := time.ParseDuration(raw)
	return err == nil
}

func (r *repoSpecs) String() string     { return strings.Join(*r, ",") }
func (r *repoSpecs) Set(v string) error { *r = append(*r, v); return nil }

// apiserverOpts 可选能力装配（九参构建签名零迁移；空=零可选面零行为翻转）。
// parseAssetRoots --asset-root 逗号分隔形态解析（空段丢弃；全空=缺省出厂根由 apiserver 兜）。
func parseAssetRoots(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func apiserverOpts(metricsFace apiserver.MetricsFace, secrets *secretstore.Store, store *opslog.SQLiteStore, dispatch *flowbind.DispatchLog, approvals *flowbind.SyncApprovals, designDocs *docrepo.Set) []apiserver.Option {
	var opts []apiserver.Option
	// #107：/v1/version 读面与 `cored version` 同一真值（buildCommit/buildTime 注入），
	// 零新版本账；缺席由 apiserver 归一成「版本未注入」。
	opts = append(opts, apiserver.WithVersion(buildVersion, buildCommit, buildTime))
	if metricsFace != nil {
		opts = append(opts, apiserver.WithMetrics(metricsFace))
	}
	if secrets != nil {
		opts = append(opts, apiserver.WithSecrets(secrets))
	}
	// 事件归档查询面（v0.36 console 读面首段 GET /v1/events）：ops DB 恒装配（含内存库
	// ——DB 非权威可重建，归档读面照常成立），恒注入不缺位。
	if store != nil {
		opts = append(opts, apiserver.WithEventLog(store))
	}
	// 应用史查询面（v0.38 console 读面第三段 GET /v1/history）：ops DB 恒装配（同上口径），
	// 恒注入不缺位。
	if store != nil {
		opts = append(opts, apiserver.WithApplyLog(store))
	}
	// 审批判定账面（v0.46 审批独立账：批准/驳回写钩子 + GET /v1/approvals 读面）：ops DB
	// 恒装配（同上口径），恒注入不缺位。
	if store != nil {
		opts = append(opts, apiserver.WithApprovalLog(store))
	}
	// 派单受理投影面（v0.50 R-8，GET /v1/agents/dispatches 读面）：随 flowbind 写面装配
	// （--allow-apply；headless 载体=零物化零派单，face 缺席 503 防御面）。
	if dispatch != nil {
		opts = append(opts, apiserver.WithDispatchFace(dispatch))
	}
	// 通知中心收件箱面（v0.56 R-10，GET /v1/inbox 读面）：随批准投影面装配（--allow-apply；
	// face 缺席 503 防御面）——四类判定分类自读面现读组装，console 零自建状态。
	if approvals != nil {
		opts = append(opts, apiserver.WithInboxFace(approvals))
	}
	// 设计文档面（v0.52 能力 A，/v1/design-docs* 读/史/草稿/apply）：随 --design-repo 装配
	// （写面随 --allow-apply；未注册=面缺席 503）。
	if designDocs != nil {
		opts = append(opts, apiserver.WithDesignDocs(designDocs))
	}
	return opts
}

// selfHealHTTPBridge 自愈注入桥的 HTTP 形（v0.56 R-10——cored watchdog → dsh 宿主 plugin 侧
// 会话推进面）。cored 侧零宿主依赖：桥=loopback POST {addr}/selfheal/bounce 载荷
// {sessionId, word, source:"cored-watchdog"}；宿主 plugin 装配段启 listener（127.0.0.1，
// env 同址回填 CORE_SYSTEM_SELFHEAL_ADDR）——经 sessionController.prompt(mode=queue) 注入
// 固定 prompt「继续」（红线：只对已判停滞会话注入固定词，不新增任何自动任务/自动执行面）。
// 超时=err 返回（watchdog 侧照实上报绝不静默——下一轮重试第一动作）。
type selfHealHTTPBridge struct {
	addr string
	word string
}

func newSelfHealHTTPBridge(addr, word string) *selfHealHTTPBridge {
	return &selfHealHTTPBridge{addr: addr, word: word}
}

func (b *selfHealHTTPBridge) Bounce(sessionID string) error {
	payload, err := json.Marshal(map[string]any{
		"sessionId": sessionID, "word": b.word, "source": "cored-watchdog",
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, "http://"+b.addr+"/selfheal/bounce", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "application/json")
	cl := &http.Client{Timeout: 10 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("selfheal bridge HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (b *selfHealHTTPBridge) InjectWord() string { return b.word }

// setupSessionWatchdog 会话活性 watchdog 装配（KI-003，event.md 规则 14/14b 引擎内部源第六段；
// agent-session.md §7）：装配层定时扫描 ops DB session_heartbeat——超阈值无心跳自产
// SessionStalled（判定态词=SuspectedStall；dedupKey=session:<id>）→自愈固定顺序（第一动作=
// 注入固定 prompt「继续」，恢复记 SessionHealed）→诊断分诊（权限类 ApprovalNeeded 向上提交/
// 人工类 bind 通道上报、未配置=零通知零外发/长任务 LongTaskRunning 显式汇报）→连续无效达
// --heal-retry-limit 合成 Escalate 停自动处置。注册表闸门前置（SessionStalled 未注册=
// unregistered 不启动）；interval=0 关断零事件零扫描（缺省不改行为面）。与注入面同一条主干
// 零旁路。SelfHeal 真实接线（v0.56 R-10）：桥=dsh 宿主 plugin 侧 sessionController.prompt 面，
// cored 经 env（CORE_SYSTEM_SELFHEAL_ADDR——宿主 loopback HTTP 面）回填；桥缺席（env 未设）=
// 纯观测装配形态不变；注入失败=err 返回照实上报绝不静默；会话侧回执心跳（source=session
// phase=inject-continue）非续租——恢复判据=会话侧真实推进心跳。返回 watchdog 与装配锚形态。
func setupSessionWatchdog(store *opslog.SQLiteStore, bus *eventbus.Bus, sch *scheme.Scheme,
	interval, threshold time.Duration, healLimit int, selfHealWord string) (*sessionliveness.Watchdog, string) {
	heartbeatStore := struct {
		sessionliveness.Registry
	}{store}
	liveness := sessionliveness.New(heartbeatStore, bus, sch, interval, threshold, healLimit)
	if addr := strings.TrimSpace(os.Getenv("CORE_SYSTEM_SELFHEAL_ADDR")); addr != "" {
		liveness.SetSelfHealBridge(newSelfHealHTTPBridge(addr, selfHealWord))
		fmt.Fprintf(os.Stderr, "cored: 自愈注入桥=on(%s)（CORE_SYSTEM_SELFHEAL_ADDR——第一动作经 dsh 宿主 sessionController.prompt 注入「%s」，失败上报绝不静默；桥缺席=纯观测装配）\n", addr, selfHealWord)
	}
	liveness.OnEvent(func(typ, session string, err error) {
		if err != nil {
			fmt.Fprintf(os.Stderr, "cored: sessionliveness 会话 %s 合成事件 %s 发布失败（继续上报不静默）: %v\n", session, typ, err)
			return
		}
		fmt.Fprintf(os.Stderr, "cored: sessionliveness 会话 %s 合成事件 %s 已入总线\n", session, typ)
	})
	state := "off"
	switch {
	case interval <= 0:
		// 缺省关断
	case !liveness.Enabled():
		state = "unregistered" // interval>0 但 SessionStalled 未注册：闸门前置不启动（缺口可见）
	default:
		state = "on(" + liveness.Interval().String() + ",threshold=" + liveness.Threshold().String() + ")"
		liveCtx, cancelLive := context.WithCancel(context.Background())
		defer cancelLive()
		go liveness.Run(liveCtx)
	}
	fmt.Fprintf(os.Stderr, "cored: 会话活性 watchdog=%s（--session-watch-interval；on=停滞判定 SuspectedStall→注入继续→SessionHealed→诊断分诊→升级 Escalate 全链事件化；unregistered=SessionStalled 未注册——注册表闸门前置；off=关断零事件缺省不改行为面；心跳注册面=POST /v1/sessions/heartbeat 查询面=GET /v1/sessions）\n", state)
	return liveness, state
}

// bindServiceSessionAnchor service spawn 桥会话锚登记面接线（#148）：装配序 watchdog 晚于
// 桥构建，故 setupSessionWatchdog 之后注入。回执到手即经 Watchdog.Beat 登记锚——执行期
// corectl sessions 可见；service 会话恒长任务（LongTask=true）不判停滞只显式汇报，
// 与 #82/#90 的 resume/判活读同一活性账。bridge/liveness 任一缺席=noop 零翻转。
func bindServiceSessionAnchor(bridge *serviceSpawnBridge, liveness *sessionliveness.Watchdog) {
	if bridge == nil || liveness == nil {
		return
	}
	bridge.SetSessionRegistrar(func(a sessionAnchor) error {
		return liveness.Beat(sessionliveness.Heartbeat{
			SessionID:  a.SessionID,
			Phase:      a.Phase,
			LastAction: a.LastAction,
			TaskName:   a.TaskName,
			LongTask:   true,
		})
	})
}

// startWatchSource connector watch 事件桥装配（v0.30 引擎内部源第三段，event.md 规则 12）：
// 装配层枚举注册表内 Watch 契约驱动（connectors.Providers——依赖方向不反转：驱动住连接器仓
// 经契约层注册，cored 只消费契约通道），把驱动侧外部变化通道桥接进总线（source 服务侧判定恒
// connector；类型注册闸门前置；level=注册表缺省投影；dedupKey=驱动侧原因声明）。旗标关断
// （缺省）=零驱动零事件，缺省不改行为面；watch 事件落 run 同轮即轮（workflow.md 规则 15
// v0.30 段——轮面驱动源集合扩展，零新开关）。返回装配锚形态。
func startWatchSource(flagOn bool, bus *eventbus.Bus, sch *scheme.Scheme) string {
	state := "off"
	if !flagOn {
		return state
	}
	if _, err := sch.LookupEventType(watchsrc.EventType); err != nil {
		return "unregistered" // 注册表闸门前置：类型未注册不启动（缺口可见）
	}
	watchCtx, cancelWatchSrc := context.WithCancel(context.Background())
	defer cancelWatchSrc()
	var watchSrcs []watchsrc.Source
	for _, p := range connectors.Providers() { // Type 排序快照——装配顺序确定性
		if !p.Contract().Watch {
			continue
		}
		ch, err := p.Watch(watchCtx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cored: watch 驱动 %s 订阅失败（跳过该源）: %v\n", p.Type(), err)
			continue
		}
		watchSrcs = append(watchSrcs, watchsrc.Source{Name: p.Type(), Involved: "WorkService/" + p.Type(), Events: ch})
	}
	if len(watchSrcs) == 0 {
		return "no-driver" // 已开启∧类型已注册∧注册表无 Watch 契约驱动（缺口可见）
	}
	go watchsrc.New(bus, sch, watchSrcs).Run(watchCtx)
	return fmt.Sprintf("on(%d)", len(watchSrcs))
}

// startMetricsPlane metrics 阈值事件桥（v0.31 引擎内部源第四段，event.md 规则 13）+
// MetricsInfo 数据面首段（v0.33，event.md 规则 13 数据面落点）装配：数据面=进程内样本库
// （store/queries 投影，可丢弃可重建）+自观测采样器（ops DB event_log 流水窗口计数——查询
// 投影即样本）+读面 /v1/metrics；信号面=阈值桥（契约不变）——解耦口径：数据面零信号面依赖，
// 信号面不持数据面，装配层持两者经样本通道适配。阈值声明面=文档库
// WorkService.observation.metrics 告警面（v0.33 随行件：判定谓词落声明面——服务侧桥只判定
// 不发明；逐对象 involved=WorkService/<name> 源级绑定锚）。旗标关断（缺省）=零样本源零事件，
// 缺省不改行为面；metrics 事件落 run 同轮即轮（workflow.md 规则 15——轮面驱动源集合扩展，
// 零新开关）。返回（信号面锚形态/数据面锚形态/样本库/读面）。
func startMetricsPlane(flagOn bool, window time.Duration, bus *eventbus.Bus, sch *scheme.Scheme,
	repo repository.Repository, store *opslog.SQLiteStore) (string, string, *metricsinfo.Store, apiserver.MetricsFace, error) {
	metricsState := "off"
	// 数据面恒装配（#141 devops 自观测）：样本库 + cored 自观测探针永远在线——页面六指标
	// 恒有真实样本，/v1/metrics 非空清单。零新机制：样本进既有 metricsStore；数据面零信号面
	// 依赖。信号面（阈值桥/events.<type> 桥）仍随 --metrics-source 旗标门控，缺省不改行为面。
	metricsStore := metricsinfo.NewStore()
	metricsFace := apiserver.MetricsFace(metricsStore)
	started := time.Now()
	// 异常计数数据源与 GET /v1/events 同源：event_log 归档 + visibility 过滤 + level>=warn
	// （error/fatal 均在内）；查询失败=本轮零样本。窄函数注入，数据面不反向依赖审计面。
	abnormal := func(since time.Time) (int, error) {
		if store == nil {
			return 0, errors.New("ops DB 未装配（异常计数数据源缺席）")
		}
		var hidden map[string]bool
		if sch != nil {
			hidden = sch.HiddenEventTypes()
		}
		rows, err := store.QueryEvents(opslog.EventQuery{
			Since: since, Limit: opslog.MaxEventLimit, HiddenTypes: hidden,
		})
		if err != nil {
			return 0, err
		}
		n := 0
		for _, e := range rows {
			if workflow.LevelAtLeast(e.Severity, "warn") {
				n++
			}
		}
		return n, nil
	}
	probe := metricsinfo.NewDevopsProbe(metricsStore, window, started, abnormal)
	metricsPlaneState := "off（窗口<=0）"
	if probe.Enabled() {
		metricsPlaneState = "on(" + probe.Window().String() + ")"
		// 守护进程生命周期：上下文不随装配函数返回而取消（此前 deferred cancel 会在函数
		// 返回瞬间掐断采样协程——数据面断链根因之一，#141 一并收口）。
		go probe.Run(context.Background())
	}
	if !flagOn {
		return metricsState, metricsPlaneState, metricsStore, metricsFace, nil
	}
	// events.<type> 窗口计数采样器（信号面随旗标——原 deferred cancel 同因掐断，改随进程）。
	sampler := metricsinfo.NewSampler(metricsStore, window, store.EventCountsSince)
	if sampler.Enabled() {
		go sampler.Run(context.Background())
	}
	if _, err := sch.LookupEventType(metricsrc.EventType); err != nil {
		// 注册表闸门前置：类型未注册不启动（缺口可见）
		return "unregistered", metricsPlaneState, metricsStore, metricsFace, nil
	}
	// 阈值声明面绑定（v0.33 首段；v0.45 装配段收编 BindWorkservice 一步投影；v0.47 起
	// 装配期枚举只是初值——apply 事件驱动热重绑，声明面入库即生效免重启）：文档库 WorkService
	// 对象 observation.metrics 告警面 → 桥阈值绑定；逐对象 involved=WorkService/<scope>/<name>
	//（involvedRef kind/scope/name 三段同构——owner/scope 谓词与 console 事件详情对象链可解析）。
	// 零声明/身份不完整=零绑定初值（合法等待态——apply 热激活，no-source 终态退场）。
	enumMetrics := func() ([]metricsrc.Source, error) {
		if repo == nil {
			return nil, nil
		}
		wss, err := repo.List(context.Background(), schemelib.KindWorkService, "")
		if err != nil {
			return nil, err
		}
		var srcs []metricsrc.Source
		for _, o := range wss {
			if src, ok := metricsrc.BindWorkservice(o.Scope, o.Name, o.Content); ok {
				srcs = append(srcs, src)
			}
		}
		return srcs, nil // 零告警面声明对象零绑定（等待态口径：判定静默，apply 热激活）
	}
	metricsSrcs, err := enumMetrics()
	if err != nil {
		return "", metricsPlaneState, metricsStore, metricsFace, fmt.Errorf("枚举 WorkService 阈值声明面: %w", err)
	}
	metricsState = fmt.Sprintf("on(%d)", len(metricsSrcs))
	// 桥级单样本流（v0.47：绑定表与样本流解耦——重绑只换声明不碰流，零通道抖动）；
	// 零绑定初值也照常挂流运行（等待态可热激活）。进程生命周期不随装配返回即取消。
	metricsCtx := context.Background()
	metricsBridge := metricsrc.New(bus, sch, metricsSamplePump(metricsStore.Subscribe()), metricsSrcs)
	go metricsBridge.Run(metricsCtx)
	metricsrc.StartRebind(metricsCtx, bus, metricsBridge, enumMetrics, metricsrc.RebindHooks{
		Applied: func(n int) {
			fmt.Fprintf(os.Stderr, "cored: metrics 阈值热重绑 n=%d（SystemChannel×WorkService→绑定表替换——v0.47 声明面入库即生效免重启）\n", n)
		},
		Failed: func(err error) {
			fmt.Fprintf(os.Stderr, "cored: metrics 阈值热重绑失败（保旧表+下次 apply 重试自愈）: %v\n", err)
		},
	})
	return metricsState, metricsPlaneState, metricsStore, metricsFace, nil
}

// assembleSetup 首启初始化向导装配（issue #221）：状态落 <ops 目录>/setup.json，
// scheme 落盘目标=--scheme 路径（首启时=镜像约定 /data/scheme/scheme.yaml）。
// secrets/applier 缺席=向导面能力缺席。
func assembleSetup(fl *coredFlags, secrets *secretstore.Store, applier apiserver.Applier, objects apiserver.ObjectSource, runs setup.RunDriver) *setup.Service {
	statePath := ""
	if fl != nil && fl.OpsDB != nil && *fl.OpsDB != "" {
		statePath = filepath.Join(filepath.Dir(*fl.OpsDB), "setup.json")
	}
	var sw setup.SecretWriter
	if secrets != nil {
		sw = secrets
	}
	var ap setup.Applier
	if applier != nil {
		ap = applier
	}
	schemePath := ""
	if fl != nil && fl.SchemePath != nil {
		schemePath = *fl.SchemePath
	}
	svc := setup.New(statePath, schemePath, sw, ap)
	if objects != nil {
		svc.Objects = objects // #250：安装面读全局 Provider(kind=network)/MirrorSource
	}
	if fl != nil && fl.InstallExec != nil && *fl.InstallExec == "docker" {
		socket := "/var/run/docker.sock"
		if fl.InstallSocket != nil && *fl.InstallSocket != "" {
			socket = *fl.InstallSocket
		}
		svc.Exec = setup.NewDockerExec(socket) // #238：实际执行面（缺省 mock）
		svc.ExecMode = "docker"                // #241：读面暴露 mock|docker（只回模式，不回显 socket）
		fmt.Fprintf(os.Stderr, "cored: 安装执行面=docker（socket=%s，零 shell——Engine API）\n", socket)
	}
	if runs != nil {
		svc.Runs = runs // #237：安装进度挂 default-task run
	}
	_ = svc.Load()
	svc.RecoverUpgrade() // #243：新 cored 启动时收口自升级助手写入的结果
	return svc
}

// assembleSessionChat 内置会话装配（issue #236）：状态落 <ops 目录>/chat，对象源=文档库，
// 秘密源=秘密库。三缺一时面仍在但发送会显式 503（「模型账号未配置」），不静默假装回复。
func assembleSessionChat(fl *coredFlags, objects apiserver.ObjectSource, secrets *secretstore.Store) *sessionchat.Service {
	dir := ""
	if fl != nil && fl.OpsDB != nil && *fl.OpsDB != "" &&
		!strings.HasPrefix(strings.TrimSpace(*fl.OpsDB), mariadbDSNPrefix) {
		dir = filepath.Join(filepath.Dir(*fl.OpsDB), "chat")
	} else if fl != nil && fl.MediaRoot != nil && *fl.MediaRoot != "" {
		dir = filepath.Join(*fl.MediaRoot, "chat")
	}
	if configured := strings.TrimSpace(os.Getenv("CORE_SYSTEM_CHAT_DIR")); configured != "" {
		dir = configured
	}
	var objs sessionchat.ObjectGetter
	if objects != nil {
		objs = objects
	}
	var sec sessionchat.SecretGetter
	if secrets != nil {
		sec = secrets
	}
	svc := sessionchat.New(dir, objs, sec)
	if objs != nil {
		picker := chatModelPicker{src: objs, health: &providerhealth.Current}
		svc.SelectModel = picker.selectModel
	}
	if endpoint := strings.TrimSpace(os.Getenv("CORE_CHAT_OFFICE_PREVIEW_URL")); endpoint != "" {
		preview, err := sessionchat.NewLibreOfficePreviewOps(endpoint)
		if err != nil {
			fmt.Fprintf(os.Stderr, "chat: %v\n", err)
		} else {
			svc.AttachmentOps = append(svc.AttachmentOps, preview)
		}
	}
	return svc
}

// ───────────────────────── #254 用户系统 / SSO 装配 ─────────────────────────

// userObjectSource 用户文档读面（repository.Repository / apiserver.ObjectSource 同形半边）。
type userObjectSource interface {
	Get(ctx context.Context, kind, scope, name string) (*repository.Object, error)
}

// userObject 读 User 对象（scope=global；user 锚 user/<scope>/<name> → 尾名）。
func userObject(repo userObjectSource, user string) (*repository.Object, error) {
	if repo == nil {
		return nil, fmt.Errorf("%w: 文档库未挂载", usersys.ErrAuthConfig)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	name := user
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return repo.Get(ctx, schemelib.KindUser, "global", name)
}

// userTokenRefsFn 登录凭据期望集解析（User.spec.auth.tokenRefs 现读——secret:/env: 引用形态
// 经 secretstore.Resolve 取值；connector:<name>:<op> 形态不解析成值，原词随 ConnectorRefs
// 下传 Ledger.LoginRefs 实时认证（stand-user-system#3）。声明缺席/解析失败=空集）。
func userTokenRefsFn(repo userObjectSource, resolver usersys.SecretResolver) func(string) usersys.Expectation {
	return func(user string) usersys.Expectation {
		o, err := userObject(repo, user)
		if err != nil || o == nil {
			// issue #436 缺口成因透传：主体不在册≠「读面断链」——形态据实分立（errors.Is
			// ErrNoCredentials 判定与 #307 env-token 直通零翻转）。
			if errors.Is(err, repository.ErrNotFound) {
				return usersys.Expectation{NoCredReason: fmt.Sprintf("登录主体 %s 不在册（User 对象缺席——非 tokenRefs 读面缺口）", user)}
			}
			return usersys.Expectation{NoCredReason: fmt.Sprintf("登录主体 %s 期望面读取失败: %v", user, err)}
		}
		var doc struct {
			Spec struct {
				Auth struct {
					TokenRefs []string `yaml:"tokenRefs"`
				} `yaml:"auth"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(o.Content, &doc); err != nil {
			return usersys.Expectation{NoCredReason: fmt.Sprintf("User/%s spec.auth.tokenRefs 不可解析: %v", user, err)}
		}
		if len(doc.Spec.Auth.TokenRefs) == 0 {
			return usersys.Expectation{NoCredReason: fmt.Sprintf("User/%s spec.auth.tokenRefs 未声明（对象在册但登录凭据声明缺席——先 apply tokenRefs）", user)}
		}
		plain, connectorRefs := usersys.SplitRefs(doc.Spec.Auth.TokenRefs)
		var values [][]string
		if len(plain) > 0 {
			if resolver == nil {
				// 秘密库缺席=secret:/env: 引用不可解析（缺口走登录失败/无凭据形态，不 panic）；
				// connector: 形态不受影响——实时认证不经秘密库。
				values = [][]string{{""}}
			} else {
				values = usersys.ParseRefs(resolver, plain)
			}
		}
		return usersys.Expectation{Values: values, ConnectorRefs: connectorRefs}
	}
}

// userAccountFn 主体投影（User.spec.display/roles/groups 现读；缺席=nil=会话主体兜底）。
func userAccountFn(repo userObjectSource) func(string) *usersys.Account {
	return func(user string) *usersys.Account {
		o, err := userObject(repo, user)
		if err != nil || o == nil {
			return nil
		}
		var doc struct {
			Spec struct {
				Display string   `yaml:"display"`
				Roles   []string `yaml:"roles"`
				Groups  []string `yaml:"groups"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(o.Content, &doc); err != nil {
			return nil
		}
		return &usersys.Account{User: user, Display: doc.Spec.Display, Roles: doc.Spec.Roles, Groups: doc.Spec.Groups}
	}
}

// authentikConfigFn SSO 声明现读（User/global/builtin-user spec.auth.idp——scheme 声明面；
// group→role 映射表即 idp.groupRoles）。缺席=显式缺口（503 形态可见，不猜测端点）。
func authentikConfigFn(repo userObjectSource) func() (*usersys.AuthentikConfig, error) {
	return func() (*usersys.AuthentikConfig, error) {
		o, err := userObject(repo, "user/global/"+usersys.LoginSubject)
		if err != nil || o == nil {
			return nil, fmt.Errorf("%w: User/global/%s 不在册（SSO 声明面缺席——先 apply User.spec.auth.idp）", usersys.ErrAuthConfig, usersys.LoginSubject)
		}
		var doc struct {
			Spec struct {
				Auth struct {
					IdP *usersys.AuthentikConfig `yaml:"idp"`
				} `yaml:"auth"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(o.Content, &doc); err != nil {
			return nil, fmt.Errorf("%w: User.spec.auth.idp 不可解析: %v", usersys.ErrAuthConfig, err)
		}
		if doc.Spec.Auth.IdP == nil {
			return nil, fmt.Errorf("%w: User/global/%s spec.auth.idp 未声明（SSO 登录面未开启）", usersys.ErrAuthConfig, usersys.LoginSubject)
		}
		return doc.Spec.Auth.IdP, nil
	}
}

// workflowFenceScopeLookup workflow 围栏 scope 解析面（#458 规则 24——①段/②段判定注入用）：
// 按 workflow 锚名取文档库对象行集 → 生效 scope（系统层 override 优先字典序首个 → global
// 本体 → 首个对象行——workflowDocLookup/enabled 同 precedence 口径，判定面与聚合面无双源）。
// 未挂库=nil（无围栏面——手动 run/程序化通路不收窄）；未命中=ok=false（不静默收窄）。
func workflowFenceScopeLookup(repo repository.Repository) func(string) (string, bool) {
	if repo == nil {
		return nil
	}
	return func(name string) (string, bool) {
		objs := workflowDocObjects(repo, name)
		if len(objs) == 0 {
			return "", false
		}
		for _, o := range objs {
			if o.Scope == "global" {
				return o.Scope, true
			}
		}
		return objs[0].Scope, true
	}
}

// serviceFenceRoles workflow 声明执行链的主体断言 role 集现读（#458 围栏③档——workflow
// spec.agent → AgentRefName 归一 → Agent 对象 spec.roles 现读；缺席/未声明=空=程序化通路
// 无围栏面语义不收窄）。与 grant_memory.subjectRoles 同源同形态（对象库读面各取所需，
// 归一单点=workflow.AgentRefName 零双源）。
func serviceFenceRoles(repo repository.Repository, wf string) []string {
	if repo == nil || wf == "" {
		return nil
	}
	objs := workflowDocObjects(repo, wf)
	if len(objs) == 0 {
		return nil
	}
	decl := struct {
		Spec struct {
			Agent string `yaml:"agent"`
		} `yaml:"spec"`
	}{}
	if err := yaml.Unmarshal(objs[0].Content, &decl); err != nil || decl.Spec.Agent == "" {
		return nil
	}
	agentName := workflow.AgentRefName(decl.Spec.Agent)
	if agentName == "" {
		return nil
	}
	agentObjs, err := repo.List(context.Background(), schemelib.KindAgent, "")
	if err != nil {
		return nil
	}
	for _, o := range agentObjs {
		if o.Name != agentName {
			continue
		}
		ad := struct {
			Spec struct {
				Roles []string `yaml:"roles"`
			} `yaml:"spec"`
		}{}
		if err := yaml.Unmarshal(o.Content, &ad); err != nil {
			return nil
		}
		return ad.Spec.Roles
	}
	return nil
}
