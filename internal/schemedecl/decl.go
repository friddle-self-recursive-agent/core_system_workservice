// Package schemedecl parses the field notation shared by code generation,
// validation and the object editor. It must build without generated files.
package schemedecl

import (
	"regexp"
	"strings"
)

// ───────────────────────── 声明解析（scheme.yaml 标注 → 机读规则）─────────────────────────

// The declaration language is shared by the parser, generator, validator and editor.
// It must bootstrap without importing the generated library.
const (
	TypeAny       = "any"
	TypeString    = "string"
	TypeText      = "text"
	TypeBool      = "bool"
	TypeInt       = "int"
	TypeNumber    = "number"
	TypeDuration  = "duration"
	TypeMap       = "map"
	TypeObject    = "object"
	TypeList      = "list"
	TypeRef       = "ref"
	TypeTimestamp = "timestamp"
)

// Field 一条字段的机读规则。
type Field struct {
	Required    bool
	Type        string // any|string|int|bool|ref|duration|map|timestamp|list|object
	Enum        []string
	HasWildcard bool             // 枚举含 <占位> 段：任意值命中
	Elem        *Field           // Type=list
	Fields      map[string]Field // Type=object
}

var enumTokenRe = regexp.MustCompile(`^[A-Za-z0-9_./<>*-]+$`)
var fieldNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// Parse 解析声明原文（any 形态）：scheme.yaml 的 spec 声明混合两种形态——
// 带引号字符串（"!string"、"{…}!"）与真实嵌套映射（WorkService 的 connector:/data:/observation: 等）。
func Parse(raw any) Field {
	switch v := raw.(type) {
	case string:
		return ParseString(v)
	case map[string]any:
		d := Field{Type: TypeObject, Fields: make(map[string]Field, len(v))}
		for key, fv := range v {
			d.Fields[key] = Parse(fv)
		}
		return d
	case []any:
		d := Field{Type: TypeList}
		if len(v) > 0 {
			e := Parse(v[0])
			d.Elem = &e
		}
		return d
	default:
		return Field{Type: TypeAny}
	}
}

// ParseString 解析一条声明原文为机读规则。
func ParseString(decl string) Field {
	d := Field{Type: TypeAny}
	s := unquote(strings.TrimSpace(decl)) // 先去外层引号：yaml 值常整体带引号（"!string" 的 ! 在引号内）
	for {
		switch {
		case strings.HasPrefix(s, "!"):
			d.Required = true
			s = strings.TrimSpace(s[1:])
			continue
		case strings.HasSuffix(s, "!"):
			d.Required = true
			s = strings.TrimSpace(s[:len(s)-1])
			continue
		case strings.HasPrefix(s, "?"):
			s = strings.TrimSpace(s[1:])
			continue
		}
		break
	}
	s = unquote(s)
	if s == "" {
		return d
	}
	switch {
	case strings.HasPrefix(s, "[]"):
		d.Type = TypeList
		e := ParseString(s[2:])
		d.Elem = &e
		return d
	case strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"):
		d.Type = TypeList
		e := ParseString(s[1 : len(s)-1])
		d.Elem = &e
		return d
	case strings.HasPrefix(s, "{"):
		// 对象体=首个配平的 {…}（深度计数取匹配闭括号）——此前 TrimSuffix "}" 会把
		// "[]{a, b}, c" 这类后续段一起卷进来，使元素声明退化 any（unit 形态等枚举
		// 失效、checker 静默漏拦）；#169 随行收口（R-TYPE 有规则即有 checker）。
		d.Type = TypeObject
		d.Fields = parseFields(objectBody(s))
		return d
	}
	s = stripParens(s)
	if parts := enumParts(s); parts != nil {
		d.Enum = parts
		for _, p := range parts {
			if strings.Contains(p, "<") {
				d.HasWildcard = true
			}
		}
		return d
	}
	switch s {
	case TypeString, TypeText, TypeInt, TypeBool, TypeRef, TypeDuration, TypeMap, TypeTimestamp, TypeNumber:
		d.Type = s
	default:
		d.Type = TypeAny // 不可机读 → 仅存在性
	}
	return d
}

// unquote 去成对引号（声明内嵌枚举常带引号，如 'vault:|env:|keychain:'）。
func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0] {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

// objectBody 取 "{…}" 形声明里首个配平的对象体（不含外壳花括号）：
// 深度计数到匹配闭括号为止——后续段（如 "[]{a}, c" 的 ", c"）不卷入对象体。
func objectBody(s string) string {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[1:i]
			}
		}
	}
	// 不配平（截断声明）=退化整段（与旧 TrimSuffix 口径一致，不臆测）。
	return strings.TrimSuffix(strings.TrimPrefix(s, "{"), "}")
}

// stripParens 去括注（"(=true)"、"（默认 pause）"等散文注解）。
func stripParens(s string) string {
	for {
		l, r := strings.IndexAny(s, "(（"), strings.IndexAny(s, ")）")
		if l < 0 || r < l {
			return strings.TrimSpace(s)
		}
		s = strings.TrimSpace(s[:l] + s[r+1:])
	}
}

// enumParts 尝试把标量声明判为枚举；不可机读（段含空白/=/冒号等）返回 nil。
func enumParts(s string) []string {
	parts := strings.Split(s, "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = unquote(p)
		if p == "" || p == "…" || p == "..." {
			continue
		}
		if !enumTokenRe.MatchString(p) {
			return nil
		}
		out = append(out, p)
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// parseFields 解析内联对象字段（"kinds: []string, scopes: []string"）。
// 深度感知切分（嵌套 {}/[] 内的逗号不切）；裸键=仅存在性；并集词键名跳过。
func parseFields(s string) map[string]Field {
	out := map[string]Field{}
	for _, part := range splitTop(s, ',', '{', '}', '[', ']') {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, decl := part, ""
		if i := indexTop(part, ':', '{', '}', '[', ']'); i >= 0 {
			key, decl = strings.TrimSpace(part[:i]), strings.TrimSpace(part[i+1:])
		}
		// Existing declarations use both "key?: T" and "key: ?T".
		key = strings.TrimSuffix(unquote(key), "?")
		if !fieldNameRe.MatchString(key) {
			continue // httpGet|tcp|version 等并集词/散文键：不可机读，跳过
		}
		out[key] = ParseString(decl)
	}
	return out
}

// splitTop 按 sep 切分，深度感知（openers/closers 配对内的 sep 不切）。
func splitTop(s string, sep byte, pairs ...byte) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case containsByte(pairs, c, true):
			depth++
		case containsByte(pairs, c, false):
			if depth > 0 {
				depth--
			}
		case c == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

// indexTop 首个深度 0 处的 sep 下标；无则 -1。
func indexTop(s string, sep byte, pairs ...byte) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case containsByte(pairs, c, true):
			depth++
		case containsByte(pairs, c, false):
			if depth > 0 {
				depth--
			}
		case c == sep && depth == 0:
			return i
		}
	}
	return -1
}

func containsByte(pairs []byte, c byte, open bool) bool {
	for i := 0; i < len(pairs); i += 2 {
		if open && pairs[i] == c {
			return true
		}
		if !open && i+1 < len(pairs) && pairs[i+1] == c {
			return true
		}
	}
	return false
}
