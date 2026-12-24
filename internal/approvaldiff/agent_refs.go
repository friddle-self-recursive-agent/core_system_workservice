// agent_refs.go —— Agent.spec.refs 最小消费面（T-ENG-02 #4 / issue-ref-doc-injection）。
//
// 缺口：Agent.spec.refs 声明此前只有 sessionchat 清单投影，判决/注入链路零运行时消费者
// ——batch-judge 的规则注入只有硬编码 issueJudgeRef（w6rule_inject.go）一条通路。
//
// 本文件：在 inner judge system prompt 装配点（globalRuleRefs 注入同位）追加一段
// Agent 声明 refs 的文档正文注入：
//   - 解析形态：ref="kind/name"（kind 大小写宽松——rule→Rule；Workflow/ 前缀=派单锚非
//     文档，跳过不注入）；
//   - 解析域：docs DB（global → core_system → core_design → core 依次试探）；
//   - 去重：与节点 globalRuleRefs/ruleRefs 已注入形态重叠=跳过（同正文不注两遍）；
//   - 缺席：stderr warn + 跳过该项——**绝不 fail-closed**（与 issue-judge 正文 fail-closed
//     相反：refs 是增强面不是闸面，缺文档不能挂起判决链）。
package approvaldiff

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/yamldoc"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// innerAgentName 判决内置 agent 声明名缺省（refs 读取锚——Agent/global/<name>；对象名
// 受 layout.md §2 小写中划线规则约束，下划线形态是 brand 词不是对象名）。
const innerAgentName = "ops-core-inner-agent"

// refsAgentName refs 消费锚解析（runtime.innerJudge.agent 声明 > 缺省
// ops-core-inner-agent——2026-12-17 用户令「没有 env 不读 env」：env 形态作废。
// 部署侧按生效名 apply Agent 对象即喂判决 refs，缺席=零注入）。
func refsAgentName() string {
	if v, ok := innerJudgeAgentDeclared(); ok && v != "" {
		return v
	}
	return innerAgentName
}

// agentRefsDecl Agent 对象最小投影（宽松解析：字段缺席=零值）。
type agentRefsDecl struct {
	Spec struct {
		GlobalRuleRefs []string `yaml:"globalRuleRefs"`
		Refs           []string `yaml:"refs"`
	} `yaml:"spec"`
}

// agentRefKind ref 形态 → docs DB kind（大小写宽松：rule/Rule→Rule；未知形态原样大写首字
// 换试——scheme 注册闸在 Repo.Get 内兜底，未注册 kind=读失败按缺席处理）。
func agentRefKind(ref string) string {
	k := ref[:strings.Index(ref, "/")]
	switch strings.ToLower(k) {
	case "rule":
		return "Rule"
	case "doc", "docs":
		return schemelib.KindDoc
	default:
		return strings.ToUpper(k[:1]) + k[1:]
	}
}

// AgentRefsSection 装配 Agent.spec.refs 注入段（无可注入项=空串——零翻转）。
// injected=已注入 ref 形态清单（globalRuleRefs+ruleRefs——去重锚）；logf=nil=stderr。
func AgentRefsSection(ctx context.Context, repo repository.Repository, agent string, injected []string, logf func(format string, args ...any), authorize func(context.Context, *repository.Object) context.Context) string {
	if repo == nil || strings.TrimSpace(agent) == "" {
		return ""
	}
	if logf == nil {
		logf = func(f string, a ...any) { fmt.Fprintf(os.Stderr, "approvaldiff: agent-refs "+f+"\n", a...) }
	}
	obj, err := repo.Get(ctx, schemelib.KindAgent, "global", agent)
	if err != nil || obj == nil {
		return "" // Agent 声明缺席=零注入（装配面常态，不算 warn）
	}
	var d agentRefsDecl
	if err := yaml.Unmarshal(yamldoc.FirstDocument(obj.Content), &d); err != nil {
		logf("agent=%s 声明不可解析，refs 跳过: %v", agent, err)
		return ""
	}
	if authorize != nil {
		ctx = authorize(ctx, obj)
	}
	seen := map[string]bool{}
	for _, r := range injected {
		seen[normRefKey(r)] = true
	}
	var bodies []string
	for _, ref := range d.Spec.Refs {
		ref = strings.TrimSpace(ref)
		if ref == "" || seen[normRefKey(ref)] {
			continue
		}
		seen[normRefKey(ref)] = true
		if strings.HasPrefix(strings.ToLower(ref), "workflow/") {
			continue // 派单锚非文档——不进 prompt（sessionchat 清单面照常消费）
		}
		i := strings.Index(ref, "/")
		if i <= 0 || i == len(ref)-1 {
			logf("agent=%s ref 形态非法（kind/name）：%q——跳过", agent, ref)
			continue
		}
		kind, name := agentRefKind(ref), ref[i+1:]
		var body string
		for _, scope := range []string{"global", "core_system", "core_design", "core"} {
			if o, gerr := repo.Get(ctx, kind, scope, name); gerr == nil && o != nil && strings.TrimSpace(string(o.Content)) != "" {
				body = string(o.Content)
				break
			}
		}
		if strings.TrimSpace(body) == "" {
			logf("agent=%s ref 文档缺席 kind=%s name=%s（warn+skip，不挂判决链）", agent, kind, name)
			continue
		}
		bodies = append(bodies, "【Agent refs 注入："+ref+"】\n"+clip(body, 8000))
	}
	if len(bodies) == 0 {
		return ""
	}
	return "\n\n【Agent " + agent + " spec.refs 知识注入（缺席项已跳过，与 globalRuleRefs 去重）】\n" +
		strings.Join(bodies, "\n\n") + "\n"
}

// normRefKey 去重键归一（小写+去 .md 后缀+去空白）。
func normRefKey(ref string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(ref), ".md"))
}
