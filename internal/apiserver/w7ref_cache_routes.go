// w7ref_cache_routes.go —— 对外 ref 自动缓存面（2026-12-01 用户裁决「ref 对外自动有缓存，
// 缓存到文档存储中，缓存时间可配置默认永久，scheme 可配置；默认查看对外的 ref 简单展示描述，
// 详细的直接看缓存」；形态扩展「lark_doc:url」——connectorLark 供给 Ref 使用的 scheme）。
//
// 形态与存储：
//   - 外部 ref 形态 `lark_doc:<url|token>`（及通用 `url:<url>`）→ 缓存对象 Doc/refcache/<word>/<slug>
//     （frontmatter title/digest=简单描述 + metadata.refSource/cachedAt/refCacheTTL；正文=缓存全文
//     ——落 --docs-db 文档存储，git 历史面天然留账，R-ENG-11 最终一致性）；
//   - TTL 权威源=scheme runtime.refCache.defaultTTL（duration；0=永久），对象 frontmatter
//     refCacheTTL 可逐 ref 覆盖；过期读=诚实标注 expired
//   - 刷新通路=形态→连接器映射（runtime.refCache.connectors，缺省 lark_doc→connectops-feishu
//     op=lark-doc）：连接器缺席/失败=诚实降级（缓存缺席=未缓存，不编造）。
//
// 面：
//
//	GET /v1/refs/cache                     简单展示（默认视图——title/digest/缓存状态/时间）
//	GET /v1/refs/cache/detail?id=&refresh=1 缓存全文（refresh=1 先走连接器刷新再落缓存）
package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// refcacheWord 外部 ref 形态注册表（word→(连接器缺省名, op 契约名)——scheme
// runtime.refCache.connectors 可覆盖连接器名）。
var refcacheWords = map[string][2]string{
	"lark_doc": {"connectops-feishu", "lark-doc"}, // lark_doc:url → connectorLark
	"url":      {"connectops-docs", "fetch"},      // url:<url> → 通用网页抓取
}

// refcacheNormalize 形态归一（连字符/大小写→注册表键形态）。
func refcacheNormalize(word string) string {
	w := strings.ToLower(strings.TrimSpace(word))
	w = strings.ReplaceAll(w, "-", "_")
	if _, ok := refcacheWords[w]; ok {
		return w
	}
	return ""
}

// refcacheParse 外部 ref 拆解：<word>:<locator>（locator 允许含冒号/斜杠——URL 形态）。
func refcacheParse(id string) (word, locator string, ok bool) {
	i := strings.Index(id, ":")
	if i <= 0 || i+1 >= len(id) {
		return "", "", false
	}
	word = refcacheNormalize(id[:i])
	if word == "" {
		return "", "", false
	}
	return word, id[i+1:], true
}

// refcacheSlug 缓存对象名（locator 可读前缀 + 摘要哈希尾——同名稳定、可读可辨）。
func refcacheSlug(locator string) string {
	h := sha256.Sum256([]byte(locator))
	prefix := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, locator)
	if len(prefix) > 24 {
		prefix = prefix[:24]
	}
	return strings.ToLower(prefix) + "-" + hex.EncodeToString(h[:4])
}

// refcacheTTLOf 缓存 TTL（scheme runtime.refCache.defaultTTL 权威——每读热取；对象
// frontmatter refCacheTTL 覆盖；0=永久）。解析失败=0。
func refcacheTTLOf(sch *scheme.Scheme, objTTL string) time.Duration {
	parse := func(v string) time.Duration {
		v = strings.TrimSpace(v)
		if v == "" {
			return 0
		}
		if d, err := time.ParseDuration(v); err == nil && d >= 0 {
			return d
		}
		return 0
	}
	ttl := time.Duration(0)
	if sch != nil {
		if rt, ok := sch.Spec.Runtime["refCache"].(map[string]any); ok {
			ttl = parse(fmt.Sprint(rt["defaultTTL"]))
		}
	}
	if objTTL != "" {
		ttl = parse(objTTL)
	}
	return ttl
}

// refcacheConnector 形态→连接器名（scheme runtime.refCache.connectors 覆盖注册表缺省）。
func refcacheConnector(sch *scheme.Scheme, word string) string {
	def := refcacheWords[word][0]
	if sch != nil {
		if rt, ok := sch.Spec.Runtime["refCache"].(map[string]any); ok {
			if m, ok := rt["connectors"].(map[string]any); ok {
				if v, ok := m[word]; ok {
					if s, ok := v.(string); ok && s != "" {
						return s
					}
				}
			}
		}
	}
	return def
}

// refcacheCacheObj 缓存对象键（kind=Doc scope=refcache/<word> name=<slug>——文档存储同库，
// 既有对象读面/索引/历史全部天然可见，零新存储）。
func refcacheCacheObj(word, locator string) (kind, scope, name string) {
	return schemelib.KindDoc, "refcache/" + word, refcacheSlug(locator)
}

// refcacheSimple 简单展示行（默认视图——title/digest/缓存状态；未缓存=诚实缺席形态）。
type refcacheSimple struct {
	ID       string `json:"id"`
	Word     string `json:"word"`
	Locator  string `json:"locator"`
	Title    string `json:"title,omitempty"`
	Digest   string `json:"digest,omitempty"`
	Cached   bool   `json:"cached"`
	CachedAt string `json:"cachedAt,omitempty"`
	Expires  string `json:"expires,omitempty"`
	Expired  bool   `json:"expired,omitempty"`
	CacheRef string `json:"cacheRef,omitempty"` // Doc/refcache/<word>/<slug>——详细看缓存的直达锚
}

// refcacheFront 标量 frontmatter 直读（title/digest/metadata.*——对象无结构化 Metadata，
// 原文 yaml 解析一次；解析失败=空 map 诚实缺席）。
func refcacheFront(content []byte) map[string]string {
	out := map[string]string{}
	text := string(content)
	if !strings.HasPrefix(text, "---") {
		return out
	}
	lines := strings.Split(text, "\n")
	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		return out
	}
	section := ""
	for _, ln := range lines[1:closeIdx] {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(ln, "  ") {
			if kv := strings.SplitN(trimmed, ":", 2); len(kv) == 2 && section != "" {
				out[section+"."+kv[0]] = strings.Trim(strings.TrimSpace(kv[1]), "\"'")
			}
			continue
		}
		if kv := strings.SplitN(trimmed, ":", 2); len(kv) == 2 {
			k, v := kv[0], strings.Trim(strings.TrimSpace(kv[1]), "\"'")
			if v == "" {
				section = k // 子块（metadata: 等）
			} else {
				section = ""
				out[k] = v
			}
		}
	}
	return out
}

// refcacheReadCache 读缓存对象（缺席=ok=false；frontmatter 形态随 repository 对象投影）。
func refcacheReadCache(ctx context.Context, objSrc ObjectSource, word, locator string) (*repository.Object, bool) {
	kind, scope, name := refcacheCacheObj(word, locator)
	o, err := objSrc.Get(ctx, kind, scope, name)
	if err != nil || o == nil {
		return nil, false
	}
	return o, true
}

// registerW7RefCacheRoutes 对外 ref 缓存读写面（写=缓存入库，fieldManager=refcache:resolve 审计可溯）。
func registerW7RefCacheRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/refs/cache", func(w http.ResponseWriter, r *http.Request) {
		if d.objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "对象库未装配（ref 缓存缺权威来源）"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		ix, err := w7refBuildIndex(ctx, d.sch, d.objects, d.o.applyLog, d.o.eventLog, d.runs)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		out := []refcacheSimple{}
		ids := make([]string, 0, len(ix.ByID))
		for id := range ix.ByID {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			word, locator, ok := refcacheParse(id)
			if !ok {
				continue // 内部 ref 不走缓存面（builtin/core 形态既有 coreRef 直达）
			}
			row := refcacheSimple{ID: id, Word: word, Locator: locator, Cached: false}
			if o, okc := refcacheReadCache(ctx, d.objects, word, locator); okc {
				row.Cached = true
				row.CacheRef = "Doc/refcache/" + word + "/" + o.Name
				meta := refcacheFront(o.Content)
				row.Title = meta["title"]
				row.Digest = meta["digest"]
				at := meta["metadata.cachedAt"]
				row.CachedAt = at
				ttl := refcacheTTLOf(d.sch, meta["metadata.refCacheTTL"])
				if at != "" {
					if t, e := time.Parse(time.RFC3339, at); e == nil {
						if ttl > 0 {
							exp := t.Add(ttl)
							row.Expires = exp.UTC().Format(time.RFC3339)
							row.Expired = time.Now().After(exp)
						}
					}
				}
			}
			out = append(out, row)
		}
		if word := r.URL.Query().Get("word"); word != "" {
			want := refcacheNormalize(word)
			f := out[:0]
			for _, row := range out {
				if row.Word == want {
					f = append(f, row)
				}
			}
			out = f
		}
		writeJSON(w, http.StatusOK, map[string]any{"count": len(out), "entries": out})
	})

	mux.HandleFunc("GET /v1/refs/cache/detail", func(w http.ResponseWriter, r *http.Request) {
		if d.objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "对象库未装配"})
			return
		}
		id := r.URL.Query().Get("id")
		word, locator, ok := refcacheParse(id)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id 形态非法（期望 <word>:<locator>，word ∈ lark_doc|url）"})
			return
		}
		refresh := r.URL.Query().Get("refresh") == "1"
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()

		if refresh {
			refcacheRefresh(ctx, d, word, locator, id) // 失败=诚实注记，不阻断读缓存
		}
		o, okc := refcacheReadCache(ctx, d.objects, word, locator)
		if !okc {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error": "缓存缺席（连接器" + fmt.Sprint(refcacheConnector(d.sch, word)) + "未拉取或拉取失败——诚实缺席不编造）", "id": id})
			return
		}
		meta := refcacheFront(o.Content)
		ttl := refcacheTTLOf(d.sch, meta["metadata.refCacheTTL"])
		expired := false
		if ttl > 0 && meta["metadata.cachedAt"] != "" {
			if t, e := time.Parse(time.RFC3339, meta["metadata.cachedAt"]); e == nil {
				expired = time.Now().After(t.Add(ttl))
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id": id, "cacheRef": "Doc/refcache/" + word + "/" + o.Name,
			"title": meta["title"], "digest": meta["digest"],
			"cachedAt": meta["metadata.cachedAt"], "ttl": ttl.String(), "expired": expired,
			"content": string(o.Content),
		})
	})
}

// refcacheRefresh 连接器拉取→缓存入库（连接器缺席/失败=返回原因，调用方注记不阻断）。
func refcacheRefresh(ctx context.Context, d *deps, word, locator, id string) (string, error) {
	connName := refcacheConnector(d.sch, word)
	op := refcacheWords[word][1]
	c, ok := connectors.LookupOpsConnector(connName)
	if !ok {
		return "", fmt.Errorf("连接器 %s 未注册（形态 %s 拉取通路缺席——诚实降级）", connName, word)
	}
	params, _ := json.Marshal(map[string]any{"url": locator, "id": id})
	res, err := c.Invoke(ctx, op, params)
	if err != nil {
		return "", fmt.Errorf("连接器 %s op=%s 拉取失败: %v", connName, op, err)
	}
	var payload struct {
		Title   string `json:"title"`
		Digest  string `json:"digest"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(res, &payload); err != nil {
		return "", fmt.Errorf("连接器回执不可解析: %v", err)
	}
	if strings.TrimSpace(payload.Content) == "" {
		return "", fmt.Errorf("连接器回执零正文（诚实缺席——不落空缓存）")
	}
	kind, scope, name := refcacheCacheObj(word, locator)
	now := time.Now().UTC().Format(time.RFC3339)
	doc := fmt.Sprintf("---\ntitle: %s\ndigest: %s\nmetadata:\n  refSource: %s\n  cachedAt: %s\ntags:\n  - {tag: refcache, tag_type: area}\n---\n%s\n",
		refcacheYAMLLine(payload.Title, id), refcacheYAMLLine(payload.Digest, id), id, now, payload.Content)
	obj := &repository.Object{Kind: kind, Scope: scope, Name: name, Content: []byte(doc)}
	if d.applier == nil {
		return "", fmt.Errorf("apply 面未装配（缓存入库缺写通路）")
	}
	opt := apply.Options{FieldManager: "refcache:resolve", ReasonRef: id}
	if _, err := d.applier.Apply(ctx, obj, opt); err != nil {
		// noop=幂等重入照常（同一 ref 重拉同内容）；其余错误如实上报
		if !strings.Contains(err.Error(), "noop") {
			return "", fmt.Errorf("缓存入库失败: %v", err)
		}
	}
	return "Doc/" + scope + "/" + name, nil
}

// refcacheYAMLLine 标量单行化（换行/冒号前缀防破 frontmatter——不引 YAML 库，值兜底引号形态）。
func refcacheYAMLLine(s, fallback string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	if s == "" {
		s = fallback
	}
	s = strings.ReplaceAll(s, "\"", "'")
	return s
}
