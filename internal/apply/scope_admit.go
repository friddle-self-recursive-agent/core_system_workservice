// scope_admit.go —— #170 C1/C2 声明语义准入：Scope 注册表 + (scope,kind) 字段视图绑定。
//
// 闸门口径（apply.md rule 1 的 ③b 扩展，与 scheme.ValidateDoc 同阶段）：
//   - ServiceDesc.spec.scopeRef / spec.domains 的域 namespace 必须在册（未注册=拒绝，
//     不再「任意字符串都过」）；C3 安装翻译器把 system.yaml domains 注册进运行时表。
//   - Agent.spec.eventScopes 每条 pattern 首段必须在册（`business/*`/`devops/**`；
//     `*`/`**`=全局通配放行）。
//   - `(scope,kind)` 有 ScopeBinding 声明时：required[] 字段缺席=admission 拒绝并列出
//     缺字段（BussinessMetrics@business 类闭集同判据）；defaults 缺省值注入缺省字段。
//
// metadata.scope 四层物化词（builtin/global/<system>/<instance>）不在此判——那是「目录即
// scope」的寻址键，不是顶层域 namespace（scope-system.md §2/§8 正交口径）；误判会把存量
// 系统 scope 全部拦死，属半翻转。
package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// ErrScopeForm scope 形态非法（2026-12-03 作用域梳理：scope 是命名空间键，不是存储路径）。
var ErrScopeForm = errors.New("apply: scope 形态不合法")

// ValidateScopeForm scope 形态准入（R-SCOPE-1）。
//
// 允许：`builtin` / `global` / `<system>` / `<system>/<instance>`——四层物化词，scope 即
// 命名空间（scope-system.md §2：「目录即 scope」的寻址键）。
//
// 拒绝两类历史误形（2026-12-03 实测存量）：
//   - 路径形 `systems/<s>`：把 storage 模板路径当 scope 写进了对象（stand-user-system 的
//     connector-ops 全踩过），结果是同一系统对象分居 `stand-user-system` 与
//     `systems/stand-user-system` 两个 scope，按 scope 过滤永远漏。
//   - 前缀拼形 `builtin-<s>`：把「层级」与「名字」拼成一个词（builtin-self-recursive-core），
//     层级信息应该在 scope 第一段，不该长在名字里。
//
// 放行其余形态（不做严格正则）：存量还有 `core_system/default`（下划线）这类在册词，
// 收口只收这两类确定的误形，避免把运行期存量一把拦死（半翻转）。
func ValidateScopeForm(scope string) error {
	sc := strings.TrimSpace(scope)
	if sc == "" {
		return fmt.Errorf("%w: scope 不可为空（写入/读取需显式 scope）", ErrScopeForm)
	}
	if strings.HasPrefix(sc, "systems/") {
		return fmt.Errorf("%w: %q 是存储路径不是 scope——应为系统名 %q（R-SCOPE-1）",
			ErrScopeForm, sc, strings.TrimPrefix(sc, "systems/"))
	}
	if strings.HasPrefix(sc, "builtin-") {
		return fmt.Errorf("%w: %q 是「层级+名字」拼形——层级进 scope 第一段，应为 builtin 或 %q（R-SCOPE-1）",
			ErrScopeForm, sc, strings.TrimPrefix(sc, "builtin-"))
	}
	if strings.Count(sc, "/") > 1 {
		return fmt.Errorf("%w: %q 段数过多——scope 至多 <system>/<instance> 两段（R-SCOPE-1）", ErrScopeForm, sc)
	}
	return nil
}

// specOfRaw 取文档 spec 段——**两种形态都要认**：
//   - 纯 YAML 文档（apiVersion: 开头）：整篇即 YAML；
//   - frontmatter 文档（首行 `---` 包裹）：spec 在两段 `---` 之间，正文在后面（scopeDocBody 会丢前者）。
//
// 不认 frontmatter 会让 requires 这类 spec 级闸门**静默失效**（实证：requires 探针 apply 200 直落）。
func specOfRaw(raw []byte) map[string]any {
	text := strings.TrimLeft(string(raw), " \t\r\n")
	if strings.HasPrefix(text, "---") {
		lines := strings.Split(text, "\n")
		start, end := -1, -1
		for i := 0; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				if start < 0 {
					start = i
					continue
				}
				end = i
				break
			}
		}
		if start >= 0 && end > start {
			var doc map[string]any
			if err := yaml.Unmarshal([]byte(strings.Join(lines[start+1:end], "\n")), &doc); err == nil {
				return specOfDoc(doc)
			}
		}
		return nil
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(text), &doc); err == nil {
		return specOfDoc(doc)
	}
	return nil
}

// specOfDoc 取文档 spec 段（缺=空 map，不造错）。
func specOfDoc(doc map[string]any) map[string]any {
	if sp, ok := doc[schemelib.EnvelopeFieldSpec].(map[string]any); ok {
		return sp
	}
	return nil
}

// admitRequires 依赖声明准入：形态校验 + 宿主探活（level=must 未满足=拒绝并给安装指引）。
// connectOps 的在册判定由装配层注入（Engine.RequiresResolver）——nil=未知只提示不误杀。
func (e *Engine) admitRequires(spec map[string]any) error {
	if spec == nil {
		return nil
	}
	rs := scheme.RequiresOfSpec(spec)
	if len(rs) == 0 {
		return nil
	}
	if err := scheme.ValidateRequires(rs); err != nil {
		return err
	}
	if gaps := scheme.RequireGaps(rs, e.hostProbe()); len(gaps) > 0 {
		return preflichtGapsError(gaps)
	}
	return nil
}

// hostProbe 探活函数装配（RequiresResolver/SecretResolve 注入面透传——#406 auth 型同面）。
func (e *Engine) hostProbe() scheme.HostProbe {
	return scheme.HostProbe{HasOps: e.RequiresResolver, ResolveSecret: e.SecretResolve}
}

// preflichtGapsError 结构化 gap 清单错误词（#406 引导态：每项 gap 携带可执行解决动作
// input-secret/install-cli/bind-connectOps——JSON 段随错误词返回，对话引导态逐项消费；
// 不开启（apply 拒绝），全过才放行）。
func preflichtGapsError(gaps []scheme.RequireGap) error {
	raw, _ := json.Marshal(gaps)
	return fmt.Errorf("requires 未满足（enable preflight %d 项 gap——进入引导态不开启，逐项解决后自动重探）：%s；gaps=%s",
		len(gaps), func() string {
			parts := make([]string, 0, len(gaps))
			for _, g := range gaps {
				parts = append(parts, g.Name+"→"+g.Action)
			}
			return strings.Join(parts, "、")
		}(), string(raw))
}

// preflightEnable #406 开启前置检查：Workflow 对象 enabled 翻转（现值≠true → 声明 true）
// 先跑 requires 全量探活——有未满足=结构化 gap 清单拒绝（进对话引导态），全过=放行开启。
// 现值不可读（新对象/读面缺席）按「未开启」判（保守——首装即探活）。
func (e *Engine) preflightEnable(o *repository.Object, spec map[string]any) error {
	if o == nil || o.Kind != schemelib.KindWorkflow || e.Sch == nil || spec == nil {
		return nil
	}
	en, ok := spec[schemelib.WorkflowFieldEnabled].(bool)
	if !ok || !en {
		return nil // 非开启动作（声明 false/缺省）零翻转——关闭不设闸
	}
	if e.Repo != nil {
		if prev, err := e.Repo.Get(context.Background(), o.Kind, o.Scope, o.Name); err == nil && prev != nil {
			if was := specEnabledOfRaw(prev.Content); was {
				return nil // 已是 true→true 恒等写：不设闸（避免覆盖参数被闸误伤）
			}
		}
	}
	rs := scheme.RequiresOfSpec(spec)
	if len(rs) == 0 {
		return nil
	}
	if gaps := scheme.RequireGaps(rs, e.hostProbe()); len(gaps) > 0 {
		return preflichtGapsError(gaps)
	}
	return nil
}

// specEnabledOfRaw 现值对象 spec.enabled 布尔读取（不可判=false 保守——同上首装语义）。
func specEnabledOfRaw(raw []byte) bool {
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return false
	}
	spec, _ := doc[schemelib.EnvelopeFieldSpec].(map[string]any)
	if spec == nil {
		return false
	}
	en, _ := spec[schemelib.WorkflowFieldEnabled].(bool)
	return en
}

// admitWorkflowSupply #418 workflow 供给链闸（Apply 前把守）：
//   - spec.supplyChain 形态准入 + 在账判定（resolver 注入缺席=提示不误杀）；
//   - 节点 executor ref 形态 fail-closed 解析（lookup 注入缺席=按形态放行，判定留给装配面）；
//   - plan-item 成对形态（半对=拒绝——R-ENG-22 律一）。
func (e *Engine) admitWorkflowSupply(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	spec := specOfRaw(raw)
	if spec == nil {
		return nil
	}
	// ① supplyChain
	items := workflow.SupplyChainOfSpec(spec)
	if err := workflow.ValidateSupplyChain(items); err != nil {
		return err
	}
	if len(items) > 0 {
		var resolve workflow.SupplyChainResolver
		if e.SupplyChainResolver != nil {
			resolve = e.SupplyChainResolver
		}
		gaps, advisory := workflow.SupplyChainGaps(items, resolve)
		for _, a := range advisory {
			e.adoptAdvisory(a) // 提示词入注记面（不阻塞）
		}
		if len(gaps) > 0 {
			return fmt.Errorf("supplyChain 未满足（依赖满足才放行 Apply）：%s", strings.Join(gaps, "；"))
		}
	}
	// ② executor ref fail-closed
	var lookup workflow.ExecutorLookup
	if e.ExecutorRefLookup != nil {
		lookup = e.ExecutorRefLookup
	}
	for _, ref := range workflow.ExecutorRefOfSpec(raw) {
		if err := workflow.ResolveExecutorRef(ref, lookup); err != nil {
			return err
		}
	}
	// ③ plan-item 成对形态
	if err := workflow.VerifyPlanPair(workflow.PlanPairOf(spec), nil); err != nil {
		return err
	}
	return nil
}

// adoptAdvisory 提示词注记（Engine 无日志面时零动作——保守不阻塞）。
func (e *Engine) adoptAdvisory(string) {}

// admitScope 声明语义准入（③b 的一支；调用方已过 kind 注册与 spec 结构校验）。
// 解析失败直接放行（存储层 splitDoc 统一报 ErrContent——不在准入段重复造词）。
func (e *Engine) admitScope(o *repository.Object) error {
	if e.Sch == nil || o == nil || len(o.Content) == 0 {
		return nil
	}
	if err := ValidateScopeForm(o.Scope); err != nil {
		return err
	}

	// 依赖声明准入（2026-12-03）：形态 + 宿主探活——require 未满足在 apply 阶段就拒绝，
	// 不给「跑到节点才 500」的机会（chrome-driverless-ops 要 docker 就是这一条）。
	if err := e.admitRequires(specOfRaw(o.Content)); err != nil {
		return err
	}
	// #406 开启前置检查：enabled 翻转先跑 preflight（未满足=结构化 gap 清单进引导态不开启）。
	if err := e.preflightEnable(o, specOfRaw(o.Content)); err != nil {
		return err
	}
	body, frontmatter := scopeDocBody(o.Content)
	var doc map[string]any
	if err := yaml.Unmarshal(body, &doc); err != nil || doc == nil {
		return nil
	}
	spec, _ := doc[schemelib.EnvelopeFieldSpec].(map[string]any)
	switch o.Kind {
	case schemelib.KindAgent:
		if err := scheme.ValidateEventScopes(e.Sch, stringList(spec[schemelib.AgentFieldEventScopes])); err != nil {
			return err
		}
	case schemelib.KindServiceDesc:
		if ref, _ := spec[schemelib.ServiceDescFieldScopeRef].(string); strings.TrimSpace(ref) != "" {
			if err := scheme.ValidateScopeRegistered(e.Sch, ref); err != nil {
				return err
			}
		}
		for _, d := range stringList(spec[schemelib.ServiceDescFieldDomains]) {
			if err := scheme.ValidateScopeRegistered(e.Sch, d); err != nil {
				return err
			}
		}
	case schemelib.KindWorkflow:
		// #418 workflow 供给链闸：supplyChain 形态+在账校验、节点 executor ref 形态
		// fail-closed 解析、plan-item 成对形态（doc+scheme 同批）。均在 Apply 前把守——
		// 依赖满足才放行；形态错误直达作者。
		if err := e.admitWorkflowSupply(o.Content); err != nil {
			return err
		}
	}
	if err := scheme.ValidateBinding(e.Sch, o.Scope, o.Kind, doc); err != nil {
		return err
	}
	if scheme.ApplyBindingDefaults(e.Sch, o.Scope, o.Kind, doc) {
		if frontmatter {
			// frontmatter 文档（system.yaml 一类）默认值注入不重排原文（保围栏/注释/正文）；
			// required 校验照做，defaults 只对普通 apiVersion 文档注入。
			return nil
		}
		next, err := yaml.Marshal(doc)
		if err != nil {
			return fmt.Errorf("scheme: 绑定缺省值注入后序列化失败: %w", err)
		}
		o.Content = next
	}
	return nil
}

// scopeDocBody 取可解析的 spec 文档体：frontmatter（--- 围栏）文档返回第二围栏后的正文，
// 普通 YAML 返回原文。frontmatter=true 时调用方不得把注入结果写回（保原文形态）。
func scopeDocBody(raw []byte) ([]byte, bool) {
	text := string(raw)
	trimmed := strings.TrimLeft(text, " \t\r\n")
	if !strings.HasPrefix(trimmed, "---") {
		return raw, false
	}
	lines := strings.Split(text, "\n")
	start := -1
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			if start < 0 {
				start = i
				continue
			}
			return []byte(strings.Join(lines[i+1:], "\n")), true
		}
	}
	return raw, false
}

func stringList(v any) []string {
	rows, _ := v.([]any)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if s, ok := r.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}
