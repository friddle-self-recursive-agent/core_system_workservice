// artifact_cleanup.go —— #276 运行态产物与 raw transcript 清理策略的 scheme 读面。
//
// 原则（2026-12-05 用户令「资源占用是清理问题不是留痕问题」）：
//   - 留痕默认全量保存；
//   - 自动清理 workflow（runtime-artifact-cleanup）与 scheme 开关（spec.runtime.artifactCleanup.enabled）
//     默认均为 false（关闭）；只有运维在 scheme 中显式开启 enabled: true 时才执行按保留期清理。
package scheme

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// DefaultArtifactCleanupWorkflow 自动清理内置 workflow 名（默认 enabled=false）。
const DefaultArtifactCleanupWorkflow = "runtime-artifact-cleanup"

// ArtifactCleanupConfig scheme spec.runtime.artifactCleanup 投影。
type ArtifactCleanupConfig struct {
	Enabled       bool           `json:"enabled"`
	Workflow      string         `json:"workflow"`
	RetentionDays int            `json:"retentionDays"`
	Interval      time.Duration  `json:"-"`
	IntervalText  string         `json:"interval"`
	Kinds         []string       `json:"kinds"`
	KeepPerKind   map[string]int `json:"keepPerKind,omitempty"`
}

// ArtifactCleanup 解析 spec.runtime.artifactCleanup；缺席恒返回 Enabled=false（默认不清理，全量留痕）。
func (s *Scheme) ArtifactCleanup() ArtifactCleanupConfig {
	cfg := ArtifactCleanupConfig{
		Enabled:       false,
		Workflow:      DefaultArtifactCleanupWorkflow,
		RetentionDays: 30,
		Interval:      24 * time.Hour,
		IntervalText:  "24h",
		Kinds:         []string{schemelib.KindDocumentDiff, schemelib.KindWorkflowPlan, schemelib.KindSessionLog, "DriftReport"},
		KeepPerKind: map[string]int{
			schemelib.KindDocumentDiff: 200,
			schemelib.KindWorkflowPlan: 100,
			schemelib.KindSessionLog:   100,
			"DriftReport":              100,
		},
	}
	if s == nil {
		return cfg
	}
	s.mu.RLock()
	rt := s.Spec.Runtime
	s.mu.RUnlock()
	if rt == nil {
		return cfg
	}
	raw, ok := rt["artifactCleanup"]
	if !ok || raw == nil {
		return cfg
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return cfg
	}
	if v, ok := m["enabled"]; ok {
		switch b := v.(type) {
		case bool:
			cfg.Enabled = b
		case string:
			cfg.Enabled = strings.EqualFold(strings.TrimSpace(b), "true")
		}
	}
	if v, ok := m["workflow"].(string); ok && strings.TrimSpace(v) != "" {
		cfg.Workflow = strings.TrimSpace(v)
	}
	if n, ok := intFromAny(m["retentionDays"]); ok && n > 0 {
		cfg.RetentionDays = n
	}
	if v, ok := m["interval"].(string); ok && strings.TrimSpace(v) != "" {
		if d, err := time.ParseDuration(strings.TrimSpace(v)); err == nil && d > 0 {
			cfg.Interval = d
			cfg.IntervalText = d.String()
		}
	}
	if list, ok := m["kinds"].([]any); ok && len(list) > 0 {
		kinds := make([]string, 0, len(list))
		for _, item := range list {
			if ks := strings.TrimSpace(fmt.Sprint(item)); ks != "" {
				kinds = append(kinds, ks)
			}
		}
		if len(kinds) > 0 {
			cfg.Kinds = kinds
		}
	}
	if kp, ok := m["keepPerKind"].(map[string]any); ok && len(kp) > 0 {
		keep := make(map[string]int, len(kp))
		for k, v := range kp {
			if n, ok := intFromAny(v); ok && n > 0 {
				keep[k] = n
			}
		}
		if len(keep) > 0 {
			cfg.KeepPerKind = keep
		}
	}
	return cfg
}

// ArtifactCleanupEnabled scheme 自动清理开关是否开启（缺省恒 false——全量留痕优先）。
func (s *Scheme) ArtifactCleanupEnabled() bool {
	return s.ArtifactCleanup().Enabled
}

// DefaultOrg 解析 spec.runtime.providerResolution.defaultOrg（缺席返回空串）。
func (s *Scheme) DefaultOrg() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	rt := s.Spec.Runtime
	s.mu.RUnlock()
	if rt == nil {
		return ""
	}
	pr, ok := rt["providerResolution"].(map[string]any)
	if !ok {
		return ""
	}
	if v, ok := pr["defaultOrg"].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func intFromAny(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case uint64:
		return int(n), true
	case float64:
		return int(n), true
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		return i, err == nil
	default:
		return 0, false
	}
}
