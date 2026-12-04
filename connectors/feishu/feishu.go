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
	"gopkg.in/yaml.v3"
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
	if cfg.CoredURL == "" {
		cfg.CoredURL = os.Getenv("CORE_SYSTEM_CORED")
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
		to, err := resolveTarget(ctx, client, cfg, store, p)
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
//
// 接收方三态（优先级自上而下，全部缺席=显式失败不猜）：
//  1. to {type,id}（规范词形；type 缺省=config.defaultToType）；
//  2. feishu_account_id/feishu_account_type（也接受 camelCase 别名）；
//  3. email/mobile/name（经通讯录换 open_id）。
//
// type=email（或未给 type 但 id 含 @）一律先换 open_id 再发送——收件人统一按飞书账号类型落，
// 不把邮箱当成 receive_id_type=email 的隐式行为。
type NotifyParams struct {
	To                     Target `json:"to"`
	FeishuAccountID        string `json:"feishu_account_id,omitempty"`
	FeishuAccountType      string `json:"feishu_account_type,omitempty"`
	FeishuAccountIDCamel   string `json:"feishuAccountId,omitempty"`
	FeishuAccountTypeCamel string `json:"feishuAccountType,omitempty"`
	User                   string `json:"user,omitempty"` // 目标 User 名（CLI 通道可据此读绑定）
	Email                  string `json:"email,omitempty"`
	Mobile                 string `json:"mobile,omitempty"`
	Name                   string `json:"name,omitempty"`
	Text                   string `json:"text,omitempty"`
	Subject                string `json:"subject,omitempty"`
	Body                   string `json:"body,omitempty"`
}

// accountID 显式账号 id（canonical to.id 优先，其次 snake/camel 别名）。
func (p NotifyParams) AccountID() string {
	return firstNonEmpty(p.To.ID, p.FeishuAccountID, p.FeishuAccountIDCamel)
}

// accountType 显式账号类型（与 accountID 同优先级）。
func (p NotifyParams) AccountType() string {
	return firstNonEmpty(p.To.Type, p.FeishuAccountType, p.FeishuAccountTypeCamel)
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

// resolveTarget 接收方解析：显式 to / feishu_account_id → 通讯录 email→open_id → 配置
// defaultTo（引用式）→ 显式失败。**type=email（或值含 @）一律先经通讯录换 open_id 再发送**：
// 飞书 im/v1/messages 不保证 email 型 receive_id 可用（实测 230001），而 open_id 恒可用；
// 这是「接收方按飞书账号落」而非「把邮箱当 receive_id_type」的口径（与 cmd/lark-cli 同源）。
func resolveTarget(ctx context.Context, client *Client, cfg Config, store connectors.SecretStore, p NotifyParams) (Target, error) {
	if id := p.AccountID(); strings.TrimSpace(id) != "" {
		typ := firstNonEmpty(p.AccountType(), cfg.DefaultToType)
		return accountTarget(ctx, client, typ, id)
	}
	// req-approval-bind-user-feishu：显式目标 User 优先于 defaultTo——按 User 的飞书绑定
	// 解析；未绑定=显式失败，绝不回落部署默认收件人（否则「本人没收到」会被伪装成已送达）。
	if user := strings.TrimSpace(p.User); user != "" {
		return resolveUserBinding(ctx, client, cfg, user)
	}
	if p.Email != "" || p.Mobile != "" || p.Name != "" {
		acc, err := client.ContactResolve(ctx, ContactQuery{Email: p.Email, Mobile: p.Mobile, Name: p.Name})
		if err != nil {
			return Target{}, fmt.Errorf("connectops-feishu: notify-send 接收方解析失败: %w", err)
		}
		return Target{Type: "open_id", ID: acc.OpenID}, nil
	}
	if strings.TrimSpace(cfg.DefaultTo) == "" {
		return Target{}, fmt.Errorf("connectops-feishu: notify-send 缺接收方（to / feishu_account_id / email 与 config.defaultTo 皆空——显式失败不猜）")
	}
	v, err := resolveMaybeRef(cfg.DefaultTo, store)
	if err != nil {
		return Target{}, fmt.Errorf("connectops-feishu: defaultTo 取值失败: %w", err)
	}
	return accountTarget(ctx, client, cfg.DefaultToType, v)
}

// accountTarget 账号类型规整：email（或未给 type 且值含 @）→ 通讯录换 open_id；其余类型原样交给发送层校验。
func accountTarget(ctx context.Context, client *Client, typ, id string) (Target, error) {
	typ, id = strings.TrimSpace(typ), strings.TrimSpace(id)
	if typ == "email" || (typ == "" && strings.Contains(id, "@")) {
		acc, err := client.ContactResolve(ctx, ContactQuery{Email: id})
		if err != nil {
			return Target{}, fmt.Errorf("connectops-feishu: 邮箱换 open_id 失败: %w", err)
		}
		return Target{Type: "open_id", ID: acc.OpenID}, nil
	}
	if typ == "" {
		typ = "open_id"
	}
	return Target{Type: typ, ID: id}, nil
}

// resolveUserBinding 按 User 对象的飞书绑定解析接收方（http 模式；cored 地址取
// cfg.CoredURL 或 env:CORE_SYSTEM_CORED）。解析顺序=显式 feishuAccountId（type=email 经
// 通讯录换 open_id）→ contact.email 经通讯录换 open_id → 都无=显式失败。
func resolveUserBinding(ctx context.Context, client *Client, cfg Config, user string) (Target, error) {
	cored := firstNonEmpty(cfg.CoredURL, os.Getenv("CORE_SYSTEM_CORED"))
	if cored == "" {
		return Target{}, fmt.Errorf("connectops-feishu: 按 User %q 解析接收方需 cored 地址（config.coredUrl / CORE_SYSTEM_CORED）", user)
	}
	cored = strings.TrimRight(cored, "/")
	if !strings.HasPrefix(cored, "http://") && !strings.HasPrefix(cored, "https://") {
		cored = "http://" + cored
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		cored+"/v1/objects/User/"+user+"?scope=global", nil)
	if err != nil {
		return Target{}, fmt.Errorf("connectops-feishu: 读 User %q 请求构造失败: %w", user, err)
	}
	resp, err := clientHTTPClient(client).Do(req)
	if err != nil {
		return Target{}, fmt.Errorf("connectops-feishu: 读 User %q 失败: %w", user, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Target{}, fmt.Errorf("connectops-feishu: User %q 不在册（HTTP %d）——显式失败不猜", user, resp.StatusCode)
	}
	var doc struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return Target{}, fmt.Errorf("connectops-feishu: User %q 回执不可解析: %w", user, err)
	}
	var obj struct {
		Spec struct {
			FeishuAccountID   string `yaml:"feishuAccountId"`
			FeishuAccountType string `yaml:"feishuAccountType"`
			FeishuNotify      *bool  `yaml:"feishuNotify"`
			Contact           struct {
				Email string `yaml:"email"`
			} `yaml:"contact"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(doc.Content), &obj); err != nil {
		return Target{}, fmt.Errorf("connectops-feishu: User %q 原文不可解析: %w", user, err)
	}
	if obj.Spec.FeishuNotify != nil && !*obj.Spec.FeishuNotify {
		return Target{}, fmt.Errorf("connectops-feishu: User %q 已关闭飞书通知（feishuNotify=false）——显式失败", user)
	}
	if id := strings.TrimSpace(obj.Spec.FeishuAccountID); id != "" {
		typ := firstNonEmpty(obj.Spec.FeishuAccountType, "open_id")
		return accountTarget(ctx, client, typ, id)
	}
	if mail := strings.TrimSpace(obj.Spec.Contact.Email); mail != "" {
		acc, err := client.ContactResolve(ctx, ContactQuery{Email: mail})
		if err != nil {
			return Target{}, fmt.Errorf("connectops-feishu: User %q 的邮箱换 open_id 失败: %w", user, err)
		}
		return Target{Type: "open_id", ID: acc.OpenID}, nil
	}
	return Target{}, fmt.Errorf("connectops-feishu: User %q 未绑定飞书账号（feishuAccountId 与 contact.email 皆空——不猜，也不回落默认收件人）", user)
}

// clientHTTPClient 取连接器注入的 http 客户端（未注入=缺省，供 User 绑定只读面复用）。
func clientHTTPClient(c *Client) *http.Client {
	if c != nil && c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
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
