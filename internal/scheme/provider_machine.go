// provider_machine.go —— Provider type=machine 子类型声明面（issue #430 P1a，#426 设计精化①）。
//
// 口径（#426 「设计精化」段）：machine 不是新 kind——是 Provider 的 subtype。
//
//	kind: Provider
//	spec:
//	  type: machine                       # 子类型（与既有 kind 形态同位兼容：type|kind 任一）
//	  endpoint: ssh://friddle@10.10.32.77 # ssh 端点（首版探活=TCP 22 可达即 healthy）
//	  labels: {role: worker}
//	  auth: {secretRef: "secret:machine/b-token"}   # 引用式取值（credential 前缀闸同口径）
//	  daemon: {mode: pull, spool: 100MB}  # 可选（daemon 型才有；P1a 只声明不接线）
//
// 纪律：
//   - 子类型词表是**开放扩展点**（Provider.type 子类型注册表）：内置 machine|daemon，
//     插件可 RegisterProviderSubtype 注册新解析词；声明了未知子类型=fail-closed 拒绝
//     （形态可见——不猜、不静默放行）。
//   - auth.secretRef 只认引用式前缀（secret:/env:/vault:/keychain:——repository
//     credential 前缀闸同一集合）；明文=拒绝入库（provider.md 规则 2）。
//   - 失败域（#426 精化②）：无高可用，机器失联=其上 session/run 一律标 offline，
//     形态 machine-offline（终态词——诚实呈现，不带自动续跑魔法）。
//
// 本件只做声明→结构与形态准入（纯函数）；ssh 执行器、daemon、回传在 P1b/P2。
package scheme

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Provider 子类型形态（内置闭合集；开放注册见 RegisterProviderSubtype）。
const (
	ProviderSubtypeMachine = schemelib.ProviderSpecKindMachine
	ProviderSubtypeDaemon  = schemelib.ProviderSpecKindDaemon
	ProviderSubtypeProxy   = schemelib.ProviderSpecKindProxy
)

// The root Scheme owns built-in subtypes. Plugins may register more at startup.
var builtinProviderSubtypes = func() map[string]bool {
	types := map[string]bool{}
	for _, name := range schemelib.ProviderSpecKindValues() {
		types[string(name)] = true
	}
	return types
}()

// RegisterProviderSubtype 注册自定义 Provider 子类型词（P3 扩展点，#430 先声明面落地：
// scheme 准入对未知 type=fail-closed——只有注册过的词才可解析）。空名/重复=panic 免谈
// （注册发生在进程装配期，形态错误即开发错误）。
func RegisterProviderSubtype(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		panic("scheme: RegisterProviderSubtype 空词")
	}
	builtinProviderSubtypes[name] = true
}

// ProviderSubtypeKnown 子类型词是否已注册（内置+插件注册面）。
func ProviderSubtypeKnown(name string) bool {
	return builtinProviderSubtypes[strings.TrimSpace(name)]
}

// providerSubtypeOf 从 spec 取子类型词（type 与既有 kind 形态同位兼容——Provider spec
// 既有声明用 kind: llm|openai|…，#426 设计形态写 type: machine；两者任一非空即子类型声明，
// 双声明不一致=显式错误，不猜优先级）。
func providerSubtypeOf(spec map[string]any) (string, error) { return ProviderSubtypeOf(spec) }

// ProviderSubtypeOf 导出读面（apply 闸/读面投影共用——双声明不一致=错误形态）。
func ProviderSubtypeOf(spec map[string]any) (string, error) {
	str := func(k string) string {
		v, _ := spec[k].(string)
		return strings.TrimSpace(v)
	}
	return ProviderSubtype(str(schemelib.ProviderFieldType), str(schemelib.ProviderFieldKind))
}

// ProviderSubtype reconciles legacy kind with the current type field.
func ProviderSubtype(typ, kind string) (string, error) {
	typ, kind = strings.TrimSpace(typ), strings.TrimSpace(kind)
	switch {
	case typ != "" && kind != "" && typ != kind:
		return "", fmt.Errorf("Provider spec.type=%q 与 spec.kind=%q 双声明不一致——子类型词只能声明一处", typ, kind)
	case typ != "":
		return typ, nil
	case kind != "":
		return kind, nil
	}
	return "", nil
}

// MachineDaemonConfig Provider spec.daemon 可选配置投影（#426 精化①：daemon 型才有；
// P1a 只做声明解析，不接线 daemon 执行面）。
type MachineDaemonConfig struct {
	Mode  string `yaml:"mode" json:"mode"`   // pull|push（缺省形态校验见 ValidateProviderSubtypeSpec）
	Spool string `yaml:"spool" json:"spool"` // 容量词（100MB 等，透传消费侧解释）
}

// MachineAuthDecl Provider spec.auth 最小投影（只取 secretRef——引用式前缀闸判据）。
type MachineAuthDecl struct {
	SecretRef string `yaml:"secretRef" json:"secretRef"`
}

// ProviderMachineDecl Provider type=machine 文档的最小解析形态（#430 P1a 声明面）。
type ProviderMachineDecl struct {
	Subtype  string               `yaml:"-" json:"subtype"`         // machine | daemon | …（注册表闭合）
	Endpoint string               `yaml:"endpoint" json:"endpoint"` // ssh://[user@]host[:port]
	Labels   map[string]string    `yaml:"labels" json:"labels,omitempty"`
	Auth     MachineAuthDecl      `yaml:"auth" json:"auth,omitempty"`
	Daemon   *MachineDaemonConfig `yaml:"daemon" json:"daemon,omitempty"`
}

// ParseProviderMachineDecl Provider 文档原文 → machine 型声明投影。
// 返回 ok=false 的情形：非 Provider 文档 / 未声明子类型 / 非 machine|daemon 形态
func ParseProviderMachineDecl(content []byte) (ProviderMachineDecl, bool) {
	spec := SpecOfYAMLDoc(content)
	if spec == nil {
		return ProviderMachineDecl{}, false
	}
	sub, err := providerSubtypeOf(spec)
	if err != nil || (sub != ProviderSubtypeMachine && sub != ProviderSubtypeDaemon) {
		return ProviderMachineDecl{}, false
	}
	var decl ProviderMachineDecl
	if err := decodeSpecSubset(spec, &decl); err != nil {
		return ProviderMachineDecl{}, false
	}
	decl.Subtype = sub
	return decl, true
}

// ValidateProviderSubtypeSpec Provider 子类型形态准入（写路径闸——未知 type fail-closed；
// machine 型 endpoint/secretRef 形态在此闸）。spec 为文档 spec 段；纯函数。
func ValidateProviderSubtypeSpec(spec map[string]any) error {
	if spec == nil {
		return nil
	}
	sub, err := providerSubtypeOf(spec)
	if err != nil {
		return err
	}
	if sub == "" {
		return nil // 未声明子类型=既有 LLM/账号包形态，零翻转
	}
	if !ProviderSubtypeKnown(sub) {
		return fmt.Errorf("Provider 子类型 type=%q 不在注册表（内置 machine|daemon；自定义子类型须 RegisterProviderSubtype 注册后可解析——未知 type fail-closed，形态可见拒绝）", sub)
	}
	if sub == ProviderSubtypeProxy {
		endpoint, _ := spec[schemelib.ProviderFieldEndpoint].(string)
		return ValidateProxyEndpoint(endpoint)
	}
	if sub != ProviderSubtypeMachine {
		return nil // daemon 型的 daemon 段接线在 P1b；声明形态此处已过注册表闸
	}
	decl, err := decodeSpecSubsetErr(spec)
	if err != nil {
		return fmt.Errorf("Provider spec.machine 段不可解析: %w", err)
	}
	if _, err := ParseSSHEndpoint(decl.Endpoint); err != nil {
		return fmt.Errorf("Provider type=machine 的 endpoint=%q 不合法: %v（形态 ssh://[user@]host[:port]）", decl.Endpoint, err)
	}
	if ref := strings.TrimSpace(decl.Auth.SecretRef); ref != "" && !isReferenceFormSource(ref) {
		return fmt.Errorf("Provider type=machine 的 auth.secretRef=%q 须为引用式取值（secret:/env:/vault:/keychain: 前缀——明文凭据拒绝入库，provider.md 规则 2）", ref)
	}
	if decl.Daemon != nil {
		if m := strings.TrimSpace(decl.Daemon.Mode); m != "" && m != "pull" && m != "push" {
			return fmt.Errorf("Provider type=machine 的 daemon.mode=%q 不在形态 [pull|push]", m)
		}
	}
	return nil
}

// ───────────────────────── ssh 端点形态 ─────────────────────────

// SSHEndpoint ssh:// 端点投影。
type SSHEndpoint struct {
	User string // 缺省=空（探活面不猜用户——TCP 22 连通即可）
	Host string
	Port int // 缺省 22
}

// ParseSSHEndpoint 解析 ssh://[user@]host[:port]（端口缺省 22；非 ssh: scheme/空 host=错误）。
func ParseSSHEndpoint(endpoint string) (SSHEndpoint, error) {
	e := strings.TrimSpace(endpoint)
	if !strings.HasPrefix(e, "ssh://") {
		return SSHEndpoint{}, fmt.Errorf("端点须为 ssh:// 形态，got %q", endpoint)
	}
	rest := strings.TrimPrefix(e, "ssh://")
	user := ""
	if i := strings.Index(rest, "@"); i >= 0 {
		user, rest = rest[:i], rest[i+1:]
	}
	host := rest
	port := 22
	if i := strings.LastIndex(rest, ":"); i >= 0 {
		p := strings.TrimSpace(rest[i+1:])
		host = rest[:i]
		n := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				return SSHEndpoint{}, fmt.Errorf("端口段 %q 非数字", p)
			}
			n = n*10 + int(c-'0')
		}
		if n <= 0 || n > 65535 {
			return SSHEndpoint{}, fmt.Errorf("端口 %d 超界", n)
		}
		port = n
	}
	host = strings.TrimSuffix(strings.TrimSpace(host), "/")
	if host == "" {
		return SSHEndpoint{}, fmt.Errorf("缺 host 段")
	}
	return SSHEndpoint{User: strings.TrimSpace(user), Host: host, Port: port}, nil
}

// ProbeSSH ssh 连通探活（#430 首版：TCP 端口可达即 healthy；auth 命中在后续——
// 已登录）。dial 可注入（测试用 nil 缺省 net.DialTimeout）。返回 nil=healthy。
func ProbeSSH(endpoint string, timeout time.Duration, dial func(network, addr string, t time.Duration) (net.Conn, error)) error {
	ep, err := ParseSSHEndpoint(endpoint)
	if err != nil {
		return err
	}
	if dial == nil {
		dial = net.DialTimeout
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	addr := net.JoinHostPort(ep.Host, fmt.Sprintf("%d", ep.Port))
	conn, err := dial("tcp", addr, timeout)
	if err != nil {
		return fmt.Errorf("ssh 探活 %s 不通: %v", addr, err)
	}
	conn.Close()
	return nil
}

// ───────────────────────── remote 引用字段 ─────────────────────────

// RemoteRef 安装面/ConnectOps/agent 节点声明的 remote 引用（#430 P1a 形态②）：
//
//	remote: {provider: <machine provider name>}
//
// 指向的 Provider 必须**存在且 type=machine**——否则形态可见拒绝（不猜指向）。
type RemoteRef struct {
	Provider string `yaml:"provider" json:"provider"`
}

// RemoteRefsOfSpec 从 spec 解析 remote 引用（map 单引用与 []map 多引用两形态；
// 缺省/形不合规=空集，形态错误归 ValidateRemoteRefs 形态闸面）。
func RemoteRefsOfSpec(spec map[string]any) []RemoteRef {
	if spec == nil {
		return nil
	}
	raw, ok := spec[schemelib.ProviderFieldRemote]
	if !ok || raw == nil {
		return nil
	}
	appendRef := func(m map[string]any) *RemoteRef {
		r := RemoteRef{}
		if p, ok := m[schemelib.ProviderSpecRemoteFieldProvider].(string); ok && strings.TrimSpace(p) != "" {
			r.Provider = strings.TrimSpace(p)
			return &r
		}
		return nil
	}
	switch v := raw.(type) {
	case map[string]any:
		if r := appendRef(v); r != nil {
			return []RemoteRef{*r}
		}
	case []any:
		var out []RemoteRef
		for _, it := range v {
			if m, ok := it.(map[string]any); ok {
				if r := appendRef(m); r != nil {
					out = append(out, *r)
				}
			}
		}
		return out
	}
	return nil
}

// MachineProviderLookup remote 引用解析面（装配层注入——Provider 对象读面投影）：
// name → (子类型词, 在册与否)。nil=解析器缺席（探活/校验面只提示不误杀）。
type MachineProviderLookup func(name string) (subtype string, ok bool)

// ValidateRemoteRefs remote 引用形态+语义准入（#430 形态②）：指向 Provider 存在且
// type=machine。lookup 缺席=只做形态（provider 非空），不误杀——存在性判定留给装配面。
func ValidateRemoteRefs(refs []RemoteRef, lookup MachineProviderLookup) error {
	var errs []string
	for i, r := range refs {
		if strings.TrimSpace(r.Provider) == "" {
			errs = append(errs, fmt.Sprintf("remote[%d] 缺 provider（形态 remote: {provider: <machine provider name>}）", i))
			continue
		}
		if lookup == nil {
			continue
		}
		sub, ok := lookup(r.Provider)
		if !ok {
			errs = append(errs, fmt.Sprintf("remote[%d] 指向的 Provider %q 不在册——先声明 Provider 对象再引用", i, r.Provider))
			continue
		}
		if sub != ProviderSubtypeMachine {
			errs = append(errs, fmt.Sprintf("remote[%d] 指向的 Provider %q type=%q 不是 machine——remote 引用只接受 machine 子类型", i, r.Provider, sub))
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("remote 引用不合法（%d 项）：%s", len(errs), strings.Join(errs, "；"))
}

// ───────────────────────── 失败域形态：machine-offline ─────────────────────────

// FailureMachineOffline machine 失联失败域形态（#426 精化②：无高可用，失联=offline——
// 明确终态或可见挂起，**无自动续跑**；daemon 重连=重新注册，续跑由人/工作流显式决定）。
const FailureMachineOffline = "machine-offline"

// MachineOfflineMark session/run 的 machine-offline 标注（留痕形态——写进 rt_run_records
// SpecJSON 侧车键 machineOffline / session 标注字段；读面 projectRunSpecSidecar 同键投影）。
type MachineOfflineMark struct {
	WordForm string `json:"wordForm"`           // 恒 machine-offline（留痕形态锚）
	Machine  string `json:"machine"`            // machine Provider 名（标注必填——offline 必带 machine 标）
	Endpoint string `json:"endpoint,omitempty"` // 失联端点（ssh://…——对账探活面）
	Provider string `json:"provider,omitempty"` // 引用它的 Provider 名（=Machine 时省）
	Since    string `json:"since,omitempty"`    // RFC3339 失联判定时刻
	Detail   string `json:"detail,omitempty"`   // 判定原因（探活错误词——不编造）
}

// NewMachineOfflineMark 构造 offline 标注（WordForm 恒定形态，machine 必填——无 machine
// 标的 offline 是假形态，拒绝构造）。
func NewMachineOfflineMark(machine, endpoint, since, detail string) (MachineOfflineMark, error) {
	machine = strings.TrimSpace(machine)
	if machine == "" {
		return MachineOfflineMark{}, fmt.Errorf("machine-offline 标注缺 machine 名——offline 必带 machine 标（形态 %q）", FailureMachineOffline)
	}
	return MachineOfflineMark{
		WordForm: FailureMachineOffline,
		Machine:  machine,
		Endpoint: strings.TrimSpace(endpoint),
		Since:    strings.TrimSpace(since),
		Detail:   strings.TrimSpace(detail),
	}, nil
}

// ───────────────────────── YAML 投影工具 ─────────────────────────

// SpecOfYAMLDoc 文档原文 spec 段（纯 YAML；解析失败/无 spec=nil）。
func SpecOfYAMLDoc(content []byte) map[string]any {
	var doc map[string]any
	if err := yamlUnmarshal(content, &doc); err != nil {
		return nil
	}
	sp, _ := doc[schemelib.EnvelopeFieldSpec].(map[string]any)
	return sp
}

func yamlUnmarshal(raw []byte, out any) error { return yaml.Unmarshal(raw, out) }

func yamlMarshal(v any) ([]byte, error) { return yaml.Marshal(v) }
func decodeSpecSubset(spec map[string]any, out any) error {
	raw, err := yamlMarshal(spec)
	if err != nil {
		return err
	}
	return yamlUnmarshal(raw, out)
}

// decodeSpecSubsetErr 同 decodeSpecSubset（保留错误形态——准入面用，不吞错）。
func decodeSpecSubsetErr(spec map[string]any) (ProviderMachineDecl, error) {
	var decl ProviderMachineDecl
	raw, err := yamlMarshal(spec)
	if err != nil {
		return ProviderMachineDecl{}, err
	}
	if err := yamlUnmarshal(raw, &decl); err != nil {
		return ProviderMachineDecl{}, err
	}
	return decl, nil
}
