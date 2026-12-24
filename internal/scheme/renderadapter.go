// renderadapter.go —— builtin RenderAdapter kind 的 spec 形态校验（issue #394）。
//
// RenderAdapter 走既有 Kind 注册闸（core/scheme.yaml / Scheme 对象声明即注册，未注册即
// 400 形态闸——concepts/core.md）；本文件只补 kind 专属 spec 的形态枚举校验：
//
//	match.kinds 非空；input ∈ object-yaml|doc-raw|file-dir|event-stream；
//	output.formats ⊆ structured-tree|markdown|html|png-gallery|metrics-diff；
//	diff ∈ ""|none|field|verdict；assets[].uri 前缀 ∈ file://|obj://|doc://（file:// 须带根）；entry 非空。
//
// 声明对象与既有对象面同口径落 docs DB（apply 闸→Lookup 命中本 kind→本校验形态闸）。
package scheme

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// RenderAdapter spec 词表（issue #394 裁决形态；与 /v1/render/adapters 投影同词）。
const (
	RenderAdapterKind = schemelib.KindRenderAdapter

	RADiffNone    = "none"
	RADiffField   = "field"
	RADiffVerdict = "verdict"
)

var (
	raAllowedInputs  = []string{"object-yaml", "doc-raw", "file-dir", "event-stream"}
	raAllowedOutputs = []string{"structured-tree", "markdown", "html", "png-gallery", "metrics-diff"}
	raAllowedDiff    = []string{"", RADiffNone, RADiffField, RADiffVerdict}
	raAllowedURI     = []string{"file://", "obj://", "doc://"}
)

// ValidateRenderAdapterSpec RenderAdapter spec 形态闸（map 形态=入库对象的 spec 区）。
// 声明面形态（scheme.yaml 的 "!{...}" 字符串行）不经此闸——那由启动自检的 kind 结构检查兜住。
func ValidateRenderAdapterSpec(spec map[string]any) error {
	if spec == nil {
		return fmt.Errorf("scheme: RenderAdapter spec 缺席")
	}
	// match.kinds 非空
	match, _ := spec[schemelib.RenderAdapterFieldMatch].(map[string]any)
	kinds := wordList(match["kinds"])
	if len(kinds) == 0 {
		return fmt.Errorf("scheme: RenderAdapter spec.match.kinds 不能为空")
	}
	// input 形态
	if in := strings.TrimSpace(word(spec[schemelib.RenderAdapterFieldInput])); in != "" && !containsWord(raAllowedInputs, in) {
		return fmt.Errorf("scheme: RenderAdapter spec.input %q 不在词表 %v", in, raAllowedInputs)
	}
	// output.formats 形态
	outMap, _ := spec[schemelib.RenderAdapterFieldOutput].(map[string]any)
	formats := wordList(outMap["formats"])
	if len(formats) == 0 {
		return fmt.Errorf("scheme: RenderAdapter spec.output.formats 不能为空")
	}
	for _, f := range formats {
		if !containsWord(raAllowedOutputs, f) {
			return fmt.Errorf("scheme: RenderAdapter spec.output.formats %q 不在词表 %v", f, raAllowedOutputs)
		}
	}
	// diff 形态（against 规则为自由形态：上一版 run 锚规则由 renderer 实现解释）
	if d := strings.TrimSpace(word(spec[schemelib.RenderAdapterFieldDiff])); !containsWord(raAllowedDiff, d) {
		return fmt.Errorf("scheme: RenderAdapter spec.diff %q 不在词表（none|field|verdict）", d)
	}
	// assets URI 形态（file:// 须带根——白名单根缺根=声明无效）
	if assets, ok := spec[schemelib.RenderAdapterFieldAssets].([]any); ok {
		for i, a := range assets {
			am, _ := a.(map[string]any)
			uri := strings.TrimSpace(word(am["uri"]))
			if uri == "" {
				continue
			}
			if !hasPrefixWord(raAllowedURI, uri) {
				return fmt.Errorf("scheme: RenderAdapter spec.assets[%d].uri %q 不在词表（file://|obj://|doc://）", i, uri)
			}
			if strings.HasPrefix(uri, "file://") && strings.TrimSpace(strings.TrimPrefix(uri, "file://")) == "" {
				if root := strings.TrimSpace(word(am["root"])); root == "" {
					return fmt.Errorf("scheme: RenderAdapter spec.assets[%d] file:// 形态须带白名单根（uri 内或 root 字段）", i)
				}
			}
		}
	}
	// entry 非空（renderer 注册锚）
	if strings.TrimSpace(word(spec[schemelib.RenderAdapterFieldEntry])) == "" {
		return fmt.Errorf("scheme: RenderAdapter spec.entry 缺席（renderer 注册名）")
	}
	return nil
}

func word(v any) string {
	s, _ := v.(string)
	return s
}

func wordList(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func containsWord(words []string, w string) bool {
	for _, x := range words {
		if x == w {
			return true
		}
	}
	return false
}

func hasPrefixWord(prefixes []string, s string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
