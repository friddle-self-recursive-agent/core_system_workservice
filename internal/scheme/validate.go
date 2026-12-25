// validate.go —— spec 结构准入校验器（R-TYPE：声明即规则，有规则即有 checker）。
// 规则来源：core_design/core/scheme.yaml 各 kind 注册的 spec 声明（Kind.Spec，map 形态的声明原文）。
// 标注语义（v0.13 声明的诚实机读；scheme.md「校验按 Scheme 注册的 schema 做」）：
//   - `!` = 必填（前置或收尾均可，如 "!string"、"{…}!"）；`?` = 可选；
//   - 无标注 = 不强制必填（声明未显式必填不臆测——现存对象面兼容优先），
//     但**出现即校验形状**（类型/枚举/嵌套结构，enum 亦同：出现即须命中）；
//   - `a|b|c` = 枚举：各段须为无空白 token；含 `<占位>` 的段=通配段（任意值命中，如 systems/<n>/*）；
//     `…`/`...` 段=开放式枚举标记（剥离后剩余段照枚举判）；含空白/=/冒号的段=散文 → 整体不判（透明放行）；
//   - `[]X` = 数组（元素递归按 X）；`{k: d, k2}` = 对象（字段递归；裸键=仅存在性；
//     含 `|` 或空白并集词的键名跳过——如 probes 的 httpGet|tcp|version 不可机读）；
//   - 未知 spec 字段放行（scheme.md「之后只能追加与扩容」，CRD 演进语义）；
//   - 文档解析失败不判（返回 nil）：不可解析文档由存储层 ErrContent 管辖（repository.splitDoc 权威），
//     准入只对可解析文档的 spec 结构负责。
//
// 应用点：apply.Engine.admit 第三步（kind 注册→权限准入→spec 结构），实际执行与 dry-run 同闸门
// （cored-bridge.md §2.1）；准入先于幂等比对——坏内容即使与库内现存一致也拒绝。
package scheme

import (
	"fmt"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/schemedecl"
	"gopkg.in/yaml.v3"
)

// ───────────────────────── 校验器 ─────────────────────────

// SpecError spec 结构未过准入（违规清单按路径排序，机械可验）。
type SpecError struct {
	Kind       string
	Violations []string
}

func (e *SpecError) Error() string {
	return fmt.Sprintf("scheme: %s spec 未过准入（%d 项）：%s", e.Kind, len(e.Violations),
		strings.Join(e.Violations, "；"))
}

// ValidateDoc 解析对象文档原文并校验 spec 区（apply 引擎准入用；实际执行与 dry-run 同闸门）。
// 解析失败返回 nil：不可解析文档由存储层 ErrContent 管辖，准入只对可解析文档的 spec 负责。
// md+frontmatter 文档只取 frontmatter（正文散文不判）；无 spec 区 = 空节点（按声明必填性判）。
func ValidateDoc(k Kind, raw []byte) error {
	if len(k.Spec) == 0 {
		return nil // 无声明=无规则
	}
	spec, err := docSpecNode(raw)
	if err != nil {
		return nil // 解析不可达=存储层管辖
	}
	return ValidateSpec(k, spec)
}

// ValidateSpec 依据 kind 注册声明校验 spec 区（nil=文档无 spec 区：声明含必填字段→拒绝）。
func ValidateSpec(k Kind, spec *yaml.Node) error {
	// Installed schemes can predate the optional Agent field.
	if k.Name == schemelib.KindAgent && spec != nil {
		if n := mapGet(spec, schemelib.AgentFieldContextCompactTokens); n != nil && !isNull(n) {
			var tokens int
			if n.ShortTag() != "!!int" || n.Decode(&tokens) != nil || tokens < 1 {
				return &SpecError{Kind: k.Name, Violations: []string{schemelib.AgentFieldContextCompactTokens + ": 必须是正整数"}}
			}
		}
	}
	if len(k.Spec) == 0 {
		return nil
	}
	names := make([]string, 0, len(k.Spec))
	decls := make(map[string]schemedecl.Field, len(k.Spec))
	for name, raw := range k.Spec {
		names = append(names, name)
		decls[name] = schemedecl.Parse(raw)
	}
	sort.Strings(names) // 违规输出确定性（机械对账锚点）
	var violations []string
	for _, name := range names {
		d := decls[name]
		node := spec
		if spec != nil {
			node = mapGet(spec, name)
		}
		if node == nil || isNull(node) {
			if d.Required {
				violations = append(violations, name+": 必填段缺失")
			}
			continue
		}
		// A provider may depend on a single machine or multiple machines.
		// Validate every item against the declared single-reference shape.
		if k.Name == schemelib.KindProvider && name == schemelib.ProviderFieldRemote && d.Type == schemedecl.TypeObject && node.Kind == yaml.SequenceNode {
			elem := d
			d = schemedecl.Field{Type: schemedecl.TypeList, Elem: &elem}
		}
		violations = append(violations, checkNode(name, node, d)...)
	}
	if len(violations) == 0 {
		return nil
	}
	return &SpecError{Kind: k.Name, Violations: violations}
}

// checkNode 按字段规则递归校验节点；返回违规清单（空=通过）。
func checkNode(path string, node *yaml.Node, d schemedecl.Field) []string {
	switch d.Type {
	case schemedecl.TypeObject:
		if node.Kind != yaml.MappingNode {
			return []string{path + ": 须为映射"}
		}
		keys := make([]string, 0, len(d.Fields))
		for key := range d.Fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var out []string
		for _, key := range keys {
			fd := d.Fields[key]
			child := mapGet(node, key)
			if child == nil || isNull(child) {
				if fd.Required {
					out = append(out, path+"."+key+": 必填段缺失")
				}
				continue
			}
			out = append(out, checkNode(path+"."+key, child, fd)...)
		}
		return out
	case schemedecl.TypeList:
		if node.Kind != yaml.SequenceNode {
			return []string{path + ": 须为数组"}
		}
		if d.Elem == nil {
			return nil
		}
		var out []string
		for i, item := range node.Content {
			if isNull(item) {
				continue // 数组中的 null 元素不深究（声明语义未定义）
			}
			out = append(out, checkNode(fmt.Sprintf("%s[%d]", path, i), item, *d.Elem)...)
		}
		return out
	}
	if len(d.Enum) > 0 {
		if node.Kind != yaml.ScalarNode {
			return []string{path + ": 枚举须为标量"}
		}
		if d.HasWildcard {
			return nil // 含 <占位> 段=通配枚举（模板段任意值命中）
		}
		for _, v := range d.Enum {
			if node.Value == v {
				return nil
			}
		}
		return []string{fmt.Sprintf("%s: 值 %q 不在枚举 [%s]", path, node.Value, strings.Join(d.Enum, "|"))}
	}
	switch d.Type {
	case schemedecl.TypeMap:
		if node.Kind != yaml.MappingNode {
			return []string{path + ": 须为映射"}
		}
	case schemedecl.TypeString, schemedecl.TypeText, schemedecl.TypeRef:
		if node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
			return []string{path + ": 须为字符串"}
		}
	case schemedecl.TypeInt, schemedecl.TypeNumber:
		if node.Kind != yaml.ScalarNode || (node.Tag != "!!int" && node.Tag != "!!float") {
			return []string{path + ": 须为数值"}
		}
	case schemedecl.TypeBool:
		if node.Kind != yaml.ScalarNode || node.Tag != "!!bool" {
			return []string{path + ": 须为布尔"}
		}
	case schemedecl.TypeDuration:
		if node.Kind != yaml.ScalarNode || (node.Tag != "!!str" && node.Tag != "!!int") {
			return []string{path + ": 须为时长（如 5m）"}
		}
	case schemedecl.TypeTimestamp:
		if node.Kind != yaml.ScalarNode {
			return []string{path + ": 须为时间戳标量"}
		}
	}
	return nil
}

// docSpecNode 从文档原文提取 spec 区节点（yaml 全文或 md frontmatter）。
func docSpecNode(raw []byte) (*yaml.Node, error) {
	text := string(raw)
	if strings.HasPrefix(text, "---") {
		lines := strings.Split(text, "\n")
		if strings.TrimSpace(lines[0]) != "---" {
			return nil, fmt.Errorf("md 首行须为 --- 围栏")
		}
		closeIdx := -1
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				closeIdx = i
				break
			}
		}
		if closeIdx < 0 {
			return nil, fmt.Errorf("md frontmatter 未闭合")
		}
		text = strings.Join(lines[1:closeIdx], "\n")
	}
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(text), &node); err != nil {
		return nil, err
	}
	if len(node.Content) == 0 || node.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("文档根须为映射")
	}
	return mapGet(node.Content[0], "spec"), nil
}

// mapGet 在映射节点里取键的值节点（yaml.v3 映射：Content 交替存放 key/value）。
func mapGet(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// isNull 判 yaml 空值节点（`key:` 留空 = 视为缺席）。
func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}
