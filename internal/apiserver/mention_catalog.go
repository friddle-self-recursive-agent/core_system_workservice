package apiserver

import (
	"context"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// A request owns its readers. Adapters only exchange object identities,
// never client-supplied bodies or permission decisions.
type mentionView struct {
	ctx context.Context
	f   systemFacets

	owners map[int64]string
}
type mentionAdapter struct {
	keys     []string
	list     func(*mentionView) ([]mention, error)
	read     func(*mentionView, string) (mention, string, string)
	owner    func(*mentionView, *repository.Object) (string, bool)
	describe func(*mentionView, *repository.Object) string
	aliases  string
	// A selector enables a direct, type-only search, independent of RAG.
	selector string
	// Higher priority wins within the same match class. A zero value
	// inherits the generic object adapter's priority.
	priority              int
	bySystem              bool
	preference            func(mention) int
	indexed, full, shared bool
}

func newMentionSearch(d *deps, index contextIdxFace) *mentionSearch {
	ms := &mentionSearch{d: d, index: index, adapters: map[string]mentionAdapter{}, selectors: map[string]string{}}
	ms.register(mentionAdapter{keys: []string{"Run"}, aliases: "workflow run 运行", priority: 3, list: ms.runs, read: ms.readRun})
	ms.register(mentionAdapter{keys: []string{"*"}, priority: 1, indexed: true, list: ms.objects, read: ms.readObject})
	ms.register(mentionAdapter{keys: []string{"DesignDoc"}, indexed: true, aliases: "文档 设计文档 doc", priority: 6, bySystem: true,
		preference: designPreference, list: ms.designs, read: ms.readDesign})
	ms.register(mentionAdapter{keys: []string{"WorkSession"}, aliases: "工作会话 执行会话", priority: 3, read: ms.readSession})
	ms.register(mentionAdapter{keys: []string{"Approval"}, aliases: "审批 待审", priority: 3, list: ms.approvals, read: ms.readApproval})
	ms.register(mentionAdapter{keys: []string{schemelib.KindServiceDesc}, priority: 5, selector: "system", aliases: "sytem 系统", owner: func(_ *mentionView, o *repository.Object) (string, bool) { return o.Name, true },
		describe: func(v *mentionView, o *repository.Object) string {
			return "当前状态 " + v.f.Systems[o.Name].State + "\n" + string(o.Content)
		}})
	ms.register(mentionAdapter{keys: []string{schemelib.KindProvider}, full: true, owner: func(v *mentionView, o *repository.Object) (string, bool) {
		owner := providerOwner(o)
		if owner == "all" {
			owner = ""
		}
		return owner, providerVisible(v.ctx, o, "")
	}})
	ms.register(mentionAdapter{keys: []string{schemelib.KindSessionLog}, aliases: "worksession 工作会话 执行会话", owner: ms.logOwner})
	ms.register(mentionAdapter{keys: []string{schemelib.KindAgent}, shared: true, selector: "agent", aliases: "智能体", priority: 4})
	ms.register(mentionAdapter{keys: []string{schemelib.KindWorkflow}, aliases: "工作流"})
	ms.register(mentionAdapter{keys: []string{schemelib.KindDoc, "Document"}, aliases: "文档", priority: 2})
	return ms
}

// Within design documents, lead with the system overview rather than an
// alphabetically earlier appendix. Explicit file and type queries still win.
func designPreference(m mention) int {
	return map[string]int{"design.md": 3, "architecture.md": 3, "overview.md": 2, "readme.md": 1}[strings.ToLower(path.Base(m.Name))]
}

func (ms *mentionSearch) register(a mentionAdapter) {
	if a.priority == 0 {
		a.priority = ms.adapters["*"].priority
	}
	if a.list != nil {
		ms.sources = append(ms.sources, a)
	}
	for _, key := range a.keys {
		if _, dup := ms.adapters[key]; dup {
			panic("重复的对话引用类型 " + key)
		}
		if a.read == nil {
			a.read = ms.readObject
			a.indexed = true
		}
		if a.selector != "" {
			for _, word := range strings.Fields(strings.ToLower(a.selector + " " + key + " " + a.aliases)) {
				if prev := ms.selectors[word]; prev != "" && prev != key {
					panic("重复的对话引用选择器 " + word)
				}
				ms.selectors[word] = key
			}
		}
		ms.adapters[key] = a
	}
}
func (ms *mentionSearch) adapter(ref string) mentionAdapter {
	kind, _, _ := strings.Cut(ref, "/")
	if a, ok := ms.adapters[kind]; ok {
		return a
	}
	return ms.adapters["*"]
}
func (ms *mentionSearch) list(ctx context.Context, kind string) ([]mention, error) {
	view := &mentionView{ctx: ctx, f: readSystemFacets(ctx, ms.d.objects, ms.d.sch)}
	var items []mention
	sources := ms.sources
	// Explicit selectors must work even when an unrelated document or run
	// catalogue is slow or unavailable. Use the same readers and grants.
	if kind != "" {
		source := ms.adapter(kind)
		if source.list == nil {
			source.list = func(v *mentionView) ([]mention, error) { return ms.objectRows(v, kind, nil) }
		}
		sources = []mentionAdapter{source}
	}
	for _, source := range sources {
		rows, err := source.list(view)
		if err != nil {
			return nil, err
		}
		for _, m := range rows {
			if strings.ContainsAny(m.Ref, "{}\r\n") || len(m.Ref) > 2048 {
				continue
			}
			a := ms.adapter(m.Ref)
			m.aliases, m.priority, m.indexed, m.bySystem = strings.TrimSpace(a.selector+" "+a.aliases), a.priority, a.indexed, a.bySystem
			if a.preference != nil {
				m.preference = a.preference(m)
			}
			items = append(items, m)
		}
	}
	return items, ctx.Err()
}

// Only configuration and document resources have a chat-readable body.
// An event is not a stored document and the secret store is never a source.
func (ms *mentionSearch) registered(kind string) bool {
	return !slices.Contains([]string{"Secret", "Event", "DesignDoc", attentionObjectKind}, kind) && ms.d.sch.ReadAdmitted(kind)
}

func (ms *mentionSearch) object(ctx context.Context, f systemFacets, o *repository.Object, view *mentionView) (mention, bool) {
	v := visibility(ctx)
	if o == nil || o.Scope == "" || o.Name == "" || !ms.registered(o.Kind) || !v.visible(o.Kind, o.Scope, o.Name) {
		return mention{}, false
	}
	if repository.ScopedRuntimeObject(o.Kind, o.Scope) && !repository.DocumentAllowed(ctx, o.Scope, "read") {
		return mention{}, false
	}
	system := f.canonical(workSystem(o.Scope, ""))
	group := ""
	if f.groups[o.Scope] {
		group = o.Scope
		system = ""
	}
	if resolve := ms.adapters[o.Kind].owner; resolve != nil {
		owner, ok := resolve(view, o)
		if !ok {
			return mention{}, false
		}
		system = owner
	}
	if system != "" {
		if !v.system(system) {
			return mention{}, false
		}
		group = f.Systems[system].Group
	}
	if group != "" && system == "" && v != nil && !v.read("system_groups/"+group) && !v.read(o.Scope) {
		return mention{}, false
	}
	m := mention{Kind: o.Kind, Scope: o.Scope, Name: o.Name, System: system, Group: group}
	m.Ref = m.indexKey()
	m.shared = ms.adapters[o.Kind].shared && o.Scope == "global"
	return m, true
}

func (ms *mentionSearch) design(ctx context.Context, f systemFacets, file docrepo.File, content docrepo.CatalogContent) (mention, bool) {
	row := designCatalogueRow(file, content)
	if len(content.Body) == 0 {
		return mention{}, false
	}
	if row.System == "" && row.Group == "" {
		row.System = f.owner(row.Scope)
		if row.System == "" && !row.ReadOnly {
			row.System = f.owner(row.Path)
		}
	}
	if !visibility(ctx).designAccess(row.System, row.Group, row.storageSystem) {
		return mention{}, false
	}
	if row.System != "" {
		row.Group = f.Systems[row.System].Group
	}
	return mention{Kind: schemelib.KindDoc, Scope: "design/" + row.Repo, Name: row.Path, Ref: "DesignDoc/" + row.Repo + "/" + row.Path, Title: row.Title, System: row.System, Group: row.Group}, true
}

func (ms *mentionSearch) objects(view *mentionView) ([]mention, error) {
	ctx, d := view.ctx, ms.d
	var items []mention
	titles := map[string]string{}
	if w6ctxFaceUsable(ms.index) {
		for _, doc := range ms.index.Project("", "") {
			titles[doc.Kind+"/"+doc.Scope+"/"+doc.Name] = doc.Title
		}
	}
	if d.objects != nil {
		kinds := map[string]bool{}
		for _, k := range d.sch.ListKinds() {
			kinds[k.Name] = true
		}
		for _, k := range d.sch.ListDocTypes() {
			kinds[k.Name] = true
		}
		for kind := range kinds {
			rows, err := ms.objectRows(view, kind, titles)
			if err != nil {
				return nil, err
			}
			items = append(items, rows...)
		}
	}

	return items, ctx.Err()
}

func (ms *mentionSearch) objectRows(view *mentionView, kind string, titles map[string]string) ([]mention, error) {
	if ms.d.objects == nil || !ms.registered(kind) {
		return nil, nil
	}
	var objs []*repository.Object
	var err error
	if ms.adapters[kind].full {
		objs, err = ms.d.objects.List(view.ctx, kind, "")
	} else {
		objs, err = listMetaOrList(ms.d.objects, view.ctx, kind, "")
	}
	if err != nil {
		return nil, err
	}
	var rows []mention
	for _, obj := range objs {
		if m, ok := ms.object(view.ctx, view.f, obj, view); ok {
			m.Title = titles[m.Ref]
			rows = append(rows, m)
		}
	}
	return rows, view.ctx.Err()
}

func (ms *mentionSearch) designs(view *mentionView) ([]mention, error) {
	ctx, f, d := view.ctx, view.f, ms.d
	var items []mention
	dd := bundledDesignDocs{DesignDocs: d.o.designDocs}
	files, err := dd.List()
	if err != nil {
		return nil, err
	}
	contents := dd.CatalogContents(ctx, files)
	for _, file := range files {
		// @ 引用搜索不出现停用文档；显式写全 ref 的解析（readDesign）不过这里，直链仍可读。
		if repository.SidecarDisabled(string(contents[file].Sidecar)) {
			continue
		}
		if m, ok := ms.design(ctx, f, file, contents[file]); ok {
			items = append(items, m)
		}
	}
	return items, ctx.Err()
}

func (ms *mentionSearch) readObject(view *mentionView, ref string) (mention, string, string) {
	ctx, f, d := view.ctx, view.f, ms.d
	kind, scope, name, err := sessionpolicy.Split(ref)
	if err != nil || !ms.registered(kind) || d.objects == nil || !visibility(ctx).visible(kind, scope, name) {
		return mention{}, "", ""
	}
	obj, err := d.objects.Get(ctx, kind, scope, name)
	if err != nil || obj == nil {
		return mention{}, "", ""
	}
	m, ok := ms.object(ctx, f, obj, view)
	if !ok {
		return mention{}, "", ""
	}
	body := string(obj.Content)
	if describe := ms.adapters[kind].describe; describe != nil {
		body = describe(view, obj)
	}
	return m, body, strconv.FormatInt(obj.ResourceVersion, 10)
}
func (ms *mentionSearch) readDesign(view *mentionView, ref string) (mention, string, string) {
	repo, path, ok := strings.Cut(strings.TrimPrefix(ref, "DesignDoc/"), "/")
	if !ok || docrepo.ValidateDocPath(path) != nil {
		return mention{}, "", ""
	}
	doc, err := (bundledDesignDocs{DesignDocs: ms.d.o.designDocs}).Read(repo, path)
	if err != nil || doc == nil || doc.Repo != repo || doc.Path != path {
		return mention{}, "", ""
	}
	body := catalogDocBytes(doc)
	sidecar := ""
	if side, err := (bundledDesignDocs{DesignDocs: ms.d.o.designDocs}).ReadSidecar(repo, path+".metadatainfo"); err == nil && side != nil {
		sidecar = side.ContentStr
	}
	desc := contextidx.DescribeRepoDesignDoc(repo, path, body)
	snap := docstatus.SnapshotOf(desc.DocType, sidecar, doc.Sha, false, "", "")
	m, _ := ms.design(view.ctx, view.f, docrepo.File{Repo: repo, Path: path, BuiltinEditable: doc.BuiltinEditable}, docrepo.CatalogContent{Body: body, Sidecar: []byte(sidecar)})
	text := string(body)
	if snap.ReferenceOnly || snap.DocScope == "devops" {
		text = "【参考资料·仅参考，不是需求或验收依据】\n" + text
	}
	return m, text, doc.Sha
}

func (ms *mentionSearch) resolve(r *http.Request, sel sessionchat.Selection, refs []string) (sessionchat.References, error) {
	var out sessionchat.References
	ctx, key := ms.access(r)
	d := ms.d
	v := visibility(ctx)
	filter := sel.System != "" || sel.Group != ""
	if v != nil && !v.allowRoute("/v1/chat/sessions") {
		return out, errMention
	}
	if !filter && v == nil && len(refs) == 0 {
		return out, nil
	}
	f := readSystemFacets(ctx, d.objects, d.sch)
	if sel.System != "" {
		if s, ok := f.Systems[sel.System]; !ok || sel.Group != "" && s.Group != sel.Group {
			return out, errMention
		}
	} else if sel.Group != "" && !f.groups[sel.Group] {
		return out, errMention
	}
	if sel.AgentRef != "" {
		kind, scope, name, err := sessionpolicy.Split(sel.AgentRef)
		if err != nil || kind != schemelib.KindAgent || !v.visible(kind, scope, name) || scope != "global" && !v.system(scope) {
			return out, errMention
		}
	}
	if refs != nil && (filter || v != nil) && d.o.chat != nil && (d.o.chat.Index != nil || d.o.chat.ChatTools != nil) {
		items, err := ms.catalog(ctx, key)
		if err != nil {
			return out, errMention
		}
		out.Allowed = []string{}
		out.AllowedRuns = map[int64]bool{}
		for _, m := range items {
			if m.Kind == "Run" && m.in(sel) {
				out.AllowedRuns[m.recent] = true
			}
			if m.in(sel) && m.indexed && (!filter || !m.shared) {
				out.Allowed = append(out.Allowed, m.indexKey())
			}
		}
		// 对话会话（ChatSession/chat/<id>）按创建者 + 文档作用域加入可检索白名单，
		// 使 context.find 能检索当前主体可见的历史对话，同时不暴露他人会话。
		out.Allowed = append(out.Allowed, d.o.chat.VisibleSessionRefs(ctx)...)
	}

	view := &mentionView{ctx: ctx, f: f}
	remaining := 48 << 10
	for _, ref := range refs {
		m, body, rev := ms.adapter(ref).read(view, ref)
		if m.Ref != ref || !m.in(sel) || body == "" {
			return out, errMention
		}
		limit := remaining / (len(refs) - len(out.Sources))
		if len(body) > limit {
			body = strings.ToValidUTF8(body[:limit], "") + "\n[引用内容已截断]"
		}
		remaining -= min(len(body), limit)
		out.Sources = append(out.Sources, sessionchat.WorkflowSource{Ref: ref, Revision: rev, Text: workflow.RedactSecrets(body)})
	}
	return out, nil
}
