package sessionpolicy

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

var catalogSegment = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func checkWorkflowBindings(scope, name string, r Rule) error {
	if len(r.LegacyBindings) == 0 && len(r.DesignSections) == 0 && r.SharedWorkflowsOnly == nil && len(r.SystemLimits) == 0 {
		return nil
	}
	if scope != "global" || name != WorkflowRunPolicy {
		return errors.New("工作流归属限制、设计栏目和存量绑定只能写入全局工作流运行规则")
	}
	if err := lifecycle.CheckSystemLimits(r.SystemLimits); err != nil {
		return err
	}
	sections := map[string]bool{}
	for _, section := range r.DesignSections {
		id := section.Scope + "/" + section.Key
		if (section.Scope != "global" && section.Scope != "system") || !catalogSegment.MatchString(section.Key) || sections[id] || strings.TrimSpace(section.Title) == "" {
			return errors.New("工作流设计栏目需要 global 或 system 作用域、唯一标识及标题")
		}
		sections[id] = true
	}
	seen := map[string]bool{}
	for _, b := range r.LegacyBindings {
		kind, owner, n, err := Split(b.SourceRef)
		if err != nil || kind != schemelib.KindWorkflow || !catalogSegment.MatchString(owner) || !catalogSegment.MatchString(n) || seen[b.SourceRef] || b.SourceRevision == nil || *b.SourceRevision < 1 || !catalogSegment.MatchString(b.Family) || strings.Contains(b.Family, "..") || b.System != "" && !catalogSegment.MatchString(b.System) {
			return errors.New("存量工作流需要唯一来源引用、正版本、合法的系统作用域和用途名")
		}
		scope := "global"
		if b.System != "" {
			scope = "system"
		}
		if b.DesignKey != "" && !sections[scope+"/"+b.DesignKey] {
			return errors.New("工作流设计栏目与来源作用域不符")
		}
		seen[b.SourceRef] = true
	}
	return nil
}

// A catalog name is a query key, never an execution target. Do not substitute
// this value in plan references, run history, delete operations or replay.
type WorkflowCatalogEntry struct {
	System    string `json:"system,omitempty"`
	Family    string `json:"family"`
	DesignKey string `json:"designKey,omitempty"`
	Revision  int64  `json:"-"`
}

func (e WorkflowCatalogEntry) Key() string {
	if e.System == "" {
		return e.Family
	}
	return e.System + "/" + e.Family
}

func (e WorkflowCatalogEntry) KeyForDesign() string {
	if e.System == "" {
		return "global/" + e.DesignKey
	}
	return e.System + "/" + e.DesignKey
}

type WorkflowCatalog map[string]WorkflowCatalogEntry

type WorkflowDesignSection struct {
	schemelib.RuleSchemeSpecDesignSectionsItem
	System string `json:"system,omitempty"`
}
type WorkflowDirectory struct {
	Entries  WorkflowCatalog
	Sections []WorkflowDesignSection
}

func ReadWorkflowCatalog(ctx context.Context, src lifecycle.Reader) WorkflowCatalog {
	return ReadWorkflowDirectory(ctx, src).Entries
}

func ReadWorkflowDirectory(ctx context.Context, src lifecycle.Reader) WorkflowDirectory {
	var out WorkflowDirectory
	if src == nil {
		return out
	}
	var rule Rule
	if _, err := Read(ctx, src, "RuleScheme/global/"+WorkflowRunPolicy, &rule); err != nil || (len(rule.LegacyBindings) == 0 && len(rule.DesignSections) == 0) || checkWorkflowBindings("global", WorkflowRunPolicy, rule) != nil {
		return out
	}
	systems, err := lifecycle.LoadWorkflowSystems(ctx, src)
	if err != nil {
		return out
	}
	rows, err := src.List(ctx, schemelib.KindWorkflow, "")
	if err != nil {
		return out
	}
	revisions := map[string]int64{}
	for _, o := range rows {
		if o != nil && o.Kind == schemelib.KindWorkflow {
			revisions[lifecycle.ID(o)] = o.ResourceVersion
		}
	}
	var names []string
	for _, system := range systems.Tree.All() {
		if systems.Shared(system) {
			names = append(names, system)
		}
	}
	sort.Strings(names)
	for _, system := range append(names, "") {
		for _, section := range rule.DesignSections {
			if (system == "") == (section.Scope == "global") {
				out.Sections = append(out.Sections, WorkflowDesignSection{section, system})
			}
		}
	}
	result := WorkflowCatalog{}
	for _, b := range rule.LegacyBindings {
		if revisions[b.SourceRef] != int64(*b.SourceRevision) {
			continue
		}
		_, scope, _, _ := Split(b.SourceRef)
		owner := systems.ScopeSystem(scope)
		system := b.System
		if scope != "global" {
			if owner == "" {
				continue
			}
			if system != "" && !systems.Tree.Contains(system, owner) {
				continue
			}
			if system == "" {
				system = owner
			}
		} else if system != "" && !systems.Tree.Has(system) {
			continue
		}
		if system != "" && !systems.Tree.Has(system) {
			continue
		}
		result[b.SourceRef] = WorkflowCatalogEntry{System: system, Family: b.Family, DesignKey: b.DesignKey, Revision: revisions[b.SourceRef]}
	}
	out.Entries = result
	return out
}
