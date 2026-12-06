// wake_bridge.go —— 唤醒桥（事件→自循环拉起）。
//
// 设计：core_design/concepts/cli.md / rule_ux.md R-UX-8（命令行提交事件触发系统自循环）。
// 链路：事件总线 → dispatch → agent 族绑定 → WakeNotifier（本文件）→ 宿主 plugin
// /wake/spawn → 部署侧 loop 命令拉起 core-headless 会话。
//
// 边界：
//   - 只在部署侧显式配置 CORE_SYSTEM_WAKE_ADDR 时启用；缺省=纯投影（既有行为面零翻转）。
//   - 只转发白名单事件类型（缺省 LoopRequested + Escalate——issue #166）且 agent 锚以 root 开头；
//     其余唤醒零出站。Escalate 另过 level 闸（debug/info 不拉起，warn/error/fatal 放行）。
//   - 出站只 POST 固定载荷到宿主 loopback，**不执行任何命令**；命令由宿主侧配置。
//   - 异步发送（事件订阅路径不被 HTTP 阻塞）；失败只 stderr 注记，不翻转事件受理。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// wakeNotifier 包装现有 WakeSink：先记投影，再按白名单发宿主唤醒桥；受理回执的会话锚
// 回填 run/唤醒投影（G-08——/v1/loop/current 活体 loop+sessionId 判据的数据源：宿主回执
// sessionId 优先，缺席=宿主进程句柄 pid:<n> 最小非空锚——诚实降级词形，装配注记随 stderr）。
type wakeNotifier struct {
	inner    workflow.WakeSink
	runs     *workflow.RunLog
	wakes    *workflow.WakeLog
	url      string
	hc       *http.Client
	triggers map[string]bool
	bus      *eventbus.Bus // 通道故障上屏（HeartbeatLost——issue #49）；nil=只 stderr 注记
	sch      *scheme.Scheme

	// 点火节流（2026-12-04 事故：循环无限自触发导致 13 run/秒、load 317）。
	// 同一 target 两次点火至少间隔 cooldown；超频请求丢弃并计数（丢弃也留痕，不静默）。
	throttleMu  sync.Mutex
	lastWakeAt  map[string]time.Time
	cooldown    time.Duration
	droppedWake int64
}

// newWakeNotifier 构建唤醒桥（addr 可为 host:port 或 http://host:port）。bus/sch 可为 nil
// （纯投影装配/测试零值）——此时通道故障只 stderr 注记不合成事件，行为面零翻转。
func newWakeNotifier(inner workflow.WakeSink, runs *workflow.RunLog, wakes *workflow.WakeLog, addr string, bus *eventbus.Bus, sch *scheme.Scheme) *wakeNotifier {
	// #270 B3：runtime.notify.wake.cooldown 声明（env 词形 CORE_SYSTEM_WAKE_COOLDOWN
	// 兼容窗口兜底——NotifyOver 内收拢；缺省 1m 零翻转）。
	cooldown := sch.NotifyOver(scheme.NotifyConfig{WakeCooldown: time.Minute}).WakeCooldown
	addr = strings.TrimSpace(addr)
	if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		addr = "http://" + addr
	}
	// #170 C4：拉起白名单声明化——env CORE_SYSTEM_WAKE_TYPES 是部署面显式覆盖；
	// 缺席时按 scheme.eventTypes[].wake 声明（LoopRequested/Escalate 两型在核心 scheme
	// 声明 wake:true）。scheme 缺席/事件未注册=回退既有两型（纯投影/测试零值零翻转）。
	triggers := map[string]bool{}
	// #270 B3：runtime.notify.wake.types（env 词形兜底在 NotifyOver 内；空=回退 eventTypes[].wake 声明）。
	for _, t := range strings.Split(sch.NotifyOver(scheme.NotifyConfig{}).WakeTypes, ",") {
		if t = strings.TrimSpace(t); t != "" {
			triggers[t] = true
		}
	}
	return &wakeNotifier{
		cooldown: cooldown,
		inner:    inner,
		runs:     runs,
		wakes:    wakes,
		url:      strings.TrimRight(addr, "/") + "/wake/spawn",
		hc:       &http.Client{Timeout: 5 * time.Second},
		triggers: triggers,
		bus:      bus,
		sch:      sch,
	}
}

// shouldSpawn 出站闸（issue #166）：白名单 ∧ root 锚 ∧ 类型专属闸。
//   - LoopRequested：自循环点火，既有口径零变化（level 不设闸）。
//   - Escalate：root 上报=可拉起 agent；level 闸只挡 debug/info 噪声，
//     warn（signal_miss 回执）/error（注册表缺省）/fatal 均放行——空 level 按
//     注册表缺省 error 处理不误杀。scope 闸由 root 锚承担（仅 root-agent 出站）。
//
// 其余类型零出站（既有行为面）。
func (w *wakeNotifier) shouldSpawn(rec workflow.TriggerRecord, b workflow.ExecutorBinding) bool {
	if !w.wakeDeclared(rec.Type) || !strings.HasPrefix(b.Target, "root") {
		return false
	}
	if rec.Type == "Escalate" {
		switch strings.ToLower(strings.TrimSpace(rec.Level)) {
		case "debug", "info":
			return false
		}
	}
	return true
}

// wakeDeclared 类型拉起判定（#170 C4 声明驱动）：env 显式清单优先；否则查
// scheme.eventTypes[].wake。scheme 缺席或该类型未注册=回退既有白名单两型（零翻转）。
func (w *wakeNotifier) wakeDeclared(typ string) bool {
	if len(w.triggers) > 0 {
		return w.triggers[typ]
	}
	if w.sch != nil {
		if et, err := w.sch.LookupEventType(typ); err == nil {
			return et.Wake
		}
	}
	return typ == "LoopRequested" || typ == "Escalate"
}

// Wake 实现 workflow.WakeSink（非阻塞：投影同步落，桥异步发）。
func (w *wakeNotifier) Wake(rec workflow.TriggerRecord, b workflow.ExecutorBinding, origin string) {
	w.inner.Wake(rec, b, origin)
	if !w.shouldSpawn(rec, b) {
		return
	}
	// 节流闸：同一 target 在 cooldown 内只点一次火。
	if !w.allowWake(b.Target) {
		return
	}
	payload := map[string]any{
		"agent":    b.Target,
		"origin":   origin,
		"type":     rec.Type,
		"eventId":  rec.EventID,
		"dedupKey": rec.DedupKey,
		"level":    rec.Level,
	}
	go func() {
		body, err := json.Marshal(payload)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(body))
		if err != nil {
			log.Printf("cored: wake 桥请求构建失败: %v", err)
			w.signalChannelFailure(rec.Type, "请求构建失败: "+err.Error())
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := w.hc.Do(req)
		if err != nil {
			log.Printf("cored: wake 桥调用失败（type=%s event=%s）: %v", rec.Type, rec.EventID, err)
			w.signalChannelFailure(rec.Type, "宿主投递失败: "+err.Error())
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			log.Printf("cored: wake 桥拒绝（type=%s event=%s status=%d）", rec.Type, rec.EventID, resp.StatusCode)
			w.signalChannelFailure(rec.Type, fmt.Sprintf("宿主拒绝 status=%d", resp.StatusCode))
			return
		}
		// 会话锚回执（G-08）：宿主回执 {status, pid, sessionId}——sessionId 优先（dsh 会话 id
		// 真锚），缺席=pid:<n>（宿主进程句柄最小非空锚——真实会话 id 由宿主面升级后回填词形）。
		// 回填 run 与唤醒投影（export.go AttachSessionID——写穿透随 Store；未命中只注记不翻转）。
		var ack struct {
			Status    string `json:"status"`
			PID       int64  `json:"pid"`
			SessionID string `json:"sessionId"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&ack)
		sess := strings.TrimSpace(ack.SessionID)
		if sess == "" && ack.PID > 0 {
			sess = fmt.Sprintf("pid:%d", ack.PID)
		}
		if sess != "" {
			if !w.runs.AttachSessionID(rec.EventID, sess) {
				log.Printf("cored: wake 桥会话锚回填未命中 run（event=%s——事件未落 run 或已挤出，缺口可见）", rec.EventID)
			}
			if !w.wakes.AttachSessionID(rec.EventID, sess) {
				log.Printf("cored: wake 桥会话锚回填未命中唤醒投影（event=%s）", rec.EventID)
			}
		}
		// 投递回执投影（issue #49 accepted≠spawned）：宿主 ack.status 为权威词；缺席但已给
		// 会话锚（pid/sessionId）时按 spawned 兜底——证明宿主已受理拉起，不冒充真实会话 id。
		receipt := strings.TrimSpace(ack.Status)
		if receipt == "" && sess != "" {
			receipt = "spawned"
		}
		if receipt != "" && !w.wakes.AttachReceipt(rec.EventID, receipt) {
			log.Printf("cored: wake 桥投递回执回填未命中唤醒投影（event=%s）", rec.EventID)
		}
		log.Printf("cored: wake 桥已受理（type=%s event=%s agent=%s status=%s receipt=%s session=%s）", rec.Type, rec.EventID, b.Target, ack.Status, receipt, sess)
	}()
}

// signalChannelFailure 唤醒通道投递失败上屏（issue #49——通道级故障不静默挂死）：
// 合成 HeartbeatLost 进总线（attention 族 default-visible，scheme.dispatch→parent-agent+
// notification/*），类型注册闸门前置，dedup 键同源防失败风暴刷屏。bus/sch 缺席（纯投影/
// 测试零值）=只 stderr 注记不合成事件，零翻转既有行为。
func (w *wakeNotifier) signalChannelFailure(typ, reason string) {
	if w.bus == nil || w.sch == nil {
		return
	}
	et, err := w.sch.LookupEventType("HeartbeatLost")
	if err != nil {
		log.Printf("cored: wake 桥通道故障但 HeartbeatLost 未注册（上屏缺席——缺口可见）: %v", err)
		return
	}
	evt := eventbus.Event{
		Type: "HeartbeatLost", Source: "core",
		Involved: "ServiceInstance/systems/agent/wake-bridge",
		Level:    et.DefaultLevel,
		DedupKey: "wake-bridge:channel-failure:" + typ,
	}
	if err := w.bus.Publish(&evt); err != nil {
		log.Printf("cored: wake 桥通道故障上屏失败（不静默——继续 stderr）: %v", err)
		return
	}
	log.Printf("cored: wake 桥通道故障已上屏（HeartbeatLost——%s）", reason)
}

// allowWake 点火节流判定（默认 60s；CORE_SYSTEM_WAKE_COOLDOWN 可调，"0"=关闭）。
// 超频=丢弃并计数，每 20 次丢弃打一行 stderr（不静默吞掉，可观测）。
func (w *wakeNotifier) allowWake(target string) bool {
	cd := w.cooldown
	if cd <= 0 {
		return true
	}
	key := strings.TrimSpace(target)
	if key == "" {
		key = "default"
	}
	now := time.Now()
	w.throttleMu.Lock()
	defer w.throttleMu.Unlock()
	if w.lastWakeAt == nil {
		w.lastWakeAt = map[string]time.Time{}
	}
	if last, ok := w.lastWakeAt[key]; ok && now.Sub(last) < cd {
		w.droppedWake++
		if w.droppedWake%20 == 1 {
			fmt.Fprintf(os.Stderr, "cored: 点火节流 丢弃 target=%s 距上次=%s（cooldown=%s，累计丢弃=%d）\n",
				key, now.Sub(last).Round(time.Second), cd, w.droppedWake)
		}
		return false
	}
	w.lastWakeAt[key] = now
	return true
}
