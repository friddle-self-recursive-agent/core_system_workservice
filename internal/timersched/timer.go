// Package timersched —— Workflow triggers.timer 调度源（issue #171）。
//
// 声明面：Workflow spec.triggers.timer 词形 {enabled, interval, cron, resync}
// （scheme.yaml Workflow spec 声明、standard-workflow.md 模板、concepts/workflow.md 规则 6
// 「timer.resync 是 level-triggered 保险丝」同源）。历史缺口：声明被 validate_decl 接受
// 但无任何调度器消费——timer 来源 run 永不产生（静默缺口，#171 实证：gh-issue-trigger/
// agent-release/builtin-devops-core 等存量声明零 run）。
//
// 本调度器（最小实现）：cored 装配层定时 tick（30s 步长）扫描文档库全部 Workflow 对象的
// spec.triggers.timer 声明，enabled ∧ interval>0 的条目按 interval 到点**定向**拉起一次
// timer 来源 run——直投 RunSink.StartRun（Route=workflows/<name>，Executor=workflow），
// 不经 dispatch 表（避开 #173 表序首行胜出 shadowing：timer run 归属恒是声明它的
// workflow 本体，不该被其它 GhIssueEvent 行截走）。run 记录 Source=timer（trigger.go
// Source 词表既有词形），Type=TimerTick（留痕类型投影词形——非总线事件，不进 event_log
// 主干；直投是装配层拉起面与 scheduler spawn 桥同族的装配行为，事件零旁路红线不破：
// 不经总线就没有旁路可言，run 投影面照常记账可查）。
//
// 关断纪律（与 patrol/ghwatch 同范式）：任一判据缺席（repo/runs 未挂接、无 enabled
// 声明）=不启动，stderr 装配锚可见不静默。cron 词形声明接受但本段按 interval 生效
// （cron 解析器缺席=诚实降级，声明面零翻转；resync 同词形记录不消费）。
// 重启恢复：进程内 last-fire 账（重启即重置，重启后首个 interval 到点照常拉起——
// 调度恢复、不丢后续周期；跨重启 last-fire 持久化 declared-deferred）。
package timersched

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"gopkg.in/yaml.v3"
)

// Source timer 来源 run 的 source 审计值（workflow/trigger.go Source 词表既有词形；
// TriggerRecord.Source=timer——run 视图来源列可读）。
const Source = "timer"

// TickType timer 来源 run 的触发类型投影词形（非总线事件类型；run 视图 type 列可读，
// 与 GhIssueEvent/ReconcileTick 同列展示）。
const TickType = "TimerTick"

// tickStep 扫描/判定步长：30s——interval 声明粒度（分钟级）下的足够密度，抖动≤一个步长。
const tickStep = 30 * time.Second

// TimerDecl spec.triggers.timer 声明投影。
type TimerDecl struct {
	Enabled  bool          // 显式 enabled:true 才生效（缺省关断——保守不发明行为面）
	Interval time.Duration // 到点间隔（非法/缺席=条目不生效，stderr 可见）
	Cron     string        // cron 词形原文（本段接受不解析——按 interval 生效，诚实降级）
	Resync   time.Duration // 巡检兜底声明（记录不消费——declared-deferred）
}

type timerDeclRaw struct {
	Spec struct {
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
	if t.Enabled == nil || !*t.Enabled {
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

// EntryState 调度条目查询投影（State()；「下一次触发时间」可观测面——#171 期望 3）。
type EntryState struct {
	Scope    string
	Name     string
	Interval time.Duration
	Last     time.Time // 最近一次拉起时刻（零值=尚未拉起）
	Next     time.Time // 下一次到点时刻
}

// Scheduler timer 调度源（cored 装配层持有）。零值不可用，经 New 构建。
type Scheduler struct {
	repo ListSource
	runs RunSink
	logf func(string, ...any)
	now  func() time.Time

	mu      sync.Mutex
	entries map[string]*timerEntry // key=scope/name
}

type timerEntry struct {
	scope, name string
	decl        TimerDecl
	last        time.Time // 零值=进程内尚未拉起（重启重置口径）
}

// New 构建 timer 调度源。logf=nil=stderr 缺省；now 缺省 time.Now（测试注入）。
func New(repo ListSource, runs RunSink, logf func(string, ...any)) *Scheduler {
	if logf == nil {
		logf = func(f string, a ...any) { os.Stderr.WriteString(f + "\n") }
	}
	return &Scheduler{repo: repo, runs: runs, logf: logf, now: time.Now,
		entries: map[string]*timerEntry{}}
}

// Scan 扫描文档库 Workflow 声明刷新调度条目集（enabled 声明在案才入账——增量保 last，
// 声明移除/关断即出账）。返回当前条目数（装配锚 stderr 报告用）。
func (s *Scheduler) Scan() int {
	objs, err := s.repo.List(context.Background(), "Workflow", "")
	if err != nil {
		s.logf("timer 调度源扫描失败：%v（本拍沿用既有条目集）", err)
		return s.count()
	}
	seen := map[string]bool{}
	for _, o := range objs {
		key := o.Scope + "/" + o.Name
		decl, ok := ParseTimerDecl(o.Content)
		if !ok {
			continue // 未声明/关断/interval 非法=不入账（既有条目保留——文档瞬时态不抖账）
		}
		seen[key] = true
		s.mu.Lock()
		if e, ok := s.entries[key]; ok {
			e.decl = decl // 声明热更新（interval 改声明下拍生效）
		} else {
			// 新条目入账即盖 last=当前拍（首个 interval 自入账起算——调度可预期，不即席抢跑）。
			s.entries[key] = &timerEntry{scope: o.Scope, name: o.Name, decl: decl, last: s.now()}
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

// Run 调度主循环（ctx 取消即退场，幂等可重启）：每 tickStep 一拍——扫描刷新条目集 +
// 到点判定拉起。任一拍失败不中断循环（可丢语义——下一拍重扫）。
func (s *Scheduler) Run(ctx context.Context) {
	s.Scan()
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

// tick 到点判定：now-last ≥ interval 即拉起（last=入账/上次拉起拍点——入账时即盖，首个
// interval 自入账起算，不即席抢跑）。
func (s *Scheduler) tick(now time.Time) {
	s.mu.Lock()
	var due []*timerEntry
	for _, e := range s.entries {
		if now.Sub(e.last) < e.decl.Interval {
			continue
		}
		e.last = now
		due = append(due, e)
	}
	s.mu.Unlock()
	for _, e := range due {
		s.fire(e, now)
	}
}

// fire 定向拉起一条 timer 来源 run（直投 RunSink——Route=workflows/<name>，不经
// dispatch 表；发布失败只注记不中断调度，可丢语义同 patrol）。
func (s *Scheduler) fire(e *timerEntry, now time.Time) {
	rec := workflow.TriggerRecord{
		Type:     TickType,
		Source:   Source,
		Involved: "Workflow/" + e.scope + "/" + e.name,
		DedupKey: "timer:" + e.scope + "/" + e.name + ":" + now.UTC().Format(time.RFC3339Nano),
		Level:    "info",
		At:       now,
		// 受理时刻（issue #246）：timer 直投不经 Trigger 骨架，ReceivedAt 必须显式带上，
		// 否则 RunRecord.StartedAt/首步 history 落零值（挂死判定与耗时显示失效）。
		ReceivedAt: now,
		Route:      "workflows/" + e.name,
	}
	b := workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: e.name, Wired: true}
	s.runs.StartRun(rec, b)
	note := ""
	if e.decl.Cron != "" {
		note = "（cron 声明按 interval 生效——cron 解析缺席诚实降级）"
	}
	// 本行=调度源已投递（不是「run 已落」）：引擎受理面还有互斥/刹车/去重闸
	//（issue #263 timer×在途孵化批互斥、v0.32 冷却门——被拦时引擎侧另有跳过节），
	// 措辞不冒充「拉起」以免两行日志互相矛盾。
	s.logf("timer 调度源：到点投递 timer run workflow=%s/%s interval=%s%s", e.scope, e.name, e.decl.Interval, note)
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
			next = now // 入账后首个 interval 未到点前，next=last+interval（零值 last 由 Add 兜底为远期，钳到 now 呈现「待首拍」）
		}
		out = append(out, EntryState{Scope: e.scope, Name: e.name,
			Interval: e.decl.Interval, Last: e.last, Next: next})
	}
	return out
}
