// context_backfill.go —— tag/重要性补全面（#176 数据源修复：2026-11-30 用户令「运行时/
// 固定文档 sqlite 缺失的都开始补充 tag、tag 相关性、重要性」）。
//
//	POST /v1/context/backfill?verbose=1
//
// 规则：
//   - 只补**零 tag 对象**（hasDeclaredTags 判定——已有声明不动，声明面唯一真相零双源覆盖）；
//   - tags = kind（tagType=kind）+ name 分段（tagType=name）+ 面标签（tagType=surface，
//     contextidx.DeriveTags 同源）——全机读派生零 LLM（确定性可回放）；
//   - importance = kind 基准缺省（Scheme/ServiceDesc/DocType=70、激活型=60、其余=50），已声明不覆盖；
//   - 写回走 repository.Write 既有写链（乐观锁 rv + fieldManager=rag-tag-backfill + ops 双写审计）
//     ——metadata 节点 yaml.Node 原位合并，spec/正文零触碰；
//   - 写成即 Index.UpdateObject 增量入索引（find/装配即刻可用）；
//   - 权限=X-Core-Subject write×scope 判定（与 DELETE 面同门）。
package apiserver

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// kindImportance kind 基准重要度缺省（声明分缺省——对象已声明不覆盖）。
func kindImportance(kind string) int {
	switch kind {
	case schemelib.KindScheme, schemelib.KindServiceDesc, schemelib.KindDocType:
		return 70
	case schemelib.KindWorkflow, schemelib.KindWorkService, schemelib.KindConnectorOps, schemelib.KindProvider, schemelib.KindAgent:
		return 60
	default:
		return 50
	}
}

// nameSegments name 切词（kebab/camel：connectops-gh→[connectops,gh]；单字母段丢弃）。
func nameSegments(name string) []string {
	var segs []string
	for _, part := range strings.Split(strings.ToLower(name), "-") {
		if part == "" {
			continue
		}
		var cur strings.Builder
		for _, r := range part {
			if r >= 'A' && r <= 'Z' && cur.Len() > 0 {
				segs = append(segs, cur.String())
				cur.Reset()
			}
			cur.WriteRune(r)
		}
		if cur.Len() > 0 {
			segs = append(segs, cur.String())
		}
	}
	return segs
}

// backfillRow 单对象补全行（报告形态——可审计）。
type backfillRow struct {
	Kind       string   `json:"kind"`
	Scope      string   `json:"scope"`
	Name       string   `json:"name"`
	TagsAdded  []string `json:"tagsAdded,omitempty"`
	Importance int      `json:"importance,omitempty"`
	Rv         int64    `json:"rv,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// metadataMapNode 取/建 metadata 映射节点（yaml.Node 原位——spec/正文零触碰）。
func metadataMapNode(root *yaml.Node, create bool) *yaml.Node {
	if root == nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return nil
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "metadata" {
			if doc.Content[i+1].Kind == yaml.MappingNode {
				return doc.Content[i+1]
			}
			return nil
		}
	}
	if !create {
		return nil
	}
	meta := &yaml.Node{Kind: yaml.MappingNode}
	doc.Content = append(doc.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: schemelib.EnvelopeFieldMetadata}, meta)
	return meta
}

// setMetaValue metadata 映射设键（存在原位 Encode 覆盖；缺席追加）。
func setMetaValue(meta *yaml.Node, key string, val any) {
	for i := 0; i+1 < len(meta.Content); i += 2 {
		if meta.Content[i].Value == key {
			_ = meta.Content[i+1].Encode(val)
			return
		}
	}
	var vn yaml.Node
	_ = vn.Encode(val)
	meta.Content = append(meta.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: key}, &vn)
}

// hasDeclaredTags 对象 content 是否已声明 tags（根 tags 或 metadata.tags）。
func hasDeclaredTags(content []byte) bool {
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil || len(root.Content) == 0 {
		return false
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		k := doc.Content[i].Value
		if k == "tags" {
			return true
		}
		if k == "metadata" && doc.Content[i+1].Kind == yaml.MappingNode {
			m := doc.Content[i+1]
			for j := 0; j+1 < len(m.Content); j += 2 {
				if m.Content[j].Value == "tags" {
					return true
				}
			}
		}
	}
	return false
}

// docTitleDigest title/digest 提取（title/description/summary 首值）。
func docTitleDigest(content []byte) (title, digest string) {
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil || len(root.Content) == 0 {
		return
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		switch doc.Content[i].Value {
		case "title":
			title = doc.Content[i+1].Value
		case "description", "summary", "digest":
			if digest == "" {
				digest = doc.Content[i+1].Value
			}
		}
	}
	return
}

// registerContextBackfill POST /v1/context/backfill（报告逐对象可审计；verbose=1 带行）。
func registerContextBackfill(mux *http.ServeMux, d *deps) {
	mux.HandleFunc("POST /v1/context/backfill", func(w http.ResponseWriter, r *http.Request) {
		repo, ok := d.objects.(repository.Repository)
		if !ok {
			writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "写源未实现 repository.Repository"})
			return
		}
		if d.o.contextIdx == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上下文索引缺席"})
			return
		}
		verbose := r.URL.Query().Get("verbose") == "1"
		sub := subjectFrom(r, nil)
		rep := struct {
			Scanned  int           `json:"scanned"`
			Tagged   int           `json:"tagged"`
			Skipped  int           `json:"skipped"`
			Failed   int           `json:"failed"`
			Rows     []backfillRow `json:"rows,omitempty"`
			Duration string        `json:"durationMs"`
		}{}
		ctx := r.Context()
		type key3 struct{ kind, scope, name string }
		var views []contextidx.DocView
		views = d.o.contextIdx.Project("", "")
		docs := make([]contextidx.Doc, 0, len(views))
		for _, v := range views {
			docs = append(docs, contextidx.Doc{Kind: v.Kind, Scope: v.Scope, Name: v.Name})
		}
		sort.Slice(docs, func(i, j int) bool {
			return docs[i].Kind+"/"+docs[i].Name < docs[j].Kind+"/"+docs[j].Name
		})
		seen := map[key3]bool{}
		start := time.Now()
		for _, dv := range docs {
			k3 := key3{dv.Kind, dv.Scope, dv.Name}
			if seen[k3] {
				continue
			}
			seen[k3] = true
			rep.Scanned++
			cur, err := repo.Get(ctx, dv.Kind, dv.Scope, dv.Name)
			if err != nil {
				rep.Failed++
				if verbose {
					rep.Rows = append(rep.Rows, backfillRow{Kind: dv.Kind, Scope: dv.Scope, Name: dv.Name, Error: "get:" + err.Error()})
				}
				continue
			}
			if hasDeclaredTags(cur.Content) {
				// 归一化通道：v1 误写 map 形态（kind/name/surface 键）→ 重写解析器同源 list
				if !normalizeTagShape(ctx, repo, cur, dv.Kind, dv.Name, d.o.contextIdx) {
					rep.Skipped++
					continue
				}
				rep.Tagged++
				continue
			}
			if d.o.perm != nil {
				if err := d.o.perm.Check(*sub, dv.Scope, "write", permission.ByRole); err != nil {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "补全被权限判定拒绝: " + err.Error() + "（subject=" + sub.ID() + "）"})
					return
				}
			}
			title, digest := docTitleDigest(cur.Content)
			nameTags := nameSegments(dv.Name)
			surface := contextidx.DeriveTags(dv.Name + " " + title + " " + digest + " " + dv.Kind)
			// 形态=解析器同源 [{tag, tag_type}]（tagsOf 读侧契约——map 形态不入索引）
			tagList := []map[string]string{
				{"tag": strings.ToLower(dv.Kind), "tag_type": "kind"},
			}
			for _, nt := range nameTags {
				tagList = append(tagList, map[string]string{"tag": nt, "tag_type": "name"})
			}
			for _, st := range surface {
				tagList = append(tagList, map[string]string{"tag": st, "tag_type": "surface"})
			}
			imp := kindImportance(dv.Kind)
			var root yaml.Node
			if err := yaml.Unmarshal(cur.Content, &root); err != nil {
				rep.Failed++
				if verbose {
					rep.Rows = append(rep.Rows, backfillRow{Kind: dv.Kind, Scope: dv.Scope, Name: dv.Name, Error: "yaml:" + err.Error()})
				}
				continue
			}
			meta := metadataMapNode(&root, true)
			if meta == nil {
				rep.Failed++
				if verbose {
					rep.Rows = append(rep.Rows, backfillRow{Kind: dv.Kind, Scope: dv.Scope, Name: dv.Name, Error: "yaml 根非映射——无法安全注入"})
				}
				continue
			}
			setMetaValue(meta, "tags", tagList)
			setMetaValue(meta, "importance", imp)
			var buf strings.Builder
			enc := yaml.NewEncoder(&buf)
			enc.SetIndent(2)
			if err := enc.Encode(&root); err != nil {
				_ = enc.Close()
				rep.Failed++
				continue
			}
			enc.Close()
			newObj := &repository.Object{
				Kind: cur.Kind, Name: cur.Name, Scope: cur.Scope,
				ResourceVersion: cur.ResourceVersion, Content: []byte(buf.String()),
			}
			rv, _, err := repo.Write(ctx, newObj, "rag-tag-backfill", "rag-tag-backfill:20261130-user-ruling")
			if err != nil {
				rep.Failed++
				if verbose {
					rep.Rows = append(rep.Rows, backfillRow{Kind: dv.Kind, Scope: dv.Scope, Name: dv.Name, Error: "write:" + err.Error()})
				}
				continue
			}
			// 索引增量入账（find/装配即刻可用——不等 Watch 轮询）；face 未暴露具体索引=跳过
			if cix, okc := d.o.contextIdx.(interface {
				UpdateObject(o *repository.Object) bool
			}); okc {
				cix.UpdateObject(newObj)
			}
			rep.Tagged++
			row := backfillRow{Kind: dv.Kind, Scope: dv.Scope, Name: dv.Name, Importance: imp, Rv: rv}
			row.TagsAdded = append(row.TagsAdded, "kind:"+strings.ToLower(dv.Kind))
			for _, s := range nameTags {
				row.TagsAdded = append(row.TagsAdded, "name:"+s)
			}
			for _, t := range surface {
				row.TagsAdded = append(row.TagsAdded, "surface:"+t)
			}
			if verbose {
				rep.Rows = append(rep.Rows, row)
			}
		}
		rep.Duration = fmt.Sprintf("%dms", time.Since(start).Milliseconds())
		writeJSON(w, http.StatusOK, rep)
	})
}

// normalizeTagShape v1 map 形态（kind/name/surface 键）→ 解析器同源 [{tag,tag_type}] list。
// 返回 true=已重写入库；false=形态本就合规或不可修（调用方按 skipped 处理）。
func normalizeTagShape(ctx context.Context, repo repository.Repository, cur *repository.Object, kind, name string, cix any) bool {
	var root yaml.Node
	if err := yaml.Unmarshal(cur.Content, &root); err != nil || len(root.Content) == 0 {
		return false
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return false
	}
	var meta *yaml.Node
	var tagsNode *yaml.Node
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "metadata" && doc.Content[i+1].Kind == yaml.MappingNode {
			meta = doc.Content[i+1]
			break
		}
	}
	if meta == nil {
		return false
	}
	for j := 0; j+1 < len(meta.Content); j += 2 {
		if meta.Content[j].Value == "tags" {
			tagsNode = meta.Content[j+1]
			break
		}
	}
	if tagsNode == nil || tagsNode.Kind != yaml.MappingNode {
		return false // 非 map 形态=本就合规（或根 tags 形态）——不动
	}
	lowerKind := strings.ToLower(kind)
	tagList := []map[string]string{{"tag": lowerKind, "tag_type": "kind"}}
	if v := mapKeyScalar(tagsNode, "name"); v != "" {
		for _, seg := range nameSegments(name) {
			tagList = append(tagList, map[string]string{"tag": seg, "tag_type": "name"})
		}
	}
	if ln := mapKeyList(tagsNode, "surface"); ln != nil {
		for _, it := range ln {
			tagList = append(tagList, map[string]string{"tag": it, "tag_type": "surface"})
		}
	}
	setMetaValue(meta, "tags", tagList)
	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		_ = enc.Close()
		return false
	}
	enc.Close()
	newObj := &repository.Object{
		Kind: cur.Kind, Name: cur.Name, Scope: cur.Scope,
		ResourceVersion: cur.ResourceVersion, Content: []byte(buf.String()),
	}
	rv, _, err := repo.Write(ctx, newObj, "rag-tag-backfill", "rag-tag-backfill:normalize-shape")
	if err != nil {
		return false
	}
	if c, okc := cix.(interface {
		UpdateObject(o *repository.Object) bool
	}); okc {
		c.UpdateObject(newObj)
	}
	_ = rv
	return true
}

// mapKeyScalar map 形态节点取标量串。
func mapKeyScalar(m *yaml.Node, key string) string {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key && m.Content[i+1].Kind == yaml.ScalarNode {
			return m.Content[i+1].Value
		}
	}
	return ""
}

// mapKeyList map 形态节点取字符串列表（surface 序列）。
func mapKeyList(m *yaml.Node, key string) []string {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key && m.Content[i+1].Kind == yaml.SequenceNode {
			var out []string
			for _, it := range m.Content[i+1].Content {
				if it.Kind == yaml.ScalarNode {
					out = append(out, it.Value)
				} else if it.Kind == yaml.MappingNode {
					for j := 0; j+1 < len(it.Content); j += 2 {
						if it.Content[j].Value == "tag" {
							out = append(out, it.Content[j+1].Value)
						}
					}
				}
			}
			return out
		}
	}
	return nil
}
