package scheme

// AssistanceConfig is the effective assistance configuration. Defaults come
// from the builtin lifecycle scheme; a root Scheme can override them in
// spec.runtime.assistance without changing the embedded lifecycle rules.
type AssistanceConfig struct {
	MaxVersion  int  `json:"maxVersion" yaml:"maxVersion"`
	AutoApprove bool `json:"autoApprove" yaml:"autoApprove"`
}

// DefaultAssistanceConfig reads the builtin lifecycle scheme defaults.
func DefaultAssistanceConfig() AssistanceConfig {
	a := builtinLifecycle.Assistance
	cfg := AssistanceConfig{MaxVersion: a.MaxVersion, AutoApprove: a.AutoApprove}
	if cfg.MaxVersion <= 0 {
		cfg.MaxVersion = 100
	}
	return cfg
}

// AssistanceOver overlays the root scheme's runtime.assistance values on base.
// Missing or malformed values keep the base value (never a silent zero).
func (s *Scheme) AssistanceOver(base AssistanceConfig) AssistanceConfig {
	if base.MaxVersion <= 0 {
		base.MaxVersion = DefaultAssistanceConfig().MaxVersion
	}
	if s == nil || s.Spec.Runtime == nil {
		return base
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	rt, _ := s.Spec.Runtime["assistance"].(map[string]any)
	if rt == nil {
		return base
	}
	out := base
	if v, ok := intLeaf(rt, "maxVersion"); ok && v > 0 {
		out.MaxVersion = v
	}
	if v, ok := boolLeaf(rt, "autoApprove"); ok {
		out.AutoApprove = v
	}
	return out
}

// AssistanceConfig returns the effective assistance configuration.
func (s *Scheme) AssistanceConfig() AssistanceConfig {
	return s.AssistanceOver(DefaultAssistanceConfig())
}
