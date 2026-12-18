package scheme

import "fmt"

// WorkflowRuleRefs distinguishes legacy installations from an explicit empty policy.
func (s *Scheme) WorkflowRuleRefs(key string) ([]string, bool, error) {
	if s == nil {
		return nil, false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, configured := s.Spec.Runtime["workflowRuleBindings"]
	if !configured {
		return nil, false, nil
	}
	bindings, ok := raw.(map[string]any)
	if !ok {
		return nil, true, fmt.Errorf("workflowRuleBindings 必须是工作流引用映射")
	}
	value, found := bindings[key]
	if !found {
		return nil, true, nil
	}
	list, ok := value.([]any)
	refs := asStringList(value)
	if !ok || len(refs) != len(list) {
		return nil, true, fmt.Errorf("%s 的规则引用必须是非空字符串列表", key)
	}
	return refs, true, nil
}
