// timerskip263.go —— 定时轮与在途预备批互斥（issue #263）。
//
// 实际（2026-12-02 17:26–17:42Z）：预备事件 `batch-incubator-1796232362` 起父 run 1207，
// 16m45s 后 timer 轮又起父 run 1208——两批各自 inner-spawn，互不感知；#227 的父 run join
// 只认「同窗（缺省 10m）内在途父 run」，#230 又把无 issue 尾段的批事件从 join 里分流出去，
// 于是「预备批还在途、定时轮照常起」这一格无人判定：若 inner 正常回执，同一批 open issue 会
// 被派发两遍（每 issue 两条子流程/两个 worktree/两次 push），而两批同时卡在 #231 零回执上时
// 就是「一小时两次空运行 + 两个 inner 会话位」。
//
// 本节按 issue 建议①补确定性互斥闸（只作用于 gh-issue-trigger 的 timer 入口）：
//   - timer 轮受理前查一次「是否有非终态的 gh-issue-trigger 父 run」——有则**跳过本轮**，
//     不落新 run（在途批的父 run 是主执行者，定时轮只是保险机制，不该另起一条并行链）；
//   - 跳过**不静默**（可见性红线）：父 run history 落一行 `timer-skip`（带被跳过的 timer
//     dedup/时刻/父 run 锚）、落一行 stderr、TimerSkipped 计数进 runs 查询面；
//   - 同窗内 timer 入口仍走 #227 join（join 判定在前——既有行为面零翻转，本节只补窗口外
//     的在途批缺口）；
//   - 非 gh-issue-trigger workflow / 子 run（ParentRun>0）不作用（零翻转）。
//
// 不选 issue 建议②（预备事件归并在途父 run）：#230 已把「无 issue 尾段的批事件」按自身
// dedupKey 定性为**不同批次**（异键各起 run）——把新批事件归并进旧批会吞掉一个新批的
// 立案锚，与 #230 的取舍正面冲突；互斥闸放在 timer 侧只推迟一拍（下个 interval 自然重试），
// 不丢任何事件。
//
// 陈旧父 run 不永久豁免（timerSkipMaxAge）：进程重启会从 run 行恢复出崩溃前未终态的行，
// 一条孤儿 suspended/running 若无限挡轮，就把 timer 这条「兜底保险机制」永久掐死——比并发
// 派发更糟。故只认「起始时刻在缺省 6h 内」的在途父 run（一整个工作日的批仍能挡住轮）；
// 超龄/起始时刻不可考（零值，口径同 #227 join 的「不可考不判」）视作失活行，不再挡轮并
// 落一行 stale-parent 说明。实际长跑批由既有挂起/超时闸（#127 inner 无回执、#79 service、
// #26 审批 TTL）收敛终态，终态后的下一轮 timer 照常受理（见回归 timerskip263_test）。
package workflow

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const (
	// EdgeTimerSkip timer 轮被在途批互斥闸跳过的父 run 轨迹行（issue #263 可见性锚）。
	EdgeTimerSkip = "timer-skip"
	// timerTickType timer 来源 run 的触发类型投影形态（timersched.TickType 同词——workflow
	// 包不能反向 import timersched（依赖方向 timersched→workflow），形态在此单点声明并由
	// timersched 回归钉住）。
	timerTickType = schemelib.TriggerTypeTimerTick
	// timerSkipMaxAge 互斥闸认「活批」的最大父 run 年龄（缺省 6h）：超龄行不再挡轮，防
	// 重启恢复的孤儿行永久豁免 timer 兜底（见文件头）。
	timerSkipMaxAge = 6 * time.Hour
)

// timerTickCandidate 是否为 gh-issue-trigger 的 timer 直投入口（Source=timer 或
// Type=TimerTick；子 run 与其它 workflow 零作用）。
func timerTickCandidate(wf string, rec TriggerRecord) bool {
	if wf != ghIssueTriggerWorkflow || rec.ParentRun != 0 {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(rec.Source), "timer") {
		return true
	}
	return strings.TrimSpace(rec.Type) == timerTickType
}

// inFlightParentLocked 最新一条在途 gh-issue-trigger 父 run（调用方持 r.mu）。
// 返回 fresh=可挡轮的活批行（nil=无可挡轮）；stale=最近一条超龄/起始不可考的在途行
// （仅供调用方留一行「为何不再挡轮」的证据，nil=没有这样的行）。
func (r *RunLog) inFlightParentLocked(wf string, at time.Time) (fresh, stale *RunRecord) {
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if run.Workflow != wf || run.ParentRun != 0 || !runInFlight(run.Status) {
			continue
		}
		if run.StartedAt.IsZero() {
			// 起始时刻不可考——不判（#227 join 同口径：不把历史/恢复行误当同批）；
			// 也不让它永久挡轮（只留 stale 证据）。
			if stale == nil {
				stale = run
			}
			continue
		}
		if at.Sub(run.StartedAt) > timerSkipMaxAge {
			if stale == nil {
				stale = run
			}
			continue
		}
		return run, stale
	}
	return nil, stale
}

// skipTimerTickOnInFlightLocked timer 轮命中在途父 run → 跳过本轮并三面留痕（调用方持 r.mu）。
// 返回 true=本轮已跳过（调用方不落新 run）；false=放行（无活批/非 timer 入口/仅陈旧行）。
func (r *RunLog) skipTimerTickOnInFlightLocked(wf string, rec TriggerRecord) bool {
	if !timerTickCandidate(wf, rec) {
		return false
	}
	at := rec.ReceivedAt
	if at.IsZero() {
		at = time.Now()
	}
	parent, stale := r.inFlightParentLocked(wf, at)
	if parent == nil {
		if stale != nil {
			// 不再挡轮本身也要可解释（否则观测面读成「互斥闸失效」）。
			log.Printf("workflow: timer 轮不再被陈旧父 run 挡住（stale-parent）workflow=%s parent=%d status=%s started=%s age=%s>%s/tick=%s；按失活行处置，照常受理",
				wf, stale.Run, stale.Status, stampNano(stale.StartedAt), at.Sub(stale.StartedAt).Round(time.Second),
				timerSkipMaxAge, stampNano(at))
		}
		return false
	}
	r.timerSkipped++
	dedup := strings.TrimSpace(rec.DedupKey)
	involved := strings.TrimSpace(rec.Involved)
	note := fmt.Sprintf("定时轮命中在途批父 run（timer-skip，不新起）：parent=%d status=%s started=%s tickDedup=%s tickInvolved=%s",
		parent.Run, parent.Status, stampNano(parent.StartedAt), dedup, involved)
	parent.History = append(parent.History, HistoryRow{
		From: parent.Phase, To: parent.Phase, On: EdgeTimerSkip, At: stampNano(at), Note: note,
	})
	if r.opts.Store != nil {
		persistAppend("run 定时轮跳过留痕", r.opts.Store.AppendRun(runToRow(*parent)))
	}
	// 现场可回指（同 #230 受理/丢弃行口径）：跳过必须在日志里有一行，不能只活在计数里。
	log.Printf("workflow: 定时轮跳过（timer-skip）workflow=%s parent=%d parentStatus=%s parentStarted=%s tickDedup=%s tickInvolved=%s；已有在途批不再派发，累计跳过=%d",
		wf, parent.Run, parent.Status, stampNano(parent.StartedAt), dedup, involved, r.timerSkipped)
	return true
}
