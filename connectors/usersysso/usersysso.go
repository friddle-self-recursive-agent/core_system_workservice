// Package usersysso —— connectops-user-system-sso：用户系统 SSO OpsConnector（#254）。
//
// 职责：把 authentik OIDC 授权码登录做成 workflow/agent 可调用的 4 个 op：
//   - login-url：生成 authorize URL（带 state/nonce/PKCE，state/verifier 落服务端账）
//   - exchange：code → token（authentik /application/o/token/）→ userinfo → 主体/角色
//   - whoami：按 access token 解析主体（username/email/groups → roles）
//   - logout：生成 authentik end-session URL
//
// 与 core 控制台登录同源：ConnectOps 的 op 与 HTTP 路由（/v1/auth/*）复用同一个
// usersys.Authentik 认证源实现——协议/凭据口径零复制。凭据只以 secret:/env: 引用词形
// 出现在 ConnectorOps spec.config（clientSecretRef），运行时经 connectors.ResolveSecret
// 取值；声明面/params/result 永不携带明文。
//
// 注册：init 自注册缺省实例（env 引用可用）；部署装配可再 RegisterOpsConnector(New(secrets))
// 注入 secretstore（同型覆盖=后到生效，装配层在 applyConnectorConfigs 前调用）。
package usersysso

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
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

// TypeName 注册名（=ConnectorOps 对象名 connectops-user-system-sso）。
const TypeName = "connectops-user-system-sso"

// Version 实现版本（协议演进只加不改）。
const Version = "0.1.0"

// Config 连接配置（=User.spec.auth.idp 同形 AuthentikConfig；clientSecretRef 为引用词）。
type Config = usersys.AuthentikConfig

// Connector SSO 域 OpsConnector（一个实例=一份 authentik 声明绑定 + 服务端 state 账）。
type Connector struct {
	mu     sync.Mutex
	auth   *usersys.Authentik
	cfg    Config
	client *http.Client
}

// resolver 把 connectors.ResolveSecret 适配成 usersys.SecretResolver（secret: 走部署侧
// 秘密库，env: 走进程环境；vault:/keychain: declared-deferred 显式报错）。
type resolver struct{ store connectors.SecretStore }

func (r resolver) Resolve(source string) (string, error) {
	return connectors.ResolveSecret(source, r.store, os.Getenv)
}

// New 构建（store=nil 时 secret: 引用在调用时显式报缺口，env: 照常可用）。
func New(store connectors.SecretStore) *Connector {
	c := &Connector{client: &http.Client{Timeout: 15 * time.Second}}
	c.auth = usersys.NewAuthentik(resolver{store: store}, usersys.AuthentikConfig{})
	return c
}

// init 契约层自注册（缺省实例=env 引用可用；装配层可覆盖注入 secretstore）。
func init() { connectors.RegisterOpsConnector(New(nil)) }

// Type 契约实现。
func (c *Connector) Type() string { return TypeName }

// Version 契约实现。
func (c *Connector) Version() string { return Version }

// Ops op 集（与 issue #254 四 op 契约一致）。
func (c *Connector) Ops() []string { return []string{"login-url", "exchange", "whoami", "logout"} }

// ApplyConfig ConnectorOps spec.config 注入（=User.spec.auth.idp 同形 JSON；零明文）。
func (c *Connector) ApplyConfig(raw []byte) error {
	var cfg Config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("%s: config 不可解析: %w", TypeName, err)
		}
	}
	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()
	c.auth.Configure(cfg)
	return nil
}

// Config 当前声明快照（只出引用词）。
func (c *Connector) Config() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Invoke 执行 4 op 之一（调用即效果；params/result=JSON）。
func (c *Connector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	switch op {
	case "login-url":
		var req struct {
			RedirectAfter string `json:"redirectAfter"`
		}
		if len(params) > 0 {
			_ = json.Unmarshal(params, &req)
		}
		u, state, err := c.auth.Begin(req.RedirectAfter)
		if err != nil {
			return nil, err
		}
		return mustJSON(map[string]any{"op": op, "url": u, "state": state}), nil
	case "exchange":
		var req struct {
			Code  string `json:"code"`
			State string `json:"state"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, fmt.Errorf("%s exchange: params 不可解析: %w", TypeName, err)
		}
		ident, after, err := c.auth.Exchange(ctx, req.Code, req.State)
		if err != nil {
			return nil, err
		}
		return mustJSON(map[string]any{"op": op, "identity": ident, "redirectAfter": after}), nil
	case "whoami":
		var req struct {
			AccessToken string `json:"accessToken"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, fmt.Errorf("%s whoami: params 不可解析: %w", TypeName, err)
		}
		ident, err := c.auth.Whoami(ctx, req.AccessToken)
		if err != nil {
			return nil, err
		}
		return mustJSON(map[string]any{"op": op, "identity": ident}), nil
	case "logout":
		var req struct {
			IDTokenHint string `json:"idTokenHint"`
			PostLogout  string `json:"postLogout"`
		}
		if len(params) > 0 {
			_ = json.Unmarshal(params, &req)
		}
		u := c.auth.LogoutURL(req.IDTokenHint, req.PostLogout)
		return mustJSON(map[string]any{"op": op, "url": u}), nil
	default:
		return nil, fmt.Errorf("op %s 不在 %s 声明集 %v", op, TypeName, c.Ops())
	}
}

// Probe 通道可达性探测（userinfo 端点未授权 GET：能拿到 HTTP 响应即通道可达；
// 不发送任何用户内容/凭据）。
func (c *Connector) Probe(ctx context.Context) error {
	cfg := c.auth.Config()
	if err := cfg.Validate(); err != nil {
		return err
	}
	base := strings.TrimRight(cfg.Issuer, "/")
	if i := strings.Index(base, "/application/o/"); i >= 0 {
		base = base[:i]
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/application/o/userinfo/", nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: authentik 端点不可达: %w", TypeName, err)
	}
	defer resp.Body.Close()
	return nil
}

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}
