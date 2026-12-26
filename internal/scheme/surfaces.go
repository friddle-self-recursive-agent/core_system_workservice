package scheme

import "time"

// SurfacesConfig is the effective spec.runtime.surfaces policy projection. The
// Surface Manager reads it through SurfacesOver on every admission/attach, so
// updates made through /v1/scheme/tunable take effect without a restart.
type SurfacesConfig struct {
	Enabled                bool
	AllowedKinds           []string
	TTL                    time.Duration
	TicketTTL              time.Duration
	MaxActivePerRun        int
	SingleController       bool
	AllowTakeover          bool
	OpenDefault            string
	AutoPopup              string
	RequireUserGesture     bool
	AllowedExternalSchemes []string
	AllowOrigins           []string
	BlockPrivateNetwork    bool
	DisplayDestination     bool
	ExternalAutoPopup      bool
}

// SurfacesOver overlays spec.runtime.surfaces onto base leaf by leaf. Missing
// leaves keep base; invalid enum/duration values are ignored (fail-safe base).
func (s *Scheme) SurfacesOver(base SurfacesConfig) SurfacesConfig {
	if s == nil || s.Spec.Runtime == nil {
		return base
	}
	rt, _ := s.Spec.Runtime["surfaces"].(map[string]any)
	if rt == nil {
		return base
	}
	out := base
	if v, ok := boolLeaf(rt, "enabled"); ok {
		out.Enabled = v
	}
	if v, ok := durationLeaf(rt, "ttl"); ok && v > 0 {
		out.TTL = v
	}
	if v, ok := durationLeaf(rt, "ticketTTL"); ok && v > 0 {
		out.TicketTTL = v
	}
	if v, ok := intLeaf(rt, "maxActivePerRun"); ok && v > 0 {
		out.MaxActivePerRun = v
	}
	if v, ok := boolLeaf(rt, "singleController"); ok {
		out.SingleController = v
	}
	if v, ok := boolLeaf(rt, "allowTakeover"); ok {
		out.AllowTakeover = v
	}
	if v, ok := stringListLeaf(rt, "allowedKinds"); ok {
		out.AllowedKinds = v
	}
	if open, ok := rt["open"].(map[string]any); ok {
		if v, ok := stringLeaf(open, "default"); ok && (v == "card" || v == "modal" || v == "newTab" || v == "deny") {
			out.OpenDefault = v
		}
		if v, ok := stringLeaf(open, "autoPopup"); ok && (v == "never" || v == "trusted" || v == "any") {
			out.AutoPopup = v
		}
		if v, ok := boolLeaf(open, "requireUserGesture"); ok {
			out.RequireUserGesture = v
		}
		if v, ok := stringListLeaf(open, "allowedExternalSchemes"); ok {
			out.AllowedExternalSchemes = v
		}
		if v, ok := stringListLeaf(open, "allowOrigins"); ok {
			out.AllowOrigins = v
		}
		if v, ok := boolLeaf(open, "blockPrivateNetwork"); ok {
			out.BlockPrivateNetwork = v
		}
		if v, ok := boolLeaf(open, "displayDestination"); ok {
			out.DisplayDestination = v
		}
	}
	if trust, ok := rt["trust"].(map[string]any); ok {
		if ext, ok := trust["externalConnector"].(map[string]any); ok {
			if v, ok := boolLeaf(ext, "autoPopup"); ok {
				out.ExternalAutoPopup = v
			}
		}
	}
	return out
}

// stringListLeaf reads a YAML/JSON string list (or comma separated string for
// scheme editors that use scalar shorthand). Missing/invalid returns false.
func stringListLeaf(m map[string]any, key string) ([]string, bool) {
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil, false
	}
	switch v := raw.(type) {
	case []string:
		return append([]string(nil), v...), true
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			if s = trimSpaceString(s); s != "" {
				out = append(out, s)
			}
		}
		return out, true
	case string:
		var out []string
		for _, part := range splitComma(v) {
			if part != "" {
				out = append(out, part)
			}
		}
		return out, true
	}
	return nil, false
}

func trimSpaceString(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

func splitComma(s string) []string {
	var out []string
	cur := ""
	for i := 0; i < len(s); i++ {
		if s[i] == ',' {
			out = append(out, trimSpaceString(cur))
			cur = ""
		} else {
			cur += string(s[i])
		}
	}
	out = append(out, trimSpaceString(cur))
	return out
}
