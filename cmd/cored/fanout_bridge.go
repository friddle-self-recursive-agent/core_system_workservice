// fanout_bridge.go —— 批量 fan-out 执行桥（2026-11-28 用户令「issuse是一批的。judge判断哪些
// 要下发。然后启动多个文档apply…agent继续下发agent任务。走多个子流程条。最后聚合汇总」——
// fanout.go 第四形态的装配半边）。
//
// 链路：run 落 unit=workflow ∧ fanout 节点 → 引擎挂起（suspendWhy=fanout）→ 本桥
// LaunchChildRuns：读执行计划（batch-judge 产物——run 上下文账 planItems 优先，
// miss=WorkflowPlan 实体 plan-run<N> 回读——重启数据丢失仍可派发）→ 每项一子 run
// （entry:sub:plan-item 锚切入子流程 Planning；involved=项溯源锚 Repository/<repo>#<n>）；
// 子 run 建成即 ChildStarted 绑定计划项到子 run 上下文账（planItem 键——子流程 apply-doc/
// developer-system 会话的输入实体）。计划零项=FanoutZero 显式放行（父 run 不挂死）。
//
// 边界：本桥只派发不执行（子流程执行=inner runner/service 桥/connectops 桥各自执行面）；
// fix 与 defer 项都派发——defer 项在子流程内走 defer 判断边直达回帖（不做也有反馈），
// 派发面不裁项（裁项=judge 的权，本桥只读计划）。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// fanItem 执行计划项（WorkflowPlan spec.items 形态——与 approvaldiff.planItem 同源 JSON 键，
// 本桥独立形态零跨包依赖）。
type fanItem struct {
	Key        string      `json:"key"`
	Title      string      `json:"title,omitempty"`
	Action     string      `json:"action,omitempty"`
	Reason     string      `json:"reason,omitempty"`
	Risk       string      `json:"risk,omitempty"`
	Involved   string      `json:"involved,omitempty"`
	Surface    string      `json:"surface,omitempty"`    // ui|docs|engine（#197 面判别——#216 聚类键）
	ClusterTag string      `json:"clusterTag,omitempty"` // #216 聚类标签（面形态——装配器检索同面规则一次）
	Cluster    []fanMember `json:"cluster,omitempty"`    // #216 同簇全部 issue（首项=簇头）

	// #340 实体注入面（嵌套 ref:* 回退计划项专用——briefing.planItem 拿到非空实体而非裸键）：
	Repo    string `json:"repo,omitempty"`    // involved 锚解析出的仓词（owner/repo 或裸 repo）
	Number  int64  `json:"number,omitempty"`  // involved issue 号（>0 时键已归一为整型形态）
	Summary string `json:"summary,omitempty"` // issue 正文摘要（截断——briefing.issue 仍有全文）
	Verify  string `json:"verify,omitempty"`  // issue 验收段原文（正文「验收」标题段；缺席=空词不编造）

	// #386 页级 fanout 锚（fanout.from=page-audit:routes 时注入——每子流程只审计一页）：
	// 页面锚随 planItem 进子流程 briefing，audit-pages 节点按 route 单页审计。
	Route         string `json:"route,omitempty"`
	ExpectState   string `json:"expectState,omitempty"`
	ExpectActions string `json:"expectActions,omitempty"`
}

// fanMember 簇员 issue（#216 单会话顺序修；与 approvaldiff.planMember 同源 JSON 键）。
type fanMember struct {
	Key      string `json:"key"`
	Title    string `json:"title,omitempty"`
	Involved string `json:"involved,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// fanoutBridge 派发执行桥（workflow.FanoutLauncher + workflow.ChildBindLauncher 双能力）。
type fanoutBridge struct {
	runs   *workflow.RunLog                       // FanoutZero 放行面（构造后注入——解环同款）
	lookup func(int64) (workflow.RunRecord, bool) // run 投影读缝（测试注入；nil=直读 runs.RunOf——#340 二段锚上溯）
	repo   repository.Repository                  // WorkflowPlan 实体回读（重启数据丢失后的读源）
	memo   *workflow.RunMemo                      // run 上下文账（planItems 现读 + 子 run planItem 绑定写）
	logf   func(string, ...any)
}

// LaunchChildRuns 实现 workflow.FanoutLauncher（非阻塞契约——引擎锁外派发 goroutine 调用）。
func (b *fanoutBridge) LaunchChildRuns(run workflow.RunRecord, node workflow.NodeView) []workflow.ChildRunSpec {
	logf := b.logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	items := b.planItems(run)
	// #386 页级 fanout（用户裁决方向 enumerate-pages → 每页一个 audit-pages 子流程）：
	// fanout.from=page-audit:routes 时读 enumerate 落 run 上下文账的路由清单，一页一项——
	// 每项带页面锚 route/expectState/expectActions（#340 实体注入同款），子流程只审该页。
	// 非该形态的 fanout 节点零翻转（原样读执行计划）。
	if node.Fanout != nil && node.Fanout.From == routeMemoKey {
		if pg := b.pageRouteItems(run, node); len(pg) > 0 {
			items = pg
		}
	}
	if len(items) == 0 {
		logf("fanout 桥计划零项（run=%d——judge 未产出可派发计划，父 run FanoutZero 放行）", run.Run)
		return nil
	}
	// #340 三段（2026-12-07 run 28705-28712 世代实证）：计划面伪锚壳项在派发前归一——
	// 键=ref:*/ref-* 伪锚形态、action 空、involved 非 Repository 锚的项原样派发=子流程会话
	// blocked 空运行（第 10-12 次同型）。先沿父流程上溯实体锚（≤6 跳含 run.ParentRun）注入实体、
	// 键归一整型 issue 号；全链无锚=改写为 action=defer 的明确口径项（issue-judge 现行
	// 「不下发也要反馈」形态），不再留空壳。真计划（实体在册）零翻转。
	items = b.normalizePseudoShellItems(run, items)
	workflowName := ""
	entry := "sub:plan-item"
	if node.Fanout != nil {
		if node.Fanout.Workflow != "" {
			workflowName = node.Fanout.Workflow
		}
		if node.Fanout.Entry != "" {
			entry = node.Fanout.Entry
		}
	}
	specs := make([]workflow.ChildRunSpec, 0, len(items))
	// #216 面聚类（2026-12-01 用户令「类似的分配到同一个 workflow 的 agent 来处理」）：
	// judge 已按「同面 + 同文件域」合并的 plan-item 原样一项一子 run（一个会话顺序修全簇）；
	// 存量计划（judge 未聚类）按 Surface 兼容并簇——每簇 ≤5，超限拆批。子 run 键恒为簇头
	// issue 号（不是 cluster:<surface>:<key>）：作业定义的 worktrees/issue-<N> 才能落地。
	for _, it := range fanLaunchItems(items) {
		key := strings.TrimSpace(it.Key)
		if key == "" && len(it.Cluster) > 0 {
			key = strings.TrimSpace(it.Cluster[0].Key)
		}
		if key == "" {
			continue
		}
		m := itemPayload(it)
		m["key"] = key
		if it.Surface != "" {
			m["surface"] = it.Surface
		}
		if it.ClusterTag != "" {
			m["clusterTag"] = it.ClusterTag
		}
		if len(it.Cluster) > 1 {
			m["cluster"] = it.Cluster
			m["clusterDirective"] = clusterDirective(len(it.Cluster))
		}
		specs = append(specs, workflow.ChildRunSpec{
			Key:      key,
			Workflow: workflowName, // 空=父 workflow（fanout.go StartChildRun 缺省口径）
			Type:     entry,
			Involved: it.Involved, // 空=继承父 run involved
			Payload:  m,
		})
	}
	logf("fanout 桥派发 %d 项（run=%d workflow=%s entry=%s plan-item fix=%d defer=%d）", len(specs), run.Run, workflowName, entry, countFan(items, "fix"), countFan(items, "defer"))
	return specs
}

// clusterDirective 簇会话指令（随 planItem 载荷进 briefing——作业定义按簇头 key 建
// worktree 后仍知道簇内其余 issue 要逐个独立修）。#291 根因④：worktree/branch 形态与
// ops 桥 audit 精化同源单点——整型 issue 号=issue-<N> 既有形态；ref:* 伪键=ref-<消毒键>
// （不再生成宿主不可能落地的整型指令）。
func clusterDirective(n int) string {
	return fmt.Sprintf("同簇 %d 个 issue：逐个修复——每个 issue 用独立 worktree 与独立 branch（形态：整型 issue 号=worktrees/issue-<该 issue 号> 与 agent/issue-<该 issue 号>；非整型 ref 键=worktrees/ref-<该键> 与 agent/ref-<该键>）、独立 commit（message 首行=fix: <issue 标题> #<issue号>）；一项失败不阻塞其余，逐项给出 commit/验证证据/阻塞点。", n)
}

// fanLaunchItems judge 计划项 → 子 run 计划项（#216）：已有 cluster 的原样保留；存量单 issue
// fix 项按 surface 并簇（≤5/簇，超限拆批）；defer 项逐 issue 单列（回帖解释链零成本）。
func fanLaunchItems(items []fanItem) []fanItem {
	const maxCluster = 5
	groups := map[string][]fanItem{}
	var order []string
	for _, it := range items {
		if it.Action != "fix" || len(it.Cluster) > 1 || strings.TrimSpace(it.ClusterTag) != "" {
			continue // 新代 judge 已给聚类标签（含单 issue 项）——原样一项一子 run，不二次并簇
		}
		sf := strings.TrimSpace(it.Surface)
		if sf == "" {
			sf = "engine"
		}
		if _, ok := groups[sf]; !ok {
			order = append(order, sf)
		}
		groups[sf] = append(groups[sf], it)
	}
	// 先登记每项所属簇块（保持首次出现顺序），再按原顺序/簇块顺序输出。
	type block struct {
		items   []fanItem
		emitted bool
	}
	var blocks []block
	blockOf := map[string]int{}
	for _, sf := range order {
		g := groups[sf]
		for len(g) > 0 {
			n := len(g)
			if n > maxCluster {
				n = maxCluster
			}
			b := block{items: append([]fanItem(nil), g[:n]...)}
			idx := len(blocks)
			blocks = append(blocks, b)
			for _, it := range b.items {
				blockOf[it.Key] = idx
			}
			g = g[n:]
		}
	}
	var out []fanItem
	for _, it := range items {
		if it.Action != "fix" || len(it.Cluster) > 1 || strings.TrimSpace(it.ClusterTag) != "" {
			out = append(out, it)
			continue
		}
		idx, ok := blockOf[it.Key]
		if !ok || blocks[idx].emitted {
			continue
		}
		blocks[idx].emitted = true
		out = append(out, mergeFanCluster(blocks[idx].items))
	}
	return out
}

// mergeFanCluster 兼容并簇（存量单 issue 计划）：簇头=首项，Cluster 含全部成员。
func mergeFanCluster(members []fanItem) fanItem {
	if len(members) == 0 {
		return fanItem{}
	}
	head := members[0]
	head.Cluster = make([]fanMember, 0, len(members))
	for _, m := range members {
		head.Cluster = append(head.Cluster, fanMember{Key: m.Key, Title: m.Title, Involved: m.Involved, Reason: m.Reason})
		if head.Surface == "" {
			head.Surface = m.Surface
		}
	}
	head.ClusterTag = head.Surface
	if head.ClusterTag == "" {
		head.ClusterTag = "engine"
	}
	return head
}

// ChildContextOf 实现 workflow.ChildPrepareLauncher（#544 预绑定——受理前备好内容载荷）：
// fanout 路径=item.Payload 原样（LaunchChildRuns 已带全量计划项）；嵌套路径=父 run 计划
// 回读（planItems 复数 miss→planItem 单数兜底→祖父 run plan-run<parentRun> 实体回读→
// involved 锚回退 enrich），planSummary 沿父链上溯透传。返回的键在受理闸前落暂存槽，
// acceptStart 建行后 CommitChildContext 以真实子 run 序号落账——入口节点 inputs 冻结时
// memo 键已命中（run 2075 missingContextFields 全缺根因收口）。
func (b *fanoutBridge) ChildContextOf(parent workflow.RunRecord, item workflow.ChildRunSpec) map[string]any {
	m := item.Payload
	if m == nil {
		m = map[string]any{}
	}
	if v, ok := m["key"]; !ok || v == "" {
		m["key"] = item.Key
	}
	// 嵌套引用路径（payload 空/缺 involved 实体）：按父 run 计划回读补全——与 NestedChildStarted
	// 同一套读源（planItems 复数 → planItem 单数 → plan-run 实体 → 锚回退），保证预绑定与
	// 收尾绑定同词形。
	if len(item.Payload) == 0 {
		if filled := b.nestedChildContext(parent, item); filled != nil {
			m = filled
		}
	}
	if s := b.planSummaryInherited(parent); s != "" {
		m["judge"] = s
	}
	out := map[string]any{"planItem": m, "parentRun": parent.Run}
	if raw, err := json.Marshal(m); err == nil {
		var norm map[string]any
		if json.Unmarshal(raw, &norm) == nil && len(norm) > 0 {
			out["planItem"] = norm
		}
	}
	return out
}

// CommitChildContext 实现 workflow.ChildPrepareLauncher（#544 重放——真实子 run 序号落账）。
func (b *fanoutBridge) CommitChildContext(childRun int64, payload map[string]any) {
	if b.memo == nil || childRun <= 0 {
		return
	}
	for k, v := range payload {
		b.memo.Set(childRun, k, v)
	}
}

// nestedChildContext 嵌套子 run 上下文回读（#544——#340 二段键形缺口的读侧收口）：
// 父 run 账 planItems（复数）优先 → 父 run 账 planItem（单数，上一代绑定残留）
// → 祖父 run WorkflowPlan 实体（plan-run<parentRun>——run 2058 无 plan-run2058 的
// 实证形态）→ involved 锚回退 enrich（Repository/<repo>#<n> 实体注入）。
func (b *fanoutBridge) nestedChildContext(parent workflow.RunRecord, item workflow.ChildRunSpec) map[string]any {
	var items []fanItem
	if b.memo != nil {
		if v, ok := b.memo.Get(parent.Run, "planItems"); ok {
			items = decodeItems(v)
		}
		if len(items) == 0 {
			if pi := b.memo.GetMap(parent.Run, "planItem"); pi != nil {
				m := map[string]any{}
				for k, v := range pi {
					m[k] = v
				}
				// involved 带 Repository 锚=走 enrich（键归一整型/实体注入——gh 直读失败=
				// 字段如实缺席但键形与 action 仍落地，与 #340 锚测同判据）。
				if inv, _ := pi["involved"].(string); isRepoAnchorInvolved(inv) {
					fb := fanItem{Involved: inv}
					if k, _ := pi["key"].(string); k != "" {
						fb.Key = k
					}
					return itemPayload(b.enrichRefFallback(fb))
				}
				return m
			}
		}
	}
	if len(items) == 0 && b.repo != nil {
		anchor := parent
		for depth := 0; depth < 4; depth++ {
			o, err := b.repo.Get(context.Background(), schemelib.KindWorkflowPlan, "global", fmt.Sprintf("plan-run%d", anchor.Run))
			if err == nil && o != nil {
				if parsed := parsePlanItems(string(o.Content)); len(parsed) > 0 {
					items = parsed
					break
				}
			}
			next := anchor.ParentRun
			if next <= 0 || next >= anchor.Run {
				break
			}
			rec, ok := b.runOf(next)
			if !ok {
				rec = workflow.RunRecord{Run: next}
			}
			anchor = rec
		}
	}
	if len(items) > 0 {
		first := items[0]
		for _, it := range items { // 命中本子 run involved 的项优先（同父多项场景）
			if it.Involved == parent.Involved {
				first = it
				break
			}
		}
		m := itemPayload(first)
		m["key"] = first.Key
		return m
	}
	// 锚回退（#340 三段同形）：involved 解析 Repository 锚=实体注入项；解析失败=defer 明确
	// 口径项（不派 blocked 空运行壳）。
	inv := item.Involved
	if inv == "" {
		inv = parent.Involved
	}
	fb := fanItem{Key: item.Key, Involved: inv}
	if _, num, ok := involvedRepoIssue(inv); ok && num > 0 {
		fb = b.enrichRefFallback(fb)
		return itemPayload(fb)
	}
	fb = noAnchorDeferItem(fb)
	return itemPayload(fb)
}

// planSummaryInherited judge 结论沿父链上溯透传（#291 根因③读侧预绑定同形——≤4 层）。
func (b *fanoutBridge) planSummaryInherited(parent workflow.RunRecord) string {
	if b.memo == nil {
		return ""
	}
	for cur, depth := parent.Run, 0; depth < 4; depth++ {
		if s := b.memo.GetString(cur, "planSummary"); s != "" {
			return s
		}
		nxt, _ := b.memo.Get(cur, "parentRun")
		n, _ := nxt.(int64)
		if n <= 0 {
			if rec, ok := b.runOf(cur); ok {
				n = rec.ParentRun
			}
		}
		if n <= 0 || n >= cur {
			break
		}
		cur = n
	}
	return ""
}

// ChildStarted 实现 workflow.ChildBindLauncher：计划项→子 run 上下文绑定（planItem 键——
// apply-doc/developer briefing 的读源；子 run 序号此时已定，绑定零竞态）。
// #544：内容键（planItem/judge）已由 ChildContextOf→CommitChildContext 预绑定落账；
// 本收尾只补 parentRun 键与页级路由锚（幂等 Set 零翻转）。
func (b *fanoutBridge) ChildStarted(parentRun, childRun int64, item workflow.ChildRunSpec) {
	if b.memo == nil {
		return
	}
	m := item.Payload
	if m == nil {
		m = map[string]any{}
	}
	m["key"] = item.Key // 键随绑定补全（payload 缺 key 时子流程仍可判）
	// JSON 往返归一（#216：cluster 载荷可能由 []fanMember 等具体切片写入；briefing/ops 读侧
	// 按 []any/map[string]any 读——不归一则类型断言静默失败、簇员原文不注入）。
	if raw, err := json.Marshal(m); err == nil {
		var norm map[string]any
		if json.Unmarshal(raw, &norm) == nil {
			m = norm
		}
	}
	b.memo.Set(childRun, "planItem", m)
	b.memo.Set(childRun, "parentRun", parentRun) // #544 int64 形态单点（ChildStarted 形参已是 int64；walk 读侧断言 int64 同形）
	// #386 页级隔离：页锚随绑定落子 run 的 page-audit:routes 账——子流程 audit-pages 节点
	// （routesFromMemo: true）只读本页路由，单页预算小、失败页可增量补跑。
	if rt, _ := m["route"].(string); rt != "" {
		b.memo.Set(childRun, routeMemoKey, []string{rt})
	}
}

// isRepoAnchorInvolved involved 是否 Repository/<repo>#<n> 形态（嵌套链锚上溯判据）。
func isRepoAnchorInvolved(inv string) bool {
	_, _, ok := involvedRepoIssue(inv)
	return ok && strings.Contains(inv, "#")
}

// isPseudoRefKey 伪锚键形态判定（#340 三段）：ref:* 裸键（LLM 计划伪锚原形态）与
// ref-* 清洗形态（RefSafeKey 后、dispatchNested "ref:"+node.Name 合成键）——非整型
// issue 号、非真实实体键。整型 issue 号等真实键零命中。
func isPseudoRefKey(k string) bool {
	k = strings.TrimSpace(k)
	return strings.HasPrefix(k, "ref:") || strings.HasPrefix(k, "ref-")
}

// pseudoRefShell 伪锚壳项判定（#340 三段）：键=伪锚形态 ∧ action 空 ∧ involved 非
// Repository 锚 ∧ 实体注入字段全缺——原样派发必然子流程会话 blocked 空运行的形态。
func pseudoRefShell(it fanItem) bool {
	return isPseudoRefKey(it.Key) && strings.TrimSpace(it.Action) == "" &&
		!isRepoAnchorInvolved(it.Involved) && it.Repo == "" && it.Number <= 0
}

// noAnchorDeferItem 伪锚壳项无 Repository 锚时的明确口径项（#340 三段——不阻断会话）：
// action=defer（issue-judge 现行「不下发也要回帖反馈」形态，fix|defer 二形态之一），
// reason 写明无锚原因与会话口径（回帖说明即可、不得 blocked 空运行/不得自造目标）；
// 键与 involved 保持现状形态。
func noAnchorDeferItem(it fanItem) fanItem {
	it.Action = "defer"
	it.Title = "无 Repository 锚的伪锚触发（" + strings.TrimSpace(it.Key) + "）——skip：不下发修复链"
	it.Reason = "无 Repository/<repo>#<n> 实体锚（父流程上溯 ≤6 跳含 run.ParentRun 均无实体锚；" +
		"触发锚=" + strings.TrimSpace(it.Involved) + " 为自引用/对象形态）——按 judge 现行 defer 形态裁决 skip：" +
		"不构成 develop 目标，不下发修复链；直接回帖说明无锚原因（verdict=done 带 skip 结论），" +
		"不得 blocked 空运行、不得自造实现与验证条件。"
	return it
}

// normalizePseudoShellItems 计划面伪锚壳项派发前归一（#340 三段——fanout 派发面）：
// 壳项先沿父流程上溯实体锚注入实体（键归一整型 issue 号）；全链无锚=改写 action=defer
// 明确口径项。非壳项（真实体/已有 action）零翻转。
func (b *fanoutBridge) normalizePseudoShellItems(run workflow.RunRecord, items []fanItem) []fanItem {
	out := make([]fanItem, 0, len(items))
	for _, it := range items {
		if !pseudoRefShell(it) {
			out = append(out, it)
			continue
		}
		if inv, ok := b.nestedAnchor(run); ok {
			it.Involved = inv
			it = b.enrichRefFallback(it)
		} else {
			it = noAnchorDeferItem(it)
		}
		out = append(out, it)
	}
	return out
}

// AllowNestedSpawn 实现 workflow.NestedSpawnGate（#291 根因①占位短路，2026-12-05 用户令
// 「修第一条即可回收绝大部分浪费」）：父 run 无执行计划且 involved 上溯 4 层仍无 Repository
// 锚（Proposal/Workflow 形态——briefing.issue 恒缺席，会话必然诚实 blocked=空运行）→ 拒绝
// 派发，引擎不建子 run 不拉会话、父 run 升级挂起待人裁决。诚实缺席语义有 #174 先例。
func (b *fanoutBridge) AllowNestedSpawn(parent workflow.RunRecord, item workflow.ChildRunSpec) (bool, string) {
	if item.UseParentEvent && parent.EventID != "" {
		return true, "" // This node uses the archived event as input instead of a generated plan.
	}
	if b.memo == nil {
		return true, "" // 无账可查=维持现状（不误伤）
	}
	if items := b.planItems(parent); len(items) > 0 {
		return true, "" // 真计划在册=原样放行
	}
	inv, repo := b.nestedAnchor(parent)
	if repo {
		return true, "" // 上溯得 Repository 锚=单 issue 直触发合法回退面
	}
	// 2026-12-06 用户令「一堆 subagent 停下来的。启动吧」：非 Repository 锚但锚对象真实在册
	// （ConnectorOps/Proposal/Workflow 形态——根因② objectSpecBrief 能把对象 spec 真实背景
	// 内联进 briefing）=会话不再盲转，放行（回退计划项以对象为背景）；锚对象不存在=真占位，
	// 维持拒绝派发（诚实缺席，#174 同语义）。
	if inv != "" && b.anchorObjectExists(inv) {
		return true, ""
	}
	return false, fmt.Sprintf("nested-ref 占位短路（#291 根因①）：父 run=%d 无执行计划且 involved 上溯 4 层无 Repository 锚（形态=%q）且锚对象不在册——此前此处合成占位 planItem 派发空运行会话（111/114 会话 blocked、~97%% token 全损）；现不派发会话，待人补真计划或人工裁决后 EscalateResume", parent.Run, inv)
}

// anchorObjectExists 锚对象在册判定（involved 三/四段锚 → 对象键即时查询；查询面缺席或锚形态
// 解析不了=false=拒绝派发的诚实缺席面）。形态 ConnectorOps|Proposal|Workflow/<scope>/<name>。
func (b *fanoutBridge) anchorObjectExists(inv string) bool {
	if b.repo == nil {
		return false
	}
	seg := strings.Split(strings.TrimSpace(inv), "/")
	if len(seg) < 3 {
		return false
	}
	kind := seg[0]
	name := seg[len(seg)-1]
	if kind == "Repository" {
		return false // Repository 锚不在此查（走 involvedRepoIssue 面）
	}
	o, err := b.repo.Get(context.Background(), kind, seg[len(seg)-2], name)
	return err == nil && o != nil
}

// nestedAnchor 嵌套链 involved 锚上溯（#340 二段：嵌套链中间层 involved 是 ConnectorOps/
// Workflow 形态——实体锚只在 gh-issue-trigger fanout 父 run 的 involved 上。一段版只读 memo
// planItem.involved，而该键会被上一代 NestedChildStarted 写入 ConnectorOps 壳——上溯永远
// 失败（run 28686/28690 世代实证）。现逐跳直读祖先 run 投影 involved（b.runs.RunOf），
// memo planItem 只认 Repository 实体锚（ConnectorOps 形态不作锚、不据此编造字段）；链上游
// 走 memo parentRun、缺席回退 run 投影 ParentRun。取不到=返回现状形态且 repo=false 诚实缺席）。
func (b *fanoutBridge) nestedAnchor(parent workflow.RunRecord) (string, bool) {
	inv := parent.Involved
	cur := parent.Run
	for depth := 0; depth < 6 && !isRepoAnchorInvolved(inv); depth++ {
		// #340 二段：祖先 run 投影 involved 直读（dispatchNested 继承链会把 ConnectorOps/
		// Workflow 形态逐层下传——实体锚只在 gh-issue-trigger fanout 父 run 的 involved 上）
		if rec, ok := b.runOf(cur); ok {
			if isRepoAnchorInvolved(rec.Involved) {
				return rec.Involved, true
			}
			if rec.Involved != "" {
				inv = rec.Involved
			}
		}
		if pi := b.memo.GetMap(cur, "planItem"); pi != nil {
			if iv, _ := pi["involved"].(string); iv != "" {
				inv = iv
			}
			if isRepoAnchorInvolved(inv) {
				return inv, true
			}
		}
		nxt, _ := b.memo.Get(cur, "parentRun")
		n, _ := nxt.(int64)
		if n <= 0 {
			if rec, ok := b.runOf(cur); ok {
				n = rec.ParentRun
			}
		}
		if n <= 0 {
			break
		}
		cur = n
	}
	return inv, isRepoAnchorInvolved(inv)
}

// runOf 按 run 序号读投影（lookup 测试缝优先；runs 未注入=缺席）。
func (b *fanoutBridge) runOf(id int64) (workflow.RunRecord, bool) {
	if b.lookup != nil {
		return b.lookup(id)
	}
	if b.runs == nil {
		return workflow.RunRecord{}, false
	}
	return b.runs.RunOf(id)
}

// NestedChildStarted 内联引用嵌套 run 的计划项绑定（2026-12-05 监控轮实证缺口）：绑定额=
// 父 run 执行计划（memo planItems 优先、WorkflowPlan plan-run<N> 回读）首项（含 involved
// Repository 锚——子 run involved 是 Workflow 形态，briefing.issue 靠它回补 issue 原文）；
// 多于一顶=clusterIssues 全量随行（单会话顺序修，与 #216 同口径）。
// #544：内容键（planItem/judge）已由 ChildContextOf→CommitChildContext 在入口节点派发前
// 预绑定落账——本函数 planItems miss 时回退读 planItem 单数与祖父 run plan-run 实体
// （nestedChildContext 同读源），不再只剩锚壳回退；幂等重 Set 零翻转。
func (b *fanoutBridge) NestedChildStarted(parentRun workflow.RunRecord, childRun int64, item workflow.ChildRunSpec) {
	if b.memo == nil {
		return
	}
	defer func() {
		if b.logf != nil {
			b.logf("NestedChildStarted parent=%d(child involved=%q) child=%d key=%s", parentRun.Run, parentRun.Involved, childRun, item.Key)
		}
	}()
	items := b.planItems(parentRun)
	if len(items) == 0 {
		// #544 读侧收口：planItems 复数 miss → planItem 单数（上一代绑定残留）→ 祖父 run
		// plan-run 实体（nestedChildContext 同读源）——judge 计划明细不再只走锚壳回退。
		if ctxItem := b.nestedChildContext(parentRun, item); ctxItem != nil {
			if inv, _ := ctxItem["involved"].(string); isRepoAnchorInvolved(inv) {
				if raw, err := json.Marshal(ctxItem); err == nil {
					var norm map[string]any
					if json.Unmarshal(raw, &norm) == nil && len(norm) > 0 {
						b.memo.Set(childRun, "planItem", norm)
						b.memo.Set(childRun, "parentRun", parentRun.Run)
						return
					}
				}
			}
		}
		// 回退：父 run 自身即计划（单 issue 直触发——involved Repository/<repo>#<n> + note），
		// judge/plan 面尚未落 WorkflowPlan 实体时不得放空——planItem 缺席=会话诚实 blocked=空运行。
		// （非 Repository 锚的占位合成已由 AllowNestedSpawn 在派发前短路；但锚对象在册的
		// ConnectorOps 自引用链会放行——上溯仍可能取不到实体锚，见下。）
		inv, ok := b.nestedAnchor(parentRun)
		fb := fanItem{Key: item.Key, Involved: inv,
			Title:  "父 run 触发目标（" + inv + "）",
			Reason: "嵌套引用链无独立计划实体——按 involved 锚执行"}
		// #340 实体注入（2026-12-07 run 28585-28589 世代实证）：回退项此前 action/surface
		// 全空且键=ref:* 裸键——会话按既有 blocked 纪律（「action/surface 全空的 ref:dev-flow
		// 空锚不构成 develop 目标」）必然诚实 blocked=fix 链零 commit 空运行。现把 involved
		// issue 的实体（号/标题/正文摘要/期望 diff 面/验收条件）注入计划项字段；键归一为
		// 整型 issue 号（分支形态 agent/issue-<N> 可落地）。锚不可解析/gh 直读失败=字段
		// 如实缺席（不编造——#174 同语义），会话既有纪律原样守门不放松。
		// #340 三段（2026-12-07 run 28705-28712 世代实证）：二段的「必然上溯得了实体锚」
		// 前提被证伪——锚对象在册（ConnectorOps 自引用）放行后全链仍无 Repository 锚，
		// 回退项落成 action/surface 全空壳（第 10-12 次同型 blocked）。无锚时改写为
		// action=defer 明确口径项，不留空壳让会话 blocked 空运行。
		if !ok {
			fb = noAnchorDeferItem(fb)
		}
		items = []fanItem{b.enrichRefFallback(fb)}
	} else if _, _, ok := involvedRepoIssue(items[0].Involved); !ok {
		// #340 二段（2026-12-07 run 28686/28690 世代实证）：子项有「计划」但首项 involved 是
		// ConnectorOps 形态壳项——绑定链照走、锚解析失败、action/surface 如实缺席，会话依旧
		// blocked。沿父流程上溯实体锚（Repository/<repo>#<n>），把 issue 实体注入壳项并把子项
		// involved 归位实体锚（ConnectorOps 形态不作锚、不据此编造字段）；真计划（首项已含
		// Repository 锚）零翻转。
		// #340 三段：上溯仍取不到实体锚且首项是伪锚壳形态=同款改写 action=defer 明确口径
		// 项（非伪锚形态的真实计划项不动——尊重计划面原词）。
		if inv, oka := b.nestedAnchor(parentRun); oka {
			shell := items[0]
			shell.Involved = inv
			items[0] = b.enrichRefFallback(shell)
		} else if pseudoRefShell(items[0]) {
			items[0] = noAnchorDeferItem(items[0])
		}
	}
	// 计划项全量随行（子流程自身 fanout launcher 读 planItems 复用——逐 issue 子流程绑定由
	// ChildStarted 既有路径承接）
	if rawAll, err := json.Marshal(items); err == nil {
		var normAll []fanItem
		if json.Unmarshal(rawAll, &normAll) == nil && len(normAll) > 0 {
			b.memo.Set(childRun, "planItems", normAll)
		}
	}
	first := items[0]
	// #340：实体注入字段（repo/number/summary/verify）随绑定进账——briefing.planItem
	// 拿到完整实体而非裸键（只透传七键会让注入面在最后一跳静默丢失）。
	m := map[string]any{"key": first.Key, "title": first.Title, "action": first.Action,
		"reason": first.Reason, "risk": first.Risk, "involved": first.Involved, "surface": first.Surface}
	if first.Repo != "" {
		m["repo"] = first.Repo
	}
	if first.Number > 0 {
		m["number"] = first.Number
	}
	if first.Summary != "" {
		m["summary"] = first.Summary
	}
	if first.Verify != "" {
		m["verify"] = first.Verify
	}
	if raw, err := json.Marshal(m); err == nil {
		var norm map[string]any
		if json.Unmarshal(raw, &norm) == nil {
			b.memo.Set(childRun, "planItem", norm)
		}
	}
	if len(items) > 1 {
		mem := make([]map[string]any, 0, len(items))
		for _, it := range items {
			mem = append(mem, map[string]any{"key": it.Key, "title": it.Title, "involved": it.Involved})
		}
		if pi := b.memo.GetMap(childRun, "planItem"); pi != nil {
			pi["clusterIssues"] = mem
			b.memo.Set(childRun, "planItem", pi)
		}
	}
	b.memo.Set(childRun, "parentRun", parentRun.Run)
	// #291 根因③：judge 判定正文唯一写点=approvaldiff runner memo planSummary（批内 fanout
	// 前已入库），但嵌套 ref:* 子流程 fanout 前不跑 approvaldiff——子流程 briefing/ops 读
	// run.ParentRun 的 planSummary 恒缺席（judge 键缺失=会话不知道父流程判定内容）。沿
	// parentRun 账上溯 ≤4 层取最近非空 planSummary 透传回填子 run 账（briefing 读侧同轮
	// 补「本 run 账直读」——上溯结果就地取用，不再依赖隔层 ParentRun 命中）。
	for cur, depth := parentRun.Run, 0; depth < 4; depth++ {
		if s := b.memo.GetString(cur, "planSummary"); s != "" {
			b.memo.Set(childRun, "planSummary", s)
			break
		}
		nxt, _ := b.memo.Get(cur, "parentRun")
		n, _ := nxt.(int64)
		if n <= 0 {
			break
		}
		cur = n
	}
}

// enrichRefFallback 嵌套 ref:* 回退计划项 → 实体注入项（#340）：involved 锚解析
// Repository/<repo>#<n> 成功时——键归一整型 issue 号（worktree/branch 形态
// worktrees/issue-<N> / agent/issue-<N> 直接可落地，键卫生在源头闭合）、action=fix、
// surface=issue 全文面判别（workflow.SurfaceOf——ui/docs/engine 缺省 engine）、
// summary/verify=issue 正文摘要与验收段。解析失败=原样返回（诚实缺席）。
func (b *fanoutBridge) enrichRefFallback(fb fanItem) fanItem {
	repo, num, ok := involvedRepoIssue(fb.Involved)
	if !ok || num <= 0 {
		return fb
	}
	fb.Repo, fb.Number = repo, num
	if n := strconv.FormatInt(num, 10); n != "" && n != fb.Key {
		fb.Key = n // 键=issue 号：派生分支名 agent/issue-<N> 合法且与会话自绕形态同源
	}
	fb.Action = "fix"
	text := ghIssueText(b.repo, repo, num)
	if text == "" {
		return fb // gh 直读失败：锚形态在场、正文如实缺席（briefing.issue 路各自上报原因）
	}
	if i := strings.Index(text, "\n"); i > 0 {
		fb.Title = strings.TrimSpace(text[:i]) // "#<n> <标题>" 首行
	}
	fb.Summary = issueSummary(text, 800)
	fb.Verify = issueVerifySection(text)
	fb.Surface = workflow.SurfaceOf(text)
	return fb
}

// issueSummary issue 原文 → 正文摘要（首行标题后的正文，去空行压缩、限长截断——
// planItem 载荷不吞全文，全文仍在 briefing.issue）。
func issueSummary(text string, limit int) string {
	lines := strings.Split(text, "\n")
	if len(lines) > 0 {
		lines = lines[1:] // 剥 "#<n> <标题>" 首行
	}
	var keep []string
	n := 0
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		keep = append(keep, ln)
		n += len(ln) + 1
		if n >= limit {
			break
		}
	}
	s := strings.Join(keep, "\n")
	if len(s) > limit {
		s = s[:limit]
	}
	return s
}

// issueVerifySection issue 原文 → 验收段（「验收」标题行起至下一同级标题止——verify
// 条件实体随 planItem.verify 进 briefing；缺席=空词不编造）。
func issueVerifySection(text string) string {
	lines := strings.Split(text, "\n")
	var out []string
	in := false
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "#") {
			heading := strings.TrimLeft(t, "#")
			heading = strings.TrimSpace(heading)
			isVerify := strings.Contains(heading, "验收") || strings.Contains(heading, "acceptance") ||
				strings.Contains(strings.ToLower(heading), "acceptance")
			if in {
				break // 已在验收段遇下一标题=段结束
			}
			in = isVerify
			if in {
				continue
			}
			continue
		}
		if in {
			out = append(out, ln)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// planItems 执行计划读取（run 上下文账 planItems 优先——judge 同进程刚产出；miss=
// WorkflowPlan 实体 plan-run<N> 回读——重启数据丢失后 launcher 独立成扇）。
func (b *fanoutBridge) planItems(run workflow.RunRecord) []fanItem {
	if b.memo != nil {
		if v, ok := b.memo.Get(run.Run, "planItems"); ok {
			if items := decodeItems(v); len(items) > 0 {
				return items
			}
		}
	}
	if b.repo == nil {
		return nil
	}
	// A plan on the new run takes precedence, even if it intentionally has no items.
	for {
		o, err := b.repo.Get(context.Background(), schemelib.KindWorkflowPlan, "global", fmt.Sprintf("plan-run%d", run.Run))
		if err == nil && o != nil {
			return parsePlanItems(string(o.Content))
		}
		if !errors.Is(err, repository.ErrNotFound) || run.ReplayOf <= 0 || run.ReplayOf >= run.Run {
			return nil
		}
		original, ok := b.runOf(run.ReplayOf)
		if !ok {
			original = workflow.RunRecord{Run: run.ReplayOf}
		}
		run = original
	}
}

// decodeItems 上下文账值 → 计划项（JSON 往返——approvaldiff.planItem 形态独立化）。
func decodeItems(v any) []fanItem {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var items []fanItem
	if json.Unmarshal(b, &items) != nil {
		return nil
	}
	return items
}

// parsePlanItems 计划实体原文 → 计划项（items 段 "- {json}" 行——approvaldiff.planDoc 写形回读）。
func parsePlanItems(content string) []fanItem {
	var items []fanItem
	inItems := false
	for _, line := range strings.Split(content, "\n") {
		s := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(s, "items:"):
			inItems = true
		case inItems && strings.HasPrefix(s, "- {") && strings.HasSuffix(s, "}"):
			var it fanItem
			if json.Unmarshal([]byte(s[2:]), &it) == nil && it.Key != "" {
				items = append(items, it)
			}
		}
	}
	return items
}

// pageRouteItems #386 页级 fanout：enumerate 落 run 上下文账（page-audit:routes）的路由清单
// → 每页一项 fanItem。键=路由清洗形态（git ref 合法），载荷带页面锚 route/expectState/
// expectActions（来自节点 params.navSequence，同路由匹配）——子流程 briefing/audit-pages 读回
// 只审该页；一页失败不拖垮整站（join 记失败页），失败页可按键增量补跑。
func (b *fanoutBridge) pageRouteItems(run workflow.RunRecord, node workflow.NodeView) []fanItem {
	if b.memo == nil {
		return nil
	}
	v, ok := b.memo.Get(run.Run, routeMemoKey)
	if !ok {
		return nil
	}
	routes := decodeRoutes(v)
	if len(routes) == 0 {
		return nil
	}
	anchors := pageAnchors(node.Params)
	out := make([]fanItem, 0, len(routes))
	for _, rt := range routes {
		key := pageRouteKey(rt)
		if key == "" {
			continue
		}
		a := anchors[rt]
		out = append(out, fanItem{
			Key: key, Action: "fix", Involved: run.Involved,
			Title:         "审计页面 " + rt,
			ClusterTag:    key, // 每页独立一子流程（fanLaunchItems 按非空 ClusterTag 原样透传，不再并簇）
			Route:         rt,
			ExpectState:   a.ExpectState,
			ExpectActions: a.ExpectActions,
		})
	}
	return out
}

// pageAnchor 页面锚（node.params.navSequence 逐项 —— route/expectState/expectActions）。
type pageAnchor struct {
	Route         string `json:"route"`
	ExpectState   string `json:"expectState"`
	ExpectActions string `json:"expectActions"`
}

// pageAnchors 节点 params.navSequence → route→锚 映射（JSON 往返，容忍 []any/map[string]any 读侧形态）。
func pageAnchors(params map[string]any) map[string]pageAnchor {
	out := map[string]pageAnchor{}
	if params == nil {
		return out
	}
	raw, err := json.Marshal(params["navSequence"])
	if err != nil {
		return out
	}
	var seq []pageAnchor
	if json.Unmarshal(raw, &seq) != nil {
		return out
	}
	for _, a := range seq {
		if r := strings.TrimSpace(a.Route); r != "" {
			out[r] = a
		}
	}
	return out
}

// decodeRoutes 上下文账值 → 路由清单（JSON 往返，容忍 []string / []any 读侧形态）。
func decodeRoutes(v any) []string {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var routes []string
	if json.Unmarshal(b, &routes) != nil {
		return nil
	}
	out := routes[:0]
	for _, r := range routes {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	return out
}

// pageRouteKey 路由 → git ref 合法子流程键（#340 形态卫生同源 RefSafeKey）：
// "#/workflows?x=1" → "page-workflows-x-1"，去重防子流程键碰撞与非法分支名。
func pageRouteKey(route string) string {
	s := strings.TrimSpace(route)
	s = strings.TrimPrefix(s, "#")
	s = strings.Trim(s, "/")
	s = strings.ReplaceAll(s, "/", "-")
	s = strings.ReplaceAll(s, "?", "-")
	s = strings.ReplaceAll(s, "=", "-")
	s = strings.ReplaceAll(s, "&", "-")
	if s == "" {
		return ""
	}
	return workflow.RefSafeKey("page-" + s)
}

// itemPayload 计划项 → 子 run 载荷（透传留痕——map 形态供上下文绑定与查询面）。
func itemPayload(it fanItem) map[string]any {
	b, err := json.Marshal(it)
	if err != nil {
		return map[string]any{"key": it.Key}
	}
	m := map[string]any{}
	if json.Unmarshal(b, &m) != nil {
		return map[string]any{"key": it.Key}
	}
	return m
}

// countFan 动作计数（日志词面）。
func countFan(items []fanItem, action string) int {
	n := 0
	for _, it := range items {
		if it.Action == action {
			n++
		}
	}
	return n
}
