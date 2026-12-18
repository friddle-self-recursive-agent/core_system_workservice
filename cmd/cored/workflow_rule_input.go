package main

import (
	"fmt"
	"strings"
	"sync"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

var builtinRuleScheme = sync.OnceValues(func() (*scheme.Scheme, error) {
	return scheme.Load(setup.DefaultScheme())
})

// Resolve only bundled policies. An instance binding cannot read another repo.
func workflowRuleInputs(s *scheme.Scheme, run workflow.RunRecord) (map[string]string, []string, error) {
	key := "Workflow/" + run.WorkflowScope + "/" + run.Workflow
	refs, declared, err := s.WorkflowRuleRefs(key)
	if err != nil {
		return nil, nil, err
	}
	if !declared {
		defaults, err := builtinRuleScheme()
		if err != nil {
			return nil, nil, err
		}
		refs, _, err = defaults.WorkflowRuleRefs(key)
		if err != nil {
			return nil, nil, err
		}
	}
	if len(refs) == 0 {
		return nil, nil, nil
	}
	docs := apiserver.WithBundledDesignDocs(nil)
	policies := make(map[string]string, len(refs))
	budget := 48 << 10
	for _, ref := range refs {
		name, ok := strings.CutPrefix(ref, "DesignDoc/cored-builtin/rule/")
		if !ok || strings.ContainsAny(name, "/\\") || !strings.HasSuffix(name, ".md") {
			return nil, nil, fmt.Errorf("%s 的内置规则引用无效", key)
		}
		doc, err := docs.Read("cored-builtin", "rule/"+name)
		if err != nil || doc == nil || strings.TrimSpace(doc.ContentStr) == "" || len(doc.ContentStr) > budget {
			return nil, nil, fmt.Errorf("%s 的内置规则不可读或超出限制", key)
		}
		policies[ref] = workflow.RedactSecrets(doc.ContentStr)
		budget -= len(doc.ContentStr)
	}
	return policies, refs, nil
}
