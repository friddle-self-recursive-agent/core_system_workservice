// Package render —— issue #394 产物消费面 adapter 层骨架：统一 Renderer interface +
// registry（Register/Resolve by kind+labels+format）。
//
// 设计依据 issue #394 及其裁决评论：不另起炉灶，adapter 作为 builtin RenderAdapter kind
// 进既有 Scheme 注册闸；本包只管「渲染执行面」——声明面（spec 形态校验）在 internal/scheme，
// 读面路由在 apiserver。内置 renderer 实现同一 interface，第三方按同一 interface 外挂。
//
// 形态约定：format ∈ structured-tree|markdown|html|png-gallery|metrics-diff；
// diff ∈ none|field|verdict；asset URI ∈ file://（白名单根内）|obj://|doc://。
package render

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Ref 渲染目标对象锚（kind+scope+name 唯一键；labels 供 match 匹配）。
type Ref struct {
	Kind   string            `json:"kind"`
	Scope  string            `json:"scope"`
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitempty"`
}

// Object 渲染器读源的最小对象投影（repo.Object 读半边形态；labels 由读源解析 metadata.labels）。
type Object struct {
	Kind    string
	Scope   string
	Name    string
	Labels  map[string]string
	Content []byte // yaml 原文
}

// Getter 渲染器对象读源（apiserver 由 ObjectSource 适配注入；测试注入假账本）。
type Getter interface {
	GetRenderObject(ctx context.Context, kind, scope, name string) (*Object, error)
	ListRenderObjects(ctx context.Context, kind, scope string) ([]*Object, error)
}

// DiffOpts diff 选项（diff=none|prev——prev=与上一版同 workflow/同 target 对象对比）。
type DiffOpts struct {
	Diff string `json:"diff"` // ""|"none"|"prev"
}

// Asset 渲染产物引用（file:// 白名单根内路径 / obj:// 对象 / doc:// 文档）。
type Asset struct {
	URI  string `json:"uri"`
	Mime string `json:"mime,omitempty"`
	Name string `json:"name,omitempty"`
}

// Rendered 渲染结果（body=正文字节；assets=截图等外置产物引用；diffFrom=diff!=none 时的对比摘要）。
type Rendered struct {
	Mime     string         `json:"mime"`
	Body     []byte         `json:"-"`
	Assets   []Asset        `json:"assets,omitempty"`
	DiffFrom map[string]any `json:"diffFrom,omitempty"`
}

// Caps 能力声明（/v1/render/adapters 能力矩阵的投影形态——前端只认 capability 不认 kind）。
type Caps struct {
	Entry   string            `json:"entry"`            // renderer 注册名
	Kinds   []string          `json:"kinds"`            // ["*"]=全注册 kind 兜底
	Labels  map[string]string `json:"labels,omitempty"` // 对象须含的全部 label 键值（缺席=不限）
	Formats []string          `json:"formats"`          // 支持的输出 format 词
	Diff    string            `json:"diff"`             // none|field|verdict
	Inputs  []string          `json:"inputs,omitempty"` // 消费源格式（object-yaml 等）
	Assets  string            `json:"assets,omitempty"` // asset URI 形态声明（空格分隔前缀）
}

// Renderer 统一渲染 interface（内置与外挂同口径——issue #394 裁决形态）。
type Renderer interface {
	// Render 渲染一个对象为指定 format；format 不在 Capabilities().Formats 内=错误。
	Render(ctx context.Context, ref Ref, format string, opts DiffOpts) (*Rendered, error)
	// Capabilities 能力声明（kinds/labels/formats/diff——矩阵面直接投影，前端不猜）。
	Capabilities() Caps
}

// Registry renderer 注册表（entry→Renderer；Resolve 按 kind+labels+format 选最特异者）。
type Registry struct {
	mu    sync.RWMutex
	order []string
	byID  map[string]Renderer
}

// NewRegistry 空注册表。
func NewRegistry() *Registry {
	return &Registry{byID: map[string]Renderer{}}
}

// Register 注册 renderer（entry 空=错误；同名重复注册=错误——内置名是契约，静默覆盖会吞掉外挂实现）。
func (r *Registry) Register(entry string, ren Renderer) error {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return fmt.Errorf("render: renderer entry 名缺席")
	}
	if ren == nil {
		return fmt.Errorf("render: renderer %q 为 nil", entry)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.byID[entry]; dup {
		return fmt.Errorf("render: renderer %q 重复注册", entry)
	}
	r.byID[entry] = ren
	r.order = append(r.order, entry)
	return nil
}

// Resolve 按 kind+labels+format 选 renderer：显式 kind 命中优先于通配 ["*"]（兜底形态）；
// 同级按注册序（稳定）；labels 须全含；format 必须在 caps.formats 内。未命中 ok=false。
func (r *Registry) Resolve(kind string, labels map[string]string, format string) (string, Renderer, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	// specificity: 0=显式 kind，1=通配兜底。
	bestID, bestRend, bestSpec := "", Renderer(nil), 2
	for _, id := range r.order {
		ren := r.byID[id]
		caps := ren.Capabilities()
		if !capsMatchesKind(caps, kind) || !capsMatchesLabels(caps, labels) {
			continue
		}
		if !containsWord(caps.Formats, format) {
			continue
		}
		spec := 1
		if !containsWord(caps.Kinds, "*") {
			spec = 0
		}
		if spec < bestSpec {
			bestID, bestRend, bestSpec = id, ren, spec
		}
	}
	if bestRend == nil {
		return "", nil, false
	}
	return bestID, bestRend, true
}

// Matrix 能力矩阵稳定投影（注册序；/v1/render/adapters 形态）。
func (r *Registry) Matrix() []Caps {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Caps, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.byID[id].Capabilities())
	}
	return out
}

// Lookup 单 renderer 取用（测试/装配点名用）。
func (r *Registry) Lookup(entry string) (Renderer, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ren, ok := r.byID[entry]
	return ren, ok
}

func capsMatchesKind(caps Caps, kind string) bool {
	for _, k := range caps.Kinds {
		if k == "*" || k == kind {
			return true
		}
	}
	return false
}

func capsMatchesLabels(caps Caps, labels map[string]string) bool {
	if len(caps.Labels) == 0 {
		return true
	}
	for k, v := range caps.Labels {
		if labels[k] != v {
			return false
		}
	}
	return true
}

func containsWord(words []string, w string) bool {
	for _, x := range words {
		if x == w {
			return true
		}
	}
	return false
}

// LabelsOf 对象 yaml 原文的 metadata.labels 形态解析（读源投影用——repo.Object 不携带 labels）。
func LabelsOf(content []byte) map[string]string {
	doc, err := unmarshalYAML(content)
	if err != nil {
		return nil
	}
	md, _ := doc[schemelib.EnvelopeFieldMetadata].(map[string]any)
	raw, _ := md["labels"].(map[string]any)
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = fmt.Sprintf("%v", v)
	}
	return out
}

// SortedKeys map 键稳定序（投影面用）。
func SortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
