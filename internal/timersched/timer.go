// Package timersched —— Workflow triggers.timer 调度源（issue #171）。
//
// 声明面：Workflow spec.triggers.timer 形态 {enabled, interval, cron, resync}
// （scheme.yaml Workflow spec 声明、standard-workflow.md 模板、concepts/workflow.md 规则 6
// 「timer.resync 是 level-triggered 保险机制」同源）。历史缺口：声明被 validate_decl 接受
// 但无任何调度器消费——timer 来源 run 永不产生（静默缺口，#171 实证：gh-issue-trigger/
// agent-release/builtin-devops-core 等存量声明零 run）。
//
// 本调度器（最小实现）：cored 装配层定时 tick（30s 步长）扫描文档库全部 Workflow 对象的
// spec.triggers.timer 声明，enabled ∧ interval>0 的条目按 interval 到点**定向**启动一次
// timer 来源 run——直投 RunSink.StartRun（Route=workflows/<name>，Executor=workflow），
// 不经 dispatch 表（避开 #173 表序首行胜出 shadowing：timer run 归属恒是声明它的
// workflow 本体，不该被其它 GhIssueEvent 行截走）。run 记录 Source=timer（trigger.go
// Source 词表既有形态），Type=TimerTick（留痕类型投影形态——非总线事件，不进 event_log
// 主干；直投是装配层启动面与 scheduler spawn 桥同族的装配行为，事件零旁路红线不破：
// 不经总线就没有旁路可言，run 投影面照常记账可查）。
//
// 关断纪律（与 patrol/ghwatch 同范式）：任一判据缺席（repo/runs 未挂接、无 enabled
// 声明）=不启动，stderr 装配锚可见不静默。cron 形态声明接受但本段按 interval 生效
// （cron 解析器缺席=诚实降级，声明面零翻转；resync 同形态记录不消费）。
//
// 重启恢复（issue #264）：进程内 last-fire 账不再随重启清零。每个条目的 last/next
// 落 runtimestore.rt_timer_states（同 key upsert），启动 Scan 装载 last 续接节律——
// 重启点不再被当成一个未声明的周期起点；启动/新条目都打一行 `timer next=…`，到点无论
// 是否真建 run 都经 TriggerSink 落一条 Source=timer 的触发留痕（note=受理/跳过原因），
// 超过 1.5×interval 仍未到点投递则发布 Escalate。这样「进程没跑/调度循环死了」与
// 「到点了但被互斥/刹车闸拦下」在账上可区分，不再同形为「这一小时没有新 run」。
package timersched

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Source timer 来源 run 的 source 审计值（workflow/trigger.go Source 词表既有形态；
// TriggerRecord.Source=timer——run 视图来源列可读）。
const Source = "timer"

// TickType timer 来源 run 的触发类型投影形态（非总线事件类型；run 视图 type 列可读，
// 与 GhIssueEvent/ReconcileTick 同列展示）。
const TickType = schemelib.TriggerTypeTimerTick

// tickStep 扫描/判定步长：30s——interval 声明粒度（分钟级）下的足够密度，抖动≤一个步长。
const tickStep = 30 * time.Second

// overdueFactor 逾期判据＝interval×3/2（issue #264 建议 3：超过 1.5×间隔未触发 → Escalate）。
const (
	overdueFactorNum = 3
	overdueFactorDen = 2
)

// TimerDecl spec.triggers.timer 声明投影。
type TimerDecl struct {
	Enabled  bool          // 显式 enabled:true 才生效（缺省关断——保守不发明行为面）
	Interval time.Duration // 到点间隔（非法/缺席=条目不生效，stderr 可见）
	Cron     string        // cron 形态原文（本段接受不解析——按 interval 生效，诚实降级）
	Resync   time.Duration // 巡检兜底声明（记录不消费——declared-deferred）
}

type timerDeclRaw struct {
	Spec struct {
		Enabled  *bool `yaml:"enabled"`
		Triggers struct {
			Timer struct {
				Enabled  *bool  `yaml:"enabled"`
				Interval string `yaml:"interval"`
				Cron     string `yaml:"cron"`
				Resync   string `yaml:"resync"`
			} `yaml:"timer"`
		} `yaml:"triggers"`
	} `yaml:"spec"`
}

// ParseTimerDecl 从 Workflow 文档原文解析 triggers.timer 声明。
// ok=false=未声明/未启用/interval 非法（条目不进调度——诚实降级不发明缺省周期）。
func ParseTimerDecl(raw []byte) (TimerDecl, bool) {
	var d timerDeclRaw
	if err := yaml.Unmarshal(raw, &d); err != nil {
		return TimerDecl{}, false
	}
	t := d.Spec.Triggers.Timer
	if (d.Spec.Enabled != nil && !*d.Spec.Enabled) || t.Enabled == nil || !*t.Enabled {
		return TimerDecl{}, false
	}
	iv, err := time.ParseDuration(t.Interval)
	if err != nil || iv <= 0 {
		return TimerDecl{}, false
	}
	decl := TimerDecl{Enabled: true, Interval: iv, Cron: t.Cron}
	if rs, err := time.ParseDuration(t.Resync); err == nil {
		decl.Resync = rs
	}
	return decl, true
}

// ListSource 调度源只依赖文档库 List 读面（最小依赖——git/sqlite 后端同接口满足）。
type ListSource interface {
	List(ctx context.Context, kind, scope string) ([]*repository.Object, error)
}

// RunSink timer run 投影落点（workflow.RunLog 同形——StartRun 签名最小面）。
type RunSink interface {
	StartRun(rec workflow.TriggerRecord, b workflow.ExecutorBinding)
}

// TriggerSink timer 轮留痕落点（issue #264）：到点后无论是否建 run 都落一条触发留痕。
type TriggerSink interface {
	RecordTimerTick(rec workflow.TriggerRecord, note string)
}

// StateStore timer 调度条目状态持久面（issue #264；*runtimestore.Store 满足）。
type StateStore interface {
	AppendTimerState(r runtimestore.TimerStateRow) error
	ListTimerStates() ([]runtimestore.TimerStateRow, error)
}

// Escalator 逾期告警发布面（eventbus.Bus 同形；nil=只落 stderr 不发布）。
type Escalator interface {
	Publish(e *eventbus.Event) error
}

// EntryState 调度条目查询投影（State()；「下一次触发时间」可观测面——#171 期望 3）。
type EntryState struct {
	Scope    string
	Name     string
	Interval time.Duration
	Last     time.Time // 最近一次到点投递时刻（零值=尚未投递）
	Next     time.Time // 下一次到点时刻
}

// Scheduler timer 调度源（cored 装配层持有）。零值不可用，经 New 构建。
type Scheduler struct {
	repo      ListSource
	runs      RunSink
	triggers  TriggerSink
	state     StateStore
	runStore  RunRowReader // #263 定时轮×在途批互斥读面（nil=闸关断）
	escalator Escalator
	// sprintLookup 冲刺模式轮间隔读面（issue #413 第 7 项；nil=冲刺关断零翻转）：
	// 返回 (冲刺轮间隔, 冲刺开启)。开启时批父 workflow（gh-issue-trigger/batch-incubator*）
	// 的声明 interval 被收窄到该值（只收窄不放大——声明更短以声明为准）。
	sprintLookup func() (time.Duration, bool)
	logf         func(string, ...any)
	now          func() time.Time

	mu       sync.Mutex
	entries  map[string]*timerEntry // key=scope/name
	saved    map[string]runtimestore.TimerStateRow
	restored bool
}

type timerEntry struct {
	scope, name string
	decl        TimerDecl
	last        time.Time // 最后一次到点投递轮（重启由 rt_timer_states 续接）
	overdueSent bool      // 本轮逾期已发 Escalate（下一轮到点后复位）
}

// New 构建 timer 调度源。logf=nil=stderr 缺省；now 缺省 time.Now（测试注入）。
func New(repo ListSource, runs RunSink, logf func(string, ...any)) *Scheduler {
	if logf == nil {
		logf = func(f string, a ...any) { os.Stderr.WriteString(f + "\n") }
	}
	return &Scheduler{repo: repo, runs: runs, logf: logf, now: time.Now,
		entries: map[string]*timerEntry{}, saved: map[string]runtimestore.TimerStateRow{}}
}

// SetTriggerSink 挂接触发留痕落点（issue #264；nil=不落留痕，保持可测试/最小装配）。
func (s *Scheduler) SetTriggerSink(t TriggerSink) { s.triggers = t }

// SetStateStore 挂接条目状态持久面（issue #264；nil=纯进程内，重启不续接）。允许在
// 首次 Scan 前装配；重设时清空恢复缓存，下一次 Scan 重新装载。
func (s *Scheduler) SetStateStore(st StateStore) {
	s.mu.Lock()
	s.state = st
	s.saved = map[string]runtimestore.TimerStateRow{}
	s.restored = false
	s.mu.Unlock()
}

// SetEscalator 挂接逾期告警发布面（issue #264；nil=只落 stderr）。
func (s *Scheduler) SetEscalator(e Escalator) { s.escalator = e }

// RunRowReader run 投影读面（#263 定时轮×在途批互斥；runtimestore.Store 满足——
// 只依赖 ListRuns 最小面，避免反向依赖）。nil=不做互斥判定（保持可测试/最小装配）。
type RunRowReader interface {
	ListRuns(limit int, since int64) ([]runtimestore.RunRow, error)
}

// SetRunStore 挂接 run 投影读面（#263；nil=互斥闸关断——跳过判定不执行，行为面与
// 旧版一致）。允许首次 Scan 前装配。
func (s *Scheduler) SetRunStore(rs RunRowReader) { s.runStore = rs }

// SetSprintLookup 挂接冲刺模式读面（issue #413 第 7 项；nil=冲刺关断零翻转——既有
// 30m 声明节律原样生效）。装配层传 scheme.RunGovernance 的 sprint 段投影；每轮 Scan
// 现读（scheme 热替换后下一轮生效零重启）。
func (s *Scheduler) SetSprintLookup(f func() (time.Duration, bool)) { s.sprintLookup = f }

// sprintIntervalOf 生效轮间隔（冲刺收窄单点；decl=解析后的声明间隔，wf=workflow 名）。
// 冲刺关断/读面缺席/非批父 workflow=decl 原样（不破坏现有 30min 缺省）。
func (s *Scheduler) sprintIntervalOf(decl time.Duration, wf string) time.Duration {
	if s.sprintLookup == nil || !batchParentWorkflow(wf) {
		return decl
	}
	sprintAt, on := s.sprintLookup()
	if !on || sprintAt <= 0 || sprintAt >= decl {
		return decl // 只收窄不放大
	}
	return sprintAt
}

// batchParentWorkflow 在途批父形态（#263）：batch-incubator* 预备批与 gh-issue-trigger
// 触发 workflow 的非终态 run 在场=定时轮让路（预备事件触发链保持原样——merge 逻辑出题面）。
func batchParentWorkflow(w string) bool {
	return strings.HasPrefix(w, "batch-incubator") || w == "gh-issue-trigger"
}

// runRowTerminal RunRow 终态判定（workflow.RunRecord.PhaseTerminal 同口径投影到存储行：
// failed / converged=终态；running∧phase=声明序列尾=终态；其余（triggered/suspended/
// running 中途）=非终态）。
func runRowTerminal(r runtimestore.RunRow) bool {
	switch r.Status {
	case workflow.RunFailed, workflow.RunConverged:
		return true
	case workflow.RunRunning:
		var phases []string
		if r.PhasesJSON != "" {
			_ = json.Unmarshal([]byte(r.PhasesJSON), &phases)
		}
		return len(phases) > 0 && r.Phase != "" && r.Phase == phases[len(phases)-1]
	}
	return false
}

// timerInFlightReason #263 互斥判据：本 workflow 存在非终态 run（timer 批或事件预备同
// workflow——在途即让路），或在途批父（batch-incubator* / gh-issue-trigger）非终态 run
// 在场。返回人话原因（空=无在途，可轮）。
func (s *Scheduler) timerInFlightReason(wf string) string {
	if s.runStore == nil {
		return ""
	}
	const page = 500
	for since := int64(0); ; {
		rows, err := s.runStore.ListRuns(page, since)
		if err != nil {
			s.logf("timer 互斥判定 run 读取失败（fail-open 放行——互斥是优化不是红线）workflow=%s: %v", wf, err)
			return ""
		}
		for _, r := range rows {
			if runRowTerminal(r) {
				continue
			}
			if r.Workflow == wf {
				return fmt.Sprintf("同 workflow 在途 run=%d type=%s status=%s", r.Run, r.Type, r.Status)
			}
			if batchParentWorkflow(r.Workflow) {
				return fmt.Sprintf("在途批父 workflow=%s run=%d status=%s", r.Workflow, r.Run, r.Status)
			}
		}
		if len(rows) < page {
			return ""
		}
		since = rows[len(rows)-1].Cursor
	}
}

// restoreStatesLocked 启动装载 timer 条目状态（调用方持 s.mu；仅一次）。
func (s *Scheduler) restoreStatesLocked() {
	if s.restored {
		return
	}
	if s.state == nil {
		s.restored = true
		return
	}
	rows, err := s.state.ListTimerStates()
	if err != nil {
		// 不置 restored：下一轮 Scan 重试，避免启动瞬间读库失败把持久 last 丢掉。
		s.logf("timer 状态恢复失败：%v（扫描每 %s 重试；恢复前按进程内新账起算）", err, tickStep)
		return
	}
	s.restored = true
	for _, r := range rows {
		s.saved[r.Key] = r
	}
	if len(rows) > 0 {
		s.logf("timer 状态恢复：entries=%d（last/next 续接，重启点不当周期起点）", len(rows))
	}
}

// persistEntryLocked 把条目 last/next 入库（调用方持 s.mu；失败只注记不中断调度）。
func (s *Scheduler) persistEntryLocked(e *timerEntry, last, next time.Time) {
	if s.state == nil {
		return
	}
	row := runtimestore.TimerStateRow{
		Key:       e.scope + "/" + e.name,
		LastFire:  stamp(last),
		NextDue:   stamp(next),
		UpdatedAt: stamp(s.now()),
	}
	if err := s.state.AppendTimerState(row); err != nil {
		s.logf("timer 状态入库失败 workflow=%s/%s：%v（调度继续，下一轮重试）", e.scope, e.name, err)
	}
}

// Scan 扫描文档库 Workflow 声明刷新调度条目集（enabled 声明在案才入账——增量保 last，
// 声明移除/关断即出账）。返回当前条目数（装配锚 stderr 报告用）。
func (s *Scheduler) Scan() int {
	s.mu.Lock()
	s.restoreStatesLocked()
	s.mu.Unlock()

	objs, err := s.repo.List(context.Background(), schemelib.KindWorkflow, "")
	if err != nil {
		s.logf("timer 调度源扫描失败：%v（本轮沿用既有条目集）", err)
		return s.count()
	}
	seen := map[string]bool{}
	for _, o := range objs {
		key := o.Scope + "/" + o.Name
		decl, ok := ParseTimerDecl(o.Content)
		if !ok {
			continue // 未声明/关断/interval 非法=不入账（既有条目保留——文档瞬时态不抖账）
		}
		decl.Interval = s.sprintIntervalOf(decl.Interval, o.Name) // #413 第 7 项：冲刺轮收窄（批父 workflow）
		seen[key] = true
		s.mu.Lock()
		if e, ok := s.entries[key]; ok {
			if e.decl.Interval != decl.Interval {
				// interval 热更新：next 随声明重算并入库，避免旧 next 误导观测面。
				e.decl = decl
				s.persistEntryLocked(e, e.last, e.last.Add(decl.Interval))
			} else {
				e.decl = decl
			}
		} else {
			// 首次入账：有持久状态则按 last 续接（issue #264）；否则以当前轮起算（首个
			// interval 自入账起算——调度可预期，不即席抢跑）。
			last := s.now()
			if row, ok := s.saved[key]; ok {
				if t, err := time.Parse(time.RFC3339Nano, row.LastFire); err == nil && !t.IsZero() {
					last = t
				}
			}
			e := &timerEntry{scope: o.Scope, name: o.Name, decl: decl, last: last}
			s.entries[key] = e
			s.persistEntryLocked(e, last, last.Add(decl.Interval))
			s.logf("timer next=%s workflow=%s/%s last=%s interval=%s", stamp(last.Add(decl.Interval)), o.Scope, o.Name, stamp(last), decl.Interval)
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	for k := range s.entries {
		if !seen[k] {
			delete(s.entries, k) // 声明移除/关断=出账
		}
	}
	n := len(s.entries)
	s.mu.Unlock()
	return n
}

func (s *Scheduler) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// LogNext 打一行/条目「下一次 timer 到期」启动锚（issue #264 建议 1：cored 启动可见）。
// 返回当前条目数（装配层/测试可直接用，不影响日志）。
func (s *Scheduler) LogNext() int {
	s.mu.Lock()
	entries := make([]*timerEntry, 0, len(s.entries))
	for _, e := range s.entries {
		entries = append(entries, e)
	}
	s.mu.Unlock()
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].scope+"/"+entries[i].name < entries[j].scope+"/"+entries[j].name
	})
	if len(entries) == 0 {
		s.logf("timer next=none（无 enabled 声明；扫描每 %s 重试，声明入库后自动入账）", tickStep)
		return 0
	}
	for _, e := range entries {
		s.logf("timer next=%s workflow=%s/%s last=%s interval=%s", stamp(e.last.Add(e.decl.Interval)), e.scope, e.name, stamp(e.last), e.decl.Interval)
	}
	return len(entries)
}

// Run 调度主循环（ctx 取消即退场，幂等可重启）：每 tickStep 一拍——扫描刷新条目集 +
// 到点判定启动。任一拍失败不中断循环（可丢语义——下一轮重扫）。启动后立即补判一拍：
// 重启时若已越过 next_due，不等 30s 即接上（issue #264 建议 4）。
func (s *Scheduler) Run(ctx context.Context) {
	s.Scan()
	s.tick(s.now())
	tk := time.NewTicker(tickStep)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tk.C:
			s.Scan()
			s.tick(now)
		}
	}
}

// tick 到点判定：now-last ≥ interval 即投递（last=入账/上次投递轮点）。逾期 >1.5×interval
// 先发一次 Escalate（本轮一次，到点投递后复位）——进程挂起/调度循环卡住不再静默。
func (s *Scheduler) tick(now time.Time) {
	type overdue struct {
		scope, name string
		last        time.Time
		interval    time.Duration
	}
	s.mu.Lock()
	var due []*timerEntry
	var overdueEntries []overdue
	for _, e := range s.entries {
		age := now.Sub(e.last)
		if !e.overdueSent && age > e.decl.Interval*overdueFactorNum/overdueFactorDen {
			e.overdueSent = true
			overdueEntries = append(overdueEntries, overdue{e.scope, e.name, e.last, e.decl.Interval})
		}
		if age < e.decl.Interval {
			continue
		}
		// Keep the original cadence across tick jitter. Coalesce missed slots.
		e.last = e.last.Add(age / e.decl.Interval * e.decl.Interval)
		e.overdueSent = false
		due = append(due, e)
	}
	s.mu.Unlock()
	for _, o := range overdueEntries {
		s.escalateOverdue(o.scope, o.name, o.last, now, o.interval)
	}
	for _, e := range due {
		s.fire(e, now)
	}
}

// escalateOverdue 逾期未投递 → Escalate（issue #264 建议 3）。dedupKey 含 last 轮点：
// 同一段逾期只报一次，重启后 last 未变化也不会重复炸；到点投递后 last 前移，下一段新键。
func (s *Scheduler) escalateOverdue(scope, name string, last, now time.Time, interval time.Duration) {
	overdue := now.Sub(last)
	involved := "Workflow/" + scope + "/" + name
	if s.escalator == nil {
		s.logf("timer 逾期：workflow=%s/%s last=%s overdue=%s>%s（1.5×interval；Escalator 未挂接，仅 stderr）",
			scope, name, stamp(last), overdue.Round(time.Second), interval*overdueFactorNum/overdueFactorDen)
		return
	}
	ev := &eventbus.Event{
		Type: schemelib.EventTypeEscalate, Source: Source, Involved: involved,
		At: now, DedupKey: fmt.Sprintf("timer-overdue:%s/%s:%d", scope, name, last.UnixNano()),
		Level: "error",
	}
	if err := s.escalator.Publish(ev); err != nil {
		s.logf("timer 逾期 Escalate 发布失败 workflow=%s/%s overdue=%s：%v", scope, name, overdue.Round(time.Second), err)
		return
	}
	s.logf("timer 逾期 Escalate：workflow=%s/%s last=%s overdue=%s>%s dedup=%s",
		scope, name, stamp(last), overdue.Round(time.Second), interval*overdueFactorNum/overdueFactorDen, ev.DedupKey)
}

// publishTimerSkip #263 互斥跳过 info 事件（dedupKey=timer-skip:<workflow>:<tick>，
// level=info——可见跳过不静默；发布失败只落 stderr 不重试）。
func (s *Scheduler) publishTimerSkip(scope, name string, now time.Time, reason string) {
	involved := "Workflow/" + scope + "/" + name
	dedup := fmt.Sprintf("timer-skip:%s/%s:%s", scope, name, now.UTC().Format(time.RFC3339Nano))
	if s.escalator == nil {
		return
	}
	ev := &eventbus.Event{
		Type: schemelib.EventTypeEscalate, Source: Source, Involved: involved,
		At: now, DedupKey: dedup, Level: "info",
	}
	if err := s.escalator.Publish(ev); err != nil {
		s.logf("timer 互斥跳过事件发布失败 workflow=%s/%s dedup=%s：%v", scope, name, dedup, err)
	}
}

// fire 定向启动一条 timer 来源 run（直投 RunSink——Route=workflows/<name>，不经
// dispatch 表；发布失败只注记不中断调度，可丢语义同 patrol）。无论受理/跳过都落一条
// 触发留痕（issue #264 建议 2）。
func (s *Scheduler) fire(e *timerEntry, now time.Time) {
	// 先落 last/next：即使随后受理面崩溃，重启也按本轮到点续接（触发留痕在受理后落，
	// 两者时间差=一次进程内同步调用，可接受；缺 trace 时仍能从 next_due 看出调度活过）。
	s.mu.Lock()
	decl := e.decl
	scope, name := e.scope, e.name
	nextDue := e.last.Add(decl.Interval)
	s.persistEntryLocked(e, e.last, nextDue)
	s.mu.Unlock()

	rec := workflow.TriggerRecord{
		Type:     TickType,
		Source:   Source,
		Involved: "Workflow/" + scope + "/" + name,
		DedupKey: "timer:" + scope + "/" + name + ":" + now.UTC().Format(time.RFC3339Nano),
		Level:    "info",
		At:       now,
		// 受理时刻（issue #246）：timer 直投不经 Trigger 骨架，ReceivedAt 必须显式带上，
		// 否则 RunRecord.StartedAt/首步 history 落零值（挂死判定与耗时显示失效）。
		ReceivedAt: now,
		Route:      "workflows/" + name,
	}
	b := workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: name, Wired: true}
	// #263 定时轮×在途批互斥：同 workflow 非终态 run 或在途批父（batch-incubator*/gh-issue-trigger）
	// 在场=本轮让路——可见跳过（触发留痕 note=skipped:已有在途批 + info 事件），不静默丢轮。
	// 互斥判定只拦「本轮启动」，last/next 已先行入库——节律不漂移。
	if reason := s.timerInFlightReason(name); reason != "" {
		note := "skipped:已有在途批(" + reason + ")"
		s.logf("timer 互斥跳过：workflow=%s/%s %s（dedup=%s）", scope, name, reason,
			fmt.Sprintf("timer-skip:%s/%s:%s", scope, name, now.UTC().Format(time.RFC3339Nano)))
		if s.triggers != nil {
			s.triggers.RecordTimerTick(rec, note)
		}
		s.publishTimerSkip(scope, name, now, reason)
		return
	}
	out := workflow.StartOutcome{Accepted: true}
	if osink, ok := s.runs.(workflow.StartRunOutcomeSink); ok {
		out = osink.StartRunOutcome(rec, b)
	} else {
		s.runs.StartRun(rec, b)
	}
	note := "accepted"
	if out.Accepted {
		note = fmt.Sprintf("accepted run=%d", out.RunID)
	} else {
		note = "skipped:" + out.Reason
		if out.RunID > 0 {
			note += fmt.Sprintf(" run=%d", out.RunID)
		}
	}
	if s.triggers != nil {
		s.triggers.RecordTimerTick(rec, note)
	}
	extra := ""
	if decl.Cron != "" {
		extra = "（cron 声明按 interval 生效——cron 解析缺席诚实降级）"
	}
	// 本行=调度源已投递（受理结果另由 note 标明）：引擎受理面还有互斥/刹车/去重闸
	//（issue #263 timer×在途预备批互斥、v0.32 冷却门），措辞
	// 与留痕互相矛盾。
	s.logf("timer 调度源：到点投递 workflow=%s/%s interval=%s outcome=%s next=%s%s",
		scope, name, decl.Interval, note, stamp(nextDue), extra)
}

// State 调度条目查询快照（「下一次触发时间」可观测——#171 期望 3）。
func (s *Scheduler) State() []EntryState {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := make([]EntryState, 0, len(s.entries))
	for _, e := range s.entries {
		next := e.last.Add(e.decl.Interval)
		if next.Before(now) {
			next = now // 入账后首个 interval 未到点前，next=last+interval（零值 last 由 Add 兜底为远期，钳到 now 呈现「待首轮」）
		}
		out = append(out, EntryState{Scope: e.scope, Name: e.name,
			Interval: e.decl.Interval, Last: e.last, Next: next})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Scope+"/"+out[i].Name < out[j].Scope+"/"+out[j].Name
	})
	return out
}

// stamp RFC3339Nano UTC（与 runtimestore 时间列同形态）。
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
