// model_provider_status.go —— 模型账号（Provider）状态复查的注册实现。
//
// 认领形态与模型池装配同一准入（modelPoolAccount）：独立 bearer 账号、HTTPS 根地址、
// 已声明默认模型；其余 Provider 形态（machine/proxy/network……）不认领，观察只随真实
// 调用更新。向成员自己的根地址发一次最小推理请求，调用方不能传入路径、模型或提示词，
// 不跟随重定向；成功返回 model-confirmed，失败按真实调用的同一词表给出原因
// （docs/model-providers.md §池成员状态巡检）。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/poolstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"golang.org/x/net/http/httpguts"
	"gopkg.in/yaml.v3"
)

const (
	// modelProbeTimeout 单次最小推理请求超时。
	modelProbeTimeout = 20 * time.Second
	// modelProbeHeaderMax / modelProbeHeaderSize 限制声明面体量。
	modelProbeHeaderMax  = 8
	modelProbeHeaderSize = 512
)

// modelProbeReservedHeaders 由平台决定，声明了也不发送：认证、内容类型和连接控制。
var modelProbeReservedHeaders = map[string]bool{
	"authorization": true, "content-type": true, "content-length": true, "host": true,
	"connection": true, "transfer-encoding": true, "cookie": true, "proxy-authorization": true,
	"te": true, "trailer": true, "upgrade": true,
}

// modelAccountProbe 模型账号池成员的状态复查，实现 poolstatus.Probe。
type modelAccountProbe struct {
	secrets secretResolver
	client  *http.Client
	logf    func(string, ...any)
}

// CheckStatus 实现 poolstatus.Probe。reason 为空且 claimed=true 表示本轮明确跳过
// （如 probeHeaders 声明无效），观察不动。
func (p modelAccountProbe) CheckStatus(ctx context.Context, member poolstatus.Member) (string, bool) {
	if member.Object == nil || member.Object.Kind != schemelib.KindProvider {
		return "", false
	}
	var prov agentCLIProvider
	if yaml.Unmarshal(member.Object.Content, &prov) != nil || !modelPoolAccount(prov) || !providerAllowed(ctx, prov.Spec.System) {
		return "", false
	}
	headers, err := modelProbeHeaders(prov.Spec.Config.ProbeHeaders)
	if err != nil {
		p.logf("池成员巡检 %s: config.probeHeaders 无效，跳过复查: %v", member.Ref, err)
		return "", true
	}
	reason := "missing-credential"
	if key, err := runtimeSecret(ctx, p.secrets, prov.Spec.Auth.Secret.Source); err == nil && strings.TrimSpace(key) != "" {
		reason = modelPoolProbe(ctx, p.client, prov.Spec.Config.BaseURL, prov.Spec.Config.DefaultModel, strings.TrimSpace(key), headers)
	}
	return reason, true
}

// modelPoolAccount 与模型池装配同一准入：独立 bearer 账号、HTTPS 根地址、已声明默认模型。
func modelPoolAccount(p agentCLIProvider) bool {
	return p.Spec.Auth.Scheme == "bearer" && strings.HasPrefix(p.Spec.Auth.Secret.Source, "secret:") &&
		p.Spec.Auth.Secret.Source != "secret:" && len(p.Spec.Config.CredentialFiles) == 0 &&
		p.Spec.Config.DefaultModel != "" && strings.HasPrefix(p.Spec.Config.BaseURL, "https://")
}

// modelProbeHeaders 校验 Provider 声明的复查请求头。值是明文字面量，不解析凭据引用。
func modelProbeHeaders(declared map[string]string) (http.Header, error) {
	if len(declared) > modelProbeHeaderMax {
		return nil, fmt.Errorf("至多 %d 项，现有 %d 项", modelProbeHeaderMax, len(declared))
	}
	out := make(http.Header, len(declared))
	for name, value := range declared {
		if !httpguts.ValidHeaderFieldName(name) || modelProbeReservedHeaders[strings.ToLower(name)] {
			return nil, fmt.Errorf("%s 不可声明", name)
		}
		reference := false
		for _, prefix := range []string{"secret:", "env:", "vault:", "keychain:"} {
			reference = reference || strings.HasPrefix(value, prefix)
		}
		if len(value) > modelProbeHeaderSize || !httpguts.ValidHeaderFieldValue(value) || reference {
			return nil, fmt.Errorf("%s 的值须为不超过 %d 字节的明文", name, modelProbeHeaderSize)
		}
		out.Set(name, value)
	}
	return out, nil
}

// modelPoolProbe 向 Provider 自己的根地址发一次最小推理请求。headers 只携带
// Provider 声明的业务请求头；认证与内容类型在这里设定，不可被声明覆盖。
func modelPoolProbe(ctx context.Context, client *http.Client, base, model, key string, headers http.Header) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return "invalid-endpoint"
	}
	if strings.TrimSpace(key) == "" {
		return "missing-credential"
	}
	body, err := json.Marshal(map[string]any{
		"model":      model,
		"messages":   []map[string]string{{"role": "user", "content": "Reply with OK."}},
		"max_tokens": 1,
		"stream":     false,
	})
	if err != nil {
		return "invalid-endpoint"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "invalid-endpoint"
	}
	for name, values := range headers {
		req.Header[name] = values
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	c := http.Client{Timeout: modelProbeTimeout}
	if client != nil {
		c = *client
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil || os.IsTimeout(err) {
			return "model-timeout"
		}
		return "model-gateway"
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode == http.StatusOK {
		return "model-confirmed"
	}
	var data struct {
		Error *struct{ Code, Type string } `json:"error"`
	}
	_ = json.Unmarshal(raw, &data)
	code := ""
	if data.Error != nil {
		code = data.Error.Code
		if code == "" {
			code = data.Error.Type
		}
	}
	return modelprovider.Failure(resp.StatusCode, code)
}
