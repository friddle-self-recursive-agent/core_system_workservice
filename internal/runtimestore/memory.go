// memory.go —— 运行态投影存储进程内切片实现（R-ENG 任务书 §1 memory 件：测试/无 DB
// 部署兜底）。与 sqlite 驱动同一 Store 口面：追加幂等（五类流水=同 id 重放 noop；会话=
// 同 id upsert 覆写）；列举=游标升序分页。零持久化（进程生命周期即存储——空启动口径，
// 消费方恢复面拿到零行=行为与未挂 Store 一致）。
package runtimestore

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// runRowMatchesQ #393 搜索词匹配（内存实现，与 SQLite LIKE 下推同形态）：全数字=run 号
// 精确 OR；否则 workflow/title/involved/event_id/dedup_key 包含匹配（大小写不敏感）。
func runRowMatchesQ(r RunRow, qq string) bool {
	if n, err := strconv.ParseInt(qq, 10, 64); err == nil && n > 0 && r.Run == n {
		return true
	}
	low := strings.ToLower(qq)
	for _, v := range []string{r.Workflow, r.Title, r.Involved, r.EventID, r.DedupKey} {
		if strings.Contains(strings.ToLower(v), low) {
			return true
		}
	}
	return false
}

// MemoryStore 进程内切片存储（并发安全；dsn 忽略）。
type MemoryStore struct {
	mu          sync.Mutex
	removedRuns map[int64]bool
	displays    map[string]WorkflowDisplay
	triggers    []TriggerRow
	runs        []RunRow
	deliver     []DeliveryRow
	wakes       []WakeRow
	spawns      []ServiceSpawnRow
	cliSpawns   []AgentCLISpawnRow // issue #324：agent-cli 启动投影（同 seq upsert 演化面）
	dispatch    []DispatchRow
	sessions    map[string]IntakeSessionRow
	sessOrder   []int64 // 会话插入序（rowid 模拟——游标分页语义与 sqlite 对齐）
	sessSeq     int64

	timerStates map[string]TimerStateRow
	blocked     map[string]BlockedRow // issue #264：timer 调度条目状态（key=scope/name）
}

// openMemory 构建进程内存储（registry 内置驱动入口；dsn 忽略）。
func openMemory(_ string) (Store, error) {
	return &MemoryStore{
		sessions:    map[string]IntakeSessionRow{},
		timerStates: map[string]TimerStateRow{},
	}, nil
}

// Close 关界（进程内实现=no-op）。
func (m *MemoryStore) Close() error { return nil }

// AppendTimerState timer 调度条目状态 upsert（同 key 覆写；issue #264）。
func (m *MemoryStore) AppendTimerState(r TimerStateRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.timerStates == nil {
		m.timerStates = map[string]TimerStateRow{}
	}
	m.timerStates[r.Key] = r
	return nil
}

// ListTimerStates timer 调度条目状态集（key 升序）。
func (m *MemoryStore) ListTimerStates() ([]TimerStateRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]TimerStateRow, 0, len(m.timerStates))
	for _, r := range m.timerStates {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// AppendBlocked blocked 原因持久账 upsert（#294-2——同 key 覆写）。
func (m *MemoryStore) AppendBlocked(r BlockedRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.blocked == nil {
		m.blocked = map[string]BlockedRow{}
	}
	m.blocked[r.Key] = r
	return nil
}

// ListBlocked blocked 原因持久账全量（key 升序——恢复面装载）。
func (m *MemoryStore) ListBlocked() ([]BlockedRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]BlockedRow, 0, len(m.blocked))
	for _, r := range m.blocked {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// AppendTrigger 追加触发留痕（同 seq 重放 noop）。
func (m *MemoryStore) AppendTrigger(r TriggerRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.triggers {
		if x.Seq == r.Seq {
			return nil
		}
	}
	m.triggers = append(m.triggers, r)
	return nil
}

// AppendRun 追加对账 run（同 run 重放 noop）。
func (m *MemoryStore) AppendRun(r RunRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.removedRuns[r.Run] {
		return nil
	}
	for _, x := range m.runs {
		if x.Run == r.Run {
			return nil
		}
	}
	m.runs = append(m.runs, r)
	return nil
}

// AppendDelivery 追加送达投影（同 delivery 重放 noop）。
func (m *MemoryStore) AppendDelivery(r DeliveryRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.deliver {
		if x.Delivery == r.Delivery {
			return nil
		}
	}
	m.deliver = append(m.deliver, r)
	return nil
}

// AppendWake 追加唤醒投影（同 wake 重放 noop；session_id 非空=演化回填形态——
// 受理行已在账时就地覆写会话锚，与 sqlite AppendWakeSession 同语义合并面）。
func (m *MemoryStore) AppendWake(r WakeRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.wakes {
		if m.wakes[i].Wake == r.Wake {
			if r.SessionID != "" {
				m.wakes[i].SessionID = r.SessionID // 演化回填（受理形态不变，只补会话锚）
			}
			return nil
		}
	}
	m.wakes = append(m.wakes, r)
	return nil
}

// AppendWakeSession 回填唤醒会话锚（同 wake 行就地覆写 session_id；行缺席=noop——与
// sqlite 驱动同口径，受理未入库时回填无锚可挂）。
func (m *MemoryStore) AppendWakeSession(wake int64, sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.wakes {
		if m.wakes[i].Wake == wake {
			m.wakes[i].SessionID = sessionID
			return nil
		}
	}
	return nil
}

// AppendDispatch 追加派单投影（同 seq 重放 noop）。
func (m *MemoryStore) AppendDispatch(r DispatchRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.dispatch {
		if x.Seq == r.Seq {
			return nil
		}
	}
	m.dispatch = append(m.dispatch, r)
	return nil
}

// AppendServiceSpawn service 启动投影（同 seq upsert 覆写——受理/会话回填/终态演化面；
// 2026-11-27 service session 裁决）。
func (m *MemoryStore) AppendServiceSpawn(r ServiceSpawnRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.spawns {
		if m.spawns[i].Seq == r.Seq {
			m.spawns[i] = r
			return nil
		}
	}
	m.spawns = append(m.spawns, r)
	return nil
}

// AppendAgentCLISpawn agent-cli 启动投影（同 seq upsert 覆写——受理/会话与登录 URL 回填/
// 终态演化面；issue #324）。
func (m *MemoryStore) AppendAgentCLISpawn(r AgentCLISpawnRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.cliSpawns {
		if m.cliSpawns[i].Seq == r.Seq {
			if !m.cliSpawns[i].accepts(r) {
				return ErrAgentCLISpawnConflict
			}
			m.cliSpawns[i] = r
			return nil
		}
	}
	m.cliSpawns = append(m.cliSpawns, r)
	return nil
}

// ListAgentCLISpawns agent-cli 启动行集（seq 升序；issue #324 恢复面）。
func (m *MemoryStore) ListAgentCLISpawns(limit int, since int64) ([]AgentCLISpawnRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := append([]AgentCLISpawnRow{}, m.cliSpawns...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Seq < rows[j].Seq })
	out := []AgentCLISpawnRow{}
	for _, r := range rows {
		if r.Seq <= since {
			continue
		}
		r.Cursor = r.Seq
		out = append(out, r)
		if len(out) >= listLimit(limit) {
			break
		}
	}
	return out, nil
}

// AppendIntakeSession 追加/更新会话（同 id upsert——覆写最新投影；插入序游标保持首轮值）。
func (m *MemoryStore) AppendIntakeSession(r IntakeSessionRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.sessions[r.SessionID]; ok {
		r.Cursor = old.Cursor // 游标=首轮插入序（演化态覆写不换行位）
	} else {
		m.sessSeq++
		r.Cursor = m.sessSeq
		m.sessOrder = append(m.sessOrder, m.sessSeq)
	}
	m.sessions[r.SessionID] = r
	return nil
}

// ListTriggers 触发行集（seq 升序；since=游标；limit≤0=缺省 500）。
func (m *MemoryStore) ListTriggers(limit int, since int64) ([]TriggerRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := append([]TriggerRow{}, m.triggers...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Seq < rows[j].Seq })
	out := []TriggerRow{}
	for _, r := range rows {
		if r.Seq <= since {
			continue
		}
		r.Cursor = r.Seq
		out = append(out, r)
		if len(out) >= listLimit(limit) {
			break
		}
	}
	return out, nil
}

// ListRuns run 行集（run 升序）。
func (m *MemoryStore) ListRuns(limit int, since int64) ([]RunRow, error) {
	return m.ListRunsQuery(RunQuery{Since: since, Limit: limit})
}

// ListRunsQuery #313 下推查询（内存实现——workflow 维过滤 + 瘦投影，与 SQLite 实现同语义）。
func (m *MemoryStore) ListRunsQuery(q RunQuery) ([]RunRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := append([]RunRow{}, m.runs...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Run < rows[j].Run })
	out := []RunRow{}
	for _, r := range rows {
		if q.Before > 0 {
			if r.Run >= q.Before {
				continue
			}
		} else if r.Run <= q.Since {
			continue
		}
		if q.SkipFrom > 0 && r.Run >= q.SkipFrom && r.Run <= q.SkipThrough {
			continue
		}
		if q.Involved != "" && r.Involved != q.Involved {
			continue
		}
		if q.Workflow != "" && r.Workflow != q.Workflow {
			continue
		}
		if !q.StartedFrom.IsZero() && r.StartedAt != "" && r.StartedAt < q.StartedFrom.UTC().Format(runQuerySecond) {
			continue
		}
		if !q.StartedTo.IsZero() && r.StartedAt >= q.StartedTo.UTC().Add(time.Second).Format(runQuerySecond) {
			continue
		}
		if q.Run > 0 && r.Run != q.Run { // #338 按号过滤（与 SQLite 下推同语义）
			continue
		}
		if q.Status != "" && r.Status != q.Status { // #338 状态维过滤
			continue
		}
		if qq := strings.TrimSpace(q.Q); qq != "" && !runRowMatchesQ(r, qq) { // #393 搜索词下推（与 SQL 实现同形态）
			continue
		}
		if q.MetricsOnly {
			r.PhasesJSON, r.TransitionsJSON, r.BrakesJSON, r.VerifyJSON = "", "", "", ""
		}
		if q.Slim {
			r.HistoryJSON = "" // 瘦投影：轨迹不投影（与 SQLite slim 形态同——空=零轨迹）
		}
		r.Cursor = r.Run
		out = append(out, r)
		if q.Before <= 0 && len(out) >= listLimit(q.Limit) {
			break
		}
	}
	if q.Before > 0 {
		// 反向页：与 SQL DESC 同语义——取最靠 before 的 l 条再降序输出
		//（升序收集完毕后取尾窗口，不能升序截头）。
		if len(out) > listLimit(q.Limit) {
			out = out[len(out)-listLimit(q.Limit):]
		}
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, nil
}

// ListDeliveries 送达行集（delivery 升序）。
func (m *MemoryStore) ListDeliveries(limit int, since int64) ([]DeliveryRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := append([]DeliveryRow{}, m.deliver...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Delivery < rows[j].Delivery })
	out := []DeliveryRow{}
	for _, r := range rows {
		if r.Delivery <= since {
			continue
		}
		r.Cursor = r.Delivery
		out = append(out, r)
		if len(out) >= listLimit(limit) {
			break
		}
	}
	return out, nil
}

// ListWakes 唤醒行集（wake 升序）。
func (m *MemoryStore) ListWakes(limit int, since int64) ([]WakeRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := append([]WakeRow{}, m.wakes...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Wake < rows[j].Wake })
	out := []WakeRow{}
	for _, r := range rows {
		if r.Wake <= since {
			continue
		}
		r.Cursor = r.Wake
		out = append(out, r)
		if len(out) >= listLimit(limit) {
			break
		}
	}
	return out, nil
}

// ListServiceSpawns service 启动行集（seq 升序；2026-11-27 service session 裁决恢复面）。
func (m *MemoryStore) ListServiceSpawns(limit int, since int64) ([]ServiceSpawnRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := append([]ServiceSpawnRow{}, m.spawns...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Seq < rows[j].Seq })
	out := []ServiceSpawnRow{}
	for _, r := range rows {
		if r.Seq <= since {
			continue
		}
		r.Cursor = r.Seq
		out = append(out, r)
		if len(out) >= listLimit(limit) {
			break
		}
	}
	return out, nil
}

// ListDispatches 派单行集（seq 升序）。
func (m *MemoryStore) ListDispatches(limit int, since int64) ([]DispatchRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := append([]DispatchRow{}, m.dispatch...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Seq < rows[j].Seq })
	out := []DispatchRow{}
	for _, r := range rows {
		if r.Seq <= since {
			continue
		}
		r.Cursor = r.Seq
		out = append(out, r)
		if len(out) >= listLimit(limit) {
			break
		}
	}
	return out, nil
}

// ListIntakeSessions 会话行集（插入序游标升序——与 sqlite rowid 语义对齐）。
func (m *MemoryStore) ListIntakeSessions(limit int, since int64) ([]IntakeSessionRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []IntakeSessionRow{}
	order := append([]int64{}, m.sessOrder...)
	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })
	byCursor := map[int64]IntakeSessionRow{}
	for _, s := range m.sessions {
		byCursor[s.Cursor] = s
	}
	for _, cur := range order {
		if cur <= since {
			continue
		}
		out = append(out, byCursor[cur])
		if len(out) >= listLimit(limit) {
			break
		}
	}
	return out, nil
}

// DeleteWorkflowHistory 内存实现（同语义：按 workflow 名过滤三表）。
func (m *MemoryStore) DeleteWorkflowHistory(workflow string) (HistoryPurge, error) {
	var out HistoryPurge
	if m == nil || workflow == "" {
		return out, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runs {
		if r.Workflow == workflow && !IsTerminalRunStatus(r.Status) {
			return out, ErrHistoryInFlight
		}
	}
	if m.removedRuns == nil {
		m.removedRuns = make(map[int64]bool)
	}
	keepRuns := m.runs[:0]
	for _, r := range m.runs {
		if r.Workflow == workflow {
			m.removedRuns[r.Run] = true
			out.Runs++
			continue
		}
		keepRuns = append(keepRuns, r)
	}
	m.runs = keepRuns
	keepSpawns := m.spawns[:0]
	for _, r := range m.spawns {
		if r.Workflow == workflow {
			out.Spawns++
			continue
		}
		keepSpawns = append(keepSpawns, r)
	}
	m.spawns = keepSpawns
	keepCli := m.cliSpawns[:0]
	for _, r := range m.cliSpawns {
		if r.Workflow == workflow {
			out.Spawns++
			continue
		}
		keepCli = append(keepCli, r)
	}
	m.cliSpawns = keepCli
	keepDispatches := m.dispatch[:0]
	for _, r := range m.dispatch {
		if r.Workflow == workflow {
			out.Dispatches++
			continue
		}
		keepDispatches = append(keepDispatches, r)
	}
	m.dispatch = keepDispatches
	return out, nil
}

// DeleteRun 内存实现（同语义：按 run 号过滤 run 表与 service 启动表）。
func (m *MemoryStore) DeleteRun(run int64) (HistoryPurge, error) {
	var out HistoryPurge
	if m == nil || run <= 0 {
		return out, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	keepRuns := m.runs[:0]
	for _, r := range m.runs {
		if r.Run == run {
			out.Runs++
			continue
		}
		keepRuns = append(keepRuns, r)
	}
	m.runs = keepRuns
	keepSpawns := m.spawns[:0]
	for _, r := range m.spawns {
		if r.Run == run {
			out.Spawns++
			continue
		}
		keepSpawns = append(keepSpawns, r)
	}
	m.spawns = keepSpawns
	keepCli := m.cliSpawns[:0]
	for _, r := range m.cliSpawns {
		if r.Run == run {
			out.Spawns++
			continue
		}
		keepCli = append(keepCli, r)
	}
	m.cliSpawns = keepCli
	return out, nil
}

// PurgeTerminalRuns 内存实现：环容量有限，不做归档（返回 0）。
func (m *MemoryStore) PurgeTerminalRuns(cutoff time.Time) (int, error) { return 0, nil }
