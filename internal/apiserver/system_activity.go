package apiserver

import (
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Use the same canonical owner as the workflow and work-report lists. A
// shared scope or a name appearing in the note does not establish ownership.
func (d *deps) activityOwner(ctx context.Context, system string) func(string, string) bool {
	if system == "" {
		return nil
	}
	owner := d.workOwner(ctx)
	visible := visibility(ctx).system(system)
	return func(scope, involved string) bool {
		if !visible {
			return false
		}
		for _, raw := range strings.Split(involved, ",") {
			ref := strings.TrimSpace(raw)
			if ref == "System/"+system || owner(workSystem(scope, ref)) == system {
				return true
			}
		}
		return false
	}
}

func (d *deps) systemRunIDs(ctx context.Context, system string) (map[int64]bool, error) {
	if system == "" {
		return nil, nil
	}
	ids := map[int64]bool{}
	if !visibility(ctx).system(system) {
		return ids, nil
	}
	owner := d.workOwner(ctx)
	err := d.visitWorkRuns(ctx, true, func(run workflow.RunRecord) {
		_, name := runScopeSystem(run)
		if owner(name) == system {
			ids[run.Run] = true
		}
	})
	return ids, err
}

// Reverse edges are emitted only for names in the authenticated, visibility-
// filtered Secret listing. Never project auth fields via the public tree.
func secretConsumers(ctx context.Context, providers []*repository.Object, system string) map[string][]string {
	out := map[string][]string{}
	for _, p := range providers {
		if p == nil || p.Scope != "global" || !providerVisible(ctx, p, system) {
			continue
		}
		spec := scheme.SpecOfYAMLDoc(p.Content)
		auth, _ := spec[schemelib.ProviderFieldAuth].(map[string]any)
		secret, _ := auth[schemelib.ProviderSpecAuthFieldSecret].(map[string]any)
		seen := map[string]bool{}
		for _, v := range []any{auth[schemelib.ProviderSpecAuthFieldSecretRef], secret[schemelib.ProviderSpecAuthSecretFieldSource]} {
			ref, _ := v.(string)
			name, ok := strings.CutPrefix(ref, "secret:")
			if ok && name != "" && !seen[name] && !strings.HasPrefix(name, "document/") {
				out[name] = append(out[name], p.Name)
				seen[name] = true
			}
		}
	}
	return out
}
