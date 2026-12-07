// serviceprobe337.go —— service 挂起会话 pid 探活先行探针（issue #337）。
//
// #337 实证（2026-12-07 单日 4 例 run 28293/28367/28368/28546）：service 会话拉起后无
// ServiceSessionCompleted 完成回执，#79/#299 挂起超时闸（serviceSuspendTimeout，缺省 20m）
// 收割，每例固定烧满整个挂起阈值 + 一次重试——自动重试兜底正确，但死会话与活会话同形等满，
// fix 链吞吐的直接拖累（#332 提速的收益被偶发挂死吃掉）。
//
// 回执链根因面（#337 待查方向 1）：宿主会话进程真死（崩溃/OOM/被杀）时回执**永不**到达
// ——等满阈值纯属浪费。本探针=挂起闸的先行判据：service 挂起 run 的在途拉起投影带
// pid:<n> 降级锚时，对 pid 发 signal 0 探活——
//
//	pid 已死 → 返回死因由（含锚/pid/投影龄），挂起闸当拍提前收口（不再等满阈值）；
//	pid 在场（或锚非 pid 词形/进程表不可读）→ 返回 not-dead，闸走既有阈值路径零翻转。
//
// 保守边界（诚实缺席不编造，不误杀在途会话）：
//   - 只判死不判活：探活失败仅三种可解释死词形（进程不存在/操作不允许/权限不可达之外的
//     一律按 not-dead 报告因由）——真实死亡才提前收口，活性疑义交回既有超时闸；
//   - 锚缺席（宿主未回 pid 且未回 sessionId）=not-dead（无探活对象——缺口由 #148 日志路径
//     与 #331 transcript 落稿面兜底，不冒充判定）；
//   - 真实会话锚（session-*）=not-dead（锚不是 pid，本探针不猜——会话域活性归
//     sessionliveness watchdog，#331 侧车 transcript 兜底）；
//   - pid 复用（死会话 pid 被新进程占用）=探活误活——本探针不裁决该歧义（not-dead 走
//     既有闸，不冒充精确），留 TODO 见 issue #337 验收 3。
package workflow

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ProbeOutcome pid 探活一次的结论（机读词形——挂起闸与证据落账共用同一份事实）。
type ProbeOutcome struct {
	// Dead=true=进程已死（Signal 返回 ESRC——进程不存在，#337 提前收口判据）。
	Dead bool
	// Anchor 探活的会话锚原文（pid:<n> 降级锚；空=投影未回填锚）。
	Anchor string
	// PID 解析出的 pid（锚非 pid 词形=0）。
	PID int
	// Reason 人话因由（死=死词形；不判=因由——Evidence 落账与日志同源）。
	Reason string
}

// probePidAnchor 对一条会话锚做 pid 探活先行判定（#337）。判定面：
//
//	pid:<n> 词形 → syscall.Kill(pid, 0) 探活；ESRCH（进程不存在）=Dead（确定死亡——提前
//	收口）；其余错误（EPERM 等权限面）=不判死（进程大概率在，权限不可达≠死亡——不冒充）；
//	非 pid 词形/空锚=不判死（无探活对象——诚实缺席）。
//
// 实现注记：直用 syscall.Kill 不经 os.Process.Signal——Go 1.23+ pidfd 句柄对「本进程曾
// Start/Wait 过的 pid」会短路返回 ErrProcessDone（句柄态判断，非内核查询），与探活语义
// 不符；裸 kill(2) 恒内核查询，pid 复用窗口外判定准确。
func probePidAnchor(anchor string) ProbeOutcome {
	a := strings.TrimSpace(anchor)
	if a == "" {
		return ProbeOutcome{Anchor: a, Reason: "锚缺席（宿主未回 pid/sessionId——无探活对象，走既有挂起闸）"}
	}
	if !strings.HasPrefix(a, "pid:") {
		return ProbeOutcome{Anchor: a, Reason: "锚非 pid 词形（" + a + "——真实会话锚活性归 sessionliveness，本探针不猜）"}
	}
	pid, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(a, "pid:")))
	if err != nil || pid <= 0 {
		return ProbeOutcome{Anchor: a, Reason: "pid 锚词形残缺（" + a + "——解析失败不冒充判定）"}
	}
	if err := syscall.Kill(pid, syscall.Signal(0)); err != nil {
		if err == syscall.ESRCH {
			return ProbeOutcome{Dead: true, Anchor: a, PID: pid,
				Reason: fmt.Sprintf("pid=%d 已死（kill 0=进程不存在——宿主会话进程真死，回执将永不到达）", pid)}
		}
		return ProbeOutcome{Anchor: a, PID: pid,
			Reason: fmt.Sprintf("pid=%d 探活不可达（%v——权限面/容器面，不判死走既有闸）", pid, err)}
	}
	return ProbeOutcome{Anchor: a, PID: pid, Reason: fmt.Sprintf("pid=%d 在场（kill 0 可达——会话进程活着，续等回执）", pid)}
}

// isProcessGone signal 0 错误是否=进程不存在（ESRCH——唯一确定死词形；EPERM 等不判死）。
// （直用 syscall.Kill 后 ESRCH 原样返回——保留词形供测试与后续实现比对。）
func isProcessGone(err error) bool {
	return err == syscall.ESRCH
}

// probeAnchorOf 在途拉起投影的会话锚读面（spawned 在途才探——stale/completed/failed/
// spawn-error 已是收口态，重试链有自己的锚）。
func probeAnchorOf(recs []ServiceSpawnRecord, run int64, node string) string {
	for i := len(recs) - 1; i >= 0; i-- {
		r := recs[i]
		if r.Run == run && r.Node == node && r.Status == SpawnSpawned {
			return r.Session
		}
	}
	return ""
}

// serviceProbeInterval 生效探针先行间隔（#337 验收 2：死会话重试从阈值等满压到 <10m）。
// opts.ServiceProbeInterval 显式正值优先；零/负值=scheme runGovernance.service.probeInterval
// 热读；两处皆缺席=缺省 5m。0 探针先行间隔即「挂起超 probeInterval 即探活」——死会话最早
// 在 probeInterval 即被收口重试（<10m 达标），活会话不受影响（not-dead 走既有阈值路径）。
func (r *RunLog) serviceProbeInterval() time.Duration {
	if r.opts.ServiceProbeInterval > 0 {
		return r.opts.ServiceProbeInterval
	}
	if d := r.governance().ServiceProbeInterval; d > 0 {
		return d
	}
	return serviceProbeDefaultInterval
}

// serviceProbeElapsedLastAnchor 挂起起跑锚龄（service-spawn/service-retry/retry-develop 末条
// At 距 now；无锚/不可解析=zero+false——不冒充计时）。与 serviceSuspendedTooLong 同源锚集。
func serviceProbeElapsedLastAnchor(hist []HistoryRow, now time.Time) (time.Duration, bool) {
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].On == EdgeServiceSpawn || hist[i].On == EdgeServiceRetry || hist[i].On == EdgeRetryDevelop {
			at, err := time.Parse(time.RFC3339Nano, hist[i].At)
			if err != nil {
				return 0, false
			}
			return now.Sub(at), true
		}
	}
	return 0, false
}
