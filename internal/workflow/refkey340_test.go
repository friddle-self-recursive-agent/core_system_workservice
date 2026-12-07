// refkey340_test.go —— #340 回归：计划项键含冒号（ref:dev-flow）导致派生分支名
// agent/issue-ref:dev-flow 非法（git check-ref-format 拒绝）。RefSafeKey 单点清洗
// 为 check-ref-format 合法词形；既有合法词形（整型 issue 号等）零翻转。
package workflow

import "testing"

func TestRefSafeKey340ColonsStripped(t *testing.T) {
	if got := RefSafeKey("ref:dev-flow"); got != "ref-dev-flow" {
		t.Fatalf("ref:dev-flow 应清洗为 ref-dev-flow，实际 %q", got)
	}
}

func TestRefSafeKey340LegalShapesUnchanged(t *testing.T) {
	for _, k := range []string{"333", "issue-333", "ref-dev-flow", "cluster-engine"} {
		if got := RefSafeKey(k); got != k {
			t.Fatalf("合法词形 %q 不应被改写，实际 %q", k, got)
		}
	}
}

func TestRefSafeKey340ForbiddenShapes(t *testing.T) {
	cases := map[string]string{
		"a b":       "a-b",   // 空格非法
		"a~b":       "a-b",   // ~ 非法
		"a^b":       "a-b",   // ^ 非法
		"a?b":       "a-b",   // ? 非法
		"a*b":       "a-b",   // * 非法
		"a[b":       "a-b",   // [ 非法
		"a..b":      "a.-b",  // ".." 序列拆开（a.-b 为合法 ref 词形）
		".lead":     "lead",  // 首段 '.' 剥除
		"tail.":     "tail",  // 结尾 '.' 剥除
		"x.lock":    "x",     // .lock 后缀剥除
		"a@{b":      "a@-b",  // "@{" 序列拆开
		"  ref:x  ": "ref-x", // 首尾空白剥除后再清洗
		"":          "",      // 空键=空串（诚实缺席）
	}
	for in, want := range cases {
		if got := RefSafeKey(in); got != want {
			t.Fatalf("RefSafeKey(%q)=%q 期望 %q", in, got, want)
		}
	}
}
