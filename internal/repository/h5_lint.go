// h5_lint.go —— H5「工具级 rollback/irreversible 人审闸」+ M13「ConnectorOps 声明 Lint」的
// 解析/判定原语（concepts/connector.md 规则 1/2/4、workservice.md 规则 8、task-scheme.md
// 规则 8、agent.md 规则 3）。
//
// 与 lint.go 的五闸同纪律：纯只读、机械可验、判不准的不判。本文件只提供「解析 + 判定」，
// 具体挂接在 lint.go LintDocs 的 ⑥/⑦ 两闸（同一 Finding 出口，cmd/cored-lint 与
// codeaudit 后端自动生效）。此外导出两个复用点：
//   - CheckCredentialSource：Provider 写面凭据闸的导出形（L6 patrol 全库扫描复用同闸）；
//   - ParseToolRollbacks：WorkService.tools 回滚声明的通用解析（flowbind 调用前闸复用同口径）。
package repository

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// ───────────────── H5：WorkService.tools[].rollback 声明闸 ─────────────────

// ToolRollbackDecl 一条 tools[] 的回滚/undo 声明机读投影（缺席字段=空；Idempotent=nil=未声明）。
type ToolRollbackDecl struct {
	Op          string
	Present     bool // rollback 映射节点在场
	Policy      string
	Type        string
	Description string
	DocRef      string
	InverseOp   string
	Undo        string // undo: full|partial|none（scheme.yaml tools 老字段——none=无法回滚）
	Idempotent  *bool
}

var (
	rollbackPolicies = map[string]bool{"never": true, "auto": true, "ask": true, "optional": true}
	rollbackTypes    = map[string]bool{"irreversible": true, "code": true, "agent": true, "human": true}
	undoKinds        = map[string]bool{"full": true, "partial": true, "none": true}
)

// scalarOf 映射节点取标量值（非标量/缺席=空串）；boolOf 取 bool 标量（非 bool/缺席=nil）。
func scalarOf(m *yaml.Node, key string) string {
	n := mapValue(m, key)
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return strings.TrimSpace(n.Value)
}

func boolOf(m *yaml.Node, key string) *bool {
	n := mapValue(m, key)
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
		return nil
	}
	v, err := strconv.ParseBool(n.Value)
	if err != nil {
		return nil
	}
	return &v
}

// toolRollbackNodes 从 WorkService 文档取 tools[] 节点序列（spec.tools 优先，顶层 tools 兜底；
// 两者皆非序列/缺席=返回 nil——结构错误由 spec 准入闸管辖，本闸不发明第二口径）。
func toolRollbackNodes(doc *yaml.Node) *yaml.Node {
	spec := mapValue(doc, "spec")
	if t := mapValue(spec, schemelib.WorkServiceFieldTools); t != nil && t.Kind == yaml.SequenceNode {
		return t
	}
	if t := mapValue(doc, schemelib.WorkServiceFieldTools); t != nil && t.Kind == yaml.SequenceNode {
		return t
	}
	return nil
}

// toolRollbacksOf 从文档节点解析全部 tools[] 回滚声明（op→decl；重复 op 后者覆盖，
// 与写面同 op 唯一语义一致）。解析不出 tools 序列=空 map（不判——声明缺席由 spec 闸管辖）。
func toolRollbacksOf(doc *yaml.Node) map[string]ToolRollbackDecl {
	out := map[string]ToolRollbackDecl{}
	tools := toolRollbackNodes(doc)
	if tools == nil {
		return out
	}
	for _, item := range tools.Content {
		if item == nil || item.Kind != yaml.MappingNode {
			continue
		}
		d := ToolRollbackDecl{
			Op:         scalarOf(item, schemelib.WorkServiceSpecToolsItemFieldOp),
			Undo:       scalarOf(item, schemelib.WorkServiceSpecToolsItemFieldUndo),
			Idempotent: boolOf(item, schemelib.WorkServiceSpecToolsItemFieldIdempotent),
		}
		if d.Op == "" {
			continue // 无 op 名不可对账——spec 闸的域
		}
		if rb := mapValue(item, schemelib.WorkServiceSpecToolsItemFieldRollback); rb != nil && rb.Kind == yaml.MappingNode {
			d.Present = true
			d.Policy = scalarOf(rb, schemelib.WorkServiceSpecToolsItemRollbackFieldPolicy)
			d.Type = scalarOf(rb, schemelib.WorkServiceSpecToolsItemRollbackFieldType)
			d.Description = strings.TrimSpace(scalarOf(rb, schemelib.WorkServiceSpecToolsItemRollbackFieldDescription))
			d.DocRef = strings.TrimSpace(scalarOf(rb, schemelib.WorkServiceSpecToolsItemRollbackFieldDocRef))
			d.InverseOp = strings.TrimSpace(scalarOf(rb, schemelib.WorkServiceSpecToolsItemRollbackFieldInverseOp))
		}
		out[d.Op] = d
	}
	return out
}

// ParseToolRollbacks WorkService 原文 → op→回滚声明投影（导出形，flowbind 调用前闸复用；
// 文档不可解析=显式错误——调用方据此 fail-closed，绝不把「读不出来」当成「无需人审」）。
func ParseToolRollbacks(raw []byte) (map[string]ToolRollbackDecl, error) {
	doc, _, _, _, err := splitDoc(raw)
	if err != nil {
		return nil, err
	}
	return toolRollbacksOf(doc), nil
}

// LintToolRollback 单条 tools[] 声明的机械缺口（空=合规）。
// 判定口径：
//   - undo:none / rollback.type=irreversible 必填 description（每次调用人审/失败后补救的依据）；
//   - policy!=never 且 type!=irreversible 必填 description 或 docRef（严禁无文档盲目回滚）；
//   - 非幂等（写/副作用）op 无 rollback 声明=缺口（缺省拦截的前置声明）；
//   - 枚举值非法=缺口（形态漂移零容忍）。
func LintToolRollback(d ToolRollbackDecl) []string {
	var gaps []string
	irreversible := d.Undo == "none" || d.Type == schemelib.RollbackTypeIrreversible
	if d.Undo != "" && !undoKinds[d.Undo] {
		gaps = append(gaps, fmt.Sprintf("op %q undo=%q 不在 full|partial|none", d.Op, d.Undo))
	}
	if !d.Present {
		if irreversible {
			gaps = append(gaps, fmt.Sprintf("op %q undo=none/type=irreversible 但 rollback 声明缺席（无法回滚须写明事后补救描述）", d.Op))
		} else if d.Idempotent != nil && !*d.Idempotent {
			gaps = append(gaps, fmt.Sprintf("op %q 非幂等（写/副作用）但未声明 rollback（workservice.md 规则 8 必填）", d.Op))
		}
		return gaps
	}
	if d.Policy != "" && !rollbackPolicies[d.Policy] {
		gaps = append(gaps, fmt.Sprintf("op %q rollback.policy=%q 不在 never|auto|ask|optional", d.Op, d.Policy))
	}
	if d.Type != "" && !rollbackTypes[d.Type] {
		gaps = append(gaps, fmt.Sprintf("op %q rollback.type=%q 不在 irreversible|code|agent|human", d.Op, d.Type))
	}
	if irreversible && d.Description == "" {
		gaps = append(gaps, fmt.Sprintf("op %q undo:none/type=irreversible 必填 description（调用前每次人审/失败后补救依据）", d.Op))
	}
	if d.Policy != "" && d.Policy != schemelib.RollbackPolicyNever && d.Type != schemelib.RollbackTypeIrreversible && d.Description == "" && d.DocRef == "" {
		gaps = append(gaps, fmt.Sprintf("op %q policy=%q 且 type!=irreversible：必填 description 或 docRef（严禁无文档盲目回滚）", d.Op, d.Policy))
	}
	return gaps
}

// rollbackFindingCode H5 缺口文本 → Finding.code（机械分类，单一判定文本零重复口径）。
func rollbackFindingCode(gap string) string {
	switch {
	case strings.Contains(gap, "不在 full|partial|none"),
		strings.Contains(gap, "不在 never|auto|ask|optional"),
		strings.Contains(gap, "不在 irreversible|code|agent|human"):
		return "rollback-value"
	case strings.Contains(gap, "必填 description"), strings.Contains(gap, "rollback 声明缺席"):
		return "rollback-doc"
	default:
		return "rollback-missing"
	}
}

// ───────────────── M13：ConnectorOps 声明闸 ─────────────────

// ConnectorOpsDecl 一条 ConnectorOps 挂载声明的机读投影（LintDocs 收集，walk 后统一对账）。
type ConnectorOpsDecl struct {
	Path        string // docsRoot 相对路径
	Name        string
	Scope       string
	Workservice string
	Ops         []string
	Implements  []string // spec.implements 引用集（#212 OpsInterface：实现哪个 Interface）
}

// connectorOpsOf 从文档节点解析 ConnectorOps 声明（spec.workservice 为主，
// spec.workserviceRef 兼容形态；ops 支持 []string 序列与单值标量）。
func connectorOpsOf(doc *yaml.Node, path string) ConnectorOpsDecl {
	d := ConnectorOpsDecl{Path: path}
	spec := mapValue(doc, "spec")
	if spec == nil {
		spec = doc // 顶层兼容（声明漂移不静默吞）
	}
	d.Workservice = scalarOf(spec, schemelib.ConnectorOpsFieldWorkservice)
	if d.Workservice == "" {
		d.Workservice = scalarOf(spec, schemelib.ConnectorOpsFieldWorkserviceRef)
	}
	d.Implements = implementsOf(spec)
	if ops := mapValue(spec, schemelib.ConnectorOpsFieldOps); ops != nil {
		switch ops.Kind {
		case yaml.SequenceNode:
			for _, item := range ops.Content {
				if item != nil && item.Kind == yaml.ScalarNode && strings.TrimSpace(item.Value) != "" {
					d.Ops = append(d.Ops, strings.TrimSpace(item.Value))
				}
			}
		case yaml.ScalarNode:
			if v := strings.TrimSpace(ops.Value); v != "" {
				d.Ops = []string{v}
			}
		}
	}
	return d
}

// normalizeWorkserviceRef 引用词归一：ref/onedev、workservice/onedev、provider/onedev 等
// 前缀只留末段对象名（workservice 在册对账按 metadata.name）。
func normalizeWorkserviceRef(ref string) string {
	s := strings.TrimSpace(ref)
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimPrefix(s, "ref:")
}

// LintConnectorOps ConnectorOps 声明对账（在册 + ops⊆tools）；wsOps=WorkService 名→tools op 集。
// 声明引用对不上=缺口（零静默放行）；WorkService 名缺席在册=缺口（写面 HasOp 运行时防御
// 之外的声明面闸——M13 收口）。
func LintConnectorOps(d ConnectorOpsDecl, wsNames map[string]bool, wsOps map[string]map[string]bool) []string {
	var gaps []string
	if strings.TrimSpace(d.Workservice) == "" {
		return []string{"spec.workservice 必填且须指向在册 WorkService（声明缺席）"}
	}
	name := normalizeWorkserviceRef(d.Workservice)
	if !wsNames[name] {
		return []string{fmt.Sprintf("spec.workservice=%q 未对上在册 WorkService（workserviceRef 在册闸）", d.Workservice)}
	}
	declared := wsOps[name]
	for _, op := range d.Ops {
		if !declared[op] {
			gaps = append(gaps, fmt.Sprintf("op %q ⊆ WorkService %q.tools 失败（ops⊆tools 闸）", op, name))
		}
	}
	return gaps
}

// ───────────────── 凭据闸复用出口（L6 patrol） ─────────────────

// CheckCredentialSource Provider 写面凭据来源形态闸的导出形（provider.md 规则 2）。
// L6 全库周期扫描复用同一判定——扫描与写面同一口径，零第二实现漂移。
func CheckCredentialSource(kind string, doc *yaml.Node) error {
	return checkCredentialSource(kind, doc)
}
