package workflow

import (
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// landUnitLocked 统一受理首步和后续迁移的执行节点落点。一个相位可声明多个
// 节点，两条路径原有的优先级不同。按单元取首个匹配项，缺可选执行器时
// 继续尝试下一种单元。handled=true 且请求为空表示已经记录了失败。
func (r *RunLog) landUnitLocked(run *RunRecord, next string, at time.Time, entry bool) (*spawnReq, bool) {
	type lookup func([]NodeView, string) (NodeView, bool)
	order := [...]lookup{serviceNodeOf, opsNodeOf, nodeExecuteNodeOf, agentCLINodeOf}
	if entry {
		order = [...]lookup{opsNodeOf, nodeExecuteNodeOf, serviceNodeOf, agentCLINodeOf}
	}
	for _, find := range order {
		node, ok := find(run.Nodes, next)
		if !ok {
			continue
		}
		var kind, why, failure string
		row := HistoryRow{From: run.Phase, To: next}
		switch node.Unit {
		case schemelib.NodeUnitService:
			row.On, kind, why = EdgeServiceSpawn, spawnKindService, SuspendService
			if r.opts.ServiceSpawns == nil {
				// 首步允许未接入 service，后续迁移按 #174 显式失败。
				if entry {
					continue
				}
				failure = "service 执行单元无作业通路：ServiceSpawner 未挂接（runtime.spawnBridges.serviceSpawn 全缺席）——作业不执行，显式失败（#174；R-ENG-24 形态对齐）"
			}
		case schemelib.NodeUnitConnectops:
			row.On, kind, why = EdgeOpsRun, spawnKindOps, SuspendOps
			if r.opts.ConnectOpsRunner == nil {
				if !IsDeliveryOp(node.Op) {
					continue
				}
				failure = opsNoPathNote(node.Op)
			}
			row.Evidence = opsAnchorEvidence(node)
		case schemelib.NodeUnitNodeExecute:
			row.On, kind, why = EdgeNodeExecuteRun, spawnKindNodeExecute, SuspendNodeExecute
			if r.opts.NodeExecuteRunner == nil {
				if !requiresNodeExecution(node) {
					continue
				}
				row.On, failure = EdgeNodeExecuteError, "NodeExecute 执行器未启用"
			}
		case schemelib.NodeUnitAgent:
			row.On, kind, why = EdgeAgentCLISpawn, spawnKindAgentCLI, SuspendAgentCLI
			if r.agentCLISpawner(node) == nil {
				if node.Connector == "" && node.PrerequisiteRef == "" {
					continue
				}
				row.On, failure = EdgeAgentCLIError, "ConnectorOps Agent 执行器未启用"
			}
		default:
			continue
		}

		row.At, row.Note = stampNano(at), failure
		run.History = append(run.History, row)
		run.Phase = next
		if failure != "" {
			run.Status, run.SuspendWhy = RunFailed, ""
			if !entry {
				r.notifyParentLocked(run)
			}
			return nil, true
		}
		run.Status, run.SuspendWhy = RunSuspended, why
		return &spawnReq{kind: kind, run: *run, node: node}, true
	}
	return nil, false
}
