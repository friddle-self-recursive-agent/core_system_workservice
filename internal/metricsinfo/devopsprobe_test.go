// devopsprobe_test.go —— cored 自观测探针单测（#141）：六指标首拍即产/真实 uptime/
// /proc 资源自读/异常与事件行同源（一条事件一条样本，agg=count 即条数）/查询失败不冒充
// 零样本/关断面零样本。
package metricsinfo

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestDevopsProbeFirstTick 首拍即产六指标（页面打开即有真实样本，不等一个窗口）；
// runtime=真实 uptime，up/status=进程活性 1，异常计数=事件条数（agg=count 语义）。
func TestDevopsProbeFirstTick(t *testing.T) {
	st := NewStore()
	started := time.Now().Add(-5 * time.Minute)
	p := NewDevopsProbe(st, 30*time.Second, started, func(since time.Time) (int, error) {
		if !since.IsZero() {
			t.Fatalf("首拍 since 应零值（全量对账），实际 %v", since)
		}
		return 3, nil
	})
	if !p.Enabled() || p.Window() != 30*time.Second || p.WindowLabel() != "30s" {
		t.Fatalf("探针开启面错误: enabled=%v window=%s label=%s", p.Enabled(), p.Window(), p.WindowLabel())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	cancel()
	<-done // 首拍同步完成，goroutine 随即退场

	for _, id := range []string{MetricServiceUp, MetricServiceStatus, MetricServiceRuntime, MetricServiceAbnormal} {
		if got := st.Count(id); got == 0 {
			t.Fatalf("首拍指标 %s 无样本（页面会空态）", id)
		}
	}
	up, ok := st.Query(Query{Metric: MetricServiceUp, Agg: AggLast})
	if !ok || up != 1 {
		t.Fatalf("service-up=(%v,%v) 期望 1（进程活性）", up, ok)
	}
	status, ok := st.Query(Query{Metric: MetricServiceStatus, Agg: AggLast})
	if !ok || status != 1 {
		t.Fatalf("service-status=(%v,%v) 期望 1（本机=进程活性）", status, ok)
	}
	runtime, ok := st.Query(Query{Metric: MetricServiceRuntime, Agg: AggLast})
	if !ok || runtime < 290 || runtime > 310 {
		t.Fatalf("service-runtime=%v 期望约 300s 真实 uptime", runtime)
	}
	abn, ok := st.Query(Query{Metric: MetricServiceAbnormal, Agg: AggCount})
	if !ok || abn != 3 {
		t.Fatalf("service-abnormal count=(%v,%v) 期望 3（三条事件→三条样本）", abn, ok)
	}
	// /proc 自读可用时两指标必有样本；不可用=诚实空态（不强制）。
	if _, ok := procRSSMiB(); ok {
		if got := st.Count(MetricServiceMemory); got == 0 {
			t.Fatal("VmRSS 可读但 service-memory 无样本")
		}
	}
	if _, ok := procCPUAverage(started); ok {
		if got := st.Count(MetricServiceCPU); got == 0 {
			t.Fatal("stat 可读但 service-cpu 无样本")
		}
	}
}

// TestDevopsProbeIncrementalAndFailure 增量窗口只投本窗口事件；查询失败=本拍零异常样本
// （不补零不冒充），其余指标照常产（各指标独立成态）。
func TestDevopsProbeIncrementalAndFailure(t *testing.T) {
	st := NewStore()
	p := NewDevopsProbe(st, time.Second, time.Now().Add(-time.Minute), nil)
	var since time.Time
	p.tick(time.Now(), since) // 无注入函数=异常缺席
	if got := st.Count(MetricServiceAbnormal); got != 0 {
		t.Fatalf("无注入函数落了异常样本=%d", got)
	}

	fail := true
	p.abnormal = func(time.Time) (int, error) {
		if fail {
			return 0, errors.New("归档查询失败")
		}
		return 2, nil
	}
	since = time.Now()
	p.tick(since.Add(time.Second), since)
	if got := st.Count(MetricServiceAbnormal); got != 0 {
		t.Fatalf("查询失败落了异常样本=%d（应零样本不冒充）", got)
	}
	fail = false
	p.tick(since.Add(2*time.Second), since)
	abn, ok := st.Query(Query{Metric: MetricServiceAbnormal, Agg: AggCount})
	if !ok || abn != 2 {
		t.Fatalf("增量异常 count=(%v,%v) 期望 2（本窗口两条事件）", abn, ok)
	}
}

// TestDevopsProbeDisabled 关断面（库缺席/窗口<=0/零值探针）零样本，机械判别器口径同 Sampler。
func TestDevopsProbeDisabled(t *testing.T) {
	if NewDevopsProbe(NewStore(), 0, time.Now(), nil).Enabled() {
		t.Fatal("窗口 0 应关断")
	}
	if NewDevopsProbe(nil, time.Second, time.Now(), nil).Enabled() {
		t.Fatal("库缺席应关断")
	}
	var zero *DevopsProbe
	if zero.Enabled() || zero.Window() != 0 || zero.WindowLabel() != "" {
		t.Fatal("零值探针应关断")
	}
	zero.Run(context.Background()) // 关断面 Run 即返（不 panic 不产样本）
}

// TestDevopsMetricIDs 六指标 id 与 SRE 声明面逐字对齐（web/devops-sre-status.js SRE_METRICS）。
func TestDevopsMetricIDs(t *testing.T) {
	want := []string{
		"service-up", "service-status", "service-runtime",
		"service-abnormal", "service-cpu", "service-memory",
	}
	if len(DevopsMetricIDs) != len(want) {
		t.Fatalf("六指标数=%d 期望 %d", len(DevopsMetricIDs), len(want))
	}
	for i := range want {
		if DevopsMetricIDs[i] != want[i] {
			t.Fatalf("指标 %d=%q 期望 %q", i, DevopsMetricIDs[i], want[i])
		}
	}
}
