package scheme

import "github.com/friddle-self-recursive-agent/core_system_workservice/internal/collector"

// CollectorPolicy reads a complete snapshot. Changes take effect on the next poll.
func (s *Scheme) CollectorPolicy() (collector.Policy, error) {
	if s == nil {
		return collector.Policy{}, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, _ := s.Spec.Runtime["collector"].(map[string]any)
	return collector.Decode(raw)
}
