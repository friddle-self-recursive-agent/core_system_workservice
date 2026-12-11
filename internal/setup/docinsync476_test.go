// docinsync476_test.go —— #476 doc 环声明落盘验收：内置默认 scheme（go:embed）的
// dispatch 表含 DocApplied→workflows/doc-insync-loop 行（多目标接线——与 owner-workflow
// 行并存）、runtime.workflows.builtinOptional 在册（出厂 enabled=false 声明面）。
package setup

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func Test476DocInsyncLoopSchemeWiring(t *testing.T) {
	sch, err := scheme.Load(DefaultScheme())
	if err != nil {
		t.Fatalf("内置默认 scheme 解析: %v", err)
	}
	wfMap, ok := sch.Spec.Runtime["workflows"].(map[string]any)
	if !ok {
		t.Fatal("runtime.workflows 缺席")
	}
	optional, _ := wfMap["builtinOptional"].([]any)
	foundOpt := false
	for _, it := range optional {
		if s, _ := it.(string); s == "doc-insync-loop" {
			foundOpt = true
		}
	}
	if !foundOpt {
		t.Fatalf("builtinOptional 应在册 doc-insync-loop（出厂 enabled=false）: %v", optional)
	}
	sawDocLoop, sawOwner := false, false
	for _, r := range sch.Spec.Dispatch {
		if r.On == "DocApplied" && r.Dispatch == "workflows/doc-insync-loop" {
			sawDocLoop = true
		}
		if r.On == "DocApplied" && r.Dispatch == "owner-workflow" {
			sawOwner = true
		}
	}
	if !sawDocLoop || !sawOwner {
		t.Fatalf("dispatch 表应同时含 owner-workflow 行与 doc-insync-loop 行（双环互不依赖）: owner=%v doc=%v", sawOwner, sawDocLoop)
	}
}
