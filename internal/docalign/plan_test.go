package docalign_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docalign"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
)

func defaults(t *testing.T) docalign.Scheme {
	p, err := sessionpolicy.DocumentRules(t.Context(), nil, "shop")
	if err != nil {
		t.Fatal(err)
	}
	return *p.Rule.DocValidate
}

const root = "systems/shop/docs/"

func src(path, body string) docalign.Source {
	return docalign.Source{Path: root + path, Content: body, SHA: "old"}
}
func find(t *testing.T, p docalign.Plan, path string) *docalign.Document {
	for _, d := range p.Documents {
		if d.Path == root+path {
			return d
		}
	}
	t.Fatalf("missing %s", path)
	return nil
}
func TestReferenceDocsAreNotRequirementsOrEvidence(t *testing.T) {
	s := defaults(t)
	doc := "---\nmetadata: {docType: ReferenceDoc, parentRef: design.md}\n---\n# Notes\n\n## example-only\nOnly for illustration.\n"
	p := s.Plan("shop", []docalign.Source{src("requirements.md", doc), src("tips.md", doc)})
	if len(p.Documents) != 7 {
		t.Fatalf("unexpected alignment inputs: %+v", p.Documents)
	}
	for _, d := range p.Documents {
		if d.Type == "ReferenceDoc" || strings.Contains(d.Next, "example-only") {
			t.Fatalf("reference used as a requirement: %+v", d)
		}
	}
	p = s.Plan("shop", []docalign.Source{src("design.md", doc)})
	for _, d := range p.Documents {
		if d.Path == root+"design.md" {
			t.Fatal("reference would be overwritten")
		}
	}
	if !slices.ContainsFunc(p.Findings, func(f docalign.Finding) bool { return f.Path == root+"design.md" }) {
		t.Fatal("occupied path needs review")
	}
}

func TestPlanExistingAndNew(t *testing.T) {
	s := defaults(t)
	p := s.Plan("shop", []docalign.Source{
		src("targets.md", "---\ndocType: Goal\ntags: [custom, custom, {tag: beta, tag_type: user}]\nrefs: [manual.md]\n---\n# 目标\n\n最大数量：3\n\n## 修订记录\n旧记录\n### 上次\n修订原因\n## 核心任务\n线上下单\n\nTODO\n\n## 裁决\n旧裁决\n"),
		src("design.md", "# 功能\n\n最大数量：5\n\n## 支付\n\n保留历史订单。\n\n保留历史订单。\n\n~~~md\n## 历史\n示例\n~~~\n"),
		src("ui.md", "# 界面图册\n\n## 购物车\n\n保留设计。"),
		{Path: "systems/shop2/docs/goal.md", Content: "other"},
	})
	if len(p.Documents) != 8 || len(p.Findings) != 2 || !strings.Contains(p.Findings[1].Message, "最大数量") || p.Findings[0].Path != root+"deployment.md" {
		t.Fatal(p.Findings, len(p.Documents))
	}
	goal := find(t, p, "targets.md").Next
	for _, text := range []string{"线上下单", "manual.md", "tag: beta", "system:shop", "doc:goal", "文档边界", root + "design.md"} {
		if !strings.Contains(goal, text) {
			t.Error(text, goal)
		}
	}
	for _, text := range []string{"旧记录", "上次", "裁决", "TODO", "修订原因"} {
		if strings.Contains(goal, text) {
			t.Error(text, goal)
		}
	}
	if strings.Count(goal, "custom") != 1 {
		t.Fatal(goal)
	}
	design := find(t, p, "design.md").Next
	if !strings.Contains(design, "## 历史\n示例") || strings.Count(design, "保留历史订单。") != 1 || !strings.Contains(design, "targets.md") {
		t.Fatal(design)
	}
	if ui := find(t, p, "ui-acceptance.md").Next; !strings.Contains(ui, "[购物车](ui.md#") || !strings.Contains(ui, root+"ui.md") {
		t.Fatal(ui)
	}
	for _, path := range []string{"acceptance.md", "integration-acceptance.md"} {
		d := find(t, p, path)
		if !strings.Contains(d.Next, "[支付](design.md#") || !strings.Contains(d.Next, "检查要点") {
			t.Error(path, d.Next)
		}
	}
	var next []docalign.Source
	for _, d := range p.Documents {
		next = append(next, docalign.Source{Path: d.Path, SHA: "v2", Content: d.Next})
	}
	for _, d := range s.Plan("shop", next).Documents {
		if d.Content != d.Next || d.Blocked {
			t.Errorf("repeat %s\n%s\n=>%s", d.Path, d.Content, d.Next)
		}
	}
	s.Types[0].Tags = []string{"topic:targets"}
	s.Types[0].Related = nil
	v := find(t, s.Plan("shop", next), "targets.md").Next
	if strings.Contains(v, "topic:goal") || strings.Contains(v, "design.md") || !strings.Contains(v, "manual.md") || !strings.Contains(v, "topic:targets") {
		t.Fatal(v)
	}
}
func TestProjectChecksAndConflicts(t *testing.T) {
	s := defaults(t)
	s.Types[6].Required = false
	if p := s.Plan("shop", nil); len(p.Documents) != 6 {
		t.Fatal(p)
	}
	s.Rules = []string{"consistency"}
	original := src("goal.md", "# 目标\n\n历史：旧说明\n")
	p := s.Plan("shop", []docalign.Source{original})
	if len(p.Documents) != 1 || p.Documents[0].Next != original.Content || len(p.Findings) != 5 {
		t.Fatal(p)
	}
	s = defaults(t)
	p = s.Plan("shop", []docalign.Source{
		src("goal.md", "---\nsystem: other\n---\n# 目标"),
		src("design.md", "# 功能"), src("another.md", "---\ndocType: Desc\n---\n其他"),
		src("bad.md", "---\nfoo: [\n---\n# broken"),
		src("architecture.md", "# 架构\n\n裁决：删掉\n\n历史订单：保留\n"),
	})
	for _, path := range []string{"goal.md", "design.md", "another.md", "bad.md"} {
		d := find(t, p, path)
		if !d.Blocked || d.Content != d.Next {
			t.Fatal(path, d)
		}
	}
	arch := find(t, p, "architecture.md")
	if !slices.Contains(arch.Fixes, "noVerdicts") || strings.Contains(arch.Next, "删掉") || !strings.Contains(arch.Next, "历史订单：保留") || strings.Contains(arch.Next, "design.md") {
		t.Fatal(arch.Next)
	}
}

func TestSchemeCanOptOutAndPreservesExamples(t *testing.T) {
	s := defaults(t)
	s.Rules = []string{"noHistory", "noVerdicts", "concise"}
	p := s.Plan("shop", []docalign.Source{
		src("design.md", "# 规则\n\n> ## 历史\n> 保留\n\n```md\n## 裁决\n必须保留\n```\n\n## 历史\n不应出现\n## 历史订单\n保留订单。\n"),
		src("verdicts.md", "# 裁决记录\n\n发布完成\n"),
	})
	d := find(t, p, "design.md")
	if strings.Contains(d.Next, "不应出现") || !strings.Contains(d.Next, "必须保留") || !strings.Contains(d.Next, "保留订单。") || !strings.Contains(d.Next, "> 保留") || strings.HasPrefix(d.Next, "---") {
		t.Fatal(d.Next)
	}
	if !find(t, p, "verdicts.md").Blocked {
		t.Fatal("dedicated verdict document should be excluded")
	}
	s.Rules = []string{}
	if d := find(t, s.Plan("shop", []docalign.Source{d.Source}), "design.md"); d.Content != d.Next {
		t.Fatal("disabled rules were applied")
	}
}

func TestSystemDocFactSources(t *testing.T) {
	s := defaults(t)
	for _, repeated := range []bool{false, true} {
		body := "请求超时：30秒"
		if repeated {
			body += "\n\n请求超时：20秒"
		}
		p := s.Plan("shop", []docalign.Source{
			src("design.md", body), src("goal.md", "请求超时：60秒"), src("ui.md", "请求超时：30秒"),
			src("example.md", "```\n请求超时：50秒\n```"),
		})
		f := p.Findings[len(p.Findings)-1]
		if f.Rule != "consistency" || strings.Contains(f.Message, "50秒") ||
			(repeated && len(f.Choices) != 0) || (!repeated && (len(f.Choices) != 3 ||
			f.Choices[1].Value != "60秒" || f.Choices[0].Line != "请求超时：30秒" || f.Choices[2].Path != root+"ui.md")) {
			t.Fatal(f)
		}
	}
}

func TestSystemDocWaitsForProjectSources(t *testing.T) {
	s := defaults(t)
	empty := s.Plan("shop", nil)
	asSources := func(p docalign.Plan) []docalign.Source {
		var docs []docalign.Source
		for _, d := range p.Documents {
			docs = append(docs, docalign.Source{Path: d.Path, SHA: "saved", Content: d.Next})
		}
		return docs
	}
	docs := asSources(empty)
	again := s.Plan("shop", docs)
	if len(again.Findings) != 7 {
		t.Fatal(again.Findings)
	}
	for _, d := range again.Documents {
		if d.Next != d.Content || len(d.Fixes) != 0 {
			t.Fatal(d.Path, d.Fixes)
		}
	}
	docs = append(docs, src("ui.md", "# 界面图册\n\n## 订单详情\n\n显示最新订单。"))
	withDesign := s.Plan("shop", docs)
	ui := find(t, withDesign, "ui-acceptance.md")
	if len(withDesign.Findings) != 6 || !strings.Contains(ui.Next, "[订单详情](ui.md#") || strings.Count(ui.Next, "## 检查要点") != 1 {
		t.Fatal(withDesign.Findings, ui.Next)
	}
	again = s.Plan("shop", asSources(withDesign))
	if len(again.Findings) != 6 || find(t, again, "ui-acceptance.md").Next != ui.Next {
		t.Fatal(again.Findings)
	}
}

func TestRoleTaxonomyAndReferenceTypesStayUntouched(t *testing.T) {
	s := defaults(t)
	if len(s.Types) != 11 {
		t.Fatalf("types = %d", len(s.Types))
	}
	roles := map[string]string{}
	for _, typ := range s.Types {
		roles[typ.Type] = typ.EffectiveRole()
	}
	for _, name := range []string{"Goal", "Desc", "CodeDesign", "DeployDesign", "InternalAcceptance", "ExternalAcceptance", "UIAcceptance"} {
		if roles[name] != "rule" {
			t.Errorf("%s role = %q, want rule", name, roles[name])
		}
	}
	for name, want := range map[string]string{"SkillDoc": "reference", "EnvironmentDoc": "reference", "NotesDoc": "auxiliary", "DevDetailsDoc": "auxiliary"} {
		if roles[name] != want {
			t.Errorf("%s role = %q, want %s", name, roles[name], want)
		}
	}
	update := defaults(t)
	update.Types[6].Role = "reference"
	if err := update.Validate("global"); err == nil {
		t.Fatal("reference type declared required was accepted")
	}
	bad := defaults(t)
	bad.Types[7].Role = "unknown"
	if err := bad.Validate("global"); err == nil {
		t.Fatal("unknown role accepted")
	}
	srcs := []docalign.Source{
		src("skills.md", "---\ndocType: SkillDoc\nproviderRef: Provider/global/demo\n---\n# 技巧\n只作参考。"),
		src("environment.md", "---\ndocType: EnvironmentDoc\nenvironments: [dev]\n---\n# 环境\n只作参考。"),
		src("notes.md", "---\ndocType: NotesDoc\n---\n# 注意事项\n只作辅助。"),
		src("dev-details.md", "---\ndocType: DevDetailsDoc\n---\n# 开发细节\n只作辅助。"),
	}
	p := s.Plan("shop", srcs)
	if len(p.Documents) != 7 {
		t.Fatalf("non-rule docs entered alignment: %+v", p.Documents)
	}
	for _, d := range p.Documents {
		for _, path := range []string{"skills.md", "environment.md", "notes.md", "dev-details.md"} {
			if d.Path == root+path {
				t.Fatalf("non-rule source rewritten: %s", path)
			}
		}
	}
}
