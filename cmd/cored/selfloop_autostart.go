// selfloop_autostart.go —— 自循环会话启动自检（workservice issue #165：重启后自循环 session
// 不自动拉起）。
//
// 根因：LoopRequested 唯一点火源原是外部 watchdog（已按用户架构裁决移除），cored 自身没有
// 「启动后若无活会话则点火一次」的内部逻辑；wake 桥只是被动 listener，没有事件就不 spawn。
// 于是重启后只剩 workflow 事件驱动的 developer service session，自循环会话永久缺席。
//
// 本装配段在 cored 启动完成、订阅主干（AttachDispatch）已接线后做一次自检：无活 root-agent
// 自循环会话 ∧ 无 .loop-hold ⇒ 延迟发布一条 LoopRequested，走既有 bus→dispatch→wake 桥链路
// 拉起自循环（不新增 systemd）。
//
// 边界（零翻转 / 防风暴 / 会话区分）：
//   - 仅当 scheme runtime.selfLoop.autoStartOnBoot=true 且 wake 桥在场（CORE_SYSTEM_WAKE_ADDR）
//     才动作；缺省零翻转。
//   - dedup 键稳定（scheme 声明或固定常量），总线 LoopRequested 同源窗口同启动窗口只放行一次；
//     自检自身也只发一次，不造风暴。
//   - service session 与自循环 session 严格区分：活性账中 phase=service-spawn / taskName 非空 /
//     longTask 的锚（developer service session）一律不算「自循环已拉起」（issue #165 验收 3）。
//   - 跨重启陈旧心跳（LastBeat 早于本次进程启动时刻）不算活会话——重启即重新判活点火。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionliveness"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const (
	defaultSelfLoopHoldFile = "~/.loop-hold"
	defaultSelfLoopDelay    = 5 * time.Second
	defaultSelfLoopDedupKey = "selfloop:autostart"
	defaultSelfLoopInvolved = "Agent/global/root-agent"
	selfLoopServicePhase    = "service-spawn"
)

// selfLoopAutoStartConfig 自检配置（scheme 声明 + 缺省兜底）。
type selfLoopAutoStartConfig struct {
	holdFile string
	delay    time.Duration
	dedupKey string
	involved string
}

func selfLoopAutoStartConfigOf(cfg scheme.SelfLoopAdapterView) selfLoopAutoStartConfig {
	out := selfLoopAutoStartConfig{
		holdFile: defaultSelfLoopHoldFile,
		delay:    defaultSelfLoopDelay,
		dedupKey: defaultSelfLoopDedupKey,
		involved: defaultSelfLoopInvolved,
	}
	if strings.TrimSpace(cfg.HoldFile) != "" {
		out.holdFile = cfg.HoldFile
	}
	if cfg.Delay > 0 {
		out.delay = cfg.Delay
	}
	if strings.TrimSpace(cfg.DedupKey) != "" {
		out.dedupKey = cfg.DedupKey
	}
	if agent := strings.TrimSpace(cfg.Agent); agent != "" {
		out.involved = "Agent/global/" + agent
	}
	return out
}

// maybeAutoStartSelfLoop cored 启动自检点火（零翻转口径：scheme 未声明 autoStartOnBoot 或 wake
// 桥缺席直接 no-op）。非阻塞——自检与延迟发布在 goroutine 内进行，不阻塞就绪行。
func maybeAutoStartSelfLoop(sch *scheme.Scheme, bus *eventbus.Bus, liveness *sessionliveness.Watchdog,
	wakes *workflow.WakeLog, logf func(string, ...any)) {
	adapter, ok := sch.SelfLoopAdapter()
	if !ok || !adapter.AutoStartOnBoot {
		logf("自循环启动自检=off（scheme runtime.selfLoop.autoStartOnBoot 未声明/为 false）")
		return
	}
	wakeAddr := sch.SpawnAddr("wake") // 单通路直配（R-ENG-24——无 env 兜底，off 显式可见）
	if bus == nil || wakeAddr == "" {
		logf("自循环启动自检=off（wake 桥缺席 runtime.spawnBridges.wakeSpawn——点火无出站，零翻转）")
		return
	}
	cfg := selfLoopAutoStartConfigOf(adapter)
	boot := time.Now()
	go func() {
		defer func() { _ = recover() }()
		time.Sleep(cfg.delay) // 订阅面/恢复重放先落位（同自审批启动清账范式）
		hold := cfg.holdFile
		if strings.HasPrefix(hold, "~/") {
			if hd, err := os.UserHomeDir(); err == nil && hd != "" {
				hold = filepath.Join(hd, strings.TrimPrefix(hold, "~/"))
			}
		}
		if _, err := os.Stat(hold); err == nil {
			logf("自循环启动自检=skip（hold 文件在场 %s——人工挂起不点火）", hold)
			return
		}
		if active, why := selfLoopActive(liveness, wakes, boot, logf); active {
			logf("自循环启动自检=skip（%s——不重复点火）", why)
			return
		}
		level := "info"
		if et, err := sch.LookupEventType(workflow.LoopType); err == nil && strings.TrimSpace(et.DefaultLevel) != "" {
			level = et.DefaultLevel
		}
		evt := &eventbus.Event{
			Type: workflow.LoopType, Source: "core", Involved: cfg.involved,
			DedupKey: cfg.dedupKey, Level: level, At: time.Now(),
		}
		if err := bus.Publish(evt); err != nil {
			logf("自循环启动自检点火失败（LoopRequested 入总线失败——缺口可见）: %v", err)
			return
		}
		logf("自循环启动自检=点火（LoopRequested 已入总线 dedup=%s → dispatch/wake 桥拉起自循环）", cfg.dedupKey)
	}()
}

// selfLoopActive 本次进程启动窗口内是否已有活 root-agent 自循环会话。
// 两个权威源：①唤醒投影近条 LoopRequested 的瞬时回执（Receipt 不跨重启持久化——重启即空）；
// ②会话活性账中本次启动后心跳（LastBeat≥boot）的非 service 活会话。
// service session（phase=service-spawn / taskName 非空 / longTask）一律不算自循环——issue #165 验收 3。
func selfLoopActive(liveness *sessionliveness.Watchdog, wakes *workflow.WakeLog, boot time.Time,
	logf func(string, ...any)) (bool, string) {
	if wakes != nil {
		if wk, ok := wakes.LoopWake(); ok && strings.TrimSpace(wk.Receipt) != "" {
			return true, fmt.Sprintf("唤醒投影近条 LoopRequested 已受理回执 receipt=%s", wk.Receipt)
		}
	}
	if liveness == nil {
		return false, ""
	}
	views, err := liveness.Heartbeats(0)
	if err != nil {
		// 账读失败=保守点火（缺口可见——不静默吞错，也不把读失败误判为「已有活会话」）。
		logf("自循环启动自检活性账读失败（保守点火）: %v", err)
		return false, ""
	}
	for _, v := range views {
		if v.LastBeat.Before(boot) {
			continue // 跨重启陈旧行不算活
		}
		if v.TaskName != "" || v.LongTask || v.Phase == selfLoopServicePhase {
			continue // service session 不算自循环
		}
		switch v.State {
		case opslog.SessionStateLive, opslog.SessionStateLongTask, opslog.SessionStateHealed, opslog.SessionStateSuspectedStall:
			return true, "活性账有本次启动后的活 root-agent 会话 session=" + v.SessionID
		}
	}
	return false, ""
}
