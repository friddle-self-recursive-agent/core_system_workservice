// setup_runs.go —— 安装进程挂到真 run 上（issue #237）。
//
// 现象：初始化向导的安装进度只写 Task 对象与 setup.json，「流程运行」页看不到任何 run——
// 用户要的「default-task 内置 workflow 把安装过程落地」只剩相位词借用，没有真运行记录。
//
// 本文件把 RunLog 的三个既有入口接成安装驱动面（零新语义、零旁路判定）：
//   - StartRun：以 route=workflows/default-task 受理一条 run（受理即沿序列前进到 Analyzing）；
//   - Advance：走引擎自己的逐段推进器（查表 advance 边）；
//   - ResumeSignal：落到闸锚 AwaitingApproval 时，用「提交安装」这一次人工动作作为
//     ApprovalGranted 续行（不是绕过审批，是把人已点过的那次批准记进 run 历史）。
package main

import (
	"fmt"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// installRuns 安装 run 驱动（setup.RunDriver 实现）。
type installRuns struct {
	rl *workflow.RunLog
}

// Start 受理一条 default-task run 并返回 run 序号（受理即前进到第二相位）。
func (a *installRuns) Start(task, target, scale string) (int64, error) {
	if a == nil || a.rl == nil {
		return 0, fmt.Errorf("run 引擎未装配")
	}
	before := a.maxRun()
	now := time.Now()
	a.rl.StartRun(workflow.TriggerRecord{
		EventID:    "setup-" + task,
		Type:       schemelib.EventTypeTaskStateChanged,
		DedupKey:   "setup/" + task,
		Source:     "setup",
		Involved:   "Task/global/" + task,
		Level:      "info",
		At:         now,
		ReceivedAt: now,
		Route:      "workflows/default-task",
		CC:         "",
	}, workflow.ExecutorBinding{})
	id := a.maxRun()
	if id <= before {
		return 0, fmt.Errorf("run 未落环（route=workflows/default-task 未解析出相位？）")
	}
	return id, nil
}

// Advance 推进一步（闸锚自动按「提交安装」这一次人工批准续行），返回当前相位/状态。
func (a *installRuns) Advance(runID int64) (string, string) {
	if a == nil || a.rl == nil || runID <= 0 {
		return "", ""
	}
	a.rl.Advance()
	if rec, ok := a.find(runID); ok && rec.Status == workflow.RunSuspended &&
		rec.Phase == string(workflow.AwaitingApproval) {
		// 人在向导里点「提交安装」= 对这条安装 run 的批准；把它作为 ApprovalGranted 信号
		// 记进 run 历史（resume 走的是引擎声明表里的审批边，不是直改相位）。
		a.rl.ResumeSignal(workflow.TriggerRecord{
			EventID: "setup-approve-" + fmt.Sprint(runID), Type: schemelib.EventTypeApprovalGranted,
			Involved: "Workflow/global/default-task", TargetRun: runID, Source: "setup",
			At: time.Now(), ReceivedAt: time.Now(),
		})
		a.rl.Advance()
	}
	rec, _ := a.find(runID)
	return rec.Phase, rec.Status
}

// Snapshot 当前 run 投影（相位/状态；缺席=空串诚实）。
func (a *installRuns) Snapshot(runID int64) (string, string) {
	rec, _ := a.find(runID)
	return rec.Phase, rec.Status
}

// Record 安装向导的回滚/重试留痕落到既有 run history（on=rollback/retry，note=回了什么）。
func (a *installRuns) Record(runID int64, on, note string) error {
	if a == nil || a.rl == nil {
		return fmt.Errorf("run 引擎未装配")
	}
	if runID <= 0 {
		return fmt.Errorf("run 序号为空")
	}
	if !a.rl.AppendHistory(runID, on, note) {
		return fmt.Errorf("run #%d 不在环内", runID)
	}
	return nil
}

func (a *installRuns) find(runID int64) (workflow.RunRecord, bool) {
	st := a.rl.State()
	for _, r := range st.Runs {
		if r.Run == runID {
			return r, true
		}
	}
	return workflow.RunRecord{}, false
}

func (a *installRuns) maxRun() int64 {
	st := a.rl.State()
	var max int64
	for _, r := range st.Runs {
		if r.Run > max {
			max = r.Run
		}
	}
	return max
}
