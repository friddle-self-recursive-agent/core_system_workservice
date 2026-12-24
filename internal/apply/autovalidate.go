// autovalidate.go —— apply 创建/更新后的内置 scheme validate 自动执行面（2026-12-17 用户令）：
//
//	「workflow 创建等 scheme 创建，默认调一次内置的 scheme validate 工具（假如有 validate 定义）。
//	 不管是 chat session 还是 agent session，才给 proposal。」
//	「chat 中开关这个；页面中 apply 这个也是 scheme 可配置的。」
//
// 语义：
//   - validate 定义 = ①builtin 声明面（kind 注册的 spec 规则非空——R-TYPE「声明即规则，有规则即有
//     checker」）或 ②设计仓 validate/<kind>.md（kind 专属 validate 定义文档，约定形态优先级最高）。
//     两处皆缺 = 该 kind 无 validate 定义（inventory 面 honesty 报告，见 ValidateDefInventory）。
//   - 有定义 → 对象入库（create/update）后自动跑一次内置 validate 工具（=admission 同源三件套：
//     scheme.ValidateDoc 结构校验 + specSemantics 声明语义 + docrepo.Lint 出版面）——**报告模式**
//     （准入已在写前拦过违规，此处复核 + 收集非阻断发现，绝不默认通过）。
//   - pass/零发现=纯日志留痕零提案（2026-12-17 用户令「scheme validate 不是权限审批」——
//     validate 全过不是审批事项）；fail 才落 **修复工单 Proposal**（status=submitted，proposer=
//     builtin:scheme-validate 经 watcher 信任通道直通自动批准+派单受理=**内部循环修复**，
//     不占人审队列；病根在 scheme/validate 文件本身时由修复链另行发起对应修改提案走人审）。
//
// 开关（三态合成）：
//   - scheme 配置面（scheme 可配置）：runtime.apply.autoValidate（缺省 true）与
//     runtime.apply.autoValidateProposal（缺省 true）；
//   - 请求覆盖：Options.AutoValidate（*bool；非 nil 即覆盖 scheme 缺省——chat/页面开关接口）；
//   - 引擎自写抑制：kind∈{Proposal, DocumentDiff}（防自激环——validate 报告本身不再触发 validate）。
//
// 红线：本面零新写路径——报告 Proposal 走 apply.Engine 同一三步闸门（rule 2）；失败不阻断
// 原对象入库（validate 是事后报告面，不是第二准入闸）。
package apply

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 引擎自写抑制集：这些 kind 的入库本身是报告/判分产物，不再触发 validate 报告（防自激环）。
var autoValidateSkipKinds = map[string]bool{
	schemelib.KindProposal:     true,
	schemelib.KindDocumentDiff: true,
}

// autoValidateCfgOf scheme 配置面读数（runtime.apply.*；缺席/解析失败=缺省 true/true——
// 「scheme 可配置」的缺省面；RuntimeMap nil-safe）。
func autoValidateCfgOf(s *scheme.Scheme) (enabled, proposal bool) {
	enabled, proposal = true, true
	if s == nil {
		return
	}
	rt := s.Spec.Runtime
	if rt == nil {
		return
	}
	applyCfg, _ := rt["apply"].(map[string]any)
	if applyCfg == nil {
		return
	}
	if v, ok := applyCfg["autoValidate"].(bool); ok {
		enabled = v
	}
	if v, ok := applyCfg["autoValidateProposal"].(bool); ok {
		proposal = v
	}
	return
}

// validateDefOf 该 kind 的 validate 定义判定：
//   - builtin：注册 spec 规则非空（R-TYPE checker 源）；
//   - design：设计仓 validate/<kind>.md 在册（DesignLister nil=设计面缺席只看 builtin）。
func validateDefOf(k *scheme.Kind, list DesignLister, kind string) (builtin, designDoc, has bool) {
	builtin = k != nil && len(k.Spec) > 0
	if list != nil {
		if files, err := list.List(); err == nil {
			for _, f := range files {
				if strings.EqualFold(f.Path, "validate/"+kind+".md") {
					designDoc = true
					break
				}
			}
		}
	}
	return builtin, designDoc, builtin || designDoc
}

// validateFinding 单条 validate 发现（非阻断——报告面词汇）。
type validateFinding struct {
	Check string `yaml:"check"` // 检查形态（lint|spec|semantics）
	Rule  string `yaml:"rule,omitempty"`
	Line  int    `yaml:"line,omitempty"`
	Text  string `yaml:"text"`
}

// builtinValidateRun 内置 validate 工具执行（报告模式——与 admit 同源三件套，绝不默认通过：
// 每件检查器真实执行，发现逐条入账；全过=verdict pass 但报告照落）。
func (e *Engine) builtinValidateRun(o *repository.Object, content []byte) (verdict string, findings []validateFinding) {
	findings = []validateFinding{}
	verdict = "pass"
	k, err := e.Sch.Lookup(o.Kind)
	if err != nil {
		return "error", append(findings, validateFinding{Check: schemelib.EnvelopeFieldSpec, Text: truncateFinding(err.Error())})
	}
	// ① spec 结构（R-TYPE）。
	if err := scheme.ValidateDoc(k, content); err != nil {
		verdict = "fail"
		findings = append(findings, validateFinding{Check: schemelib.EnvelopeFieldSpec, Text: truncateFinding(err.Error())})
	}
	// ② 声明语义（注册制——缺席 kind 零翻转）。
	e.specSemanticsMu.RLock()
	vf := e.SpecSemantics[o.Kind]
	e.specSemanticsMu.RUnlock()
	if vf != nil {
		if err := vf(content); err != nil {
			verdict = "fail"
			findings = append(findings, validateFinding{Check: "semantics", Text: truncateFinding(err.Error())})
		}
	}
	// ③ 出版面 lint（R-PUB-1——Scheme/Proposal 在 admit 是硬闸，其余 kind=非阻断发现）。
	for _, v := range docrepo.Lint(content) {
		findings = append(findings, validateFinding{Check: "lint", Rule: v.Rule, Line: v.Line, Text: truncateFinding(v.Text)})
		if o.Kind == schemelib.KindScheme || o.Kind == schemelib.KindProposal {
			verdict = "fail"
		}
	}
	return verdict, findings
}

func truncateFinding(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

// AutoValidateAfterApply 入库后的自动 validate 钩子（Apply/ApplyDraft 成功路径调用；
// noop/dry-run 不进）。返回 whether 报告 Proposal 已入库（失败仅留日志不阻断原对象）。
func (e *Engine) AutoValidateAfterApply(ctx context.Context, o *repository.Object, rv int64, action string, opt Options) bool {
	if o == nil || action == "noop" {
		return false
	}
	if autoValidateSkipKinds[o.Kind] {
		return false
	}
	if opt.AutoValidate != nil && !*opt.AutoValidate {
		return false // 请求级关闭（chat/页面开关）
	}
	enabled, proposalEnabled := autoValidateCfgOf(e.Sch)
	if !enabled {
		return false
	}
	k, err := e.Sch.Lookup(o.Kind)
	if err != nil {
		return false
	}
	builtin, designDoc, has := validateDefOf(&k, e.DesignDocs, o.Kind)
	if !has {
		return false // 无 validate 定义——诚实缺席（inventory 面可见）
	}
	verdict, findings := e.builtinValidateRun(o, o.Content)
	log.Printf("cored: auto-validate: %s/%s/%s rv=%d verdict=%s findings=%d (builtin=%v design=%v)",
		o.Kind, o.Scope, o.Name, rv, verdict, len(findings), builtin, designDoc)
	if len(findings) == 0 {
		// 2026-12-17 用户令：pass/零发现=纯日志留痕，**零提案**——validate 全过不是审批事项，
		// 不进权限审批队列（此前「仅作报告归档」的 pass 提案卡=纯噪音，已退役）。
		return false
	}
	if !proposalEnabled {
		return false
	}
	return e.emitValidateProposal(ctx, o, rv, verdict, findings)
}

// emitValidateProposal validate fail 工单落 Proposal（status=submitted——watcher 信任通道：
// proposer=builtin:scheme-validate 直通自动批准+派单受理=**内部循环修复**，不占人审队列；
// 修复链修完 apply 闭环；若病根在 scheme/validate 文件本身，由修复链另行发起对应修改提案走人审）。
func (e *Engine) emitValidateProposal(ctx context.Context, o *repository.Object, rv int64, verdict string, findings []validateFinding) bool {
	name := fmt.Sprintf("validate-fix-%s-%s-%s-%d",
		strings.ToLower(o.Kind), o.Scope, slugAutoValidateName(o.Name), rv)
	var b strings.Builder
	b.WriteString("apiVersion: core/v1\nkind: Proposal\nmetadata:\n  name: " + name + "\n  scope: global\n  labels: {core/origin: workflow-engine}\nspec:\n")
	b.WriteString("  title: \"scheme validate 修复工单：" + o.Kind + "/" + o.Name + " rv" + fmt.Sprint(rv) + " 发现 " + fmt.Sprint(len(findings)) + " 条\"\n")
	b.WriteString("  summary: \"内置 scheme validate 发现问题（apply 入库后自动一跑）——被审对象 " +
		o.Kind + "/" + o.Scope + "/" + o.Name + "。本单走内部循环修复：修完 apply 闭环，不进人审；" +
		"若病根在 scheme 定义或 validate 文件本身，另行发起对应修改提案。\"\n")
	b.WriteString("  acceptance:\n")
	b.WriteString("    - \"逐条修复发现并重跑 validate 全过；误报的查明病根（scheme 不支持/validate 文件错）并发起对应修改提案\"\n")
	b.WriteString("  impact: \"非阻断修复面（validate 不回滚已入库对象）；修复不改动原对象意图\"\n")
	b.WriteString("  priority: low\n")
	b.WriteString("  proposer: \"builtin:scheme-validate\"\n")
	b.WriteString("  status: submitted\n")
	b.WriteString("  submittedAt: \"" + time.Now().UTC().Format("2006-01-02T15:04:05Z") + "\"\n")
	b.WriteString("  findings:\n")
	for _, f := range findings {
		b.WriteString("    - {check: " + quoteAutoValidate(f.Check) + ", text: " + quoteAutoValidate(f.Text) + "}\n")
	}
	obj := &repository.Object{Kind: schemelib.KindProposal, Scope: "global", Name: name, Content: []byte(b.String())}
	res, err := e.Apply(ctx, obj, Options{FieldManager: "builtin:scheme-validate", ReasonRef: "autovalidate:" + objKeyAutoValidate(o)})
	if err != nil {
		log.Printf("cored: auto-validate: 报告 Proposal 入库失败（%s）: %v", name, err)
		return false
	}
	log.Printf("cored: auto-validate: 报告 Proposal 已入库 %s rv=%d", name, res.RV)
	return true
}

// ───────────────────────── 小工具（本文件局部形态）────────────────────────────────

func objKeyAutoValidate(o *repository.Object) string {
	return fmt.Sprintf("%s/%s/%s", o.Kind, o.Scope, o.Name)
}

func slugAutoValidateName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "obj"
	}
	if len(out) > 60 {
		out = strings.Trim(out[:60], "-")
	}
	return out
}

func quoteAutoValidate(s string) string {
	return "\"" + strings.ReplaceAll(strings.ReplaceAll(s, "\\", "\\\\"), "\"", "\\\"") + "\""
}
