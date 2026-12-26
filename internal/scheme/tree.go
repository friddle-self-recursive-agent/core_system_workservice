package scheme

// TreeLimits controls the maximum nesting levels of the two hierarchy trees:
// the System parent/child tree and the design-document parentRef tree. Both
// default to six levels (root = level 1) and can be tuned through
// spec.runtime.systemTree.maxDepth and spec.runtime.docHierarchy.maxDepth.
type TreeLimits struct {
	SystemMaxDepth int `json:"systemMaxDepth" yaml:"systemMaxDepth"`
	DocMaxDepth    int `json:"docMaxDepth" yaml:"docMaxDepth"`
}

const DefaultTreeMaxDepth = 6

func DefaultTreeLimits() TreeLimits {
	return TreeLimits{SystemMaxDepth: DefaultTreeMaxDepth, DocMaxDepth: DefaultTreeMaxDepth}
}

// TreeLimits overlays the root scheme's runtime limits on the defaults.
// Missing or malformed values keep the default instead of becoming zero.
func (s *Scheme) TreeLimits() TreeLimits {
	out := DefaultTreeLimits()
	if s == nil || s.Spec.Runtime == nil {
		return out
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if rt, _ := s.Spec.Runtime["systemTree"].(map[string]any); rt != nil {
		if v, ok := intLeaf(rt, "maxDepth"); ok && v > 0 {
			out.SystemMaxDepth = v
		}
	}
	if rt, _ := s.Spec.Runtime["docHierarchy"].(map[string]any); rt != nil {
		if v, ok := intLeaf(rt, "maxDepth"); ok && v > 0 {
			out.DocMaxDepth = v
		}
	}
	return out
}
