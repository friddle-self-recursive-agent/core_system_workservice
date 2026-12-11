// User.auth.tokenRefs connector references verify login credentials using the
// CLI connector or the independent HTTP user-directory gateway.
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

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"gopkg.in/yaml.v3"
)

// connectorAuthBridge usersys.ConnectorAuthFace 实现（cored 装配侧注入 usersys.New）。
type connectorAuthBridge struct {
	repo    connectorOpsSource
	secrets secretResolver // secret: 词形解析面（nil=env 声明含 secret: 引用时显式报错不外呼）
}

// secretResolver 部署侧秘密库解析面（*secretstore.Store 同形——避免叶子包依赖方向反转）。
type secretResolver interface {
	Resolve(source string) (string, error)
}

// connectorOpsSource ConnectorOps 声明读面（repository.Repository / 文档库读半边同形）。
type connectorOpsSource interface {
	Get(ctx context.Context, kind, scope, name string) (*repository.Object, error)
	List(ctx context.Context, kind, scope string) ([]*repository.Object, error)
}

// newConnectorAuthBridge 装配（repo 缺席=nil face——connector: 词形一律不命中，fail-closed）。
func newConnectorAuthBridge(repo connectorOpsSource, secrets secretResolver) *connectorAuthBridge {
	if repo == nil {
		return nil
	}
	return &connectorAuthBridge{repo: repo, secrets: secrets}
}

// connectorAuthTimeout 单次 connector 实时认证上限（LDAP bind 常规秒级；超时=显式失败不重试——
// 重试只会重放凭据）。
const connectorAuthTimeout = 15 * time.Second

type connectorAuthConfig struct {
	Config map[string]any `yaml:"config"`
	Spec   struct {
		Config map[string]any `yaml:"config"`
	} `yaml:"spec"`
}

func (c connectorAuthConfig) value(key string) string {
	for _, config := range []map[string]any{c.Spec.Config, c.Config} {
		if value, ok := config[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (b *connectorAuthBridge) config(ctx context.Context, name string) (connectorAuthConfig, error) {
	var config connectorAuthConfig
	objs, err := b.repo.List(ctx, "ConnectorOps", "")
	if err != nil {
		return config, fmt.Errorf("读取 ConnectorOps 声明失败: %w", err)
	}
	found := false
	for _, obj := range objs {
		if obj == nil || obj.Name != name {
			continue
		}
		if found {
			return config, fmt.Errorf("ConnectorOps %s 在多个作用域中同名", name)
		}
		if err := yaml.Unmarshal(obj.Content, &config); err != nil {
			return config, fmt.Errorf("ConnectorOps %s 声明不可解析", name)
		}
		found = true
	}
	return config, nil
}

func (b *connectorAuthBridge) Auth(ctx context.Context, connector, op, user, password string) error {
	if b == nil || b.repo == nil {
		return fmt.Errorf("connector 认证桥未装配")
	}
	ctx, cancel := context.WithTimeout(ctx, connectorAuthTimeout)
	defer cancel()
	config, err := b.config(ctx, connector)
	if err != nil {
		return err
	}
	var result []byte
	mode := config.value("mode")
	switch mode {
	case "http":
		if op != "user-auth" {
			return fmt.Errorf("用户目录 HTTP 认证只支持 user-auth")
		}
		result, err = b.authHTTP(ctx, config, user, password)
	case "", "cli":
		binary := config.value("binary")
		if binary == "" {
			return fmt.Errorf("connector %s 的 cli 通道 binary 未声明", connector)
		}
		env, envErr := b.resolveEnv(config)
		if envErr != nil {
			return envErr
		}
		executor := &connectors.CLIChannel{Binary: binary, Env: env}
		payload, _ := json.Marshal(map[string]string{"user": user, "uid": user, "password": password})
		result, err = executor.Invoke(ctx, op, payload)
	default:
		return fmt.Errorf("connector %s 认证通道未受支持", connector)
	}
	if err != nil {
		// Transport errors can contain a backend response. Keep login errors credential-free.
		return fmt.Errorf("connector %s/%s 实时认证失败", connector, op)
	}
	var reply struct {
		Authenticated *bool `json:"authenticated"`
	}
	decoded := json.Unmarshal(result, &reply) == nil
	if mode == "http" && (!decoded || reply.Authenticated == nil) ||
		decoded && reply.Authenticated != nil && !*reply.Authenticated {
		return fmt.Errorf("connector %s/%s 认证未通过", connector, op)
	}
	return nil
}

func (b *connectorAuthBridge) authHTTP(ctx context.Context, config connectorAuthConfig, user, password string) ([]byte, error) {
	endpoint, err := url.Parse(config.value("baseURL"))
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
		endpoint.RawQuery != "" || endpoint.Fragment != "" ||
		(endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, fmt.Errorf("用户目录 HTTP 网关地址无效")
	}
	var token string
	tokenRef := config.value("tokenRef")
	switch {
	case strings.HasPrefix(tokenRef, "secret:") && b.secrets != nil:
		token, err = b.secrets.Resolve(tokenRef)
	case strings.HasPrefix(tokenRef, "env:"):
		token = os.Getenv(strings.TrimPrefix(tokenRef, "env:"))
	}
	if err != nil || strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("用户目录 HTTP 网关凭据无法解析")
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/ops/user-auth"
	endpoint.RawPath = ""
	payload, _ := json.Marshal(map[string]string{"uid": user, "password": password})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("用户目录 HTTP 网关返回 %d", response.StatusCode)
	}
	const responseLimit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, responseLimit+1))
	if err != nil || len(data) > responseLimit {
		return nil, fmt.Errorf("用户目录 HTTP 网关响应不可读")
	}
	var envelope connectors.OpsResultEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil || !envelope.OK {
		return nil, fmt.Errorf("用户目录 HTTP 网关拒绝认证")
	}
	return envelope.Result, nil
}

// resolveEnv merges CLI environment declarations with spec.config taking precedence.
func (b *connectorAuthBridge) resolveEnv(decl connectorAuthConfig) ([]string, error) {
	merged := map[string]any{}
	if m, _ := decl.Config["env"].(map[string]any); m != nil {
		for k, v := range m {
			merged[k] = v
		}
	}
	if m, _ := decl.Spec.Config["env"].(map[string]any); m != nil {
		for k, v := range m {
			merged[k] = v
		}
	}
	if len(merged) == 0 {
		return nil, nil
	}
	var out []string
	for k, rv := range merged {
		ref, _ := rv.(string)
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return nil, fmt.Errorf("env %s: 声明值空", k)
		}
		switch {
		case strings.HasPrefix(ref, "secret:"):
			if b.secrets == nil {
				return nil, fmt.Errorf("env %s: secret 引用 %q 无法解析（秘密库未装配）", k, ref)
			}
			v, err := b.secrets.Resolve(ref)
			if err != nil {
				return nil, fmt.Errorf("env %s: %w", k, err)
			}
			out = append(out, k+"="+v)
		case strings.HasPrefix(ref, "env:"):
			v := os.Getenv(strings.TrimPrefix(ref, "env:"))
			if v == "" {
				return nil, fmt.Errorf("env %s: 环境变量未设或为空（%s）", k, ref)
			}
			out = append(out, k+"="+v)
		default:
			// 明文放行仅限非凭据端点词；凭据类键名出现明文=拒绝（声明面零明文红线）。
			if isCredentialKey(k) {
				return nil, fmt.Errorf("env %s: 凭据键不得声明明文（须 secret:/env: 引用）", k)
			}
			out = append(out, k+"="+ref)
		}
	}
	return out, nil
}

// isCredentialKey 凭据类环境变量键名（明文红线名单；端点/标识词不在列）。
func isCredentialKey(k string) bool {
	up := strings.ToUpper(k)
	return strings.Contains(up, "PASS") || strings.Contains(up, "SECRET") ||
		strings.Contains(up, "TOKEN") || strings.Contains(up, "KEY") || strings.Contains(up, "CRED")
}
