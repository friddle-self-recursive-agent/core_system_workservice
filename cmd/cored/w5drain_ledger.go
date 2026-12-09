// w5drain_ledger.go —— issue #82 排空闸/重启恢复的共享留痕账（JSONL 追加式，按 key 幂等）。
//
// 设计红线（issue #82 作者回评）：disposed ≠ done。本文件只记「观察到的事实」
// （宿主优雅退出通知 pid+exitCode+signal、reattach 意图、receipt-missing 升级），
// 绝不写 ServiceSessionCompleted、绝不回调 RunLog.ServiceSignal、绝不把挂起 run 翻终态。
// 每次恢复动作按 (kind, workflow, run, node, session) 键去重——重启后重复扫描不重复上报。
//
// 落盘路径由部署侧 env 注入（CORE_SYSTEM_W5DRAIN_LEDGER）；空=进程内账（同进程幂等，
// 跨重启不持久——诚实降级，缺口在 state 面可见）。文件权限 0600，目录 0700，绝不落公开仓。
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// W5Drain 留痕动作词（kind）——账本键的第一段，区分「客观通知」与「恢复决策」。
const (
	W5DrainKindShutdown       = "shutdown"        // 宿主/会话侧优雅关闭前通知（exitCode+signal+completed 原样记）
	W5DrainKindReattach       = "reattach"        // 恢复扫描判定会话锚仍活——只记重新挂接意图，不改 run 状态
	W5DrainKindReceiptMissing = "receipt-missing" // 完成回执缺失——升级 attention，不冒充完成
	W5DrainKindBoot           = "boot"            // lazy 恢复的重启幂等标记（同 boot id 只扫一次）
)

// W5DrainNotice 一条留痕/恢复动作（JSONL 一行；字段零值=诚实缺席不编造）。
type W5DrainNotice struct {
	Key       string `json:"key"`  // 幂等键（W5DrainNoticeKey 生成）
	Kind      string `json:"kind"` // shutdown|reattach|receipt-missing|boot
	Workflow  string `json:"workflow,omitempty"`
	Run       int64  `json:"run,omitempty"`
	Node      string `json:"node,omitempty"`
	Session   string `json:"session,omitempty"`
	ExitCode  *int   `json:"exitCode,omitempty"` // 真实退出码；SIGTERM 打断时 nil（不猜 0）
	Signal    string `json:"signal,omitempty"`   // SIGTERM/SIGINT/…（优雅关闭前通知）
	Completed bool   `json:"completed"`          // 只有显式上报 exitCode=0 且无信号且主动声明才为 true
	Reason    string `json:"reason,omitempty"`   // 恢复判定因由（shutdown-no-completion / restart-orphan …）
	Type      string `json:"type,omitempty"`     // 待发事件类型（receipt-missing=Escalate，非 ServiceSessionCompleted）
	Level     string `json:"level,omitempty"`
	DedupKey  string `json:"dedupKey,omitempty"`
	Involved  string `json:"involved,omitempty"`
	At        string `json:"at"` // RFC3339Nano
}

// W5DrainNoticeKey 幂等键构造（同 kind+锚+会话恒同键——重复恢复扫描幂等）。
func W5DrainNoticeKey(kind, workflow string, run int64, node, session string) string {
	return kind + ":" + workflow + ":" + fmt.Sprint(run) + ":" + node + ":" + session
}

// NormalizeW5DrainNotice 宿主通知归一化+防冒真：
//   - workflow/node/run 三锚必填（缺一=拒绝，不能落无锚的动作）；
//   - completed 只有「显式声明 + exitCode=0 + 无信号」才为真；其余一律 false
//     （SIGTERM/disposed/无退出码永不冒充成功）。
//   - kind 缺省=shutdown；At 缺省=当前 UTC。
func NormalizeW5DrainNotice(raw W5DrainNotice, now time.Time) (W5DrainNotice, error) {
	n := raw
	n.Workflow = strings.TrimSpace(n.Workflow)
	n.Node = strings.TrimSpace(n.Node)
	n.Session = strings.TrimSpace(n.Session)
	n.Kind = strings.TrimSpace(n.Kind)
	if n.Kind == "" {
		n.Kind = W5DrainKindShutdown
	}
	if n.Workflow == "" || n.Node == "" || n.Run <= 0 {
		return W5DrainNotice{}, fmt.Errorf("w5drain 通知三锚不全（需 workflow/run>0/node）：%+v", raw)
	}
	if n.ExitCode == nil && strings.TrimSpace(n.Signal) == "" && !n.Completed {
		return W5DrainNotice{}, fmt.Errorf("w5drain 通知缺事实载荷（需 exitCode 或 signal 或 completed 之一）")
	}
	if n.ExitCode == nil || *n.ExitCode != 0 || strings.TrimSpace(n.Signal) != "" {
		n.Completed = false
	}
	n.Signal = strings.TrimSpace(n.Signal)
	n.Reason = strings.TrimSpace(n.Reason)
	if n.At == "" {
		n.At = now.UTC().Format(time.RFC3339Nano)
	}
	n.Key = W5DrainNoticeKey(n.Kind, n.Workflow, n.Run, n.Node, n.Session)
	return n, nil
}

// W5DrainLedger 追加式锁账（并发安全；文件持久化为可选，内存去重恒在）。
type W5DrainLedger struct {
	path  string
	mu    sync.Mutex
	byKey map[string]W5DrainNotice
	order []W5DrainNotice
}

// OpenW5DrainLedger 打开账本（path 为空=纯内存；既有文件逐行装载续接，坏行跳过不静默
// ——坏行只影响该条去重，不阻断启动）。
func OpenW5DrainLedger(path string) (*W5DrainLedger, error) {
	l := &W5DrainLedger{path: strings.TrimSpace(path), byKey: map[string]W5DrainNotice{}}
	if l.path == "" {
		return l, nil
	}
	if abs, err := filepath.Abs(l.path); err == nil {
		l.path = abs
	}
	if dir := filepath.Dir(l.path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("w5drain 账本建目录 %s: %w", dir, err)
		}
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("w5drain 账本打开 %s: %w", l.path, err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var n W5DrainNotice
		if json.Unmarshal([]byte(line), &n) != nil || n.Key == "" {
			continue // 坏行=该条不参与去重，后续行照读
		}
		if _, dup := l.byKey[n.Key]; !dup {
			l.byKey[n.Key] = n
			l.order = append(l.order, n)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("w5drain 账本读取 %s: %w", l.path, err)
	}
	return l, nil
}

// Add 记一条（同 key 幂等：返回 false 不写盘不重复）；先写盘成功才进内存——内存状态
// 永不领先持久化事实（重启后不出现「账上有、盘上没有」的假幂等）。
func (l *W5DrainLedger) Add(n W5DrainNotice) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n.Key == "" {
		return false, fmt.Errorf("w5drain 账本拒绝空 key 行")
	}
	if _, dup := l.byKey[n.Key]; dup {
		return false, nil
	}
	if n.At == "" {
		n.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if l.path != "" {
		line, err := json.Marshal(n)
		if err != nil {
			return false, fmt.Errorf("w5drain 账本编码: %w", err)
		}
		f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return false, fmt.Errorf("w5drain 账本追加 %s: %w", l.path, err)
		}
		_, werr := f.Write(append(line, '\n'))
		cerr := f.Close()
		if werr != nil {
			return false, fmt.Errorf("w5drain 账本写入 %s: %w", l.path, werr)
		}
		if cerr != nil {
			return false, fmt.Errorf("w5drain 账本关闭 %s: %w", l.path, cerr)
		}
	}
	l.byKey[n.Key] = n
	l.order = append(l.order, n)
	return true, nil
}

// Has 幂等查询（kind+锚+会话同键在册即 true）。
func (l *W5DrainLedger) Has(kind, workflow string, run int64, node, session string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.byKey[W5DrainNoticeKey(kind, workflow, run, node, session)]
	return ok
}

// Find 取一条在册行（无=ok=false；返回副本，调用方改不动账）。
func (l *W5DrainLedger) Find(kind, workflow string, run int64, node, session string) (W5DrainNotice, bool) {
	if l == nil {
		return W5DrainNotice{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	n, ok := l.byKey[W5DrainNoticeKey(kind, workflow, run, node, session)]
	return n, ok
}

// List 快照（旧→新；供诊断面消费）。
func (l *W5DrainLedger) List() []W5DrainNotice {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]W5DrainNotice, len(l.order))
	copy(out, l.order)
	return out
}
