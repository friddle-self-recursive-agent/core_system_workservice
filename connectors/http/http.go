// Package http builtin-connector 默认 ops 的通用 HTTP 出站最小探活实现
// （systems/builtin/connector/system.yaml provides {ops: http, provider: http}）。
// 只做 probe：GET <baseUrl><healthPath>（缺省 /health），不暴露任意 URL/方法参数——
// 出站目标由 ConnectorOps.spec.config 声明，避免把探活面变成任意请求代理。
package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	stdhttp "net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

const (
	TypeName = "http"
	Version  = "v0.1.0"
	OpProbe  = "probe"

	defaultHealthPath = "/health"
	defaultTimeout    = 5 * time.Second
	maxOutput         = 1 << 16
)

// Config 声明面绑定（baseUrl 必填；healthPath 缺省 /health）。
type Config struct {
	BaseURL    string `json:"baseUrl"`
	HealthPath string `json:"healthPath,omitempty"`
	TimeoutSec int    `json:"timeoutSec,omitempty"`
}

// Connector 实现 connectors.OpsConnector 五方法（零配置可安全构建，Invoke/Probe 时报缺口）。
type Connector struct {
	mu     sync.Mutex
	cfg    Config
	client *stdhttp.Client
}

// Option 装配选项（测试可注入 HTTP client）。
type Option func(*Connector)

func WithClient(client *stdhttp.Client) Option { return func(c *Connector) { c.client = client } }

func init() { connectors.RegisterOpsConnector(New()) }

func New(opts ...Option) *Connector {
	c := &Connector{cfg: Config{HealthPath: defaultHealthPath, TimeoutSec: int(defaultTimeout.Seconds())}}
	for _, f := range opts {
		f(c)
	}
	return c
}

func (c *Connector) Type() string    { return TypeName }
func (c *Connector) Version() string { return Version }
func (c *Connector) Ops() []string   { return []string{OpProbe} }

// ApplyConfig 声明面 config 注入（仅 http(s) 基址；healthPath 归一为以 / 开头）。
func (c *Connector) ApplyConfig(raw []byte) error {
	cfg := Config{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("http: config 不可解析: %w", err)
		}
	}
	if s := strings.TrimSpace(cfg.BaseURL); s != "" {
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("http: baseUrl 须为 http(s) 绝对地址，得 %q", s)
		}
	}
	if strings.TrimSpace(cfg.HealthPath) == "" {
		cfg.HealthPath = defaultHealthPath
	} else if !strings.HasPrefix(cfg.HealthPath, "/") {
		cfg.HealthPath = "/" + cfg.HealthPath
	}
	if cfg.TimeoutSec <= 0 {
		cfg.TimeoutSec = int(defaultTimeout.Seconds())
	}
	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()
	return nil
}

// Probe 探活（不发送业务内容）：GET healthPath；非 2xx/3xx=显式失败，不冒充常绿。
func (c *Connector) Probe(ctx context.Context) error {
	_, err := c.probe(ctx)
	return err
}

// Invoke 执行 probe op；params 必须是空或 {}（不允许调用方临时改目标——静态声明权威）。
func (c *Connector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	if op != OpProbe {
		return nil, fmt.Errorf("http: op %q 不在声明集 [probe]", op)
	}
	if b := bytes.TrimSpace(params); len(b) > 0 {
		var p map[string]json.RawMessage
		if err := json.Unmarshal(b, &p); err != nil || len(p) != 0 {
			return nil, fmt.Errorf("http: probe 不接受目标参数（目标由 config.baseUrl 静态声明）")
		}
	}
	status, err := c.probe(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	u := c.endpoint(c.cfg)
	c.mu.Unlock()
	return json.Marshal(map[string]any{"ok": true, "url": u, "status": status})
}

// probe 实际 GET（超时+有界响应体；响应内容只用于诊断，不进入业务面）。
func (c *Connector) probe(ctx context.Context) (int, error) {
	c.mu.Lock()
	cfg := c.cfg
	client := c.client
	c.mu.Unlock()
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return 0, fmt.Errorf("http: baseUrl 未声明（ConnectorOps.spec.config.baseUrl 缺席——诚实缺口不猜测）")
	}
	if client == nil {
		client = &stdhttp.Client{Timeout: time.Duration(cfg.TimeoutSec) * time.Second}
	}
	endpoint := cfg.BaseURL
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return 0, fmt.Errorf("http: baseUrl 非 http(s) 绝对地址: %q", endpoint)
	}
	u.Path = strings.TrimRight(u.Path, "/") + cfg.HealthPath
	req, err := stdhttp.NewRequestWithContext(ctx, stdhttp.MethodGet, u.String(), nil)
	if err != nil {
		return 0, fmt.Errorf("http: 探活请求构建失败: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("http: 探活请求失败 (%s): %w", u.String(), err)
	}
	defer resp.Body.Close()
	if n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, maxOutput+1)); err != nil || n > maxOutput {
		return resp.StatusCode, fmt.Errorf("http: 探活响应读取失败或超上限（%d bytes）", n)
	}
	if resp.StatusCode >= stdhttp.StatusBadRequest {
		return resp.StatusCode, fmt.Errorf("http: 探活 HTTP %d（%s）", resp.StatusCode, u.String())
	}
	return resp.StatusCode, nil
}

func (c *Connector) endpoint(cfg Config) string {
	return strings.TrimRight(cfg.BaseURL, "/") + cfg.HealthPath
}
