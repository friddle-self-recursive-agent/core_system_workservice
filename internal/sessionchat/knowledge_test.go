package sessionchat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	msgs, _ := captured["messages"].([]map[string]string)
	if len(msgs) != 2 || msgs[0]["role"] != "system" || !strings.Contains(msgs[0]["content"], "KC-BLOCK") {
		t.Fatalf("知识未进 system: %+v", msgs)
	}
	if strings.Contains(msgs[1]["content"], "KC-BLOCK") {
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

// #450 G4：当前生效规则投影——state 面现读现值；普通会话=显式缺席原因，不冒充「无规则」。
func TestEffectiveRulesView(t *testing.T) {
	if v := effectiveRulesView(nil); v["present"] != false || !strings.Contains(v["reason"].(string), "未注入") {
		t.Fatalf("普通会话应显式未注入：%v", v)
	}
	k := &Knowledge{Agent: "devops-core-agent", Scope: "devops",
		Rules: []string{"rule/rule_eng", "rule/rule_ux"}, Text: "[知识内核 · devops-core-agent]"}
	v := effectiveRulesView(k)
	if v["present"] != true || len(v["rules"].([]string)) != 2 {
		t.Fatalf("锚清单应现读：%v", v)
	}
	if v["text"] != "[知识内核 · devops-core-agent]" {
		t.Fatalf("注入前言应随投影（查模型实际拿到了什么）：%v", v["text"])
	}
	k2 := &Knowledge{Agent: "x", Error: "Agent 声明不可读：boom"}
	if v2 := effectiveRulesView(k2); v2["error"] != "Agent 声明不可读：boom" {
		t.Fatalf("装配失败因由应显式：%v", v2)
	}
}

// #450 G4：state 面带 rules 投影——带 agent 建档即查得到当前生效规则；普通会话=显式未注入。
func TestStateEndpointCarriesRules(t *testing.T) {
	content := []byte(`apiVersion: core/v1
kind: Agent
metadata: {name: devops-core-agent, scope: global}
spec:
  globalRuleRefs: [rule/rule_eng, rule/rule_ux]
  refs: [Workflow/builtin-devops-core]
`)
	s := New("", &agentObjects{obj: &repository.Object{Kind: "Agent", Name: "devops-core-agent", Content: content}}, fakeSecrets{})
	mux := http.NewServeMux()
	s.Register(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions",
		strings.NewReader(`{"agent":"devops-core-agent","scope":"devops"}`)))
	if rec.Code != 200 {
		t.Fatalf("建档应 200，得 %d", rec.Code)
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.SessionID == "" {
		t.Fatal("建档回执缺 sessionId")
	}

	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+created.SessionID+"/state", nil))
	if rec2.Code != 200 {
		t.Fatalf("state 应 200，得 %d", rec2.Code)
	}
	var out struct {
		Rules struct {
			Present bool     `json:"present"`
			Agent   string   `json:"agent"`
			Rules   []string `json:"rules"`
		} `json:"rules"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &out)
	if !out.Rules.Present || out.Rules.Agent != "devops-core-agent" || len(out.Rules.Rules) != 2 {
		t.Fatalf("state 面应带当前生效规则：%+v", out.Rules)
	}

	// 普通会话（无 agent）→ state.rules.present=false 显式未注入，不冒充「无规则」。
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions", nil))
	var c3 struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(rec3.Body.Bytes(), &c3)
	rec4 := httptest.NewRecorder()
	mux.ServeHTTP(rec4, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+c3.SessionID+"/state", nil))
	var out4 struct {
		Rules struct {
			Present bool   `json:"present"`
			Reason  string `json:"reason"`
		} `json:"rules"`
	}
	_ = json.Unmarshal(rec4.Body.Bytes(), &out4)
	if out4.Rules.Present || out4.Rules.Reason == "" {
		t.Fatalf("普通会话应显式未注入：%+v", out4.Rules)
	}
}
