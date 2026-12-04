package hostmetrics

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
)

// 面归属回归（R-ENG-12）：模块自持只读面——Linux 出快照，非 Linux 出 501 显式不可用，
// 两条路都不允许编造 0 值冒充「机器很闲」。
func TestFaceServesSnapshotOrExplicitUnsupported(t *testing.T) {
	rec := httptest.NewRecorder()
	NewFace().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/host-metrics", nil))
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type=%q", ct)
	}
	if runtime.GOOS != "linux" {
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("非 Linux 应 501，实际 %d", rec.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("错误体不可解析: %v", err)
		}
		if s, _ := body["error"].(string); s == "" {
			t.Fatal("501 必须带显式原因，不静默")
		}
		return
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("Linux 应 200，实际 %d body=%s", rec.Code, rec.Body.String())
	}
	var snap Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("快照不可解析: %v", err)
	}
	if snap.MemTotal == 0 || snap.CPUCount == 0 {
		t.Fatalf("内存总量/核数为 0=编造: %+v", snap)
	}
	// 同一面第二次采样：速率必须来自「上次采样」而非重新起算（否则永远 0）。
	rec2 := httptest.NewRecorder()
	face := NewFace()
	face.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/v1/host-metrics", nil))
	rec3 := httptest.NewRecorder()
	face.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/v1/host-metrics", nil))
	var second Snapshot
	if err := json.Unmarshal(rec3.Body.Bytes(), &second); err != nil {
		t.Fatalf("第二次快照不可解析: %v", err)
	}
	if second.CPUPercent < 0 || second.CPUPercent > 100 {
		t.Fatalf("CPU 百分比越界: %v", second.CPUPercent)
	}
}

// 磁盘读数（个人运维最常被撑爆的一项）：Linux 必须有挂载点与非零总量，
// 且 used<=total、0<=percent<=100；读不到=Path 留空（前端显式「无此读数」，不显示 0%）。
func TestFaceIncludesDiskReading(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("非 Linux 无 statfs 面")
	}
	rec := httptest.NewRecorder()
	NewFace().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/host-metrics", nil))
	var snap Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("快照不可解析: %v", err)
	}
	if snap.DiskPath != "/" || snap.DiskTotalBytes == 0 {
		t.Fatalf("根分区读数缺席: %+v", snap)
	}
	if snap.DiskUsedBytes > snap.DiskTotalBytes {
		t.Fatalf("used>total: %+v", snap)
	}
	if snap.DiskPercent <= 0 || snap.DiskPercent > 100 {
		t.Fatalf("磁盘百分比越界: %v", snap.DiskPercent)
	}
}
