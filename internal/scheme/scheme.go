// Package scheme 载入并校验类型注册表（core/scheme.yaml）。
// 设计依据：core_design/concepts/scheme.md；对象模型权威 = core_design/core/scheme.yaml。
// 启动自检：结构必填项、kind 唯一性、storage 模板必填——不合规即拒绝启动（野对象在
// Repository 层由 Lookup 闸门拒绝，见 concepts/core.md）。
package scheme

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/scheme_define"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Kind 注册表中的一个对象类型。
// Storage 是存储路径模板（布局见 core_system_instance/layout.md）；
// Spec/Fields/Status/Relations 保留声明原文（map 形态），供查询面透出；
// Widgets 由 Spec/Fields 实时机读派生（R-UX-2 scheme→widget 单一真相）；
// 未识别的顶层字段收敛进 Extra，避免声明演进时载入端先行失配。
type Kind struct {
	Name         string            `yaml:"kind" json:"name"`
	Builtin      bool              `yaml:"builtin" json:"builtin,omitempty"`
	Storage      string            `yaml:"storage" json:"storage"`
	Presentation string            `yaml:"presentation,omitempty" json:"presentation,omitempty"`
	Spec         map[string]any    `yaml:"spec,omitempty" json:"spec,omitempty"`
	Fields       map[string]any    `yaml:"fields,omitempty" json:"fields,omitempty"`
	Status       map[string]any    `yaml:"status,omitempty" json:"status,omitempty"`
	Relations    map[string]any    `yaml:"relations,omitempty" json:"relations,omitempty"`
	BuiltinSet   []string          `yaml:"builtinSet,omitempty" json:"builtinSet,omitempty"`
	Rules        []string          `yaml:"rules,omitempty" json:"rules,omitempty"`
	Widgets      []FieldDescriptor `yaml:"-" json:"widgets,omitempty"`
	// DesignRef 显式 kind→设计文档指针（issue #277 A/B：scheme 改动 design 先行——
	// 缺省走形态约定（concepts/<kind>.md 或 <kind>-design.md），声明即精确覆盖约定，
	// 形态 core_design/<path>#<锚> 或裸 <path>；/v1/scheme/design-facets 面现读）。
	DesignRef string         `yaml:"designRef,omitempty" json:"designRef,omitempty"`
	Extra     map[string]any `yaml:",inline" json:"extra,omitempty"`
}

// DocType 文档类型注册项（本系统的 CRD 机制，concepts/doctype.md）。
// Category=design|runtime（缺省 design）；ExportDefault=默认是否纳入导出（缺省 true；
// 运行期文档如 BugDoc/DriftReport/PlanDoc/SessionLog 在 scheme.yaml 中声明 exportDefault: false，
// 作为数据库导出配置 docs_export_config 的种子初值，绝不在导出器代码中硬编码过滤）。
// Role=rule|reference|auxiliary 描述文档约束力：规则必须 / 参考 / 辅助（缺省按历史形态投影）。
type DocType schemelib.DocTypeRegistrationSpec

const (
	DocRoleRule      = "rule"
	DocRoleReference = "reference"
	DocRoleAuxiliary = "auxiliary"
)

// ValidDocRole 校验文档约束级别词表。
func ValidDocRole(role string) bool {
	switch role {
	case DocRoleRule, DocRoleReference, DocRoleAuxiliary:
		return true
	}
	return false
}

// EffectiveRole 缺省投影：运行期文档为辅助，其余为规则必须。
func (d DocType) EffectiveRole() string {
	if d.Role != "" {
		return d.Role
	}
	if d.IsRuntimeDoc() {
		return DocRoleAuxiliary
	}
	return DocRoleRule
}

// IsRuntimeDoc 是否为运行期文档（category=runtime、exportDefault=false 或 *Report 报告类型）。
func (d DocType) IsRuntimeDoc() bool {
	if d.Category == "runtime" || strings.HasSuffix(d.Name, "Report") {
		return true
	}
	if d.ExportDefault != nil && !*d.ExportDefault {
		return true
	}
	return false
}

// IsWorkTrace identifies stored records shown in the work history.
func (d DocType) IsWorkTrace() bool {
	return d.IsRuntimeDoc() || d.Category == "audit" || d.Name == "DesignDoc"
}

// EventType 事件类型注册项（v0.5x 事件分诊 + BUG-010 分层/展示形态：tier/visibility
// 行可选字段——concepts/event.md 规则 18；core/scheme.yaml eventTypes 行同构）。
type EventType struct {
	Type         string `yaml:"type" json:"type"`
	Source       string `yaml:"source" json:"source"`
	DefaultLevel string `yaml:"defaultLevel,omitempty" json:"defaultLevel,omitempty"`
	Dedup        string `yaml:"dedup,omitempty" json:"dedup,omitempty"`
	Route        string `yaml:"route" json:"route"`
	Tier         string `yaml:"tier,omitempty" json:"tier,omitempty"`             // infra|domain|attention（缺省 domain）
	Visibility   string `yaml:"visibility,omitempty" json:"visibility,omitempty"` // default-visible|default-hidden（tier=infra 缺省 default-hidden）
	Wake         bool   `yaml:"wake,omitempty" json:"wake,omitempty"`             // #170 C4：声明驱动唤醒桥启动（Escalate/LoopRequested——去硬编码白名单）
}

// 事件分层与展示词汇（event.md 规则 18：凡 tier=infra 缺省 default-hidden——默认在
// 事件流/关注报告/第一段侦察中隐藏，仅调试显式开启 showInfra 展开；attention 异常族
// （HeartbeatLost/SessionStalled/Escalate）恒默认展示）。
const (
	TierInfra     = "infra"
	TierDomain    = "domain"
	TierAttention = "attention"

	VisibilityDefaultVisible = "default-visible"
	VisibilityDefaultHidden  = "default-hidden"
)

// EffectiveTier 分层生效词（注册行缺省形态=domain，与 scheme.yaml 行注释同源）。
func (e EventType) EffectiveTier() string {
	if e.Tier == "" {
		return TierDomain
	}
	return e.Tier
}

// EffectiveVisibility 展示生效词：显式声明优先；缺席按 tier 投影（tier=infra→
// default-hidden，其余→default-visible——event.md 规则 18② 的缺省形态）。
func (e EventType) EffectiveVisibility() string {
	if e.Visibility != "" {
		return e.Visibility
	}
	if e.EffectiveTier() == TierInfra {
		return VisibilityDefaultHidden
	}
	return VisibilityDefaultVisible
}

// DispatchRule 事件路由规则（穷举缺省 + 死信兜底，concepts/event.md）。
type DispatchRule struct {
	On       string `yaml:"on" json:"on"`
	For      string `yaml:"for" json:"for"`
	Dispatch string `yaml:"dispatch" json:"dispatch"`
	CC       string `yaml:"cc,omitempty" json:"cc,omitempty"`
}

// Metadata scheme 自身的元数据。
type Metadata struct {
	Name  string `yaml:"name" json:"name"`
	Scope string `yaml:"scope,omitempty" json:"scope,omitempty"`
}

// SpecBody spec 区（声明文档里嵌在 spec: 之下，字段与文档同构）。
type SpecBody struct {
	Version     string         `yaml:"version" json:"version"`
	Kinds       []Kind         `yaml:"kinds" json:"kinds,omitempty"`
	DocTypes    []DocType      `yaml:"docTypes" json:"docTypes,omitempty"`
	EventTypes  []EventType    `yaml:"eventTypes" json:"eventTypes,omitempty"`
	Dispatch    []DispatchRule `yaml:"dispatch" json:"dispatch,omitempty"`
	Scopes      []ScopeDecl    `yaml:"scopes,omitempty" json:"scopes,omitempty"` // #170 C1 Scope 命名空间注册表
	Runtime     map[string]any `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	Conventions map[string]any `yaml:"conventions,omitempty" json:"conventions,omitempty"`
}

// Scheme 类型注册表（core/scheme.yaml 的内存态；支持 Replace 原子热刷新）。
type Scheme struct {
	lifecycle  bool
	mu         sync.RWMutex `yaml:"-" json:"-"`
	APIVersion string       `yaml:"apiVersion" json:"apiVersion"`
	KindName   string       `yaml:"kind" json:"kind"`
	Metadata   Metadata     `yaml:"metadata" json:"metadata"`
	Spec       SpecBody     `yaml:"spec" json:"spec"`
	// Source 载入来源路径（仅内存标注，不序列化）。
	Source string `yaml:"-" json:"-"`
	// dynamicScopes 运行期注册 scope（C3 安装翻译器：system.yaml domains/自带 scope——
	// 声明面 spec.scopes 优先；Replace 热刷新后由翻译器重放）。
	storageSystems map[string]struct{}
	dynamicScopes  map[string]ScopeDecl
	runtimeKinds   []Kind
	generation     atomic.Uint64
	userSystem     UserSystem
	documents      bool
}

// Load 从字节流载入并校验 scheme 声明。
func Load(data []byte) (*Scheme, error) {
	var s Scheme
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("scheme: 解析失败: %w", err)
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// LoadFile 从文件载入（cored 启动自检入口）。
func LoadFile(path string) (*Scheme, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("scheme: 读取 %q: %w", path, err)
	}
	s, err := Load(data)
	if err != nil {
		return nil, err
	}
	s.Source = path
	return s, nil
}

// validate 启动自检：必填项 + 唯一性。失败即拒绝启动（concepts/scheme.md 设计规则）。
func (s *Scheme) validate() error {
	if s.APIVersion == "" {
		return errors.New("scheme: apiVersion 必填")
	}
	if s.KindName != "" && s.KindName != schemelib.KindScheme {
		return fmt.Errorf("scheme: kind 必须为 Scheme，得到 %q", s.KindName)
	}
	if s.Metadata.Name == "" {
		return errors.New("scheme: metadata.name 必填")
	}
	if s.Spec.Version == "" {
		return errors.New("scheme: spec.version 必填")
	}
	if len(s.Spec.Kinds) == 0 {
		return errors.New("scheme: spec.kinds 不能为空（至少自注册 Scheme）")
	}
	if err := s.loadUserSystem(); err != nil {
		return err
	}
	if _, err := readPublishBindings(s.Spec.Runtime); err != nil {
		return err
	}
	seenKind := map[string]bool{}
	for i := range s.Spec.Kinds {
		k := &s.Spec.Kinds[i]
		if k.Name == "" {
			return fmt.Errorf("scheme: kinds[%d] 缺 kind 名", i)
		}
		if seenKind[k.Name] {
			return fmt.Errorf("scheme: kind %q 重复注册", k.Name)
		}
		seenKind[k.Name] = true
		if k.Storage == "" {
			return fmt.Errorf("scheme: kind %q 缺 storage 模板", k.Name)
		}
		k.Widgets = DescribeKindWidgets(*k)
	}
	seenDoc := map[string]bool{}
	for _, d := range s.Spec.DocTypes {
		if d.Name == "" {
			return errors.New("scheme: docTypes 存在缺 name 的条目")
		}
		if seenDoc[d.Name] {
			return fmt.Errorf("scheme: docType %q 重复注册", d.Name)
		}
		if d.Role != "" && !ValidDocRole(d.Role) {
			return fmt.Errorf("scheme: docType %q role %q 不在词汇表（rule|reference|auxiliary）", d.Name, d.Role)
		}
		seenDoc[d.Name] = true
	}
	seenEvent := map[string]bool{}
	for _, e := range s.Spec.EventTypes {
		if e.Type == "" {
			return errors.New("scheme: eventTypes 存在缺 type 的条目")
		}
		if seenEvent[e.Type] {
			return fmt.Errorf("scheme: eventType %q 重复注册", e.Type)
		}
		seenEvent[e.Type] = true
		// tier/visibility 行可选形态校验（BUG-010，event.md 规则 18——出现即校验枚举，
		// 未知词拒绝启动；缺席=缺省形态投影见 EffectiveTier/EffectiveVisibility）。
		switch e.Tier {
		case "", TierInfra, TierDomain, TierAttention:
		default:
			return fmt.Errorf("scheme: eventType %q tier %q 不在词汇表（infra|domain|attention）", e.Type, e.Tier)
		}
		switch e.Visibility {
		case "", VisibilityDefaultVisible, VisibilityDefaultHidden:
		default:
			return fmt.Errorf("scheme: eventType %q visibility %q 不在词汇表（default-visible|default-hidden）", e.Type, e.Visibility)
		}
	}
	for i, r := range s.Spec.Dispatch {
		if r.On == "" || r.Dispatch == "" {
			return fmt.Errorf("scheme: dispatch[%d] 缺 on 或 dispatch", i)
		}
	}
	// #172 §3.1 scope↔system 绑定（scope-management-system）：一个 scope 至多一个宿主
	// system——同名 scope 的第二个声明=拒绝（一 scope 双 system 绑定是 lint 红，不是
	// last-wins；运行时安装绑定同判，见 BindScopeSystem）。
	seenScope := map[string]string{}
	for i, d := range s.Spec.Scopes {
		name := normalizeScopeName(d.Name)
		if name == "" {
			return fmt.Errorf("scheme: scopes[%d] 缺 name", i)
		}
		if prev, ok := seenScope[name]; ok {
			return fmt.Errorf("scheme: scope %q 重复声明（宿主 %q / %q）——一个 scope 至多一个宿主 system（scope-management-system，scope-system.md §3.1）",
				name, prev, strings.TrimSpace(d.System))
		}
		seenScope[name] = strings.TrimSpace(d.System)
	}
	return nil
}

// Replace 原子热刷新内存中的 Scheme（当 Scheme/builtin/default 或 core/scheme.yaml 经准入入库后调用，
// R-UX-2「改 scheme 后 UI 自动反映」）。
func (s *Scheme) Replace(next *Scheme) {
	if s == nil || next == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.APIVersion = next.APIVersion
	s.KindName = next.KindName
	s.Metadata = next.Metadata
	s.Spec = next.Spec
	s.userSystem = next.userSystem
	for i := range s.Spec.Kinds {
		s.Spec.Kinds[i].Widgets = DescribeKindWidgets(s.Spec.Kinds[i])
	}
	s.generation.Add(1)
}

// Generation identifies the in-memory publication of the active Scheme.
func (s *Scheme) Generation() uint64 { return s.generation.Load() }

// IsActiveObject distinguishes the active root from additional Scheme documents.
func (s *Scheme) IsActiveObject(scope, name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	root := s.Metadata.Scope
	if root == "" {
		root = "builtin"
	}
	return s.Metadata.Name == name && root == scope
}

func (s *Scheme) RootObjectKey() (scope, name string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	scope, name = s.Metadata.Scope, s.Metadata.Name
	if scope == "" {
		scope = "builtin"
	}
	return scope, name
}

func (s *Scheme) RootYAML() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return yaml.Marshal(s)
}

// RegisterRuntimeKind adds an implementation-owned kind to this runtime, including after a root Scheme reload.
func (s *Scheme) RegisterRuntimeKind(k Kind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k.Widgets = DescribeKindWidgets(k)
	s.runtimeKinds = append(s.runtimeKinds, k)
}

// DocumentKind is the normal runtime document type.
const DocumentKind = schemelib.KindDoc

func builtinDocumentKind() Kind {
	for _, k := range MustBuiltinKinds([]byte(schemedef.Lifecycle)) {
		if k.Name == DocumentKind {
			return k
		}
	}
	panic("missing builtin Doc")
}

// EnableDocuments registers the document type on database-backed cored instances.
func (s *Scheme) EnableDocuments() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.documents {
		s.documents = true
		k := builtinDocumentKind()
		k.Widgets = DescribeKindWidgets(k)
		s.runtimeKinds = append(s.runtimeKinds, k)
	}
}

var overlays = func() schemedef.Overlays {
	o, err := schemedef.LoadOverlays()
	if err != nil {
		panic(err)
	}
	return o
}()

// runtimeKind adds database-backed Provider addresses without changing legacy global refs.
func (s *Scheme) runtimeKind(k Kind) Kind {
	if extra := overlays.Lifecycle[k.Name]; s.lifecycle && extra != nil {
		fields := maps.Clone(k.Spec)
		if fields == nil {
			fields = map[string]any{}
		}
		relations := maps.Clone(k.Relations)
		if relations == nil {
			relations = map[string]any{}
		}
		maps.Copy(fields, extra)
		if k.Name == schemelib.KindProvider {
			relations["provides"] = schemelib.KindCapability
			relations["dependsOn"] = schemelib.KindProvider
		} else {
			relations["runsWith"] = schemelib.KindSystemScheme
		}
		k.Spec = fields
		k.Relations = relations
		k.Widgets = DescribeKindWidgets(k)
	}

	// Project optional session fields without mutating the persisted root scheme.
	if extra := overlays.Documents[k.Name]; s.documents && extra != nil {
		fields := maps.Clone(extra)
		maps.Copy(fields, k.Spec)
		k.Spec = fields
		k.Widgets = DescribeKindWidgets(k)
	}
	if s.documents && k.Name == schemelib.KindProvider {
		k.Storage += " | systems/<s>/providers/<name>.yaml | systems/<s>/instances/<i>/providers/<name>.yaml"
	}
	return k
}

// Lookup 查找对象类型；未注册返回错误（Scheme 闸门：野对象拒绝）。
func (s *Scheme) Lookup(kind string) (Kind, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, k := range s.Spec.Kinds {
		if k.Name == kind {
			if len(k.Widgets) == 0 {
				k.Widgets = DescribeKindWidgets(k)
			}
			return s.runtimeKind(k), nil
		}
	}
	for _, k := range s.runtimeKinds {
		if k.Name == kind {
			return k, nil
		}
	}
	return Kind{}, fmt.Errorf("scheme: kind %q not registered", kind)
}

// LookupDocType docType 注册查询（issue #309 读面统一：DocumentDiff 等判决文档形态在
// scheme 注册为 docType 非 kind——对象读面准入判据须认得 docType 形态，kind 注册表缺席
// （陈旧 scheme 装载）不再等于读面拒绝；写面仍走 apply 闸不受影响）。
func (s *Scheme) LookupDocType(name string) (DocType, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, d := range s.Spec.DocTypes {
		if d.Name == name {
			return d, true
		}
	}
	return DocType{}, false
}

// ReadAdmitted 对象读面形态准入（issue #309）：kind 注册表命中或 docType 注册表命中皆
// 放行只读投影。未注册形态=false——清单面 404 诚实形态；单取面由存储后端存库现读兜底
// （行在即可读，行不在才 404）。读面零写路径：apply 写闸按自身注册校验，不受本放宽影响。
func (s *Scheme) ReadAdmitted(word string) bool {
	if _, err := s.Lookup(word); err == nil {
		return true
	}
	_, ok := s.LookupDocType(word)
	return ok
}

// DocTypeRole returns the declared constraint role for a registered docType.
// Unknown or undeclared types return an empty string without guessing.
func (s *Scheme) DocTypeRole(name string) string {
	if s == nil || name == "" {
		return ""
	}
	if d, ok := s.LookupDocType(name); ok {
		return d.EffectiveRole()
	}
	return ""
}

// ListDocTypes 返回全部已注册文档类型（只读清单——#350 注册面核漏测试/前端形态投影用）。
func (s *Scheme) ListDocTypes() []DocType {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]DocType, len(s.Spec.DocTypes))
	copy(out, s.Spec.DocTypes)
	return out
}

// LookupEventType 事件类型注册查询（事件发布面 v0.20 入口：事件只校验类型注册不校验
// 内容，concepts/event.md §2 边界+规则 8——注入面以本表为类型合法性唯一权威）。
// 未注册返回错误；命中返回注册项指针（DefaultLevel 等由发布面按表投影）。
func (s *Scheme) LookupEventType(typ string) (*EventType, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.Spec.EventTypes {
		if s.Spec.EventTypes[i].Type == typ {
			ev := s.Spec.EventTypes[i]
			return &ev, nil
		}
	}
	if s.lifecycle {
		for _, t := range lifecycleEvents {
			if typ == t {
				return &EventType{Type: typ, Source: "core", DefaultLevel: "info", Tier: "domain"}, nil
			}
		}
	}
	return nil, fmt.Errorf("scheme: 事件类型 %q 未注册", typ)
}

// HiddenEventTypes 默认隐藏事件类型集（BUG-010 visibility 过滤投影——event.md 规则 18）：
// 注册表内生效形态为 default-hidden 的类型集合（tier=infra 缺省形态随行）。读面过滤用：
// 事件行只存 type 字符串，type→tier/visibility 映射以本表为唯一权威；**未注册类型不在
// 集内=按 domain/default-visible 处理（不误伤）**。scheme 热刷新（Replace）后下次调用
// 反映新表——调用方逐请求现取，零缓存。
func (s *Scheme) HiddenEventTypes() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]bool{}
	for _, e := range s.Spec.EventTypes {
		if e.EffectiveVisibility() == VisibilityDefaultHidden {
			out[e.Type] = true
		}
	}
	return out
}

// ListKinds 返回全部已注册对象类型（只读清单，含 R-UX-2 widgets 投影）。
func (s *Scheme) ListKinds() []Kind {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Kind, len(s.Spec.Kinds))
	copy(out, s.Spec.Kinds)
	for _, k := range s.runtimeKinds {
		declared := false
		for _, d := range out {
			if d.Name == k.Name {
				declared = true
				break
			}
		}
		if !declared {
			out = append(out, k)
		}
	}
	for i := range out {
		out[i] = s.runtimeKind(out[i])
		if len(out[i].Widgets) == 0 {
			out[i].Widgets = DescribeKindWidgets(out[i])
		}
	}
	return out
}

// Summary scheme 概览（查询面 /v1/scheme 的载荷）。
type Summary struct {
	APIVersion     string `json:"apiVersion"`
	Name           string `json:"name"`
	Scope          string `json:"scope,omitempty"`
	Version        string `json:"version"`
	KindCount      int    `json:"kindCount"`
	DocTypeCount   int    `json:"docTypeCount"`
	EventTypeCount int    `json:"eventTypeCount"`
	DispatchCount  int    `json:"dispatchCount"`
}

// Summary 计算 scheme 概览。
func (s *Scheme) Summary() Summary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Summary{
		APIVersion:     s.APIVersion,
		Name:           s.Metadata.Name,
		Scope:          s.Metadata.Scope,
		Version:        s.Spec.Version,
		KindCount:      len(s.Spec.Kinds),
		DocTypeCount:   len(s.Spec.DocTypes),
		EventTypeCount: len(s.Spec.EventTypes),
		DispatchCount:  len(s.Spec.Dispatch),
	}
}

// EventTypeNames 事件类型注册名清单（声明序——#209 事件管控发事件表单词表直出：
// 注册表=类型合法性唯一权威，界面不另维词表；未注册类型不入清单，零编造）。
func (s *Scheme) EventTypeNames() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.Spec.EventTypes))
	for _, e := range s.Spec.EventTypes {
		out = append(out, e.Type)
	}
	if s.lifecycle {
		for _, t := range lifecycleEvents {
			found := false
			for _, n := range out {
				if t == n {
					found = true
					break
				}
			}
			if !found {
				out = append(out, t)
			}
		}
	}
	return out
}

// BuiltinWorkflows 从 spec.runtime.workflows.builtin 读取 scheme 声明的内置 workflow 清单。
// 未声明时返回 nil（调用方可回退代码默认注册表，保持测试 fixture 兼容）。
func (s *Scheme) BuiltinWorkflows() []string {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	wfMap, ok := s.Spec.Runtime["workflows"].(map[string]any)
	if !ok {
		return nil
	}
	raw, ok := wfMap["builtin"].([]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, it := range raw {
		if str, ok := it.(string); ok && str != "" {
			out = append(out, str)
		}
	}
	return out
}

// FactoryWorkflowCatalog enables the small catalog shipped with a fresh cored.
func (s *Scheme) FactoryWorkflowCatalog() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, _ := s.Spec.Runtime["workflows"].(map[string]any)
	enabled, _ := m["factoryCatalog"].(bool)
	return enabled
}

// InstalledWorkflows is the optional closed set of executable workflow names
// for an installation. An empty declaration explicitly installs none.
func (s *Scheme) InstalledWorkflows() (map[string]bool, bool) {
	return s.workflowNameSet("installed")
}

func (s *Scheme) InternalWorkflows() map[string]bool {
	names, _ := s.workflowNameSet("internal")
	return names
}

func (s *Scheme) workflowNameSet(field string) (map[string]bool, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	workflows, _ := s.Spec.Runtime["workflows"].(map[string]any)
	raw, declared := workflows[field]
	if !declared {
		return nil, false
	}
	names, _ := raw.([]any)
	out := make(map[string]bool, len(names))
	for _, value := range names {
		if name, ok := value.(string); ok && strings.TrimSpace(name) != "" {
			out[strings.TrimSpace(name)] = true
		}
	}
	return out, true
}

func (s *Scheme) WorkflowInstalled(name string, nested bool) bool {
	names, declared := s.InstalledWorkflows()
	if s.InternalWorkflows()[name] {
		return nested
	}
	return !declared || names[name]
}

func (s *Scheme) DispatchRules() []DispatchRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]DispatchRule(nil), s.Spec.Dispatch...)
}

// WorkflowAliases 从 spec.runtime.workflows.aliases 读取历史 workflow 别名到标准名的映射。
func (s *Scheme) WorkflowAliases() map[string]string {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	wfMap, ok := s.Spec.Runtime["workflows"].(map[string]any)
	if !ok {
		return nil
	}
	raw, ok := wfMap["aliases"].(map[string]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		if str, ok := v.(string); ok && k != "" && str != "" {
			out[k] = str
		}
	}
	// A restored Scheme can contain a legacy alias for a now independent
	// built-in. Keep the declared workflow's own topology and enable switch.
	builtins, _ := wfMap["builtin"].([]any)
	for _, value := range builtins {
		if name, ok := value.(string); ok {
			delete(out, name)
		}
	}
	return out
}

// WorkflowAdapters 从 spec.runtime.workflows.adapters 读取 Scheme 层节点 Adapter 契约声明。
func (s *Scheme) WorkflowAdapters() map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	wfMap, ok := s.Spec.Runtime["workflows"].(map[string]any)
	if !ok {
		return nil
	}
	raw, _ := wfMap["adapters"].(map[string]any)
	return raw
}

// PlanSessionAdapterView plan session Scheme Adapter 的 typed 投影（2026-11-29 用户裁决
// workflow.md §9c：spec.runtime.workflows.adapters.planSession={enabled, agent, outputs}）。
type PlanSessionAdapterView struct {
	Enabled bool     // 显式 enabled=true 才点亮
	Agent   string   // 执行 agent 锚
	Outputs []string // 产物文档类型（PlanDoc/ImplDoc）
}

// PlanSessionAdapter 读取 plan session adapter 声明（装配层据此启动重型 dsh session；
// 缺席/损坏=ok=false——零翻转，不把空声明谎称点亮）。
func (s *Scheme) PlanSessionAdapter() (PlanSessionAdapterView, bool) {
	raw := s.WorkflowAdapters()
	if raw == nil {
		return PlanSessionAdapterView{}, false
	}
	m, ok := raw["planSession"].(map[string]any)
	if !ok {
		return PlanSessionAdapterView{}, false
	}
	var v PlanSessionAdapterView
	if b, ok := m["enabled"].(bool); ok {
		v.Enabled = b
	}
	v.Agent, _ = m["agent"].(string)
	switch outs := m["outputs"].(type) {
	case []any:
		for _, o := range outs {
			if str, ok := o.(string); ok && str != "" {
				v.Outputs = append(v.Outputs, str)
			}
		}
	case []string:
		v.Outputs = append(v.Outputs, outs...)
	}
	return v, true
}

// SelfLoopAdapterView self-loop 自循环启动声明的 typed 投影（2026-11-30 issue #165：
// spec.runtime.selfLoop={autoStartOnBoot, holdFile, delay, dedupKey, agent}）。装配层据此在
// cored 启动后自检点火一次，走既有 bus→dispatch→wake 桥链路，不新增 systemd。
type SelfLoopAdapterView struct {
	AutoStartOnBoot bool          // 显式 true 才点亮启动自检点火（缺省零翻转）
	HoldFile        string        // 手动 hold 文件路径（在场即不点火；缺省 ~/.loop-hold）
	Delay           time.Duration // 启动后延迟多久点火（缺省由装配层给定）
	DedupKey        string        // 稳定 dedup 键（同源同启动窗口只放行一次）
	Agent           string        // 目标 agent 锚（缺省 root-agent）
}

// SelfLoopAdapter 读取 self-loop 启动自检声明（缺席/损坏=ok=false——零翻转，不把空声明
// 谎称点亮）。delay 接受 Go 时长字符串（如 "5s"）或秒数；非法值退化零值由装配层取缺省。
func (s *Scheme) SelfLoopAdapter() (SelfLoopAdapterView, bool) {
	if s == nil {
		return SelfLoopAdapterView{}, false
	}
	s.mu.RLock()
	raw, ok := s.Spec.Runtime["selfLoop"].(map[string]any)
	s.mu.RUnlock()
	if !ok {
		return SelfLoopAdapterView{}, false
	}
	var v SelfLoopAdapterView
	if b, ok := raw["autoStartOnBoot"].(bool); ok {
		v.AutoStartOnBoot = b
	}
	v.HoldFile, _ = raw["holdFile"].(string)
	v.DedupKey, _ = raw["dedupKey"].(string)
	v.Agent, _ = raw["agent"].(string)
	switch d := raw["delay"].(type) {
	case string:
		if dur, err := time.ParseDuration(d); err == nil {
			v.Delay = dur
		}
	case int:
		v.Delay = time.Duration(d) * time.Second
	case float64:
		v.Delay = time.Duration(d * float64(time.Second))
	}
	return v, true
}

// LLMRuntime 从 spec.runtime.llm 读取默认 Provider 与模型分级路由声明。
func (s *Scheme) LLMRuntime() map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, _ := s.Spec.Runtime["llm"].(map[string]any)
	return raw
}

// DshAgentRuntime 从 spec.runtime.dshAgent 读取 dsh agent 调用行为配置（default-dsh-agent/v1 契约；
// 2026-11-27 用户裁定：scheme 作为配置修改 dsh-agent 行为——permissionMode/profile/approvalPolicy/allowedModes）。
func (s *Scheme) DshAgentRuntime() map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, _ := s.Spec.Runtime["dshAgent"].(map[string]any)
	return raw
}

// OpenAICLIRuntime 从 spec.runtime.openaiCli 读取 openai CLI agent 调用行为配置（issue #324
// feat(agent)——改这里零代码；形态：command（缺省 codex）、args（缺省 exec）、loginTimeout
// （登录等待超时，缺省 20m）、tokenSecret（凭据 secret 引用形态，如 secret:cored-openai-token
// ——明文永不入库，provider.md 规则 2；宿主侧解析注入）。nil=全部走缺省形态。
func (s *Scheme) OpenAICLIRuntime() map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, _ := s.Spec.Runtime["openaiCli"].(map[string]any)
	return raw
}

// IsUndeletableWorkflow 判定给定 workflow 名称是否受内置不可删除保护（core-system-developer-loop / install-task）。
func (s *Scheme) IsUndeletableWorkflow(name string) bool {
	if name == "core-system-developer-loop" {
		return true
	}
	for _, b := range s.BuiltinWorkflows() {
		if b == name {
			return true
		}
	}
	return false
}

// ── 审批有效期 grantTtl 三态（permission.md 规则 6/7，2026-12-10 用户裁定）──

// ParseGrantTtl 把配置值解析成 TTL 秒数三态：-1=永久（permanent/forever/-1）、
// 0=一批一效（always/0）、>0=时长窗口（"24h"/"30m"/"90s" 或整数秒）。
// ok=false=未声明/无法解析（调用方回落到缺省 0，fail-closed 到最严的一批一效）。
func ParseGrantTtl(v any) (ttl int64, ok bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case int:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		return int64(x), true
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		if s == "" {
			return 0, false
		}
		if s == "-1" || s == "permanent" || s == "forever" {
			return -1, true
		}
		if s == "0" || s == "always" {
			return 0, true
		}
		if d, err := time.ParseDuration(s); err == nil && d > 0 {
			return int64(d / time.Second), true
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

// GrantTtlDefault scheme 缺省审批有效期（秒，三态同 ParseGrantTtl）。
// 优先级：runtime.permission.approval.grantTtl > runtime.dshAgent.approval.grantTtl
// > builtin 0（一批一效缺省——2026-12-10 裁定）。两者皆缺席/非法=0（fail-closed）。
func (s *Scheme) GrantTtlDefault() int64 {
	if s == nil || s.Spec.Runtime == nil {
		return 0
	}
	for _, section := range []string{"permission", "dshAgent"} {
		sec, ok := s.Spec.Runtime[section].(map[string]any)
		if !ok {
			continue
		}
		approval, ok := sec["approval"].(map[string]any)
		if !ok {
			continue
		}
		if ttl, ok := ParseGrantTtl(approval["grantTtl"]); ok {
			return ttl
		}
	}
	return 0
}

// ── 权限模式四态 agent scheme 声明面（permission.md 规则 6，2026-12-10 用户裁定）──

// PermissionModeAndAuthLevel 从 spec.runtime.permission 读取四态配置：
//
//	mode: auto|pass|deny|ask（缺省 auto）
//	authLevel: 1..5（缺省 1）
//
// 枚举/值域在此校验（与 permission.ParseMode/ParseAuthLevel 同口径，scheme 包不反向
// 依赖 permission 以避免 scheme→permission→workflow→scheme 环）。非法值 fail-closed
// 回落 auto/1 并由 ok=false 告知调用方（不静默放大权限）。
func (s *Scheme) PermissionModeAndAuthLevel() (mode string, authLevel int, ok bool) {
	mode, authLevel, ok = "auto", 1, false
	if s == nil || s.Spec.Runtime == nil {
		return
	}
	sec, has := s.Spec.Runtime["permission"].(map[string]any)
	if !has {
		return
	}
	ok = true // 段在册=配置已声明（具体字段非法各自回落并由值体现）
	if raw, exists := sec["mode"]; exists {
		if m, isStr := raw.(string); isStr {
			m = strings.ToLower(strings.TrimSpace(m))
			switch m {
			case "auto", "pass", "deny", "ask":
				mode = m
			default:
				ok = false
			}
		} else {
			ok = false
		}
	}
	if raw, exists := sec["authLevel"]; exists {
		var n int
		switch x := raw.(type) {
		case int:
			n = x
		case int64:
			n = int(x)
		case float64:
			n = int(x)
		case string:
			parsed, err := strconv.Atoi(strings.TrimSpace(x))
			if err != nil {
				ok = false
				break
			}
			n = parsed
		default:
			ok = false
		}
		if n >= 1 && n <= 5 {
			authLevel = n
		} else if n != 0 {
			ok = false
		}
	}
	return
}

// TagRelevanceDefault controls the display of unscored document tags.
// Explicit document or sidecar values, including zero, take precedence.
func (s *Scheme) TagRelevanceDefault() int {
	if s == nil {
		return 100
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	ctx, _ := s.Spec.Conventions["context"].(map[string]any)
	if n, ok := ctx["tagRelevanceDefault"].(int); ok && n >= 0 && n <= 100 {
		return n
	}
	return 100
}

// DocumentRefFields overlays the active convention on the bundled defaults.
// An empty list disables a field without relaxing its type check.
func (s *Scheme) DocumentRefFields(defaults map[string][]string) map[string][]string {
	if s == nil {
		return defaults
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	ctx, _ := s.Spec.Conventions["context"].(map[string]any)
	fields, _ := ctx["documentRefFields"].(map[string]any)
	if len(fields) == 0 {
		return defaults
	}
	out := make(map[string][]string, len(defaults)+len(fields))
	maps.Copy(out, defaults)
	for field, raw := range fields {
		kinds := []string{}
		switch list := raw.(type) {
		case []string:
			kinds = append(kinds, list...)
		case []any:
			for _, item := range list {
				if name, ok := item.(string); ok && name != "" {
					kinds = append(kinds, name)
				}
			}
		}
		out[field] = kinds
	}
	return out
}
