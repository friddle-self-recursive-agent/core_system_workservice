// w6resume_observe.go —— issue #90 lazy 全局恢复扫描的「会话账本活性观测面」（只新增文件，
// 不改 scheduler.go / session_receipt.go / verify_receipt.go）。
//
// 为什么需要这一面：#82 的 W5DrainAnchorAlive 只认 pid:<n> 锚（opaque dsh sessionId 一律
// 判不可证活），而 issue #90 要求对每条 suspendWhy=service run 反查其 service 会话是否仍在
// running。会话真实活性在 ops 会话心跳账面（session_heartbeat 行 = 活性租约权威投影，见
// session_receipt.go 的 SessionSource / AllSessionHeartbeats）——本文件把这个账面读口封成
// 纯函数观测面，供 cmd/cored 的 w6resume 恢复扫描注入 alive 判定。
//
// 判定纪律（红线，与 #82 一致）：
//   - ended = 会话终结事实（SessionEnded 语义），**不是完成回执**；观测为 ended 只证明
//     「会话已死」，绝不证明「节点已完成」——完成仍需 ServiceSessionCompleted 原路注入；
//   - live / long-task / healed 且 updated_at 在 freshWindow 内 = 可证活（活锚→跳过恢复）；
//   - suspected-stall / escalated / 陈旧行 / 无行 = 不可证活（诚实缺口，宁报缺口不冒充完成）；
//   - 本面只读，绝不写 run 状态、绝不发完成事件。
package scheduler

import (
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
)

// W6ResumeSessionView 会话账本对某锚的只读观测结论（事实，不含恢复决策）。
type W6ResumeSessionView struct {
	Known bool   // 账本是否有该锚行
	State string // live|long-task|healed|suspected-stall|escalated|ended（空=未知）
	Ended bool   // State==ended：会话终结事实（≠完成回执）
	Fresh bool   // 有行且 updated_at 在 now-freshWindow 之后（活性租约未过期）
	At    string // 行 updated_at 的 RFC3339Nano（空=无行）
}

// ObserveW6ResumeSession 从心跳账本行集观测某会话锚（纯函数，O(rows) 单遍）。
//
// 同名多会话取 updated_at 最新行（尾写胜）；精确锚匹配，不做 task 名兜底——恢复扫描
// 必须认准 sessionId 本身，兜底路只属于 session_receipt.go 的 done 判定，不越界借用。
func ObserveW6ResumeSession(rows []opslog.SessionHeartbeat, anchor string, now time.Time, freshWindow time.Duration) W6ResumeSessionView {
	if freshWindow <= 0 {
		freshWindow = 10 * time.Minute // 与 W6ResumeLedgerAlive 同缺省（观测/判定同窗）
	}
	anchor = strings.TrimSpace(anchor)
	if anchor == "" {
		return W6ResumeSessionView{}
	}
	var best opslog.SessionHeartbeat
	found := false
	for _, h := range rows {
		if strings.TrimSpace(h.SessionID) != anchor {
			continue
		}
		if !found || h.UpdatedAt.After(best.UpdatedAt) {
			best, found = h, true
		}
	}
	if !found {
		return W6ResumeSessionView{} // 无行=未知（不可证活）
	}
	v := W6ResumeSessionView{Known: true, State: best.State, Ended: best.State == opslog.SessionStateEnded}
	if !best.UpdatedAt.IsZero() {
		v.At = best.UpdatedAt.UTC().Format(time.RFC3339Nano)
		v.Fresh = !best.UpdatedAt.Before(now.Add(-freshWindow)) && !best.UpdatedAt.After(now)
	}
	return v
}

// W6ResumeLedgerAlive 把观测结论折算成「可证活」判定：
//   - ended / 判定态(suspected-stall|escalated) / 陈旧 / 无行 → false（不可证活，报缺口）；
//   - live / long-task / healed 且租约新鲜 → true（活锚→恢复扫描跳过）。
//
// freshWindow<=0 走缺省 10min（会话心跳租约窗口——与巡逻挂死阈值同量程；过长=死锚误判活）。
func W6ResumeLedgerAlive(v W6ResumeSessionView, now time.Time, freshWindow time.Duration) bool {
	if freshWindow <= 0 {
		freshWindow = 10 * time.Minute
	}
	if !v.Known || !v.Fresh || v.Ended {
		return false
	}
	switch v.State {
	case opslog.SessionStateLive, opslog.SessionStateLongTask, opslog.SessionStateHealed:
		return true
	default:
		return false // suspected-stall / escalated / 未知词：不可证活
	}
}

// W6ResumeAliveFromLedger 生成可注入 cmd/cored 恢复扫描的 alive 闭包（纯函数封装）。
// 调用方负责装载 rows（一次扫描装载一遍，逐候选复用；查询失败=传 nil rows 走诚实降级）。
func W6ResumeAliveFromLedger(rows []opslog.SessionHeartbeat, now time.Time, freshWindow time.Duration) func(string) bool {
	return func(anchor string) bool {
		return W6ResumeLedgerAlive(ObserveW6ResumeSession(rows, anchor, now, freshWindow), now, freshWindow)
	}
}
