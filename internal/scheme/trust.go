// trust.go —— BUG-014 外部内容可信度形态的机读投影（scheme adapter 层）。
//
// 设计基线：core_design/concepts/provider.md 规则 9 / connector.md 规则 10 /
// workflow.md 规则 21；core/scheme.yaml 的 Provider/ConnectorOps `spec.trustLevel`
// 与 Workflow `spec.trustGate` 声明。本文件只做「声明→内存 typed 投影」，不改
// scheme.yaml（全局禁改），也不碰对象入库——校验沿用 scheme/validate.go 的
// 通用 spec 准入（声明里已带 `?trusted|external` / `?{enabled,mode,onReject}`，
// 出现即校验枚举，未知字段照 scheme 演进语义放行）。
package scheme

import (
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 外部/内部可信度形态（provider.md 规则 9 / connector.md 规则 10）。
const (
	TrustLevelTrusted  = schemelib.ProviderSpecTrustLevelTrusted  // 内部系统（builtin 内部连接器显式声明）
	TrustLevelExternal = schemelib.ProviderSpecTrustLevelExternal // 外部第三方 API / SCM / Webhook / 公网抓取
)

// EffectiveTrustLevel 从对象 spec 解析可信度；缺省与非法词一律 external（防呆：
// 不知道是否可信就当不可信，宁可多过闸不可漏过闸）。注意 scheme.yaml 的声明
// `?trusted|external (=trusted)` 是 **UI 缺省显示值**；执行面按本函数取更保守
// 的口径——这是 BUG-014「缺省 external 防呆」的落点，不是声明冲突。
func EffectiveTrustLevel(spec map[string]any) string {
	if v, ok := spec[schemelib.ProviderFieldTrustLevel].(string); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case TrustLevelTrusted:
			return TrustLevelTrusted
		case TrustLevelExternal:
			return TrustLevelExternal
		}
	}
	return TrustLevelExternal
}

// builtinInternalConnectors 随引擎编译的内部连接器（connectors/ 包 init 自注册，
// R-ENG-3 builtin 特例）。这些连接器不经过外部第三方系统，显式视为 trusted；
// 对象级 `spec.trustLevel: external` 仍可覆盖（防呆优先级：显式声明 > 代码内建清单）。
var builtinInternalConnectors = map[string]bool{
	"gitfs": true, "dsh": true, "codeaudit": true, "deployhealth": true, "docsdocs": true,
}

// IsBuiltinInternalConnector 是否为随引擎编译的内部连接器。
func IsBuiltinInternalConnector(name string) bool {
	return builtinInternalConnectors[strings.TrimSpace(name)]
}

// EffectiveConnectorTrustLevel 连接器可信度解析：对象显式声明优先；缺席时 builtin
// 内部连接器=trusted，其余（含 connectops-gh 等外部仓实现）=external 防呆。
func EffectiveConnectorTrustLevel(spec map[string]any, name string) string {
	if spec != nil {
		if v, ok := spec[schemelib.ConnectorOpsFieldTrustLevel].(string); ok {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case TrustLevelTrusted:
				return TrustLevelTrusted
			case TrustLevelExternal:
				return TrustLevelExternal
			}
		}
	}
	if IsBuiltinInternalConnector(name) {
		return TrustLevelTrusted
	}
	return TrustLevelExternal
}

// TrustGatePolicy Workflow spec.trustGate 的 typed 投影（workflow.md 规则 21）。
// 兼容两种形态：设计文档/scheme.yaml 的 {enabled, mode, verifierRef, onReject}
// 与本批实施要点追加的 {mode: code|agent, skipFor: []ref}。
type TrustGatePolicy struct {
	Enabled     bool     `json:"enabled"`               // 显式 true 才点亮——未声明
	Mode        string   `json:"mode"`                  // code|agent|both（缺省 code：至少机械过闸）
	VerifierRef string   `json:"verifierRef,omitempty"` // agent 模式的检验 agent / code 模式的审核器 ref
	OnReject    string   `json:"onReject,omitempty"`    // block|ask|sanitize（缺省 sanitize）
	SkipFor     []string `json:"skipFor,omitempty"`     // 免闸引用（trusted 内部源/ref 白名单）
}

// NormalizeTrustGateMode 归一化 mode；缺省与非法词收敛到 code（机械闸永不缺席）。
func NormalizeTrustGateMode(mode string) string {
	value := schemelib.WorkflowSpecTrustGateMode(strings.ToLower(strings.TrimSpace(mode)))
	if value.Valid() {
		return string(value)
	}
	return schemelib.WorkflowSpecTrustGateModeCode
}

// NormalizeTrustGateOnReject 归一化拒绝处置；缺省 sanitize（消毒后放行，
// 不因外部噪声阻断整条 workflow；显式 block/ask 按声明走）。
func NormalizeTrustGateOnReject(v string) string {
	value := schemelib.WorkflowSpecTrustGateOnReject(strings.ToLower(strings.TrimSpace(v)))
	if value.Valid() {
		return string(value)
	}
	return schemelib.WorkflowSpecTrustGateOnRejectSanitize
}

// asStringMap 把 YAML 解码常见的 map[string]any / map[any]any 统一成字符串键映射。
func asStringMap(v any) map[string]any {
	switch m := v.(type) {
	case map[string]any:
		return m
	case map[any]any:
		out := make(map[string]any, len(m))
		for k, val := range m {
			if s, ok := k.(string); ok {
				out[s] = val
			}
		}
		return out
	default:
		return nil
	}
}

// asStringList 把 []string / []any 统一成字符串切片。
func asStringList(v any) []string {
	switch l := v.(type) {
	case []string:
		out := make([]string, 0, len(l))
		for _, s := range l {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(l))
		for _, item := range l {
			if s, ok := item.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	default:
		return nil
	}
}

// ParseTrustGatePolicy 解析 workflow spec.trustGate。
// ok=false 表示未声明或形状损坏——调用方按「无闸门」处理（零翻转），不把空声明
// 谎称点亮；一旦 enabled=true，mode/onReject 走保守缺省，空洞也不会让闸失效。
func ParseTrustGatePolicy(raw any) (TrustGatePolicy, bool) {
	m := asStringMap(raw)
	if m == nil {
		return TrustGatePolicy{}, false
	}
	enabled, _ := m[schemelib.WorkflowSpecTrustGateFieldEnabled].(bool)
	if !enabled {
		// mode 直接写在 trustGate 下而省略 enabled 时视为显式点亮（实施要点形态）。
		if _, hasMode := m[schemelib.WorkflowSpecTrustGateFieldMode]; hasMode {
			enabled = true
		}
	}
	if !enabled {
		return TrustGatePolicy{}, false
	}
	p := TrustGatePolicy{
		Enabled:     true,
		Mode:        NormalizeTrustGateMode(stringValue(m[schemelib.WorkflowSpecTrustGateFieldMode])),
		VerifierRef: strings.TrimSpace(stringValue(m[schemelib.WorkflowSpecTrustGateFieldVerifierRef])),
		OnReject:    NormalizeTrustGateOnReject(stringValue(m[schemelib.WorkflowSpecTrustGateFieldOnReject])),
		SkipFor:     asStringList(m[schemelib.WorkflowSpecTrustGateFieldSkipFor]),
	}
	return p, true
}

// TrustGateAdapter 读取 spec.runtime.workflows.adapters.trustGate（Scheme Adapter 层
// 的默认闸声明——workflow 对象未显式声明时的兜底形态；当前 scheme.yaml 未注册该行，
// 对象级 trustGate 仍是唯一生效源，本入口为声明面补齐后的零代码接线点）。
func (s *Scheme) TrustGateAdapter() (TrustGatePolicy, bool) {
	raw := s.WorkflowAdapters()
	if raw == nil {
		return TrustGatePolicy{}, false
	}
	return ParseTrustGatePolicy(raw[schemelib.WorkflowFieldTrustGate])
}

// WorkflowTrustGate 从整个 spec map 取 trustGate（便捷入口；装配层读对象 spec 后直调）。
func WorkflowTrustGate(spec map[string]any) (TrustGatePolicy, bool) {
	if spec == nil {
		return TrustGatePolicy{}, false
	}
	return ParseTrustGatePolicy(spec[schemelib.WorkflowFieldTrustGate])
}

func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
