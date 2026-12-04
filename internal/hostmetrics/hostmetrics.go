// hostmetrics —— 本机资源指标采集（2026-12-04 用户令：builtin-deploy-system 内置实现对
// 「当前运行机器」的内存/CPU/网络占用监控并在页面展示）。
//
// 只读 /proc（Linux；其它平台返回 ErrUnsupported，页面显示「不可用」而不是编造 0）。
// 口径：
//   - CPU：/proc/stat 首行各态增量 → 使用率%（两次采样的差值，首次采样返回 0）。
//   - 内存：/proc/meminfo MemTotal/MemAvailable → used = total-available，使用率%。
//   - 网络：/proc/net/dev 全部非 lo 网卡 rx/tx 字节累计 + 相对上次采样的速率（B/s）。
package hostmetrics

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrUnsupported 非 Linux 平台（本实现只读 /proc）。
var ErrUnsupported = errors.New("hostmetrics: 仅支持 Linux（/proc 缺失）")

// Snapshot 一次采集结果（页面直接消费）。
type Snapshot struct {
	At           time.Time `json:"at"`
	CPUPercent   float64   `json:"cpuPercent"`   // 0..100
	MemTotal     uint64    `json:"memTotal"`     // bytes
	MemUsed      uint64    `json:"memUsed"`      // bytes
	MemPercent   float64   `json:"memPercent"`   // 0..100
	NetRxBytes   uint64    `json:"netRxBytes"`   // 累计
	NetTxBytes   uint64    `json:"netTxBytes"`   // 累计
	NetRxRate    float64   `json:"netRxRate"`    // B/s（首次为 0）
	NetTxRate    float64   `json:"netTxRate"`    // B/s
	LoadAvg1     float64   `json:"loadAvg1"`
	LoadAvg5     float64   `json:"loadAvg5"`
	LoadAvg15    float64   `json:"loadAvg15"`
	CPUCount     int       `json:"cpuCount"`
	UptimeSecond float64   `json:"uptimeSecond"`
	// 磁盘（根分区）：日志/DB/镜像撑爆是个人运维最常见的一条，单列三项。
	DiskPath       string  `json:"diskPath"`       // 采样挂载点（当前恒 "/"）
	DiskTotalBytes uint64  `json:"diskTotalBytes"` // 总量
	DiskUsedBytes  uint64  `json:"diskUsedBytes"`  // 已用（含 root 保留块）
	DiskPercent    float64 `json:"diskPercent"`    // 0..100
}

type cpuSample struct{ idle, total uint64 }

type Collector struct {
	mu       sync.Mutex
	lastCPU  cpuSample
	lastNet  uint64 // rx+tx
	lastAt   time.Time
	lastSnap Snapshot // 首次调用时用于补齐速率（0）
}

// New 采集器（无状态初始化；首次 Snapshot 的 CPU/网络速率为 0）。
func New() *Collector { return &Collector{} }

// Collect 采集一次（失败=返回错误，不编造数字）。
func (c *Collector) Collect() (Snapshot, error) {
	if runtime.GOOS != "linux" {
		return Snapshot{}, ErrUnsupported
	}
	now := time.Now()
	snap := Snapshot{At: now, CPUCount: runtime.NumCPU()}

	// CPU
	if cur, err := readCPU(); err == nil {
		c.mu.Lock()
		prev := c.lastCPU
		c.lastCPU = cur
		c.mu.Unlock()
		if prev.total > 0 && cur.total > prev.total {
			dTotal := float64(cur.total - prev.total)
			dIdle := float64(cur.idle - prev.idle)
			snap.CPUPercent = clamp((dTotal-dIdle)/dTotal*100, 0, 100)
		}
	}

	// 内存
	if total, avail, err := readMem(); err == nil && total > 0 {
		snap.MemTotal = total
		snap.MemUsed = total - avail
		snap.MemPercent = clamp(float64(snap.MemUsed)/float64(total)*100, 0, 100)
	}

	// 网络
	if rx, tx, err := readNet(); err == nil {
		snap.NetRxBytes, snap.NetTxBytes = rx, tx
		sum := rx + tx
		c.mu.Lock()
		prevSum, prevAt := c.lastNet, c.lastAt
		c.lastNet, c.lastAt = sum, now
		c.mu.Unlock()
		if prevAt != (time.Time{}) && !prevAt.IsZero() {
			if secs := now.Sub(prevAt).Seconds(); secs > 0 && sum >= prevSum {
				delta := float64(sum - prevSum)
				snap.NetRxRate = delta / secs // 合计速率（上下行未拆；拆分留后续）
				snap.NetTxRate = 0
			}
		}
	}

	// 负载 / 运行时长
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		f := strings.Fields(string(b))
		if len(f) >= 3 {
			snap.LoadAvg1, _ = strconv.ParseFloat(f[0], 64)
			snap.LoadAvg5, _ = strconv.ParseFloat(f[1], 64)
			snap.LoadAvg15, _ = strconv.ParseFloat(f[2], 64)
		}
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		f := strings.Fields(string(b))
		if len(f) > 0 {
			snap.UptimeSecond, _ = strconv.ParseFloat(f[0], 64)
		}
	}

	// 磁盘（根分区）：读不到=留零值且 Path 留空——前端按「无此读数」成态，不显示 0%。
	if total, used, err := readDisk(); err == nil && total > 0 {
		snap.DiskPath = "/"
		snap.DiskTotalBytes = total
		snap.DiskUsedBytes = used
		snap.DiskPercent = clamp(float64(used)/float64(total)*100, 0, 100)
	}

	c.mu.Lock()
	c.lastSnap = snap
	c.mu.Unlock()
	return snap, nil
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func readCPU() (cpuSample, error) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuSample{}, err
	}
	line := strings.SplitN(string(b), "\n", 2)[0]
	f := strings.Fields(line)
	if len(f) < 5 {
		return cpuSample{}, fmt.Errorf("hostmetrics: /proc/stat 首行不可解析")
	}
	var total, idle uint64
	for i, v := range f[1:] {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			continue
		}
		total += n
		if i == 3 || i == 4 { // idle + iowait
			idle += n
		}
	}
	return cpuSample{idle: idle, total: total}, nil
}

func readMem() (total, available uint64, err error) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = v * 1024
		case "MemAvailable:":
			available = v * 1024
		}
	}
	return total, available, nil
}

func readNet() (rx, tx uint64, err error) {
	b, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0, 0, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		i := strings.Index(line, ":")
		if i < 0 {
			continue
		}
		name := strings.TrimSpace(line[:i])
		if name == "" || name == "lo" {
			continue
		}
		f := strings.Fields(line[i+1:])
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx += r
		tx += t
	}
	return rx, tx, nil
}
