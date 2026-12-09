// joinsnapshot.go —— 扇出-join 终态快照注入的装配半边（issue #32）。
//
// 引擎 fanout-complete 边收敛后，父 run 相位迁到 merge-results（executor=inner）——
// 本装饰器在 RunInner 派发前同拍调用 RunLog.MaterializeJoinSnapshot，把子链终态
// 结构化快照落到父 run 投影（History 侧车写穿透）。之后 approvaldiff.Runner.runMerge
// 只读这份快照，不再逐条现查 Runs.State（N+1 消除）。非 merge-results 节点直通零动作；
// Runs 未注入/未收敛=零动作，merge 自然降级旧现查路径（零翻转）。
package approvaldiff

import "github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"

// MergeOp merge-results 的 op 词形（声明面与 runner.go runMerge 分派同源单一值）。
const MergeOp = "merge-results"

// JoinSnapshotAgent InnerAgentRunner 装饰器：join 收敛点注入子链终态快照。
// 装配层构造序=Runner 早于 RunLog，故 Runs 后置注入（同 main.go 内其它桥的解环范式）。
type JoinSnapshotAgent struct {
	Inner workflow.InnerAgentRunner
	Runs  *workflow.RunLog
}

// RunInner 实现 workflow.InnerAgentRunner：merge-results 节点先落快照再直通内层执行。
func (a *JoinSnapshotAgent) RunInner(run workflow.RunRecord, node workflow.NodeView) (string, error) {
	if a != nil && a.Runs != nil && node.Op == MergeOp {
		a.Runs.MaterializeJoinSnapshot(run.Run) // 未收敛/缺席=零动作（不冒充落定）
	}
	if a == nil || a.Inner == nil {
		return "", nil
	}
	return a.Inner.RunInner(run, node)
}

// SetInnerRequestKey 实现 workflow.InnerRequestKeyed：幂等键移交直通内层（#294-5 item5——
// 装饰器不吞能力面，否则引擎断言落空=幂等键零移交）。
func (a *JoinSnapshotAgent) SetInnerRequestKey(run workflow.RunRecord, node workflow.NodeView, key string) {
	if keyed, ok := a.Inner.(workflow.InnerRequestKeyed); ok {
		keyed.SetInnerRequestKey(run, node, key)
	}
}
