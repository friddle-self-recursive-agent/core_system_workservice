// incubator.go —— issue #128 预备循环活性探针（第四方兜底）。
//
// 背景：gh-issue-trigger 的预备循环有三条触发源（gh-watch 事件 / workflow timer /
// watchdog LoopRequested）。三者同时缺席时，即便仓库里还有 open needs-triage issue，
// 也没有任何一方发现「有活没干」并补发预备批次事件——实测 14h 无新 run、9 条 issue
// 无人研判。本文件提供独立于三条源的第四方判据：
//
//	① 停滞判据：open needs-triage > 0 且 RunState.Started 连续 N 轮（缺省 2 轮）不变 →
//	   补发一次 GhIssueEvent（与 issue-create 同通路），把预备批次重新点起来；
//	② 显式告警：同一次停滞再发一条 Escalate（stable dedup key，不含时间戳——issue #88
//	   口径），不再只依赖 watchdog mtime；
//	③ 有界去重：一次停滞段只发一轮，started 推进/issue 清零即复位；dedup key 只由
//	   repo+started 决定，同源同段跨轮不刷屏。
//
// 纯判定 + 出站，不采集（采集在装配层 cmd/cored/patrolauto.go）：采集失败=样本缺席，
// 本探针按「无活可孵」零动作，不因单源缺口伪造 stalled。零值不可用，经
// NewIncubationProbe 构建；Sink 缺席=零出站。
package patrol

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const (
	// IncubatorDefaultStallRounds 缺省停滞轮数（issue #128 建议 1：2 个巡检周期内不变）。
	IncubatorDefaultStallRounds = 2
	// IncubatorReviveType 补发事件类型（与 scheme 注册词/auto-audit 批次事件同源，零新类型）。
	IncubatorReviveType = AutoAuditEventType // GhIssueEvent
	// IncubatorReviveSource 服务侧判定恒 core（审计事实）。
	IncubatorReviveSource = AutoAuditEventSource // core
	// IncubatorEscalateType 显式告警类型（scheme 注册词，不发明类型）。
	IncubatorEscalateType = schemelib.EventTypeEscalate
	// IncubatorEscalateLevel 告警级（Escalate 注册表缺省投影=error）。
	IncubatorEscalateLevel = "error"
	// IncubatorEscalateInvolved 告警锚：gh-issue-trigger workflow（触发源缺位的责任面）。
	IncubatorEscalateInvolved = "Workflow/global/gh-issue-trigger"
)

// IncubationSnapshot 一拍探针输入（装配层从 GitHub issue-list + RunLog.State() 投影；零编造）。
type IncubationSnapshot struct {
	At              time.Time
	Started         int64   // RunState.Started（累计 start；停滞判据的锚）
	OpenNeedsTriage int     // open 且带 needs-triage 标签的 issue 数；<=0=无活可孵
	IssueRefs       []int64 // 上述 issue 的号码（升序可复现；用于 revive 事件锚，空=repo 级锚）
}

// IncubationResult 一拍判定结果。
type IncubationResult struct {
	At              time.Time `json:"at"`
	Started         int64     `json:"started"`
	OpenNeedsTriage int       `json:"openNeedsTriage"`
	Stalled         bool      `json:"stalled"`   // 本轮命中停滞判据（含未达轮数/本段已发）
	Revived         bool      `json:"revived"`   // 本轮真补发了 GhIssueEvent
	Escalated       bool      `json:"escalated"` // 本轮真补发了 Escalate
	Reason          string    `json:"reason"`
	ReviveKey       string    `json:"reviveKey,omitempty"`
	EscalateKey     string    `json:"escalateKey,omitempty"`
}

// IncubationProbe 预备活性探针（并发安全；零值不可用，经 NewIncubationProbe 构建）。
// 状态只在进程内存：重启后首轮重新基线（不因重启伪造停滞），事件总线 dedup 兜住
// 重启瞬间的重复补发。
type IncubationProbe struct {
	Repo        string
	StallRounds int
	Sink        AliveSink // *eventbus.Bus 满足；nil=零出站

	mu        sync.Mutex
	primed    bool // 是否已建立 started 基线
	last      IncubationResult
	lastStart int64
	rounds    int  // started 未变的连续轮数
	episode   bool // 当前停滞段是否已发过一轮（有界）
}

// NewIncubationProbe 构建探针；stallRounds<=0 用缺省 2。
func NewIncubationProbe(repo string, stallRounds int, sink AliveSink) *IncubationProbe {
	if stallRounds <= 0 {
		stallRounds = IncubatorDefaultStallRounds
	}
	return &IncubationProbe{Repo: repo, StallRounds: stallRounds, Sink: sink}
}

// LastStatus 最近一拍判定快照（未判过=零值；观测面）。
func (p *IncubationProbe) LastStatus() IncubationResult {
	if p == nil {
		return IncubationResult{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last
}

// reset 复位停滞段状态（started 推进 / issue 清零 / 基线重建时调用，须持锁）。
func (p *IncubationProbe) reset(started int64) {
	p.rounds = 0
	p.episode = false
	p.lastStart = started
}

// Observe 一拍判定：更新停滞段状态，命中则发补发事件+告警（各段仅一轮）。
// error 只代表出站失败（发布缺口可见，不影响状态推进；失败段不重试由下轮新段或总线
// dedup 决定，绝不因错误伪造已补发）。
func (p *IncubationProbe) Observe(snap IncubationSnapshot) (IncubationResult, error) {
	if p == nil {
		return IncubationResult{}, errors.New("incubator: 探针缺席")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	res := IncubationResult{At: snap.At, Started: snap.Started, OpenNeedsTriage: snap.OpenNeedsTriage}

	// 无活可孵：清零状态，零事件（不因「started 不动」误判——那只是没有待孵 issue）。
	if snap.OpenNeedsTriage <= 0 {
		p.reset(snap.Started)
		p.last = res
		return res, nil
	}
	// 首轮只建基线：进程重启/首次装配不立即伪造停滞。
	if !p.primed {
		p.primed = true
		p.reset(snap.Started)
		res.Reason = "baseline"
		p.last = res
		return res, nil
	}
	// started 变化：推进=复位可再判；回退=乱序/重启，重基线不误判。
	if snap.Started != p.lastStart {
		p.reset(snap.Started)
		res.Reason = "started-advanced"
		p.last = res
		return res, nil
	}

	// open needs-triage > 0 且 started 连续不变 → 停滞段推进。
	p.rounds++
	res.Stalled = true
	res.Reason = fmt.Sprintf("open-needs-triage=%d started=%d 连续 %d 轮无新 run",
		snap.OpenNeedsTriage, snap.Started, p.rounds)
	if p.rounds < p.StallRounds || p.episode || p.Sink == nil {
		p.last = res
		return res, nil
	}

	// 命中：一段只发一轮。revive 锚优先取真实 open issue 号（不编造），无号用 repo 级。
	repo := p.Repo
	involved := "Repository/global/" + repo
	for _, n := range snap.IssueRefs {
		if n > 0 {
			involved = fmt.Sprintf("Repository/global/%s#%d", repo, n)
			break
		}
	}
	started := snap.Started
	revive := &eventbus.Event{
		Type: IncubatorReviveType, Source: IncubatorReviveSource,
		Involved: involved, At: snap.At,
		DedupKey: fmt.Sprintf("incubator-revive:%s:%d", repo, started),
		Level:    "info",
	}
	escalate := &eventbus.Event{
		Type: IncubatorEscalateType, Source: IncubatorReviveSource,
		Involved: IncubatorEscalateInvolved, At: snap.At,
		DedupKey: fmt.Sprintf("incubator-stall:%s:%d", repo, started),
		Level:    IncubatorEscalateLevel,
	}
	var errs []error
	if err := p.Sink.Publish(revive); err != nil {
		errs = append(errs, fmt.Errorf("补发预备批次事件失败: %w", err))
	} else {
		res.Revived, res.ReviveKey = true, revive.DedupKey
	}
	if err := p.Sink.Publish(escalate); err != nil {
		errs = append(errs, fmt.Errorf("预备停滞告警失败: %w", err))
	} else {
		res.Escalated, res.EscalateKey = true, escalate.DedupKey
	}
	p.episode = true // 无论单独成功与否都占位：同段不重试，缺口由 stderr/错误可见
	p.last = res
	return res, errors.Join(errs...)
}
