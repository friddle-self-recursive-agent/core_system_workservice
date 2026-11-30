// selfloop_adapter_test.go —— issue #165：Scheme runtime.selfLoop 启动自检声明投影
// （词形 {autoStartOnBoot, holdFile, delay, dedupKey, agent}）——缺席/损坏=ok=false 零翻转。
package scheme

import (
	"testing"
	"time"
)

func TestSelfLoopAdapter(t *testing.T) {
	s := &Scheme{Spec: SpecBody{Runtime: map[string]any{
		"selfLoop": map[string]any{
			"autoStartOnBoot": true, "holdFile": "/tmp/hold", "delay": "2s",
			"dedupKey": "boot:loop", "agent": "root-agent",
		},
	}}}
	v, ok := s.SelfLoopAdapter()
	if !ok || !v.AutoStartOnBoot || v.HoldFile != "/tmp/hold" || v.Delay != 2*time.Second ||
		v.DedupKey != "boot:loop" || v.Agent != "root-agent" {
		t.Fatalf("selfLoop adapter 投影不符: %+v/%v", v, ok)
	}
	// 缺席=ok=false（零翻转）。
	if _, ok := (&Scheme{}).SelfLoopAdapter(); ok {
		t.Fatal("未声明 selfLoop 不应投影")
	}
	// autoStartOnBoot=false 不冒充点亮；delay 非法退化零值。
	s2 := &Scheme{Spec: SpecBody{Runtime: map[string]any{
		"selfLoop": map[string]any{"autoStartOnBoot": false, "delay": "not-a-duration"},
	}}}
	if v2, ok := s2.SelfLoopAdapter(); !ok || v2.AutoStartOnBoot || v2.Delay != 0 {
		t.Fatalf("autoStartOnBoot=false/非法 delay 不应点亮: %+v/%v", v2, ok)
	}
	// delay 秒数词形（YAML 数值）。
	s3 := &Scheme{Spec: SpecBody{Runtime: map[string]any{
		"selfLoop": map[string]any{"autoStartOnBoot": true, "delay": 3},
	}}}
	if v3, ok := s3.SelfLoopAdapter(); !ok || v3.Delay != 3*time.Second {
		t.Fatalf("delay 秒数词形不符: %+v/%v", v3, ok)
	}
}
