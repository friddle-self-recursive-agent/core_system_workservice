// knowledge.go —— 会话知识内核装配（2026-12-04 用户令）。
//
// 口径：devops 工作台首页 = Chat + 能干啥；chat 不做「无约束闲聊」，而是走
// `devops-core-agent` 的 scheme 调用——按 Agent 声明把「该域默认相关的文档/规则/workflow/事件范围」
// 注入成一段紧凑前言。**只注入声明里点名的锚**，不全文注入、不猜内容、不跨域扩权。
//
// 声明的权威源=Agent 对象（global/agents/<name>/agent.yaml）：
//
//	spec.globalRuleRefs  必守规则（如 rule/rule_eng）
//	spec.refs            该 agent 的知识锚（Workflow/… 或文档路径）
//	spec.docsPolicy.read 可读文档 scope 模式（如 devops/**）
//	spec.eventScopes     可消费的事件 scope（如 devops）
//
// 声明缺席/解析失败=Knowledge.Error 显式原因（页面照显，不静默降级成「没有知识」）。
package sessionchat

import (
	"context"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/yamldoc"
)

// agentDecl Agent 对象 content 的最小投影（宽松解析：字段缺席=零值，不报错）。
type agentDecl struct {
	Spec struct {
		Runtime         string   `yaml:"runtime"`
		DefaultProvider string   `yaml:"defaultProvider"`
		GlobalRuleRefs  []string `yaml:"globalRuleRefs"`
		Refs            []string `yaml:"refs"`
		EventScopes     []string `yaml:"eventScopes"`
		DocsPolicy      struct {
			Read     []string `yaml:"read"`
			OnDemand bool     `yaml:"onDemand"`
		} `yaml:"docsPolicy"`
	} `yaml:"spec"`
}

// composeKnowledge 读 Agent 声明并装配知识内核（同步、只读；失败=Error 字段显式）。
func (s *Service) composeKnowledge(ctx context.Context, agent, scope string) *Knowledge {
	k := &Knowledge{Agent: agent, Scope: scope}
	if s.Objects == nil {
		k.Error = "对象读面未装配（cored 缺 objects 源）"
		return k
	}
	obj, err := s.Objects.Get(ctx, "Agent", "global", agent)
	if err != nil || obj == nil {
		k.Error = fmt.Sprintf("Agent 声明不可读：%v", err)
		return k
	}
	var d agentDecl
	if err := yaml.Unmarshal(yamldoc.FirstDocument(obj.Content), &d); err != nil {
		k.Error = "Agent 声明不可解析：" + err.Error()
		return k
	}
	for _, r := range d.Spec.GlobalRuleRefs {
		if v := strings.TrimSpace(r); v != "" {
			k.Rules = append(k.Rules, v)
		}
	}
	for _, r := range d.Spec.Refs {
		v := strings.TrimSpace(r)
		if v == "" {
			continue
		}
		if strings.HasPrefix(v, "Workflow/") {
			k.Workflows = append(k.Workflows, v)
		} else {
			k.Docs = append(k.Docs, v)
		}
	}
	for _, p := range d.Spec.DocsPolicy.Read {
		if v := strings.TrimSpace(p); v != "" {
			k.Docs = append(k.Docs, v)
		}
	}
	for _, e := range d.Spec.EventScopes {
		if v := strings.TrimSpace(e); v != "" {
			k.Events = append(k.Events, v)
		}
	}
	if len(k.Rules)+len(k.Docs)+len(k.Workflows) == 0 {
		k.Error = "Agent 声明里没有可注入的锚（globalRuleRefs/refs/docsPolicy.read 全空）"
		return k
	}
	k.Text = knowledgeText(k)
	return k
}

// knowledgeText 装配后的前言（一句话身份 + 四类锚 + 边界纪律）。
func knowledgeText(k *Knowledge) string {
	var b strings.Builder
	b.WriteString("[知识内核 · " + k.Agent + "]")
	if k.Scope != "" {
		b.WriteString(" 域=" + k.Scope)
	}
	b.WriteString("\n")
	if len(k.Workflows) > 0 {
		b.WriteString("派单/处理流程：" + strings.Join(k.Workflows, "、") + "\n")
	}
	if len(k.Rules) > 0 {
		b.WriteString("必守规则：" + strings.Join(k.Rules, "、") + "\n")
	}
	if len(k.Docs) > 0 {
		b.WriteString("可读文档（按需取用，不假设已读全文）：" + strings.Join(k.Docs, "、") + "\n")
	}
	if len(k.Events) > 0 {
		b.WriteString("事件范围：" + strings.Join(k.Events, "、") + "\n")
	}
	b.WriteString("纪律：只在上述范围内作答与提建议；范围外的问题先说明边界再给通用建议；")
	b.WriteString("不编造系统里没有的事实，读数以页面/接口现值为准。")
	return b.String()
}

// knowledgeSummary 清单用的轻量投影（不把前言全文塞进列表响应）。
func knowledgeSummary(k *Knowledge) map[string]any {
	if k == nil {
		return nil
	}
	return map[string]any{
		"agent": k.Agent, "scope": k.Scope,
		"rules": len(k.Rules), "docs": len(k.Docs), "workflows": len(k.Workflows),
		"events": len(k.Events), "error": k.Error,
	}
}

// effectiveRulesView 当前生效规则投影（#450 G4：chat 内「查当前生效规则」读面）。
// 现值直读：Rules=本会话知识内核在案的锚（Agent.spec.globalRuleRefs——装配时逐字校验过，
// 空=诚实「未注入」不说「无规则」）；Text=注入前言原文（查「模型实际拿到了什么」）。
// Knowledge 缺席=普通会话（零注入），返回显式原因——不冒充「无约束」也不编造规则名。
func effectiveRulesView(k *Knowledge) map[string]any {
	if k == nil {
		return map[string]any{"present": false, "reason": "普通会话（无 agent 知识内核——未注入任何规则）"}
	}
	out := map[string]any{"present": true, "agent": k.Agent, "scope": k.Scope, "rules": k.Rules}
	if t := strings.TrimSpace(k.Text); t != "" {
		out["text"] = t
	}
	if k.Error != "" {
		out["error"] = k.Error
	}
	return out
}
