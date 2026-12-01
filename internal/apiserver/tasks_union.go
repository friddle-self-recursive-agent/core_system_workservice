package apiserver

// tasks_union.go —— 任务中心聚合扩源（issue #184「四组全空」——Task 对象与运行活动脱节
// 的读面收口；修复方向 2「tasks 页聚合扩源」：store.tasks() ∪ runs 非终态投影）。
//
// 根因：workflow run / 审批等待只存在于 runs/审批投影，Task 对象库零回写——任务中心四个
// 非终态组恒空。本件把 runs 投影为任务行（source=run chip + 深链字段 run/workflowRef），
// 与 Task 对象行同面聚合：
//
//	映射（机械）：status=running → running（正在做）；
//	             status=suspended ∧ phase=AwaitingApproval → blocked（等人，可深链审批）；
//	             status=suspended 其它（service/inner/fanout 在途）→ running + suspendWhy chip；
//	             status=queued|triggered|accepted → queued（排队）；
//	             status=failed → failed（卡住）；终态 converged|canceled → 不投影（零噪音）。
//
// 排序沿用 sortTasks（phase 活动态优先）；Task 对象行新增 source=task chip（缺省词形
// 显式化，前端新旧词形兼容——新载荷键=代际判别器口径）。写面不在此：run→Task 对象
// 落库属方向 1（本件取读面聚合，零写路径零旁路）。

import (
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheduler"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// 行来源 chip（source 字段闭合集——前端据此标注行来源与深链目标）。
const (
	taskSourceTask     = "task"     // 文档库 Task 对象（既有源）
	taskSourceRun      = "run"      // workflow run 投影（#184 扩源）
	taskSourceApproval = "approval" // 审批等待行（=run 投影 AwaitingApproval 细分 chip）
)

// runTaskRows runs 非终态投影 → 任务行（source=run；深链=run 号 + Workflow/<scope> 锚）。
func runTaskRows(st workflow.RunState) []taskRow {
	rows := make([]taskRow, 0, len(st.Runs))
	for _, r := range st.Runs {
		phase := ""
		needApproval := false
		switch r.Status {
		case workflow.RunRunning:
			phase = scheduler.PhaseRunning
		case workflow.RunSuspended:
			if workflow.Phase(r.Phase) == workflow.AwaitingApproval {
				phase = scheduler.PhaseBlocked // 等人组（可深链审批）
				needApproval = true
			} else {
				phase = scheduler.PhaseRunning // service/inner/fanout 在途=正在做
			}
		case workflow.RunTriggered:
			phase = scheduler.PhaseQueued
		case workflow.RunFailed:
			phase = scheduler.PhaseFailed
		default:
			continue // 终态（converged/canceled 等）不占任务中心
		}
		row := taskRow{
			Name:     fmt.Sprintf("run%d", r.Run),
			Scope:    r.Workflow,
			Title:    fmt.Sprintf("run%d · %s", r.Run, r.Workflow),
			Priority: "normal",
			Phase:    phase,
			Source:   taskSourceRun,
			Run:      r.Run,
			// 深链锚（run 抽屉/workflow 页跳转——前端点击进详情的真实来源，不编造）。
			WorkflowRef: "Workflow/global/" + r.Workflow,
			SuspendWhy:  r.SuspendWhy,
		}
		if needApproval {
			row.Source = taskSourceApproval // 等人 chip 细分（同 run 深链）
		}
		if r.Agent != "" {
			row.Agent = r.Agent
		}
		if r.SessionID != "" {
			row.AgentSession = r.SessionID
		}
		rows = append(rows, row)
	}
	return rows
}
