// tasktemplate.go —— TaskTemplate 契约校验（concepts/task-template.md）。
//
// 模板是平台与 Agent 的规范沟通契约：派单指定模板与键值（制定），Agent 可远程拉取
// 格式（询问 GET /v1/task-templates），按字段 schema 接收输入、按声明输出键返回
// 回执（返回）。这里只管契约形态：字段/输出键闭合、类型词表、占位符覆盖；流程
// 语义归 TaskScheme/Workflow。
package sessionpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// TaskTemplate 契约的闭合类型词表。
const (
	TaskFieldTypeString     = "string"
	TaskFieldTypeText       = "text"
	TaskFieldTypeInt        = "int"
	TaskFieldTypeEnum       = "enum"
	TaskFieldTypeStringList = "stringList"
)

var taskFieldTypes = map[string]bool{
	TaskFieldTypeString: true, TaskFieldTypeText: true, TaskFieldTypeInt: true,
	TaskFieldTypeEnum: true, TaskFieldTypeStringList: true,
}

var taskKeyRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,63}$`)

// ValidateTaskContract 校验模板契约形态：字段/输出键唯一合规、类型在词表内、
// 枚举必须带取值、提示词占位符不得引用未声明字段。err 为空=契约可用。
func ValidateTaskContract(spec *schemelib.TaskTemplateSpec) error {
	if spec == nil {
		return fmt.Errorf("契约缺席")
	}
	fields, err := validateTaskFields(spec.Fields)
	if err != nil {
		return err
	}
	if _, err = validateTaskFields(outputsAsFields(spec.Outputs)); err != nil {
		return fmt.Errorf("outputs: %w", err)
	}

	if spec.PromptTemplate != "" {
		for _, m := range promptPlaceholderRe.FindAllStringSubmatch(spec.PromptTemplate, -1) {
			key := m[1]
			if _, ok := fields[key]; !ok {
				return fmt.Errorf("promptTemplate 占位符 {%s} 未在 fields 声明", key)
			}
		}
	}
	return nil
}

var promptPlaceholderRe = regexp.MustCompile(`\{([a-zA-Z][a-zA-Z0-9_.-]*)\}`)

func validateTaskFields(items []schemelib.TaskTemplateSpecFieldsItem) (map[string]bool, error) {
	fields := map[string]bool{}
	for _, f := range items {
		if !taskKeyRe.MatchString(f.Key) {
			return nil, fmt.Errorf("字段键 %q 不合规（字母开头，≤64 位）", f.Key)
		}
		if fields[f.Key] {
			return nil, fmt.Errorf("字段键 %s 重复", f.Key)
		}
		fields[f.Key] = true
		typ := f.Type
		if typ == "" {
			typ = TaskFieldTypeString
		}
		if !taskFieldTypes[typ] {
			return nil, fmt.Errorf("字段 %s 类型 %q 不在词表（string|text|int|enum|stringList）", f.Key, typ)
		}
		if typ == TaskFieldTypeEnum && len(f.Values) == 0 {
			return nil, fmt.Errorf("枚举字段 %s 缺少 values 取值", f.Key)
		}
		if typ != TaskFieldTypeText && f.MaxChars != nil && *f.MaxChars <= 0 {
			return nil, fmt.Errorf("字段 %s maxChars 须为正", f.Key)
		}
		if typ == TaskFieldTypeText && f.MaxChars != nil && *f.MaxChars > 65536 {
			return nil, fmt.Errorf("text 字段 %s maxChars 超过 65536", f.Key)
		}
		if f.Default != "" && typ == TaskFieldTypeEnum && !enumContains(f.Values, f.Default) {
			return nil, fmt.Errorf("字段 %s 默认值不在枚举内", f.Key)
		}
	}
	return fields, nil
}

func outputsAsFields(outs []schemelib.TaskTemplateSpecOutputsItem) []schemelib.TaskTemplateSpecFieldsItem {
	fields := make([]schemelib.TaskTemplateSpecFieldsItem, 0, len(outs))
	for _, o := range outs {
		fields = append(fields, schemelib.TaskTemplateSpecFieldsItem{
			Key: o.Key, Required: o.Required, Type: o.Type, Values: o.Values, Description: o.Description,
		})
	}
	return fields
}

func enumContains(values []string, v string) bool {
	for _, x := range values {
		if x == v {
			return true
		}
	}
	return false
}

// ValidateTaskValues 派单侧校验：必填键在、类型合规、枚举取值在册、长度受限。
// 缺省键用声明的 default 补齐。返回补齐后的值集。
func ValidateTaskValues(spec *schemelib.TaskTemplateSpec, values map[string]any) (map[string]any, error) {
	if spec == nil {
		return nil, fmt.Errorf("契约缺席")
	}
	out := map[string]any{}
	for k, v := range values {
		if v == nil {
			continue
		}
		out[k] = v
	}
	for _, f := range spec.Fields {
		v, ok := out[f.Key]
		typ := f.Type
		if typ == "" {
			typ = TaskFieldTypeString
		}
		if !ok || v == nil || (typ != TaskFieldTypeInt && fmt.Sprintf("%v", v) == "") {
			if f.Default != "" {
				out[f.Key] = f.Default
				continue
			}
			if f.Required != nil && *f.Required {
				return nil, fmt.Errorf("缺少必填字段 %s", f.Key)
			}
			delete(out, f.Key)
			continue
		}
		if err := checkTaskValue(f.Key, typ, f.MaxChars, f.Values, v); err != nil {
			return nil, err
		}
	}
	for k := range out {
		declared := false
		for _, f := range spec.Fields {
			if f.Key == k {
				declared = true
				break
			}
		}
		if !declared {
			return nil, fmt.Errorf("字段 %s 未在模板声明", k)
		}
	}
	return out, nil
}

// ValidateTaskOutputs 回执侧校验：输出 JSON 按声明键核对，缺项/类型/枚举不符逐条报出。
func ValidateTaskOutputs(spec *schemelib.TaskTemplateSpec, raw []byte) error {
	if spec == nil || len(spec.Outputs) == 0 {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("任务契约输出不是 JSON 对象: %w", err)
	}
	var missing []string
	for _, o := range spec.Outputs {
		v, ok := out[o.Key]
		typ := o.Type
		if typ == "" {
			typ = TaskFieldTypeString
		}
		empty := !ok || v == nil || (typ != TaskFieldTypeStringList && fmt.Sprintf("%v", v) == "")
		if o.Required != nil && *o.Required && empty {
			missing = append(missing, o.Key)
			continue
		}
		if empty {
			continue
		}
		if err := checkTaskValue(o.Key, typ, nil, o.Values, v); err != nil {
			return err
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("任务契约缺少必填输出 %s", strings.Join(missing, "、"))
	}
	return nil
}

func checkTaskValue(key, typ string, maxChars *int, enumValues []string, v any) error {
	switch typ {
	case TaskFieldTypeInt:
		n, ok := v.(float64)
		if !ok || n != float64(int(n)) {
			return fmt.Errorf("字段 %s 须为整数", key)
		}
	case TaskFieldTypeStringList:
		list, ok := v.([]any)
		if !ok {
			return fmt.Errorf("字段 %s 须为字符串数组", key)
		}
		for _, item := range list {
			s, ok := item.(string)
			if !ok || strings.TrimSpace(s) == "" {
				return fmt.Errorf("字段 %s 含非字符串项", key)
			}
		}
	case TaskFieldTypeEnum:
		s, ok := v.(string)
		if !ok || !enumContains(enumValues, s) {
			return fmt.Errorf("字段 %s 取值不在枚举内", key)
		}
	default:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("字段 %s 须为字符串", key)
		}
		limit := 4000
		if maxChars != nil {
			limit = *maxChars
		}
		if len([]rune(s)) > limit {
			return fmt.Errorf("字段 %s 超过 %d 字符上限", key, limit)
		}
	}
	return nil
}

// RenderTaskPrompt 把提示词模板的 {key} 占位符替换为字段值；模板为空返回空串。
func RenderTaskPrompt(spec *schemelib.TaskTemplateSpec, values map[string]any) string {
	if spec == nil || spec.PromptTemplate == "" {
		return ""
	}
	out := spec.PromptTemplate
	for _, f := range spec.Fields {
		v, ok := values[f.Key]
		if !ok {
			continue
		}
		text := ""
		if list, isList := v.([]any); isList && f.Type == TaskFieldTypeStringList {
			parts := make([]string, 0, len(list))
			for _, item := range list {
				parts = append(parts, fmt.Sprintf("%v", item))
			}
			text = strings.Join(parts, "\n")
		} else {
			text = fmt.Sprintf("%v", v)
		}
		out = strings.ReplaceAll(out, "{"+f.Key+"}", text)
	}
	return strings.TrimSpace(out)
}

// DefaultTaskTemplates 内置常见任务契约（defaults.yaml TaskTemplates 段——对象缺席时
// 询问面以此兜底，实例同名对象一经创建即以对象为准）。
func DefaultTaskTemplates() map[string]*schemelib.TaskTemplateSpec {
	var all map[string]map[string]any
	if err := yaml.Unmarshal(defaults, &all); err != nil {
		panic(err)
	}
	out := map[string]*schemelib.TaskTemplateSpec{}
	for name, doc := range all["TaskTemplates"] {
		b, err := json.Marshal(doc)
		if err != nil {
			continue
		}
		spec := &schemelib.TaskTemplateSpec{}
		if json.Unmarshal(b, spec) == nil {
			out[name] = spec
		}
	}
	return out
}

// TaskTemplateDigest 契约规范 JSON 的 sha256（派单钉扎与远程询问一致性核对用）。
func TaskTemplateDigest(spec *schemelib.TaskTemplateSpec) string {
	b, err := json.Marshal(spec)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
