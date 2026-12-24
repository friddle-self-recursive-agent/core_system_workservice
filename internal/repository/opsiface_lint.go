// opsiface_lint.go —— OpsInterface 类型完整性校验（issue #212；concepts/ops-interface.md
// 判据 1-4 的机读落地）。与 h5_lint.go 同纪律：解析+判定原语（纯只读零 IO 判定），
// 具体挂接在 lint.go LintDocsReport 的 walk 收集与 walk 后统一对账。
//
// 四规则：
//
//	R1 实现完备：ConnectorOps.implements 每个引用须指向在册 Interface（缺席=拒绝），
//	   且 connector.ops ⊇ interface.ops（可多不可少——逐缺 op 报）；
//	R2 依赖满足：ServiceDesc.requires 的 level=must 项必须有满足者
//	   （满足=某 ServiceDesc.provides[interface] 且 impl∈{builtin,ops}，或某 ConnectorOps
//	   implements 覆盖）；optional=缺席降级（对账可见不阻断）；disable=跳过（不校验）；
//	R3 调用合法：workflow 节点引用 service 时该 service 的 must requires 须满足
//	   ——判定复用 RequiresGaps，挂接在 workflow 声明准入（装配层注入，见 cmd/cored）；
//	R4 协议在册：implements 的 interface 须有 protocolDoc 指向在册 OpsProtocol 文档
//	   （无协议=不可实现，实现无契约即不可校验）。
//
// 附带 Interface 自身形状闸（判据 1）：invocation∈{cli,web,api}（缺席=缺省 api 合法）、
// protocolDoc 非空、provides.impl 形态∈{builtin,ops}。
package repository

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// InterfaceDecl 一条 Interface 契约声明的机读投影（LintDocsReport walk 收集）。
type InterfaceDecl struct {
	Path        string   // docsRoot 相对路径
	Name        string   // metadata.name（对账键）
	Invocation  string   // spec.invocation（cli|web|api；空=缺省 api）
	ProtocolDoc string   // spec.protocolDoc ref（OpsProtocol 文档）
	Ops         []string // spec.ops[].op 名集
}

// OpsProtocolRef 一份 OpsProtocol 文档投影（md frontmatter docType=OpsProtocol）。
type OpsProtocolRef struct {
	Path      string // docsRoot 相对路径
	Name      string // 文件名词干（对象名形态）或 frontmatter metadata.name
	Interface string // metadata.interface ref（归属接口）
}

// IfaceProvide 一条 provides 声明（impl 形态 builtin|ops）。
type IfaceProvide struct {
	Interface string
	Impl      string
}

// IfaceRequire 一条 requires 声明（三态 level：must|optional|disable；空=must 缺省）。
type IfaceRequire struct {
	Interface string
	Level     string
}

// ServiceIfaceDecl 一条 ServiceDesc 的接口标注投影（provides/requires）。
type ServiceIfaceDecl struct {
	Path     string
	Name     string
	Provides []IfaceProvide
	Requires []IfaceRequire
}

// IfaceGap 一条 OpsInterface 对账缺口（→ Finding；Path/Code/Detail 同词汇）。
type IfaceGap struct {
	Path   string
	Code   string
	Detail string
}

// OpsIfaceAudit 接口/实现/消费三方对账清单（每维度可见数据——#211 同向；零缺口也可见）。
type OpsIfaceAudit struct {
	Interfaces   int      // 在册 Interface 数
	Protocols    int      // 在册 OpsProtocol 文档数
	Implementers int      // 声明 implements 的 ConnectorOps 数
	Consumers    int      // 声明 requires 的 ServiceDesc 数
	MustDeps     int      // must 依赖总数
	MustUnsat    int      // must 未满足数（=R2 缺口数）
	OptionalDeps int      // optional 依赖数（缺席=诚实降级可见）
	DisabledDeps int      // disable 依赖数（跳过）
	SatisfiedBy  []string // 满足链行："iface ← provider(...)"（可读对账行）
}

// opsIfaceLexeme 词汇表（invocation 形态 / impl 形态 / requires level 形态）。
var (
	invocationLexemes = map[string]bool{"cli": true, "web": true, "api": true}
	implLexemes       = map[string]bool{"builtin": true, "ops": true}
	requireLevels     = map[string]bool{"must": true, "optional": true, "disable": true, "": true}
)

// interfaceOf 从 Interface 文档节点解析契约投影（spec 缺席=零值投影——上层判空）。
func interfaceOf(doc *yaml.Node, path string) InterfaceDecl {
	d := InterfaceDecl{Path: path}
	spec := mapValue(doc, "spec")
	if spec == nil {
		return d
	}
	d.Invocation = scalarOf(spec, schemelib.InterfaceFieldInvocation)
	d.ProtocolDoc = scalarOf(spec, schemelib.InterfaceFieldProtocolDoc)
	if ops := mapValue(spec, schemelib.InterfaceFieldOps); ops != nil && ops.Kind == yaml.SequenceNode {
		for _, item := range ops.Content {
			if item == nil {
				continue
			}
			name := scalarOf(item, "op")
			if name == "" && item.Kind == yaml.ScalarNode {
				name = strings.TrimSpace(item.Value)
			}
			if name != "" {
				d.Ops = append(d.Ops, name)
			}
		}
	}
	return d
}

// implementsOf 从 ConnectorOps 文档节点解析 implements 引用集（[]ref：标量或 {interface: x}）。
func implementsOf(spec *yaml.Node) []string {
	if spec == nil {
		return nil
	}
	impl := mapValue(spec, schemelib.ConnectorOpsFieldImplements)
	if impl == nil {
		return nil
	}
	var out []string
	switch impl.Kind {
	case yaml.SequenceNode:
		for _, item := range impl.Content {
			if item == nil {
				continue
			}
			v := scalarOf(item, "interface")
			if v == "" && item.Kind == yaml.ScalarNode {
				v = strings.TrimSpace(item.Value)
			}
			if v != "" {
				out = append(out, v)
			}
		}
	case yaml.ScalarNode:
		if v := strings.TrimSpace(impl.Value); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// bodySpecNode md 文档体（markdown）内的 spec 块解析：定位顶格 "spec:" 行，收集至首个
// 其后顶格非空行（YAML 块边界），yaml 解析返回映射节点；无块/不可解析=nil（调用方跳过）。
func bodySpecNode(body []byte) *yaml.Node {
	lines := strings.Split(string(body), "\n")
	start := -1
	for i, ln := range lines {
		if strings.HasPrefix(ln, "spec:") {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	var block []string
	for _, ln := range lines[start:] {
		if ln == "" {
			block = append(block, ln)
			continue
		}
		if strings.HasPrefix(ln, " ") || strings.HasPrefix(ln, "\t") || strings.HasPrefix(ln, "spec:") {
			block = append(block, ln)
			continue
		}
		break // 顶格非空非 spec 行=块结束（markdown 正文恢复）
	}
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(block, "\n")), &node); err != nil {
		return nil
	}
	if len(node.Content) == 0 || node.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	return mapValue(node.Content[0], "spec") // 块根含 spec 键——返回其值节点
}

// specOf ServiceDesc spec 区解析单点：frontmatter spec 优先，缺席回落 md 文档体 spec 块。
func specOf(doc *yaml.Node, body []byte) *yaml.Node {
	if spec := mapValue(doc, "spec"); spec != nil && spec.Kind == yaml.MappingNode {
		return spec
	}
	return bodySpecNode(body)
}

// serviceIfaceOf 从 ServiceDesc 文档（frontmatter + md 体）解析 provides/requires 标注。
func serviceIfaceOf(doc *yaml.Node, body []byte, path string) ServiceIfaceDecl {
	d := ServiceIfaceDecl{Path: path}
	if n := mapValue(doc, "name"); n != nil && n.Kind == yaml.ScalarNode {
		d.Name = strings.TrimSpace(n.Value)
	}
	spec := specOf(doc, body)
	if spec == nil {
		return d
	}
	if pv := mapValue(spec, schemelib.ServiceDescFieldProvides); pv != nil && pv.Kind == yaml.SequenceNode {
		for _, item := range pv.Content {
			if item == nil || item.Kind != yaml.MappingNode {
				continue
			}
			iface := scalarOf(item, "interface")
			if iface == "" {
				continue // ops 型 provides（{ops: gitfs,…}）非接口形态——不在本闸域
			}
			d.Provides = append(d.Provides, IfaceProvide{Interface: iface, Impl: scalarOf(item, "impl")})
		}
	}
	if rq := mapValue(spec, schemelib.ServiceDescFieldRequires); rq != nil && rq.Kind == yaml.SequenceNode {
		for _, item := range rq.Content {
			if item == nil || item.Kind != yaml.MappingNode {
				continue
			}
			iface := scalarOf(item, "interface")
			if iface == "" {
				continue
			}
			d.Requires = append(d.Requires, IfaceRequire{Interface: iface, Level: scalarOf(item, "level")})
		}
	}
	return d
}

// mdProtocolOf md 原文 frontmatter 是否 OpsProtocol 文档（docType 形态判定；缺席=否）。
func mdProtocolOf(raw []byte, path string) (OpsProtocolRef, bool) {
	// 解析复用 splitDoc 单点（md frontmatter 围栏内取映射——体部 markdown 表格不是 YAML，
	// 全文 Unmarshal 会误入第二文档段报错）。
	doc, _, _, isMD, err := splitDoc(raw)
	if err != nil {
		return OpsProtocolRef{}, false
	}
	_ = isMD
	if dt := scalarOf(doc, "docType"); dt != "OpsProtocol" {
		return OpsProtocolRef{}, false
	}
	ref := OpsProtocolRef{Path: path}
	if n := mapValue(doc, "name"); n != nil && n.Kind == yaml.ScalarNode && strings.TrimSpace(n.Value) != "" {
		ref.Name = strings.TrimSpace(n.Value)
	} else {
		base := path
		if i := strings.LastIndexByte(base, '/'); i >= 0 {
			base = base[i+1:]
		}
		ref.Name = strings.TrimSuffix(base, ".md")
	}
	if md := mapValue(doc, "metadata"); md != nil && md.Kind == yaml.MappingNode {
		ref.Interface = scalarOf(md, "interface")
	}
	return ref, true
}

// opIfaceNormalize 接口引用词归一（复用 normalizeWorkserviceRef 前缀剥离形态：
// "Interface/builtin/connector/gh-issue"→"gh-issue"）。
func opIfaceNormalize(ref string) string { return normalizeWorkserviceRef(ref) }

// RequiresGaps R2/R4 判定核心（Lint 与声明准入同一单点——零第二实现漂移）。
// sd=被查 ServiceDesc；ifaces=在册接口表；providers=接口→提供者描述行（provides 面）；
// impls=接口→实现者描述行（implements 面）。返回 must 未满足缺口（optional/disable 零缺口）。
func RequiresGaps(sd ServiceIfaceDecl, ifaces map[string]InterfaceDecl, providers, impls map[string]string) []IfaceGap {
	var gaps []IfaceGap
	for _, r := range sd.Requires {
		switch r.Level {
		case "disable":
			continue // 未勾选=不开启——Lint 跳过（审计计数可见）
		case "optional":
			continue // 缺席=诚实降级可观测，不阻断（对账清单计数可见）
		default: // must（含空=缺省）
			// 引用词归一与 provides/implements 建键同源（Interface/x 与裸名等价）。
			key := opIfaceNormalize(r.Interface)
			if providers[key] != "" || impls[key] != "" {
				continue
			}
			gaps = append(gaps, IfaceGap{Path: sd.Path, Code: "requires-unsatisfied",
				Detail: fmt.Sprintf("requires level=must interface %q 无满足者（provides∨implements 均不可达——必须有接口的才能让 system 使用；R2 准入拒绝）", r.Interface)})
		}
	}
	return gaps
}

// ConnectorOpsShapeGaps R1 实现完备 + R4 协议声明基础闸（Lint 与 ConnectorOps 声明准入
// 同一单点——零第二实现漂移）：implements 引用须对上在册 Interface、ops 覆盖
// interface.ops（可多不可少）、接口须声明 protocolDoc（协议在册校验由 Lint 另行挂接）。
func ConnectorOpsShapeGaps(od ConnectorOpsDecl, ifaces map[string]InterfaceDecl) []IfaceGap {
	if len(od.Implements) == 0 {
		return nil
	}
	opsSet := map[string]bool{}
	for _, op := range od.Ops {
		opsSet[op] = true
	}
	var gaps []IfaceGap
	for _, ref := range od.Implements {
		name := opIfaceNormalize(ref)
		ic, ok := ifaces[name]
		if !ok {
			gaps = append(gaps, IfaceGap{Path: od.Path, Code: "iface-missing",
				Detail: fmt.Sprintf("implements %q 未对上在册 Interface（R1 准入拒绝——声明即实现的终态制，不在册=无实现者维护）", ref)})
			continue
		}
		for _, op := range ic.Ops {
			if !opsSet[op] {
				gaps = append(gaps, IfaceGap{Path: od.Path, Code: "iface-ops",
					Detail: fmt.Sprintf("op %q 缺席（R1：connector.ops ⊇ interface %q.ops 可多不可少）", op, ic.Name)})
			}
		}
		if ic.ProtocolDoc == "" {
			gaps = append(gaps, IfaceGap{Path: od.Path, Code: "protocol-missing",
				Detail: fmt.Sprintf("implements %q 的 protocolDoc 缺席（R4——无协议声明的接口不可实现）", ic.Name)})
		}
	}
	return gaps
}

// LintOpsInterfaces 接口/实现/消费三方对账（R1/R2/R4 + 形状闸；纯函数零 IO）。
func LintOpsInterfaces(ifaces []InterfaceDecl, protocols []OpsProtocolRef, ops []ConnectorOpsDecl, svcs []ServiceIfaceDecl) ([]IfaceGap, *OpsIfaceAudit) {
	audit := &OpsIfaceAudit{Interfaces: len(ifaces), Protocols: len(protocols)}
	ifaceSet := map[string]InterfaceDecl{}
	for _, ic := range ifaces {
		ifaceSet[opIfaceNormalize(ic.Name)] = ic
	}
	protoSet := map[string]bool{}
	protoOfIface := map[string]string{}
	for _, p := range protocols {
		protoSet[p.Name] = true
		if tgt := opIfaceNormalize(p.Interface); tgt != "" {
			protoOfIface[tgt] = p.Name
		}
	}
	providers := map[string]string{} // iface → 提供者行
	impls := map[string]string{}     // iface → 实现者行

	var gaps []IfaceGap
	// Interface 形状闸（判据 1：invocation 形态 + protocolDoc 声明）。
	for _, ic := range ifaces {
		if ic.Invocation != "" && !invocationLexemes[ic.Invocation] {
			gaps = append(gaps, IfaceGap{Path: ic.Path, Code: "iface-invocation",
				Detail: fmt.Sprintf("invocation=%q 不在 cli|web|api（多通道形态非法）", ic.Invocation)})
		}
		if ic.ProtocolDoc == "" {
			gaps = append(gaps, IfaceGap{Path: ic.Path, Code: "protocol-missing",
				Detail: "spec.protocolDoc 缺席（接口无字面契约文档=不可实现不可校验——判据 1）"})
		}
	}
	// provides 面（R2 满足者集 + impl 形态闸）。
	for _, sd := range svcs {
		for _, p := range sd.Provides {
			if !implLexemes[p.Impl] {
				gaps = append(gaps, IfaceGap{Path: sd.Path, Code: "provides-lexeme",
					Detail: fmt.Sprintf("provides interface=%q impl=%q 不在 builtin|ops（实现形态非法）", p.Interface, p.Impl)})
				continue // 形态非法=（R2「provides ∧ impl 合法」；写路径准入同口径）
			}
			providers[opIfaceNormalize(p.Interface)] = fmt.Sprintf("ServiceDesc/%s provides impl=%s", sd.Name, p.Impl)
		}
	}
	// implements 面（R1 实现完备 + R4 协议在册；满足者集同轮建立）。
	for _, od := range ops {
		if len(od.Implements) == 0 {
			continue
		}
		audit.Implementers++
		// R1 形状/R4 声明闸=ConnectorOpsShapeGaps 单点（与写路径准入同源）。
		// protocolDoc 缺席已由上方 Interface 形状闸按接口路径报一次——implements 面
		// 跳过该码不双报（写路径准入无接口形状闸，故 ShapeGaps 保留该判定）。
		for _, g := range ConnectorOpsShapeGaps(od, ifaceSet) {
			if g.Code == "protocol-missing" {
				continue
			}
			gaps = append(gaps, g)
		}
		for _, ref := range od.Implements {
			name := opIfaceNormalize(ref)
			ic, ok := ifaceSet[name]
			if !ok {
				continue // iface-missing 已由 ShapeGaps 报（不双报）
			}
			impls[name] = fmt.Sprintf("ConnectorOps/%s implements", od.Name)
			// R4：接口的 protocolDoc 须指向在册 OpsProtocol（注册/回指校验=lint 文件面）。
			if ic.ProtocolDoc != "" {
				pn := opIfaceNormalize(ic.ProtocolDoc)
				if !protoSet[pn] {
					gaps = append(gaps, IfaceGap{Path: od.Path, Code: "protocol-missing",
						Detail: fmt.Sprintf("implements %q 的 protocolDoc %q 不在册（R4——无协议的接口不可实现）", ic.Name, ic.ProtocolDoc)})
				} else if protoOfIface[name] == "" {
					gaps = append(gaps, IfaceGap{Path: od.Path, Code: "protocol-binding",
						Detail: fmt.Sprintf("OpsProtocol %q 未回指 interface %q（metadata.interface 双向对账缺口）", ic.ProtocolDoc, ic.Name)})
				}
			}
		}
	}
	// 消费面（R2：must 须有满足者；optional/disable 计数可见）。
	for _, sd := range svcs {
		hasReq := false
		for _, r := range sd.Requires {
			if !requireLevels[r.Level] {
				gaps = append(gaps, IfaceGap{Path: sd.Path, Code: "requires-level",
					Detail: fmt.Sprintf("requires interface=%q level=%q 不在 must|optional|disable（三态形态非法）", r.Interface, r.Level)})
				continue
			}
			hasReq = true
			switch r.Level {
			case "must":
				audit.MustDeps++
			case "optional":
				audit.OptionalDeps++
			case "disable":
				audit.DisabledDeps++
			}
		}
		if hasReq {
			audit.Consumers++
		}
		rg := RequiresGaps(sd, ifaceSet, providers, impls)
		audit.MustUnsat += len(rg)
		gaps = append(gaps, rg...)
	}
	// 满足链对账行（接口维度的可见数据——三方清单）。
	for name := range ifaceSet {
		src := ""
		if providers[name] != "" {
			src = providers[name]
		}
		if impls[name] != "" {
			if src != "" {
				src += " + "
			}
			src += impls[name]
		}
		if src == "" {
			src = "（无提供者/实现者——声明即实现终态制下的诚实缺席）"
		}
		audit.SatisfiedBy = append(audit.SatisfiedBy, name+" ← "+src)
	}
	return gaps, audit
}

// ───────────────── 导出解析出口（声明准入/调度面复用同一解析单点——零第二实现漂移） ─────────────────

// ParseServiceIfaceDecl ServiceDesc 原文 → 接口标注投影（md frontmatter+体 spec 块同源解析）。
// 不可解析=显式错误（准入面拒绝；lint 面由五闸 unparseable 承担不双报）。
func ParseServiceIfaceDecl(raw []byte) (ServiceIfaceDecl, error) {
	doc, _, body, _, err := splitDoc(raw)
	if err != nil {
		return ServiceIfaceDecl{}, err
	}
	return serviceIfaceOf(doc, body, ""), nil
}

// ParseOpsImplements ConnectorOps 原文 → implements 引用集（R2 满足者枚举用同一解析）。
func ParseOpsImplements(raw []byte) ([]string, error) {
	doc, _, _, _, err := splitDoc(raw)
	if err != nil {
		return nil, err
	}
	return implementsOf(mapValue(doc, "spec")), nil
}

// ParseInterfaceDecl Interface 原文 → 契约投影（调度面/对账复用）。
func ParseInterfaceDecl(raw []byte) (InterfaceDecl, error) {
	doc, _, _, _, err := splitDoc(raw)
	if err != nil {
		return InterfaceDecl{}, err
	}
	return interfaceOf(doc, ""), nil
}

// ParseConnectorOpsDecl ConnectorOps 原文 → 声明投影（implements/ops 集合；写路径 R1
// 准入复用同一解析单点）。
func ParseConnectorOpsDecl(raw []byte) (ConnectorOpsDecl, error) {
	doc, _, _, _, err := splitDoc(raw)
	if err != nil {
		return ConnectorOpsDecl{}, err
	}
	return connectorOpsOf(doc, ""), nil
}

// ListIfaceContracts 对象库枚举在册 Interface 契约表（normalize 名 → 投影；R1 写路径
// 准入对账用）。缺 kind 注册/空库=空表（诚实缺席——调用方决定严格度）。
func ListIfaceContracts(ctx context.Context, repo Repository) map[string]InterfaceDecl {
	out := map[string]InterfaceDecl{}
	if repo == nil {
		return out
	}
	objs, err := repo.List(ctx, schemelib.KindInterface, "")
	if err != nil {
		return out
	}
	for _, o := range objs {
		ic, perr := ParseInterfaceDecl(o.Content)
		if perr != nil {
			continue // 不可解析对象（lint 五闸另报）
		}
		ic.Name = o.Name
		if ic.Name == "" {
			continue
		}
		out[opIfaceNormalize(ic.Name)] = ic
	}
	return out
}

// ListIfaceSatisfiers 对象库枚举满足者集（R2/R3 共用）：providers=接口→provides 描述行、
// impls=接口→implements 描述行。缺 kind 注册/空库=零满足者。
func ListIfaceSatisfiers(ctx context.Context, repo Repository) (providers, impls map[string]string) {
	providers = map[string]string{}
	impls = map[string]string{}
	if repo == nil {
		return providers, impls
	}
	if sds, err := repo.List(ctx, schemelib.KindServiceDesc, ""); err == nil {
		for _, o := range sds {
			sd, perr := ParseServiceIfaceDecl(o.Content)
			if perr != nil {
				continue // 不可解析对象（lint 五闸另报）
			}
			for _, p := range sd.Provides {
				if implLexemes[p.Impl] {
					providers[opIfaceNormalize(p.Interface)] = "ServiceDesc/" + sd.Name
				}
			}
		}
	}
	if ops, err := repo.List(ctx, schemelib.KindConnectorOps, ""); err == nil {
		for _, o := range ops {
			imps, perr := ParseOpsImplements(o.Content)
			if perr != nil {
				continue
			}
			for _, ref := range imps {
				impls[opIfaceNormalize(ref)] = "ConnectorOps/" + o.Name
			}
		}
	}
	return providers, impls
}
