// w5alive.go —— issue #81 自循环活性判据（watchdog 假活性修复的机读核）。
//
// 旧判据（deploy/core-watchdog.sh 共享 SESS 目录 find -newermt）的致命缺陷：
// 共享目录里任何会话文件的新鲜 mtime（含挂死 service 链的 session 文件）都能冒充
// 「自循环 alive」，loop.log 死 2h 仍未点火。本文件把判据换成三件可证伪证据：
//
//	① 独立心跳文件（绝不读共享 sessions 目录，目录 mtime 零权重）；
//	② 内容 seq 严格推进（同 seq / 回退 / 时间戳不前进 = 死，touch 伪造 mtime 无效）；
//	③ profile 隔离路径（profiles/<profile>/loop-heartbeat.json，且文件内容 profile
//	   必须等于目标 profile——别的 profile 的心跳绝不冒充本 profile 活跃）。
//
// 停滞超阈值（缺省 40min，与 watchdog 旧 40min 阈值同口径）发 SessionStalled +
// ApprovalNeeded 两个已注册类型事件（source=core、level=注册表缺省投影；未注册=不发明
// 事件），dedup 语义键只由 profile 决定（不含拍点/时间，避免每小时刷事件）；同一次
// 停滞只发一轮，seq 重新推进即复位（下一段停滞可再发）。每拍判定（含事件与因由）
// 追加写 profile 私有 audit JSONL 留痕；状态文件持久化跨进程存活（重启不重置 seq 基线）。
//
// 零值不可用，经 NewAliveWatcher 构建；Root/Profile 非法或 Scheme/Sink 缺席 = fail-closed
// （判死且零事件），不因配置缺口伪造 alive。
package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const (
	// AliveDefaultThreshold 缺省停滞阈值（与 deploy/core-watchdog.sh 旧 40min 口径一致）。
	AliveDefaultThreshold = 40 * time.Minute
	// AliveFutureSkew 容忍的时钟偏差：心跳时间超前当前超过此值视为伪造。
	AliveFutureSkew = time.Minute
	// AliveProfilesDir 心跳根下的 profile 隔离子目录。
	AliveProfilesDir = "profiles"
	// AliveHeartbeatFile 独立心跳文件名（shell 写入端同契约）。
	AliveHeartbeatFile = "loop-heartbeat.json"
	// AliveStateFile 本评估器私有状态（shell probe 另有自己的状态文件，互不覆盖）。
	AliveStateFile = "loop-alive-go-state.json"
	// AliveAuditFile 判定留痕（JSONL，一行一拍）。
	AliveAuditFile = "loop-alive-go-audit.jsonl"
	// AliveMaxProfileLen profile 名最大长度（路径白名单的一部分）。
	AliveMaxProfileLen = 64

	// AliveStalledType 停滞事件类型（scheme.yaml 注册类型；不新增类型）。
	AliveStalledType = "SessionStalled"
	// AliveApprovalType 同因由的人注意事件类型（scheme.yaml 注册类型）。
	AliveApprovalType = "ApprovalNeeded"
	// AliveEventSource 服务侧判定恒 core（审计事实）。
	AliveEventSource = "core"
)

// Heartbeat 独立心跳内容（mtime 不参与判定；at/seq/profile 三项皆为真值）。
type Heartbeat struct {
	Profile string    `json:"profile"`
	Seq     int64     `json:"seq"`
	At      time.Time `json:"at"`
	PID     int       `json:"pid,omitempty"`
	Note    string    `json:"note,omitempty"`
}

// AliveStatus 一次活性判定结果（可查询、可留痕，不冒充周期在跑）。
type AliveStatus struct {
	At          time.Time     `json:"at"`
	Profile     string        `json:"profile"`
	Alive       bool          `json:"alive"`
	Reason      string        `json:"reason"`
	Seq         int64         `json:"seq"`
	LastSeq     int64         `json:"lastSeq"`
	HeartbeatAt time.Time     `json:"heartbeatAt"`
	Age         time.Duration `json:"age"`
	Published   []string      `json:"published,omitempty"` // 本拍实发事件的 dedupKey
	AuditPath   string        `json:"auditPath"`
}

// AliveSink 事件出站口（*eventbus.Bus 满足；nil=只判定不投递）。
type AliveSink interface {
	Publish(*eventbus.Event) error
}

// AliveWatcher 自循环活性评估器（并发安全；零值不可用，经 NewAliveWatcher 构建）。
type AliveWatcher struct {
	Root      string
	Profile   string
	Threshold time.Duration
	Scheme    *scheme.Scheme
	Sink      AliveSink

	mu   sync.Mutex
	last AliveStatus
}

// NewAliveWatcher 构建评估器；threshold<=0 用缺省 40min（不改变关断语义：
// Root/Profile 非法时 EvaluateAt 直接 fail-closed 判死，不会伪造 alive）。
func NewAliveWatcher(root, profile string, sch *scheme.Scheme, sink AliveSink, threshold time.Duration) *AliveWatcher {
	if threshold <= 0 {
		threshold = AliveDefaultThreshold
	}
	return &AliveWatcher{Root: root, Profile: profile, Threshold: threshold, Scheme: sch, Sink: sink}
}

// ValidAliveProfile profile 名白名单：字母/数字开头，仅 [A-Za-z0-9_.-]，禁 ".."，
// 长度 1..64。防止 "../other" 之类跨 profile 路径穿越（隔离路径的第一道闸）。
func ValidAliveProfile(profile string) bool {
	if profile == "" || len(profile) > AliveMaxProfileLen || strings.Contains(profile, "..") {
		return false
	}
	for i, r := range profile {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		digit := r >= '0' && r <= '9'
		if !letter && !digit && r != '_' && r != '-' && r != '.' {
			return false
		}
		if i == 0 && !letter && !digit {
			return false
		}
	}
	return true
}

// AliveProfileDir profile 隔离目录：<root>/profiles/<profile>。
func AliveProfileDir(root, profile string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("w5alive: 心跳根目录为空")
	}
	if !ValidAliveProfile(profile) {
		return "", fmt.Errorf("w5alive: 非法 profile %q（白名单 [A-Za-z0-9_.-] 且禁 ..）", profile)
	}
	return filepath.Join(root, AliveProfilesDir, profile), nil
}

// AliveHeartbeatPath profile 独立心跳文件路径（共享 SESS 目录永不参与）。
func AliveHeartbeatPath(root, profile string) (string, error) {
	dir, err := AliveProfileDir(root, profile)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, AliveHeartbeatFile), nil
}

// aliveState 跨进程持久化的判定基线（每次 revive 刷新；stall 段用 seq 判新旧）。
type aliveState struct {
	LastSeq    int64     `json:"lastSeq"`
	LastAt     time.Time `json:"lastAt"`
	Stalled    bool      `json:"stalled"`
	StallSeq   int64     `json:"stallSeq"`
	LastReason string    `json:"lastReason,omitempty"`
}

type aliveAudit struct {
	At          time.Time `json:"at"`
	Profile     string    `json:"profile"`
	Alive       bool      `json:"alive"`
	Reason      string    `json:"reason"`
	Seq         int64     `json:"seq"`
	LastSeq     int64     `json:"lastSeq"`
	HeartbeatAt time.Time `json:"heartbeatAt,omitempty"`
	Published   []string  `json:"published,omitempty"`
}

// LastStatus 最近一次判定快照（未判过=零值；观测面，不冒充心跳仍在推进）。
func (w *AliveWatcher) LastStatus() AliveStatus {
	if w == nil {
		return AliveStatus{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.last
	s.Published = append([]string(nil), w.last.Published...)
	return s
}

// Run 周期评估主循环（ctx 取消即退场；interval<=0=关断零评估）。
// 单拍错误不中断下拍（可丢语义），失败因由由当拍 audit 留痕，绝不因错误伪造 alive。
func (w *AliveWatcher) Run(ctx context.Context, interval time.Duration) {
	if w == nil || interval <= 0 || ctx == nil {
		return
	}
	tk := time.NewTicker(interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tk.C:
			_, _ = w.EvaluateAt(now)
		}
	}
}

// Evaluate 以当前时间做一次判定（生产拍点；显式时间版本见 EvaluateAt）。
func (w *AliveWatcher) Evaluate() (AliveStatus, error) {
	return w.EvaluateAt(time.Now())
}

// EvaluateAt 一次活性判定：读独立心跳 → 校验 profile/seq/at → 状态推进或停滞事件 → 留痕。
// 判死不返回 error（死亡是合法判定）；error 只代表配置/IO 失败，且当拍仍留痕 fail-closed。
func (w *AliveWatcher) EvaluateAt(now time.Time) (AliveStatus, error) {
	if w == nil {
		return AliveStatus{}, errors.New("w5alive: 评估器缺席")
	}
	dir, err := AliveProfileDir(w.Root, w.Profile)
	if err != nil {
		return AliveStatus{At: now, Profile: w.Profile, Reason: "invalid-profile"}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return AliveStatus{At: now, Profile: w.Profile, Reason: "state-dir-unavailable"}, err
	}
	statePath := filepath.Join(dir, AliveStateFile)
	auditPath := filepath.Join(dir, AliveAuditFile)
	st, stateErr := loadAliveState(statePath)

	status := AliveStatus{At: now, Profile: w.Profile, AuditPath: auditPath}
	var hb Heartbeat
	if stateErr != nil {
		status.Reason = "state-unreadable" // 基线损坏：fail-closed（不把未知 seq 当新推进）
		// 尽力读心跳内容仅为审计与「当前 seq 已见过」基线：损坏后不把同一 seq 当新推进。
		if raw, rerr := os.ReadFile(filepath.Join(dir, AliveHeartbeatFile)); rerr == nil {
			var seen Heartbeat
			if json.Unmarshal(raw, &seen) == nil {
				status.Seq, status.HeartbeatAt = seen.Seq, seen.At
				if seen.Seq > 0 {
					st.LastSeq, st.LastAt = seen.Seq, seen.At
				}
			}
		}
	} else if raw, err := os.ReadFile(filepath.Join(dir, AliveHeartbeatFile)); err != nil {
		status.Reason = "no-heartbeat" // 文件缺席/不可读=死（不看共享目录、不看目录 mtime）
	} else if err := json.Unmarshal(raw, &hb); err != nil {
		status.Reason = "malformed-heartbeat"
	} else if hb.Profile != w.Profile {
		status.Reason = "profile-mismatch" // 别的 profile 的账目不冒充本 profile
	} else if hb.Seq <= 0 {
		status.Reason = "invalid-seq"
	} else if hb.At.IsZero() {
		status.Reason = "invalid-at"
	} else if hb.At.After(now.Add(AliveFutureSkew)) {
		status.Reason = "future-heartbeat"
	} else {
		status.Seq, status.HeartbeatAt = hb.Seq, hb.At
		status.Age = now.Sub(hb.At)
		status.LastSeq = st.LastSeq
		switch {
		case status.Age > w.Threshold:
			status.Reason = "stale-heartbeat"
		case st.LastSeq > 0 && hb.Seq <= st.LastSeq:
			status.Reason = "seq-stalled" // touch 伪造 mtime 无效：内容 seq 未推进即死
		case !st.LastAt.IsZero() && !hb.At.After(st.LastAt):
			status.Reason = "time-stalled" // seq 变了但时间倒退/原地，同样不算推进
		default:
			status.Alive, status.Reason = true, "heartbeat-advanced"
			st = aliveState{LastSeq: hb.Seq, LastAt: hb.At}
		}
	}

	if !status.Alive {
		// 基线损坏也照发（保守判死，不让状态缺口静默吞掉告警）；每次停滞段只发一轮
		// 事件；seq 重新推进（或进程重启后状态复位）才允许再发。
		if st.Stalled && st.StallSeq == status.Seq && st.LastReason == status.Reason {
			status.Published = nil
		} else {
			status.Published = w.publishStall(now, status.Reason)
			st.Stalled, st.StallSeq, st.LastReason = true, status.Seq, status.Reason
		}
	}

	saveErr := writeAliveState(statePath, st)
	auditErr := appendAliveAudit(auditPath, aliveAudit{
		At: now, Profile: w.Profile, Alive: status.Alive, Reason: status.Reason,
		Seq: status.Seq, LastSeq: status.LastSeq, HeartbeatAt: status.HeartbeatAt,
		Published: status.Published,
	})
	w.mu.Lock()
	w.last = status
	w.mu.Unlock()
	return status, errors.Join(stateErr, saveErr, auditErr)
}

// publishStall 发两条既有注册类型事件；dedup 语义键只由 profile 决定（不含拍点）。
// Scheme 未注册任一类型=零事件（注册表闸门前置，不发明事件）；Sink 缺席=零事件只留痕。
func (w *AliveWatcher) publishStall(now time.Time, reason string) []string {
	if w.Sink == nil || w.Scheme == nil {
		return nil
	}
	stalled, err1 := w.Scheme.LookupEventType(AliveStalledType)
	approval, err2 := w.Scheme.LookupEventType(AliveApprovalType)
	if err1 != nil || err2 != nil {
		return nil
	}
	involved := "ServiceInstance/systems/agent/loop-alive-" + w.Profile
	events := []*eventbus.Event{
		{
			Type: AliveStalledType, Source: AliveEventSource, Involved: involved, At: now,
			DedupKey: "session:loop-alive:" + w.Profile, Level: levelOr(stalled.DefaultLevel, "error"),
		},
		{
			Type: AliveApprovalType, Source: AliveEventSource, Involved: involved, At: now,
			DedupKey: "loop-alive:stall:" + w.Profile, Level: levelOr(approval.DefaultLevel, "warn"),
		},
	}
	keys := make([]string, 0, len(events))
	for _, evt := range events {
		if err := w.Sink.Publish(evt); err == nil {
			keys = append(keys, evt.DedupKey)
		}
	}
	return keys
}

func levelOr(level, fallback string) string {
	if strings.TrimSpace(level) == "" {
		return fallback
	}
	return level
}

// loadAliveState 读状态基线（文件缺席=零值合法；损坏=显式错误，调用侧 fail-closed）。
func loadAliveState(path string) (aliveState, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return aliveState{}, nil
	}
	if err != nil {
		return aliveState{}, err
	}
	var st aliveState
	if err := json.Unmarshal(raw, &st); err != nil {
		return aliveState{}, fmt.Errorf("w5alive: 状态文件 %s 损坏: %w", path, err)
	}
	return st, nil
}

// writeAliveState 同目录临时文件 + rename 原子落盘（不留半截状态）。
func writeAliveState(path string, st aliveState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".loop-alive-state-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// appendAliveAudit 每拍一行追加留痕（含未发事件的因由，缺口可查）。
func appendAliveAudit(path string, rec aliveAudit) error {
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}
