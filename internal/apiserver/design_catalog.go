package apiserver

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/yamldoc"
)

type designCatalogRow struct {
	docrepo.File
	Title         string         `json:"title"`
	DocType       string         `json:"docType,omitempty"`
	DocRole       string         `json:"docRole,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	Scope         string         `json:"scope,omitempty"`
	System        string         `json:"system,omitempty"`
	Tags          []string       `json:"tags,omitempty"`
	TagRelevance  map[string]int `json:"tagRelevance,omitempty"`
	ReadOnly      bool           `json:"readOnly,omitempty"`
	Scopes        []string       `json:"scopes,omitempty"`
	Group         string         `json:"system_group,omitempty"`
	ReferenceOnly bool           `json:"referenceOnly,omitempty"`
	// Unified document version/status model (see internal/docstatus).
	Status          string   `json:"status,omitempty"`
	EffectiveStatus string   `json:"effectiveStatus,omitempty"`
	BaseStatus      string   `json:"baseStatus,omitempty"`
	Version         string   `json:"version,omitempty"`
	Draft           bool     `json:"draft,omitempty"`
	DraftUpdatedAt  string   `json:"draftUpdatedAt,omitempty"`
	DraftBaseSha    string   `json:"draftBaseSha,omitempty"`
	DocScope        string   `json:"docScope,omitempty"`
	Environments    []string `json:"environments,omitempty"`
	// Disabled 停用态（侧车 disabled: true）：缺省不进目录与搜索，只在 disabled=1 / includeDisabled=1 时出现。
	Disabled                        bool         `json:"disabled,omitempty"`
	Parent                          *designLink  `json:"parent,omitempty"`
	ChildCount                      int          `json:"childCount,omitempty"`
	Depth                           int          `json:"depth,omitempty"`
	Children                        []designLink `json:"-"`
	parentKey, order, storageSystem string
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
	desc := contextidx.DescribeRepoDesignDoc(file.Repo, file.Path, content.Body)
	snap := docstatus.SnapshotOf(desc.DocType, string(content.Sidecar), file.Sha, false, "", "", desc.Environments...)
	row := designCatalogRow{storageSystem: desc.StorageSystem, File: file, Title: desc.Title, DocType: desc.DocType, Summary: desc.Summary, Scope: desc.Scope,
		System: desc.System, Group: desc.SystemGroup, ReferenceOnly: snap.ReferenceOnly, ReadOnly: file.Repo == builtinDesignRepo && !file.BuiltinEditable}
	row.parentKey, _ = docrepo.ParentKey(file.Repo, desc.ParentRef)
	parts := strings.Split(file.Path, "/")
	if row.Group == "" && len(parts) > 2 && parts[0] == "systems" {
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
	if row.System == "" && row.Group == "" && strings.HasPrefix(row.Scope, "systems/") {
		row.System, _, _ = strings.Cut(strings.TrimPrefix(row.Scope, "systems/"), "/")
	}
	if row.Scope == "" && row.System != "" {
		row.Scope = "systems/" + row.System
	}
	if row.Scope == "" {
		switch {
		case file.Repo == builtinDesignRepo:
			row.Scope = "builtin"
		case parts[0] == "concepts" || parts[0] == "rule" || parts[0] == "connector-design":
			row.Scope = "global"
		}
	}
	row.applySnapshot(snap)
	side, _ := repository.ReadSidecarMetadata(string(content.Sidecar))
	row.Disabled = side.Disabled
	var front repository.SidecarMetadata
	if bytes.HasPrefix(content.Body, []byte("---")) && (bytes.Contains(content.Body, []byte("tagRelevance:")) || bytes.Contains(content.Body, []byte("relevance:"))) {
		front, _ = repository.ReadSidecarMetadata(string(yamldoc.FirstDocument(content.Body)))
	}
	for _, tag := range side.Tags {
		desc.Tags = append(desc.Tags, contextidx.Tag{Tag: tag.Tag, TagType: tag.TagType})
	}
	for _, tag := range desc.Tags {
		if key := tag.Key(); key != "" && !slices.Contains(row.Tags, key) {
			row.Tags = append(row.Tags, key)
			n, ok := front.TagScore(tag.Tag, tag.TagType)
			if !ok {
				n, ok = side.TagScore(tag.Tag, tag.TagType)
			}
			if ok {
				if row.TagRelevance == nil {
					row.TagRelevance = make(map[string]int)
				}
				row.TagRelevance[key] = n
			}
		}
	}
	return row
}

// 停用文档的读面开关（搜索与目录缺省不出现）：
//   - disabled=1：只看停用文档（恢复入口——否则停用文档只能靠直链找回）；
//   - includeDisabled=1：停用与在用都看（管理视角）。
func designIncludeDisabled(q url.Values) bool {
	return q.Get("includeDisabled") == "1" || q.Get("disabled") == "1"
}

func designOnlyDisabled(q url.Values) bool {
	return q.Get("disabled") == "1" && q.Get("includeDisabled") != "1"
}

func (r *designCatalogRow) applySnapshot(snap docstatus.Snapshot) {
	r.Status = snap.Status
	r.EffectiveStatus = snap.EffectiveStatus
	r.BaseStatus = snap.BaseStatus
	r.Version = snap.Version
	r.Draft = snap.Draft
	r.DraftUpdatedAt = snap.DraftUpdatedAt
	r.DraftBaseSha = snap.DraftBaseSha
	r.DocScope = snap.DocScope
	r.Environments = snap.Environments
	r.ReferenceOnly = snap.ReferenceOnly
	r.Disabled = snap.Disabled
}

func serveDesignCatalogue(w http.ResponseWriter, r *http.Request, docs DesignDocs, files []docrepo.File, sch *scheme.Scheme, facets systemFacets, drafts ...DraftStaging) {
	q := r.URL.Query()
	page, err := pagination.Parse(q, "design-catalogue")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	contents := readDesignCatalogContents(r.Context(), docs, files)
	var draftStore DraftStaging
	if len(drafts) > 0 {
		draftStore = drafts[0]
	}
	rows := make([]designCatalogRow, 0, len(files))
	types := map[string]int{}
	scopes, systems, tags := map[string]int{}, map[string]int{}, map[string]int{}
	groups := map[string]int{}
	names := facets.names()
	for _, n := range names {
		scopes[n] = 0
	}
	visible := make([]designCatalogRow, 0, len(files))
	includeDisabled, onlyDisabled := designIncludeDisabled(q), designOnlyDisabled(q)
	for _, file := range files {
		row := designCatalogueRow(file, contents[file])
		if draftStore != nil {
			if has, updatedAt, baseSha := draftInfoOf(draftStore, file.Repo, file.Path); has {
				snap := docstatus.SnapshotOf(row.DocType, string(contents[file].Sidecar), file.Sha, true, updatedAt, baseSha, row.Environments...)
				row.applySnapshot(snap)
			}
		}
		if (!includeDisabled && row.Disabled) || (onlyDisabled && !row.Disabled) {
			continue
		}
		if sch != nil {
			if typ, ok := sch.LookupDocType(row.DocType); ok {
				row.DocRole = typ.EffectiveRole()
				if typ.IsRuntimeDoc() || typ.Category == "audit" {
					continue
				}
			}
		}
		if row.System == "" && row.Group == "" {
			row.System = facets.owner(row.Scope)
		}
		if row.System == "" && row.Group == "" && !row.ReadOnly {
			row.System = facets.owner(file.Path)
		}
		if !visibility(r.Context()).designAccess(row.System, row.Group, row.storageSystem) {
			continue
		}
		v := facets.forSystem(row.System, row.Scope)
		row.Scopes = v.Scopes
		if row.System != "" {
			row.Group = v.Group
			if row.Group == "" {
				row.Group = "ungrouped"
			}
		}
		visible = append(visible, row)
	}
	ordered := designHierarchy(visible)
	if ref := q.Get("familyOf"); ref != "" {
		for _, row := range ordered {
			if docrepo.ObjectKey(row.Repo, row.Path) == ref {
				writeJSON(w, 200, map[string]any{"parent": row.Parent, "children": row.Children})
				return
			}
		}
		writeDesignDocErr(w, docrepo.ErrNotFound)
		return
	}
	for _, row := range ordered {
		if q.Get("repo") != "" && row.Repo != q.Get("repo") {
			continue
		}
		if term := q.Get("q"); !pagination.Matches(term, row.Title, row.DocType, row.Group, row.System, row.Summary, row.Path, row.Repo, strings.Join(row.Tags, " ")) &&
			!(row.ReferenceOnly && matchesReferenceBody(docs, row, contents[row.File], term)) {
			continue
		}
		for _, sc := range row.Scopes {
			scopes[sc]++
		}
		if sc := q.Get("scope"); sc != "" && !slices.Contains(row.Scopes, sc) && (slices.Contains(names, sc) || row.Scope != sc) {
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
		if row.DocType != "" && (q.Get("tag") == "" || slices.Contains(row.Tags, q.Get("tag"))) {
			types[row.DocType]++
		}
		if typ := q.Get("docType"); typ != "" && row.DocType != typ {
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
	rows, next, more := pageDesignRows(rows, page, q.Get("tree") == "1")
	response := map[string]any{"count": count, "docs": rows, "scopeCounts": scopes, "groupCounts": groups, "systemCounts": systems, "tagCounts": tags, "docTypeCounts": types}
	response["tagRelevanceDefault"] = sch.TagRelevanceDefault()
	page.Add(response, rows, next, more)
	writeJSON(w, http.StatusOK, response)
}

func matchesReferenceBody(docs DesignDocs, row designCatalogRow, content docrepo.CatalogContent, term string) bool {
	if pagination.Matches(term, string(content.Body)) {
		return true
	}
	if !content.Truncated {
		return false
	}
	doc, err := docs.Read(row.Repo, row.Path)
	return err == nil && doc != nil && doc.Sha == row.Sha && pagination.Matches(term, string(catalogDocBytes(doc)))
}

// Tree clients page over complete visible families. Filtering and ACLs
// have already been applied. Ordinary catalogue clients still page by file.
func pageDesignRows(rows []designCatalogRow, page pagination.Options, tree bool) ([]designCatalogRow, string, bool) {
	key := func(r designCatalogRow) string { return r.order }
	if !tree || !page.Active {
		return pagination.Slice(rows, page, key)
	}
	var roots []designCatalogRow
	seen := map[string]bool{}
	members := map[string][]designCatalogRow{}
	for _, row := range rows {
		root := row.order
		if row.Depth > 0 {
			root = root[:strings.LastIndexByte(root, 0)]
		}
		if !seen[root] {
			seen[root] = true
			roots = append(roots, designCatalogRow{order: root})
		}
		members[root] = append(members[root], row)
	}
	roots, next, more := pagination.Slice(roots, page, key)
	result := []designCatalogRow{}
	for _, root := range roots {
		result = append(result, members[root.order]...)
	}
	return result, next, more
}
