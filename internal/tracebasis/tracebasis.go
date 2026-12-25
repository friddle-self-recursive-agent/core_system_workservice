// Package tracebasis —— #189 设计追踪 ref 写回通路的共享声明基线（单点真相）。
//
// 根因（issue #189）：trace 双端结构在引擎里（contextidx trace.go 1:N 聚合）但业务侧
// 从没声明过一例——「设计最终是不是 ref……这个 ref 为空啊」。声明来源（issue/设计文档/
// 入库路径）明明存在，却没人写、无处写、写了也只在文本注释里。
//
// 本包把「声明什么、指向谁」收敛为一处：
//   - VerifyDoc（VLM 验收报告）入库形态：verifies=<原 issue Repository/<repo>#<n> +
//     检查单锚 rule/rule_ux.md@rv（sections=R-UX 条款）——与 verify-vlm-report.md 词表同构；
//   - builtin workflow 的设计锚（据可查：workflow.md §1/§9c、verify-vlm-frontend.md
//     issue #69、rule_doc.md R-DOC-9）——/v1/workflows 行 trace 基线与声明文件 #trace 段
//     同源（声明权威面=声明文件，本包=据可查常量投影）；
//   - TraceDeclYAML=入库 frontmatter 的 metadata.trace 片段（contextidx traceIn 可解析形态）。
//
// 全仓唯一声明词表：改形态只动本文件；contextidx 解析面/前端空态形态均以常量对账。
package tracebasis

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 设计源锚（据可查——core_design 仓内路径形态；trace 声明权威面=声明文件 #trace 段）。
const (
	// DesignRepo 设计声明仓（kind=Doc scope=design/<repo> 索引形态同源）。
	DesignRepo = "core_design"
	// ChecklistRef VLM 验收检查单锚（surfaceverify.VLMChecklistRef 同源单点——防双源漂移）。
	ChecklistRef = "rule/rule_ux.md"
	// TraceDoc 规则文档（concepts/doc.md trace 形态表）。
	TraceDoc = "concepts/doc.md"
	// VLMRuleDoc VLM 检查单规则文档（verify-vlm-frontend.md 归属规则）。
	VLMRuleDoc = "systems/builtin/developer-system/verify-vlm-frontend.md"
	// VLMReportDoc 验收报告词表文档（verify-vlm-report.md）。
	VLMReportDoc = "systems/builtin/developer-system/verify-vlm-report.md"
	// BuiltinDoc 内置基座与声明 workflow 权威章（workflow.md §1/§9c/§9c.1/§9c.2+修正案）。
	BuiltinDoc = "concepts/workflow.md"
	// BuiltinIssue 内置基座与声明 workflow 的归属 issue（workflow.md §1/§9c 原裁决批）。
	BuiltinIssue = 69
	// TraceRuleIssue trace 形态表落地 issue（concepts/doc.md trace 形态表批）。
	TraceRuleIssue = 189
	// VerifyDocScope / VerifyDocName VerifyDoc 入库形态（verify-vlm-report.md 同形态——
	// name=acceptance-run<N>，run 卡「验收报告」链接同锚）。
	VerifyDocScope = "global"
	VerifyDocName  = "acceptance-run"
)

// VLMChecklistSections 检查单条款（surfaceverify.VLMChecklistIDs 同源——验收报告
// trace.sections 与规则条目对账）。
var VLMChecklistSections = []string{"R-UX-3", "R-UX-4", "R-UX-11", "R-UX-12"}

// builtinDecl builtin workflow 单源声明表（#397 律一/律二收敛：清单判定面与设计锚
// 同一张表——加名即同时进白名单与锚投影，杜绝「三份清单互不一致」复发。声明权威面
// 仍是 scheme spec.runtime.workflows.builtin（workflows_face 以其为唯一权威，本表仅
// 代码回退基线）；不在册名=零声明不投影不编造——声明无实体（律一反向违规）由
// workflows_face 对账行如实暴露，此处不发明条目）。
var builtinDecl = map[string]TraceRefDecl{
	"agent-release":              {Doc: BuiltinDoc, Rev: strconv.Itoa(BuiltinIssue), Sections: []string{"§9c"}}, // §9c 平台级声明 workflow 章
	"gh-issue-trigger":           {Doc: BuiltinDoc, Rev: strconv.Itoa(BuiltinIssue), Sections: []string{"§9c"}},
	"core-system-developer-loop": {Doc: BuiltinDoc, Rev: strconv.Itoa(BuiltinIssue), Sections: []string{"§1"}}, // §1 双内置基座章
	"install-task":               {Doc: BuiltinDoc, Rev: strconv.Itoa(BuiltinIssue), Sections: []string{"§1"}},
	"simple-task":                {Doc: BuiltinDoc, Rev: strconv.Itoa(BuiltinIssue), Sections: []string{"§1"}},
}

// BuiltinWorkflows 代码回退基线清单（#397：由 builtinDecl 单表派生——不再是第二份
// 硬编码判定面；运行时权威=scheme 声明，本函数仅供测试 fixture 与无 scheme 面）。
func BuiltinWorkflows() []string {
	out := make([]string, 0, len(builtinDecl))
	for n := range builtinDecl {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// TraceRefDecl trace 声明条目（contextidx.TraceRef 投影同构；Sections/Rev 同槽）。
type TraceRefDecl struct {
	Doc      string
	Sections []string
	Rev      string
}

// Declared 单对象可派生的设计追踪声明投影（verifies=本内容验证的上游锚，
// implements=本内容实现的上游锚；contextidx.Trace 同形态）。
type Declared struct {
	Verifies   []TraceRefDecl
	Implements []TraceRefDecl
}

// Empty 零声明。
func (d Declared) Empty() bool { return len(d.Verifies) == 0 && len(d.Implements) == 0 }

// RuleDocKey 设计文档路径 → Rule 对象键尾段（rule/rule_ux.md → rule-ux；
// 概念/系统文档无对象形态=空）。迁移面只覆盖规则族——文档间互链形态独立演进。
func RuleDocKey(path string) string {
	p := strings.TrimSuffix(strings.TrimSpace(path), ".md")
	if p == "" || !strings.HasPrefix(p, "rule/") {
		return ""
	}
	return strings.ReplaceAll(strings.TrimPrefix(p, "rule/"), "_", "-")
}

// RuleDocRev Rule 对象现 rv。
// scope 试探序与 approvaldiff.loadIssueJudgeBody 对象兜底同口径。
func RuleDocRev(repo repository.Repository, designRef string) string {
	name := RuleDocKey(designRef)
	if name == "" || repo == nil {
		return ""
	}
	for _, scope := range []string{"global", "core_system", "core_design", "core"} {
		o, err := repo.Get(context.Background(), "Rule", scope, name)
		if err == nil && o != nil && o.ResourceVersion > 0 {
			return strconv.FormatInt(o.ResourceVersion, 10)
		}
	}
	return ""
}

// issueRe involved/来源锚尾段 issue 号形态。
var issueRe = regexp.MustCompile(`#(\d+)\s*$`)

// BuiltinWorkflowDeclared builtin workflow 的设计锚声明（读侧基线投影——#397 单源
// builtinDecl 表；不在册名=零声明不编造）。
func BuiltinWorkflowDeclared(name string) Declared {
	if d, ok := builtinDecl[name]; ok {
		return Declared{Verifies: []TraceRefDecl{d}}
	}
	return Declared{}
}

// VerifyDocDeclared VLM 验收报告的 N 端声明（verifies=<原 issue> + 检查单锚@rv；
// rev=检查单对象现 rv，缺席=不写对齐 rv——）。issueRef 空或非
// issue 形态=零声明（不伪造 trace，surfaceverify 非 VLM 分支同口径）。
func VerifyDocDeclared(issueRef, rev string) Declared {
	m := issueRe.FindStringSubmatch(strings.TrimSpace(issueRef))
	if len(m) != 2 {
		return Declared{}
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return Declared{}
	}
	sections := append([]string{}, VLMChecklistSections...)
	out := Declared{Verifies: []TraceRefDecl{
		{Doc: strings.TrimSpace(issueRef)}, // 原 issue 锚（悬空声明由聚合面如实标注）
		{Doc: ChecklistRef, Sections: sections},
	}}
	if s := strings.TrimSpace(rev); s != "" {
		out.Verifies[1].Rev = s
	}
	return out
}

// TraceDeclYAML 入库 frontmatter 的 trace 片段（contextidx traceIn 可解析形态——
// md frontmatter=根级扁平 trace: 键（metadata 区优先只对 yaml scheme 形态生效，
// md 形态 container=root，嵌 metadata.trace 解析不到——ctxFixture 同形态实证）；
// trace.implements/verifies[].{doc,designRev,sections}；对齐 rv 缺席=不写 designRev，
// 零声明=空串（写面不落 trace 段）。
func TraceDeclYAML(d Declared) string {
	if d.Empty() {
		return ""
	}
	var b strings.Builder
	b.WriteString("trace:\n")
	writeRef := func(word string, refs []TraceRefDecl) {
		if len(refs) == 0 {
			return
		}
		b.WriteString("  " + word + ":\n")
		for _, r := range refs {
			b.WriteString("    - doc: " + r.Doc + "\n")
			if r.Rev != "" {
				b.WriteString("      designRev: '" + r.Rev + "'\n")
			}
			if len(r.Sections) > 0 {
				b.WriteString("      sections: [" + strings.Join(quoteYAMLList(r.Sections), ", ") + "]\n")
			}
		}
	}
	writeRef("verifies", d.Verifies)
	writeRef("implements", d.Implements)
	return b.String()
}

// quoteYAMLList YAML flow 序列引号化（R-UX-3 形态含连字符——引号防歧义，裸串亦合法）。
func quoteYAMLList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		out = append(out, "'"+strings.ReplaceAll(s, "'", "''")+"'")
	}
	return out
}

// VerifyDocKey 验收报告对象键（run 号 → global/acceptance-run<N>；与 verify-vlm-report.md
// 入库形态同源——run 卡「验收报告」链接同锚）。
func VerifyDocKey(run int64) (scope, name string) {
	return VerifyDocScope, VerifyDocName + strconv.FormatInt(run, 10)
}

// ───────────── #189 空态可操作化：声明投影面适配（contextidx.DeclareSink）─────────────

// AnchorSink 设计锚声明投影面（contextidx.DeclareSink 适配器）——按对象键给出「可派生的
// 设计锚」清单（据可查形态：verifies/implements + 设计源路径@issue；不在册=零锚不编造）。
// 空态数据源：/v1/trace 三族全空时 Declared 锚清单随行，前端据此画「未声明设计关联——
// [去声明]」预填入口；有声明对象零命中。
type AnchorSink struct{}

// DeclaredTraceAnchors 对象键 → 可派生设计锚形态清单（contextidx.DeclareSink 口面）。
// 覆盖面与写回通路同源：builtin/声明 workflow（设计权威章）、VerifyDoc 验收报告形态
// （acceptance-run<N>——原 issue + 检查单锚）、规则族对象（rule/* → rule/<name>.md 源）。
func (AnchorSink) DeclaredTraceAnchors(kind, scope, name string) []string {
	switch kind {
	case schemelib.KindWorkflow:
		if d := BuiltinWorkflowDeclared(name); !d.Empty() {
			return declaredAnchors(d)
		}
	case "VerifyDoc":
		if strings.HasPrefix(name, VerifyDocName) {
			// run 号回读原 issue 不可得（报告对象无声明=写回通路缺口）——锚=检查单规则
			// （词表权威）；issue 号缺席不编造。
			return []string{"verifies: " + ChecklistRef + "（验收检查单——原 issue 号需补声明）"}
		}
	case "Rule":
		if src := ruleSourceOf(name); src != "" {
			return []string{"implements: " + src}
		}
	}
	return nil
}

// declaredAnchors Declared → 人机可读锚形态清单（写回片段同源形态——verifies/implements
// 前缀 + doc@rev [sections]，前端预填可直接对照 TraceDeclYAML 形态）。
func declaredAnchors(d Declared) []string {
	out := make([]string, 0, len(d.Verifies)+len(d.Implements))
	for _, r := range d.Verifies {
		out = append(out, anchorWord("verifies", r))
	}
	for _, r := range d.Implements {
		out = append(out, anchorWord("implements", r))
	}
	return out
}

func anchorWord(word string, r TraceRefDecl) string {
	s := word + ": " + r.Doc
	if r.Rev != "" {
		s += "@" + r.Rev
	}
	if len(r.Sections) > 0 {
		s += " [" + strings.Join(r.Sections, ",") + "]"
	}
	return s
}

// ruleSourceOf Rule 对象名 → 设计源路径形态（rule-ux → rule/rule_ux.md；仅规则族——
// 概念/系统文档无对象形态不猜。reverse of RuleDocKey 形态表）。
func ruleSourceOf(name string) string {
	n := strings.TrimSpace(name)
	if n == "" || strings.Contains(n, "/") {
		return ""
	}
	if !strings.HasPrefix(n, "rule-") && !strings.HasPrefix(n, "rule_") {
		return ""
	}
	base := strings.TrimPrefix(n, "rule-")
	base = strings.TrimPrefix(base, "rule_")
	if base == "" {
		return ""
	}
	return "rule/rule_" + strings.ReplaceAll(base, "-", "_") + ".md"
}
