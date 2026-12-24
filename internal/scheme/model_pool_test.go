package scheme

import (
	"testing"
	"time"
)

// 未声明、不可解析或非正数一律关断：既有部署面只随真实调用更新观察。
func TestModelPoolHealthCheckInterval(t *testing.T) {
	for _, tc := range []struct {
		name string
		rt   map[string]any
		want time.Duration
	}{
		{"未声明", nil, 0},
		{"段缺席", map[string]any{"llm": map[string]any{}}, 0},
		{"已声明", map[string]any{"modelPool": map[string]any{"healthCheckInterval": "10m"}}, 10 * time.Minute},
		{"零值关断", map[string]any{"modelPool": map[string]any{"healthCheckInterval": "0m"}}, 0},
		{"形态非法", map[string]any{"modelPool": map[string]any{"healthCheckInterval": "soon"}}, 0},
		{"负数关断", map[string]any{"modelPool": map[string]any{"healthCheckInterval": "-5m"}}, 0},
		{"非字符串关断", map[string]any{"modelPool": map[string]any{"healthCheckInterval": 600}}, 0},
		{"段形态不符", map[string]any{"modelPool": "10m"}, 0},
	} {
		sch := &Scheme{Spec: SpecBody{Runtime: tc.rt}}
		if got := sch.ModelPoolHealthCheckInterval(); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	var absent *Scheme
	if absent.ModelPoolHealthCheckInterval() != 0 {
		t.Error("nil Scheme 必须关断")
	}
}
