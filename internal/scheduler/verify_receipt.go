// verify_receipt.go —— 规则12「done 必须来自执行体 Verify 通过回写」的证据闸。
//
// 背景（doc-code-gaps H4）：G-08 的 session_receipt.go 让 SessionEnded 直接迁 done，
// 等于「会话终结=验收通过」，与 concepts/task-scheduler.md 规则12 终态唯一口径冲突。
// 本文件把 Verify 判定接成调度器可读的证据源：会话终结只是**触发观察**的信号，
// 迁移 done 还需同会话（或同任务锚）的 VerifyVerdict.OK=true 且带可回查证据锚。
//
// 诚实降级：证据源未装配/查询失败/未审/OK=false/锚缺席 → 一律不迁 done，status
// 留人话缺口（lastAction/lastError），发一条人注意事件（ApprovalNeeded，dedup 每任务一次）；
// 租约保留交 watchdog 既有链处置。绝不把「会话结束」冒充「验收通过」。
//
// 接线：Options.Verify（装配期）或 SetVerifySource（装配后）；nil=闸关闭的诚实降级态——
// 有会话终结但无证据时只记缺口不迁 done（不是静默放行）。RuntimeVerifySource 提供
// runtimestore.ListRuns 的一行适配（workflow.VerifyVerdict 随 run 写穿透，审计证据同源）。
package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// VerifyEvidence 一次 Verify 通过回写的证据投影（OK=false/锚空=不得作为 done 依据）。
type VerifyEvidence struct {
	OK     bool   // VerifyVerdict.OK（放行判定）
	Anchor string // 证据锚（auditId，缺席时以 run 序号合成，保证可回查）
	Note   string // 判定摘要（人读面随行）
}

// VerifySource Verify 通过回写证据的读口面（装配侧实现；内存/run 存储均可）。
type VerifySource interface {
	VerifyForTask(ctx context.Context, taskID, sessionID string) (VerifyEvidence, error)
}

// RunLister runtimestore.ListRuns 的最小口面（便于内存实现注入测试）。
type RunLister interface {
	ListRuns(limit int, since int64) ([]runtimestore.RunRow, error)
}

// verifyScanLimit 每拍证据扫描上限（与 opslog 扫描同量级；够覆盖在途 run 窗）。
const verifyScanLimit = 500

// RuntimeVerifySource 把 run 存储里的 VerifyVerdict 投影接成证据源：
// 先按 Task.status.agentSession 精确匹配 run.SessionID，再按 Involved=Task/<id> 兜底；
// 同锚多条取最新 run（列表按 run 升序，倒序遍历）。未审/不可解析=证据缺席，不猜测。
type RuntimeVerifySource struct {
	Store RunLister
}

// VerifyForTask 实现 VerifySource（只读；ctx 取消即放弃本拍扫描）。
func (v RuntimeVerifySource) VerifyForTask(ctx context.Context, taskID, sessionID string) (VerifyEvidence, error) {
	if v.Store == nil {
		return VerifyEvidence{}, fmt.Errorf("Verify 证据源未装配（run 存储缺席）")
	}
	if err := ctx.Err(); err != nil {
		return VerifyEvidence{}, err
	}
	rows, err := v.Store.ListRuns(verifyScanLimit, 0)
	if err != nil {
		return VerifyEvidence{}, fmt.Errorf("读取 run Verify 判定失败: %w", err)
	}
	// 会话锚优先（当次会话的判定才 governing）；无同会话判定时才用任务锚兜底。
	// 每轮倒序遍历取该路最新 run（列表按 run 升序）。未审/不可解析=证据缺席，不猜测。
	for pass := 0; pass < 2; pass++ {
		for i := len(rows) - 1; i >= 0; i-- {
			r := rows[i]
			if strings.TrimSpace(r.VerifyJSON) == "" {
				continue // 未审（空列）——诚实缺席
			}
			match := (pass == 0 && sessionID != "" && r.SessionID == sessionID) ||
				(pass == 1 && r.Involved == TaskKind+"/"+taskID)
			if !match {
				continue
			}
			var verdict workflow.VerifyVerdict
			if err := json.Unmarshal([]byte(r.VerifyJSON), &verdict); err != nil {
				continue // 不可解析=证据不可用，不冒充通过
			}
			anchor := strings.TrimSpace(verdict.AuditID)
			if anchor == "" {
				anchor = "run:" + strconv.FormatInt(r.Run, 10) // 无 auditId 时以 run 序号回查
			}
			return VerifyEvidence{OK: verdict.OK, Anchor: anchor, Note: verdict.Note}, nil
		}
	}
	return VerifyEvidence{}, nil // 无判定=缺证据（零冒充）
}

// SetVerifySource 装配后挂接证据源（cored 构造序：scheduler 可早于 run 存储就绪）。
func (s *Scheduler) SetVerifySource(v VerifySource) {
	if s != nil {
		s.verify = v
	}
}

// verifyForTask 证据读取单点：nil 源=显式缺口（不判 done），错误原样上抛供降级注记。
func (s *Scheduler) verifyForTask(ctx context.Context, taskID, sessionID string) (VerifyEvidence, error) {
	if s == nil || s.verify == nil {
		return VerifyEvidence{}, fmt.Errorf("Verify 证据源未装配（规则12：会话终结不得冒充验收通过）")
	}
	return s.verify.VerifyForTask(ctx, taskID, sessionID)
}

// publishVerifyGap 缺证据的人注意事件（ApprovalNeeded 既有注册类型；dedup 每任务一次，
// 与 publishStalled 同款——缺口是等人核验，不是自动放行）。
func (s *Scheduler) publishVerifyGap(id string, now time.Time) {
	et, err := s.sch.LookupEventType(eventTypeAsk)
	if err != nil {
		return // 类型未注册（旧声明面）——零事件，缺口仍在 status 可见
	}
	_ = s.bus.Publish(&eventbus.Event{
		Type: eventTypeAsk, Source: "core", Involved: TaskKind + "/" + id,
		At: now, DedupKey: "task-verify-gap:" + id, Level: et.DefaultLevel,
	})
}
