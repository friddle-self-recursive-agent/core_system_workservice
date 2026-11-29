// session_receipt.go —— Task done 判定的真实会话终结信号接线（G-08 收口——R-UX-3/4
// 可观测链「事件详情↔最近 loop↔session」与「Task done 无真实 sessionId 回填」缺口的
// 调度器侧落点）。
//
// 语义锚（SessionEnded——opslog.SessionStateEnded 会话终结词）：agent 会话（dsh/宿主拉起）
// 终结后，会话侧经既有心跳注册面把行态置 ended——session_heartbeat 行即「真实会话终结」的
// ops 权威投影。调度器每拍扫描：running/verifying 任务锚定的会话行出现 ended → **触发验收观察**；
// 仅当同会话（或同任务锚）存在 Verify 通过回写证据（verify_receipt.go，规则12：
// 「done 必须来自执行体 Verify 通过回写」）才迁 done：
//   - phase 迁移 running|verifying → done（migrations 闭合集内合法迁移——task.go 同表判别）；
//   - **agentSession 回填真实 sessionId**（行 session_id——spawn 回执 hint 缺席时由终结行
//     兜底回填；「done→agentSession 非空」机械判据的落点）；
//   - lastAction 注记终结+Verify 证据锚（审计面可见）；TaskStateChanged done 事件同拍发布；
//   - 租约出清（done=离场——租约回收面不再作用）。
//
// 缺证据（源未装配/查询失败/未审/OK=false/锚空）=**诚实降级不冒充完成**：phase 原样保留、
// lastError 写明 Verify 缺口、发 ApprovalNeeded 人注意事件（每任务 dedup 一次）、租约保留
// 交 watchdog 既有链处置。绝不以「会话结束」替代「验收通过」。
//
// 匹配两条路（先精确后兜底，零重复处置）：
//
//	① 精确=Task.status.agentSession == 行 session_id（spawn 回执 hint 已在）；
//	② 兜底=agentSession 空 ∧ 行 task_name == 任务 id（会话侧心跳携任务锚——hint 面缺席
//	  部署的回填路；回填后下拍走①不再重复）。
//
// 边界（与既有调度面同款纪律）：扫描失败=本拍跳过（可丢语义，下拍续扫）；非 running/
// verifying 任务零作用（终态不迁移——闭合集出边表权威）；行缺席/非 ended 词=零动作
// （停滞/恢复词形不是终结——判定只认 SessionEnded 语义，不冒充）。
//
// 本文件只负责「会话终结事实」；done 的证据闸在 verify_receipt.go（H4 收口）。
package scheduler

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// SessionSource 会话终结信号的读口面（opslog.SQLiteStore 满足；接口化便于测试注入——
// CancelSource 同款口径）。终结词形读经既有 AllSessionHeartbeats 投影，零新存储面。
type SessionSource interface {
	AllSessionHeartbeats(limit int) ([]opslog.SessionHeartbeat, error)
}

// observeSessionEnds 每拍会话终结扫描（Tick 尾段——done 判定与 agentSession 回填单一落点）。
// rows 一次装载逐任务复用（O(会话数) 每拍一次，不逐任务查库）。
func (s *Scheduler) observeSessionEnds(ctx context.Context, byObj map[string]*repository.Object, byPhase map[string]string, bySession map[string]string) {
	if s.sessions == nil {
		return
	}
	rows, err := s.sessions.AllSessionHeartbeats(opslog.MaxEventLimit)
	if err != nil {
		s.logf("会话终结扫描失败（本拍跳过——可丢语义下拍续扫）: %v", err)
		return
	}
	byHeartbeatSession := make(map[string]opslog.SessionHeartbeat, len(rows))
	byHeartbeatTask := make(map[string]opslog.SessionHeartbeat, len(rows))
	for _, h := range rows {
		byHeartbeatSession[h.SessionID] = h
		if tn := strings.TrimSpace(h.TaskName); tn != "" {
			byHeartbeatTask[tn] = h // 同名多会话=尾写胜（最新终结行）
		}
	}
	for id, phase := range byPhase {
		if phase != PhaseRunning && phase != PhaseVerifying {
			continue // 终态不迁移/排队态无会话可判（闭合集出边表权威）
		}
		o, ok := byObj[id]
		if !ok {
			continue
		}
		hb, ok := endedRowFor(id, bySession[id], byHeartbeatSession, byHeartbeatTask)
		if !ok {
			continue // 无终结行（会话在跑/停滞/恢复——非 SessionEnded 语义零动作）
		}
		// 会话终结=验收观察触发；done 另需 Verify 通过回写证据（规则12 H4 闸）。
		sess := hb.SessionID
		ev, verr := s.verifyForTask(ctx, id, sess)
		if verr != nil || !ev.OK || strings.TrimSpace(ev.Anchor) == "" {
			// 诚实降级：不迁 done、不清租约。status 留可查缺口（人话），ApprovalNeeded
			// 提醒人工核验；写面等值免写，下拍不刷库/不刷事件。
			reason := "证据源未装配或查询失败"
			if verr != nil {
				reason = verr.Error()
			} else if !ev.OK {
				reason = "Verify 未通过（" + ev.Note + "）"
			} else {
				reason = "Verify 证据锚缺席"
			}
			action := "会话终结（SessionEnded）但 Verify 通过证据缺席——不判 done（规则12）"
			note := "done 须 Verify 通过回写（证据锚=auditId/run）；会话终结≠验收通过；缺口：" + reason +
				"；查询锚 #/task/" + id
			patch := statusPatch{AgentSession: &sess, LastAction: &action, LastError: &note}
			if err := s.writeStatus(ctx, o, patch, "scheduler:verify-evidence-missing"); err != nil {
				s.logf("任务 %s Verify 缺口注记失败（下拍重试）: %v", id, err)
				continue
			}
			s.publishVerifyGap(id, s.now())
			s.logf("任务 %s 会话 %s 终结但缺 Verify 证据，保持现相位（不冒充 done）：%s", id, sess, reason)
			continue
		}
		// Verify 通过回写证据成立：迁移 done + 回填真实 sessionId + 证据锚随行。
		action := fmt.Sprintf("会话终结（SessionEnded）+ Verify 通过（证据锚 %s）→done（规则12）", ev.Anchor)
		patch := statusPatch{Phase: PhaseDone, AgentSession: &sess, LastAction: &action}
		cleared := ""
		patch.LastError = &cleared
		if err := s.writeStatus(ctx, o, patch, "scheduler:session-ended-verified"); err != nil {
			s.logf("任务 %s 会话终结 done 写面失败（下拍重试）: %v", id, err)
			continue
		}
		s.publishState(id, PhaseDone)
		s.mu.Lock()
		delete(s.leases, id) // done=离场：租约终止（回收面不再作用）
		s.mu.Unlock()
		s.logf("任务 %s done（会话 %s 终结 + Verify 证据 %s——agentSession 已回填）", id, sess, ev.Anchor)
	}
}

// endedRowFor 任务 id 的终结行判定（先精确后兜底；行非 ended 词=零动作——只认 SessionEnded
// 语义，停滞/恢复/升级词形不冒充终结）。
func endedRowFor(taskID, agentSession string, bySession, byTask map[string]opslog.SessionHeartbeat) (opslog.SessionHeartbeat, bool) {
	if sess := strings.TrimSpace(agentSession); sess != "" {
		if h, ok := bySession[sess]; ok && h.State == opslog.SessionStateEnded {
			return h, true // ① 精确路：任务锚定会话的终结行
		}
		return opslog.SessionHeartbeat{}, false // 锚定会话未终结——兜底路不启用（零误判）
	}
	if h, ok := byTask[taskID]; ok && h.State == opslog.SessionStateEnded {
		return h, true // ② 兜底路：hint 缺席——会话心跳携任务锚的终结行（回填源）
	}
	return opslog.SessionHeartbeat{}, false
}
