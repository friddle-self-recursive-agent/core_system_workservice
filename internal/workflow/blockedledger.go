// blockedledger.go —— blocked 因由持久账（#294-2 item2）。
//
// 现象（2026-12-06 生产实证，run 26671-26810 分析）：同词形 blocked 因由跨 run 零沉淀——
// 十个父 run 各自重诊断同一因由各发一条 Escalate（root+bind-role 双通道风暴）；既有
// RunMemo（runmemo.go）是进程内账、注释自认「重启即清」，blocked 因由无跨 run 跨重启的
// 沉淀面。
//
// 本账：按 (involved, 词形归一) 键的升级去重账——
//   - 词形归一=小写+数字/时间戳抹 '#'（run 号/时长因 run 而异，抹去后同因由同键）；
//   - 窗口内（blockedEscalateWindow 缺省 30min）同键第二次起收敛：run 级留痕照旧
//     （缺口可见性不减），只不再重复发 OnEscalate 事件（风暴收敛为一条）；
//   - 持久半边=Store 的 rt_blocked_ledger 表（AppendBlocked/ListBlocked——启动恢复装载，
//     重启后账在；Store 缺席/不实现=进程内账诚实降级，语义同 RunMemo 边界）。
package workflow

import (
	"regexp"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

// blockedEscalateWindow 同词形 blocked 升级去重窗口（缺省 30min——与 SweepStaleSuspended
// 基线阈值同量级：窗口内重复=同因由未缓解的重复诊断，收敛为一条 Escalate）。
const blockedEscalateWindow = 30 * time.Minute

// digitsRe 词形归一的数字抹除（run 号/时长/阈值——因 run 而异的分量）。
var digitsRe = regexp.MustCompile(`\d+`)

// spacesRe 词形归一的空白折叠。
var spacesRe = regexp.MustCompile(`\s+`)

// NormalizeBlockedWord blocked 因由词形归一（小写+数字抹 '#'+空白折叠+截 160——同因由
// 同键；导出=装配层可直接对账）。
func NormalizeBlockedWord(reason string) string {
	w := strings.ToLower(reason)
	w = digitsRe.ReplaceAllString(w, "#")
	w = spacesRe.ReplaceAllString(w, " ")
	w = strings.TrimSpace(w)
	if len(w) > 160 {
		w = w[:160]
	}
	return w
}

// blockedKey (involved, 词形) 的账键。
func blockedKey(involved, wordform string) string { return involved + "|" + wordform }

// blockedStoreFace blocked 账持久面（Store 子集——可选能力；缺席=进程内账诚实降级）。
type blockedStoreFace interface {
	AppendBlocked(r runtimestore.BlockedRow) error
	ListBlocked() ([]runtimestore.BlockedRow, error)
}

// loadBlockedLedger 启动恢复装载（NewRunLog 尾段调用——持久账重启续账；缺席=空账启动）。
func (r *RunLog) loadBlockedLedger() {
	bs, ok := r.opts.Store.(blockedStoreFace)
	if !ok || bs == nil {
		return
	}
	rows, err := bs.ListBlocked()
	if err != nil {
		return // 读失败=空账启动（诚实降级——不编造不阻塞装配）
	}
	r.blockedMu.Lock()
	defer r.blockedMu.Unlock()
	for _, row := range rows {
		at, perr := time.Parse(time.RFC3339Nano, row.LastAt)
		if perr != nil {
			continue
		}
		if r.blockedSeen == nil {
			r.blockedSeen = map[string]time.Time{}
		}
		if cur, ok := r.blockedSeen[row.Key]; !ok || at.After(cur) {
			r.blockedSeen[row.Key] = at
		}
	}
}

// escalateAllowedLocked 升级去重判定（回调前过滤点——**调用方不持 r.mu**：本账有独立锁）。
// true=窗口内首条（放行回调并记账）；false=窗口内同词形重复（收敛——run 级留痕已落，
// 只跳过事件）。记账含持久半边（AppendBlocked——写失败=进程内账兜底，不阻塞回调路径）。
func (r *RunLog) escalateAllowed(involved, reason string, now time.Time) bool {
	wf := NormalizeBlockedWord(reason)
	key := blockedKey(involved, wf)
	r.blockedMu.Lock()
	if r.blockedSeen == nil {
		r.blockedSeen = map[string]time.Time{}
	}
	last, seen := r.blockedSeen[key]
	allowed := !seen || now.Sub(last) > blockedEscalateWindow
	if allowed {
		r.blockedSeen[key] = now
	}
	r.blockedMu.Unlock()
	if !allowed {
		r.mu.Lock()
		r.blockedDeduped++
		r.mu.Unlock()
	}
	if bs, ok := r.opts.Store.(blockedStoreFace); ok && bs != nil {
		row := runtimestore.BlockedRow{Key: key, Involved: involved, Wordform: wf,
			LastAt: stampNano(now), Count: 1}
		if prev, err := bs.ListBlocked(); err == nil {
			for _, p := range prev {
				if p.Key == key {
					row.Count = p.Count + 1
					if !allowed {
						row.LastAt = p.LastAt // 去重命中不推进升级时刻锚（窗口语义守恒）
					}
					break
				}
			}
		}
		_ = bs.AppendBlocked(row) // 写失败=进程内账兜底（诚实降级）
	}
	return allowed
}
