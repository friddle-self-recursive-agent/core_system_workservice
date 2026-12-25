package sessionchat

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type agentObjects struct {
	obj *repository.Object
	err error
}

func (f *agentObjects) Get(context.Context, string, string, string) (*repository.Object, error) {
	return f.obj, f.err
}

// 知识内核只注入声明里点名的锚：规则/流程/文档模式/事件范围四类，且前言带上边界纪律。
func TestComposeKnowledgeFromAgentDecl(t *testing.T) {
	content := []byte(`apiVersion: core/v1
kind: Agent
metadata: {name: devops-core-agent, scope: global}
spec:
  runtime: dsh
  defaultProvider: openai-default
  globalRuleRefs: [rule/rule_eng, rule/rule_ux]
  refs: [Workflow/builtin-devops-core, systems/devops/docs/sre-metrics.md]
  docsPolicy: {read: [devops/**], onDemand: true}
  eventScopes: [devops]
`)
	s := &Service{Objects: &agentObjects{obj: &repository.Object{Kind: "Agent", Name: "devops-core-agent", Content: content}}}
	k := s.composeKnowledge(context.Background(), "devops-core-agent", "devops")
	if k.Error != "" {
		t.Fatalf("不该有错误: %s", k.Error)
	}
	if len(k.Rules) != 2 || k.Rules[0] != "rule/rule_eng" {
		t.Fatalf("规则: %+v", k.Rules)
	}
	if len(k.Workflows) != 1 || k.Workflows[0] != "Workflow/builtin-devops-core" {
		t.Fatalf("流程: %+v", k.Workflows)
	}
	if len(k.Docs) != 2 || k.Docs[1] != "devops/**" {
		t.Fatalf("文档: %+v", k.Docs)
	}
	if len(k.Events) != 1 || k.Events[0] != "devops" {
		t.Fatalf("事件: %+v", k.Events)
	}
	for _, want := range []string{"[知识内核 · devops-core-agent]", "域=devops", "必守规则", "不编造系统里没有的事实"} {
		if !strings.Contains(k.Text, want) {
			t.Fatalf("前言缺 %q: %s", want, k.Text)
		}
	}
}

// 声明缺席/不可解析=显式 Error，不静默降级成「没有知识」。
func TestComposeKnowledgeErrorsAreExplicit(t *testing.T) {
	s := &Service{}
	if k := s.composeKnowledge(context.Background(), "devops-core-agent", "devops"); k.Error == "" {
		t.Fatal("对象读面缺席要显式报错")
	}
	s2 := &Service{Objects: &agentObjects{obj: &repository.Object{Content: []byte("::{not yaml")}}}
	if k := s2.composeKnowledge(context.Background(), "x", ""); !strings.Contains(k.Error, "不可解析") {
		t.Fatalf("坏 YAML 要显式: %q", k.Error)
	}
	s3 := &Service{Objects: &agentObjects{obj: &repository.Object{Content: []byte("spec:\n  runtime: dsh\n")}}}
	if k := s3.composeKnowledge(context.Background(), "x", ""); !strings.Contains(k.Error, "没有可注入的锚") {
		t.Fatalf("空声明要显式: %q", k.Error)
	}
}

// 注入只在 system 段：用户可见转录不变（chatWith 的 knowledge 不进 messages 的 user 段）。
func TestChatWithKeepsKnowledgeInSystemOnly(t *testing.T) {
	var captured map[string]any
	s := &Service{postChatHook: func(_ context.Context, _ resolvedCfg, payload map[string]any) (string, error) {
		captured = payload
		return "ok", nil
	}}
	if _, err := s.chatWith(context.Background(), resolvedCfg{Model: "m"}, "KC-BLOCK", "你好"); err != nil {
		t.Fatalf("chatWith: %v", err)
	}
	msgs, _ := captured["messages"].([]map[string]any)
	if len(msgs) != 2 || msgs[0]["role"] != "system" || !strings.Contains(msgs[0]["content"].(string), "KC-BLOCK") {
		t.Fatalf("知识未进 system: %+v", msgs)
	}
	if strings.Contains(msgs[1]["content"].(string), "KC-BLOCK") {
		t.Fatalf("知识不得混进 user 段: %+v", msgs[1])
	}
}

// 2026-12-04 事故回归：Agent 原文是「front-matter + --- + markdown 正文」两段式，
// 正文里带冒号的运维记录会让整段 Unmarshal 判死 → 知识内核丢失（实测报
// `yaml: line 41: mapping values are not allowed in this context`）。
func TestComposeKnowledgeToleratesMarkdownBody(t *testing.T) {
	content := []byte(`---
apiVersion: core/v1
kind: Agent
metadata: {name: devops-core-agent, scope: global}
spec:
  globalRuleRefs: [rule/rule_eng]
  refs: [Workflow/builtin-devops-core]
  eventScopes: [devops]
---
# devops-core-agent

工作台首页建会话时带 {agent, scope:devops}，注入：知识内核=规则+流程。
`)
	s := &Service{Objects: &agentObjects{obj: &repository.Object{Content: content}}}
	k := s.composeKnowledge(context.Background(), "devops-core-agent", "devops")
	if k.Error != "" {
		t.Fatalf("正文不该让声明判废: %s", k.Error)
	}
	if len(k.Rules) != 1 || len(k.Workflows) != 1 || len(k.Events) != 1 {
		t.Fatalf("锚解析: %+v", k)
	}
}
