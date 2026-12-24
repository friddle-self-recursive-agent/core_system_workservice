package apiserver

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type workFields struct {
	Pages         map[string]int `json:"pages,omitempty"`
	System        string         `json:"system,omitempty"`
	Tags          []string       `json:"tags,omitempty"`
	Category      string         `json:"category,omitempty"`
	Source        string         `json:"source,omitempty"`
	SourceRun     int64          `json:"sourceRun,omitempty"`
	SourceSession string         `json:"sourceSession,omitempty"`
}

type workFacets map[string]map[string]int

func (f workFacets) count(key, value string) {
	if value == "" {
		return
	}
	if f[key] == nil {
		f[key] = map[string]int{}
	}
	f[key][value]++
}
func (f workFacets) add(scope string, w workFields) {
	f.count("scope", scope)
	f.count("system", w.System)
	f.count("category", w.Category)
	f.count("source", w.Source)
	for _, tag := range w.Tags {
		f.count("tag", tag)
	}
}
func (w workFields) matches(q url.Values, scope string) bool {
	return (q.Get("scope") == "" || q.Get("scope") == scope) &&
		(q.Get("system") == "" || q.Get("system") == w.System) &&
		(q.Get("tag") == "" || slices.Contains(w.Tags, q.Get("tag"))) &&
		(q.Get("category") == "" || q.Get("category") == w.Category) &&
		(q.Get("source") == "" || q.Get("source") == w.Source)
}

func workValue(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func workSystem(scope, ref string) string {
	project := func(s string) string {
		switch s {
		case "global", "builtin", "*", "system", "":
			return ""
		}
		return s
	}
	if parts := strings.Split(ref, "/"); len(parts) >= 3 && parts[0] != "" {
		if parts[0] != "DesignDoc" || strings.Contains(ref, "/systems/") {
			if s := project(lifecycle.SystemOf(ref)); s != "" {
				return s
			}
		}
	}
	return project(lifecycle.SystemOf(scope))
}

// Extract only declared fields from the same front matter used by the catalogue.
func workMetadata(kind, scope string, content []byte) (workFields, catalogMeta) {
	m, spec, metadata := catalogFields(kind, content)
	labels, _ := metadata["labels"].(map[string]any)
	scalar := func(value any) string {
		switch v := value.(type) {
		case string:
			return strings.TrimSpace(v)
		case int:
			return strconv.Itoa(v)
		}
		return ""
	}
	var systemTag string
	for _, tag := range m.tags {
		if system, ok := strings.CutPrefix(tag, "system:"); ok {
			systemTag = system
			break
		}
	}
	m.target = workValue(scalar(spec[schemelib.CatalogFieldTarget]), scalar(spec[schemelib.CatalogFieldInvolved]), m.target)
	triggerRun := scalar(labels["core/trigger-run"])
	m.run, _ = strconv.Atoi(workValue(scalar(spec[schemelib.CatalogFieldRun]), triggerRun))
	w := workFields{Tags: m.tags,
		System:   workValue(scalar(spec[schemelib.CatalogFieldSystem]), scalar(labels["core/system"]), systemTag, m.owner, workSystem(scope, m.target)),
		Category: workValue(scalar(spec[schemelib.CatalogFieldCategory]), scalar(labels["core/category"]), scalar(labels["core/trigger-kind"])),
	}
	if kind == schemelib.KindVerifyReport || kind == schemelib.KindAcceptanceDoc {
		if counts, ok := spec[schemelib.CatalogFieldSummary].(map[string]any); ok {
			w.Pages = map[string]int{}
			for _, key := range []string{"pages", "ok", "fail"} {
				if n, ok := counts[key].(int); ok {
					w.Pages[key] = n
				}
			}
		}
	}
	if kind == proposalKind {
		run, _ := strconv.ParseInt(workValue(triggerRun, scalar(spec[schemelib.ProposalFieldSourceRun]), scalar(spec[schemelib.CatalogFieldRun])), 10, 64)
		session := workValue(scalar(labels["core/chat-session"]), scalar(spec[schemelib.ProposalFieldSourceSession]), scalar(spec[schemelib.ProposalFieldSessionId]))
		origin := workValue(scalar(labels["core/origin"]), scalar(spec[schemelib.ProposalFieldOrigin]))
		switch {
		case run > 0:
			w.Source, w.SourceRun = "workflow", run
		case session != "":
			w.Source, w.SourceSession = "chat", session
		case origin == "workflow" || origin == "workflow-engine":
			w.Source = "workflow"
		case origin == "chat":
			w.Source = "chat"
		case origin == "manual" || origin == "console":
			w.Source = "manual"
		default:
			w.Source = "unknown"
		}
	}
	return w, m
}
