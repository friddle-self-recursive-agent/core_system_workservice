package apiserver

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type designCatalogRow struct {
	docrepo.File
	Title    string   `json:"title"`
	Summary  string   `json:"summary,omitempty"`
	Scope    string   `json:"scope,omitempty"`
	System   string   `json:"system,omitempty"`
	Scopes   []string `json:"scopes,omitempty"`
	Group    string   `json:"system_group,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	ReadOnly bool     `json:"readOnly,omitempty"`
}

func readDesignCatalogContents(ctx context.Context, source DesignDocs, files []docrepo.File) map[docrepo.File]docrepo.CatalogContent {
	if bulk, ok := source.(interface {
		CatalogContents(context.Context, []docrepo.File) map[docrepo.File]docrepo.CatalogContent
	}); ok {
		return bulk.CatalogContents(ctx, files)
	}
	rows := make(map[docrepo.File]docrepo.CatalogContent, len(files))
	if source == nil {
		return rows
	}
	for _, f := range files {
		if ctx.Err() != nil {
			break
		}
		var row docrepo.CatalogContent
		if doc, err := source.Read(f.Repo, f.Path); err == nil && doc != nil {
			row.Body = catalogDocBytes(doc)
		}
		if doc, err := source.ReadSidecar(f.Repo, f.Path+".metadatainfo"); err == nil && doc != nil {
			row.Sidecar = catalogDocBytes(doc)
		}
		rows[f] = row
	}
	return rows
}

func catalogDocBytes(doc *docrepo.Doc) []byte {
	if doc.Content != nil {
		return doc.Content
	}
	return []byte(doc.ContentStr)
}

func designCatalogueRow(file docrepo.File, content docrepo.CatalogContent) designCatalogRow {
	desc := contextidx.DescribeDesignDoc(file.Path, content.Body)
	row := designCatalogRow{File: file, Title: desc.Title, Summary: desc.Summary, Scope: desc.Scope,
		System: desc.System, ReadOnly: file.Repo == builtinDesignRepo}
	parts := strings.Split(file.Path, "/")
	if len(parts) > 2 && parts[0] == "systems" {
		if row.System == "" {
			row.System = parts[1]
		}
		if row.Scope == "" {
			row.Scope = strings.Join(parts[:2], "/")
			if len(parts) > 4 && parts[2] == "instances" {
				row.Scope = strings.Join(parts[:4], "/")
			}
		}
	}
	if len(parts) > 2 && parts[0] == "workflow-design" && row.Scope == "" {
		row.Scope = strings.Join(parts[1:len(parts)-1], "/")
	}
	if row.System == "" && strings.HasPrefix(row.Scope, "systems/") {
		row.System, _, _ = strings.Cut(strings.TrimPrefix(row.Scope, "systems/"), "/")
	}
	if row.Scope == "" && row.System != "" {
		row.Scope = "systems/" + row.System
	}
	if row.Scope == "" {
		switch {
		case row.ReadOnly:
			row.Scope = "builtin"
		case parts[0] == "concepts" || parts[0] == "rule" || parts[0] == "connector-design":
			row.Scope = "global"
		}
	}
	tags, _, _ := repository.ParseSidecarMeta(string(content.Sidecar))
	for _, tag := range tags {
		desc.Tags = append(desc.Tags, contextidx.Tag{Tag: tag.Tag, TagType: tag.TagType})
	}
	for _, tag := range desc.Tags {
		if key := tag.Key(); key != "" && !slices.Contains(row.Tags, key) {
			row.Tags = append(row.Tags, key)
		}
	}
	return row
}

func serveDesignCatalogue(w http.ResponseWriter, r *http.Request, docs DesignDocs, files []docrepo.File, facets systemFacets) {
	q := r.URL.Query()
	page, err := pagination.Parse(q, "design-catalogue")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	contents := readDesignCatalogContents(r.Context(), docs, files)
	rows := make([]designCatalogRow, 0, len(files))
	scopes, systems, tags := map[string]int{}, map[string]int{}, map[string]int{}
	groups := map[string]int{}
	names := facets.names()
	for _, n := range names {
		scopes[n] = 0
	}
	for _, file := range files {
		row := designCatalogueRow(file, contents[file])
		if row.System == "" {
			row.System = facets.owner(row.Scope)
		}
		if row.System == "" && !row.ReadOnly {
			row.System = facets.owner(file.Path)
		}
		v := facets.forSystem(row.System, row.Scope)
		row.Scopes = v.Scopes
		row.Group = v.Group
		if row.System != "" && row.Group == "" {
			row.Group = "ungrouped"
		}
		if (q.Get("repo") != "" && row.Repo != q.Get("repo")) || !pagination.Matches(q.Get("q"), row.Title, row.Summary, row.Path, row.Repo, strings.Join(row.Tags, " ")) {
			continue
		}
		for _, sc := range v.Scopes {
			scopes[sc]++
		}
		if sc := q.Get("scope"); sc != "" && !slices.Contains(v.Scopes, sc) && (slices.Contains(names, sc) || row.Scope != sc) {
			continue
		}
		if row.Group != "" {
			groups[row.Group]++
		}
		if g := q.Get("system_group"); g != "" && g != row.Group {
			continue
		}
		if row.System != "" {
			systems[row.System]++
		}
		if q.Get("system") != "" && row.System != q.Get("system") {
			continue
		}
		for _, tag := range row.Tags {
			tags[tag]++
		}
		if q.Get("tag") == "" || slices.Contains(row.Tags, q.Get("tag")) {
			rows = append(rows, row)
		}
	}
	count := len(rows)
	rows, next, more := pagination.Slice(rows, page, func(row designCatalogRow) string { return row.Repo + "\x00" + row.Path })
	response := map[string]any{"count": count, "docs": rows, "scopeCounts": scopes, "groupCounts": groups, "systemCounts": systems, "tagCounts": tags}
	page.Add(response, rows, next, more)
	writeJSON(w, http.StatusOK, response)
}
