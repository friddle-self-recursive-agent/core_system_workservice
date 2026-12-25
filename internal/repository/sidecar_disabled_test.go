package repository

import (
	"strings"
	"testing"
)

// 停用标记读写同一判据：顶层键优先、其次 metadata 嵌套；YAML 布尔与字符串形态都认。
func TestSidecarDisabledReads(t *testing.T) {
	cases := map[string]bool{
		"": false,
		"# 只有注释\ntags:\n  - domain:rule\n":               false,
		"disabled: true\n":                               true,
		"disabled: True\n":                               true,
		"disabled: yes\n":                                true,
		"disabled: \"on\"\n":                             true,
		"disabled: false\n":                              false,
		"tags:\n  - domain:rule\ndisabled: true\n":       true,
		"metadata:\n  disabled: true\n":                  true,
		"metadata:\n  disabled: true\ndisabled: false\n": false, // 顶层优先
		"tags:\n  - disabled: true\n":                    false, // 列 0 以外不是停用键
	}
	for content, want := range cases {
		if got := SidecarDisabled(content); got != want {
			t.Errorf("SidecarDisabled(%q)=%v, want %v", content, got, want)
		}
	}
	// 仅带停用键的侧车也算「有元数据」——meta 投影须把 disabled 带到读面。
	meta, ok := ReadSidecarMetadata("disabled: true\n")
	if !ok || !meta.Disabled || len(meta.Tags) != 0 || meta.Importance != nil {
		t.Fatalf("flag-only sidecar projection: %+v ok=%v", meta, ok)
	}
}

func TestSetSidecarDisabled(t *testing.T) {
	// 侧车缺席：只生成停用键；其余行逐字保留。
	next, changed := SetSidecarDisabled("", true)
	if !changed || next != "disabled: true\n" {
		t.Fatalf("empty seed: %q changed=%v", next, changed)
	}
	seed := "# 元数据侧车\ntags:\n  - {tag: rule, tag_type: domain}\nimportance: 85\n"
	next, changed = SetSidecarDisabled(seed, true)
	if !changed || !strings.HasPrefix(next, seed) || !strings.HasSuffix(next, "disabled: true\n") {
		t.Fatalf("append mismatch: %q", next)
	}
	// 幂等：已是目标态=零变化（注释/大小写/引号形态都算同值）。
	for _, same := range []string{"disabled: true\n", "disabled: True  # 停用\n", "disabled: \"yes\"\n"} {
		if again, ch := SetSidecarDisabled(same, true); ch || again != same {
			t.Errorf("idempotent disable rewrote %q → %q", same, again)
		}
	}
	// 恢复：已有行就地改写，不动其他行；再恢复=零变化。
	off, changed := SetSidecarDisabled(next, false)
	if !changed || !strings.HasPrefix(off, seed) || !strings.HasSuffix(off, "disabled: false\n") {
		t.Fatalf("enable mismatch: %q", off)
	}
	if again, ch := SetSidecarDisabled(off, false); ch || again != off {
		t.Fatalf("idempotent enable rewrote: %q", again)
	}
	if SidecarDisabled(off) {
		t.Fatal("enabled sidecar still reads disabled")
	}
	// 无结尾换行的侧车：追加前补换行，不把键粘到上一行。
	glued, _ := SetSidecarDisabled("importance: 50", true)
	if glued != "importance: 50\ndisabled: true\n" {
		t.Fatalf("missing newline glue: %q", glued)
	}
	// 嵌套 metadata.disabled: true 时顶层追加的键为权威（恢复后读面不再停用）。
	nested := "metadata:\n  disabled: true\n"
	enabled, _ := SetSidecarDisabled(nested, false)
	if SidecarDisabled(enabled) {
		t.Fatalf("top-level flag did not override nested: %q", enabled)
	}
}
