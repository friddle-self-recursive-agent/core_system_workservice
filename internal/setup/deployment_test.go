package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

const minimalSchemeYAML = `apiVersion: core/v1
kind: Scheme
metadata:
  name: test-scheme
spec:
  version: v0.0.1
  kinds:
    - kind: Scheme
      builtin: true
      storage: "core/scheme.yaml"
`

const llmProviderYAML = `apiVersion: core/v1
kind: Provider
metadata:
  name: openai-default
  scope: global
spec:
  kind: llm
  auth:
    scheme: bearer
    secret:
      source: secret:provider-default-key
  config:
    baseUrl: https://api.example.com/v1
    defaultModel: test-model
`

type fakeSecretStore struct {
	vals map[string]string
	err  error
}

func (f fakeSecretStore) Set(name, value string) error {
	if name == "" || value == "" {
		return errors.New("name/value 必填")
	}
	return nil
}

func (f fakeSecretStore) Secret(name string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	v, ok := f.vals[name]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}

func writeScheme(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "scheme.yaml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatalf("写 scheme：%v", err)
	}
	return p
}

func verdictOf(t *testing.T, s *Service) Verdict {
	t.Helper()
	return s.DeploymentVerdict(context.Background())
}

// #253 验收：真裸机（无 scheme 文件 + 无 Provider）才 needsSetup=true。
func TestBareMachineStillNeedsSetup(t *testing.T) {
	s := New("", filepath.Join(t.TempDir(), "absent-scheme.yaml"), nil, nil)
	v := verdictOf(t, s)
	if v.Initialized || v.Why != WhySchemeMissing {
		t.Fatalf("裸机应 scheme-missing/未初始化：%+v", v)
	}
}

// 存量部署：scheme 已就位但 Provider 缺席 → 仍不可用，why=provider-missing。
func TestSchemeReadyWithoutProviderNeedsSetup(t *testing.T) {
	schemePath := writeScheme(t, minimalSchemeYAML)
	s := New("", schemePath, nil, nil)
	s.Objects = &fakeObjects{}
	v := verdictOf(t, s)
	if v.Initialized || v.Why != WhyProviderMissing {
		t.Fatalf("scheme 在位但无 Provider 应 provider-missing：%+v", v)
	}
}

// Provider 对象在但 secret 取不到 → 不是可用部署（why=provider-missing）。
func TestProviderWithoutResolvableSecretNeedsSetup(t *testing.T) {
	schemePath := writeScheme(t, minimalSchemeYAML)
	s := New("", schemePath, fakeSecretStore{vals: map[string]string{}}, nil)
	s.Objects = &fakeObjects{rows: map[string][]*repository.Object{
		"Provider": {{Kind: "Provider", Scope: "global", Name: "openai-default", Content: []byte(llmProviderYAML)}},
	}}
	v := verdictOf(t, s)
	if v.Initialized || v.Why != WhyProviderMissing {
		t.Fatalf("secret 解析不到应 provider-missing：%+v", v)
	}
}

// #253 主验收：scheme 已就位 + llm Provider + secret 可解析 → 存量部署不再落向导。
func TestExistingDeploymentIsInitialized(t *testing.T) {
	schemePath := writeScheme(t, minimalSchemeYAML)
	s := New("", schemePath, fakeSecretStore{vals: map[string]string{"provider-default-key": "sk-live"}}, nil)
	s.Objects = &fakeObjects{rows: map[string][]*repository.Object{
		"Provider": {{Kind: "Provider", Scope: "global", Name: "openai-default", Content: []byte(llmProviderYAML)}},
	}}
	v := verdictOf(t, s)
	if !v.Initialized || v.Why != WhyOK {
		t.Fatalf("存量部署应 initialized/ok：%+v", v)
	}
	out := getSetup(t, s, "/v1/setup/state")
	if out["needsSetup"] != false || out["initialized"] != true || out["why"] != WhyOK {
		t.Fatalf("state 读面判据不符：%+v", out)
	}
}

// setup.json.initialized 一票通过：向导跑过即初始化过（不因 scheme/Provider 探测回退）。
func TestWizardDoneStaysInitialized(t *testing.T) {
	s := New("", filepath.Join(t.TempDir(), "absent-scheme.yaml"), nil, nil)
	s.State.Initialized = true
	v := verdictOf(t, s)
	if !v.Initialized || v.Why != WhyOK {
		t.Fatalf("向导已跑完应 initialized/ok：%+v", v)
	}
}

// scheme 文件存在但坏（载入校验失败）不算可用部署——不把坏文件当存量实例。
func TestBrokenSchemeIsNotReady(t *testing.T) {
	schemePath := writeScheme(t, "apiVersion: core/v1\nkind: Scheme\nmetadata: {name: broken}\n")
	s := New("", schemePath, nil, nil)
	v := verdictOf(t, s)
	if v.Initialized || v.Why != WhySchemeMissing {
		t.Fatalf("坏 scheme 应 scheme-missing：%+v", v)
	}
}

// kind=network 的 Provider 不是 llm 账号包，不能单独证明模型面可用。
func TestNetworkProviderDoesNotCount(t *testing.T) {
	schemePath := writeScheme(t, minimalSchemeYAML)
	s := New("", schemePath, fakeSecretStore{vals: map[string]string{"provider-default-key": "sk-live"}}, nil)
	s.Objects = &fakeObjects{rows: map[string][]*repository.Object{
		"Provider": {{Kind: "Provider", Scope: "global", Name: "host-mihomo", Content: []byte(`apiVersion: core/v1
kind: Provider
metadata: {name: host-mihomo, scope: global}
spec:
  kind: network
  auth:
    secret: {source: "secret:provider-default-key"}
`)}},
	}}
	v := verdictOf(t, s)
	if v.Initialized || v.Why != WhyProviderMissing {
		t.Fatalf("network Provider 不应算 llm 账号包：%+v", v)
	}
}
