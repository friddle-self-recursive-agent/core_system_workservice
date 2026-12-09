// batchdedup230.go —— 批触发事件的 ingest 分组口径（issue #230）。
//
// 活体（2026-12-01 17:37）：巡检用 corectl 发了一条无 issue 尾段的批触发事件
// `Repository/global/<repo>`（dedupKey=batch-incubator-… 唯一），2 分钟内零新 run。
// 原父 run 级 join（issue #227）只按 workflow+仓库+窗口判定：窗口内只要有在途
// gh-issue-trigger 父 run，任何第二入口都只落 batch-join。对「同一批 issue 的两个
// 即时/timer 入口」这是对的；对**无 issue 锚的批事件**却是误吞——它的天然分组键就是
// 自己的 dedupKey，不是「repo 里那个无 issue 分组」。
//
// 本节把批事件从父 run join 里分流出来，按 dedupKey 单独分桶：
//   - 不同 dedupKey 的批事件 = 不同批次 → 各起一个 run（不受在途父 run 影响）；
//   - 同 dedupKey 在窗口内第二次 = 同批次重复 → 吞掉，但累计数与最近丢弃锚可见，
//     同时落一行 stderr `dropped: dedup-group`（17:37 现场日志无受理行也无丢弃行，
//     人只能猜；可见性红线要求「吞掉」本身可回指，不能只活在查询面）；
//   - 放行受理时对称落一行 `batch-accepted ... run=N`（受理侧此前零日志——现场只能看到
//     「没有任何行」，分不清没到/被吞/起了 run；受理行带 run 序号可直接回指 runs 查询面）；
//   - 有 issue 锚（Repository/<scope>/<repo>#N）的事件保持 #227 join 口径不变；
//   - timer 入口（involved 非 Repository 词形）保持 #227 join 口径不变。
package workflow

import (
	"log"
	"strings"
	"time"
)

const batchDedupRecentCap = 16

// BatchDedupDrop 一条因批事件分组去重被吞掉的触发锚（issue #230 可见性红线：
// 点了火没反应时至少能看到哪条事件被哪把 dedupKey 吞掉；不冒充已起 run）。
type BatchDedupDrop struct {
	Key      string    `json:"key"`
	Type     string    `json:"type"`
	Involved string    `json:"involved"`
	At       time.Time `json:"at"`
}

// batchRepoInvolved 是否为「只有仓库锚、没有 issue 尾段」的批触发词形。
// 例：Repository/global/core_system_workservice（批事件）→ true；
// Repository/global/core_system_workservice#230（单 issue）→ false。
func batchRepoInvolved(involved string) bool {
	involved = strings.TrimSpace(involved)
	return strings.HasPrefix(involved, "Repository/") && !strings.Contains(involved, "#")
}

// batchEventCandidate 是否为 #230 口径的批触发事件（gh-issue-trigger 锚、非子 run、
// 无 issue 尾段的 Repository 词形）。分组闸与现场受理行共用同一判据——两处词形必须
// 同源，否则会出现「闸按批事件吞、日志按非批事件放」的错位观测。
func batchEventCandidate(wf string, rec TriggerRecord) bool {
	return wf == ghIssueTriggerWorkflow && rec.ParentRun == 0 && batchRepoInvolved(rec.Involved)
}

// logBatchAccepted 批事件受理行（issue #230 现场可见性的受理侧）。
// 17:37 复盘时运维手里只有「日志里什么都没有」：分不清事件没到、被分组吞掉、还是起了
// run。丢弃侧已有 dropped: dedup-group 行，受理侧必须对称留一行且带 run 序号，
// 三条现场路径（未到 / 被吞 / 已受理 run=N）才能互斥可判。
func logBatchAccepted(rec TriggerRecord, runID int64) {
	log.Printf("workflow: 批事件受理（batch-accepted）dedup=%s type=%s involved=%s run=%d",
		strings.TrimSpace(rec.DedupKey), strings.TrimSpace(rec.Type),
		strings.TrimSpace(rec.Involved), runID)
}

// dedupBatchEventLocked 批事件按 dedupKey 分桶去重（调用方持 r.mu）。
// 返回 true=本次应吞掉（同键窗口内重复）；false=放行新批次。
func (r *RunLog) dedupBatchEventLocked(wf string, rec TriggerRecord) bool {
	if !batchEventCandidate(wf, rec) {
		return false
	}
	key := strings.TrimSpace(rec.DedupKey)
	if key == "" {
		return false // 空键=无可分组锚，不吞（既有口径：空 dedupKey 永不聚合）
	}
	window := r.parentDedupWindow()
	if window < 0 {
		return false // 负值=分组去重关断（测试/调试）
	}
	at := rec.ReceivedAt
	if at.IsZero() {
		at = time.Now()
	}
	if r.batchSeen == nil {
		r.batchSeen = map[string]time.Time{}
	}
	if last, ok := r.batchSeen[key]; ok && at.Sub(last) < window {
		r.batchDeduped++
		r.batchDrops = append(r.batchDrops, BatchDedupDrop{
			Key: key, Type: rec.Type, Involved: rec.Involved, At: at,
		})
		if excess := len(r.batchDrops) - batchDedupRecentCap; excess > 0 {
			r.batchDrops = r.batchDrops[excess:]
		}
		// 现场可回指（issue #230 可见性红线）：不能只在查询面可见——17:37 的现场是
		// 「日志没有受理行」，运维无法判断事件到底有没有到引擎。落一行带批次锚的丢弃行。
		log.Printf("workflow: 批事件被分组去重吞掉（dropped: dedup-group）dedup=%s type=%s involved=%s，窗口内同键不计新 run；累计吞掉=%d",
			key, strings.TrimSpace(rec.Type), strings.TrimSpace(rec.Involved), r.batchDeduped)
		return true
	}
	r.batchSeen[key] = at
	for k, seenAt := range r.batchSeen { // 环形窗口清理（与总线 prune 同口径，防长进程 map 膨胀）
		if at.Sub(seenAt) >= window {
			delete(r.batchSeen, k)
		}
	}
	return false
}
