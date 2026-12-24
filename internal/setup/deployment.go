// deployment.go —— 部署可用性判据（issue #253）。
//
// 现象：needsSetup 只看向导自己写的 <ops>/setup.json，不看部署是否早已可用。所有存量
// 部署（scheme 已就位、Provider/对象都在，只是没走过向导）升级后打开控制台就被自动
// 跳到初始化向导——把正在跑的生产实例当成裸机。
//
// 判据（用户裁定 #253）：
//
//	initialized = (scheme 已就位 && 至少有一个 llm Provider 且其 secret 可解析)
//	             || setup.json.initialized
//
// 真裸机（无 scheme 文件 + 无可用 Provider）才 needsSetup=true；why 回判据来源，
// 页面/接口能解释为什么落向导，而不是只回一个布尔。
package setup

import (
	"context"
	"os"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// 判据来源词（GET /v1/setup/state.why 的词汇表）。
const (
	WhySchemeMissing   = "scheme-missing"
	WhyProviderMissing = "provider-missing"
	WhyOK              = "ok"
)

// Verdict 部署可用性判据（Initialized=控制台不必落向导；Why=判据来源）。
type Verdict struct {
	Initialized bool   `json:"initialized"`
	Why         string `json:"why"`
}

// DeploymentVerdict 计算「部署是否确实可用」，而不是「向导有没有跑过」。
//
// setup.json.initialized 仍是一票通过（向导跑完就是初始化过）；否则要求 scheme 文件
// 存在且能载入 + 至少一个 llm Provider 的 secret 能解析。裸机（无 scheme + 无 Provider）
// 才落向导。
func (s *Service) DeploymentVerdict(ctx context.Context) Verdict {
	s.mu.Lock()
	wizardDone := s.State.Initialized
	s.mu.Unlock()
	if wizardDone {
		return Verdict{Initialized: true, Why: WhyOK}
	}
	schemeOK := s.schemeReady()
	if !schemeOK {
		return Verdict{Initialized: false, Why: WhySchemeMissing}
	}
	if !s.providerReady(ctx) {
		return Verdict{Initialized: false, Why: WhyProviderMissing}
	}
	return Verdict{Initialized: true, Why: WhyOK}
}

// schemeReady scheme 文件已在落盘目标且能通过载入校验（与 cored 启动自检同一条载入路径）。
// 文件不存在/读失败/结构不合法都算「scheme 未就位」——不把坏文件当可用部署。
func (s *Service) schemeReady() bool {
	dst := strings.TrimSpace(s.SchemeDst)
	if dst == "" {
		return false
	}
	if _, err := os.Stat(dst); err != nil {
		return false
	}
	_, err := scheme.LoadFile(dst)
	return err == nil
}

// providerProbeDoc 只取判据关心的字段：spec.kind + spec.auth.secret.source。
type providerProbeDoc struct {
	Spec struct {
		Kind string `yaml:"kind"`
		Auth struct {
			Secret struct {
				Source string `yaml:"source"`
			} `yaml:"secret"`
		} `yaml:"auth"`
	} `yaml:"spec"`
}

// providerReady 至少一个 llm Provider 的 secret 引用能解析出非空值。
// 引用解析复用 connectors.ResolveSecret（secret:/env: 同一套前缀契约，不另造解析）。
func (s *Service) providerReady(ctx context.Context) bool {
	if s.Objects == nil {
		return false
	}
	providers, err := s.Objects.List(ctx, schemelib.KindProvider, "global")
	if err != nil {
		return false
	}
	var store connectors.SecretStore
	if sg, ok := s.Secrets.(connectors.SecretStore); ok {
		store = sg
	}
	for _, p := range providers {
		if p == nil {
			continue
		}
		var doc providerProbeDoc
		if err := yaml.Unmarshal(p.Content, &doc); err != nil {
			continue
		}
		kind := strings.TrimSpace(doc.Spec.Kind)
		if kind != "llm" && kind != "openai" {
			continue
		}
		src := strings.TrimSpace(doc.Spec.Auth.Secret.Source)
		if src == "" {
			continue
		}
		v, err := connectors.ResolveSecret(src, store, nil)
		if err == nil && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}
