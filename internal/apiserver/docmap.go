// docmap.go —— 对象 ↔ 设计文档「显式映射」面（issue #73：#/tree 点 ServiceDesc 跳错文档）。
//
// 根因：旧前端 treeLandingRoute 把 ServiceDesc 落点硬编码成 core_design/goal.md + repoOfScope
// 形态猜仓；sqlite 里在册的 ServiceDesc 与设计仓 .md 是两条独立数据，没有 key 关联。本件把
// 关联建成**权威可派生**的一段只读数据：
//
//	对象 (kind,scope,name) ──scheme docTypes + 设计仓文档索引──▶ {repo, path}
//
// 派生口径（零 repoOfScope 形态猜仓）：
//
//	① scheme spec.docTypes 给出「哪些 docType 是设计文档（category=design）」与「哪些 kind
//	   有设计文档（逐条 appliesTo）」；运行期文档（IsRuntimeDoc=true）与以 docType 命名的
//	   通用文件（goal.md/desc.md/rule.md …）不是对象落点。
//	② 设计仓真实文档索引（docrepo.Set.List()=git HEAD .md 清单）给出候选 {repo,path}；按
//	   basename（去 .md，小写）匹配对象 name；同 basename 多仓时 impl/ 路径优先（设计实现
//	   文档惯例，core_system_instance/impl/<name>.md），其次短路径；排名并列=歧义→不登记。
//	③ 实测样例：ServiceDesc/deploy-system → core_system_instance/impl/deploy-system.md
//	   （developer-system / self-recursive-core 同族）。
//
// 读面 GET /v1/docmap：{count, entries:[…], byKey:{"Kind|scope|name":{repo,path}}}。
// 面未装配=503；读失败=500；无映射对象不出现在 byKey（前端据此诚实显示「未关联设计文档」，
// 绝不回退 goal.md）。本件只读零副作用；路由注册函数供 server.go New() 一行接线。
package apiserver

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// DocMapEntry 一个对象到设计仓文档的显式映射（repo+path 唯一落点，非形态推得）。
type DocMapEntry struct {
	Kind  string `json:"kind"`
	Scope string `json:"scope"`
	Name  string `json:"name"`
	Repo  string `json:"repo"`
	Path  string `json:"path"`
}

// DocMapObject 映射派生的对象最小投影（与 repository.Object 解耦，便于单测注入假对象）。
type DocMapObject struct {
	Kind  string
	Scope string
	Name  string
}

// docMapKey 映射键（与前端 store.objKey 同形：Kind|scope|name；scope 缺省落 global）。
func docMapKey(kind, scope, name string) string {
	if scope == "" {
		scope = "global"
	}
	return kind + "|" + scope + "|" + name
}

// docMapDocTypeNames scheme docTypes 全部注册名（小写）——用于排除「以文档类型命名」的
// 通用文件（goal.md/desc.md/rule.md/impldoc.md …）：它们是文档类型载体，不是对象落点。
func docMapDocTypeNames(sch *scheme.Scheme) map[string]bool {
	out := map[string]bool{}
	if sch == nil {
		return out
	}
	for _, dt := range sch.Spec.DocTypes {
		if n := strings.ToLower(strings.TrimSpace(dt.Name)); n != "" {
			out[n] = true
		}
	}
	return out
}

// docMapMappableKinds 有设计文档的 kind 集合（scheme 每条 design docType 的 appliesTo）。
// 只对这些 kind 的对象建映射——运行期文档（BugDoc/DriftReport/SessionLog …）不入表。
func docMapMappableKinds(sch *scheme.Scheme) map[string]bool {
	out := map[string]bool{}
	if sch == nil {
		return out
	}
	for _, dt := range sch.Spec.DocTypes {
		if dt.IsRuntimeDoc() {
			continue
		}
		if k := strings.TrimSpace(dt.AppliesTo); k != "" {
			out[k] = true
		}
	}
	return out
}

// docMapInImpl path 是否落在 impl/ 目录（设计实现文档标准位；core_system_instance/impl/）。
func docMapInImpl(path string) bool {
	for _, seg := range strings.Split(strings.ReplaceAll(path, "\\", "/"), "/") {
		if strings.EqualFold(seg, "impl") {
			return true
		}
	}
	return false
}

// docMapLess 候选落点排序：impl/ 优先 → 短路径优先 → repo/path 字典序（确定性，零随机）。
func docMapLess(a, b DocMapEntry) bool {
	ia, ib := docMapInImpl(a.Path), docMapInImpl(b.Path)
	if ia != ib {
		return ia // true（impl）排前
	}
	if len(a.Path) != len(b.Path) {
		return len(a.Path) < len(b.Path)
	}
	if a.Repo != b.Repo {
		return a.Repo < b.Repo
	}
	return a.Path < b.Path
}

// docMapRankTie 排名并列（歧义）：两个候选同为 impl/ 或同为非 impl/ 且路径等长——不登记，
// 宁可诚实空态也不猜仓（issue #73 验收 4）。
func docMapRankTie(a, b DocMapEntry) bool {
	return docMapInImpl(a.Path) == docMapInImpl(b.Path) && len(a.Path) == len(b.Path)
}

// docMapCandidateFiles 设计仓文档索引 → basename 候选表（已排序、已剔除通用/文档类型文件）。
func docMapCandidateFiles(files []docrepo.File, docTypeNames map[string]bool) map[string][]DocMapEntry {
	byName := map[string][]DocMapEntry{}
	for _, f := range files {
		lower := strings.ToLower(f.Path)
		if !strings.HasSuffix(lower, ".md") {
			continue // .metadatainfo / yaml / 其他非文档不入表
		}
		base := strings.TrimSuffix(filepath.Base(f.Path), filepath.Ext(f.Path))
		b := strings.ToLower(base)
		// README/index/overview 是仓说明不是对象落点；docType 同名文件是类型载体。
		if b == "" || b == "readme" || b == "index" || b == "overview" || docTypeNames[b] {
			continue
		}
		byName[b] = append(byName[b], DocMapEntry{Repo: f.Repo, Path: f.Path})
	}
	for b := range byName {
		sort.SliceStable(byName[b], func(i, j int) bool { return docMapLess(byName[b][i], byName[b][j]) })
	}
	return byName
}

// BuildDocMap 从对象清单 + 设计仓文档索引 + scheme docTypes 派生显式映射。
// 键=docMapKey(kind,scope,name)；无映射/歧义对象不占键（前端据此诚实空态）。
func BuildDocMap(objs []DocMapObject, files []docrepo.File, sch *scheme.Scheme) map[string]DocMapEntry {
	out := map[string]DocMapEntry{}
	mappable := docMapMappableKinds(sch)
	cands := docMapCandidateFiles(files, docMapDocTypeNames(sch))
	for _, o := range objs {
		if o.Name == "" || o.Kind == "" || !mappable[o.Kind] {
			continue
		}
		list := cands[strings.ToLower(o.Name)]
		if len(list) == 0 {
			continue // 设计仓无同名文档=未登记
		}
		if len(list) > 1 && docMapRankTie(list[0], list[1]) {
			continue // 多仓歧义=不猜，诚实未登记
		}
		ref := list[0]
		ref.Kind, ref.Scope, ref.Name = o.Kind, o.Scope, o.Name
		out[docMapKey(o.Kind, o.Scope, o.Name)] = ref
	}
	return out
}

// Prefer a declared document over a basename heuristic. The reference must
// resolve to a unique, indexed document, even when the repository is omitted.
func declaredObjectDoc(kind string, data []byte) string {
	var object struct {
		Spec struct {
			Desc string `yaml:"descRef"`
		} `yaml:"spec"`
		Fields struct {
			Docs struct {
				Impl string `yaml:"impl"`
			} `yaml:"docs"`
		} `yaml:"fields"`
	}
	if (kind != schemelib.KindServiceDesc && kind != schemelib.KindServiceInstance) || yaml.Unmarshal(data, &object) != nil {
		return ""
	}
	if kind == schemelib.KindServiceDesc {
		return strings.TrimSpace(object.Spec.Desc)
	}
	return strings.TrimSpace(object.Fields.Docs.Impl)
}

// docMapPayload 现读装配：对象面 + 设计文档面 → 读面载荷 {count, entries, byKey}。
// 面缺席/读失败返回 error。
func docMapPayload(objects ObjectSource, designDocs DesignDocs, sch *scheme.Scheme) (map[string]any, error) {
	if designDocs == nil {
		return nil, fmt.Errorf("设计文档面未装配（cored 缺 --design-repo）")
	}
	files, err := designDocs.List()
	if err != nil {
		return nil, err
	}
	objs := []DocMapObject{}
	declared := map[string]DocMapEntry{}
	byPath := map[string][]docrepo.File{}
	for _, file := range files {
		if file.Repo == "" || !strings.HasSuffix(file.Path, ".md") {
			continue
		}
		for _, ref := range []string{file.Path, file.Repo + "/" + file.Path} {
			byPath[ref] = append(byPath[ref], file)
		}
	}
	if objects != nil {
		for kind := range docMapMappableKinds(sch) {
			rows, lerr := objects.List(context.Background(), kind, "")
			if lerr != nil {
				continue // 单 kind 读失败=跳过，不放大成整面失败
			}
			for _, r := range rows {
				if r != nil {
					objs = append(objs, DocMapObject{Kind: kind, Scope: r.Scope, Name: r.Name})
					if matches := byPath[declaredObjectDoc(kind, r.Content)]; len(matches) == 1 {
						declared[docMapKey(kind, r.Scope, r.Name)] = DocMapEntry{
							Kind: kind, Scope: r.Scope, Name: r.Name, Repo: matches[0].Repo, Path: matches[0].Path,
						}
					}
				}
			}
		}
	}
	m := BuildDocMap(objs, files, sch)
	for k, entry := range declared {
		m[k] = entry
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	entries := make([]DocMapEntry, 0, len(keys))
	byKey := make(map[string]DocMapEntry, len(keys))
	for _, k := range keys {
		entries = append(entries, m[k])
		byKey[k] = m[k]
	}
	return map[string]any{"count": len(entries), "entries": entries, "byKey": byKey}, nil
}

// registerDocMapRoutes 注册 GET /v1/docmap（供 server.go New() 一行接线：
// registerDocMapRoutes(d, mux)）。读面恒开，失败显式降级。
func registerDocMapRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/docmap", func(w http.ResponseWriter, _ *http.Request) {
		payload, err := docMapPayload(d.objects, d.o.designDocs, d.sch)
		if err != nil {
			// 面未装配=503（与 /v1/design-docs 同口径）；读失败=500。
			if d.o.designDocs == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			} else {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			}
			return
		}
		writeJSON(w, http.StatusOK, payload)
	})
}
