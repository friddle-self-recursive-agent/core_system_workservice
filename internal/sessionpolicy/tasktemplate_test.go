package sessionpolicy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func contractFixture() *schemelib.TaskTemplateSpec {
	return &schemelib.TaskTemplateSpec{
		Fields: []schemelib.TaskTemplateSpecFieldsItem{
			{Key: "repo", Required: boolPtr(true), Type: TaskFieldTypeString},
			{Key: "requirements", Required: boolPtr(true), Type: TaskFieldTypeText, MaxChars: intPtr(100)},
			{Key: "severity", Type: TaskFieldTypeEnum, Values: []string{"major", "minor"}, Default: "major"},
		},
		Outputs: []schemelib.TaskTemplateSpecOutputsItem{
			{Key: "verdict", Required: boolPtr(true), Type: TaskFieldTypeEnum, Values: []string{"done", "blocked"}},
			{Key: "filesTouched", Required: boolPtr(true), Type: TaskFieldTypeStringList},
			{Key: "lessons", Type: TaskFieldTypeStringList},
		},
		PromptTemplate: "仓库 {repo}。需求：{requirements}。严重度：{severity}",
	}
}

func boolPtr(v bool) *bool { return &v }
func intPtr(v int) *int    { return &v }

func TestValidateTaskContract(t *testing.T) {
	if err := ValidateTaskContract(contractFixture()); err != nil {
		t.Fatalf("合法契约应通过: %v", err)
	}
	for name, mutate := range map[string]func(*schemelib.TaskTemplateSpec){
		"字段键重复":             func(s *schemelib.TaskTemplateSpec) { s.Fields[1].Key = "repo" },
		"类型不在词表":            func(s *schemelib.TaskTemplateSpec) { s.Fields[0].Type = "yaml" },
		"枚举缺取值":             func(s *schemelib.TaskTemplateSpec) { s.Fields[2].Values = nil },
		"占位符未声明":            func(s *schemelib.TaskTemplateSpec) { s.PromptTemplate = "{ghost}" },
		"输出键重复":             func(s *schemelib.TaskTemplateSpec) { s.Outputs[1].Key = "verdict" },
		"text maxChars 超上限": func(s *schemelib.TaskTemplateSpec) { s.Fields[1].MaxChars = intPtr(70000) },
	} {
		spec := contractFixture()
		mutate(spec)
		if err := ValidateTaskContract(spec); err == nil {
			t.Errorf("%s: 应拒绝", name)
		}
	}
}

func TestValidateTaskValues(t *testing.T) {
	spec := contractFixture()
	values, err := ValidateTaskValues(spec, map[string]any{"repo": "Repository/global/x", "requirements": strings.Repeat("需", 50)})
	if err != nil {
		t.Fatalf("合法值应通过: %v", err)
	}
	if values["severity"] != "major" {
		t.Fatalf("缺省键应补默认值: %v", values)
	}
	if _, err = ValidateTaskValues(spec, map[string]any{"requirements": "x"}); err == nil {
		t.Fatal("缺必填 repo 应拒绝")
	}
	if _, err = ValidateTaskValues(spec, map[string]any{"repo": "r", "requirements": strings.Repeat("需", 101)}); err == nil {
		t.Fatal("超 maxChars 应拒绝")
	}
	if _, err = ValidateTaskValues(spec, map[string]any{"repo": "r", "requirements": "x", "severity": "critical"}); err == nil {
		t.Fatal("枚举外取值应拒绝")
	}
	if _, err = ValidateTaskValues(spec, map[string]any{"repo": "r", "requirements": "x", "ghost": 1}); err == nil {
		t.Fatal("未声明字段应拒绝")
	}
}

func TestValidateTaskOutputs(t *testing.T) {
	spec := contractFixture()
	good, _ := json.Marshal(map[string]any{"verdict": "done", "filesTouched": []string{"a.go"}, "lessons": []string{"l"}})
	if err := ValidateTaskOutputs(spec, good); err != nil {
		t.Fatalf("合格回执应通过: %v", err)
	}
	bad, _ := json.Marshal(map[string]any{"verdict": "done"})
	if err := ValidateTaskOutputs(spec, bad); err == nil || !strings.Contains(err.Error(), "filesTouched") {
		t.Fatalf("缺必填输出应点名缺项: %v", err)
	}
	verdictBad, _ := json.Marshal(map[string]any{"verdict": "perfect", "filesTouched": []string{"a"}})
	if err := ValidateTaskOutputs(spec, verdictBad); err == nil {
		t.Fatal("枚举外 verdict 应拒绝")
	}
}

func TestRenderTaskPrompt(t *testing.T) {
	spec := contractFixture()
	out := RenderTaskPrompt(spec, map[string]any{"repo": "r1", "requirements": "修复登录", "severity": "minor"})
	if !strings.Contains(out, "仓库 r1") || !strings.Contains(out, "修复登录") || !strings.Contains(out, "minor") {
		t.Fatalf("渲染缺占位值: %q", out)
	}
}

func TestDefaultTaskTemplates(t *testing.T) {
	builtins := DefaultTaskTemplates()
	for _, name := range []string{"develop-feature", "fix-bug", "verify-release", "deploy-system", "code-review"} {
		spec, ok := builtins[name]
		if !ok {
			t.Fatalf("内置模板 %s 缺席", name)
		}
		if err := ValidateTaskContract(spec); err != nil {
			t.Fatalf("内置模板 %s 契约无效: %v", name, err)
		}
	}
}
