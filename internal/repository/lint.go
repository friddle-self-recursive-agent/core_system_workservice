// lint.go —— docsRoot 存量对象净入 lint（scheme.md 规则 6 checker 应用点②，v0.48）。
// 缺口根因：spec 准入 checker（scheme.ValidateDoc）应用点单一=apply 引擎准入第三步，只挡写入口；
// docsRoot 存量对象零校验放行——读面 globObjects 对不可解析文档静默跳过（存量坏对象在 List 读面
// 不可见），存量形态违规对象读面放行、一编辑即 400 且按原文无法复原（读面宽松/写面严格双严格度劈叉）。
//
// 本面=checker 的存量面应用点：docsRoot 全 yaml 文件系统通配（不经 List——静默丢弃面正是被补的
// 缺口），逐文件五闸与写路径同清单（applyWrite + apply 引擎准入 + 凭据闸门逐项镜像）：
//   ① 路径注册：storage 模板分支命中恰一 kind（零命中=野对象；多命中=歧义）；
//   ② 可解析：splitDoc+metaOf（读面静默丢弃面补检出——globObjects 的 continue 在此显形）；
//   ③ 身份一致：metadata.name/scope vs 模板 <name> 段捕获与路径派生 scope（写面 applyWrite 同闸）+
//      顶层 kind 字段（写面盲区：对象 kind 来自路由而非文档，漂移零检出——lint 补齐）+
//      nameSeg 命名规则（写面 concretePath 同闸）；
//   ④ spec 准入：scheme.ValidateDoc（apply 引擎准入第三步同闸门，cored-bridge.md §2.1）；
//   ⑤ 凭据来源形态：checkCredentialSource（Provider 写面同闸，provider.md 规则 2）。
//   ⑥ 工具回滚声明（H5）：WorkService.tools[] 的 undo:none / rollback.type=irreversible
//      必填 description、policy≠never 且 type≠irreversible 必填 description|docRef、
//      非幂等写 op 必填 rollback、枚举形态合法（workservice.md 规则 8/task-scheme.md 规则 8）；
//   ⑦ ConnectorOps 声明（M13）：workserviceRef 在册（对上 WorkService 名）+ ops⊆tools
//      （connector.md 规则 1/2——写面 HasOp 运行时防御之外的声明面闸）。
// ⑥/⑦ 的解析与判定原语在同包 h5_lint.go；walk 后统一对账（ops 引用可前指 WorkService）。
// scheme 镜像漂移闸（docsRoot core/scheme.yaml 消费方镜像 vs 载入权威字节比对）独立函数：
// LintSchemeMirror——双源系漂移零检出缺口收口。
//
// 纪律：lint 纯只读（零写面零 ops DB 零 HTTP）；判定只机械可验，判不准的不判。

package repository

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Finding 一条净入 lint 发现（path=docsRoot 相对路径，slash 分隔）。
// code 闭合枚举：unregistered-path | ambiguous-path | unparseable | identity | spec | credential |
// scheme-drift | rollback-missing | rollback-doc | rollback-value | connector-ref | connector-ops。
type Finding struct {
	Path   string `json:"path"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

func (f Finding) String() string {
	return fmt.Sprintf("%s %s: %s", f.Code, f.Path, f.Detail)
}

// branchMatcher 单个 storage 模板分支的净入匹配器：正则锚定 rel 路径并捕获 <name> 段。
// （与 storagePatterns 的通配展开同源口径——<s>/<i>/`…` 通配、固定单例分支原样、
// <name> 嵌段（doctypes/<name>.yaml / <name> 独段 global/agents/<name>/agent.yaml）皆捕获。）
type branchMatcher struct {
	kindName string
	re       *regexp.Regexp
	hasName  bool
}

func compileBranches(k scheme.Kind) ([]branchMatcher, error) {
	var out []branchMatcher
	for alt := range strings.SplitSeq(k.Storage, "|") {
		alt = strings.TrimSpace(alt)
		if !validPathTemplate(alt) {
			continue // 与 storagePatterns 同口径：不可寻址分支跳过不误报
		}
		var b strings.Builder
		b.WriteString("^")
		hasName := false
		ok := true
		segIdx := 0
		for seg := range strings.SplitSeq(alt, "/") {
			if segIdx > 0 {
				b.WriteString("/")
			}
			segIdx++
			if seg == "" {
				continue
			}
			if strings.Contains(seg, "<name>") {
				prefix, suffix, found := strings.Cut(seg, "<name>")
				if !found || strings.Contains(prefix, "<") || strings.Contains(suffix, "<") {
					ok = false
					break
				}
				b.WriteString(regexp.QuoteMeta(prefix))
				b.WriteString(`([^/]+)`)
				b.WriteString(regexp.QuoteMeta(suffix))
				hasName = true
				continue
			}
			if strings.Contains(seg, "<") || strings.Contains(seg, "…") {
				// <s>/<i>/`…`：跨 scope 通配段（scope 段不捕获——身份闸走路径派生 scope）。
				if strings.Contains(seg, "…") {
					// `…`=scope 目录余部：空 inst 时收敛为空（`…/` 整段收敛），多段通配。
					if seg == "…/" || seg == "…" {
						b.WriteString(`(?:[^/]+(?:/[^/]+)*)?`)
					} else {
						ok = false
						break
					}
					continue
				}
				switch {
				case strings.Contains(seg, "<s>") || strings.Contains(seg, "<i>"):
					if seg != "<s>" && seg != "<i>" && seg != "<s>/<i>" {
						ok = false // 混嵌占位符段不可机读——与 validPathTemplate 同口径跳过
						break
					}
					n := strings.Count(seg, "/") + 1
					for i := 0; i < n; i++ {
						if i > 0 {
							b.WriteString("/")
						}
						b.WriteString(`[^/]+`)
					}
				default:
					ok = false // 未识别占位符
				}
				if !ok {
					break
				}
				continue
			}
			b.WriteString(regexp.QuoteMeta(seg))
		}
		if !ok {
			continue
		}
		b.WriteString("$")
		re, err := regexp.Compile(b.String())
		if err != nil {
			return nil, fmt.Errorf("repository: lint 模板分支 %q 编译失败: %w", alt, err)
		}
		out = append(out, branchMatcher{kindName: k.Name, re: re, hasName: hasName})
	}
	return out, nil
}

// derivedScope 路径派生 scope（scopeDir 的镜像：目录前缀→scope 两段串）。
//
//	global/ → global；core/ → builtin；systems/<s>/instances/<i>/… → <s>/<i>；
//	systems/<s>/… → <s>；根级（doctypes/ 等 scope 外桶）→ ""（无 scope 段）。
func derivedScope(rel string) string {
	segs := strings.Split(rel, "/")
	switch {
	case segs[0] == "global":
		return "global"
	case segs[0] == "core":
		return "builtin"
	case segs[0] == "systems" && len(segs) >= 4 && segs[2] == "instances":
		return segs[1] + "/" + segs[3]
	case segs[0] == "systems" && len(segs) >= 2:
		return segs[1]
	}
	return ""
}

// LintDocs 净入 lint 引擎：返回全部发现（按 path+code 排序，机械对账锚点）与对象文件计数
// （扩展名 .yaml/.yml 的文件数——含违规者，cmd 汇总「files=」行用）。
// err 仅承载 docsRoot 本身不可用（目录缺失等），不承载单文件问题——单文件问题一律 Finding。
func LintDocs(root string, sch *scheme.Scheme) (findings []Finding, files int, err error) {
	f, _, files, err := LintDocsReport(root, sch)
	return f, files, err
}

// LintDocsReport LintDocs 全量形：额外返回 OpsInterface 三方对账清单（#212——接口/实现/
// 消费每维度可见数据，零缺口也可见）。审计与发现同一次 walk 同源（零双扫描漂移）。
func LintDocsReport(root string, sch *scheme.Scheme) (findings []Finding, audit *OpsIfaceAudit, files int, err error) {
	if sch == nil {
		return nil, nil, 0, fmt.Errorf("repository: lint 需要 scheme")
	}
	var matchers []branchMatcher
	for _, k := range sch.ListKinds() {
		bs, berr := compileBranches(k)
		if berr != nil {
			return nil, nil, 0, berr
		}
		matchers = append(matchers, bs...)
	}

	// ⑦ 对账种子：walk 期间收集 WorkService.tools op 集与 ConnectorOps 声明，walk 后统一判
	// （ops 引用可前指——单遍 fs.WalkDir 不保证 WorkService 先于 ConnectorOps 出现）。
	wsNames := map[string]bool{}
	wsOps := map[string]map[string]bool{}
	var opsDecls []ConnectorOpsDecl
	// ⑧ OpsInterface 对账种子（#212）：Interface 契约 / ServiceDesc 标注 / OpsProtocol 文档。
	var ifaceDecls []InterfaceDecl
	var svcDecls []ServiceIfaceDecl
	var protoDocs []OpsProtocolRef

	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, ferr error) error {
		if ferr != nil {
			return ferr
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(d.Name())
		if ext != ".yaml" && ext != ".yml" {
			if ext == ".md" { // OpsProtocol 文档收集（R4 协议在册的对账源；md 非对象文件不计数不判）
				mrel := filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(path, root), "/"))
				if raw, rerr := os.ReadFile(path); rerr == nil {
					if pr, ok := mdProtocolOf(raw, mrel); ok {
						protoDocs = append(protoDocs, pr)
					}
				}
			}
			return nil // 非对象文件（README/.gitignore 等）不在准入域
		}
		files++
		rel := filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(path, root), "/"))

		// ① 路径注册：命中恰一 kind（同 kind 多分支命中=仍单 kind）。
		type hit struct {
			kindName string
			name     string
			hasName  bool
		}
		var hits []hit
		seenKind := map[string]bool{}
		for _, m := range matchers {
			sub := m.re.FindStringSubmatch(rel)
			if sub == nil {
				continue
			}
			name := ""
			if m.hasName {
				name = sub[1]
			}
			hits = append(hits, hit{m.kindName, name, m.hasName})
			seenKind[m.kindName] = true
		}
		if len(hits) == 0 {
			findings = append(findings, Finding{Path: rel, Code: "unregistered-path",
				Detail: "路径不落任何已注册 storage 模板（野对象——写面 ErrNotRegistered/ErrScope 同域）"})
			// #212 诚实对账补齐：野路径 yaml 的 ServiceDesc 标注仍入三方对账
			// （builtin 双段路径存量=unregistered-path 已如实报，接口标注漂移不可静默盲区）。
			if raw, rerr := os.ReadFile(path); rerr == nil {
				if doc, _, body, _, derr := splitDoc(raw); derr == nil && scalarOf(doc, "docType") == schemelib.KindServiceDesc {
					svcDecls = append(svcDecls, serviceIfaceOf(doc, body, rel))
				}
			}
			return nil
		}
		if len(seenKind) > 1 {
			kinds := make([]string, 0, len(seenKind))
			for kn := range seenKind {
				kinds = append(kinds, kn)
			}
			sort.Strings(kinds)
			findings = append(findings, Finding{Path: rel, Code: "ambiguous-path",
				Detail: "命中多个 kind：" + strings.Join(kinds, ", ")})
			return nil
		}
		h := hits[0]
		k, lerr := sch.Lookup(h.kindName)
		if lerr != nil {
			findings = append(findings, Finding{Path: rel, Code: "unregistered-path",
				Detail: fmt.Sprintf("kind %q 未注册: %v", h.kindName, lerr)})
			return nil
		}

		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			findings = append(findings, Finding{Path: rel, Code: "unparseable",
				Detail: fmt.Sprintf("读取失败: %v", rerr)})
			return nil
		}

		// ② 可解析（读面静默丢弃面补检出）。
		doc, container, body, _, perr := splitDoc(raw)
		if perr != nil {
			findings = append(findings, Finding{Path: rel, Code: "unparseable",
				Detail: perr.Error() + "（globObjects 读面静默跳过=List 不可见）"})
			return nil
		}
		m, merr := metaOf(container)
		if merr != nil {
			findings = append(findings, Finding{Path: rel, Code: "unparseable", Detail: merr.Error()})
			return nil
		}

		// ③ 身份一致（写面 applyWrite 同闸 + 写面盲区补齐）。
		if h.hasName {
			if !nameSeg.MatchString(h.name) {
				findings = append(findings, Finding{Path: rel, Code: "identity",
					Detail: fmt.Sprintf("对象名 %q 不合命名规则（小写中划线——concretePath 同闸）", h.name)})
			}
			if m.Name != "" && m.Name != h.name {
				findings = append(findings, Finding{Path: rel, Code: "identity",
					Detail: fmt.Sprintf("metadata.name=%q 与对象名 %q 不符（applyWrite ErrIdentity 同闸）", m.Name, h.name)})
			}
			if m.Name == "" {
				findings = append(findings, Finding{Path: rel, Code: "identity",
					Detail: "metadata.name 缺失（读面回落=盲名对象，身份声明漂移）"})
			}
		}
		derived := derivedScope(rel)
		if m.Scope != "" && m.Scope != derived {
			findings = append(findings, Finding{Path: rel, Code: "identity",
				Detail: fmt.Sprintf("metadata.scope=%q 与物化路径派生 scope %q 不符（L44 迁移缺口同型：身份声明与物化位置漂移）", m.Scope, derived)})
		}
		if kd := mapValue(doc, "kind"); kd != nil && kd.Kind == yaml.ScalarNode && kd.Value != h.kindName {
			findings = append(findings, Finding{Path: rel, Code: "identity",
				Detail: fmt.Sprintf("文档 kind=%q 与路径所属 kind %q 不符（写面盲区：对象 kind 来自路由）", kd.Value, h.kindName)})
		}

		// ④ spec 准入（apply 引擎准入第三步同闸门）。
		if verr := scheme.ValidateDoc(k, raw); verr != nil {
			findings = append(findings, Finding{Path: rel, Code: schemelib.EnvelopeFieldSpec, Detail: verr.Error()})
		}

		// ⑤ 凭据来源形态（Provider 写面同闸）。
		if cerr := checkCredentialSource(h.kindName, doc); cerr != nil {
			findings = append(findings, Finding{Path: rel, Code: "credential", Detail: cerr.Error()})
		}

		// ⑥ 工具回滚声明闸（H5，仅 WorkService 面）。
		if h.kindName == schemelib.KindWorkService {
			decls := toolRollbacksOf(doc)
			name := m.Name
			if name == "" {
				name = h.name
			}
			if name != "" {
				wsNames[name] = true
				if wsOps[name] == nil {
					wsOps[name] = map[string]bool{}
				}
				for op := range decls {
					wsOps[name][op] = true
				}
			}
			// map 遍历序不定——先收集 op 名排序再判，Finding 序稳定（机械对账锚点）。
			ops := make([]string, 0, len(decls))
			for op := range decls {
				ops = append(ops, op)
			}
			sort.Strings(ops)
			for _, op := range ops {
				for _, gap := range LintToolRollback(decls[op]) {
					findings = append(findings, Finding{Path: rel, Code: rollbackFindingCode(gap), Detail: gap})
				}
			}
		}

		// ⑧ Interface 契约 / ServiceDesc 接口标注收集（#212：只收集，walk 后统一对账）。
		if h.kindName == schemelib.KindInterface {
			ic := interfaceOf(doc, rel)
			ic.Name = m.Name
			if ic.Name == "" {
				ic.Name = h.name
			}
			ifaceDecls = append(ifaceDecls, ic)
		}
		if h.kindName == schemelib.KindServiceDesc {
			sd := serviceIfaceOf(doc, body, rel)
			if sd.Name == "" {
				sd.Name = m.Name
			}
			svcDecls = append(svcDecls, sd)
		}

		// ⑦ ConnectorOps 声明闸（M13）：只收集，walk 后对账。
		if h.kindName == schemelib.KindConnectorOps {
			d := connectorOpsOf(doc, rel)
			d.Name = m.Name
			if d.Name == "" {
				d.Name = h.name
			}
			d.Scope = m.Scope
			if d.Scope == "" {
				d.Scope = derived
			}
			opsDecls = append(opsDecls, d)
		}
		return nil
	})
	if walkErr != nil {
		return nil, nil, files, fmt.Errorf("repository: lint 遍历 %q: %w", root, walkErr)
	}
	// ⑦ workserviceRef 在册 + ops⊆tools（walk 后对账——引用可前指）。
	for _, d := range opsDecls {
		for _, gap := range LintConnectorOps(d, wsNames, wsOps) {
			code := "connector-ops"
			if strings.Contains(gap, "workservice") {
				code = "connector-ref"
			}
			findings = append(findings, Finding{Path: d.Path, Code: code, Detail: gap})
		}
	}
	// ⑧ OpsInterface 三方对账（walk 后——引用可前指；#212 R1/R2/R4 + 审计清单）。
	gaps, aud := LintOpsInterfaces(ifaceDecls, protoDocs, opsDecls, svcDecls)
	audit = aud
	for _, g := range gaps {
		findings = append(findings, Finding{Path: g.Path, Code: g.Code, Detail: g.Detail})
	}
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].Path != findings[j].Path {
			return findings[i].Path < findings[j].Path
		}
		return findings[i].Code < findings[j].Code
	})
	return findings, audit, files, nil
}

// LintSchemeMirror scheme 镜像漂移闸：docsRoot 内 core/scheme.yaml（消费方镜像，Scheme 单例
// 物化位）与载入权威（--scheme 路径）字节比对。镜像缺席=不判（docsRoot 不必内嵌镜像）；
// 双方在册且不一致=漂移发现。返回 (镜像在册, 发现)。
func LintSchemeMirror(root string, authority []byte) (bool, *Finding, error) {
	raw, err := os.ReadFile(filepath.Join(root, "core", "scheme.yaml"))
	if err != nil {
		return false, nil, nil // 镜像缺席=不判
	}
	if string(raw) == string(authority) {
		return true, nil, nil
	}
	return true, &Finding{Path: "core/scheme.yaml", Code: "scheme-drift",
		Detail: "docsRoot 内 scheme 镜像与载入权威字节不一致（双源系漂移——消费方镜像须与 --scheme 载入源同步）"}, nil
}

// LintDocChain bundle 上游链警告闸（R-TYPE-4 / scheme v2.1 P1「链路先行」）：walk docsRoot
// 全 yaml，凡 kind=Scheme 对象解析 spec 五上游指针（conceptRef/defineRef/docRef/validateRef/
// templateRef，形态 core://|self://），逐指针判在场性——声明了但查无=链断裂 Finding（Code=chain）。
// **P1 严重度=warning**：返回值与阻断性 findings 分列，调用方（cored-lint）只出 WARNING 不进
// 退出码——存量五指针迁移期警告不红灯（concepts/scheme.md §5 规则 9）。指针缺席≠断裂不报；
// 形态不识别/core 仓根缺席=判不了不报（诚实降级）。判定原语=scheme.DocChain（单一真相）。
func LintDocChain(root, coreRepoRoot string) ([]Finding, error) {
	var warnings []Finding
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, ferr error) error {
		if ferr != nil {
			return ferr
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(d.Name()); ext != ".yaml" && ext != ".yml" {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil // 读取失败由主 lint 闸报（unparseable），此处不重复
		}
		doc, _, _, _, perr := splitDoc(raw)
		if perr != nil {
			return nil // 不可解析同上——主闸管辖，本闸只对可解析 Scheme 对象负责
		}
		kd := mapValue(doc, "kind")
		if kd == nil || kd.Kind != yaml.ScalarNode || kd.Value != schemelib.KindScheme {
			return nil
		}
		specNode := mapValue(doc, "spec")
		if specNode == nil || specNode.Kind != yaml.MappingNode {
			return nil
		}
		var spec map[string]any
		if err := yaml.Unmarshal([]byte(mustYAML(specNode)), &spec); err != nil {
			return nil // spec 畸形=主闸 spec 准入管辖
		}
		refs := scheme.ChainPointersOf(spec)
		if len(refs) == 0 {
			return nil // 五指针全缺席=链未声明（≠断裂，零警告）
		}
		rel := filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(path, root), "/"))
		rep := scheme.DocChain("", rel, refs, scheme.ChainRoots{CoreRepoRoot: coreRepoRoot, DocsRoot: root}, nil)
		for _, l := range rep.Broken {
			warnings = append(warnings, Finding{Path: rel, Code: "chain",
				Detail: fmt.Sprintf("链断裂：%s 查无对象：%s（声明于 spec.%s）", l.Role, l.Pointer, l.Field)})
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("repository: docChain 遍历 %q: %w", root, walkErr)
	}
	sort.Slice(warnings, func(i, j int) bool {
		if warnings[i].Path != warnings[j].Path {
			return warnings[i].Path < warnings[j].Path
		}
		return warnings[i].Detail < warnings[j].Detail
	})
	return warnings, nil
}

// mustYAML yaml.Node → 原文（Marshal 保真；失败=空串→Unmarshal 空 spec=零指针诚实降级）。
func mustYAML(n *yaml.Node) string {
	b, err := yaml.Marshal(n)
	if err != nil {
		return ""
	}
	return string(b)
}
