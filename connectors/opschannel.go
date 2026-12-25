// opschannel.go —— ConnectorOps 三通道执行器（core_design/concepts/node-execute.md v2 §1）。
//
// 三通道（dispatch=interface|cli|http）——彻底分离、可插拔，与 NodeExecuteOps 零复用：
//
//	① interface：builtin 默认——Go 实现 OpsConnector interface 随 core 编译，进程内 Invoke；
//	② cli：core 与一般第三方默认——独立可执行（任意语言），<binary> <op> --payload-file -
//	   （stdin/stdout JSON 信封，exit 0=成功）；授权=直接使用（本机进程信任）；
//	③ http：Sybran 系默认（docker/k8s pod）——POST /ops/<op> JSON 信封 + 默认 HMAC 签名协议
//	   （见 opsauth.go）；key 从 spec.auth 或部署配置面取，绝不进信封/日志。
//
// 信封（CLI/HTTP 共用）：入站 {op, scheme, payload}，出站 {ok, result, error, decision}；
// exit 0 但 ok=false=显式失败（缺口可见不静默）。本文件只做**调用/协议**，契约对账由
// ConnectorScheme.ValidateResponse 负责（调用方在拿到 result 后执行）。
package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// OpsEnvelope 入站信封（CLI stdin / HTTP POST body，UTF-8 JSON）。
type OpsEnvelope struct {
	Op      string          `json:"op"`
	Scheme  string          `json:"scheme,omitempty"`  // ops_scheme_name（HTTP 签名绑定；CLI 可空）
	Payload json.RawMessage `json:"payload"`           // op 参数（JSON 对象）
	Runtime json.RawMessage `json:"runtime,omitempty"` // local CLI only, resolved by the runtime
}

// OpsResultEnvelope 出站信封（CLI stdout / HTTP response body）。
type OpsResultEnvelope struct {
	OK       bool            `json:"ok"`
	Result   json.RawMessage `json:"result,omitempty"`
	Error    string          `json:"error,omitempty"`
	Decision string          `json:"decision,omitempty"`
}

// channelBodyMax 出站响应体上限（1MiB——与调试面同口径，超限截断防异常大结果占内存）。
const channelBodyMax = 1 << 20

// ChannelSpec 执行器装配参数（dispatch 三路互斥，缺席字段按路别必填校验）。
type ChannelSpec struct {
	Dispatch  string        `json:"dispatch"`            // interface|cli|http（空=interface）
	Connector string        `json:"connector,omitempty"` // interface：注册表名
	Binary    string        `json:"binary,omitempty"`    // cli：可执行路径（任意语言）
	BaseURL   string        `json:"baseURL,omitempty"`   // http：服务基址（如 http://pod:8080）
	Scheme    string        `json:"scheme,omitempty"`    // ops_scheme_name（http 签名绑定/契约名）
	Token     string        `json:"token,omitempty"`     // http 签名 token
	Key       string        `json:"-"`                   // http 签名 key（绝不序列化）
	KeyEnv    string        `json:"keyEnv,omitempty"`    // http key 环境变量引用（env:NAME 或 NAME）
	Timeout   time.Duration `json:"-"`                   // cli/http 超时（<=0=缺省）
	Env       []string      `json:"-"`                   // cli：子进程额外环境变量（KEY=VALUE，调用方解析引用形态后注入）
}

// ResolveKey 取签名 key：显式 Key 优先，其次 KeyEnv 指向的环境变量（引用式，声明面不落明文）。
func (c ChannelSpec) ResolveKey() string {
	if k := strings.TrimSpace(c.Key); k != "" {
		return k
	}
	name := strings.TrimSpace(c.KeyEnv)
	if name == "" {
		return ""
	}
	name = strings.TrimPrefix(name, "env:")
	return os.Getenv(name)
}

// ChannelExecutor 单 op 执行面（三通道共同最小契约）。
type ChannelExecutor interface {
	Invoke(ctx context.Context, op string, payload []byte) ([]byte, error)
}

// NewChannelExecutor 按 dispatch 装配执行器（未知通道/缺必填参数=显式错误，不静默退化）。
func NewChannelExecutor(spec ChannelSpec) (ChannelExecutor, error) {
	d := spec.Dispatch
	if d == "" {
		d = DispatchInterface
	}
	switch d {
	case DispatchInterface:
		c, ok := LookupOpsConnector(spec.Connector)
		if !ok {
			return nil, fmt.Errorf("interface 通道连接器 %q 未注册", spec.Connector)
		}
		return &InterfaceChannel{Connector: c}, nil
	case DispatchCLI:
		if strings.TrimSpace(spec.Binary) == "" {
			return nil, fmt.Errorf("cli 通道缺 binary（独立可执行路径）")
		}
		return &CLIChannel{Binary: spec.Binary, Timeout: spec.Timeout, Env: spec.Env}, nil
	case DispatchHTTP:
		if strings.TrimSpace(spec.BaseURL) == "" {
			return nil, fmt.Errorf("http 通道缺 baseURL")
		}
		if strings.TrimSpace(spec.Scheme) == "" {
			return nil, fmt.Errorf("http 通道缺 scheme（ops_scheme_name 绑定）")
		}
		if spec.ResolveKey() == "" {
			return nil, fmt.Errorf("http 通道缺签名 key（spec.auth 或部署配置面——init 命令默认生成）")
		}
		return &HTTPChannel{
			BaseURL: spec.BaseURL, Scheme: spec.Scheme, Token: spec.Token,
			Key: spec.ResolveKey(), Timeout: spec.Timeout,
		}, nil
	default:
		return nil, fmt.Errorf("dispatch %q 不合法（interface|cli|http）", d)
	}
}

// InterfaceChannel builtin interface 通道（进程内 OpsConnector，五方法契约）。
type InterfaceChannel struct {
	Connector OpsConnector
}

// Invoke 实现 ChannelExecutor（op 不在声明集=显式失败，同 ops 桥口径）。
func (c *InterfaceChannel) Invoke(ctx context.Context, op string, payload []byte) ([]byte, error) {
	if c == nil || c.Connector == nil {
		return nil, fmt.Errorf("interface 通道连接器缺席")
	}
	if !HasOp(c.Connector, op) {
		return nil, fmt.Errorf("op %s 不在 %s 声明集", op, c.Connector.Type())
	}
	return c.Connector.Invoke(ctx, op, payload)
}

// CLIChannel 第三方 CLI 通道（独立可执行，本机进程信任，stdin/stdout 信封）。
type CLIChannel struct {
	Binary  string
	Timeout time.Duration
	Env     []string // 子进程额外环境变量（KEY=VALUE；引用形态由调用方解析后注入，不在本层解析）
}

// Invoke 实现 ChannelExecutor：<binary> <op> --payload-file -，stdin 入站信封，
// stdout 出站信封；exit 0=成功，非 0=失败（stderr 有界回显，不含凭据）。
func (c *CLIChannel) Invoke(ctx context.Context, op string, payload []byte) ([]byte, error) {
	if c == nil {
		return nil, fmt.Errorf("cli 通道缺 binary")
	}
	return c.invoke(ctx, op, payload, nil, c.Env)
}

// InvokeWithEnv reuses the executor while keeping resolved credentials per call.
func (c *CLIChannel) InvokeWithEnv(ctx context.Context, op string, payload []byte, env []string) ([]byte, error) {
	return c.invoke(ctx, op, payload, nil, env)
}

// InvokeWithRuntime delivers private runtime configuration over the local stdin pipe.
func (c *CLIChannel) InvokeWithRuntime(ctx context.Context, op string, payload, runtime json.RawMessage) ([]byte, error) {
	return c.invoke(ctx, op, payload, runtime, nil)
}

func (c *CLIChannel) invoke(ctx context.Context, op string, payload, runtime json.RawMessage, environment []string) ([]byte, error) {
	if c == nil || strings.TrimSpace(c.Binary) == "" {
		return nil, fmt.Errorf("cli 通道缺 binary")
	}
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	env := OpsEnvelope{Op: op, Payload: payload, Runtime: runtime}
	if len(env.Payload) == 0 {
		env.Payload = json.RawMessage(`{}`)
	}
	in, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("cli 信封编码失败: %w", err)
	}
	cmd := exec.CommandContext(ctx, c.Binary, op, "--payload-file", "-")
	if len(runtime) > 0 {
		isolateRuntime(cmd)
	}
	if len(environment) > 0 {
		cmd.Env = append(os.Environ(), environment...)
	}
	cmd.Stdin = bytes.NewReader(in)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("cli %s/%s 执行失败: %w: %s", c.Binary, op, err, boundedStderr(errBuf.Bytes()))
	}
	return decodeResultEnvelope(out.Bytes(), "cli "+c.Binary+"/"+op)
}

// HTTPChannel 第三方 HTTP 通道（docker/k8s pod 默认；POST /ops/<op> + HMAC 签名）。
type HTTPChannel struct {
	BaseURL string
	Scheme  string // ops_scheme_name（签名第三参，防跨 scheme 重放）
	Token   string
	Key     string
	Client  *http.Client
	Timeout time.Duration
}

// Invoke 实现 ChannelExecutor：签名头 + token/ts 头随信封同发，响应按出站信封拆封。
func (c *HTTPChannel) Invoke(ctx context.Context, op string, payload []byte) ([]byte, error) {
	if c == nil || strings.TrimSpace(c.BaseURL) == "" {
		return nil, fmt.Errorf("http 通道缺 baseURL")
	}
	if c.ResolveKey() == "" {
		return nil, fmt.Errorf("http 通道缺签名 key")
	}
	client := c.Client
	if client == nil {
		timeout := c.Timeout
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
		client = http.DefaultClient
	}
	env := OpsEnvelope{Op: op, Scheme: c.Scheme, Payload: payload}
	if len(env.Payload) == 0 {
		env.Payload = json.RawMessage(`{}`)
	}
	body, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("http 信封编码失败: %w", err)
	}
	endpoint := strings.TrimRight(c.BaseURL, "/") + "/ops/" + url.PathEscape(op)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("http 请求构建失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	ts := time.Now().Unix()
	req.Header.Set("Authorization", SignRequest(c.Key, c.Token, ts, c.Scheme))
	req.Header.Set(OpsTokenHeader, c.Token)
	req.Header.Set(OpsTimestampHeader, strconv.FormatInt(ts, 10))
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http %s 调用失败: %w", endpoint, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, channelBodyMax+1))
	if err != nil {
		return nil, fmt.Errorf("http 响应读取失败: %w", err)
	}
	if len(raw) > channelBodyMax {
		return nil, fmt.Errorf("http 响应超上限（1MiB）")
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, boundedStderr(raw))
	}
	return decodeResultEnvelope(raw, "http "+op)
}

func (c *HTTPChannel) ResolveKey() string {
	if c == nil {
		return ""
	}
	return c.Key
}

// decodeResultEnvelope 出站信封拆封：有 ok 字段→按 ok/error/result 解释；无 ok 字段=
// 原始 JSON 直返（兼容既有 builtin 结果——零翻转）。
func decodeResultEnvelope(raw []byte, where string) ([]byte, error) {
	trimmed := bytes.TrimSpace(raw)
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &probe); err != nil || probe == nil {
		return nil, fmt.Errorf("%s 出站非 JSON 信封: %s", where, boundedStderr(raw))
	}
	if _, has := probe["ok"]; !has {
		return trimmed, nil // 原始 JSON 结果透传（既有实现不包装）
	}
	var env OpsResultEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, fmt.Errorf("%s 出站信封不可解析: %w", where, err)
	}
	if !env.OK {
		msg := env.Error
		if msg == "" {
			msg = "出站信封 ok=false（无错误词）"
		}
		return nil, errors.New(where + ": " + msg)
	}
	if len(env.Result) > 0 && string(env.Result) != "null" {
		return env.Result, nil
	}
	return trimmed, nil
}

// boundedStderr 错误文本有界化（防凭据/异常大输出回显）。
func boundedStderr(raw []byte) string {
	s := strings.TrimSpace(strings.ReplaceAll(string(raw), "\n", " "))
	if len(s) > 240 {
		return s[:240] + "…"
	}
	return s
}
