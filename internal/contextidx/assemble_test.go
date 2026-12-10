package contextidx

import "testing"

// #198 装配器单测：面判别词形 / 降级包 / 缓存键含索引 version / 注入段拼装。

func TestDeriveTags(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"#/obj 页面布局很丑，按钮 padding 不对", "ui"},
		{"修复 workflow join 挂死的引擎缺陷", "engine"},
		{"更新 concepts/doctype 概念文档的描述", "docs"},
	}
	for _, c := range cases {
		got := DeriveTags(c.in)
		if len(got) == 0 || got[0] != c.want {
			t.Fatalf("DeriveTags(%q)=%v 首标签 want=%s", c.in, got, c.want)
		}
	}
}

func TestAssembleDegradedNilIndex(t *testing.T) {
	p := Assemble(nil, []string{"ui"}, []string{"bugdoc"}, nil, 4)
	if p == nil || !p.Degraded {
		t.Fatalf("nil 索引应得降级包 got=%+v", p)
	}
	if p.Prompt == "" || !contains(p.Prompt, "降级装配") {
		t.Fatalf("降级词形缺失 prompt=%q", p.Prompt)
	}
}

func TestAssembleCacheKeyStableAndVersionAware(t *testing.T) {
	p1 := Assemble(nil, []string{"ui", "layout"}, []string{"bugdoc"}, nil, 4)
	p2 := Assemble(nil, []string{"layout", "ui"}, []string{"bugdoc"}, nil, 4) // 乱序同键
	if p1.CacheKey != p2.CacheKey {
		t.Fatalf("同参数（乱序）应命中同缓存键 %q vs %q", p1.CacheKey, p2.CacheKey)
	}
	p3 := Assemble(nil, []string{"engine"}, []string{"bugdoc"}, nil, 4)
	if p1.CacheKey == p3.CacheKey {
		t.Fatalf("不同 tagSig 缓存键不应相同")
	}
}

func TestAssembleWithMemoryAndPrompt(t *testing.T) {
	mems := []MemoryItem{{At: "2026-11-30T12:00:00Z", Resource: "repo/a.go", Tags: []string{"ui"}, Note: "上次修过同文件布局"}}
	p := Assemble(nil, []string{"ui"}, []string{}, mems, 4)
	if len(p.Memories) != 1 {
		t.Fatalf("记忆行应透传 got=%d", len(p.Memories))
	}
	if !contains(p.Prompt, "历史记忆") || !contains(p.Prompt, "repo/a.go") {
		t.Fatalf("注入段缺记忆段 prompt=%q", p.Prompt)
	}
	// 有记忆=非降级
	if p.Degraded {
		t.Fatalf("有记忆时不应标降级")
	}
}

// TestAssemblePromptCarriesAnswerRefRule 规则必须随每个执行体提示词下发
// （req-ask-answer-ref-conflict-gate「不能只靠代码硬编码」）：正常/降级两态都在。
func TestAssemblePromptCarriesAnswerRefRule(t *testing.T) {
	for _, p := range []*Pack{
		Assemble(nil, []string{"ui"}, []string{"bugdoc"}, nil, 4),
		Assemble(nil, []string{"docs"}, []string{}, []MemoryItem{{At: "2026-12-01T00:00:00Z", Resource: "repo/a.md"}}, 4),
	} {
		if p == nil || !contains(p.Prompt, "回答≠直接落库") || !contains(p.Prompt, "R-SESSION-1") {
			t.Fatalf("装配提示词缺回答 ref 冲突判定规则: %q", p.Prompt)
		}
		// bug 处置文档先行同随（#448，R-DOC-12——执行体处理 bug 报告同一顺序）。
		if !contains(p.Prompt, "R-DOC-12") || !contains(p.Prompt, "先文档、后代码") {
			t.Fatalf("装配提示词缺 bug 处置文档先行规则: %q", p.Prompt)
		}
	}
}
