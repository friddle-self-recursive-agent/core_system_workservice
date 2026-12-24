// Package magpie —— connectops-magpie：magpie 网关工具调用域 OpsConnector（issue #255）。
//
// 定位（R-ENG-3 小概念仓 connectops-magpie 的内置实现侧）：既有只读 session 面 +
// 本 issue 新增的指标面（metric-query）、健康面（health）与安装面（install）。定义与
// 代码同源：ConnectorOps 对象声明在 connectops-magpie 仓 objects/，本包是 cored 内置的
// 实现（codeaudit / docsdocs / jev 同族），依赖方向恒为本包 → connectors 契约层。
//
// 读写分离（issue #255 红线）：
//   - 读：session-* / metric-query / health —— 只读 GET，零写；
//   - 写：install —— 必须 config.writeEnabled=true 才放行；关闭时返回 ErrWriteDisabled，
//     HTTP 面映射为 403（形态可见，不是静默空运行）。
//
// secret 口径（provider.md 规则 2/6）：token 一律引用式取值（tokenRef / secretRef / webSecretRef 或环境变量名），
// 声明面零明文；构建可在无凭证下安全完成，真实取值推迟到 Invoke/Probe。
package magpie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
)

// TypeName 注册名（=ConnectorOps 对象名 connectops-magpie）。
const TypeName = "connectops-magpie"

// Alias 路由别名（GET /v1/connectops/magpie/metric-query 的短名）。
const Alias = "magpie"

// Version 实现版本（协议演进只加不改）。
const Version = "0.2.0"

// 缺省值（均可被 ConnectorOps spec.config 覆盖；不写死部署资产）。
const (
	DefaultBaseURL       = "https://magpie.tools.<yicoson-domain>"
	DefaultTokenEnv      = "MAGPIE_GATEWAY_KEY"
	DefaultWebKeyEnv     = "MAGPIE_WEB_KEY"
	DefaultHealthPath    = "/health"
	DefaultMetricsPath   = "/metrics"
	DefaultContainerPort = 3425
	DefaultContainerName = "magpie"
	defaultTimeout       = 30
	minTimeout           = 5
)

// ErrWriteDisabled 写面关闭的显式错误（apiserver 映射 403；不静默降级）。
var ErrWriteDisabled = errors.New("connectops-magpie: 写面未开启（config.writeEnabled=false）——install 被拒（403）")

// secretStore 部署侧秘密库注入（connectors.SecretStore；nil=secret: 引用缺口可见）。
// 安装容器的 env 值只允许 secret:/env: 引用式取值——真实值在 install 时解析，绝不进
// 声明面/日志/回执。
var (
	secretMu    sync.RWMutex
	secretStore connectors.SecretStore
)

// SetSecretStore 注入秘密库（cored 装配时调用一次；测试可注入 fake，nil=清空）。
func SetSecretStore(s connectors.SecretStore) {
	secretMu.Lock()
	secretStore = s
	secretMu.Unlock()
}

func lookupSecretStore() connectors.SecretStore {
	secretMu.RLock()
	defer secretMu.RUnlock()
	return secretStore
}

// Config 连接/安装配置（来自 ConnectorOps spec.config；全部声明值，零明文）。
type Config struct {
	Mode string `json:"mode"` // http | docker（install 的执行形态；读面恒 HTTP）
	// BaseURL magpie 网关基址（读面 + 健康面）。
	BaseURL      string `json:"baseUrl"`
	SecretRef    string `json:"secretRef"`    // 声明面凭据引用（secret:cored-magpie-key；R-ENG-15 主通路=secret 库）
	TokenRef     string `json:"tokenRef"`     // ConnectorOps spec.config.tokenRef (usage plugin)
	WebSecretRef string `json:"webSecretRef"` // Optional dedicated web credential
	TokenEnv     string `json:"tokenEnv"`     // 兼容降级：引用式凭据键名（网关 API key）——secretRef 缺席才回退
	// WebKeyEnv magpie daemon web key 的引用式键名（指标面 cookie/bearer；缺省 MAGPIE_WEB_KEY）。
	WebKeyEnv string `json:"webKeyEnv"`
	Timeout   int    `json:"timeout"` // 秒
	// WriteEnabled 写面开关（install）；缺省 false=只读。
	WriteEnabled bool `json:"writeEnabled"`
	// DockerSocket Docker Engine socket（install docker 模式；缺省 /var/run/docker.sock）。
	DockerSocket string `json:"dockerSocket"`
	// Image 安装镜像（docker 模式必填；不内置不可考证的默认镜像）。
	Image string `json:"image"`
	// ContainerName 容器名（缺省 magpie；实际容器名带 cored-inst- 前缀）。
	ContainerName string   `json:"containerName"`
	HostPort      int      `json:"hostPort"`      // 宿主端口（缺省=containerPort）
	ContainerPort int      `json:"containerPort"` // 容器内端口（缺省 3425）
	Volumes       []string `json:"volumes"`       // Docker bind 串（"name:/data"）
	Env           []string `json:"env"`           // 容器环境变量（"K=V"；值可在安装时注入）
	HealthPath    string   `json:"healthPath"`    // 健康路径（缺省 /health）
	MetricsPath   string   `json:"metricsPath"`   // 指标路径（缺省 /metrics）
	// MetricsURL 指标源绝对 URL（缺省 baseUrl+metricsPath；docker 安装自检缺省打新容器）。
	MetricsURL string `json:"metricsUrl"`
	// SessionPaths session-* op 的 API 路径模板（显式声明；缺席=该 op 显式失败，不猜端点）。
	// 例：{"session-summary":"/v1/sessions/summary","session-usage":"/v1/sessions/{sessionId}/usage"}。
	SessionPaths map[string]string `json:"sessionPaths"`
}

// normalize 缺省填平（New/ApplyConfig 共用单点——零值字段不外泄）。
func normalize(cfg *Config) {
	if cfg.Mode == "" {
		cfg.Mode = "docker"
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.TokenRef != "" {
		cfg.SecretRef = cfg.TokenRef
	}
	if cfg.TokenEnv == "" {
		cfg.TokenEnv = DefaultTokenEnv
	}
	if cfg.WebKeyEnv == "" {
		cfg.WebKeyEnv = DefaultWebKeyEnv
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.Timeout < minTimeout {
		cfg.Timeout = minTimeout
	}
	if cfg.DockerSocket == "" {
		cfg.DockerSocket = "/var/run/docker.sock"
	}
	if cfg.ContainerName == "" {
		cfg.ContainerName = DefaultContainerName
	}
	if cfg.ContainerPort <= 0 {
		cfg.ContainerPort = DefaultContainerPort
	}
	if cfg.HostPort <= 0 {
		cfg.HostPort = cfg.ContainerPort
	}
	if cfg.HealthPath == "" {
		cfg.HealthPath = DefaultHealthPath
	}
	if cfg.MetricsPath == "" {
		cfg.MetricsPath = DefaultMetricsPath
	}
	cfg.HealthPath = slashPath(cfg.HealthPath)
	cfg.MetricsPath = slashPath(cfg.MetricsPath)
}

func slashPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		return "/" + p
	}
	return p
}

// Connector OpsConnector 实现（一个实例=一份通道/安装绑定）。
type Connector struct {
	mu  sync.Mutex
	cfg Config
	hc  *http.Client
}

// init 契约层自注册（缺省实例=只读 + 写面关，零配置安全构建）。
func init() { connectors.RegisterOpsConnector(New(Config{})) }

// New defers credential resolution until the request is issued.
func New(cfg Config) *Connector {
	normalize(&cfg)
	return &Connector{cfg: cfg, hc: magpieClient(cfg.Timeout)}
}

// ApplyConfig 声明面 config 注入（ConnectorOps spec.config；并发安全）。
func (c *Connector) ApplyConfig(raw []byte) error {
	var cfg Config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("connectops-magpie: config 不可解析: %w", err)
		}
	}
	if cfg.TokenRef != "" && cfg.SecretRef != "" && cfg.TokenRef != cfg.SecretRef {
		return errors.New("magpie: conflicting tokenRef and secretRef")
	}
	normalize(&cfg)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = cfg
	c.hc = magpieClient(cfg.Timeout)
	return nil
}

// Type 契约实现。
func (c *Connector) Type() string { return TypeName }

// Version 契约实现。
func (c *Connector) Version() string { return Version }

// Ops 契约实现（⊆ connectops-magpie objects/ 声明；顺序=声明顺序）。
//
// session-* 是既有只读面（#202/#214），metric-query/health 是本 issue 新增读面，
// install 是唯一写面（显式开关）。
func (c *Connector) Ops() []string {
	return []string{
		"session-list", "session-get", "session-usage", "session-summary",
		"metric-query", "health", "install", "model-list",
	}
}

// Probe 通道可达性探测（健康面；不发任何用户内容）。
func (c *Connector) Probe(ctx context.Context) error {
	_, err := c.health(ctx)
	return err
}

// Invoke 执行一次 op（调用即效果；写面先过 ErrWriteDisabled 闸）。
func (c *Connector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	if !hasOp(c.Ops(), op) {
		return nil, fmt.Errorf("op %s 不在 %s 声明集", op, TypeName)
	}
	p := map[string]string{}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("params 不可解析: %w", err)
		}
	}
	switch op {
	case "model-list":
		if len(p) != 0 {
			return nil, errors.New("model-list takes no arguments")
		}
		cfg := c.snapshot()
		key, err := gatewayCredential(cfg)
		if err != nil || key == "" {
			return nil, ErrCredential
		}
		return json.Marshal(DiscoverModels(ctx, c.httpClient(), cfg.BaseURL, key))
	case "health":
		res, err := c.health(ctx)
		if err != nil {
			return nil, err
		}
		return json.Marshal(res)
	case "metric-query":
		res, err := c.metricQuery(ctx, p)
		if err != nil {
			return nil, err
		}
		return json.Marshal(res)
	case "install":
		if !c.writeEnabled() {
			return nil, ErrWriteDisabled
		}
		res, err := c.install(ctx, p)
		if err != nil {
			return nil, &InstallError{Result: res, Err: err}
		}
		return json.Marshal(res)
	default:
		return c.sessionOp(ctx, op, p)
	}
}

// hasOp op 是否在声明集内（实现侧防御，与契约层 HasOp 同口径）。
func hasOp(ops []string, op string) bool {
	for _, o := range ops {
		if o == op {
			return true
		}
	}
	return false
}

// ConfigSnapshot 声明面只读快照（诊断用；token 永不出现在快照里）。
func (c *Connector) ConfigSnapshot() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return map[string]any{
		"mode":          c.cfg.Mode,
		"baseUrl":       c.cfg.BaseURL,
		"healthPath":    c.cfg.HealthPath,
		"metricsPath":   c.cfg.MetricsPath,
		"writeEnabled":  c.cfg.WriteEnabled,
		"containerPort": c.cfg.ContainerPort,
		"hostPort":      c.cfg.HostPort,
	}
}

func (c *Connector) snapshot() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

func (c *Connector) writeEnabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.WriteEnabled
}

func magpieClient(timeout int) *http.Client {
	return &http.Client{Timeout: time.Duration(timeout) * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// X-API-Key is not stripped by net/http on cross-origin redirects.
		if len(via) >= 10 || !sameOrigin(req.URL, via[0].URL) {
			return errors.New("magpie: refused redirect")
		}
		return nil
	}}
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func (c *Connector) httpClient() *http.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hc == nil {
		c.hc = magpieClient(c.cfg.Timeout)
	}
	return c.hc
}

// transportDo 读面 HTTP 调用（token 引用式取值；错误体只回显有限文本，绝不回显请求头）。
func (c *Connector) transportDo(ctx context.Context, method, target, token string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("构造请求失败: %w", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-API-Key", token)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("magpie 请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("读取 magpie 回执失败: %w", err)
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return nil, resp.StatusCode, credentialError(resp.StatusCode, token)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return body, resp.StatusCode, fmt.Errorf("magpie 回 %d: %s", resp.StatusCode, clipText(errorText(body), 300))
	}
	return body, resp.StatusCode, nil
}

// errorText 从 {error:{message}} / {error:string} / 纯文本抽取可读错误词。
func errorText(raw []byte) string {
	var env struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &env) == nil && len(env.Error) > 0 {
		var msg struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(env.Error, &msg) == nil && strings.TrimSpace(msg.Message) != "" {
			return msg.Message
		}
		var s string
		if json.Unmarshal(env.Error, &s) == nil && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return strings.TrimSpace(string(raw))
}

func clipText(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ErrCredential deliberately excludes the secret name, value and store error.
var ErrCredential = errors.New("magpie: credential unavailable")

func credentialError(status int, token string) error {
	if token == "" {
		return fmt.Errorf("magpie HTTP %d (no API key): %w", status, ErrCredential)
	}
	return fmt.Errorf("magpie HTTP %d: %w", status, ErrCredential)
}

func resolveRef(ref string) (string, error) {
	token, err := connectors.ResolveSecret(ref, lookupSecretStore(), nil)
	if err != nil || strings.TrimSpace(token) == "" {
		return "", ErrCredential
	}
	return strings.TrimSpace(token), nil
}

func gatewayCredential(cfg Config) (string, error) {
	if cfg.SecretRef != "" {
		return resolveRef(cfg.SecretRef)
	}
	return strings.TrimSpace(os.Getenv(cfg.TokenEnv)), nil
}

// Use the same configuration snapshot for the destination and the secret.
// Never send the gateway's credentials to an alternate metrics host.
func webCredential(cfg Config, dest *url.URL) (string, error) {
	base, err := url.Parse(cfg.BaseURL)
	if err != nil || !sameOrigin(base, dest) {
		return "", nil
	}
	if cfg.WebSecretRef != "" {
		return resolveRef(cfg.WebSecretRef)
	}
	if v := strings.TrimSpace(os.Getenv(cfg.WebKeyEnv)); v != "" {
		return v, nil
	}
	// Older cored deployments bind only the gateway reference. The metric
	// system declares a separate managed web key for this connector. Never
	// infer that pairing for a custom key, cleartext endpoint or redirect.
	legacy := cfg.SecretRef == "secret:cored-magpie-key" || cfg.SecretRef == "secret:magpie-gateway-key"
	if legacy && base.Scheme == "https" && cfg.WebKeyEnv == DefaultWebKeyEnv {
		if token, err := resolveRef("secret:magpie-web-key"); err == nil {
			return token, nil
		}
	}
	return gatewayCredential(cfg)
}

// HealthResult 健康探查回执（version 缺席=空串，不编造版本号）。
type HealthResult struct {
	OK        bool   `json:"ok"`
	State     string `json:"state"` // ok | error
	BaseURL   string `json:"baseUrl"`
	Path      string `json:"path"`
	Status    int    `json:"status"`
	Version   string `json:"version,omitempty"`
	LatencyMs int64  `json:"latencyMs"`
	Source    string `json:"source"`
}

// health 网关存活与版本（GET baseUrl+healthPath；版本只取服务端明示字段/头）。
func (c *Connector) health(ctx context.Context) (*HealthResult, error) {
	cfg := c.snapshot()
	target := cfg.BaseURL + cfg.HealthPath
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, fmt.Errorf("构造健康探查请求失败: %w", err)
	}
	token, err := webCredential(cfg, req.URL)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("X-API-Key", token)
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("健康探查 %s 失败: %w", target, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	res := &HealthResult{
		OK:        resp.StatusCode >= 200 && resp.StatusCode < 400,
		BaseURL:   cfg.BaseURL,
		Path:      cfg.HealthPath,
		Status:    resp.StatusCode,
		LatencyMs: time.Since(start).Milliseconds(),
		Source:    TypeName,
	}
	if res.OK {
		res.State = "ok"
	} else {
		res.State = "error"
	}
	// 版本：响应头优先，其次 JSON 明示字段（不猜）。
	for _, h := range []string{"X-Magpie-Version", "X-Version", "Server"} {
		if v := strings.TrimSpace(resp.Header.Get(h)); v != "" {
			res.Version = v
			break
		}
	}
	if res.Version == "" {
		var row struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(body, &row) == nil {
			res.Version = strings.TrimSpace(row.Version)
		}
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return res, credentialError(resp.StatusCode, token)
	}
	if !res.OK {
		return res, fmt.Errorf("健康探查 %s 回 HTTP %d: %s", target, resp.StatusCode, clipText(errorText(body), 200))
	}
	return res, nil
}

// sessionOp 既有只读 session 面的显式透传（路径由 config.sessionPaths 声明；缺席=显式失败）。
// 不猜网关端点：没有声明的路径就不发请求，错误词直接指出缺哪个配置键。
func (c *Connector) sessionOp(ctx context.Context, op string, params map[string]string) ([]byte, error) {
	cfg := c.snapshot()
	tpl := strings.TrimSpace(cfg.SessionPaths[op])
	if tpl == "" {
		return nil, fmt.Errorf("%s 未声明 API 路径（connectops-magpie config.sessionPaths.%s）——不猜端点", op, op)
	}
	for k, v := range params {
		tpl = strings.ReplaceAll(tpl, "{"+k+"}", url.PathEscape(v))
	}
	if strings.Contains(tpl, "{") {
		return nil, fmt.Errorf("%s 路径模板仍有未替换占位符: %s", op, tpl)
	}
	target := tpl
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		target = cfg.BaseURL + slashPath(target)
	}
	q := url.Values{}
	for k, v := range params {
		if strings.Contains(cfg.SessionPaths[op], "{"+k+"}") {
			continue
		}
		q.Set(k, v)
	}
	if enc := q.Encode(); enc != "" {
		if strings.Contains(target, "?") {
			target += "&" + enc
		} else {
			target += "?" + enc
		}
	}
	token, err := gatewayCredential(cfg)
	if err != nil {
		return nil, err
	}
	body, _, err := c.transportDo(ctx, http.MethodGet, target, token)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return body, nil
}

var safeImageRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,200}$`)

// installComponent 把安装配置投影成 setup 执行面组件（与 #240 组件规格同源）。
// env 的 secret:/env: 引用在此解析为真实值（容器 env 不落引用形态；失败=显式缺口）。
func (c *Connector) installComponent() (setup.Component, error) {
	cfg := c.snapshot()
	env, err := resolveEnv(cfg.Env, lookupSecretStore())
	if err != nil {
		return setup.Component{}, err
	}
	return setup.Component{
		Name:          cfg.ContainerName,
		Why:           "magpie 网关（llm-metric-system 的指标数据源）",
		Image:         cfg.Image,
		Ports:         []int{cfg.HostPort},
		ContainerPort: cfg.ContainerPort,
		Volumes:       append([]string{}, cfg.Volumes...),
		Env:           env,
		HealthPath:    cfg.HealthPath,
		Builtin:       true,
	}, nil
}

// resolveEnv 把 "K=secret:name" / "K=env:VAR" 解析成 "K=真实值"；普通值原样保留。
// 错误只带键名，不带值（凭据不外泄）。
func resolveEnv(env []string, store connectors.SecretStore) ([]string, error) {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, kv)
			continue
		}
		if strings.HasPrefix(v, "secret:") || strings.HasPrefix(v, "env:") {
			got, err := connectors.ResolveSecret(v, store, nil)
			if err != nil {
				return nil, fmt.Errorf("env %s 凭据解析失败: %w", k, err)
			}
			out = append(out, k+"="+got)
			continue
		}
		out = append(out, kv)
	}
	return out, nil
}

// sortedKeys map 键排序（稳定响应/测试）。
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// DiscoverModels accepts a gateway root or an existing API base. Never use the
// web/metrics credential, an alternate host or any caller-provided path.
func DiscoverModels(ctx context.Context, client *http.Client, base, key string) modelprovider.Discovery {
	base = strings.TrimRight(base, "/")
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	return modelprovider.Discover(ctx, client, base, key)
}
