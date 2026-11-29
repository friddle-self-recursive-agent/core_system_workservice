// w7scan_options_test.go —— issue #103 旋钮单测：缺省零翻转 / 非法值拒绝 / 配置生效 / 并发闸有界。
// 全局配置在用例间由 w7scanRestoreConfig 快照-还原，用例不并行，go test 零残留副作用。
package workflow

import (
	"strings"
	"testing"
	"time"
)

func w7scanRestoreConfig(t *testing.T) {
	t.Helper()
	prev := CurrentIssueScan()
	t.Cleanup(func() { _ = ConfigureIssueScan(prev) })
}

// 缺省兼容：50 / 0，URL 仍 per_page=50，闸为无界直通（既有行为零翻转）。
func TestW7ScanDefaultsZeroFlip(t *testing.T) {
	w7scanRestoreConfig(t)
	if err := ConfigureIssueScan(DefaultIssueScanOptions()); err != nil {
		t.Fatal(err)
	}
	o := CurrentIssueScan()
	if o.PerPage != DefaultIssueScanPerPage || o.FanoutMaxConcurrent != DefaultFanoutMaxConcurrent {
		t.Fatalf("缺省配置漂移: %+v（期望 %d/%d）", o, DefaultIssueScanPerPage, DefaultFanoutMaxConcurrent)
	}
	u := IssueListURL("friddle-self-recursive-agent/core_system_workservice")
	if !strings.Contains(u, "state=open") || !strings.Contains(u, "per_page=50") {
		t.Fatalf("缺省 URL 未保留既有形状: %s", u)
	}
	g := NewFanoutGate(o.FanoutMaxConcurrent)
	if g.Limit() != 0 {
		t.Fatalf("缺省闸应有界上限 0（无界），实得 %d", g.Limit())
	}
	for i := 0; i < 64; i++ { // 无界闸连续占位不阻塞
		g.Acquire()
	}
	if g.TryAcquire() != true || g.InFlight() != 0 {
		t.Fatalf("无界闸语义翻转: try=%v inflight=%d", g.TryAcquire(), g.InFlight())
	}
	if IssueListURL("  ") != "" {
		t.Fatal("空 repo 应返回空 URL（对齐 ghListIssues 早退）")
	}
}

// 配置生效：解析 → 装配 → 当前配置 / URL / 闸上限全部跟随生效值。
func TestW7ScanParseAndApply(t *testing.T) {
	w7scanRestoreConfig(t)
	o, err := ParseIssueScanOptions(100, 6)
	if err != nil {
		t.Fatalf("合法配置被拒: %v", err)
	}
	if err := ConfigureIssueScan(o); err != nil {
		t.Fatal(err)
	}
	got := CurrentIssueScan()
	if got.PerPage != 100 || got.FanoutMaxConcurrent != 6 {
		t.Fatalf("生效配置漂移: %+v", got)
	}
	if u := IssueListURL("org/repo"); !strings.Contains(u, "per_page=100") {
		t.Fatalf("URL 未消费生效 PerPage: %s", u)
	}
	if g := NewFanoutGate(CurrentIssueScan().FanoutMaxConcurrent); g.Limit() != 6 {
		t.Fatalf("闸未消费生效 FanoutMaxConcurrent: limit=%d", g.Limit())
	}
}

// 非法值拒绝：per_page 0 / 负数 / >100，fanout 负数 / >64 全部拒绝；失败不污染旧配置。
func TestW7ScanRejectsInvalid(t *testing.T) {
	w7scanRestoreConfig(t)
	if err := ConfigureIssueScan(IssueScanOptions{PerPage: 80, FanoutMaxConcurrent: 3}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		pp   int
		fan  int
	}{
		{"per-page-zero", 0, 0},
		{"per-page-negative", -1, 2},
		{"per-page-over-cap", IssueScanPerPageMax + 1, 2},
		{"fanout-negative", 50, -1},
		{"fanout-over-cap", 50, FanoutMaxConcurrentMax + 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseIssueScanOptions(c.pp, c.fan); err == nil {
				t.Fatalf("Parse 未拒绝非法值 pp=%d fan=%d", c.pp, c.fan)
			}
			o := IssueScanOptions{PerPage: c.pp, FanoutMaxConcurrent: c.fan}
			if err := o.Validate(); err == nil {
				t.Fatalf("Validate 未拒绝非法值 %+v", o)
			}
			if err := ConfigureIssueScan(o); err == nil {
				t.Fatalf("Configure 未拒绝非法值 %+v", o)
			}
			if got := CurrentIssueScan(); got.PerPage != 80 || got.FanoutMaxConcurrent != 3 {
				t.Fatalf("非法配置污染了旧配置: %+v", got)
			}
		})
	}
}

// 并发闸有界：limit=2 时第三笔 Acquire 排队，Release 一笔后立刻补位；多余 Release 无副作用。
func TestW7ScanFanoutGateBounded(t *testing.T) {
	g := NewFanoutGate(2)
	if g.Limit() != 2 {
		t.Fatalf("闸上限漂移: %d", g.Limit())
	}
	g.Acquire()
	g.Acquire()
	if g.InFlight() != 2 || g.TryAcquire() {
		t.Fatalf("前两笔应占满且第三笔不可立即入: inflight=%d", g.InFlight())
	}
	done := make(chan struct{})
	go func() {
		g.Acquire()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("第三笔 Acquire 不应在满闸时立即返回")
	case <-time.After(50 * time.Millisecond):
	}
	g.Release()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Release 后排队 Acquire 未被放行")
	}
	g.Release()
	g.Release() // 多余归还幂等
	if g.InFlight() != 0 {
		t.Fatalf("多余 Release 破坏计数: inflight=%d", g.InFlight())
	}
	g.Acquire() // 仍可再次占位（sem 未被负计数破坏）
	if g.InFlight() != 1 {
		t.Fatalf("闸状态损坏: inflight=%d", g.InFlight())
	}
	g.Release()
}
