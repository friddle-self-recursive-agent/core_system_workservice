// devopsprobe.go —— cored 自观测探针（#141 devops 六指标数据面生产者）：本机进程活性/
// 运行时长/资源占用（/proc 自读）+ 事件归档 level>=warn 计数，样本进既有 metricsStore
// （零新机制）。数据面零信号面依赖——异常计数由装配层注入窄查询函数，本包不 import
// 总线/注册表/审计面；缺样本诚实空态（/proc 读不到或查询失败=本拍不落该样本，不补零）。
package metricsinfo

import (
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// devops 六指标名（与 web/src/screens/devops-sre-status.js SRE_METRICS 六 id 逐字对齐）。
const (
	MetricServiceUp       = "service-up"
	MetricServiceStatus   = "service-status"
	MetricServiceRuntime  = "service-runtime"
	MetricServiceAbnormal = "service-abnormal"
	MetricServiceCPU      = "service-cpu"
	MetricServiceMemory   = "service-memory"
)

// DevopsMetricIDs 六指标清单（声明面逐字对齐的机械投影；排序输出确定性）。
var DevopsMetricIDs = []string{
	MetricServiceUp, MetricServiceStatus, MetricServiceRuntime,
	MetricServiceAbnormal, MetricServiceCPU, MetricServiceMemory,
}

// AbnormalCountFunc 异常事件窗口计数（装配层注入——event_log 归档的同源窄查询；
// since 零值=进程起至今全量）。查询失败=调用方本拍零样本不冒充。
type AbnormalCountFunc func(since time.Time) (int, error)

// DevopsProbe 自观测探针（装配层持有；零值不可用，经 NewDevopsProbe 构建）。
type DevopsProbe struct {
	store    *Store
	window   time.Duration
	started  time.Time
	abnormal AbnormalCountFunc
}

// NewDevopsProbe 构建探针。store 缺席或 window<=0 → 关断（Enabled=false，Run 即返）。
// started=进程启动时刻（运行时长/CPU 均摊的墙上基准）；abnormal=nil=异常样本缺席（诚实空态）。
func NewDevopsProbe(store *Store, window time.Duration, started time.Time, abnormal AbnormalCountFunc) *DevopsProbe {
	return &DevopsProbe{store: store, window: window, started: started, abnormal: abnormal}
}

// Enabled 探针是否开启：库已挂 ∧ 窗口>0（缺省窗口=30s，关断需显式 <=0）。
func (p *DevopsProbe) Enabled() bool {
	return p != nil && p.store != nil && p.window > 0
}

// Window 采样窗口（装配锚报告用；未开启返回零值）。
func (p *DevopsProbe) Window() time.Duration {
	if p == nil {
		return 0
	}
	return p.window
}

// WindowLabel 窗口标签（样本 Window 字段——生产者声明，查询投影可同口径过滤）。
func (p *DevopsProbe) WindowLabel() string {
	if p == nil {
		return ""
	}
	return p.window.String()
}

// Run 采样主循环：首拍即产（页面打开即有真实样本，不等一个窗口），此后每窗口一拍；
// ctx 取消退场。关断面零样本（机械判别器同 Sampler 口径）。
func (p *DevopsProbe) Run(ctx context.Context) {
	if !p.Enabled() {
		return
	}
	now := time.Now()
	p.tick(now, time.Time{}) // 首拍全量对账（进程起至今）
	tk := time.NewTicker(p.window)
	defer tk.Stop()
	var since time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-tk.C:
			p.tick(t, since) // 增量窗口（查询失败不中断——下一拍重试）
			since = t
		}
	}
}

// tick 一拍产六指标样本（各指标独立成态，缺源不落不补零）：
//   - up/status：本拍跑通即进程存活（本机=进程活性；k8s phase 词形仅部署侧变体）
//   - runtime：真实 uptime 秒数（now - started）
//   - cpu/memory：/proc 自读（平均占用%/RSS MiB）；读不到=不落样本
//   - abnormal：事件归档 level>=warn 窗口计数，每条事件一条 value=1 样本
//     （agg=count 即事件条数——与 GET /v1/events 事件行同源不两套账）；
//     环形界 ringCap 内保留最新，超出不无限扇出。
func (p *DevopsProbe) tick(now, since time.Time) {
	if !p.Enabled() {
		return
	}
	label := p.WindowLabel()
	p.store.Record(Sample{Metric: MetricServiceUp, Value: 1, Window: label})
	p.store.Record(Sample{Metric: MetricServiceStatus, Value: 1, Window: label})
	p.store.Record(Sample{Metric: MetricServiceRuntime, Value: now.Sub(p.started).Seconds(), Window: label})
	if cpu, ok := procCPUAverage(p.started); ok {
		p.store.Record(Sample{Metric: MetricServiceCPU, Value: cpu, Window: label})
	}
	if mem, ok := procRSSMiB(); ok {
		p.store.Record(Sample{Metric: MetricServiceMemory, Value: mem, Window: label})
	}
	if p.abnormal == nil {
		return
	}
	n, err := p.abnormal(since)
	if err != nil || n <= 0 {
		return // 查询失败/零事件=本拍零异常样本（诚实空态不冒充）
	}
	if n > ringCap {
		n = ringCap // 进程内环形界——不无限扇出
	}
	for i := 0; i < n; i++ {
		p.store.Record(Sample{Metric: MetricServiceAbnormal, Value: 1, Window: label})
	}
}

// procSelfStatFields /proc/self/stat 字段区：comm 可能含空格/括号，从最后一个 ')' 后切。
// 返回 []string 从 state（字段 3）起；utime=下标 11（字段 14），stime=下标 12（字段 15）。
func procSelfStatFields() ([]string, bool) {
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return nil, false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 || i+1 >= len(s) {
		return nil, false
	}
	fields := strings.Fields(s[i+1:])
	if len(fields) < 13 {
		return nil, false
	}
	return fields, true
}

// procCPUAverage 进程自启动以来平均 CPU 占用（%）：utime+stime（clock ticks，
// Linux USER_HZ=100）/ 墙上秒数 × 100（化简为 ticks/秒）。真实 /proc 自读；
// 读不到/解析失败/时基非法 = ok=false 不落样本（诚实空态）。
func procCPUAverage(started time.Time) (float64, bool) {
	fields, ok := procSelfStatFields()
	if !ok {
		return 0, false
	}
	utime, e1 := strconv.ParseFloat(fields[11], 64)
	stime, e2 := strconv.ParseFloat(fields[12], 64)
	if e1 != nil || e2 != nil {
		return 0, false
	}
	up := time.Since(started).Seconds()
	/* 启动瞬间 up≈0 → 除以极小值把 20~30 ticks 放大成百万级（2026-12-04 实测：
	 * service-cpu 的 max=2524136、avg=420830，页面照抄成「CPU 占用 420830 均值」）。
	 * 不足 1 秒不落样本；单进程 CPU 上限=核数×100（8 核封顶 800%），越界即判采样异常。 */
	if up < 1 {
		return 0, false
	}
	cpu := (utime + stime) / up
	if cpu < 0 || cpu > float64(runtime.NumCPU()*100) {
		return 0, false
	}
	return cpu, true
}

// procRSSMiB 进程当前常驻集（MiB）：/proc/self/status VmRSS（kB）/1024。
// 读不到/解析失败=ok=false 不落样本（诚实空态）。
func procRSSMiB() (float64, bool) {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(line, "VmRSS:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, false
		}
		kb, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return 0, false
		}
		return kb / 1024, true
	}
	return 0, false
}
