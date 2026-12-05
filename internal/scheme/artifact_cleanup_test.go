package scheme

import (
	"os"
	"path/filepath"
	"testing"
)

func TestArtifactCleanupDefaultOffAndSchemeToggle(t *testing.T) {
	// 1. 缺席 runtime.artifactCleanup 时默认关闭（全量留痕优先）。
	const minimal = `apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
`
	s, err := Load([]byte(minimal))
	if err != nil {
		t.Fatalf("载入 minimal scheme: %v", err)
	}
	if s.ArtifactCleanupEnabled() {
		t.Fatal("缺席 artifactCleanup 时必须默认关闭（enabled=false）")
	}
	cfg := s.ArtifactCleanup()
	if cfg.Workflow != DefaultArtifactCleanupWorkflow || cfg.RetentionDays != 30 {
		t.Fatalf("缺省清理配置不符: %+v", cfg)
	}

	// 2. 显式开启 enabled: true 时返回 true 并保留自定义保留期。
	const enabledYAML = `apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
  runtime:
    providerResolution: {defaultOrg: acme-org}
    artifactCleanup:
      enabled: true
      workflow: runtime-artifact-cleanup
      retentionDays: 14
      interval: 12h
      kinds: [SessionLog, DocumentDiff]
      keepPerKind:
        SessionLog: 50
`
	s2, err := Load([]byte(enabledYAML))
	if err != nil {
		t.Fatalf("载入 enabled scheme: %v", err)
	}
	if !s2.ArtifactCleanupEnabled() {
		t.Fatal("显式 enabled=true 时 ArtifactCleanupEnabled 应返回 true")
	}
	cfg2 := s2.ArtifactCleanup()
	if cfg2.RetentionDays != 14 || cfg2.IntervalText != "12h0m0s" || len(cfg2.Kinds) != 2 || cfg2.KeepPerKind["SessionLog"] != 50 {
		t.Fatalf("自定义清理配置不符: %+v", cfg2)
	}
	if s2.DefaultOrg() != "acme-org" {
		t.Fatalf("DefaultOrg 期望 acme-org，得 %q", s2.DefaultOrg())
	}

	// 3. 验证仓库内置 default_scheme.yaml 可解析且注册了 SessionLog、EscalateAnswered 与默认关闭的 artifactCleanup。
	defPath := filepath.Join("..", "setup", "default_scheme.yaml")
	raw, err := os.ReadFile(defPath)
	if err != nil {
		t.Fatalf("读取 default_scheme.yaml: %v", err)
	}
	def, err := Load(raw)
	if err != nil {
		t.Fatalf("解析 default_scheme.yaml 失败: %v", err)
	}
	if def.ArtifactCleanupEnabled() {
		t.Fatal("default_scheme.yaml 的 artifactCleanup 必须默认关闭（enabled=false）")
	}
	if _, err := def.Lookup("SessionLog"); err != nil {
		t.Fatalf("default_scheme.yaml 应注册 SessionLog kind: %v", err)
	}
	if _, err := def.LookupEventType("EscalateAnswered"); err != nil {
		t.Fatalf("default_scheme.yaml 应注册 EscalateAnswered 事件类型: %v", err)
	}
}
