package sessionpolicy

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

var catalogSegment = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func checkWorkflowBindings(scope, name string, r Rule) error {
	if len(r.LegacyBindings) == 0 {
		return nil
	}
	if scope != "global" || name != WorkflowRunPolicy {
		return errors.New("存量工作流绑定只可写入全局工作流运行规则")
	}
	seen := map[string]bool{}
	for _, b := range r.LegacyBindings {
		kind, owner, n, err := Split(b.SourceRef)
		if err != nil || kind != "Workflow" || !catalogSegment.MatchString(owner) || !catalogSegment.MatchString(n) || seen[b.SourceRef] || b.SourceRevision == nil || *b.SourceRevision < 1 || !catalogSegment.MatchString(b.Family) || strings.Contains(b.Family, "..") || b.SystemGroup != "" && !catalogSegment.MatchString(b.SystemGroup) {
			return errors.New("存量工作流需要唯一来源引用、正版本、合法的系统组和用途名")
		}
		seen[b.SourceRef] = true
	}
	return nil
}

// A catalog name is a query key, never an execution target. Do not substitute
// this value in plan references, run history, delete operations or replay.
type WorkflowCatalogEntry struct {
	Group  string `json:"system_group,omitempty"`
	Family string `json:"family"`
}

func (e WorkflowCatalogEntry) Key() string {
	if e.Group == "" {
		return e.Family
	}
	return e.Group + "/" + e.Family
}

type WorkflowCatalog map[string]WorkflowCatalogEntry

func ReadWorkflowCatalog(ctx context.Context, src lifecycle.Reader) WorkflowCatalog {
	if src == nil {
		return nil
	}
	var rule Rule
	if _, err := Read(ctx, src, "RuleScheme/global/"+WorkflowRunPolicy, &rule); err != nil || len(rule.LegacyBindings) == 0 || checkWorkflowBindings("global", WorkflowRunPolicy, rule) != nil {
		return nil
	}
	groups, err := lifecycle.LoadWorkflowGroups(ctx, src)
	if err != nil {
		return nil
	}
	rows, err := src.List(ctx, schemelib.KindWorkflow, "")
	if err != nil {
		return nil
	}
	revisions := map[string]int64{}
	for _, o := range rows {
		if o != nil && o.Kind == schemelib.KindWorkflow {
			revisions[lifecycle.ID(o)] = o.ResourceVersion
		}
	}
	result := WorkflowCatalog{}
	for _, b := range rule.LegacyBindings {
		if revisions[b.SourceRef] != int64(*b.SourceRevision) {
			continue
		}
		_, scope, _, _ := Split(b.SourceRef)
		group := groups.Members[scope]
		if groups.Groups[scope] {
			group = scope
		}
		if scope != "global" && group != b.SystemGroup || b.SystemGroup != "" && !groups.Groups[b.SystemGroup] {
			continue
		}
		result[b.SourceRef] = WorkflowCatalogEntry{Group: b.SystemGroup, Family: b.Family}
	}
	return result
}
