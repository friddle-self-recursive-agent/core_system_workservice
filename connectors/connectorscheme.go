// connectorscheme.go —— ConnectorScheme 契约面（core_design/concepts/node-execute.md v2）。
//
// 分野（2026-11-29 用户裁决）：ConnectorOps（=OpsConnector 族）强调「连接」——把已实现工具
// 挂到某处供调用；其 scheme 面由 ConnectorScheme 必填声明：channel=interface|http 二选一，
// 写清需要哪些接口（方法/路径/in）与哪些返回（out 形状/errors 词）。本文件只承载**契约
// 类型 + 机械校验/响应对账**，不含任何通道实现（三通道执行器见 opschannel.go）。
//
// 校验口径：Validate=声明自检（kind 名/channel 枚举/op 集/返回形状权威齐全）；
// ValidateResponse=响应机械对账（形状不符=可见错误词——调用方把 error 文本原样入 note/history，
// 不静默吞掉）。与 NodeExecuteOps 的 schemeMode=required|optional|skip 无关（后者执行面自决）。
package connectors

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// 通道词形（ConnectorScheme.channel 与执行器 dispatch 共用；CLI 为第三方接入通道，
// scheme 的 channel 只声明 interface|http——CLI 复用 interface 契约的 in/out 形状）。
const (
	SchemeChannelInterface = "interface"
	SchemeChannelHTTP      = "http"

	DispatchInterface = "interface"
	DispatchCLI       = "cli"
	DispatchHTTP      = "http"
)

// ValidDispatch dispatch 词形是否合法（interface|cli|http）。
func ValidDispatch(d string) bool {
	switch d {
	case DispatchInterface, DispatchCLI, DispatchHTTP:
		return true
	}
	return false
}

// ValidSchemeChannel scheme 契约通道是否合法（interface|http 二选一）。
func ValidSchemeChannel(c string) bool {
	switch c {
	case SchemeChannelInterface, SchemeChannelHTTP:
		return true
	}
	return false
}

// SchemeOp interface 通道单 op 契约（方法=OPS 名，in=入参形状，out=返回形状，errors=错误词表）。
type SchemeOp struct {
	Op     string            `json:"op" yaml:"op"`
	In     map[string]string `json:"in,omitempty" yaml:"in,omitempty"`
	Out    map[string]string `json:"out,omitempty" yaml:"out,omitempty"`
	Errors []string          `json:"errors,omitempty" yaml:"errors,omitempty"`
}

// SchemeHTTPOp http 通道单 op 契约（method/path/in/out + statusOK + errorsAs 状态码→错误词）。
type SchemeHTTPOp struct {
	Op       string            `json:"op" yaml:"op"`
	Method   string            `json:"method" yaml:"method"`
	Path     string            `json:"path" yaml:"path"`
	In       map[string]string `json:"in,omitempty" yaml:"in,omitempty"`
	Out      map[string]string `json:"out,omitempty" yaml:"out,omitempty"`
	StatusOK int               `json:"statusOK,omitempty" yaml:"statusOK,omitempty"`
	ErrorsAs map[int]string    `json:"errorsAs,omitempty" yaml:"errorsAs,omitempty"`
}

// ConnectorScheme ConnectorOps 的 scheme 面（新增 kind，必填）。
// Returns=返回形状权威：out 里的具名类型（非 primitive）必须在本表声明字段→类型。
type ConnectorScheme struct {
	Name      string `json:"name" yaml:"name"`
	Scope     string `json:"scope,omitempty" yaml:"scope,omitempty"`
	Channel   string `json:"channel" yaml:"channel"`
	Interface struct {
		Ops []SchemeOp `json:"ops,omitempty" yaml:"ops,omitempty"`
	} `json:"interface,omitempty" yaml:"interface,omitempty"`
	HTTP struct {
		Base string         `json:"base,omitempty" yaml:"base,omitempty"`
		Ops  []SchemeHTTPOp `json:"ops,omitempty" yaml:"ops,omitempty"`
	} `json:"http,omitempty" yaml:"http,omitempty"`
	Returns map[string]map[string]string `json:"returns,omitempty" yaml:"returns,omitempty"`
}

// primitiveShape 形状基元（其余词形按具名类型去 Returns 对账）。
func primitiveShape(t string) bool {
	switch strings.TrimSpace(t) {
	case "string", "int", "integer", "bool", "boolean", "float", "number", "any", "object",
		"[]string", "[]int", "[]number", "map", "json", "raw":
		return true
	}
	return false
}

// Validate scheme 声明自检（缺名/错 channel/空 op 集/out 形状未声明=可见错误）。
func (s *ConnectorScheme) Validate() error {
	if s == nil {
		return fmt.Errorf("ConnectorScheme 缺席（nil）")
	}
	var errs []string
	add := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if strings.TrimSpace(s.Name) == "" {
		add("ConnectorScheme 缺 name")
	}
	if !ValidSchemeChannel(s.Channel) {
		add("ConnectorScheme %s channel=%q 不在 vocabulary（interface|http）", s.Name, s.Channel)
	}
	switch s.Channel {
	case SchemeChannelInterface:
		if len(s.Interface.Ops) == 0 {
			add("ConnectorScheme %s channel=interface 但 interface.ops 为空（无接口契约可校验）", s.Name)
		}
		seen := map[string]bool{}
		for i, op := range s.Interface.Ops {
			if op.Op == "" {
				add("interface.ops[%d] 缺 op", i)
			} else if seen[op.Op] {
				add("interface.ops[%d] op %q 重复", i, op.Op)
			} else {
				seen[op.Op] = true
			}
			if len(op.Out) == 0 {
				add("interface op %q 缺 out 形状（响应无对账权威）", op.Op)
			}
			s.validateShapes(op.Out, "interface."+op.Op, add)
		}
	case SchemeChannelHTTP:
		if strings.TrimSpace(s.HTTP.Base) == "" {
			add("ConnectorScheme %s channel=http 缺 http.base", s.Name)
		}
		if len(s.HTTP.Ops) == 0 {
			add("ConnectorScheme %s channel=http 但 http.ops 为空（无端点契约可校验）", s.Name)
		}
		seen := map[string]bool{}
		for i, op := range s.HTTP.Ops {
			if op.Op == "" {
				add("http.ops[%d] 缺 op", i)
			} else if seen[op.Op] {
				add("http.ops[%d] op %q 重复", i, op.Op)
			} else {
				seen[op.Op] = true
			}
			if op.Method == "" || op.Path == "" {
				add("http op %q 缺 method/path（端点不可寻址）", op.Op)
			}
			if len(op.Out) == 0 {
				add("http op %q 缺 out 形状（响应无对账权威）", op.Op)
			}
			s.validateShapes(op.Out, "http."+op.Op, add)
			for code, word := range op.ErrorsAs {
				if code < 100 || code > 599 {
					add("http op %q errorsAs 状态码 %d 非法", op.Op, code)
				}
				if word == "" {
					add("http op %q errorsAs[%d] 缺错误词", op.Op, code)
				}
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("ConnectorScheme %q 契约不合规: %s", s.Name, strings.Join(errs, "；"))
	}
	return nil
}

// validateShapes out 形状里的具名类型必须在 Returns 声明（primitive 直接放行）。
func (s *ConnectorScheme) validateShapes(out map[string]string, where string, add func(string, ...any)) {
	for _, shape := range out {
		base := strings.TrimPrefix(strings.TrimSpace(shape), "[]")
		if base == "" || primitiveShape(shape) {
			continue
		}
		if _, ok := s.Returns[base]; !ok {
			add("%s out 形状 %q 未在 returns 声明（形状权威缺失）", where, shape)
		}
	}
}

// opOut 取 op 的 out 形状与错误词表（按 channel 分支；未声明 op=ok=false）。
func (s *ConnectorScheme) opOut(op string) (map[string]string, []string, int, map[int]string, bool) {
	if s == nil {
		return nil, nil, 0, nil, false
	}
	if s.Channel == SchemeChannelHTTP {
		for _, o := range s.HTTP.Ops {
			if o.Op == op {
				ok := o.StatusOK
				if ok == 0 {
					ok = 200
				}
				return o.Out, o.ErrorsAsWords(), ok, o.ErrorsAs, true
			}
		}
		return nil, nil, 0, nil, false
	}
	for _, o := range s.Interface.Ops {
		if o.Op == op {
			return o.Out, o.Errors, 0, nil, true
		}
	}
	return nil, nil, 0, nil, false
}

// ErrorsAsWords http errorsAs 的错误词集（字符串化供统一对账）。
func (o SchemeHTTPOp) ErrorsAsWords() []string {
	out := make([]string, 0, len(o.ErrorsAs))
	for _, w := range o.ErrorsAs {
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}

// ValidateResponse 响应机械对账：返回可见错误词（nil=形状/错误词全部合规）。
// status 仅 http 通道使用（interface/cli 通道传 0）；错误状态码映射 errorsAs 词，
// 未知状态码=new http-status-<code>。响应体必须是 JSON 对象，out 声明字段逐个对账形状。
func (s *ConnectorScheme) ValidateResponse(op string, payload []byte, status int) error {
	if s == nil {
		return nil // 未挂契约=跳过对账（零翻转——不冒充校验通过）
	}
	var errs []string
	add := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	out, words, statusOK, errorsAs, found := s.opOut(op)
	if !found {
		return fmt.Errorf("op %q 未在 ConnectorScheme %q 声明（无契约可对账）", op, s.Name)
	}
	if s.Channel == SchemeChannelHTTP && status != 0 && status != statusOK {
		word := errorsAs[status]
		if word == "" {
			word = fmt.Sprintf("http-status-%d", status)
		}
		return fmt.Errorf("错误词 %s（status=%d 期望 %d）", word, status, statusOK)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(payload, &obj); err != nil || obj == nil {
		return fmt.Errorf("响应非 JSON 对象（形状对账不可进行）: %s", strings.TrimSpace(string(payload)))
	}
	for field, shape := range out {
		raw, ok := obj[field]
		if !ok || string(raw) == "null" {
			add("缺返回字段 %s", field)
			continue
		}
		if why := shapeMismatch(shape, raw); why != "" {
			add("返回字段 %s 形状不符（期望 %s，实为 %s）", field, shape, why)
		}
	}
	// 具名类型递归对账一层（returns 权威形状——字段缺失/形状不符同样可见）。
	for _, shape := range out {
		trimmed := strings.TrimSpace(shape)
		base := strings.TrimPrefix(trimmed, "[]")
		if primitiveShape(shape) || base == "" {
			continue
		}
		fields, ok := s.Returns[base]
		if !ok {
			continue // Validate 已拦（此处不重复报）
		}
		raw := obj[firstKey(out, base)]
		if strings.HasPrefix(trimmed, "[]") {
			var items []json.RawMessage
			if json.Unmarshal(raw, &items) != nil {
				continue // 非 array 已由外层报
			}
			for i, item := range items {
				if why := namedShapeMismatch(base, fields, item); why != "" {
					add("%s[%d] 形状不符: %s", base, i, why)
				}
			}
		} else if why := namedShapeMismatch(base, fields, raw); why != "" {
			add("%s 形状不符: %s", base, why)
		}
	}
	if raw, has := obj["error"]; has {
		var word string
		if json.Unmarshal(raw, &word) == nil && word != "" {
			if !containsWord(append(append([]string{}, words...), s.InterfaceErrors()...), word) {
				add("未声明错误词 %s", word)
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("契约对账失败: %s", strings.Join(errs, "；"))
	}
	return nil
}

// InterfaceErrors interface 通道全部 op 的错误词表（响应 error 字段统一对账用）。
func (s *ConnectorScheme) InterfaceErrors() []string {
	if s == nil {
		return nil
	}
	var out []string
	for _, op := range s.Interface.Ops {
		out = append(out, op.Errors...)
	}
	return out
}

// firstKey 找 out 里首个指向给定具名类型的字段名（确定性：字段名排序后首个）。
func firstKey(out map[string]string, base string) string {
	keys := make([]string, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.TrimPrefix(strings.TrimSpace(out[k]), "[]") == base && !primitiveShape(out[k]) {
			return k
		}
	}
	return ""
}

// namedShapeMismatch 具名类型一层字段对账（嵌套具名类型不递归——契约只约束一层返回形状）。
func namedShapeMismatch(name string, fields map[string]string, raw json.RawMessage) string {
	if len(raw) == 0 {
		return "" // 字段缺失已由外层报
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return name + " 非 JSON 对象"
	}
	var errs []string
	for field, shape := range fields {
		v, ok := obj[field]
		if !ok || string(v) == "null" {
			errs = append(errs, name+" 缺字段 "+field)
			continue
		}
		if why := shapeMismatch(shape, v); why != "" {
			errs = append(errs, fmt.Sprintf("%s.%s 形状不符（期望 %s，实为 %s）", name, field, shape, why))
		}
	}
	return strings.Join(errs, "；")
}

// shapeMismatch 单值形状判别（primitive 粗粒度；未知词形按具名对象判——不深入递归）。
func shapeMismatch(shape string, raw json.RawMessage) string {
	s := strings.TrimSpace(shape)
	first := strings.TrimSpace(string(raw))
	if first == "" {
		return "空值"
	}
	switch s {
	case "string":
		if first[0] != '"' {
			return "非 string"
		}
	case "int", "integer", "float", "number":
		if first[0] == '"' || first[0] == '{' || first[0] == '[' {
			return "非 number"
		}
	case "bool", "boolean":
		if first != "true" && first != "false" {
			return "非 bool"
		}
	case "object", "map", "json", "raw", "any":
		// 宽容：任意合法 JSON（契约只约束字段存在与基元类型时留空）
	default:
		if strings.HasPrefix(s, "[]") {
			if first[0] != '[' {
				return "非 array"
			}
			if inner := s[2:]; primitiveShape(inner) {
				var items []json.RawMessage
				if json.Unmarshal(raw, &items) == nil {
					for _, it := range items {
						if why := shapeMismatch(inner, it); why != "" {
							return "[]" + why
						}
					}
				}
			}
		} else if first[0] != '{' {
			return "非 object（具名类型）"
		}
	}
	return ""
}

func containsWord(words []string, word string) bool {
	for _, w := range words {
		if w == word {
			return true
		}
	}
	return false
}
