// scheme_design.go —— scheme 设计分面读面（issue #277 验收 1/2/3）：
//
//	GET /v1/scheme/design-facets            全 kind 覆盖盘点清单（缺哪补哪：missing+suggested）
//	GET /v1/scheme/design-facets/{kind}?name=N  单 kind 设计态/运行时态分面
//
// 三个设计态子面（用户令 D）：
//
//	designDoc  该 kind 的设计文档（形态约定或 KindReg.designRef 显式指定；name=N 时对象
//	           spec.designRef 优先——workflow 详情页直显自己的设计文档正文）
//	template   scheme 模板面=KindReg 声明本身（spec/fields 字段表+widgets——scheme 结构
//	           设计+全部参数可见，不另造第二真相）
//	example    示例实例（examples/ 形态；只读参照，不参与 docApply）
//
// 形态约定（design-facet 真源判据，零缓存现读 design repo HEAD）：
//
//	设计文档=basename ∈ {<kind>.md, <kind>-design.md}，或 KindReg.designRef 显式形态；
//	示例    =basename ∈ {<kind>.example.md, example-<kind>.md} 或路径含 examples/ 且含 kind；
//	补齐建议=concepts/<kind>.md（设计）/ examples/<kind>.md（示例）——前端直接链
//	designdoc 编辑器按该路径起草（apply baseSha=""=预期创建）。
//
// 面未装配（缺 --design-repo）=503；kind 未注册=404；对象缺席=404（name 给定时）。
package apiserver

import (
	"context"
	"net/http"
	"path"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// designFacetSingleKind 设计分面单 kind 路由用 scheme 源（接口化便于测试注入假面；
// *scheme.Scheme 满足）。
type designFacetScheme interface {
	ListKinds() []scheme.Kind
	Lookup(name string) (scheme.Kind, error)
	LookupDocType(name string) (scheme.DocType, bool)
}

// registerSchemeDesignRoutes scheme 设计分面路由注册（New() 内调用——路由表统一收口）。
func registerSchemeDesignRoutes(mux *http.ServeMux, sch designFacetScheme, designDocs DesignDocs, objects ObjectSource) {
	// 覆盖盘点清单：{count, summary, kinds:[…]}——缺哪补哪（missing+suggested）直吃。
	mux.HandleFunc("GET /v1/scheme/design-facets", func(w http.ResponseWriter, _ *http.Request) {
		if designDocs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"})
			return
		}
		files, err := designDocs.List()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		kinds := sch.ListKinds()
		rows := make([]map[string]any, 0, len(kinds))
		designOK, exampleOK := 0, 0
		for _, k := range kinds {
			row := designCoverageRow(k, files)
			if row["designDoc"] != nil {
				designOK++
			}
			if row["example"] != nil {
				exampleOK++
			}
			rows = append(rows, row)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count": len(rows),
			"summary": map[string]any{
				"kinds": len(rows), "designDocs": designOK, "examples": exampleOK,
				"designMissing": len(rows) - designOK, "exampleMissing": len(rows) - exampleOK,
			},
			"kinds": rows,
		})
	})
	// 单 kind 分面：设计态（designDoc 正文+template+example）与运行时态（当前对象清点）分立。
	mux.HandleFunc("GET /v1/scheme/design-facets/{kind}", func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		if designDocs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"})
			return
		}
		k, err := sch.Lookup(kind)
		source := objects
		if err != nil {
			// A design DocType can have its own manual without a Kind.
			// Resolve the manual without enabling runtime object enumeration.
			d, ok := sch.LookupDocType(kind)
			if !ok || d.IsRuntimeDoc() || r.URL.Query().Get("name") != "" {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
				return
			}
			k = scheme.Kind{Name: d.Name, Storage: "docType/" + d.Name}
			source = nil
		}
		files, err := designDocs.List()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		payload := designFacetPayload(r.Context(), k, name, strings.TrimSpace(r.URL.Query().Get("scope")), files, designDocs, source)
		writeJSON(w, http.StatusOK, payload)
	})
}

// designRefOfKind KindReg.designRef 显式形态 → (repo, path)。裸路径=core_design 仓缺省；
// #锚 剥离（正文读整篇，锚留给前端跳转）。
func designRefOfKind(k scheme.Kind, files []docrepo.File) (string, string) {
	ref := strings.TrimSpace(k.DesignRef)
	if ref == "" {
		return "", ""
	}
	return parseDesignRefWord(ref, files)
}

// isKnownRepoWord 首段是否注册仓形态（以 design repo 文件集在册仓名为准——零注册表猜测：
// "concepts/scheme.md" 首段 concepts 不是仓；"core_design/x.md" 首段是）。
func isKnownRepoWord(s string, files []docrepo.File) bool {
	if s == "" || strings.Contains(s, ".") {
		return false
	}
	for _, f := range files {
		if f.Repo == s {
			return true
		}
	}
	return false
}

// designRefOfObject 对象 spec.designRef → (repo, path)（workflow 详情页直显自己的设计文档——
// 对象级显式形态优先于 kind 形态约定；非法/缺席=空）。对象正文=yaml 原文现读（零缓存）。
func designRefOfObject(o *repository.Object, files []docrepo.File) (string, string) {
	ref := designRefWord(o)
	if ref == "" {
		return "", ""
	}
	return parseDesignRefWord(ref, files)
}

// designRefWord 对象 spec.designRef 原词（诊断展示——未解析也可见；正文 yaml 现读）。
func designRefWord(o *repository.Object) string {
	if o == nil {
		return ""
	}
	var doc struct {
		Spec struct {
			DesignRef string `yaml:"designRef"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(o.Content, &doc); err != nil {
		return ""
	}
	return strings.TrimSpace(doc.Spec.DesignRef)
}

// parseDesignRefWord 形态 core_design/<path>#<锚> 或裸 <path> → (repo, path)。
// 首段=注册仓形态（在册仓名）才按仓拆，否则整词=core_design 仓内路径。
func parseDesignRefWord(ref string, files []docrepo.File) (string, string) {
	ref = strings.TrimSpace(strings.SplitN(ref, "#", 2)[0])
	repo, p := "core_design", strings.TrimPrefix(ref, "DesignDoc/")
	if i := strings.Index(p, "/"); i > 0 && isKnownRepoWord(p[:i], files) {
		repo, p = p[:i], p[i+1:]
	}
	return repo, strings.TrimPrefix(p, "/")
}

// matchDesignDoc kind 设计文档形态匹配（显式 designRef 已由调用方先行；此处=约定回退）。
func matchDesignDoc(kind string, files []docrepo.File) *docrepo.File {
	lk := strings.ToLower(kind)
	prim := map[string]bool{lk + ".md": true, lk + "-design.md": true}
	var fallback *docrepo.File
	for i := range files {
		// Bundled chat modes (e.g. chat-modes/task.md) describe a mode,
		// not the identically named Scheme kind.
		if files[i].Repo == builtinDesignRepo && strings.HasPrefix(files[i].Path, "chat-modes/") {
			continue
		}
		base := strings.ToLower(path.Base(files[i].Path))
		if prim[base] {
			if files[i].Repo != builtinDesignRepo {
				return &files[i]
			}
			fallback = &files[i]
		}
	}
	// 回退：路径含 kind 且以 -design.md 收尾（systems/**/docs/<name>-design.md 族）。
	for i := range files {
		if files[i].Repo == builtinDesignRepo {
			continue
		}
		p := strings.ToLower(files[i].Path)
		if strings.Contains(p, lk) && strings.HasSuffix(p, "-design.md") {
			return &files[i]
		}
	}
	return fallback
}

// matchExampleDoc kind 示例实例形态匹配（examples/ 目录优先，basename 双形态兜底）。
func matchExampleDoc(kind string, files []docrepo.File) *docrepo.File {
	lk := strings.ToLower(kind)
	prim := map[string]bool{lk + ".example.md": true, "example-" + lk + ".md": true, lk + "-example.md": true}
	var fallback *docrepo.File
	for i := range files {
		base := strings.ToLower(path.Base(files[i].Path))
		if prim[base] {
			return &files[i]
		}
		if fallback == nil && strings.Contains(strings.ToLower(files[i].Path), "examples/") && strings.Contains(base, lk) {
			fallback = &files[i]
		}
	}
	return fallback
}

// designCoverageRow 全量盘点行（{kind, designDoc?, example?, template, ok, missing:[…]}}）。
func designCoverageRow(k scheme.Kind, files []docrepo.File) map[string]any {
	row := map[string]any{"kind": k.Name, "template": len(k.Spec) > 0 || len(k.Fields) > 0}
	var design, example *docrepo.File
	if repo, p := designRefOfKind(k, files); p != "" {
		design = findFile(repo, p, files)
	}
	if design == nil {
		design = matchDesignDoc(k.Name, files)
	}
	example = matchExampleDoc(k.Name, files)
	if design != nil {
		row["designDoc"] = map[string]any{"repo": design.Repo, "path": design.Path, "sha": design.Sha}
	}
	if example != nil {
		row["example"] = map[string]any{"repo": example.Repo, "path": example.Path, "sha": example.Sha}
	}
	missing := []map[string]any{}
	if design == nil {
		missing = append(missing, map[string]any{"face": "designDoc", "suggestedPath": "concepts/" + k.Name + ".md"})
	}
	if example == nil {
		missing = append(missing, map[string]any{"face": "example", "suggestedPath": "examples/" + k.Name + ".md"})
	}
	row["missing"] = missing
	row["ok"] = len(missing) == 0
	return row
}

// findFile 精确 path 命中（designRef 显式形态直查）。
func findFile(repo, p string, files []docrepo.File) *docrepo.File {
	for i := range files {
		if files[i].Repo == repo && files[i].Path == p {
			return &files[i]
		}
	}
	return nil
}

// A deployment can document an existing workflow without changing its declaration.
func scopedWorkflowDesign(scope, name string, files []docrepo.File) *docrepo.File {
	p := "workflow-design/" + scope + "/" + name + ".md"
	var match *docrepo.File
	for i := range files {
		if files[i].Repo != builtinDesignRepo && files[i].Path == p {
			if match != nil {
				return nil
			}
			match = &files[i]
		}
	}
	return match
}

func setObjectDesign(entry map[string]any, doc *docrepo.Doc) {
	entry["resolved"] = map[string]any{"repo": doc.Repo, "path": doc.Path}
	entry["designDoc"] = designFacetDocument(doc)
}

func designFacetDocument(doc *docrepo.Doc) map[string]any {
	payload := map[string]any{"repo": doc.Repo, "path": doc.Path, "sha": doc.Sha, "content": doc.ContentStr}
	if doc.Repo == builtinDesignRepo {
		payload["source"], payload["readOnly"] = "builtin", !doc.BuiltinEditable
	}
	return payload
}

// designFacetPayload 单 kind 设计分面载荷（设计态三子面 + 运行时态清点，分立不混装）。
func designFacetPayload(ctx context.Context, k scheme.Kind, name, scope string, files []docrepo.File, designDocs DesignDocs, objects ObjectSource) map[string]any {
	row := designCoverageRow(k, files)
	payload := map[string]any{"kind": k.Name, "missing": row["missing"], "ok": row["ok"]}
	// 设计态。
	template := map[string]any{schemelib.EnvelopeFieldSpec: k.Spec, "fields": k.Fields, "widgets": k.Widgets, "storage": k.Storage}
	payload["design"] = map[string]any{"template": template}
	if dd, _ := row["designDoc"].(map[string]any); dd != nil {
		if doc, err := designDocs.Read(str(dd["repo"]), str(dd["path"])); err == nil && doc != nil {
			payload["design"].(map[string]any)["designDoc"] = designFacetDocument(doc)
		}
	}
	if ex, _ := row["example"].(map[string]any); ex != nil {
		if doc, err := designDocs.Read(str(ex["repo"]), str(ex["path"])); err == nil && doc != nil {
			payload["design"].(map[string]any)["example"] = map[string]any{
				"repo": doc.Repo, "path": doc.Path, "sha": doc.Sha, "content": doc.ContentStr,
			}
		}
	}
	// 对象级 designRef（name 给定时）——workflow 详情页直显自己的设计文档（验收 1）。
	if name != "" {
		var obj *repository.Object
		var err error
		if objects != nil {
			if scope == "" {
				obj, err = pickObject(ctx, objects, k.Name, name)
			} else {
				obj, err = objects.Get(ctx, k.Name, scope, name)
			}
		}
		if err != nil {
			payload["object"] = map[string]any{"error": err.Error()}
		} else if obj != nil {
			repo, p := designRefOfObject(obj, files)
			entry := map[string]any{"name": obj.Name, "scope": obj.Scope, "designRef": designRefWord(obj)}
			if repo != "" && p != "" {
				entry["resolved"] = map[string]any{"repo": repo, "path": p}
				if doc, err := designDocs.Read(repo, p); err == nil && doc != nil {
					setObjectDesign(entry, doc)
				}
			}
			if k.Name == schemelib.KindWorkflow && entry["designDoc"] == nil {
				if file := scopedWorkflowDesign(obj.Scope, obj.Name, files); file != nil {
					if doc, err := designDocs.Read(file.Repo, file.Path); err == nil && doc != nil {
						setObjectDesign(entry, doc)
					}
				}
			}
			payload["object"] = entry
		}

		entry, _ := payload["object"].(map[string]any)
		objectScope := str(entry["scope"])
		if objectScope == "" {
			objectScope = scope
		}
		if k.Name == schemelib.KindScheme && objectScope == "builtin" && name == "default" && entry["designDoc"] == nil {
			if doc, err := designDocs.Read(builtinDesignRepo, builtinSchemeDesignPath); err == nil {
				entry = map[string]any{"name": name, "scope": objectScope}
				setObjectDesign(entry, doc)
				payload["object"] = entry
			}
		}
		if k.Name == schemelib.KindWorkflow && (objectScope == "" || objectScope == "global") && entry["designDoc"] == nil {
			path := builtinWorkflowDesignPath(name)
			if doc, err := designDocs.Read(builtinDesignRepo, path); err == nil && doc != nil {
				entry = map[string]any{"name": name, "scope": "global", "designRef": str(entry["designRef"])}
				setObjectDesign(entry, doc)
				payload["object"] = entry
			}
		}
	}
	// 运行时态：当前对象清点（count+最新 8 名——清点面，不倒正文）。
	payload["runtime"] = map[string]any{"count": 0, "names": []string{}}
	if objects != nil {
		objs, err := objects.List(ctx, k.Name, "")
		if err == nil && len(objs) > 0 {
			names := make([]string, 0, 8)
			for i, o := range objs {
				if i >= 8 {
					break
				}
				names = append(names, o.Scope+"/"+o.Name)
			}
			payload["runtime"] = map[string]any{"count": len(objs), "names": names}
		}
	}
	return payload
}

// pickObject 对象键 (kind, scope 缺省=跨 scope 枚举, name) 全局同名优先（proposal 面同款口径）。
func pickObject(ctx context.Context, objects ObjectSource, kind, name string) (*repository.Object, error) {
	objs, err := objects.List(ctx, kind, "")
	if err != nil {
		return nil, err
	}
	var pick *repository.Object
	for _, o := range objs {
		if o.Name != name {
			continue
		}
		if o.Scope == "global" {
			return o, nil
		}
		if pick == nil {
			pick = o
		}
	}
	return pick, nil
}

// str map[string]any 值取串（零断言噪声）。
func str(v any) string { s, _ := v.(string); return s }

// compile-time 断言：*scheme.Scheme 满足分面 scheme 口面（编译期防漂移）。
var _ designFacetScheme = (*scheme.Scheme)(nil)
