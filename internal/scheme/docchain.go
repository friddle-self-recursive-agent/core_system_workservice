// docchain.go —— bundle 入口五上游指针的 docChain 判定原语（R-TYPE-4，scheme v2.1 P1「链路先行」）。
//
// 设计依据：concepts/scheme.md §5 规则 9 / rule/rule_type.md R-TYPE-4（本仓）。
// 形态：core://<path>=core_system 仓路径；self://<path>=同 docsRoot 相对路径（五指针全可选，
// 缺席≠断裂）。判定纯机械：逐指针声明原文 → 目标路径映射 → 在场性；任一指针声明了但查无
// 对象=链断裂。判不准的不判：形态不识别/对应根缺席=不判断裂（诚实降级，不臆造缺口）。
//
// 本文件只做判定原语（零 docsRoot 零 walk 零 lint 语义）；应用点=repository.LintDocChain
// （存量面警告闸）与 contextidx.Index.DocChain（索引面/API 面）——同一原语，零双实现漂移。
package scheme

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 上游链 role 词表（展示/投影序=concept→define→scheme_doc→validate→template）。
const (
	ChainRoleConcept  = "concept"
	ChainRoleDefine   = "define"
	ChainRoleSchemeDc = "scheme_doc"
	ChainRoleValidate = "validate"
	ChainRoleTemplate = "template"
)

// chainFields role→spec 字段（固定序——投影确定性）。
var chainFields = []struct{ Role, Field string }{
	{ChainRoleConcept, schemelib.SchemeFieldConceptRef},
	{ChainRoleDefine, schemelib.SchemeFieldDefineRef},
	{ChainRoleSchemeDc, schemelib.SchemeFieldDocRef},
	{ChainRoleValidate, schemelib.SchemeFieldValidateRef},
	{ChainRoleTemplate, schemelib.SchemeFieldTemplateRef},
}

// ChainPointersOf 从 Scheme 对象 spec 声明原文抽取五上游指针（role→声明原文；
// 缺席字段不入表——缺席≠断裂，不臆造缺口）。
func ChainPointersOf(spec map[string]any) map[string]string {
	if len(spec) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, cf := range chainFields {
		if v, ok := spec[cf.Field].(string); ok && strings.TrimSpace(v) != "" {
			out[cf.Role] = strings.TrimSpace(v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ChainRoots 形态→文件系统映射根（CoreRepoRoot=core:// 的 core_system 仓根；
// DocsRoot=self:// 的 docsRoot）。缺席根=该形态判不了（不判断裂）。
type ChainRoots struct {
	CoreRepoRoot string
	DocsRoot     string
}

// ResolveChainPointer 指针声明原文 → 目标路径（ok=false=形态不识别或对应根缺席——判不了）。
func ResolveChainPointer(pointer string, roots ChainRoots) (string, bool) {
	p := strings.TrimSpace(pointer)
	switch {
	case strings.HasPrefix(p, "core://"):
		if strings.TrimSpace(roots.CoreRepoRoot) == "" {
			return "", false
		}
		rel := strings.TrimPrefix(p, "core://")
		if !safeChainRel(rel) {
			return "", false
		}
		return filepath.Join(roots.CoreRepoRoot, filepath.FromSlash(rel)), true
	case strings.HasPrefix(p, "self://"):
		if strings.TrimSpace(roots.DocsRoot) == "" {
			return "", false
		}
		rel := strings.TrimPrefix(p, "self://")
		if !safeChainRel(rel) {
			return "", false
		}
		return filepath.Join(roots.DocsRoot, filepath.FromSlash(rel)), true
	}
	return "", false // 形态不识别=判不了（诚实降级不猜）
}

// safeChainRel 相对路径合法性（拒绝绝对路径/.. 穿越——指针只指仓内文件）。
func safeChainRel(rel string) bool {
	rel = strings.TrimSpace(rel)
	if rel == "" || strings.HasPrefix(rel, "/") {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

// ChainLink 单上游指针解析行（P1 警告态投影；Broken=声明了但查无=链断裂）。
type ChainLink struct {
	Role     string `json:"role"`              // concept|define|scheme_doc|validate|template
	Field    string `json:"field"`             // spec 字段名（conceptRef 等）
	Pointer  string `json:"pointer,omitempty"` // 声明原文（缺席=空）
	Declared bool   `json:"declared"`          // 指针是否声明（缺席≠断裂）
	Present  bool   `json:"present,omitempty"` // 目标在场（文件/对象查到）
	Target   string `json:"target,omitempty"`  // 解析到的路径（可解析时）
	Broken   bool   `json:"broken,omitempty"`  // 链断裂（声明了但查无）
	Note     string `json:"note,omitempty"`    // 判不了时的诚实注记（根缺席/形态不识别）
}

// ChainReport 单 kind 的上游链报告（Bundle=声明所在 Scheme bundle 标识——bundle 路径/键）。
type ChainReport struct {
	Kind     string      `json:"kind"`
	Bundle   string      `json:"bundle,omitempty"`
	Declared bool        `json:"declared"`         // 五指针至少一者在册
	Links    []ChainLink `json:"links"`            // 五行固定序（缺席行 Declared=false）
	Broken   []ChainLink `json:"broken,omitempty"` // 断裂子集（P1 警告面——不阻断）
}

// DocChain 判定原语：bundle 的五指针逐条解析（refs=ChainPointersOf 的产物；stat 注入测试用，
// nil=os.Stat）。返回报告恒带五行固定序——缺席指针行 Declared=false（缺席≠断裂不亮红）。
func DocChain(kind, bundle string, refs map[string]string, roots ChainRoots, stat func(string) (os.FileInfo, error)) ChainReport {
	if stat == nil {
		stat = os.Stat
	}
	rep := ChainReport{Kind: kind, Bundle: bundle, Links: make([]ChainLink, 0, len(chainFields))}
	for _, cf := range chainFields {
		link := ChainLink{Role: cf.Role, Field: cf.Field}
		ptr, ok := refs[cf.Role]
		if !ok {
			rep.Links = append(rep.Links, link) // 缺席行：Declared=false，零断裂判定
			continue
		}
		link.Declared = true
		link.Pointer = ptr
		if target, resolvable := ResolveChainPointer(ptr, roots); resolvable {
			link.Target = target
			if fi, err := stat(target); err == nil && !fi.IsDir() {
				link.Present = true
			} else {
				link.Broken = true // 声明了但查无=链断裂（显式不静默）
			}
		} else {
			link.Note = "目标形态不可解析或对应根缺席——判不了（诚实降级）"
		}
		rep.Links = append(rep.Links, link)
	}
	for _, l := range rep.Links {
		if l.Declared {
			rep.Declared = true
		}
		if l.Broken {
			rep.Broken = append(rep.Broken, l)
		}
	}
	return rep
}

// BundleChainBundleKinds bundle spec.kinds[].kind 名清单（DocChain 调用方定位 bundle 用——
// 从 Scheme 对象声明原文抽；畸形条目跳过）。
func BundleChainBundleKinds(spec map[string]any) []string {
	raw, ok := spec[schemelib.SchemeFieldKinds].([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if k, ok := m[schemelib.EnvelopeFieldKind].(string); ok && strings.TrimSpace(k) != "" {
			out = append(out, strings.TrimSpace(k))
		}
	}
	sort.Strings(out)
	return out
}
