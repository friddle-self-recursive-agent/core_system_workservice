// Package docalign plans changes to one system's committed design documents.
// It has no storage or model access. All defaults come from RuleScheme.
package docalign

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const Name = "system_doc_scheme"

var Rules = []string{"boundary", "consistency", "concise", "noHistory", "noVerdicts", "complete", "tags"}
var systemID = regexp.MustCompile(`^[a-z0-9]([a-z0-9_.-]*[a-z0-9])?$`)
var typeID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
var fileName = regexp.MustCompile(`^[A-Za-z0-9一-鿿][A-Za-z0-9_.一-鿿-]*\.md$`)

func ValidSystem(s string) bool {
	return s != "global" && s != "builtin" && systemID.MatchString(s) && !strings.Contains(s, "..")
}

type Scheme struct {
	Instructions string        `yaml:"instructions,omitempty" json:"instructions,omitempty"`
	Inherit      bool          `yaml:"inherit,omitempty" json:"inherit,omitempty"`
	Rules        []string      `yaml:"rules,omitempty" json:"rules"`
	Types        []Requirement `yaml:"types,omitempty" json:"types"`
}

const (
	RoleRule      = "rule"
	RoleReference = "reference"
	RoleAuxiliary = "auxiliary"
)

func ValidRole(role string) bool {
	switch role {
	case RoleRule, RoleReference, RoleAuxiliary:
		return true
	}
	return false
}

type Requirement struct {
	Sources  []string `yaml:"sources,omitempty" json:"sources,omitempty"`
	Coverage string   `yaml:"coverage,omitempty" json:"coverage,omitempty"`
	Type     string   `yaml:"type" json:"type"`
	File     string   `yaml:"file" json:"file"`
	Title    string   `yaml:"title" json:"title"`
	Role     string   `yaml:"role,omitempty" json:"role,omitempty"`
	Required bool     `yaml:"required" json:"required"`
	Boundary string   `yaml:"boundary" json:"boundary"`
	Checks   []string `yaml:"checks" json:"checks"`
	Tags     []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Related  []string `yaml:"related,omitempty" json:"related,omitempty"`
}

// EffectiveRole preserves the original meaning of legacy declarations:
// required documents are rules, the rest are reference material.
func (r Requirement) EffectiveRole() string {
	if r.Role != "" {
		return r.Role
	}
	if r.Required {
		return RoleRule
	}
	return RoleReference
}

func (s Scheme) Has(rule string) bool { return slices.Contains(s.Rules, rule) }

func (s Scheme) Validate(scope string) error {
	if scope != "global" && !ValidSystem(scope) {
		return fmt.Errorf("文档规则需使用系统或 global 作用域")
	}
	if strings.ContainsRune(s.Instructions, '\x00') {
		return fmt.Errorf("文档规则正文含无效字符")
	}
	if s.Inherit {
		if scope == "global" || s.Instructions != "" || len(s.Rules)+len(s.Types) > 0 {
			return fmt.Errorf("仅项目可单独声明 inherit")
		}
		return nil
	}
	if len(s.Types) == 0 {
		return fmt.Errorf("请声明文档类型")
	}
	for i, r := range s.Rules {
		if !slices.Contains(Rules, r) || slices.Contains(s.Rules[:i], r) {
			return fmt.Errorf("未知或重复的文档规则 %q", r)
		}
	}
	names, files := map[string]bool{}, map[string]bool{}
	for _, t := range s.Types {
		name, file := strings.ToLower(t.Type), strings.ToLower(t.File)
		if !typeID.MatchString(t.Type) || names[name] || !fileName.MatchString(t.File) || files[file] {
			return fmt.Errorf("文档类型或文件名无效或重复 %q / %q", t.Type, t.File)
		}
		names[name], files[file] = true, true
		if t.Role != "" && !ValidRole(t.Role) {
			return fmt.Errorf("%s 的角色无效 %q（rule|reference|auxiliary）", t.Type, t.Role)
		}
		if t.Required && t.EffectiveRole() != RoleRule {
			return fmt.Errorf("%s 为参考或辅助类型，不能声明为必需", t.Type)
		}
		if len(t.Checks) == 0 {
			return fmt.Errorf("%s 缺少检查要点", t.Type)
		}
		for _, v := range append([]string{t.Title, t.Boundary}, t.Checks...) {
			if strings.TrimSpace(v) == "" || strings.ContainsAny(v, "\n\r\x00") {
				return fmt.Errorf("%s 的标题、边界和检查要点应为非空单行", t.Type)
			}
		}
		if t.Coverage != "" && (!strings.Contains(t.Coverage, "{topic}") || strings.ContainsAny(t.Coverage, "\n\r\x00")) {
			return fmt.Errorf("%s 的 coverage 应包含 {topic} 且为单行", t.Type)
		}
		for i, source := range t.Sources {
			if !fileName.MatchString(source) || strings.EqualFold(source, t.File) || slices.Contains(t.Sources[:i], source) {
				return fmt.Errorf("%s 补充依据无效或重复 %q", t.Type, source)
			}
		}
		for i, tag := range t.Tags {
			if strings.TrimSpace(tag) != tag || tag == "" || strings.ContainsAny(tag, "\n\r\x00") || strings.HasPrefix(tag, "system:") || strings.HasPrefix(tag, "doc:") || strings.HasSuffix(tag, ":") || slices.Contains(t.Tags[:i], tag) {
				return fmt.Errorf("%s 标签无效或重复 %q", t.Type, tag)
			}
		}
	}
	for _, t := range s.Types {
		for i, r := range t.Related {
			if r == t.Type || slices.Contains(t.Related[:i], r) || !slices.ContainsFunc(s.Types, func(v Requirement) bool { return v.Type == r }) {
				return fmt.Errorf("%s 关联的类型无效或重复 %q", t.Type, r)
			}
		}
	}
	return nil
}
