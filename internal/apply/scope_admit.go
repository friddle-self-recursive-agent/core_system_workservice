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
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// ErrScopeForm scope 词形非法（2026-12-03 作用域梳理：scope 是命名空间键，不是存储路径）。
var ErrScopeForm = errors.New("apply: scope 词形不合法")

// ValidateScopeForm scope 词形准入（R-SCOPE-1）。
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
// 放行其余词形（不做严格正则）：存量还有 `core_system/default`（下划线）这类在册词，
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
	if sp, ok := doc["spec"].(map[string]any); ok {
		return sp
	}
	return nil
}

// admitRequires 依赖声明准入：词形校验 + 宿主探活（level=must 未满足=拒绝并给安装指引）。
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
	blocking, _ := scheme.ProbeRequires(rs, scheme.HostProbe{HasOps: e.RequiresResolver})
	if len(blocking) > 0 {
		return fmt.Errorf("requires 未满足（%d 项）：%s", len(blocking), strings.Join(blocking, "；"))
	}
	return nil
}

// admitScope 声明语义准入（③b 的一支；调用方已过 kind 注册与 spec 结构校验）。
// 解析失败直接放行（存储层 splitDoc 统一报 ErrContent——不在准入段重复造词）。
func (e *Engine) admitScope(o *repository.Object) error {
	if e.Sch == nil || o == nil || len(o.Content) == 0 {
		return nil
	}
	if err := ValidateScopeForm(o.Scope); err != nil {
		return err
	}

	// 依赖声明准入（2026-12-03）：词形 + 宿主探活——require 未满足在 apply 阶段就拒绝，
	// 不给「跑到节点才 500」的机会（chrome-driverless-ops 要 docker 就是这一条）。
	if err := e.admitRequires(specOfRaw(o.Content)); err != nil {
		return err
	}
	body, frontmatter := scopeDocBody(o.Content)
	var doc map[string]any
	if err := yaml.Unmarshal(body, &doc); err != nil || doc == nil {
		return nil
	}
	spec, _ := doc["spec"].(map[string]any)
	switch o.Kind {
	case "Agent":
		if err := scheme.ValidateEventScopes(e.Sch, stringList(spec["eventScopes"])); err != nil {
			return err
		}
	case "ServiceDesc":
		if ref, _ := spec["scopeRef"].(string); strings.TrimSpace(ref) != "" {
			if err := scheme.ValidateScopeRegistered(e.Sch, ref); err != nil {
				return err
			}
		}
		for _, d := range stringList(spec["domains"]) {
			if err := scheme.ValidateScopeRegistered(e.Sch, d); err != nil {
				return err
			}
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
