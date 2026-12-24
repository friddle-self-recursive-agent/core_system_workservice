// Package usageplugin —— devops usage 追踪 plugin（issue #202）的最小运行面。
//
// 定位：devops scope 内的小 plugin，消费既有产物（developer-system 作业列表、run
// history[].sessionId），经 connectops-magpie 的只读三 op 展示 session 统计深链。
// 「可开启可关闭、缺省关」是本包第一纪律：关=零 usage 卡 + 零 magpie 出网（V1），
// 开关的权威声明在 ServiceDesc pages[] devops-usage（core_design 已 apply，defaultOn:false），
// 本包持有其运行期镜像门（Plugin.enabled 缺省 false），保持零新机制。
//
// 边界（issue 红线）：不进 core_system、builtin-developer-system 零改动；token 值永不落
// 本系统账本——只引用 secret:llm/magpie-key 引用式凭据（#402 律五收口：真实值住部署侧
// secretstore），零明文、零探测请求。ConnectorOps
// 声明终稿的权威源在 core_system_instance runtime/usage-plugin.md，随迁至小概念仓
// connectops-magpie objects/；此处常量=运行面 scheme 准入校验用的逐字镜像，不另立真相。
package usageplugin

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const (
	// PageID 开关页 id（ServiceDesc pages[] 条目；defaultOn:false）。
	PageID = "devops-usage"
	// ConnectorName magpie 网关只读连接器名（workservice=magpie）。
	ConnectorName = "connectops-magpie"
	// ProviderName 复用既有 Provider（baseUrl 指向 magpie 网关）。
	ProviderName = "openai-default"
	// BaseURL 网关基址（只出现在声明面；运行面只读，不探测）。
	BaseURL = "https://magpie.tools.<yicoson-domain>"
	// TokenRef 凭据引用式取值（issue #402 律五残留收口）：secret:<name> 前缀语义，
	// 真实值住部署侧 secretstore（core-secrets.db，llm/magpie-key 在账）；运行时经
	// connectors.ResolveSecret 还原，值永不落本系统账本/声明面/env。同一前缀闸与
	// repository.CheckCredentialSource（credential.go）同源。
	TokenRef = "secret:llm/magpie-key"
	// LegacyTokenEnv 迁移前裸 env 键名（仅对账告警用——启动对账发现 env 残留同名键=告警，
	// 提示运维按 docs/secret-ref-migration.md 清理；声明面已不再引用它）。
	LegacyTokenEnv = "MAGPIE_GATEWAY_KEY"
)

// Ops 只读 op（顺序与声明终稿一致；ConnectorOps 详情运行面 tab 按此逐个可读，V4）。
// Ops 只读 op 集（issue #214 扩 session-summary——Interface session-stats/v1 契约 op；
// implements=Interface/builtin/connector/session-stats，与 objects/ 仓 yaml 逐字镜像同源）。
var Implements = []string{"Interface/builtin/connector/session-stats"}

var Ops = []string{"session-list", "session-get", "session-usage", "session-summary"}

// Decl 声明终稿镜像（与 core_system_instance runtime/usage-plugin.md §1 逐字对齐）。
// 声明面零明文：只有 tokenEnv 键名，没有 token 值；Apply 走 doc 通道不发探测请求。
const Decl = `# ConnectorOps connectops-magpie —— magpie 网关 session 统计只读挂载（devops usage plugin 专用）
apiVersion: core/v1
kind: ConnectorOps
metadata:
  name: connectops-magpie
  scope: global
spec:
  workservice: magpie
  workflow: builtin-devops-core
  mode: http
  trustLevel: trusted
  provider: openai-default
  implements: [Interface/builtin/connector/session-stats]
  ops: [session-list, session-get, session-usage, session-summary]
  config:
    baseUrl: https://magpie.tools.<yicoson-domain>
    tokenRef: secret:llm/magpie-key
`

// declaration 声明终稿的结构化投影（只用于准入校验，不参与业务读面）。
type declaration struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name  string `yaml:"name"`
		Scope string `yaml:"scope"`
	} `yaml:"metadata"`
	Spec struct {
		Workservice string   `yaml:"workservice"`
		Workflow    string   `yaml:"workflow"`
		Mode        string   `yaml:"mode"`
		TrustLevel  string   `yaml:"trustLevel"`
		Provider    string   `yaml:"provider"`
		Implements  []string `yaml:"implements"`
		Ops         []string `yaml:"ops"`
		Config      struct {
			BaseURL  string `yaml:"baseUrl"`
			TokenRef string `yaml:"tokenRef"`
		} `yaml:"config"`
	} `yaml:"spec"`
}

// ValidateDeclaration scheme 准入：解析终稿并逐项核对红线（V4/V5）。
// 凭据来源复用 repository.CheckCredentialSource 同一闸门：ConnectorOps 本身无 Provider
// 凭据字段，按其语义构造等价 Provider 形态的 spec.auth.secret.source=env:MAGPIE_GATEWAY_KEY
// 过闸——证明「引用式取值、零明文」而非新造判定。返回值=解析后的声明结构。
func ValidateDeclaration() (declaration, error) {
	var d declaration
	if err := yaml.Unmarshal([]byte(Decl), &d); err != nil {
		return d, fmt.Errorf("usageplugin: 声明终稿不可解析: %w", err)
	}
	if d.APIVersion != "core/v1" || d.Kind != schemelib.KindConnectorOps {
		return d, fmt.Errorf("usageplugin: apiVersion/kind 须 core/v1/ConnectorOps，得 %q/%q", d.APIVersion, d.Kind)
	}
	if d.Metadata.Name != ConnectorName || d.Metadata.Scope != "global" {
		return d, fmt.Errorf("usageplugin: metadata name/scope 须 %s/global，得 %q/%q", ConnectorName, d.Metadata.Name, d.Metadata.Scope)
	}
	if d.Spec.Workservice != "magpie" || d.Spec.Workflow != "builtin-devops-core" {
		return d, fmt.Errorf("usageplugin: workservice/workflow 须 magpie/builtin-devops-core，得 %q/%q", d.Spec.Workservice, d.Spec.Workflow)
	}
	if d.Spec.Mode != "http" || d.Spec.TrustLevel != "trusted" {
		return d, fmt.Errorf("usageplugin: mode/trustLevel 须 http/trusted，得 %q/%q", d.Spec.Mode, d.Spec.TrustLevel)
	}
	// #214：implements 须恰为 session-stats 契约（OpsInterface 实现标注镜像）。
	if len(d.Spec.Implements) != len(Implements) || d.Spec.Implements[0] != Implements[0] {
		return d, fmt.Errorf("usageplugin: implements 须 %v，得 %v", Implements, d.Spec.Implements)
	}
	if d.Spec.Provider != ProviderName {
		return d, fmt.Errorf("usageplugin: provider 须 %s，得 %q", ProviderName, d.Spec.Provider)
	}
	if len(d.Spec.Ops) != len(Ops) {
		return d, fmt.Errorf("usageplugin: ops 须只读 op %v，得 %v", Ops, d.Spec.Ops)
	}
	for i := range Ops {
		if d.Spec.Ops[i] != Ops[i] {
			return d, fmt.Errorf("usageplugin: ops 须只读 op %v（顺序一致），得 %v", Ops, d.Spec.Ops)
		}
	}
	if d.Spec.Config.BaseURL != BaseURL {
		return d, fmt.Errorf("usageplugin: baseUrl 须 %s，得 %q", BaseURL, d.Spec.Config.BaseURL)
	}
	if err := validateTokenRef(d.Spec.Config.TokenRef); err != nil {
		return d, err
	}
	// checkCredentialSource 绿：复用写面凭据闸的导出形（credential.go 同一前缀闸——
	// issue #402 改 secret: 引用式），证引用式取值、零明文过闸。
	credDoc := "spec:\n  auth:\n    secret:\n      source: " + d.Spec.Config.TokenRef + "\n"
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(credDoc), &node); err != nil || len(node.Content) == 0 {
		return d, fmt.Errorf("usageplugin: 凭据形态构造失败: %v", err)
	}
	if err := repository.CheckCredentialSource(schemelib.KindProvider, node.Content[0]); err != nil {
		return d, fmt.Errorf("usageplugin: checkCredentialSource 未过闸: %w", err)
	}
	return d, nil
}

// validateTokenRef 凭据引用式形态（issue #402）：非空、secret:<name> 前缀（部署侧
// secretstore 权威运行时面），不含明文赋值等号、不含裸 env 键名残留——零明文红线。
// env:/vault:/keychain: 引用虽过 CheckCredentialSource 通用闸，但本声明面单源口径
// 只认 secret:（vault:/keychain: 现实现 declared-deferred；env: 即律五双轨残留源头）。
func validateTokenRef(v string) error {
	s := strings.TrimSpace(v)
	if s == "" {
		return fmt.Errorf("usageplugin: tokenRef 缺席（凭据须 secret:<name> 引用式，零明文）")
	}
	name, ok := strings.CutPrefix(s, "secret:")
	if !ok || name == "" {
		return fmt.Errorf("usageplugin: tokenRef 须 secret:<name> 引用式，得 %q", v)
	}
	if strings.ContainsAny(name, "=\n ") {
		return fmt.Errorf("usageplugin: tokenRef 名段含非法字符（明文嫌疑）: %q", v)
	}
	return nil
}
