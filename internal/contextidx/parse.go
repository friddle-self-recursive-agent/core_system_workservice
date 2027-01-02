// parse.go —— 对象 frontmatter → 索引条目（Doc chunk）的单对象切分器。
//
// 形态（与 repository.splitDoc 同构）：前导 `---` 围栏=md（元数据容器=frontmatter 根，
// 扁平键）；否则整文=yaml（容器=`metadata:` 区，scheme.yaml conventions；无 metadata 区=
// 根映射兜底——声明面对象 tags 直住根的导出形态兼容）。
// 采集字段（索引字段口径=gen-metadatainfo.mjs / R-DOC-6 / R-DOC-9）：
//   - tags: [{tag, tag_type}] 对清单（tagType 别名 tag_type/tagType 双收）；
//   - importance: 0–100 整数
//   - title: frontmatter title，缺席取正文首个 `# ` 标题，再缺席=name；
//   - digest/summary: 摘要形态（S_kw 关键词第二来源）；
//   - trace: metadata.trace（yaml 嵌套）或 frontmatter 扁平 trace（md 导出形态）——R-DOC-9。
//
// 解析失败=返回 nil（增量路径=摘除自身 chunk；坏对象在写路径已被存储层 ErrContent 拦，
// 读面只对可解析文档负责）。
package contextidx

import (
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const (
	ctxFieldTitle       = "title"
	ctxFieldSummary     = "summary"
	ctxFieldDescription = "description"
	ctxFieldDesc        = "desc"
)

// ParseDoc 对象 → 索引条目（单对象 chunk）。不可解析=nil。
func ParseDoc(o *repository.Object) *Doc {
	if o == nil || len(o.Content) == 0 {
		return nil
	}
	root, container, body, ok := splitFront(o.Content)
	if !ok {
		return nil
	}
	// 元数据查找：md frontmatter 扁平键（root）∪ metadata 子块（scheme 形态）双收。
	// splitFront 对 md 返回 container=root；对 yaml 返回 container=metadata（缺席=root）。
	meta := mapGet(root, "metadata")
	if meta == nil || meta.Kind != yaml.MappingNode {
		meta = root
	}
	d := &Doc{sourceHash: sourceHash(o.Content), Kind: o.Kind, Scope: o.Scope, Name: o.Name, RV: o.ResourceVersion}
	spec := mapGet(root, "spec")
	d.Title = scalarIn(container, root, "title")
	if d.Title == "" {
		d.Title = scalarOf(spec, ctxFieldTitle)
	}
	if d.Title == "" {
		d.Title = firstHeading(body)
	}
	if v, ok := intIn(root, meta, "importance"); ok {
		d.Importance = v
		d.baseImportance = v // 合成前声明基准（Δ_emp 重投影用——不写回正文防二次合成漂移）
	}
	d.Level = strings.ToUpper(strings.TrimSpace(scalarIn(root, meta, "level")))
	// 界面人工评分：scheme 形态 humanScore 与侧车形态 human_score 双收；
	// nil=未评分（与显式 0 分严格区分——R-CTX-4/R-DOC-6 ？0–100）。
	if v, ok := intIn(root, meta, "humanScore"); ok {
		d.HumanScore = &v
	} else if v, ok := intIn(root, meta, "human_score"); ok {
		d.HumanScore = &v
	}
	d.Importance = SynthesizeImportance(d.Importance, d.Level, d.HumanScore)
	d.Tags = objectTagsScoped(o.Kind, o.Scope, root, container)
	d.Digest = scalarIn(container, root, "digest")
	if d.Digest == "" {
		d.Digest = scalarIn(container, root, "summary")
	}
	if d.Digest == "" {
		d.Digest = scalarOf(spec, ctxFieldSummary)
	}
	if d.Digest == "" {
		d.Digest = scalarOf(spec, ctxFieldDescription)
	}
	if d.Digest == "" {
		d.Digest = scalarOf(spec, ctxFieldDesc)
	}
	if d.Digest == "" && o.Kind == schemelib.KindProvider {
		d.Digest = providerDigest(root)
	}
	if d.Title == "" && o.Kind == schemelib.KindReport {
		d.Title = scalarOf(spec, schemelib.ReportFieldAlias)
		if d.Title == "" {
			d.Title = scalarOf(spec, schemelib.ReportFieldType)
		}
	}
	d.Trace = traceIn(container, root)
	// bundle 入口五上游指针（R-TYPE-4 / concepts/scheme.md §5 规则 9）：仅 Scheme 对象解析
	// spec.conceptRef/defineRef/docRef/validateRef/templateRef（core://|self:// 形态）与
	// spec.kinds[].kind 名清单——definedBy trace 与 DocChain(kind) 的索引面数据源；缺席=零值。
	d.ChainRefs = chainRefsIn(root)
	d.BundleKinds = bundleKindsIn(root)
	// 关键词=标题+摘要+name（索引期一次切好——find 零正文扫描红线）。
	kwText := d.Title + " " + d.Digest + " " + d.Name + " " + strings.Join(tagNames(d.Tags), " ")
	if text := objectSpecText(spec); text != "" {
		kwText += " " + text
	}
	if labels := labelsText(root); labels != "" {
		kwText += " " + labels
	}
	// Only explicit code anchors are searchable. Do not index external URLs
	// or arbitrary frontmatter, and never resolve a code ref at lookup time.
	if refs := mapGet(meta, "refs"); refs != nil && refs.Kind == yaml.SequenceNode {
		for _, item := range refs.Content {
			if item.Kind != yaml.MappingNode || scalarOf(item, schemelib.FrontmatterRefFieldType) != "code" {
				continue
			}
			id := scalarOf(item, schemelib.FrontmatterRefFieldId)
			if strings.HasPrefix(id, "code:") && !strings.Contains(id, "://") {
				kwText += " " + strings.TrimPrefix(id, "code:") + " " + scalarOf(item, schemelib.FrontmatterRefFieldSummary)
			}
		}
	}
	d.Related = relatedFromContent(o.Content, d.Trace, o.Kind+"/"+o.Scope+"/"+o.Name)
	if len(d.Related) > 0 {
		kwText += " " + strings.Join(d.Related, " ")
	}
	d.Keywords = Tokenize(kwText)
	if d.Title == "" {
		d.Title = o.Name
	}
	return d
}

// splitFront 拆 frontmatter：返回根映射、元数据容器、正文。
func splitFront(raw []byte) (root, container *yaml.Node, body []byte, ok bool) {
	text := string(raw)
	if strings.HasPrefix(text, "---") {
		lines := strings.Split(text, "\n")
		if strings.TrimSpace(lines[0]) != "---" {
			return nil, nil, nil, false
		}
		closeIdx := -1
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				closeIdx = i
				break
			}
		}
		if closeIdx < 0 {
			return nil, nil, nil, false
		}
		front := strings.Join(lines[1:closeIdx], "\n")
		var node yaml.Node
		if err := yaml.Unmarshal([]byte(front), &node); err != nil {
			return nil, nil, nil, false
		}
		if len(node.Content) == 0 || node.Content[0].Kind != yaml.MappingNode {
			return nil, nil, nil, false
		}
		root = node.Content[0]
		return root, root, []byte(strings.Join(lines[closeIdx+1:], "\n")), true
	}
	var node yaml.Node
	if err := yaml.Unmarshal(raw, &node); err != nil {
		return nil, nil, nil, false
	}
	if len(node.Content) == 0 || node.Content[0].Kind != yaml.MappingNode {
		return nil, nil, nil, false
	}
	root = node.Content[0]
	container = mapGet(root, "metadata")
	if container == nil || container.Kind != yaml.MappingNode {
		container = root // 无 metadata 区=根兜底（tags 直住根的形态）
	}
	return root, container, raw, true
}

// mapGet 映射节点取键值（yaml.v3 Content 交替 key/value）。
func mapGet(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// scalarIn 标量字段查找（metadata 区优先、root 兜底——形态双收；缺席/非标量=空）。
func scalarIn(c1, c2 *yaml.Node, key string) string {
	if v := scalarOf(c1, key); v != "" {
		return v
	}
	return scalarOf(c2, key)
}

// scalarOf 容器内标量字段（缺席/非标量=空）。
func scalarOf(container *yaml.Node, key string) string {
	n := mapGet(container, key)
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return strings.TrimSpace(n.Value)
}

// intOf 容器内整数字段（0–100 夹取——importance 标度红线）。
func intOf(container *yaml.Node, key string) (int, bool) {
	n := mapGet(container, key)
	if n == nil || n.Kind != yaml.ScalarNode {
		return 0, false
	}
	var v int
	if err := yaml.Unmarshal([]byte(n.Value), &v); err != nil {
		return 0, false
	}
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	return v, true
}

// intIn 整数字段（metadata 区优先 root 兜底）。
func intIn(c1, c2 *yaml.Node, key string) (int, bool) {
	if v, ok := intOf(c1, key); ok {
		return v, true
	}
	return intOf(c2, key)
}

// tagsOf tags 对清单（[{tag, tag_type}]；tagType/tag_type 双收；缺 tag 名的项跳过）。
// 字符串形态三收（2026-11-28 tags 批）：["domain:console"]=前缀拆 tag_type（导出/手写便捷形态）、
// ["console"]=裸词 TagType 空（存量对象 metadata.tags 兼容读——读侧不迁移旧形态，
// 分组归并由读侧词表/前端兜，R-CTX-3 读侧兼容旧 spec.metadata.* 同口径）。
func tagsOf(container *yaml.Node) []Tag {
	n := mapGet(container, "tags")
	if n == nil {
		return nil
	}
	var out []Tag
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			typ, value := n.Content[i].Value, n.Content[i+1]
			switch value.Kind {
			case yaml.ScalarNode:
				out = append(out, Tag{Tag: strings.TrimSpace(value.Value), TagType: typ})
			case yaml.SequenceNode:
				for _, item := range value.Content {
					if item.Kind == yaml.ScalarNode {
						out = append(out, Tag{Tag: strings.TrimSpace(item.Value), TagType: typ})
					}
				}
			}
		}
		return out
	}
	if n.Kind != yaml.SequenceNode {
		return nil
	}
	for _, item := range n.Content {
		if item.Kind != yaml.MappingNode {
			if item.Kind == yaml.ScalarNode {
				if v := strings.TrimSpace(item.Value); v != "" {
					if typ, tag, found := strings.Cut(v, ":"); found && tag != "" {
						out = append(out, Tag{Tag: tag, TagType: typ})
					} else if !found {
						out = append(out, Tag{Tag: v})
					}
				}
			}
			continue
		}
		name := scalarOf(item, "tag")
		if name == "" {
			continue
		}
		typ := scalarOf(item, "tag_type")
		if typ == "" {
			typ = scalarOf(item, "tagType")
		}
		out = append(out, Tag{Tag: name, TagType: typ})
	}
	return out
}

// ObjectTagKeys exposes the same tags as the index for catalogue rows and tag filters.
func ObjectTagKeys(kind string, content []byte) []string {
	root, container, _, ok := splitFront(content)
	if !ok {
		return nil
	}
	return tagKeys(objectTagsScoped(kind, "", root, container))
}

// objectTags 兼容旧调用形态（不区分设计文档 scope 的 kind 兜底标签）。
func objectTags(kind string, root, container *yaml.Node) []Tag {
	return objectTagsScoped(kind, "", root, container)
}

func objectTagsScoped(kind, scope string, root, container *yaml.Node) []Tag {
	spec := mapGet(root, "spec")
	var declared []Tag
	for _, node := range []*yaml.Node{container, root, mapGet(root, "metadata"), mapGet(spec, schemelib.CatalogFieldMetadata), spec} {
		declared = append(declared, tagsOf(node)...)
	}
	userDeclared := len(declared)
	if kind == schemelib.KindProvider {
		declared = append(declared, Tag{Tag: kind, TagType: "kind"})
		declared = append(declared, providerTags(root)...)
	}
	if kind == schemelib.KindDocumentDiff {
		declared = append(declared, Tag{Tag: schemelib.KindDocumentDiff, TagType: schemelib.EnvelopeFieldKind})
		if target := strings.Split(scalarOf(spec, schemelib.DocumentDiffFieldTarget), "/"); len(target) >= 3 && target[0] != "" {
			declared = append(declared, Tag{Tag: target[0], TagType: "target"})
		}
		if agent := scalarOf(spec, schemelib.DocumentDiffFieldAgent); agent != "" && len(agent) <= 100 && !strings.ContainsAny(agent, "\r\n") {
			declared = append(declared, Tag{Tag: agent[strings.LastIndex(agent, "/")+1:], TagType: "agent"})
		}
	} else if userDeclared == 0 && !(kind == schemelib.KindDoc && strings.HasPrefix(scope, "design/")) {
		// 无显式标签的对象同样携带 kind 标签（覆盖 Provider/Report/SessionLog 等全部形态）。
		declared = append(declared, Tag{Tag: kind, TagType: "kind"})
	}
	// 结构化属性派生标签：Provider（provider-kind/labels）、Report（report/type/system）、
	// SessionLog（workflow/node/status）等，供 find 的 tag 因子与其他对象同口径计分。
	declared = append(declared, objectDerivedTags(kind, spec)...)
	return uniqueTags(declared)
}

// providerDigest derives safe searchable text and tags from Provider spec for
// context.find. Never includes auth, secret refs, URL paths, queries or userinfo.
func providerFields(root *yaml.Node) (spec, cfg *yaml.Node, kind, typ, group string) {
	spec = mapGet(root, "spec")
	cfg = mapGet(spec, schemelib.ProviderFieldConfig)
	kind = strings.ToLower(strings.TrimSpace(scalarOf(spec, schemelib.ProviderFieldKind)))
	if kind == "" {
		kind = strings.ToLower(strings.TrimSpace(scalarOf(cfg, "kind")))
	}
	typ = strings.ToLower(strings.TrimSpace(scalarOf(spec, schemelib.ProviderFieldType)))
	if typ == "" {
		typ = strings.ToLower(strings.TrimSpace(scalarOf(cfg, "type")))
	}
	group = strings.TrimSpace(scalarOf(cfg, "system"))
	if group == "" {
		group = strings.TrimSpace(scalarOf(spec, schemelib.ProviderFieldSystem))
	}
	return spec, cfg, kind, typ, group
}

func providerStringList(cfg *yaml.Node, key string) []string {
	n := mapGet(cfg, key)
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	var out []string
	for _, item := range n.Content {
		if item.Kind == yaml.ScalarNode && strings.TrimSpace(item.Value) != "" {
			out = append(out, strings.TrimSpace(item.Value))
		}
	}
	return out
}

func providerTags(root *yaml.Node) []Tag {
	_, _, kind, typ, group := providerFields(root)
	var out []Tag
	if kind != "" {
		out = append(out, Tag{Tag: kind, TagType: "provider"})
	}
	if typ != "" && typ != kind {
		out = append(out, Tag{Tag: typ, TagType: "provider"})
	}
	if group != "" {
		out = append(out, Tag{Tag: group, TagType: "system"})
	}
	return out
}

func providerDigest(root *yaml.Node) string {
	spec, cfg, kind, typ, group := providerFields(root)
	connector := strings.TrimSpace(scalarOf(spec, schemelib.ProviderFieldConnector))
	model := strings.TrimSpace(scalarOf(cfg, "defaultModel"))
	if model == "" {
		model = strings.TrimSpace(scalarOf(cfg, "model"))
	}
	owner, account := strings.TrimSpace(scalarOf(cfg, "owner")), strings.TrimSpace(scalarOf(cfg, "account"))
	repos := providerStringList(cfg, "repositories")
	proxy := mapGet(cfg, "proxy")
	var parts []string
	switch {
	case kind == "network" || typ == "network" || proxy != nil:
		parts = append(parts, "网络代理 Provider（network proxy）提供 HTTP/HTTPS 代理、noProxy 排除规则，供网页抓取 web.fetch、浏览器访问、下载与会话沙箱出网")
	case len(repos) > 0:
		parts = append(parts, "代码仓库服务 Provider（code host / git）支持 git clone 与 git pull 只读拉取源码")
	case kind == "llm" || kind == "openai" || model != "":
		parts = append(parts, "模型 Provider（llm / LLM）用于对话、分析、工具调用与工作流")
	default:
		if kind != "" {
			parts = append(parts, "Provider 类型 "+kind)
		} else if typ != "" {
			parts = append(parts, "Provider 类型 "+typ)
		}
	}
	if model != "" {
		parts = append(parts, "默认模型 "+model)
	}
	if owner != "" {
		parts = append(parts, "owner "+owner)
	}
	if account != "" {
		parts = append(parts, "account "+account)
	}
	if len(repos) > 0 {
		parts = append(parts, "可访问仓库 "+strings.Join(repos, " "))
	}
	if group != "" {
		parts = append(parts, "归属系统 "+group)
	}
	if connector != "" {
		parts = append(parts, "连接器 "+connector)
	}
	if labels := mapGet(spec, schemelib.ProviderFieldLabels); labels != nil && labels.Kind == yaml.MappingNode {
		var pairs []string
		for i := 0; i+1 < len(labels.Content); i += 2 {
			k := strings.TrimSpace(labels.Content[i].Value)
			if labels.Content[i+1].Kind != yaml.ScalarNode {
				continue
			}
			if v := strings.TrimSpace(labels.Content[i+1].Value); k != "" && v != "" {
				pairs = append(pairs, k+"="+v)
			}
		}
		if len(pairs) > 0 {
			parts = append(parts, strings.Join(pairs, " "))
		}
	}
	return strings.Join(parts, "；")
}

func uniqueTags(tags []Tag) []Tag {
	seen := make(map[string]bool, len(tags))
	var result []Tag
	for _, tag := range tags {
		if tag.Tag != "" && !seen[tag.Key()] {
			seen[tag.Key()] = true
			result = append(result, tag)
		}
	}
	return result
}

// traceIn metadata.trace 段（metadata 区优先 root 兜底——md 扁平与 yaml 嵌套双形态）。
func traceIn(c1, c2 *yaml.Node) Trace {
	var t Trace
	node := mapGet(c1, "trace")
	if node == nil {
		node = mapGet(c2, "trace")
	}
	if node == nil {
		return t
	}
	raw, _ := yaml.Marshal(node)
	_ = yaml.Unmarshal(raw, &t) // 结构不符=零值（trace 段畸形不阻断索引——诚实零投影）
	return t
}

// chainRefsIn Scheme 对象 spec 的五上游指针（role→声明原文；缺席/空白=不入表——缺席≠断裂）。
// 仅 kind=Scheme 的对象携带（其他 kind 零开销）；形态判定归 scheme.DocChain（单一真相）。
func chainRefsIn(root *yaml.Node) map[string]string {
	if root == nil {
		return nil
	}
	// Scheme 对象无 frontmatter：root=整文 yaml 根；兼容 md 形态时经 metadata 区兜底取 spec。
	spec := mapGet(root, "spec")
	if spec == nil {
		return nil
	}
	if spec.Kind != yaml.MappingNode {
		return nil
	}
	roles := []struct{ role, field string }{
		{scheme.ChainRoleConcept, schemelib.SchemeFieldConceptRef},
		{scheme.ChainRoleDefine, schemelib.SchemeFieldDefineRef},
		{scheme.ChainRoleSchemeDc, schemelib.SchemeFieldDocRef},
		{scheme.ChainRoleValidate, schemelib.SchemeFieldValidateRef},
		{scheme.ChainRoleTemplate, schemelib.SchemeFieldTemplateRef},
	}
	var out map[string]string
	for _, r := range roles {
		if v := scalarOf(spec, r.field); v != "" {
			if out == nil {
				out = map[string]string{}
			}
			out[r.role] = v
		}
	}
	return out
}

// bundleKindsIn Scheme 对象 spec.kinds[].kind 名清单（DocChain(kind) 定位声明该 kind 的 bundle）。
func bundleKindsIn(root *yaml.Node) []string {
	spec := mapGet(root, "spec")
	seq := mapGet(spec, schemelib.SchemeFieldKinds)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return nil
	}
	var out []string
	for _, item := range seq.Content {
		if item.Kind != yaml.MappingNode {
			continue
		}
		if v := scalarOf(item, "kind"); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// firstHeading 正文首个 `# ` 一级标题（title 缺席形态）。
func firstHeading(body []byte) string {
	for _, line := range strings.Split(string(body), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(t, "# "))
		}
	}
	return ""
}

// tagNames tag 名清单（关键词拼入——tag 词进 S_kw 空间）。
func tagNames(tags []Tag) []string {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		out = append(out, t.Tag)
	}
	return out
}

// SplitFrontForTest / TraceInForTest —— 测试钩子（跨包对账用：tracebasis 入库形态
// ⇒ contextidx 解析面同一解析器回读，防双实现漂移；生产路径不经此形态）。
func SplitFrontForTest(raw []byte) (root, container *yaml.Node, body []byte, ok bool) {
	return splitFront(raw)
}

func TraceInForTest(c1, c2 *yaml.Node) Trace { return traceIn(c1, c2) }
