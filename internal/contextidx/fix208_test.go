package contextidx

import (
	"strings"
	"testing"
)

// #208-A：数字约束/条款号正文关键词进索引（「800 行」「R-ENG-7」查询词形可命中）。
func TestSalientConstraintKeywords(t *testing.T) {
	doc := "# Rule — 工程规则\n\n## R-ENG-7 行数上限\n单文件不超过 800 行。\n"
	kw := salientKeywords([]byte(doc))
	has := func(want string) bool {
		for _, k := range kw {
			if k == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"800", "行", "r-eng-7", "eng"} {
		if !has(want) {
			t.Fatalf("salientKeywords 缺 %q: %v", want, kw)
		}
	}
	// 条款号个位段不误判为约束：无 800 行正文的变体不应产生「行」token。
	kw2 := salientKeywords([]byte("## R-ENG-7 行数上限\n一切代码文件有行数约束。\n"))
	for _, k := range kw2 {
		if k == "行" {
			t.Fatalf("个位条款段误判为约束: %v", kw2)
		}
	}
}

// #208-B：装配 prompt 注入 id+title+brief 三要素词形。
func TestPackPromptTitleBrief(t *testing.T) {
	src := designFixtureSource()
	ix := New(nil, nil)
	if err := ix.BuildDesignDocs(src); err != nil {
		t.Fatalf("BuildDesignDocs: %v", err)
	}
	p := Assemble(ix, []string{"engine"}, []string{}, nil, 8)
	if len(p.Rules) == 0 {
		t.Fatalf("Rules 段空: %+v", p)
	}
	for _, c := range p.Rules {
		if c.Name == "rule/rule_eng.md" {
			if c.Title == "" {
				t.Fatalf("锚行缺 title: %+v", c)
			}
			break
		}
	}
	if !strings.Contains(p.Prompt, "·") || !strings.Contains(p.Prompt, "context.find") {
		t.Fatalf("prompt 未含三要素词形: %s", p.Prompt)
	}
}
