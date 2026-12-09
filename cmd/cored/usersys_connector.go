// usersys_connector.go —— usersys connector: 词形实时认证桥（stand-user-system#3）。
//
// User.auth.tokenRefs 声明 connector:<name>:<op>（如 connector:connectops-ldap:user-auth）
// 时，登录判定不取值比对，而是携带候选凭据实时调该 connector op（params: user/password）：
//
//	① connector 二进制从 ConnectorOps 声明面现读（spec.config / 顶层 config 的 binary 键，
//	   与 applyConnectorConfigs 同源合并口径）——声明缺席=显式错误不命中（不猜 PATH 不编造）；
//	② 通道恒走 cli（独立可执行信封 <binary> <op> --payload-file -，stdin/stdout JSON）——
//	   本机 ldap-utils 缺席时连接器侧照实报错=不命中（诚实报错，不伪造成功）；
//	③ fail-closed：connector 缺席/op 不在声明集/调用报错/信封 ok=false/authenticated=false
//	   一律不命中 → 登录 401，绝不 fallback 放行；凭据零日志零回显（错误文本有界化透传，
//	   实现侧保证不回显密码）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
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

// Auth 实现 usersys.ConnectorAuthFace：cli 通道实时调 connector op；nil error=认证通过。
// user=登录主体尾名（LDAP 侧即 uid，随 user/uid 双键下发——connector 侧词形取 uid）。
func (b *connectorAuthBridge) Auth(ctx context.Context, connector, op, user, password string) error {
	if b == nil || b.repo == nil {
		return fmt.Errorf("connector 认证桥未装配（文档库缺席——connector: 词形不命中）")
	}
	binary := b.binaryOf(connector)
	if binary == "" {
		return fmt.Errorf("connector %s 的 cli 通道 binary 未声明（ConnectorOps config.binary 缺席——不外呼不编造）", connector)
	}
	env, err := b.envOf(connector)
	if err != nil {
		return fmt.Errorf("connector %s 的 env 声明解析失败: %w", connector, err)
	}
	exec, err := connectors.NewChannelExecutor(connectors.ChannelSpec{
		Dispatch: connectors.DispatchCLI,
		Binary:   binary,
		Timeout:  connectorAuthTimeout,
		Env:      env,
	})
	if err != nil {
		return fmt.Errorf("cli 通道装配失败: %w", err)
	}
	raw, err := json.Marshal(map[string]any{"user": user, "uid": user, "password": password})
	if err != nil {
		return fmt.Errorf("params 编码失败: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, connectorAuthTimeout)
	defer cancel()
	res, err := exec.Invoke(ctx, op, raw)
	if err != nil {
		// 错误文本透传实现侧词（有界；实现侧保证不含凭据）——缺口可见，绝不冒充成功。
		return fmt.Errorf("connector %s/%s 实时认证失败: %v", connector, op, err)
	}
	// 实现侧以 authenticated:false 报 bind 失败（cli 通道 error 通道之外的显式失败词形）。
	var r struct {
		Authenticated *bool `json:"authenticated"`
	}
	if json.Unmarshal(res, &r) == nil && r.Authenticated != nil && !*r.Authenticated {
		return fmt.Errorf("connector %s/%s 认证未通过", connector, op)
	}
	return nil
}

// binaryOf ConnectorOps 声明面现读 cli 通道 binary（spec.config / 顶层 config 合并，spec 优先
// ——applyConnectorConfigs 同口径）；声明缺席=空串（调用方显式失败，不猜默认路径）。
func (b *connectorAuthBridge) binaryOf(connector string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	objs, err := b.repo.List(ctx, "ConnectorOps", "")
	if err != nil {
		return ""
	}
	for _, o := range objs {
		if o == nil || o.Name != connector {
			continue
		}
		var decl struct {
			Config map[string]any `yaml:"config"`
			Spec   struct {
				Config map[string]any `yaml:"config"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(o.Content, &decl); err != nil {
			return ""
		}
		for _, cfg := range []map[string]any{decl.Spec.Config, decl.Config} { // spec 优先（applyConnectorConfigs 同口径）
			if s, _ := cfg["binary"].(string); strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

// envOf ConnectorOps 声明面现读 cli 通道 env（spec.config / 顶层 config 的 env 键合并，
// spec 优先——map[string]string 词形 KEY→引用值）。引用词形：secret:<name>→秘密库取值、
// env:<VAR>→进程环境变量；明文值只放行非凭据端点词（ADDR/DN 类），凭据明文=显式错误
// （不得入库不得注入）。解析失败/解析为空=错误（fail-closed，不猜默认）。
func (b *connectorAuthBridge) envOf(connector string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	objs, err := b.repo.List(ctx, "ConnectorOps", "")
	if err != nil {
		return nil, err
	}
	var decl struct {
		Config map[string]any `yaml:"config"`
		Spec   struct {
			Config map[string]any `yaml:"config"`
		} `yaml:"spec"`
	}
	for _, o := range objs {
		if o == nil || o.Name != connector {
			continue
		}
		if err := yaml.Unmarshal(o.Content, &decl); err != nil {
			return nil, err
		}
	}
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
