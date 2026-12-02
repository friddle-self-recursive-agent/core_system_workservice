// run_started246.go —— issue #246：run 起始/挂起时间读面口径（TimerTick run startedAt 零值修复）。
//
// 写面根因：TimerTick 调度源直投 RunSink.StartRun（不经 Trigger 骨架），TriggerRecord
// 未带 ReceivedAt → RunRecord.StartedAt 与受理首步 history 行全部落零值。写面在
// StartRun 入口统一归一（见 run.go），读面在此提供不编造的退化口径：
//   - EffectiveStartedAt：startedAt 非零=record；零值按「最早有效 history at」退化；
//     两者皆缺=unknown（不拿查询时刻冒充起始时刻）；
//   - LastSuspendedAt：进入当前挂起态的 history 时刻（末条有效轨迹）；history 无有效
//     时间源=零值（绝不退 StartedAt——那正是 #246 要消除的假锚）；
//   - HungDuration/HungAfter：挂起时长与 >20min 判定同源（巡检与页面共用一份口径，
//     不把 startedAt 当挂死锚——旧 run 首条迁移可能无 at，startedAt 又可能零值）。
package workflow

import "time"

// HungAfter 挂起超阈（issue #246 建议口径：>20min 即可判挂死；巡检与页面同源）。
const HungAfter = 20 * time.Minute

// EffectiveStartedAt run 起始时刻退化口径。
// source：record=持久/内存落值；history=零值时取最早有效轨迹 at；unknown=无时间源。
func EffectiveStartedAt(r RunRecord) (time.Time, string) {
	if !r.StartedAt.IsZero() {
		return r.StartedAt, "record"
	}
	var earliest time.Time
	for _, h := range r.History {
		t, err := time.Parse(time.RFC3339Nano, h.At)
		if err != nil || t.IsZero() {
			continue
		}
		if earliest.IsZero() || t.Before(earliest) {
			earliest = t
		}
	}
	if !earliest.IsZero() {
		return earliest, "history"
	}
	return time.Time{}, "unknown"
}

// LastSuspendedAt 进入当前挂起态的 history 时刻（末条有效轨迹——挂起期间的重试行
// 同样刷新挂起锚，与「还在等」语义一致）。history 全部缺 at=零值（unknown），
// 绝不退 StartedAt：旧 run 的 startedAt 可能比挂起早数小时/为零值，拿它当挂死锚
// 会重新制造 #246 的天文数字挂起时长。
func LastSuspendedAt(r RunRecord) time.Time {
	for i := len(r.History) - 1; i >= 0; i-- {
		t, err := time.Parse(time.RFC3339Nano, r.History[i].At)
		if err == nil && !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

// HungDuration 当前挂起时长（status=suspended 且时间源在案才成立）。
// ok=false=非挂起/时间源缺席（诚实空，不编造 0 分钟冒充已判）。
func HungDuration(r RunRecord, now time.Time) (time.Duration, bool) {
	if r.Status != RunSuspended {
		return 0, false
	}
	since := LastSuspendedAt(r)
	if since.IsZero() {
		return 0, false
	}
	if now.Before(since) {
		return 0, true // 时钟回拨=尚未挂起，不产出负时长
	}
	return now.Sub(since), true
}
