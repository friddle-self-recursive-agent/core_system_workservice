// runs_merged.go —— #182 /v1/workflows/runs 投影面断源的合并读面。
//
// 根因：runs face 默认只回引擎内存环（容量 256，旧 run 被挤出席），持久层
// rt_run_records 才是全量账（启动装载/写穿透已有）。console 审批页 pendingItems 的
// kind='run' 卡唯一带批准按钮，读本面——环外 suspended/AwaitingApproval run 缺席即不可批，
// 494/508 挂死 2h 的现场签名。
//
// 修法：默认读面 = 持久投影为基线 ∪ 内存热数据覆盖（同 run 号内存行优先）；source=store
// 分页口保留（显式游标翻页）。回归口径：/v1/workflows/runs 行数 ≥ corectl runs 行数，
// 非终态 run 恒全量在列。
package apiserver

import (
	"sort"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// runStoreMergePage 合并读面单页步长（远大于环容量；分页循环直到取尽，避免一次大查询）。
const runStoreMergePage = 2000

// listAllRunRows 取尽持久 run 投影（run 升序、since 游标推进——与 source=store 同一口面）。
func listAllRunRows(store RunRecordStore) ([]runtimestore.RunRow, error) {
	out := []runtimestore.RunRow{}
	since := int64(0)
	for {
		rows, err := store.ListRuns(runStoreMergePage, since)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return out, nil
		}
		out = append(out, rows...)
		last := rows[len(rows)-1].Cursor
		if last <= since { // 游标不前进=防御性终止（不无限循环）
			return out, nil
		}
		since = last
		if len(rows) < runStoreMergePage {
			return out, nil
		}
	}
}

// mergedRunState 内存 run 环 ∪ 持久 rt_run_records 合并投影（#182）：
//   - 持久行=全量基线（环外历史/跨进程 run 不再缺席）；
//   - 内存行=热数据覆盖（同 run 号以环内最新词形为准——推进/审批/会话回填不落旧值）；
//   - 按 run 升序重排（runsPayload 的旧→新序契约不变）。
//
// store 缺席/读失败=内存基线原样返回（读面降级不吞环内数据——与 face 503 防御面同口径）。
func mergedRunState(runs RunFace, store RunRecordStore) workflow.RunState {
	st := runs.State()
	if store == nil {
		return st
	}
	rows, err := listAllRunRows(store)
	if err != nil {
		return st
	}
	byRun := make(map[int64]workflow.RunRecord, len(rows)+len(st.Runs))
	for _, row := range rows {
		byRun[row.Run] = workflow.RunRecordFromRow(row)
	}
	for _, r := range st.Runs {
		byRun[r.Run] = r // 内存热数据覆盖持久基线
	}
	nums := make([]int64, 0, len(byRun))
	for n := range byRun {
		nums = append(nums, n)
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
	merged := make([]workflow.RunRecord, 0, len(nums))
	for _, n := range nums {
		merged = append(merged, byRun[n])
	}
	st.Runs = merged
	return st
}
