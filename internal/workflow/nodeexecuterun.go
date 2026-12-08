// nodeexecuterun.go —— nodeExecute 节点真执行面（core_design/concepts/node-execute.md v2）。
//
// 与 connectops 执行面（opsrun.go）**零复用**的独立执行单元：落 unit=nodeExecute 节点即
// 挂起（suspendWhy=nodeExecute，history 行 on=nodeExecute-run），锁外派发 NodeExecuteRunner
// （builtin/generated/script 三型由实现侧自决；产物 sha 由实现侧入 run 上下文账）；完成回执
// NodeExecuteSignal 续行（on=nodeExecute-resume / 失败 on=nodeExecute-error 留挂起）。
//
// 零翻转口径同 opsrun.go：RunOptions.NodeExecuteRunner 缺席（nil）=节点照旧纯查表推进，
// 不挂起不派发。派发为非阻塞（引擎锁内收集、锁外 goroutine），实现侧回执走本 signal。
package workflow

import "time"

// nodeExecute 信号/挂起词族（与 opsrun.go 同构——新载荷键=代际判别器，不复用 connectops 词）。
const (
	// SignalNodeExecuteDone 完成回执词形（进程内直接续行用——非总线事件类型）。
	SignalNodeExecuteDone = "NodeExecuteCompleted"
	// SuspendNodeExecute 挂起因由词（RunRecord.SuspendWhy——节点现场执行中）。
	SuspendNodeExecute = "nodeExecute"
	// EdgeNodeExecuteRun 落点迁移行词形（history on——迁移+挂起一体留痕）。
	EdgeNodeExecuteRun = "nodeExecute-run"
	// EdgeNodeExecuteResume 完成续行行词形（history on——Note=结果摘要/sha）。
	EdgeNodeExecuteResume = "nodeExecute-resume"
	// EdgeNodeExecuteError 失败行词形（history on——Note=显式错误；run 保持挂起）。
	EdgeNodeExecuteError = "nodeExecute-error"
)

// NodeExecuteRunner run 域 nodeExecute 节点执行面（可选能力——RunOptions.NodeExecuteRunner
// 挂接；nil=零翻转）。实现须非阻塞且不得回调 RunLog 同步方法持锁（完成续走 NodeExecuteSignal）。
type NodeExecuteRunner interface {
	// RunNode 一次节点执行受理：run 快照 + 落点节点投影（NodeExecute/Op/Params 随节点声明面）。
	RunNode(run RunRecord, node NodeView)
}

// nodeExecuteNodeOf 相位 → nodeExecute 执行单元节点（纯查投影；unit=nodeExecute 才命中）。
func nodeExecuteNodeOf(nodes []NodeView, phase string) (NodeView, bool) {
	for _, n := range nodes {
		if n.Phase == phase && n.Unit == "nodeExecute" {
			return n, true
		}
	}
	return NodeView{}, false
}

// NodeExecuteSignal nodeExecute 完成回执续行（进程内直接调用，不走事件面）。
// ok=true → 续行（history 行 on=nodeExecute-resume，Note=结果摘要/sha）；
// ok=false → 保持挂起（on=nodeExecute-error，Note=显式错误——缺口可见）。
// decision 判断词语义同 OpsSignal（输出 decision 字段驱动声明分叉边）。
func (r *RunLog) NodeExecuteSignal(run int64, workflowName, note string, ok bool, decision string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		rg := &r.ring[i]
		if run > 0 && rg.Run != run {
			continue
		}
		if rg.Workflow != workflowName || len(rg.Phases) == 0 {
			continue
		}
		if rg.Status != RunSuspended || rg.SuspendWhy != SuspendNodeExecute {
			continue
		}
		edge := EdgeNodeExecuteResume
		if !ok {
			edge = EdgeNodeExecuteError
		}
		histAppend(rg, rg.Phase, rg.Phase, edge)
		rg.History[len(rg.History)-1].Note = note
		if ok {
			rg.Status = RunRunning
			rg.SuspendWhy = ""
			if d := decision; d != "" {
				if next, ok2 := stepByTable(rg.Transitions, rg.Phase, d); ok2 && next != rg.Phase {
					rg.History = append(rg.History, HistoryRow{From: rg.Phase, To: next, On: d, At: stampNano(time.Now())})
					rg.Phase = next
					if sp := r.landAfterAdvanceLocked(rg, next); sp != nil {
						r.dispatchSpawnReq(*sp)
					}
				}
			}
		}
		if r.opts.Store != nil {
			persistAppend("run nodeExecute 回执", r.opts.Store.AppendRun(runToRow(*rg)))
		}
		return
	}
}

// redispatchNodeExecuteOnBoot 启动恢复重派面（issue #362 run 29313 卡 Planning 66min 实证）：
// 进程重启打断 nodeExecute 执行 goroutine 后，挂起 run 的执行面已随旧进程死亡——无重派
// 即永久悬挂（sweep.apply 缺省 false 只统计）。NewRunLog 恢复装载收尾调用一次：命中
// 「suspended ∧ suspendWhy=nodeExecute ∧ 节点投影可查」的 run 落重派留痕行
// （on=nodeExecute-run，Note=重启重派注记），锁外逐条 go RunNode（与 Advance 派发同款
// panic 屏蔽）；回执仍走 NodeExecuteSignal 同一续行。执行面缺席（nil）=零翻转。
func (r *RunLog) redispatchNodeExecuteOnBoot() {
	if r == nil || r.opts.NodeExecuteRunner == nil {
		return
	}
	type redo struct {
		run  RunRecord
		node NodeView
	}
	redos := make([]redo, 0, 4)
	r.mu.Lock()
	for i := range r.ring {
		rg := &r.ring[i]
		if rg.Status != RunSuspended || rg.SuspendWhy != SuspendNodeExecute {
			continue
		}
		node, ok := nodeExecuteNodeOf(rg.Nodes, rg.Phase)
		if !ok {
			continue
		}
		histAppend(rg, rg.Phase, rg.Phase, EdgeNodeExecuteRun)
		rg.History[len(rg.History)-1].Note = "重启恢复重派（进程重启打断 nodeExecute 执行——issue #362）"
		if r.opts.Store != nil {
			persistAppend("run nodeExecute 重启重派", r.opts.Store.AppendRun(runToRow(*rg)))
		}
		redos = append(redos, redo{run: *rg, node: node})
	}
	r.mu.Unlock()
	for _, rd := range redos {
		go func(run RunRecord, node NodeView) {
			defer func() { _ = recover() }() // panic 不崩引擎（回执失败态留挂起）
			r.opts.NodeExecuteRunner.RunNode(run, node)
		}(rd.run, rd.node)
	}
}
