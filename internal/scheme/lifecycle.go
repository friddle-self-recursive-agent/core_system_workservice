package scheme

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/scheme_define"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Native declarations and interpreted changes share the active registry. They
// survive a Scheme reload without patching the user's stored root YAML.
var lifecycleEvents = []string{schemelib.EventTypeSystemChannel}

// MustBuiltinKinds is only for embedded declarations under build-time checks.
// Per-instance loads get independent maps and never edit the stored root.
func MustBuiltinKinds(raw []byte) []Kind {
	reg, err := Load(raw)
	if err != nil {
		panic(err)
	}
	return reg.Spec.Kinds
}

func (s *Scheme) EnableLifecycle() {
	for _, k := range MustBuiltinKinds([]byte(schemedef.Lifecycle)) {
		if k.Name == DocumentKind {
			continue
		}
		if _, err := s.Lookup(k.Name); err != nil {
			s.RegisterRuntimeKind(k)
		}
	}
	s.mu.Lock()
	s.lifecycle = true
	s.mu.Unlock()
}
