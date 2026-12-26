// design.go —— 索引扩源（#200）：--design-repo 声明的设计文档仓 markdown 并入 RAG 索引。
//
// 根因（issue #200）：ctxIndex.Build 只枚举文档库（repository）的运行时对象，design-repo
// 的 rule/、concepts/、systems/**/docs/  markdown 从未进索引——rule_eng.md R-ENG-7
// 「≤800 行」因此检索不到，装配器 Rules 段恒空，修代码的 agent 不知道红线。
//
// 本文件把设计文档作为 kind=Doc、scope=design/<repo> 的索引条目并入同一 Index：
//   - BuildDesignDocs：启动期全量并入（docrepo.Set 经窄口 DesignSource 注入，零反向依赖）；
//   - UpsertDesignDoc/RemoveDesignDoc：SystemChannel 事件增量（Start 事件跟随路#200 扩源）；
//   - 关键词在索引期切好（标题+sidecar/frontmatter+正文 ## 小节要点），find 仍零正文扫描红线。
//
// 诚实纪律：设计文档缺席/不可读=索引里无该条（不编造），单份失败不阻断全量。
package contextidx

import (
	"errors"
	"io/fs"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/yamldoc"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// DesignDocKind 设计文档索引条目的 kind 段（与 docrepo.ObjectKey 首段同形态）。
const DesignDocKind = "DesignDoc"

// Keep the declared ownership separate from editable tags and storage scope.
type DesignOwner struct {
	StorageSystem string   `json:"-"`
	Summary       string   `json:"-"`
	DocType       string   `json:"docType,omitempty"`
	System        string   `json:"system,omitempty"`
	SystemGroup   string   `json:"system_group,omitempty"`
	DocScope      string   `json:"docScope,omitempty"`
	Environments  []string `json:"environments,omitempty"`
}

// DesignFile 设计文档清单行（docrepo.File 的窄口投影，装配层适配注入）。
type DesignFile struct {
	Repo string
	Path string
}

// DesignSource 设计文档读源（docrepo.Set 经 cmd/cored 适配满足；本包不反向依赖 docrepo）。
type DesignSource interface {
	List() ([]DesignFile, error)
	Read(repo, path string) ([]byte, error)
}

// DesignDocScope 设计文档索引 scope 形态（scope=design/<repo>，issue #200 声明面）。
func DesignDocScope(repo string) string { return "design/" + strings.TrimSpace(repo) }

// DesignDocName 索引 name=仓内相对路径（与 docrepo ObjectKey 尾段同形态，含多级目录）。
func DesignDocName(path string) string { return strings.ReplaceAll(strings.TrimSpace(path), "\\", "/") }

// designIndexedPath 收录规则、概念、连接器设计与系统文档。
// README/architecture 等仓根文档与 .metadatainfo 侧车不入索引（读面仍由 /v1/design-docs 承载）。
func designIndexedPath(path string) bool {
	p := DesignDocName(path)
	if p == "" || !strings.HasSuffix(p, ".md") {
		return false
	}
	if strings.HasPrefix(p, "rule/") || strings.HasPrefix(p, "concepts/") || strings.HasPrefix(p, "connector-design/") {
		return true
	}
	return (strings.HasPrefix(p, "systems/") || strings.HasPrefix(p, "system_groups/") || strings.HasPrefix(p, "system_group/")) && strings.Contains(p, "/docs/")
}

// ParseDesignDoc 设计文档 markdown → 索引条目（kind=Doc，scope=design/<repo>，name=仓内路径）。
// 复用 ParseDoc 的 frontmatter/侧车同构切分（rule/*.md 的 name/docType/scope 首段即元数据），
// 再补三类索引字段：路径分类 tag、docType tag、正文 ## 小节要点关键词——让「800 行」这类
// 正文硬约束在 find 的关键词空间可命中（find 零正文扫描红线不破：只在 Build 期切一次）。
func ParseDesignDoc(repo, path string, content []byte) *Doc {
	if len(content) == 0 {
		return nil
	}
	scope, name := DesignDocScope(repo), DesignDocName(path)
	o := &repository.Object{Kind: schemelib.KindDoc, Scope: scope, Name: name, Content: content}
	d := ParseDoc(o)
	if d == nil {
		// 无 frontmatter 的纯 markdown：标题取首个 # 或文件名兜底。
		d = &Doc{Kind: schemelib.KindDoc, Scope: scope, Name: name}
		d.Title = firstHeading(content)
	}
	d.Kind, d.Scope, d.Name = schemelib.KindDoc, scope, name
	if d.Title == "" {
		d.Title = designTitleFromPath(name)
	}
	// 路径分类 tag（rule/concepts/systems——装配器 ruleRefs 名字形态同源）。
	d.Tags = append(d.Tags, Tag{Tag: strings.Split(name, "/")[0], TagType: "area"})
	// frontmatter docType tag（rule_eng.md docType: Rule → doc:rule）。
	info := DescribeRepoDesignDoc(repo, path, content)
	d.DesignOwner = DesignOwner{Summary: info.Summary, StorageSystem: info.StorageSystem, DocType: info.DocType, System: info.System, SystemGroup: info.SystemGroup, DocScope: info.DocScope, Environments: info.Environments}
	if dt := info.DocType; dt != "" {
		d.Tags = append(d.Tags, Tag{Tag: strings.ToLower(dt), TagType: "doc"})
	}
	if scheme.IsReferenceDoc(info.DocType) {
		d.Title = info.Title
		if info.System != "" {
			d.Tags = append(d.Tags, Tag{Tag: info.System, TagType: "system"})
		} else if info.SystemGroup != "" {
			d.Tags = append(d.Tags, Tag{Tag: info.SystemGroup, TagType: "system_group"})
		}
		d.Tags = uniqueTags(d.Tags)
		d.Keywords = append(d.Keywords, Tokenize(string(content))...)
	}
	// 正文要点关键词（## 小节标题 + 紧随首行）——「800 行」在 R-ENG-7 小节内可检索。
	d.Keywords = append(d.Keywords, Tokenize(d.Title+" "+name)...)
	d.Keywords = dedupTokens(append(d.Keywords, salientKeywords(content)...))
	return d
}

// designTitleFromPath 无标题文档的展示名兜底（basename 去 .md，非编造标题——来自仓内路径）。
func designTitleFromPath(path string) string {
	base := path
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	return strings.TrimSuffix(base, ".md")
}

// salientKeywords 索引期正文要点抽取（#208-A 扩展）：每个 ##/### 小节标题 + 其后前两行非空正文，
// 另加全文扫描两类硬约束词——①条款号（R-XXX-n 形态，含分段 token）；②数字约束（「800 行」等
// 数量+单位对，token 化后与查询形态对齐）。只进索引字段，find 零正文扫描红线不破。
func salientKeywords(content []byte) []string {
	lines := strings.Split(string(content), "\n")
	var b strings.Builder
	sections := 0
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "## ") && !strings.HasPrefix(t, "### ") {
			continue
		}
		if sections >= 40 {
			break
		}
		sections++
		b.WriteString(" ")
		b.WriteString(strings.TrimSpace(strings.TrimLeft(t, "# ")))
		picked := 0
		for j := i + 1; j < len(lines) && j <= i+8 && picked < 2; j++ {
			nx := strings.TrimSpace(lines[j])
			if nx == "" || strings.HasPrefix(nx, "#") || strings.HasPrefix(nx, "|") || strings.HasPrefix(nx, ">") {
				continue
			}
			b.WriteString(" ")
			b.WriteString(nx)
			picked++
		}
	}
	out := Tokenize(b.String())
	out = append(out, clauseKeywords(string(content))...)
	out = append(out, constraintKeywords(string(content))...)
	return dedupTokens(out)
}

// clauseKeywords 全文条款号抽取（R-ENG-7 形态）：小写整 id + 分段 token——查询
// 「R-ENG-7」经 Tokenize 切成 r/eng/7，两端形态对齐才可命中。
var clauseRe = regexp.MustCompile(`R-[A-Z]{2,8}-\d+`)

func clauseKeywords(text string) []string {
	ms := clauseRe.FindAllString(text, 64)
	out := make([]string, 0, len(ms)*4)
	for _, m := range ms {
		low := strings.ToLower(m)
		out = append(out, low)
		out = append(out, Tokenize(low)...)
	}
	return out
}

// constraintKeywords 数字约束抽取：「≤800 行」「不超过 800 行」等数量+单位对——
// 抽「800」与单位单字（行/条/项/次/秒），查询「800行」两侧 token 均可命中。
// ≥2 位数字起抓（条款号「R-ENG-7 行数上限」的个位段不误判为约束）。
var constraintRe = regexp.MustCompile(`\d{2,6}\s*[行条项次秒个]`)

func constraintKeywords(text string) []string {
	ms := constraintRe.FindAllString(text, 64)
	out := make([]string, 0, len(ms)*2)
	for _, m := range ms {
		out = append(out, Tokenize(m)...)
	}
	return out
}

// dedupTokens 关键词去重（保留首次序，索引字段确定性）。
func dedupTokens(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, k := range in {
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}

// ───────────────────────── 索引接入（全量 + 增量）─────────────────────────

// bindDesignSource 装配设计文档读源（Start 例程先于 --design-repo 装配启动——独立锁零竞争）。
func (ix *Index) bindDesignSource(src DesignSource) {
	ix.designMu.Lock()
	ix.designSrc = src
	ix.designMu.Unlock()
}

// designSource 当前读源快照（nil=设计文档面未装配）。
func (ix *Index) designSource() DesignSource {
	ix.designMu.RLock()
	defer ix.designMu.RUnlock()
	return ix.designSrc
}

// BindDesignSource 装配后注入读源（供 SystemChannel 增量路径——全量构建用 BuildDesignDocs 自带绑定）。
func (ix *Index) BindDesignSource(src DesignSource) { ix.bindDesignSource(src) }

// BuildDesignDocs 启动期全量并入设计文档（白名单路径过滤；单份失败跳过不阻断）。
// 不重置运行时对象条目——两类条目在同一 docs map 归并（kind/scope 天然隔离）。
func (ix *Index) BuildDesignDocs(src DesignSource) error {
	if ix == nil || src == nil {
		return nil
	}
	files, err := src.List()
	if err != nil {
		return err
	}
	ix.bindDesignSource(src)
	for _, f := range files {
		ix.refreshDesignDoc(src, f.Repo, f.Path)
	}
	return nil
}

// disabledDesignSource 停用态读源（可选口面——docrepo 适配器实现；缺席=一律视为未停用）。
type disabledDesignSource interface {
	Disabled(repo, path string) (bool, error)
}

// statusDesignSource 文档状态读源（可选口面——active|reference|disabled）。
type statusDesignSource interface {
	Status(repo, path string) (string, error)
}

// docScopeSource 文档范围读源（可选口面——侧车 docScope 元数据）。
type docScopeSource interface {
	DocScope(repo, path string) string
}

type environmentsSource interface {
	Environments(repo, path string) []string
}

func designEnvironmentsOf(src DesignSource, repo, path string, content []byte) []string {
	info := DescribeRepoDesignDoc(repo, path, content)
	seen := map[string]bool{}
	var out []string
	add := func(list []string) {
		for _, v := range list {
			v = strings.ToLower(strings.TrimSpace(v))
			if v != "" && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	add(info.Environments)
	if s, ok := src.(environmentsSource); ok {
		add(s.Environments(repo, path))
	}
	return out
}

func designDocScopeOf(src DesignSource, repo, path string, content []byte) string {
	if scope, ok := src.(docScopeSource); ok {
		if v := strings.TrimSpace(scope.DocScope(repo, path)); v != "" {
			return strings.ToLower(v)
		}
	}
	info := DescribeRepoDesignDoc(repo, path, content)
	return strings.ToLower(strings.TrimSpace(info.DocScope))
}

func designStatusOf(src DesignSource, repo, path string, content []byte) string {
	if state, ok := src.(statusDesignSource); ok {
		if status, err := state.Status(repo, path); err == nil && status != "" {
			return status
		}
	}
	docType, _, _ := yamldoc.DocumentClass(content)
	info := DescribeRepoDesignDoc(repo, path, content)
	if docType == "" {
		docType = info.DocType
	}
	if scheme.IsReferenceDoc(docType) {
		return docstatus.Reference
	}
	return docstatus.Active
}

// refreshDesignDoc uses both the document and its metadata sidecar when available.
// Disabled documents leave the index so keyword search never surfaces them; the
// same event path re-adds them when they are enabled again.
func (ix *Index) refreshDesignDoc(src DesignSource, repo, path string) {
	if src == nil || !strings.HasSuffix(path, ".md") {
		return
	}
	content, err := src.Read(repo, path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			ix.RemoveDesignDoc(repo, path)
		}
		return
	}
	if state, ok := src.(disabledDesignSource); ok {
		if off, err := state.Disabled(repo, path); err == nil && off {
			if !ix.RemoveDesignDoc(repo, path) {
				// 未入索引的文档停用同样推进版本：引用目录缓存以索引版本为键，须立即失效。
				ix.version.Add(1)
			}
			return
		}
	}
	ix.upsertDesignDoc(repo, path, content, designStatusOf(src, repo, path, content))
}

// OnDesignChange installs the derived-view refresh hook, outside index locks.
func (ix *Index) OnDesignChange(f func(string, []byte)) { ix.designChange.Store(&f) }
func (ix *Index) notifyDesignChange(repo, path string, content []byte) {
	if f := ix.designChange.Load(); f != nil && *f != nil {
		(*f)("DesignDoc/"+repo+"/"+path, content)
	}
}

// UpsertDesignDoc 单份设计文档增量落索引（SystemChannel 事件跟随路；不可解析=摘除）。
func (ix *Index) UpsertDesignDoc(repo, path string, content []byte) bool {
	if ix == nil || !strings.HasSuffix(path, ".md") {
		return false
	}
	status := designStatusOf(ix.designSource(), repo, path, content)
	return ix.upsertDesignDoc(repo, path, content, status)
}

func (ix *Index) upsertDesignDoc(repo, path string, content []byte, status string) bool {
	if ix == nil || !strings.HasSuffix(path, ".md") {
		return false
	}
	if status == docstatus.Disabled {
		return ix.RemoveDesignDoc(repo, path)
	}
	docScope := designDocScopeOf(ix.designSource(), repo, path, content)
	environments := designEnvironmentsOf(ix.designSource(), repo, path, content)
	reference := status == docstatus.Reference || docScope == "devops"
	if !designIndexedPath(path) && !reference {
		if _, exists := ix.Get(schemelib.KindDoc, DesignDocScope(repo), DesignDocName(path)); exists {
			ix.RemoveDesignDoc(repo, path)
		}
		return false
	}
	d := ParseDesignDoc(repo, path, content)
	if d == nil {
		return ix.RemoveDesignDoc(repo, path)
	}
	d.ReferenceOnly = reference
	d.DocScope = docScope
	d.Environments = environments
	if docScope != "" {
		d.Tags = uniqueTags(append(d.Tags, Tag{Tag: docScope, TagType: "docScope"}))
	}
	for _, env := range environments {
		d.Tags = uniqueTags(append(d.Tags, Tag{Tag: env, TagType: "environment"}))
	}
	if reference {
		// Reference-status documents are searchable as reference material
		// regardless of their path (explicitly marked in prompts).
		d.Keywords = dedupTokens(append(d.Keywords, Tokenize(string(content))...))
	}
	if source, ok := ix.designSource().(interface {
		ReadTags(repo, path string) []Tag
	}); ok {
		d.Tags = uniqueTags(append(d.Tags, source.ReadTags(repo, path)...))
		d.Keywords = dedupTokens(append(d.Keywords, Tokenize(strings.Join(tagNames(d.Tags), " "))...))
	}
	ix.putDesignDoc(d)
	ix.notifyDesignChange(repo, path, content)
	return true
}

// RemoveDesignDoc 单份设计文档摘除（删除面：删后 find 立即不命中）。
func (ix *Index) RemoveDesignDoc(repo, path string) bool {
	if ix == nil {
		return false
	}
	key := docKey(schemelib.KindDoc, DesignDocScope(repo), DesignDocName(path))
	ix.mu.Lock()
	previous, ok := ix.docs[key]
	delete(ix.docs, key)
	if ok {
		ix.version.Add(1)
	}
	ix.mu.Unlock()
	ix.shards.invalidateTagChanges(previous, nil)
	ix.notifyDesignChange(repo, path, nil)
	return ok
}

// DesignLen 当前索引内设计文档条目数（装配日志/验收观测面）。
func (ix *Index) DesignLen() int {
	if ix == nil {
		return 0
	}
	n := 0
	ix.mu.RLock()
	for _, d := range ix.docs {
		if d.Kind == schemelib.KindDoc && strings.HasPrefix(d.Scope, "design/") {
			n++
		}
	}
	ix.mu.RUnlock()
	return n
}

// putDesignDoc 落单条设计文档 chunk 并推进版本（缓存键随版本自然失效）。
func (ix *Index) putDesignDoc(d *Doc) {
	ix.mu.Lock()
	previous := ix.docs[d.Key()]
	ix.docs[d.Key()] = d
	ix.version.Add(1)
	ix.mu.Unlock()
	ix.shards.invalidateTagChanges(previous, d)
}

// docKey 与 Doc.Key 同形态（Remove 侧无 Doc 实例时用）。
func docKey(kind, scope, name string) string { return kind + "/" + scope + "/" + name }

// splitDesignInvolved DesignDoc/<repo>/<path> 拆解（path 含多级 / ，不能用 splitInvolved 尾段当 name）。
func splitDesignInvolved(involved string) (repo, path string, ok bool) {
	rest, found := strings.CutPrefix(involved, DesignDocKind+"/")
	if !found {
		return "", "", false
	}
	repo, path, found = strings.Cut(rest, "/")
	if !found || repo == "" || path == "" {
		return "", "", false
	}
	return repo, path, true
}
