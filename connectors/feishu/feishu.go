// Package feishu —— connectops-feishu：飞书工具调用域 OpsConnector（2026-12-04）。
//
// 定位：把飞书通知从「理论上有连接器」落成可用实现——同一 op 语义、两个传输通道
// （connector.md 规则 11）：
//   - cli  模式：本机 lark-cli 命令行（cmd/lark-cli；core_agent 默认）；
//   - http 模式：进程内直连飞书 OpenAPI（部署侧 k8s/无本机 CLI 时）。
//
// op 集：contact-resolve（邮箱/手机/姓名 → open_id）、notify-send（文本消息）、user-bind
// （用户飞书账号绑定写回 User 对象）。凭据只认引用式来源（provider.md 规则 2/6）：
// 声明面写 secret:feishu/app-id|app-secret，运行时值经 SecretStore/env 解析，永不入日志。
//
// 依赖方向：本包 → connectors 契约层 + 标准库；不 import 任何连接器仓。
package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

// TypeName 注册名（=ConnectorOps 对象名 connectops-feishu）。
const TypeName = "connectops-feishu"

// Version 实现版本（只加不改）。
const Version = "v0.1.0"

// op 词汇（ConnectorOps spec.ops 同源）。
const (
	OpContactResolve = "contact-resolve"
	OpNotifySend     = "notify-send"
	OpUserBind       = "user-bind"
	OpProbe          = "probe" // Probe() 的 CLI 通道入口；不进 Ops()（非用户工具 op）
)

// 默认引用式来源（Provider/global/feishu 的既有账号包；真实值只存部署侧秘密库）。
const (
	DefaultAppIDRef     = "secret:feishu/app-id"
	DefaultAppSecretRef = "secret:feishu/app-secret"
	DefaultBinary       = "lark-cli"
	DefaultMode         = "cli"
)

// Config ConnectorOps spec.config 投影（声明值；凭据只留引用词）。
type Config struct {
	Mode          string   `json:"mode"`          // cli|http|both（缺省 cli；both=先 cli 失败回落 http? 不——both 由调用侧选，本实现按 cli）
	Binary        string   `json:"binary"`        // cli 通道可执行（缺省 lark-cli；PATH 或绝对路径）
	AppIDRef      string   `json:"appIdRef"`      // secret:feishu/app-id | env:FEISHU_APP_ID
	AppSecretRef  string   `json:"appSecretRef"`  // secret:feishu/app-secret | env:FEISHU_APP_SECRET
	SecretsDBRef  string   `json:"secretsDb"`     // 部署侧秘密库路径引用（env:CORE_SECRETS_DB；cli 子进程据此取值）
	DefaultTo     string   `json:"defaultTo"`     // 缺省接收方（env:FEISHU_NOTIFY_TO 或 open_id 字面值）
	DefaultToType string   `json:"defaultToType"` // 缺省接收方类型（open_id|user_id|union_id|email|chat_id）
	BaseURL       string   `json:"baseUrl"`       // http 模式入口（缺省 https://open.feishu.cn）
	CoredURL      string   `json:"coredUrl"`      // user-bind 写回入口（http://127.0.0.1:<port>）
	Timeout       int      `json:"timeout"`       // 秒（缺省 30）
	SubjectUser   string   `json:"subjectUser"`   // user-bind 写面主体（缺省 connectops-feishu）
	SubjectRoles  []string `json:"subjectRoles"`  // user-bind 写面角色（缺省 [role/global/admin]）
}

// Connector OpsConnector 实现（一个注册实例=一份声明配置）。
type Connector struct {
	mu    sync.Mutex
	cfg   Config
	store connectors.SecretStore
	hc    *http.Client
}

// init 契约层自注册（零配置=cli 模式；对象 spec.config 经 ApplyConfig 注入）。
func init() { connectors.RegisterOpsConnector(New(Config{})) }

// New 构建（无凭据安全：真实取值推迟到 Invoke/Probe）。
func New(cfg Config) *Connector {
	normalize(&cfg)
	return &Connector{cfg: cfg, hc: &http.Client{Timeout: time.Duration(cfg.Timeout) * time.Second}}
}

// normalize 缺省填平（New/ApplyConfig/CLI 共用单点）。
func normalize(cfg *Config) {
	if cfg.Mode == "" {
		cfg.Mode = DefaultMode
	}
	if cfg.Binary == "" {
		cfg.Binary = DefaultBinary
	}
	if cfg.AppIDRef == "" {
		cfg.AppIDRef = DefaultAppIDRef
	}
	if cfg.AppSecretRef == "" {
		cfg.AppSecretRef = DefaultAppSecretRef
	}
	if cfg.DefaultToType == "" {
		cfg.DefaultToType = "open_id"
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30
	}
	if cfg.SubjectUser == "" {
		cfg.SubjectUser = "connectops-feishu"
	}
	if len(cfg.SubjectRoles) == 0 {
		cfg.SubjectRoles = []string{"role/global/admin"}
	}
}

// SetSecretStore 注入部署侧秘密库（http 模式的 secret: 引用解析；cli 模式由子进程解析）。
func (c *Connector) SetSecretStore(s connectors.SecretStore) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store = s
}

// ApplyConfig 声明值注入（ConnectorOps spec.config；失败=显式缺口，不静默降级）。
func (c *Connector) ApplyConfig(raw []byte) error {
	var cfg Config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("connectops-feishu: config 不可解析: %w", err)
		}
	}
	normalize(&cfg)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = cfg
	c.hc = &http.Client{Timeout: time.Duration(cfg.Timeout) * time.Second}
	return nil
}

// ConfigSnapshot 声明面只读快照（诊断；零凭据值——只出引用词）。
func (c *Connector) ConfigSnapshot() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return map[string]any{
		"mode": c.cfg.Mode, "binary": c.cfg.Binary,
		"appIdRef": c.cfg.AppIDRef, "appSecretRef": c.cfg.AppSecretRef,
		"defaultTo": c.cfg.DefaultTo, "defaultToType": c.cfg.DefaultToType,
	}
}

// Type 连接器类型。
func (c *Connector) Type() string { return TypeName }

// Version 实现版本。
func (c *Connector) Version() string { return Version }

// Ops 声明的用户工具 op 集（⊆ ConnectorOps spec.ops）。
func (c *Connector) Ops() []string { return []string{OpContactResolve, OpNotifySend, OpUserBind} }

// Invoke 执行一次 op（cli=子进程信封；http=进程内直连）。
func (c *Connector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	if !connectors.HasOp(c, op) {
		return nil, fmt.Errorf("connectops-feishu: op %q 未声明（声明集=%v）", op, c.Ops())
	}
	c.mu.Lock()
	cfg, store := c.cfg, c.store
	c.mu.Unlock()
	if cfg.Mode == "cli" {
		return c.invokeCLI(ctx, cfg, op, params)
	}
	return c.invokeHTTP(ctx, cfg, store, op, params)
}

// invokeCLI 走 CLI 通道（<binary> <op> --payload-file -；信封协议 connectors.OpsEnvelope）。
// 声明值（凭据引用/秘密库/缺省接收方）随 payload 透传——子进程不需要猜部署配置。
func (c *Connector) invokeCLI(ctx context.Context, cfg Config, op string, params []byte) ([]byte, error) {
	var m map[string]any
	if len(params) > 0 {
		if err := json.Unmarshal(params, &m); err != nil {
			return nil, fmt.Errorf("connectops-feishu: params 非对象: %w", err)
		}
	}
	if m == nil {
		m = map[string]any{}
	}
	set := func(k, v string) {
		if v == "" {
			return
		}
		if _, has := m[k]; !has {
			m[k] = v
		}
	}
	set("appIdRef", cfg.AppIDRef)
	set("appSecretRef", cfg.AppSecretRef)
	set("secretsDb", cfg.SecretsDBRef)
	set("defaultTo", cfg.DefaultTo)
	set("defaultToType", cfg.DefaultToType)
	set("baseUrl", cfg.BaseURL)
	set("coredUrl", cfg.CoredURL)
	set("subjectUser", cfg.SubjectUser)
	if _, has := m["subjectRoles"]; !has && len(cfg.SubjectRoles) > 0 {
		m["subjectRoles"] = cfg.SubjectRoles
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("connectops-feishu: params 编码失败: %w", err)
	}
	ch := &connectors.CLIChannel{Binary: cfg.Binary, Timeout: time.Duration(cfg.Timeout) * time.Second}
	return ch.Invoke(ctx, op, raw)
}

// invokeHTTP 进程内直连（凭据在此解析；SecretStore 缺席时 secret: 引用显式失败）。
func (c *Connector) invokeHTTP(ctx context.Context, cfg Config, store connectors.SecretStore, op string, params []byte) ([]byte, error) {
	appID, err := connectors.ResolveSecret(cfg.AppIDRef, store, os.Getenv)
	if err != nil {
		return nil, fmt.Errorf("connectops-feishu: app_id 取值失败: %w", err)
	}
	appSecret, err := connectors.ResolveSecret(cfg.AppSecretRef, store, os.Getenv)
	if err != nil {
		return nil, fmt.Errorf("connectops-feishu: app_secret 取值失败: %w", err)
	}
	client := NewClient(appID, appSecret)
	client.BaseURL = cfg.BaseURL
	c.mu.Lock()
	if c.hc != nil {
		client.HTTP = c.hc
	}
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.Timeout)*time.Second)
	defer cancel()

	switch op {
	case OpContactResolve:
		var q ContactQuery
		if err := json.Unmarshal(params, &q); err != nil {
			return nil, fmt.Errorf("connectops-feishu: contact-resolve params 解析失败: %w", err)
		}
		acc, err := client.ContactResolve(ctx, q)
		if err != nil {
			return nil, err
		}
		return json.Marshal(acc)
	case OpNotifySend:
		var p NotifyParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("connectops-feishu: notify-send params 解析失败: %w", err)
		}
		to, err := resolveTarget(cfg, store, p)
		if err != nil {
			return nil, err
		}
		res, err := client.SendText(ctx, to, p.RenderText())
		if err != nil {
			return nil, err
		}
		return json.Marshal(res)
	case OpUserBind:
		var p BindParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("connectops-feishu: user-bind params 解析失败: %w", err)
		}
		return BindUser(ctx, client, cfg, p)
	default:
		return nil, fmt.Errorf("connectops-feishu: op %q 未实现", op)
	}
}

// NotifyParams notify-send 入参（text 优先；否则 subject+body 组合）。
type NotifyParams struct {
	To      Target `json:"to"`
	Text    string `json:"text,omitempty"`
	Subject string `json:"subject,omitempty"`
	Body    string `json:"body,omitempty"`
}

// RenderText 消息正文（确定性组合；不发明文案工程）。
func (p NotifyParams) RenderText() string {
	if strings.TrimSpace(p.Text) != "" {
		return p.Text
	}
	if strings.TrimSpace(p.Subject) == "" {
		return p.Body
	}
	if strings.TrimSpace(p.Body) == "" {
		return p.Subject
	}
	return p.Subject + "\n\n" + p.Body
}

// resolveTarget 接收方解析：显式 to → 配置 defaultTo（引用式）→ 显式失败。
func resolveTarget(cfg Config, store connectors.SecretStore, p NotifyParams) (Target, error) {
	if strings.TrimSpace(p.To.ID) != "" {
		if strings.TrimSpace(p.To.Type) == "" {
			p.To.Type = cfg.DefaultToType
		}
		return p.To, nil
	}
	if strings.TrimSpace(cfg.DefaultTo) == "" {
		return Target{}, fmt.Errorf("connectops-feishu: notify-send 缺接收方（payload.to 与 config.defaultTo 皆空——显式失败不猜）")
	}
	v, err := resolveMaybeRef(cfg.DefaultTo, store)
	if err != nil {
		return Target{}, fmt.Errorf("connectops-feishu: defaultTo 取值失败: %w", err)
	}
	return Target{Type: cfg.DefaultToType, ID: v}, nil
}

// resolveMaybeRef 解析值：引用前缀走 ResolveSecret；显式失败不静默。
func resolveMaybeRef(v string, store connectors.SecretStore) (string, error) {
	v = strings.TrimSpace(v)
	for _, p := range []string{"secret:", "env:", "vault:", "keychain:"} {
		if strings.HasPrefix(v, p) {
			return connectors.ResolveSecret(v, store, os.Getenv)
		}
	}
	return v, nil
}

// Probe 通道可达性探测（取 tenant token；不发送任何用户内容）。
func (c *Connector) Probe(ctx context.Context) error {
	c.mu.Lock()
	cfg, store := c.cfg, c.store
	c.mu.Unlock()
	if cfg.Mode == "cli" {
		ch := &connectors.CLIChannel{Binary: cfg.Binary, Timeout: time.Duration(cfg.Timeout) * time.Second}
		_, err := ch.Invoke(ctx, OpProbe, nil)
		return err
	}
	appID, err := connectors.ResolveSecret(cfg.AppIDRef, store, os.Getenv)
	if err != nil {
		return err
	}
	appSecret, err := connectors.ResolveSecret(cfg.AppSecretRef, store, os.Getenv)
	if err != nil {
		return err
	}
	client := NewClient(appID, appSecret)
	client.BaseURL = cfg.BaseURL
	c.mu.Lock()
	if c.hc != nil {
		client.HTTP = c.hc
	}
	c.mu.Unlock()
	_, err = client.TenantToken(ctx)
	return err
}
