package apiserver

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func objectMetaKey(o *repository.Object) string { return o.Scope + "\x00" + o.Name }

type providerFilterKey struct{}

func providerOwner(o *repository.Object) string {
	var spec struct {
		System string `yaml:"system"`
	}
	if repository.DecodeObjectSpec(o.Content, &spec) != nil {
		return ""
	}
	if spec.System == "" {
		return "all"
	}
	return spec.System
}
func providerVisible(ctx context.Context, o *repository.Object, system string) bool {
	owner := providerOwner(o)
	return owner == "all" || owner != "" && (system == "" || owner == system) && visibility(ctx).system(owner)
}

func objectMetaPage(ctx context.Context, source ObjectSource, kind, scope, search string, page pagination.Options) ([]*repository.Object, int, string, bool, error) {
	if kind == schemelib.KindProvider {
		rows, err := source.List(ctx, kind, scope)
		if err != nil {
			return nil, 0, "", false, err
		}
		system, _ := ctx.Value(providerFilterKey{}).(string)
		var filtered []*repository.Object
		for _, o := range rows {
			if o != nil && providerVisible(ctx, o, system) && pagination.Matches(search, o.Name, o.Scope, o.Kind) {
				filtered = append(filtered, o)
			}
		}
		pageRows, next, more := pagination.Slice(filtered, page, objectMetaKey)
		return pageRows, len(filtered), next, more, nil
	}
	if paged, ok := source.(interface {
		ListMetaPage(context.Context, string, string, string, string, string, int) ([]*repository.Object, int, error)
	}); page.Active && ok && visibility(ctx) == nil {
		afterScope, afterName, _ := strings.Cut(page.After, "\x00")
		rows, total, err := paged.ListMetaPage(ctx, kind, scope, search, afterScope, afterName, page.Limit+1)
		if err != nil {
			return nil, 0, "", false, err
		}
		rows, next, more := pagination.Finish(rows[:min(len(rows), page.Limit)], page, len(rows) > page.Limit, objectMetaKey)
		return rows, total, next, more, nil
	}
	rows, err := listMetaOrList(source, ctx, kind, scope)
	if err != nil {
		return nil, 0, "", false, err
	}
	rows = visibility(ctx).filter(rows)
	filtered := make([]*repository.Object, 0, len(rows))
	for _, o := range rows {
		if pagination.Matches(search, o.Name, o.Scope, o.Kind) {
			filtered = append(filtered, o)
		}
	}
	rows, next, more := pagination.Slice(filtered, page, objectMetaKey)
	return rows, len(filtered), next, more, nil
}

type objectCatalogRow struct {
	Scopes   []string `json:"scopes"`
	Kind     string   `json:"kind"`
	Scope    string   `json:"scope"`
	Name     string   `json:"name"`
	Revision int64    `json:"resourceVersion"`
	Category string   `json:"category"`
	Service  string   `json:"service"`
	Tags     []string `json:"tags,omitempty"`
	Title    string   `json:"title,omitempty"`
	Target   string   `json:"target,omitempty"`
	Run      int      `json:"run,omitempty"`
	Summary  string   `json:"summary,omitempty"`
}

func objectCatalogKey(o objectCatalogRow) string { return o.Kind + "\x00" + o.Scope + "\x00" + o.Name }

func serveObjectCatalog(w http.ResponseWriter, r *http.Request, objects ObjectSource, sch *scheme.Scheme) {
	if objects == nil || sch == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "对象存储未配置"})
		return
	}
	q := r.URL.Query()
	if !q.Has("limit") && !q.Has("cursor") {
		q.Set("limit", "20")
	}
	page, err := pagination.Parse(q, "object-catalog")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	categories := []string{"design"}
	if q.Has("category") {
		categories = strings.Split(q.Get("category"), ",")
	}
	runtime := map[string]bool{}
	kinds := map[string]bool{}
	for _, typ := range sch.ListDocTypes() {
		runtime[typ.Name] = typ.IsRuntimeDoc() || typ.Category == "audit"
		kinds[typ.Name] = true
	}
	kindRegs := map[string]scheme.Kind{}
	for _, kind := range sch.ListKinds() {
		kinds[kind.Name] = true
		kindRegs[kind.Name] = kind
	}
	scope, kind, service, tag, search := q.Get("scope"), q.Get("kind"), q.Get("service"), q.Get("tag"), strings.TrimSpace(q.Get("q"))
	docs := q.Get("view") == "docs"
	editable := q.Get("view") == "editable"
	browse := q.Get("view") == "browse"
	format := q.Get("format")
	metadataOnly := (docs || browse) && tag == "" && service == "" && (!browse || search == "")
	traces := q.Get("view") == "traces"
	// The traces list consumes identity and revision only. Avoid loading and
	// parsing the content of every object just to page through the references.
	refsOnly := traces && q.Get("fields") == "refs" && search == "" && tag == "" && service == ""
	metadataOnly = metadataOnly || refsOnly
	rows := []objectCatalogRow{}
	kindCounts := map[string]int{}
	serviceCounts := map[string]int{}
	facets := readSystemFacets(r.Context(), objects, sch)
	scopeList := facets.names()
	isFacet := slices.Contains(scopeList, scope)
	storage := scope
	if isFacet {
		storage = ""
	}
	// Owner references can point to a system outside the object's storage
	// namespace (e.g. global code Refs). Resolve them before filtering/paging.
	if isFacet {
		metadataOnly = false
	}
	var registered int
	for name := range kinds {
		if name == attentionObjectKind {
			continue // 此对象由运行时聚合生成。
		}
		if name == schemelib.KindSessionLog {
			continue // 原始对话归会话页。
		}
		if (docs || editable || browse || traces) && (name == "Event" || name == "Secret") {
			continue
		}
		if traces && name != "DesignDoc" {
			typ, ok := sch.LookupDocType(name)
			if !ok || !typ.IsWorkTrace() {
				continue
			}
		}
		reg := kindRegs[name]
		if browse && format != "" && sch.ObjectPresentation(name) != format {
			continue
		}
		if editable && !catalogEditorKind(sch, reg, name) {
			continue
		}
		category := "design"
		if runtime[name] {
			category = "runtime"
		}
		refs, err := listMetaOrList(objects, r.Context(), name, "")
		if err != nil {
			writeObjErr(w, err)
			return
		}
		refs = visibility(r.Context()).filter(refs)
		if !editable {
			registered += len(refs)
		}
		if !slices.Contains(categories, category) {
			continue
		}
		if (!metadataOnly || name == schemelib.KindProvider) && len(refs) > 0 {
			refs, err = objects.List(r.Context(), name, storage)
			if err != nil {
				writeObjErr(w, err)
				return
			}
		}
		for _, o := range refs {
			if !visibility(r.Context()).visible(o.Kind, o.Scope, o.Name) || storage != "" && o.Scope != storage {
				continue
			}
			meta := catalogMetadata(name, o.Content)
			owner := meta.owner
			if name == schemelib.KindProvider {
				if !providerVisible(r.Context(), o, q.Get("system")) {
					continue
				}
				owner = providerOwner(o)
			}
			if name == schemelib.KindServiceDesc {
				owner = o.Name
			}
			view := facets.forObject(name, owner, o.Scope)
			if isFacet && !slices.Contains(view.Scopes, scope) {
				continue
			}
			if editable {
				if !catalogEditorObject(reg, o, meta) {
					continue
				}
				registered++
			}
			if owner == "" {
				owner, _, _ = strings.Cut(strings.TrimPrefix(o.Scope, "systems/"), "/")
			}
			owner = facets.canonical(owner)
			searchHit := pagination.Matches(search, o.Name, o.Kind, o.Scope, owner, meta.title, meta.summary, strings.Join(meta.tags, " "))
			if docs {
				searchHit = pagination.Matches(search, o.Kind+"/"+o.Scope+"/"+o.Name)
			}
			if !searchHit || (tag != "" && !slices.ContainsFunc(meta.tags, func(t string) bool { return t == tag || strings.HasSuffix(t, ":"+tag) })) {
				continue
			}
			shared := name == schemelib.KindProvider && owner == "all"
			if service == "" || service == owner || shared {
				kindCounts[name]++
			}
			if kind == "" || kind == name {
				serviceCounts[owner]++
				if service == "" || service == owner || shared {
					rows = append(rows, objectCatalogRow{Kind: name, Scope: o.Scope, Scopes: view.Scopes, Name: o.Name, Revision: o.ResourceVersion,
						Category: category, Service: owner, Tags: meta.tags, Title: meta.title, Summary: meta.summary, Target: meta.target, Run: meta.run})
				}
			}
		}
	}
	if browse && (format == "" || format == sch.ObjectPresentation(attentionObjectKind)) {

		registered++
		view := facets.forSystem("", attentionObjectScope)
		if tag == "" && service == "" && (storage == "" || storage == attentionObjectScope) &&
			(!isFacet || slices.Contains(view.Scopes, scope)) && slices.Contains(categories, "runtime") &&
			pagination.Matches(search, attentionObjectKind, attentionObjectScope, attentionObjectName, attentionObjectTitle) {
			kindCounts[attentionObjectKind]++
			if kind == "" || kind == attentionObjectKind {
				serviceCounts[attentionObjectScope]++
				rows = append(rows, objectCatalogRow{Kind: attentionObjectKind, Scope: attentionObjectScope, Scopes: view.Scopes,
					Name: attentionObjectName, Category: "runtime", Service: attentionObjectScope, Title: attentionObjectTitle})
			}
		}
	}
	count := len(rows)
	rows, next, more := pagination.Slice(rows, page, objectCatalogKey)
	if metadataOnly && !refsOnly {
		for i := range rows {
			if rows[i].Kind == attentionObjectKind {
				continue
			}
			o, err := objects.Get(r.Context(), rows[i].Kind, rows[i].Scope, rows[i].Name)
			if err == nil && o != nil {
				meta := catalogMetadata(rows[i].Kind, o.Content)
				if meta.owner != "" && rows[i].Kind != schemelib.KindServiceDesc {
					view := facets.forObject(rows[i].Kind, meta.owner, rows[i].Scope)
					rows[i].Service, rows[i].Scopes = facets.canonical(meta.owner), view.Scopes
				}
				rows[i].Tags, rows[i].Title, rows[i].Target = meta.tags, meta.title, meta.target
				rows[i].Run, rows[i].Summary = meta.run, meta.summary
			}
		}
	}
	out := map[string]any{"count": count, "registered": registered, "kindCounts": kindCounts, "serviceCounts": serviceCounts, "scopes": scopeList}
	page.Add(out, rows, next, more)
	writeJSON(w, http.StatusOK, out)
}

type catalogMeta struct {
	title            string
	summary          string
	owner            string
	target           string
	run              int
	tags             []string
	locked           bool
	editableWorkflow bool
}

func catalogTrue(value any) bool {
	flag, ok := value.(bool)
	if ok {
		return flag
	}
	text, _ := value.(string)
	return strings.EqualFold(text, "true")
}

func catalogLocked(root, spec, metadata, status map[string]any) bool {
	for _, value := range []any{spec[schemelib.CatalogFieldImmutable], metadata["immutable"], root["immutable"], spec[schemelib.CatalogFieldLocked],
		metadata["locked"], spec[schemelib.WorkflowFieldImmutableNodes], metadata["archived"], root["archived"], status["archived"]} {
		if catalogTrue(value) {
			return true
		}
	}
	for _, value := range []any{spec[schemelib.CatalogFieldLifecycle], spec[schemelib.CatalogFieldPhase], metadata["lifecycle"], status["phase"], status["lifecycle"], root["lifecycle"]} {
		word, _ := value.(string)
		switch strings.ToLower(strings.TrimSpace(word)) {
		case "archived", "archive", "ended", "end", "done", "finished", "completed", "complete", "closed", "close",
			"timeout", "timed-out", "stalled", "aborted", "terminated", "terminal", "retired", "frozen", "locked",
			"readonly", "read-only", "immutable", "landed", "rejected", "failed", "canceled", "cancelled", "succeeded", "success", "invalidated":
			return true
		}
	}
	return false
}

func catalogEditorKind(sch *scheme.Scheme, reg scheme.Kind, name string) bool {
	typ, hasType := sch.LookupDocType(name)
	engineOnly := hasType && len(typ.Writers) > 0 && !slices.ContainsFunc(typ.Writers, func(writer string) bool {
		return writer != "workflow-engine"
	})
	return !engineOnly && !catalogTrue(reg.Spec[schemelib.CatalogFieldImmutable]) && !catalogTrue(reg.Spec[schemelib.WorkflowFieldImmutableNodes])
}

func catalogEditorObject(reg scheme.Kind, obj *repository.Object, meta catalogMeta) bool {
	fixed := reg.Builtin && slices.Contains(reg.BuiltinSet, obj.Name)
	reportArchive := obj.Kind == schemelib.KindDocumentDiff &&
		(obj.Name == "inneragent-report-archive" || strings.HasPrefix(obj.Name, "inneragent-report-archive-"))
	return !meta.locked && (!fixed || meta.editableWorkflow) && !reportArchive
}

func catalogMetadata(kind string, content []byte) catalogMeta {
	m, _, _ := catalogFields(kind, content)
	return m
}

func catalogFields(kind string, content []byte) (catalogMeta, map[string]any, map[string]any) {
	var m catalogMeta
	if len(content) == 0 {
		return m, nil, nil
	}
	m.tags = contextidx.ObjectTagKeys(kind, content)
	opening, after, ok := bytes.Cut(content, []byte("\n"))
	if ok && string(bytes.TrimSpace(opening)) == "---" {
		if front, _, ok := bytes.Cut(after, []byte("\n---")); ok {
			content = front
		}
	}
	var root map[string]any
	if yaml.Unmarshal(content, &root) != nil {
		return m, nil, nil
	}
	spec, _ := root[schemelib.EnvelopeFieldSpec].(map[string]any)
	metadata, _ := root[schemelib.EnvelopeFieldMetadata].(map[string]any)
	status, _ := root["status"].(map[string]any)
	m.locked = catalogLocked(root, spec, metadata, status)
	immutableNodes, declared := spec[schemelib.WorkflowFieldImmutableNodes].(bool)
	m.editableWorkflow = kind == schemelib.KindWorkflow && declared && !immutableNodes
	specMeta, _ := spec[schemelib.CatalogFieldMetadata].(map[string]any)
	m.title, _ = spec[schemelib.CatalogFieldTitle].(string)
	if m.title == "" {
		m.title, _ = metadata["title"].(string)
	}
	if m.title == "" {
		m.title, _ = root["title"].(string)
	}
	m.summary, _ = spec[schemelib.CatalogFieldSummary].(string)
	if kind == schemelib.KindReport {
		if rs, ok := report.Parse(content); ok {
			m.title = rs.Alias
			m.summary = rs.Summary
			m.target = rs.Target
			m.run = int(rs.Run)
		}
	}
	if kind == schemelib.KindDocumentDiff {
		m.target, _ = spec[schemelib.DocumentDiffFieldTarget].(string)
		m.run, _ = spec[schemelib.DocumentDiffFieldRun].(int)
	}
	for _, group := range []map[string]any{root, metadata, specMeta, spec} {
		refs, _ := group["ownerRefs"].([]any)
		for _, ref := range refs {
			var kind, name string
			switch value := ref.(type) {
			case string:
				parts := strings.Split(value, "/")
				if len(parts) >= 2 {
					kind, name = parts[0], parts[len(parts)-1]
				}
			case map[string]any:
				kind, _ = value[schemelib.EnvelopeFieldKind].(string)
				name, _ = value["name"].(string)
			}
			if (kind == schemelib.KindServiceDesc || kind == schemelib.KindServiceInstance) && name != "" {
				m.owner = name
				return m, spec, metadata
			}
		}
	}
	return m, spec, metadata
}
