package brand

import (
	"strings"
	"testing"
)

// TestBrandClause #60 品牌条款落库：Fio=体系品牌名+agent 对象标准名；书面首次全称；
// 命名族 Fio-<role>；品牌自我认知预插 system prompt 首行（问身份答品牌名+全称）。
func TestBrandClause(t *testing.T) {
	if Name != "Fio" || Full != "Fio（friddle-self-recursive-agent）" {
		t.Fatalf("品牌词错误: Name=%q Full=%q", Name, Full)
	}
	if Role("") != "Fio" || Role("dev") != "Fio-dev" || Role("loop") != "Fio-loop" {
		t.Fatalf("命名族错误: %q / %q / %q", Role(""), Role("dev"), Role("loop"))
	}
	if !strings.Contains(Self, "Fio") || !strings.Contains(Self, "friddle-self-recursive-agent") || !strings.Contains(Self, "身份") {
		t.Fatalf("自我认知缺品牌名/全称/身份条款: %q", Self)
	}
	got := WithSelf("你是 workflow 内置轻量 agent。")
	if !strings.HasPrefix(got, Self+"\n") {
		t.Fatalf("自我认知未预插首行: %q", got)
	}
}
