// fanout_bridge.go —— 批量 fan-out 执行桥（2026-11-28 用户令「issuse是一批的。judge判断哪些
// 要下发。然后启动多个文档apply…agent继续下发agent任务。走多链条。最后交叉汇总」——
// fanout.go 第四词形的装配半边）。
//
// 链路：run 落 unit=workflow ∧ fanout 节点 → 引擎挂起（suspendWhy=fanout）→ 本桥
// LaunchChildRuns：读执行计划（batch-judge 产物——run 上下文账 planItems 优先，
// miss=WorkflowPlan 实体 plan-run<N> 回读——重启丢账仍可扇出）→ 每项一子 run
// （entry:sub:plan-item 锚切入子链 Planning；involved=项溯源锚 Repository/<repo>#<n>）；
// 子 run 建成即 ChildStarted 绑定计划项到子 run 上下文账（planItem 键——子链 apply-doc/
// developer-system 会话的输入实体）。计划零项=FanoutZero 显式放行（父 run 不挂死）。
//
// 边界：本桥只扇出不执行（子链执行=inner runner/service 桥/connectops 桥各自执行面）；
// fix 与 defer 项都扇出——defer 项在子链内走 defer 判断边直达回评（不做也有反馈），
// 扇出面不裁项（裁项=judge 的权，本桥只读计划）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fanItem 执行计划项（WorkflowPlan spec.items 词形——与 approvaldiff.planItem 同源 JSON 键，
// 本桥独立词形零跨包依赖）。
type fanItem struct {
	Key        string      `json:"key"`
	Title      string      `json:"title,omitempty"`
	Action     string      `json:"action,omitempty"`
	Reason     string      `json:"reason,omitempty"`
	Risk       string      `json:"risk,omitempty"`
	Involved   string      `json:"involved,omitempty"`
	Surface    string      `json:"surface,omitempty"`    // ui|docs|engine（#197 面判别——#216 聚类键）
	ClusterTag string      `json:"clusterTag,omitempty"` // #216 聚类标签（面词形——装配器检索同面规则一次）
	Cluster    []fanMember `json:"cluster,omitempty"`    // #216 同簇全部 issue（首项=簇头）
}

// fanMember 簇员 issue（#216 单会话顺序修；与 approvaldiff.planMember 同源 JSON 键）。
type fanMember struct {
	Key      string `json:"key"`
	Title    string `json:"title,omitempty"`
	Involved string `json:"involved,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// fanoutBridge 扇出执行桥（workflow.FanoutLauncher + workflow.ChildBindLauncher 双能力）。
type fanoutBridge struct {
	runs *workflow.RunLog      // FanoutZero 放行面（构造后注入——解环同款）
	repo repository.Repository // WorkflowPlan 实体回读（重启丢账后的读源）
	memo *workflow.RunMemo     // run 上下文账（planItems 现读 + 子 run planItem 绑定写）
	logf func(string, ...any)
}

// LaunchChildRuns 实现 workflow.FanoutLauncher（非阻塞契约——引擎锁外派发 goroutine 调用）。
func (b *fanoutBridge) LaunchChildRuns(run workflow.RunRecord, node workflow.NodeView) []workflow.ChildRunSpec {
	logf := b.logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	items := b.planItems(run)
	if len(items) == 0 {
		logf("fanout 桥计划零项（run=%d——judge 未产出可扇出计划，父 run FanoutZero 放行）", run.Run)
		return nil
	}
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
	logf("fanout 桥扇出 %d 项（run=%d workflow=%s entry=%s plan-item fix=%d defer=%d）", len(specs), run.Run, workflowName, entry, countFan(items, "fix"), countFan(items, "defer"))
	return specs
}

// clusterDirective 簇会话指令（随 planItem 载荷进 briefing——作业定义按簇头 key 建
// worktree 后仍知道簇内其余 issue 要逐个独立修）。#291 根因④：worktree/branch 词形与
// ops 桥 audit 精化同源单点——整型 issue 号=issue-<N> 既有词形；ref:* 伪键=ref-<消毒键>
// （不再生成宿主不可能落地的整型指令）。
func clusterDirective(n int) string {
	return fmt.Sprintf("同簇 %d 个 issue：逐个修复——每个 issue 用独立 worktree 与独立 branch（词形：整型 issue 号=worktrees/issue-<该 issue 号> 与 agent/issue-<该 issue 号>；非整型 ref 键=worktrees/ref-<该键> 与 agent/ref-<该键>）、独立 commit（message 首行=fix: <issue 标题> #<issue号>）；一项失败不阻塞其余，逐项给出 commit/验证证据/阻塞点。", n)
}

// fanLaunchItems judge 计划项 → 子 run 计划项（#216）：已有 cluster 的原样保留；存量单 issue
// fix 项按 surface 并簇（≤5/簇，超限拆批）；defer 项逐 issue 单列（回评解释链零成本）。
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

// ChildStarted 实现 workflow.ChildBindLauncher：计划项→子 run 上下文绑定（planItem 键——
// apply-doc/developer briefing 的读源；子 run 序号此时已定，绑定零竞态）。
func (b *fanoutBridge) ChildStarted(parentRun, childRun int64, item workflow.ChildRunSpec) {
	if b.memo == nil {
		return
	}
	m := item.Payload
	if m == nil {
		m = map[string]any{}
	}
	m["key"] = item.Key // 键随绑定补全（payload 缺 key 时子链仍可判）
	// JSON 往返归一（#216：cluster 载荷可能由 []fanMember 等具体切片写入；briefing/ops 读侧
	// 按 []any/map[string]any 读——不归一则类型断言静默失败、簇员原文不注入）。
	if raw, err := json.Marshal(m); err == nil {
		var norm map[string]any
		if json.Unmarshal(raw, &norm) == nil {
			m = norm
		}
	}
	b.memo.Set(childRun, "planItem", m)
	b.memo.Set(childRun, "parentRun", parentRun)
}

// isRepoAnchorInvolved involved 是否 Repository/<repo>#<n> 词形（嵌套链锚上溯判据）。
func isRepoAnchorInvolved(inv string) bool {
	_, _, ok := involvedRepoIssue(inv)
	return ok && strings.Contains(inv, "#")
}

// AllowNestedSpawn 实现 workflow.NestedSpawnGate（#291 根因①占位短路，2026-12-05 用户令
// 「修第一条即可回收绝大部分浪费」）：父 run 无执行计划且 involved 上溯 4 层仍无 Repository
// 锚（Proposal/Workflow 词形——briefing.issue 恒缺席，会话必然诚实 blocked=空转）→ 拒绝
// 派发，引擎不建子 run 不拉会话、父 run 升级挂起待人裁决。诚实缺席语义有 #174 先例。
func (b *fanoutBridge) AllowNestedSpawn(parent workflow.RunRecord, item workflow.ChildRunSpec) (bool, string) {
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
	// （ConnectorOps/Proposal/Workflow 词形——根因② objectSpecBrief 能把对象 spec 真实背景
	// 内联进 briefing）=会话不再盲转，放行（回退计划项以对象为背景）；锚对象不存在=真占位，
	// 维持拒绝派发（诚实缺席，#174 同语义）。
	if inv != "" && b.anchorObjectExists(inv) {
		return true, ""
	}
	return false, fmt.Sprintf("nested-ref 占位短路（#291 根因①）：父 run=%d 无执行计划且 involved 上溯 4 层无 Repository 锚（词形=%q）且锚对象不在册——此前此处合成占位 planItem 派发空转会话（111/114 会话 blocked、~97%% token 全损）；现不派发会话，待人补真计划或人工裁决后 EscalateResume", parent.Run, inv)
}

// anchorObjectExists 锚对象在册判定（involved 三/四段锚 → 对象键现查；查询面缺席或锚词形
// 解析不了=false=拒绝派发的诚实缺席面）。词形 ConnectorOps|Proposal|Workflow/<scope>/<name>。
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

// nestedAnchor 嵌套链 involved 锚上溯（嵌套链中间层 involved=Workflow 词形——Repository
// 锚在更上层触发 run 的 planItem 里，沿 parentRun 账上溯最多 4 层取真锚；取不到=返回
// 现状词形且 repo=false 诚实缺席）。
func (b *fanoutBridge) nestedAnchor(parent workflow.RunRecord) (string, bool) {
	inv := parent.Involved
	cur := parent.Run
	for depth := 0; depth < 4 && !isRepoAnchorInvolved(inv); depth++ {
		if pi := b.memo.GetMap(cur, "planItem"); pi != nil {
			if iv, _ := pi["involved"].(string); iv != "" {
				inv = iv
			}
		}
		if isRepoAnchorInvolved(inv) {
			break
		}
		nxt, _ := b.memo.Get(cur, "parentRun")
		n, _ := nxt.(int64)
		if n <= 0 {
			break
		}
		cur = n
	}
	return inv, isRepoAnchorInvolved(inv)
}

// NestedChildStarted 内联引用嵌套 run 的计划项绑定（2026-12-05 监控轮实证缺口）：绑定额=
// 父 run 执行计划（memo planItems 优先、WorkflowPlan plan-run<N> 回读）首项（含 involved
// Repository 锚——子 run involved 是 Workflow 词形，briefing.issue 靠它回补 issue 原文）；
// 多于一顶=clusterIssues 全量随行（单会话顺序修，与 #216 同口径）。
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
		// 回退：父 run 自身即计划（单 issue 直触发——involved Repository/<repo>#<n> + note），
		// judge/plan 面尚未落 WorkflowPlan 实体时不得放空——planItem 缺席=会话诚实 blocked=空转。
		// （非 Repository 锚的占位合成已由 AllowNestedSpawn 在派发前短路——能走到这里的
		// 无计划回退必然上溯得了真锚。）
		inv, _ := b.nestedAnchor(parentRun)
		items = []fanItem{{Key: item.Key, Involved: inv,
			Title:  "父 run 触发目标（" + inv + "）",
			Reason: "嵌套引用链无独立计划实体——按 involved 锚执行"}}
	}
	// 计划项全量随行（子链自身 fanout launcher 读 planItems 复用——逐 issue 子链绑定由
	// ChildStarted 既有路径承接）
	if rawAll, err := json.Marshal(items); err == nil {
		var normAll []fanItem
		if json.Unmarshal(rawAll, &normAll) == nil && len(normAll) > 0 {
			b.memo.Set(childRun, "planItems", normAll)
		}
	}
	first := items[0]
	m := map[string]any{"key": first.Key, "title": first.Title, "action": first.Action,
		"reason": first.Reason, "risk": first.Risk, "involved": first.Involved, "surface": first.Surface}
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
	// 前已落账），但嵌套 ref:* 子链 fanout 前不跑 approvaldiff——子链 briefing/ops 读
	// run.ParentRun 的 planSummary 恒缺席（judge 键缺失=会话不知道父链判了什么）。沿
	// parentRun 账上溯 ≤4 层取最近非空 planSummary 透传回填子 run 账（briefing 读侧同拍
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

// planItems 执行计划读取（run 上下文账 planItems 优先——judge 同进程刚产出；miss=
// WorkflowPlan 实体 plan-run<N> 回读——重启丢账后 launcher 独立成扇）。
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
	o, err := b.repo.Get(context.Background(), "WorkflowPlan", "global", fmt.Sprintf("plan-run%d", run.Run))
	if err != nil || o == nil {
		return nil
	}
	return parsePlanItems(string(o.Content))
}

// decodeItems 上下文账值 → 计划项（JSON 往返——approvaldiff.planItem 词形独立化）。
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

// itemPayload 计划项 → 子 run 载荷（透传留痕——map 词形供上下文绑定与查询面）。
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
