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
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// admitScope 声明语义准入（③b 的一支；调用方已过 kind 注册与 spec 结构校验）。
// 解析失败直接放行（存储层 splitDoc 统一报 ErrContent——不在准入段重复造词）。
func (e *Engine) admitScope(o *repository.Object) error {
	if e.Sch == nil || o == nil || len(o.Content) == 0 {
		return nil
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
