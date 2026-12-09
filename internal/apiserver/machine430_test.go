// machine430_test.go —— #430 machine-offline 留痕读面：rt_run_records SpecJSON 侧车
// machineOffline 键在 run trace / run 卡投影可见（失败域词形 machine-offline + machine 标）。
package apiserver

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestProjectRunSpecSidecar_MachineOffline(t *testing.T) {
	sidecar := `{"machineOffline":"{\"wordForm\":\"machine-offline\",\"machine\":\"n77\",\"endpoint\":\"ssh://friddle@10.10.32.77\",\"since\":\"2026-12-09T13:00:00Z\",\"detail\":\"ssh 探活不通\"}"}`
	item := map[string]any{}
	projectRunSpecSidecar(item, sidecar)
	mk, ok := item["machineOffline"].(scheme.MachineOfflineMark)
	if !ok {
		t.Fatalf("machineOffline 标注未投影: %+v", item)
	}
	if mk.WordForm != "machine-offline" || mk.Machine != "n77" {
		t.Fatalf("offline 标注字段错: %+v", mk)
	}
	// slim 投影（run 卡列表）同样可见——offline 是轻词面，不进重载荷截断段。
	item2 := map[string]any{}
	projectRunSpecSidecarSlim(item2, sidecar)
	if _, ok := item2["machineOffline"].(scheme.MachineOfflineMark); !ok {
		t.Fatal("slim 投影缺席 machineOffline——run 卡列表不可见 offline 词形")
	}
	// 缺 machine 标的假词形不投影（offline 必带 machine 标）。
	item3 := map[string]any{}
	projectRunSpecSidecar(item3, `{"machineOffline":"{\"wordForm\":\"machine-offline\"}"}`)
	if _, ok := item3["machineOffline"]; ok {
		t.Fatal("无 machine 标的 offline 不应投影")
	}
}
