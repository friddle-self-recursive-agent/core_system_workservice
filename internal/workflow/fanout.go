// fanout.go —— 批量研判派发执行面（2026-11-28 用户裁定第四形态 unit=workflow / workservice #6）。
//
// 语义：run 推进落到 unit=workflow ∧ fanout:{from,key} 节点时挂起（suspendWhy=fanout，
// history on=fanout-spawn），锁外由 FanoutLauncher 读执行计划（batch-judge 产物），
// 为每项建一条子 run（entry:sub:plan-item 锚切入、载荷带 parentRun）；子 run 序号回填父
// run.SubRuns，父 run join 挂起；全部子 run 终态后 fanout-complete 沿声明表迁移到
// merge-results 汇聚相位。run 投影新增 parentRun/subRuns 键（新载荷键=代际判别器）。
//
// 零翻转口径：RunOptions.FanoutLauncher 未挂接（nil）=旧形态（unit=workflow 节点照旧
// 纯查表推进不派发），与 VerifyGate/ServiceSpawns 同范式。
package workflow

import (
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const (
	// SuspendFanout 挂起原因词（父 run 等子 run 终态的 join 窗口）。
	SuspendFanout = "fanout"
	// EdgeFanoutSpawn 派发轨迹行（父 run 落点同轮）。
	EdgeFanoutSpawn = "fanout-spawn"
	// EdgeFanoutComplete 全子 run 终态后的汇聚迁移轨迹行（声明边 on=fanout-complete）。
	EdgeFanoutComplete = "fanout-complete"
	EdgeFanoutFailed   = "fanout-failed"
	// EdgeChildConverged 子 run 终态通知父 run 的轨迹行（子 run 侧留痕）。
	EdgeChildConverged = "child-done"
	// SubRunSpawned / SubRunTerminal 子 run 行状态形态。
	SubRunSpawned   = "spawned"
	SubRunConverged = schemelib.RunStatusConverged
	SubRunFailed    = schemelib.RunStatusFailed
)

// subRunNode 判定落点节点是否要挂起并派发嵌套 run（unit=workflow 第四形态两面）：
//   - fanout 节点（fanout:{from,key}）：读执行计划派发 N 子 run，需 FanoutLauncher 挂接
//     （缺省 nil=零翻转，节点照旧纯查表推进——#6 既有行为面不变）；
//   - 内联引用节点（workflow:<name>，无 fanout）：2026-11-29 §1.4 引用面扩展，指定
//     workflow（含 builtin）单实例嵌套 run，引擎原生不读计划——故不依赖 launcher。
//
// 两者共用 SuspendFanout 挂起态与 fanout-complete join 续行边，差异只在子 run
// 数量（多实例 vs 单实例）与 workflow 锚来源（launcher 计划 vs 节点声明）。
func (r *RunLog) subRunNode(node NodeView) bool {
	if node.Unit != schemelib.NodeUnitWorkflow {
		return false
	}
	if node.Fanout != nil {
		return r.opts.FanoutLauncher != nil
	}
	return strings.TrimSpace(node.Workflow) != ""
}

// subRunKind 落点派发形态（fanout=读计划派发；nested=内联引用单实例）。
func subRunKind(node NodeView) string {
	if node.Fanout != nil {
		return spawnKindFanout
	}
	return spawnKindNested
}

// ChildRunSpec 子 run 声明（实现侧从执行计划解析；引擎只消费机器形态，零文档库依赖）。
type ChildRunSpec struct {
	Key            string         // 计划项键（同父 run 内幂等 dedup 锚）
	Workflow       string         // 子 run 目标 workflow（空=父 workflow）
	Type           string         // 入口事件（空=sub:plan-item，命中子 spec 的 entry: 迁移行）
	Involved       string         // 子 run involved 锚（空=继承父 run）
	Payload        map[string]any // 计划项载荷（issues/scope/risk——透传留痕，不改引擎语义）
	UseParentEvent bool           // The referenced node explicitly accepts the parent's archived trigger.
}

// FanoutLauncher 派发执行面（实现侧读执行计划+解析项；非阻塞契约——Advance 锁外派发）。
// 返回空切片=计划无项（父 run 保持 join 挂起，缺口可见；实现侧可发布
// fanout-complete 信号显式放行）。
type FanoutLauncher interface {
	LaunchChildRuns(run RunRecord, node NodeView) []ChildRunSpec
}

// ChildPrepareLauncher 子 run 上下文预绑定钩子（#544 可选能力——FanoutLauncher 附加实现）：
// ChildContextOf 在子 run 受理（StartChildRunOutcome）**之前**调用，返回该子 run 的上下文
// 载荷（memo 键→值，如 planItem/planSummary）；引擎暂存，建 run 行后、入口节点派发前以
// 真实子 run 序号回调 CommitChildContext——launcher 落自己的账（RunMemo）。返回 nil=该项
// 无预绑定（零翻转）。
// #544 动机：嵌套/fanout 子 run 的入口节点（agent-cli/connector-agent 形态）在 acceptStart
// 内同步冻结 prompt 输入，而 ChildBindLauncher/NestedChildStarted 此前在子 run 建成后才
// 回调——绑定晚于输入冻结，会话拿到 missingContextFields 全缺（run 2075 实证 48s blocked
// 空运行）。预绑定把 planItem/judge 等键在受理前备好，入口节点 inputs 构建即可命中。
type ChildPrepareLauncher interface {
	ChildContextOf(parent RunRecord, item ChildRunSpec) map[string]any
	CommitChildContext(childRun int64, payload map[string]any)
}

// ChildBindLauncher 派发子 run 绑定钩子（可选能力——FanoutLauncher 附加实现）：子 run 建
// 成功后引擎同轮回调（计划项→子 run 上下文绑定——子流程节点经 run 上下文账读回自己的计划项
// 内容，launcher 无需预知子 run 序号）。实现须轻量非阻塞（派发 goroutine 内同步调用）。
// #544：本钩子现在只承担「需要子 run 序号的收尾绑定」（parentRun 键等）；内容绑定走
// ChildPrepareLauncher 预绑定面。
type ChildBindLauncher interface {
	ChildStarted(parentRun, childRun int64, item ChildRunSpec)
}

// NestedChildBinder 内联引用嵌套 run 绑定钩子（可选能力——2026-12-05 监控轮实证：dispatchNested
// 「不读执行计划、不经 launcher」致子 run 上下文账 planItem 恒缺席——developer-system
// briefing 只剩 identity，会话按不猜测纪律诚实 blocked=修复链全天空运行根因）。实现须轻量。
type NestedChildBinder interface {
	NestedChildStarted(parent RunRecord, childRun int64, item ChildRunSpec)
}

// NestedSpawnGate 引用嵌套 run 派发前裁决（可选能力——#291 根因①占位短路，2026-12-05
// 用户令「修第一条即可回收绝大部分浪费」）：父 run 无执行计划且 involved 上溯无 Repository
// 锚时，launcher 可拒绝派发——引擎不建子 run、不拉会话（此前合成占位 planItem 令子流程会话
// 全程空运行 blocked，111/114 会话 ~97% token 全损）。实现须轻量非阻塞（派发 goroutine 内
// 同步调用）。返回 allow=false 时 cause 作升级原因落父 run 轨迹并上报。
type NestedSpawnGate interface {
	AllowNestedSpawn(parent RunRecord, item ChildRunSpec) (allow bool, cause string)
}

// RefSafeKey 计划项键 → git check-ref-format 合法形态（#340）：ref:* 伪键常含冒号
// （ref:dev-flow），直接拼进分支名 agent/issue-<key> 即非法（check-ref-format exit 128，
// run 28585-28589 世代实证）。非法字符（空格 : ~ ^ ? * [ \ 控制符）归一为连字符，
// ".."、"@{" 序列拆开，结尾 '.' 与 ".lock" 后缀剥除，首段 '.' 剥除；清洗后空词=空串
// （诚实缺席）。既有合法形态（整型 issue 号等）零翻转。
func RefSafeKey(key string) string {
	k := strings.TrimSpace(key)
	var b strings.Builder
	for i := 0; i < len(k); i++ {
		ch := k[i]
		switch {
		case ch == ':' || ch == ' ' || ch == '~' || ch == '^' || ch == '?' ||
			ch == '*' || ch == '[' || ch == '\\' || ch < 0x20 || ch == 0x7f:
			b.WriteByte('-')
		case ch == '.' && i > 0 && k[i-1] == '.':
			b.WriteByte('-') // ".." 序列拆开
		default:
			b.WriteByte(ch)
		}
	}
	k = b.String()
	k = strings.TrimPrefix(k, ".") // 首段不得以 '.' 开头
	k = strings.TrimSuffix(k, ".") // 结尾不得以 '.' 结束
	k = strings.TrimSuffix(k, ".lock")
	for strings.Contains(k, "@{") {
		k = strings.ReplaceAll(k, "@{", "@-")
	}
	return k
}

// dispatchFanout 派发（锁外 goroutine——文档库 IO 不持 run 锁；panic 不崩运行环）。
func (r *RunLog) dispatchFanout(sp spawnReq) {
	if r.opts.FanoutLauncher == nil {
		return
	}
	go func(run RunRecord, node NodeView) {
		// #294-1（2026-12-06 生产实证 run 26751-26780 世代）：派发 goroutine 此前
		// `recover()` 静默吞 panic——fanout-spawn 行已落而子 run 行/父 SubRuns 零入库，
		// 父 run 永挂 SuspendFanout（join 补扫对 len(SubRuns)==0 零作用）。panic 不再
		// 静默：升级挂起（blocked-with-cause + OnEscalate），缺口可见。
		defer func() {
			if rec := recover(); rec != nil {
				r.NestedSpawnBlocked(run.Run, fmt.Sprintf(
					"fanout-deferred：派发 goroutine panic=%v——子 run 未入库，父 run （#294-1）", rec))
			}
		}()
		items := r.opts.FanoutLauncher.LaunchChildRuns(run, node)
		refs := make([]SubRunRef, 0, len(items))
		failed := make([]string, 0, len(items))
		bind, canBind := r.opts.FanoutLauncher.(ChildBindLauncher)
		// #103 派发并发上限：每父 run 一闸（0=无界直通零翻转；>0 排队，建完/失败都释放）。
		// #413 第 7 项：冲刺模式（runGovernance.sprint.enabled）下上限拉到
		// SprintFanoutMaxConcurrent（缺省 6）——只抬升不收窄（装配值已更高以装配为准）；
		// 冲刺关断=既有 --fanout-concurrency 值原样，行为面零翻转。
		limit := CurrentIssueScan().FanoutMaxConcurrent
		if g := r.governance(); g.SprintEnabled && g.SprintFanoutMaxConcurrent > limit {
			limit = g.SprintFanoutMaxConcurrent
		}
		gate := NewFanoutGate(limit)
		deadline := time.Now().Add(fanoutSpawnJoinTimeout / 4)
		for _, item := range items {
			gate.Acquire()
			id, ok, why := r.dispatchChildWithRetry(run, item, deadline)
			gate.Release()
			if why == "fanout-parent-changed" {
				return
			}
			if !ok {
				// #265 断点补面（2026-12-06）：子 run 受理被闸拒（disabled/dedup/cooldown/
				// circuit…）或建 run 后行未投影=此前静默 continue，父 run join 永挂（run
				// 25170-25237 实证：fanout-spawn 后零子 run 行、零留痕——缺口不可见）。现
				// 收集拒绝词，全项失败=父 run 升级挂起（blocked-with-cause + OnEscalate，
				// 与嵌套引用短路同范式），部分失败=拒绝词落父 run 轨迹可见。
				failed = append(failed, fmt.Sprintf("item=%s reason=%s", item.Key, why))
				continue
			}
			if canBind {
				// #544：内容绑定已由 pendingBindStaged→pendingBindCommit（StartChildRunOutcome
				// 内）预重放；此处收尾绑定只补需要子 run 序号的键（parentRun 等）——launcher
				// 实现须幂等（重复 Set 同键同值零翻转）。
				bind.ChildStarted(run.Run, id, item)
			}
			// #223 观测维度（锁内读——原实现裸读 ring 存在与 Advance/终态写的数据竞争）。
			r.mu.Lock()
			retryCount := 0
			if idx := r.indexOfRunLocked(id); idx >= 0 {
				retryCount = innerRetryCount(r.ring[idx].History)
			}
			r.mu.Unlock()
			refs = append(refs, SubRunRef{Run: id, ItemKey: item.Key, Status: SubRunSpawned, RetryCount: retryCount})
		}
		r.AttachSubRuns(run.Run, refs)
		if len(refs) == 0 {
			if len(failed) > 0 {
				// 全部子 run 受理失败：（那是缺口可见性的
				// 反面）——升级挂起待人补/人工裁决，原因逐项可读。
				r.NestedSpawnBlocked(run.Run, "fanout-deferred：子 run 全部受理失败未入库——"+
					strings.Join(failed, "; "))
				return
			}
			r.FanoutZero(run.Run) // 计划零项=显式放行（launcher 可另行发 fanout-complete 信号——零翻转兜底在引擎侧）
		}
		if r.opts.OnFanoutLaunched != nil {
			r.opts.OnFanoutLaunched(run, refs)
		}
	}(sp.run, sp.node)
}

// dispatchNested 内联引用单实例嵌套 run（2026-11-29 §1.4：unit=workflow, workflow:<name>,
// entryNode:<node>）——引擎原生：不读执行计划、不经 launcher。锁外 goroutine 建一条指定
// workflow（含 builtin）的子 run（parentRun 锚回填、entry:<事件> 切入目标节点），回填父 run
// SubRuns 供既有 fanout-complete join 续行；入口事件=引用目标 workflow 该 entryNode 节点的
// entryEvents 首项（SpecResolver 解析，零缓存现读），缺解析/缺节点时回退 entryNode 原词。
func (r *RunLog) dispatchNested(sp spawnReq) {
	go func(run RunRecord, node NodeView) {
		// #294-1：同 dispatchFanout——panic 静默吞=父 run 永 join（run 26751-26780 世代
		// fanout-spawn 已落而零子记录零留痕实证）。升级挂起缺口可见。
		defer func() {
			if rec := recover(); rec != nil {
				r.NestedSpawnBlocked(run.Run, fmt.Sprintf(
					"fanout-deferred：嵌套派发 goroutine panic=%v——子 run 未入库，父 run （#294-1）", rec))
			}
		}()
		// 触发锚逐级继承（2026-12-05 空运行根因：嵌套子 run involved 缺实体锚=briefing 无
		// issue 原文=会话诚实 blocked）——StartChildRun 缺省继承面显式化
		// #340 键卫生（2026-12-07 实证 run 28585-28589 世代）：键含冒号（ref:dev-flow）直接
		// 导致派生分支名 agent/issue-ref:dev-flow 非法（git check-ref-format 拒绝）——
		// RefSafeKey 单点清洗为合法 ref 形态（ref-dev-flow）。
		item := ChildRunSpec{Key: RefSafeKey("ref:" + node.Name), Workflow: strings.TrimSpace(node.Workflow), Involved: run.Involved}
		for _, field := range node.ContextFields {
			if field == "trigger" && run.EventID != "" {
				item.UseParentEvent = true
			}
		}
		typ := ""
		if r.opts.Specs != nil && item.Workflow != "" {
			view := r.opts.Specs.ResolveSpec(item.Workflow)
			if strings.TrimSpace(node.EntryNode) != "" {
				for _, n := range view.Nodes {
					if n.Name == strings.TrimSpace(node.EntryNode) && len(n.EntryEvents) > 0 {
						typ = n.EntryEvents[0]
						break
					}
				}
			}
		}
		if typ == "" {
			typ = strings.TrimSpace(node.EntryNode)
		}
		if typ == "" {
			typ = "sub:plan-item"
		}
		item.Type = typ
		// #291 根因①占位短路：launcher 裁决不通过=不建子 run、不派发会话——父 run 升级
		// 挂起（blocked-with-cause 落轨迹 + OnEscalate 上报），待人补真计划/人工裁决。
		if gate, okg := r.opts.FanoutLauncher.(NestedSpawnGate); okg {
			if allow, cause := gate.AllowNestedSpawn(run, item); !allow {
				r.NestedSpawnBlocked(run.Run, cause)
				return
			}
		}
		id, ok, why := r.dispatchChildWithRetry(run, item, time.Now().Add(fanoutSpawnJoinTimeout/4))
		if why == "fanout-parent-changed" {
			return
		}
		if !ok {
			// #265 断点补面：子 run 未受理/未入库（disabled/dedup/cooldown/circuit/行未
			// 投影）=此前静默 return，父 run join 永挂零留痕（run 25170-25237 实证）。
			// 现升级挂起（blocked-with-cause + OnEscalate），、缺口可见。
			r.NestedSpawnBlocked(run.Run, "fanout-deferred：嵌套子 run 受理未入库（reason="+
				why+"）——父 run ，待人补或人工裁决（EscalateResume 可续）")
			return // 建子 run 失败=父 run 升级挂起
		}
		r.AttachSubRuns(run.Run, []SubRunRef{{Run: id, ItemKey: item.Key, Status: SubRunSpawned}})
		// 2026-12-05：嵌套 run 同样绑定计划项上下文（NestedChildBinder 可选能力——launcher
		// 读父 run 执行计划回填子 run 账，service briefing 不再只剩 identity）
		if bind, okc := r.opts.FanoutLauncher.(NestedChildBinder); okc {
			bind.NestedChildStarted(run, id, item)
		}
		if r.opts.OnFanoutLaunched != nil {
			r.opts.OnFanoutLaunched(run, []SubRunRef{{Run: id, ItemKey: item.Key, Status: SubRunSpawned}})
		}
	}(sp.run, sp.node)
}

// RunOf 按 run 序号读投影（只读拷贝——fanout 桥嵌套链锚上溯消费 #340 二段；缺席=false）。
func (r *RunLog) RunOf(id int64) (RunRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := r.indexOfRunLocked(id); i >= 0 {
		run := r.ring[i]
		run.Status = run.visibleStatus()
		return run, true
	}
	return RunRecord{}, false
}

// Wait only for a transient production limit. Do not retry a denied gate, an
// unknown delivery or a cancelled parent. The whole batch shares one deadline.
func (r *RunLog) dispatchChildWithRetry(parent RunRecord, item ChildRunSpec, deadline time.Time) (int64, bool, string) {
	for {
		id, ok, why := r.StartChildRunOutcome(parent, item)
		if ok || !strings.HasPrefix(why, productionLimitReason) {
			return id, ok, why
		}
		window := r.governance().RunRateWindow
		r.prodMu.Lock()
		delay := time.Millisecond
		if len(r.prodWindow) > 0 {
			delay = max(delay, time.Until(r.prodWindow[0].Add(window)))
		}
		r.prodMu.Unlock()
		if time.Now().Add(delay).After(deadline) {
			return 0, false, why
		}
		time.Sleep(delay)
		current, exists := r.RunOf(parent.Run)
		if !exists || current.Status != RunSuspended || current.SuspendWhy != SuspendFanout || current.Phase != parent.Phase || !lastFanoutSpawnAt(current.History).Equal(lastFanoutSpawnAt(parent.History)) {
			return 0, false, "fanout-parent-changed"
		}
	}
}

// StartChildRun 建一条子 run（父 run 锚随 TriggerRecord.ParentRun 传递；dedupKey=
// fanout:<parent>:<itemKey> 同父同项幂等——重放/重启不重复建子 run）。返回子 run 序号。
func (r *RunLog) StartChildRun(parent RunRecord, item ChildRunSpec) (int64, bool) {
	id, ok, _ := r.StartChildRunOutcome(parent, item)
	return id, ok
}

// pendingBindKey 暂存槽键（同 StartChildRunOutcome dedup 形态——单点）。
func pendingBindKey(parent RunRecord, item ChildRunSpec) string {
	return fmt.Sprintf("fanout:%d:%s", parent.Run, item.Key)
}

// pendingBindStaged 受理前暂存：launcher（ChildPrepareLauncher）预写子 run 上下文内容——
// 此时子 run 序号未知，先按 dedup 键落槽。非 ChildPrepareLauncher launcher=零行为。
// 调用方**不得持 r.mu**（launcher 回调可能重入引擎读面）。
func (r *RunLog) pendingBindStaged(parent RunRecord, item ChildRunSpec) {
	p, ok := r.opts.FanoutLauncher.(ChildPrepareLauncher)
	if !ok {
		return
	}
	payload := p.ChildContextOf(parent, item)
	if payload == nil {
		return
	}
	r.mu.Lock()
	if r.pendingChildBinds == nil {
		r.pendingChildBinds = map[string]map[string]any{}
	}
	r.pendingChildBinds[pendingBindKey(parent, item)] = payload
	r.mu.Unlock()
}

// pendingBindDrop 受理失败=暂存作废（不留悬挂槽——下一拍同键重派重新暂存）。
func (r *RunLog) pendingBindDrop(parent RunRecord, item ChildRunSpec) {
	r.mu.Lock()
	delete(r.pendingChildBinds, pendingBindKey(parent, item))
	r.mu.Unlock()
}

// pendingBindCommit 建 run 行后重放暂存到真实子 run 序号（StartChildRunOutcome 收尾兜底——
// 主重放路径在 acceptStart 内 pendingBindCommitLocked，先于入口节点 defer 派发执行）。
func (r *RunLog) pendingBindCommit(parent RunRecord, item ChildRunSpec, childRun int64) {
	r.mu.Lock()
	payload, ok := r.pendingChildBinds[pendingBindKey(parent, item)]
	delete(r.pendingChildBinds, pendingBindKey(parent, item))
	r.mu.Unlock()
	if !ok || payload == nil {
		return
	}
	if p, can := r.opts.FanoutLauncher.(ChildPrepareLauncher); can {
		p.CommitChildContext(childRun, payload)
	}
}

// pendingBindCommitLocked acceptStart 锁内主重放（dedupKey 寻槽——子 run 行刚建、入口节点
// defer 派发未启）：暂存载荷经 launcher CommitChildContext 落真实子 run 序号，槽即删。
func (r *RunLog) pendingBindCommitLocked(childRun int64, dedupKey string) {
	payload, ok := r.pendingChildBinds[dedupKey]
	delete(r.pendingChildBinds, dedupKey)
	if !ok || payload == nil {
		return
	}
	if p, can := r.opts.FanoutLauncher.(ChildPrepareLauncher); can {
		p.CommitChildContext(childRun, payload)
	}
}

// StartChildRun 同 StartChildRun 并回执受理结果（#265 断点补面）：ok=false 时
// why=StartReason* 受理拒绝词（或 "run-row-missing"=受理成功但行未投影——扫描落空）。
// 实现口径：StartRun 内部再走全量受理闸（产出闸/开关/刹车/熔断/分组去重），子 run 与
// 普通触发同闸同形态——拒绝不再静默，调用方据此升级挂起或落轨迹。
func (r *RunLog) StartChildRunOutcome(parent RunRecord, item ChildRunSpec) (int64, bool, string) {
	wf := strings.TrimSpace(item.Workflow)
	if wf == "" {
		wf = parent.Workflow
	}
	typ := strings.TrimSpace(item.Type)
	if typ == "" {
		typ = "sub:plan-item"
	}
	dedup := fmt.Sprintf("fanout:%d:%s", parent.Run, item.Key)
	r.mu.Lock()
	for i := range r.ring {
		if r.ring[i].ParentRun == parent.Run && r.ring[i].DedupKey == dedup {
			id := r.ring[i].Run
			r.mu.Unlock()
			return id, true, "" // 幂等命中（重放不重复启动）
		}
	}
	// #544 预绑定暂存：launcher 在受理前把内容绑定写入 pending 槽（按 item 键）；
	// acceptStart 建 run 行后、入口节点派发（defer 队列）前同锁重放到真实子 run 序号——
	// 入口节点 inputs 冻结时 memo 键已命中（run 2075 绑定晚于冻结的 48s blocked 根因收口）。
	seq := r.seq + 1 // 预占（StartRun 内部再 seq++）——仅为判定，实际以 StartRun 回执为准
	r.mu.Unlock()
	r.pendingBindStaged(parent, item) // #544 出锁调用（launcher 回调不得持引擎锁）
	rec := TriggerRecord{
		Seq: seq, Type: typ, DedupKey: dedup, ReceivedAt: time.Now(),
		Route: "workflows/" + wf, Involved: item.Involved, ParentRun: parent.Run,
		// #352：嵌套子 run 继承父 run 的人读任务名（"#345 …"）。子 run 的 Involved 是
		// Workflow 形态（真 issue 锚只在 briefing/祖先上），#339 的 issue 锚取名在此路径
		// 落空 → hero 回退 workflow@target。父名是零网络零缓存的确定性同 issue 人读名。
		TitleHint: parent.Title,
	}
	if rec.Involved == "" {
		rec.Involved = parent.Involved
	}
	if item.UseParentEvent {
		rec.EventID = parent.EventID
	}
	out := r.StartRunOutcome(rec, ExecutorBinding{Executor: ExecWorkflow, Target: wf})
	if !out.Accepted {
		if out.Reason == "" {
			out.Reason = "start-rejected"
		}
		reason := out.Reason
		r.pendingBindDrop(parent, item) // 受理失败=暂存作废（不留悬挂槽——重派重新暂存）
		return 0, false, reason
	}
	id := out.RunID
	// #544：暂存 → 真实子 run 序号重放（同 StartRunOutcome 返回内、入口节点 defer 派发
	// 已在其内部完成——注意：acceptStart 的 defer 在返回前执行，故重放必须发生在
	// StartRunOutcome 内部。pendingBindStaged 的暂存在受理闸前落，重放由 acceptStart
	// 内联触发（见 start_run.go pendingBindCommitLocked）。此处仅兜底幂等重放路径。
	r.pendingBindCommit(parent, item, id)
	st := r.State()
	for i := len(st.Runs) - 1; i >= 0; i-- {
		if st.Runs[i].DedupKey == dedup && st.Runs[i].ParentRun == parent.Run {
			return st.Runs[i].Run, true, ""
		}
	}
	return id, true, ""
}

// AttachSubRuns 子 run 行集回填父 run。
// 早终态竞态（2026-11-29 #6）：子 run 可能在锁外派发窗口内先跑完（快速子流程/重放），
// 其 notifyParentLocked 早于本回填到达——当时父 run.SubRuns 尚无该行，信号丢失父 join
// 永久挂起。回填时按子 run 当前投影校正状态（spawned→converged/failed），并在全部终态
// 时同轮完成 join，不依赖后到的第二次信号。
func (r *RunLog) AttachSubRuns(parentRun int64, refs []SubRunRef) {
	if len(refs) == 0 {
		return
	}
	r.mu.Lock()
	idx := r.indexOfRunLocked(parentRun)
	if idx < 0 {
		r.mu.Unlock()
		return
	}
	run := &r.ring[idx]
	for _, ref := range refs {
		// 子 run 当前状态校正（已终态优先于派发时记的 spawned）。
		for i := range r.ring {
			if r.ring[i].Run != ref.Run {
				continue
			}
			switch r.ring[i].Status {
			case RunConverged:
				ref.Status = SubRunConverged
			case RunFailed:
				ref.Status = SubRunFailed
			}
			if r.ring[i].SessionID != "" {
				ref.Session = r.ring[i].SessionID
			}
			break
		}
		at := -1
		for i := range run.SubRuns {
			if run.SubRuns[i].ItemKey == ref.ItemKey || (ref.ItemKey == "" && run.SubRuns[i].Run == ref.Run) {
				at = i
				break
			}
		}
		if at >= 0 {
			run.SubRuns[at].Status = ref.Status
			if ref.Session != "" {
				run.SubRuns[at].Session = ref.Session
			}
			continue // 同 itemKey 幂等（重放不重复建行）
		}
		run.SubRuns = append(run.SubRuns, ref)
	}
	joined := r.fanoutCompleteLocked(run) // 全部终态=同轮续行（补丢失的早到信号）
	if r.opts.Store != nil {
		persistAppend("run 派发子 run 回填", r.opts.Store.AppendRun(runToRow(*run)))
		if joined {
			persistAppend("run 派发 join 续行", r.opts.Store.AppendRun(runToRow(*run)))
		}
	}
	r.mu.Unlock()
}

// FanoutZero 计划零项的显式放行（2026-11-28 批量 fan-out——judge 判「无可下发项」时父 run
// 不能永久 join 挂起：AttachSubRuns 空切片=零回填，join 判据 len(SubRuns)>0 永不满足）。
// 命中口径=当前 run 挂起 ∧ SuspendWhy=fanout ∧ SubRuns 空 → 沿声明表 fanout-complete 边
// 迁移到汇聚相位翻 running（history on=fanout-complete Note=zero-items——缺口形态如实留痕）。
// 已有子 run（非零项场景）=不作用（join 权威在 FanoutSignal）。
func (r *RunLog) FanoutZero(parentRun int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(parentRun)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	if run.Status != RunSuspended || run.SuspendWhy != SuspendFanout || len(run.SubRuns) > 0 {
		return false
	}
	next, ok := stepByTable(run.Transitions, run.Phase, EdgeFanoutComplete)
	if !ok {
		return false
	}
	histAppend(run, run.Phase, next, EdgeFanoutComplete)
	run.History[len(run.History)-1].Note = "zero-items"
	run.Phase, run.Status, run.SuspendWhy = next, RunRunning, ""
	if r.opts.Store != nil {
		persistAppend("run 派发零项直通", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return true
}

// NestedSpawnBlocked 引用嵌套派发的占位短路落点（#291 根因①）：不建子 run=父 run 永久
// join 挂起无解，故显式走 escalate-pause（相位切侧轨 Paused、SuspendWhy=escalate、blocked
// -with-cause 落轨迹），出锁后 OnEscalate 上报（人批 EscalateResume 可续）。命中即 true。
func (r *RunLog) NestedSpawnBlocked(parentRun int64, cause string) bool {
	r.mu.Lock()
	idx := r.indexOfRunLocked(parentRun)
	if idx < 0 {
		r.mu.Unlock()
		return false
	}
	run := &r.ring[idx]
	note := r.pauseForEscalateLocked(run, cause)
	if r.opts.Store != nil {
		persistAppend("run 嵌套派发占位短路（升级挂起）", r.opts.Store.AppendRun(runToRow(*run)))
	}
	r.mu.Unlock()
	if note != nil && r.opts.OnEscalate != nil &&
		r.escalateAllowed(note.run.Involved, note.reason, time.Now()) { // #294-2：同形态窗口内收敛为一条
		r.opts.OnEscalate(note.run, note.reason, note.target, note.notify)
	}
	return true
}

// FanoutSignal 子 run 终态信号（父 run join 判据）：回填 SubRuns[i].Status；全部终态
// （converged/failed）才沿声明表 fanout-complete 边迁移到汇聚相位并翻 running。
// 调用方=子 run 的父通知（notifyParentLocked）或装配层显式信号（TargetRun=父 run）。
func (r *RunLog) FanoutSignal(parentRun, childRun int64, status string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fanoutSignalLocked(parentRun, childRun, status, "")
}

// notifyParentLocked 子 run 终态（converged/failed）时通知父 run join（调用方持 r.mu；
// 在 Advance 的收束/终态落点同轮调用——join 不靠外部事件，防止子 run 被环挤出丢信号）。
// 会话锚随信号上行（SubRunRef.Session——子流程 developer-system 真 session 的父投影锚）。
func (r *RunLog) notifyParentLocked(child *RunRecord) {
	if child.ParentRun == 0 {
		return
	}
	status := SubRunConverged
	if child.Status == RunFailed {
		status = SubRunFailed
	}
	child.History = append(child.History, HistoryRow{From: child.Phase, To: child.Phase, On: EdgeChildConverged, At: stampNano(time.Now())})
	// 复用 FanoutSignal 判定体（此处已持锁——直接内联调用会重入 mutex，故走无锁内部函数）。
	r.fanoutSignalLocked(child.ParentRun, child.Run, status, child.SessionID)
}

// fanoutSignalLocked FanoutSignal 的无锁内核（notifyParentLocked 已持 r.mu）。
func (r *RunLog) fanoutSignalLocked(parentRun, childRun int64, status, session string) bool {
	idx := r.indexOfRunLocked(parentRun)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	if run.Status != RunSuspended || run.SuspendWhy != SuspendFanout {
		return false
	}
	found, allDone := false, len(run.SubRuns) > 0
	for i := range run.SubRuns {
		if run.SubRuns[i].Run == childRun {
			run.SubRuns[i].Status = status
			if session != "" {
				run.SubRuns[i].Session = session // 子 run 真会话锚随终态上行
			}
			found = true
		}
		if run.SubRuns[i].Status != SubRunConverged && run.SubRuns[i].Status != SubRunFailed {
			allDone = false
		}
	}
	if !found || !allDone || run.operatorPaused {
		if r.opts.Store != nil && found {
			persistAppend("run 派发子 run 终态", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return false
	}
	if !r.fanoutCompleteLocked(run) {
		return false
	}
	if r.opts.Store != nil {
		persistAppend("run 派发汇聚", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return true
}

// fanoutCompleteLocked 全子 run 终态时沿声明表 fanout-complete 边续行（调用方持 r.mu；
// 写穿透由各调用方在返回 true 后同轮承担）。AttachSubRuns 回填早终态与 FanoutSignal
// 后到信号共用同一判定单点，避免两处迁移语义漂移。
func (r *RunLog) fanoutCompleteLocked(run *RunRecord) bool {
	if run.operatorPaused || run.Status != RunSuspended || run.SuspendWhy != SuspendFanout || len(run.SubRuns) == 0 {
		return false
	}
	// 2026-12-01 用户裁决「fanout 父 join 改 event 触发模式」：join 判据降为 **issue 维度**——
	// 每个涉及的 issue 有 ≥1 条终态子 run 即汇聚续行（子 done 事件驱动，父不再被同 issue 的
	// 重复代际/慢子项拖尾）；滞留子项自然抵达终态时信号照收（fanoutSignalLocked 见父已非
	// fanout 挂起即零动作，不重复续行）。
	terminalByIssue := map[string]bool{}
	pendingIssue := map[string]bool{}
	for i := range run.SubRuns {
		ref := &run.SubRuns[i]
		iss := run.Involved
		stuck := false
		if idx := r.indexOfRunLocked(ref.Run); idx >= 0 {
			child := &r.ring[idx]
			if child.Involved != "" {
				iss = child.Involved
			}
			// #223 兜底：子 run 长期停在 spawned（inner-retry 死锁刷新时间戳，永不终态）——
			// 超过 childStaleJoinTimeout 未推进即按 failed 参与 join（
			// 父 Feedback 照实记缺口）。避免父 run 被死锁子流程无限拖尾。
			// The approval controller owns its deadline. Joining early would
			// turn a live human decision into a spurious failure.
			waiting := child.operatorPaused || child.Status == RunSuspended && child.Phase == "AwaitingApproval"
			if ref.Status == SubRunSpawned && !waiting && childLastProgress(child).After(time.Time{}) {
				if time.Since(childLastProgress(child)) > childStaleJoinTimeout {
					stuck = true
					terminalByIssue[iss] = true
					ref.Status = SubRunFailed // 兜底超时=按 failed 参与汇聚
					ref.RetryCount = innerRetryCount(child.History)
				}
			}
		}
		if stuck {
			continue
		}
		if ref.Status == SubRunConverged || ref.Status == SubRunFailed {
			terminalByIssue[iss] = true
		} else {
			pendingIssue[iss] = true
		}
	}
	for iss := range pendingIssue {
		if !terminalByIssue[iss] {
			return false
		}
	}
	if node, ok := nodeOfPhase(run.Nodes, run.Phase); ok && node.RequireChildSuccess {
		key := RefSafeKey("ref:" + node.Name)
		for _, child := range run.SubRuns {
			if child.ItemKey == key && child.Status == SubRunFailed {
				histAppend(run, run.Phase, string(Failed), EdgeFanoutFailed)
				run.History[len(run.History)-1].Note = fmt.Sprintf("子 run %d 失败", child.Run)
				run.Phase, run.Status, run.SuspendWhy = string(Failed), RunFailed, ""
				r.notifyParentLocked(run)
				return true
			}
		}
	}
	next, ok := stepByTable(run.Transitions, run.Phase, EdgeFanoutComplete)
	if !ok && r.opts.Specs != nil && IsBuiltin(run.Workflow) {
		// 恢复 run 的 transitions=启动时物化快照（builtin 声明演进后旧快照缺新边——
		// run 25704 实证：fanout-complete 汇聚边后补，恢复表无此行=join 永挂）。
		// builtin run 的声明权威=当前注册表：查表 miss 时按现行声明重查一次（只作用于
		// 本汇聚判定，不改写 run 的表快照）。
		view := r.opts.Specs.ResolveSpec(run.Workflow)
		next, ok = stepByTable(view.Transitions, run.Phase, EdgeFanoutComplete)
	}
	if !ok {
		return false
	}
	histAppend(run, run.Phase, next, EdgeFanoutComplete)
	run.Phase, run.Status, run.SuspendWhy = next, RunRunning, ""
	return true
}

// childStaleJoinTimeout 子 run join 兜底阈值（#223）：子流程长期停在 spawned（inner-retry 死锁
// 每轮刷新时间戳，超时闸永远测不到）→ 父 join 不再无限等待，按 failed 参与汇聚。
const childStaleJoinTimeout = 25 * time.Minute

// fanoutSpawnJoinTimeout 零子记录 join 超时闸阈值（#294-1 item1）：父 run 落 fanout-spawn 挂起
// 后超过本阈值仍 len(SubRuns)==0（派发 goroutine 丢失/panic/子 run 零入库且零升级）→ 父 run
// 失败终态收口 + Escalate。生产实证：run 26751-26780 世代 21 run 卡 suspended/fanout Executing
// 53min+、subRuns=null、零子记录零留痕——join 补扫对空 SubRuns 不作用，SweepStaleSuspended 兜底
// 阈值（fanout=60min）太慢且不带 Escalate。阈值取 10min：远小于 sweep 兜底、宽于 launcher 读
// 计划/建子 run 的合法耗时（秒级）。注意：全项受理失败路径已走 NestedSpawnBlocked（升级挂起
// 非本闸域——本闸只兜「连升级留痕都没有」的静默丢失）。
const fanoutSpawnJoinTimeout = 10 * time.Minute

// lastFanoutSpawnAt 父 run 末条 fanout-spawn 行时刻（零子记录 join 超时闸的时间锚；
// 无 spawn 行=零值——不判，诚实降级）。
func lastFanoutSpawnAt(hist []HistoryRow) time.Time {
	at := time.Time{}
	for _, h := range hist {
		if h.On != EdgeFanoutSpawn {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, h.At); err == nil {
			at = t // 取末条（多次派发=最后一次锚）
		}
	}
	return at
}

// fanoutZeroSubJoinOverdueLocked 零子记录 join 超时判定（调用方持 r.mu）：fanout 挂起父 run
// ∧ SubRuns 空 ∧ fanout-spawn 锚超时 → true（返回已等时长供留痕）。
func fanoutZeroSubJoinOverdueLocked(run *RunRecord) (time.Duration, bool) {
	if len(run.SubRuns) > 0 {
		return 0, false
	}
	at := lastFanoutSpawnAt(run.History)
	if at.IsZero() {
		return 0, false
	}
	d := time.Since(at)
	return d, d > fanoutSpawnJoinTimeout
}

// childRetryJoinBudget 父 join 子流程重试预算（#259）：任一子 run 自首个重试行起持续挂起
// 超过本阈值（与 service 挂死阈值 20min 同源）→ 父 run 不再干等，直接 failed+Escalate。
// 实际：run 1181 在 Planning 等一条「已修 issue 的空 worktree 子流程」重试了 51min。
const childRetryJoinBudget = 20 * time.Minute

// EdgeFanoutBudget 父 join 子流程预算超限终态行（history on——Note=子 run/重试时长）。
const EdgeFanoutBudget = "fanout-budget"

// firstRetryAt 子 run 首个重试行时刻（service/connectops/inner 重试皆锚——重试态起点；
// 无重试行=零值，不判）。
func firstRetryAt(hist []HistoryRow) time.Time {
	for _, h := range hist {
		switch h.On {
		case EdgeServiceRetry, EdgeOpsRetry, EdgeInnerRetry:
			at, err := time.Parse(time.RFC3339Nano, h.At)
			if err == nil {
				return at
			}
		}
	}
	return time.Time{}
}

// fanoutChildRetryOverdueLocked 父 fanout join 的子流程重试预算判定（调用方持 r.mu）：
// 任一未终态子 run **当前挂起**且自首个重试行起超过预算 → 返回该子 run 与已等时长。
// 子 run 已恢复 running=不在重试态，不判；环内查不到=无法取证，不判（诚实降级）。
func (r *RunLog) fanoutChildRetryOverdueLocked(run *RunRecord) (*RunRecord, time.Duration, bool) {
	for _, ref := range run.SubRuns {
		if ref.Status == SubRunConverged || ref.Status == SubRunFailed {
			continue
		}
		idx := r.indexOfRunLocked(ref.Run)
		if idx < 0 {
			continue
		}
		child := &r.ring[idx]
		if child.Status != RunSuspended {
			continue // 非挂起（running/终态）=不在重试态
		}
		at := firstRetryAt(child.History)
		if at.IsZero() {
			continue
		}
		if d := time.Since(at); d > childRetryJoinBudget {
			return child, d, true
		}
	}
	return nil, 0, false
}

// childLastProgress 子 run 最近推进时刻（history 末行 At —— 含 retry 行；解析失败=零值）。
func childLastProgress(run *RunRecord) time.Time {
	if run == nil || len(run.History) == 0 {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339Nano, run.History[len(run.History)-1].At)
	if err != nil {
		return time.Time{}
	}
	return at
}

// fanoutJoinBackstopLocked 每轮补扫：fanout 挂起的父 run 用环内子 run 当前回填 SubRuns
// 状态并复核 join 判据（全终态→fanout-complete 续行）。治愈 FanoutSignal 一次性信号的
// 丢失窗口（早终态竞态/环挤出/重启恢复——run 25704 全子 converged 而父永挂实证）。
// 调用方持 r.mu；返回 true=本轮完成 join（已迁移，调用方承担写穿透）。
func (r *RunLog) fanoutJoinBackstopLocked(run *RunRecord) bool {
	for i := range run.SubRuns {
		ref := &run.SubRuns[i]
		if ref.Status == SubRunConverged || ref.Status == SubRunFailed {
			continue
		}
		if idx := r.indexOfRunLocked(ref.Run); idx >= 0 {
			switch r.ring[idx].Status {
			case RunConverged:
				ref.Status = SubRunConverged
				if r.ring[idx].SessionID != "" {
					ref.Session = r.ring[idx].SessionID
				}
			case RunFailed:
				ref.Status = SubRunFailed
				if r.ring[idx].SessionID != "" {
					ref.Session = r.ring[idx].SessionID
				}
			}
		}
	}
	if !r.fanoutCompleteLocked(run) {
		return false
	}
	return true
}
