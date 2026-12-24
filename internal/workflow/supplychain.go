// supplychain.go —— #418 executor ref 化 + spec.supplyChain 供给链声明 + plan-item 成对形态
// （#401 swap test 泄漏点收口；验收锚 #414 全链、swap 零改动口径=换供给端后 workflow 其余零 diff）。
//
// 三张形态：
//
//  1. executor ref 化（节点执行通路不再内联绑定 dsh——指到供给端组件对象）：
//
//     executor: {ref: "provider-ops/global/<组件名>"}
//
//     旧标量形态（dsh|inner）兼容存量；ref 形态优先。解析=纯形态 + 在册判定注入
//     （ResolveExecutorRef）：查无对象=显式错误 fail-closed（留待装——组件经 #416
//     component-install 落位后 ref 命中），不静默回落 dsh 内联（那正是 #401 泄漏点）。
//
//  2. spec.supplyChain 供给链段（组件依赖清单+版本 pin；Apply 前 preflight 全量校验）：
//
//     supplyChain:
//     - {component: connectops-codex, pin: v0.1.0}
//
//     pin 支持 semver 精确词与 ">=x.y" 约束词（空=任意版本——只判在账）；校验经
//     SupplyChainResolver 注入面（装配层接 market 索引缓存/安装登记表），缺席=提示不误杀，
//     在册且版本不满足=拒绝（依赖满足才放行 Apply）。
//
//  3. plan-item 成对形态（R-ENG-22 律一/律三：会话内 doc+scheme 成对变更一次 Apply）：
//
//     plan-item: {doc: <设计文档 diff/正文>, scheme: <scheme diff/正文>}
//
//     成对写入、成对 verify：半对（只有 doc 或只有 scheme）=拒绝；一致性判定经
//     PairJudge 注入（缺省判据=两侧同非空——「doc 声明与 scheme 语义一致性」的结构面）。
package workflow

import (
	"fmt"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// ExecutorRefPrefix ref 形态前缀（供给端组件对象的寻址词：provider-ops/<scope>/<组件>；
// scope ∈ global|builtin|<system>——scope 命名空间与 metadata.scope 四层物化词同词域）。
const ExecutorRefPrefix = "provider-ops/"

// ParseExecutorRef ref 形态解析：provider-ops/<scope>/<组件> → (scope, 组件)。
// 非 provider-ops 前缀/段数不足/段空=错误（fail-closed，不猜目标）。
func ParseExecutorRef(ref string) (scope, name string, err error) {
	r := strings.TrimSpace(ref)
	if !strings.HasPrefix(r, ExecutorRefPrefix) {
		return "", "", fmt.Errorf("executor ref %q 不是 %s<scope>/<组件> 形态", r, ExecutorRefPrefix)
	}
	rest := strings.TrimPrefix(r, ExecutorRefPrefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("executor ref %q 段数不对——应为 %s<scope>/<组件>", r, ExecutorRefPrefix)
	}
	return parts[0], parts[1], nil
}

// ExecutorLookup ref 在册判定注入面（装配层接组件对象读面/supplyChain 在账面）。
// ok=false=查无对象。
type ExecutorLookup func(ref string) (ok bool, detail string)

// ResolveExecutorRef fail-closed 解析：形态合法且 lookup 命中=通过；形态非法或查无对象
// =显式错误（留待装——不静默回落旧形态）。
func ResolveExecutorRef(ref string, lookup ExecutorLookup) error {
	scope, name, err := ParseExecutorRef(ref)
	if err != nil {
		return err
	}
	if lookup == nil {
		return fmt.Errorf("executor ref %s%s/%s 未接在册解析器（装配层注入后 fail-closed 判定）", ExecutorRefPrefix, scope, name)
	}
	if ok, detail := lookup(ref); !ok {
		if detail == "" {
			detail = "供给端无此组件对象"
		}
		return fmt.Errorf("executor ref %s%s/%s 查无对象（%s）——fail-closed 留待装（component-install 落位后重试）",
			ExecutorRefPrefix, scope, name, detail)
	}
	return nil
}

// ExecutorRefsOf 节点投影集里的全部 ref 形态（去重排序——preflight 逐项判定的输入面）。
func ExecutorRefsOf(nodes []NodeView) []string {
	seen := map[string]bool{}
	for _, n := range nodes {
		if n.ExecutorRef != "" {
			seen[n.ExecutorRef] = true
		}
	}
	out := make([]string, 0, len(seen))
	for r := range seen {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// SupplyChainItem 供给链一行：组件依赖 + 版本 pin。
type SupplyChainItem struct {
	Component string `json:"component" yaml:"component"`
	Pin       string `json:"pin,omitempty" yaml:"pin,omitempty"`
}

// SupplyChainOfSpec spec.supplyChain 段解析（缺省/类型不符=空集，不报错——形态问题由
// ValidateSupplyChain 负责）。
func SupplyChainOfSpec(spec map[string]any) []SupplyChainItem {
	if spec == nil {
		return nil
	}
	raw, ok := spec[schemelib.WorkflowFieldSupplyChain]
	if !ok || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]SupplyChainItem, 0, len(list))
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		str := func(k string) string {
			v, _ := m[k].(string)
			return strings.TrimSpace(v)
		}
		out = append(out, SupplyChainItem{Component: str("component"), Pin: str("pin")})
	}
	return out
}

// ValidateSupplyChain 供给链形态准入（纯函数；聚合错误——写路径 400 直达作者）。
func ValidateSupplyChain(items []SupplyChainItem) error {
	var errs []string
	seen := map[string]bool{}
	for i, it := range items {
		if it.Component == "" {
			errs = append(errs, fmt.Sprintf("supplyChain[%d] 缺 component（供给端组件名，如 connectops-codex）", i))
			continue
		}
		if seen[it.Component] {
			errs = append(errs, fmt.Sprintf("supplyChain[%d] 组件 %s 重复声明", i, it.Component))
		}
		seen[it.Component] = true
		if it.Pin != "" {
			if _, err := parsePinConstraint(it.Pin); err != nil {
				errs = append(errs, fmt.Sprintf("supplyChain[%d] %s pin=%q 不可解析: %v", i, it.Component, it.Pin, err))
			}
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("supplyChain 形态不合法（%d 项）：%s", len(errs), strings.Join(errs, "；"))
}

// SupplyChainResolver 供给链在账判定注入面（装配层接 market 索引缓存/安装登记表）。
// ok=false=组件不在账或版本不满足；detail=人读原因。
type SupplyChainResolver func(component, pin string) (ok bool, detail string)

// SupplyChainGaps 供给链未满足清单（Apply 前 preflight 消费面）：
//   - resolver 缺席=空集+提示词（不误杀——形态校验仍是权威闸）；
//   - 组件不在账/版本不满足=逐项 gap 词（依赖满足才放行 Apply）。
func SupplyChainGaps(items []SupplyChainItem, resolve SupplyChainResolver) (gaps []string, advisory []string) {
	if resolve == nil {
		for _, it := range items {
			advisory = append(advisory, fmt.Sprintf("supplyChain %s 未接在账解析器（不阻塞——装配层注入后按 pin 判定）", it.Component))
		}
		return nil, advisory
	}
	for _, it := range items {
		if ok, detail := resolve(it.Component, it.Pin); !ok {
			if detail == "" {
				detail = "组件不在账或版本不满足 pin"
			}
			gaps = append(gaps, fmt.Sprintf("supplyChain %s（pin=%s）未满足：%s——component-install 落位或调 pin 后重试 Apply",
				it.Component, pinWord(it.Pin), detail))
		}
	}
	return gaps, nil
}

// pinWord pin 人读词（空=任意版本）。
func pinWord(pin string) string {
	if strings.TrimSpace(pin) == "" {
		return "*"
	}
	return pin
}

// parsePinConstraint pin 形态：semver 精确（v0.1.0 / 0.1.0）或约束词（>=v0.1、>1、=v2）。
// 复用 scheme 版本段解析词域（数字段比较；空/`*`=任意）。
func parsePinConstraint(pin string) (string, error) {
	p := strings.TrimSpace(pin)
	if p == "" || p == "*" {
		return "", nil
	}
	for _, op := range []string{">=", "<=", "==", ">", "<", "="} {
		p = strings.TrimPrefix(p, op)
	}
	p = strings.TrimPrefix(p, "v")
	if p == "" {
		return "", fmt.Errorf("pin 缺版本段")
	}
	for _, seg := range strings.Split(p, ".") {
		if seg == "" {
			return "", fmt.Errorf("pin 版本段空")
		}
		for _, ch := range seg {
			if ch < '0' || ch > '9' {
				return "", fmt.Errorf("pin 版本段 %q 含非数字字符", seg)
			}
		}
	}
	return pin, nil
}

// PlanItemPair plan-item 成对形态投影（{doc, scheme}——成对写入成对 verify）。
type PlanItemPair struct {
	Doc    string `json:"doc" yaml:"doc"`       // 设计文档 diff/正文
	Scheme string `json:"scheme" yaml:"scheme"` // scheme diff/正文
}

// PlanPairOf 解析 plan-item 成对声明（缺省=零值零声明）。
func PlanPairOf(spec map[string]any) PlanItemPair {
	if spec == nil {
		return PlanItemPair{}
	}
	raw, ok := spec[schemelib.WorkflowFieldPlanItem].(map[string]any)
	if !ok {
		return PlanItemPair{}
	}
	str := func(k string) string {
		v, _ := raw[k].(string)
		return strings.TrimSpace(v)
	}
	return PlanItemPair{Doc: str("doc"), Scheme: str("scheme")}
}

// PairJudge doc/scheme 一致性判定注入面（缺省判据=两侧同非空——结构面；语义面由装配层
// 接 judge agent：doc 声明的变更点必须能在 scheme diff 里找到对应物，反之亦然）。
type PairJudge func(doc, scheme string) (consistent bool, reason string)

// VerifyPlanPair 成对校验（R-ENG-22 律一/律三）：
//   - 双缺=零声明（不成对也不成单——放行）；
//   - 半对（只有 doc 或只有 scheme）=拒绝——分链写入正是被收口的泄漏面；
//   - 全对=PairJudge 判定（nil=结构面缺省通过）。
func VerifyPlanPair(p PlanItemPair, judge PairJudge) error {
	hasDoc, hasScheme := p.Doc != "", p.Scheme != ""
	switch {
	case !hasDoc && !hasScheme:
		return nil
	case hasDoc && !hasScheme:
		return fmt.Errorf("plan-item 只有 doc 缺 scheme——成对形态要求 {doc, scheme} 同批写入同批 verify（R-ENG-22 律一）")
	case !hasDoc && hasScheme:
		return fmt.Errorf("plan-item 只有 scheme 缺 doc——成对形态要求 {doc, scheme} 同批写入同批 verify（R-ENG-22 律一）")
	}
	if judge == nil {
		return nil
	}
	if ok, reason := judge(p.Doc, p.Scheme); !ok {
		return fmt.Errorf("plan-item doc/scheme 一致性校验未过：%s（R-ENG-22 律三——doc 声明与 scheme 语义一致）", reason)
	}
	return nil
}

// ExecutorRefOfSpec 从 workflow 对象 spec map 取节点 ref 形态清单（apply 面消费：
// 用 DocsSpecs 同源 YAML 解析节点投影，抽 ExecutorRef）。解析失败=空集（形态错误由
// scheme 写路径权威闸把守；此处防御性零投影）。
func ExecutorRefOfSpec(raw []byte) []string {
	var doc struct {
		Spec struct {
			Phases []yaml.Node `yaml:"phases"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	var nodes []NodeView
	for _, pn := range doc.Spec.Phases {
		if nv, ok := parsePhaseNode(pn); ok {
			nodes = append(nodes, nv)
		}
	}
	return ExecutorRefsOf(nodes)
}
