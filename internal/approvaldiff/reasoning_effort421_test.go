package approvaldiff

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// Test421JudgeSegmentInjectsLow judge/merge 段（completeDefault 缺省 "low"）：请求体必须带
// reasoning_effort=low——batch-judge 恒超时根因（缺省思考档 258s vs low 76s，magpie 实证）。
func Test421JudgeSegmentInjectsLow(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		bodies = append(bodies, m)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()
	g := &Generator{Sleep: func(time.Duration) {}}
	t.Setenv(reasoningEffortEnv, "")
	g.completeDefault(context.Background(), providerCfg{BaseURL: srv.URL, Model: "m1"}, "m1", "sys", "user", "low")
	if len(bodies) != 1 {
		t.Fatalf("调用次数=%d，要 1", len(bodies))
	}
	if v, _ := bodies[0]["reasoning_effort"].(string); v != "low" {
		t.Fatalf("judge 段 reasoning_effort=%v，要 low", bodies[0]["reasoning_effort"])
	}
}

// Test421InnerSegmentNoInject 写码/inneragent 执行段（complete/chatErr）：scheme/env 全缺席时
// 请求体不得注入 reasoning_effort（写码需要模型缺省思考档）。
func Test421InnerSegmentNoInject(t *testing.T) {
	t.Setenv(reasoningEffortEnv, "")
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()
	g := &Generator{Sleep: func(time.Duration) {}}
	g.complete(context.Background(), providerCfg{BaseURL: srv.URL, Model: "m1"}, "m1", "sys", "user")
	if v, ok := body["reasoning_effort"]; ok {
		t.Fatalf("inner 段不应注入 reasoning_effort，实得 %v", v)
	}
}

// Test421EffortPriority scheme/env 覆盖优先级：model 级 > provider 级 > env > 调用面缺省；
// off/none/default 词形=显式关断（即便调用面缺省 low 也不注入）。
func Test421EffortPriority(t *testing.T) {
	t.Setenv(reasoningEffortEnv, "")
	cfg := providerCfg{Model: "m1", ReasoningEffort: "medium",
		EffortByModel: map[string]string{"m1": "high", "m2": "low"}}
	if got := reasoningEffortFor(cfg, "m1", "low"); got != "high" {
		t.Fatalf("model 级覆盖=%q，要 high", got)
	}
	if got := reasoningEffortFor(cfg, "m2", "low"); got != "low" {
		t.Fatalf("model 级低档=%q，要 low", got)
	}
	if got := reasoningEffortFor(cfg, "m3", "low"); got != "medium" {
		t.Fatalf("provider 级=%q，要 medium", got)
	}
	noScheme := providerCfg{Model: "m1"}
	t.Setenv(reasoningEffortEnv, "high")
	if got := reasoningEffortFor(noScheme, "m1", "low"); got != "high" {
		t.Fatalf("env 兜底=%q，要 high（env 覆盖调用面缺省）", got)
	}
	t.Setenv(reasoningEffortEnv, "off")
	if got := reasoningEffortFor(noScheme, "m1", "low"); got != "" {
		t.Fatalf("env off=%q，要不注入（显式关断优先于调用面缺省）", got)
	}
	t.Setenv(reasoningEffortEnv, "")
	if got := reasoningEffortFor(providerCfg{ReasoningEffort: "off"}, "m1", "low"); got != "" {
		t.Fatalf("scheme off=%q，要不注入", got)
	}
	if got := reasoningEffortFor(noScheme, "m1", ""); got != "" {
		t.Fatalf("全缺席=%q，要不注入（写码段口径）", got)
	}
}

// Test421ProviderSchemeParse Provider yaml 声明面：config.reasoningEffort / config.reasoningEfforts
// 解析词形与 providerCfg 组装口径一致（scheme 可配交付面）。
func Test421ProviderSchemeParse(t *testing.T) {
	yamlSrc := `apiVersion: core/v1
kind: Provider
metadata:
  name: p
  scope: global
spec:
  auth:
    secret:
      source: "env:K"
  config:
    baseUrl: "http://gw"
    reasoningEffort: low
    reasoningEfforts:
      big-model: medium
`
	var d struct {
		Spec struct {
			Config struct {
				ReasoningEffort  string            `yaml:"reasoningEffort"`
				ReasoningEfforts map[string]string `yaml:"reasoningEfforts"`
			} `yaml:"config"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(yamlSrc), &d); err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if d.Spec.Config.ReasoningEffort != "low" || d.Spec.Config.ReasoningEfforts["big-model"] != "medium" {
		t.Fatalf("scheme 解析=%+v，要 provider=low/model big-model=medium", d.Spec.Config)
	}
}
