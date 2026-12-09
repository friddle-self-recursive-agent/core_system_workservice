// renderadapter_test.go —— RenderAdapter builtin kind 词形闸测试（issue #394）。
package scheme

import "testing"

const renderAdapterFixture = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - kind: RenderAdapter
      builtin: true
      storage: "global/render-adapters/<name>.yaml"
      spec:
        match: "!{kinds: []string, labels: ?{}}"
        input: "?enum(object-yaml|doc-raw|file-dir|event-stream)"
        output: "!{formats: []enum(structured-tree|markdown|html|png-gallery|metrics-diff)}"
        diff: "?enum(none|field|verdict)"
        entry: "!string"
`

// 注册闸：RenderAdapter 经 scheme.Load 注册后 Lookup 命中；未注册词形拒绝（既有闸零翻转）。
func TestRenderAdapterKindGate(t *testing.T) {
	sch, err := Load([]byte(renderAdapterFixture))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, err := sch.Lookup("RenderAdapter"); err != nil {
		t.Fatalf("RenderAdapter 应已注册: %v", err)
	}
	if _, err := sch.Lookup("NopeAdapter"); err == nil {
		t.Fatalf("未注册 kind 应被拒绝")
	}
}

func TestValidateRenderAdapterSpec(t *testing.T) {
	good := map[string]any{
		"match":  map[string]any{"kinds": []any{"VerifyReport"}, "labels": map[string]any{"core/origin": "page-audit"}},
		"input":  "object-yaml",
		"output": map[string]any{"formats": []any{"markdown", "html"}},
		"diff":   "verdict",
		"against": "same-target-prev-run",
		"assets": []any{map[string]any{"uri": "file:///home/friddle/core-ops/page-audit", "mime": "image/png"}},
		"entry":  "pageaudit-report",
	}
	if err := ValidateRenderAdapterSpec(good); err != nil {
		t.Fatalf("good spec 应通过: %v", err)
	}
	cases := []struct {
		name string
		mut  func(map[string]any)
	}{
		{"kinds 空", func(m map[string]any) { m["match"] = map[string]any{"kinds": []any{}} }},
		{"input 出词表", func(m map[string]any) { m["input"] = "brain-wave" }},
		{"formats 出词表", func(m map[string]any) { m["output"] = map[string]any{"formats": []any{"vibes"}} }},
		{"diff 出词表", func(m map[string]any) { m["diff"] = "vibes-diff" }},
		{"entry 缺席", func(m map[string]any) { delete(m, "entry") }},
		{"file:// 缺根", func(m map[string]any) { m["assets"] = []any{map[string]any{"uri": "file://"}} }},
		{"uri 出词表", func(m map[string]any) { m["assets"] = []any{map[string]any{"uri": "ftp://x"}} }},
	}
	for _, c := range cases {
		m := map[string]any{}
		for k, v := range good {
			m[k] = v
		}
		c.mut(m)
		if err := ValidateRenderAdapterSpec(m); err == nil {
			t.Fatalf("%s: 应拒绝", c.name)
		}
	}
	// 无 assets/无 diff（可选字段缺席）也合法。
	min := map[string]any{
		"match":  map[string]any{"kinds": []any{"*"}},
		"output": map[string]any{"formats": []any{"structured-tree"}},
		"entry":  "yaml-tree",
	}
	if err := ValidateRenderAdapterSpec(min); err != nil {
		t.Fatalf("min spec 应通过: %v", err)
	}
	if err := ValidateRenderAdapterSpec(nil); err == nil {
		t.Fatalf("nil spec 应拒绝")
	}
}
