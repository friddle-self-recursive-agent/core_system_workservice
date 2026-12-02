// network.go —— 全局网络出口 / 镜像源的安装面消费（issue #250）。
//
// 用户裁决（2026-12-02 #250）：镜像源定成独立 Kind=MirrorSource（不再是 Provider
// kind=network 的子类），网络代理仍是 Provider kind=network。两个对象都只声明
// 全局配置，不在对象里存明文凭据：
//   - Provider/global/<name>  spec.kind=network  spec.config.proxy{http,https,noProxy}
//     spec.config.dns.servers  spec.config.mirror{dockerRegistry,npm,go,apt}
//   - MirrorSource/global/<name> spec.dockerRegistry/npm/go/apt
//
// 安装器消费口径（本文件）：
//   - 新建安装任务时解析在册对象，把 HTTP_PROXY/HTTPS_PROXY/NO_PROXY 注入每个组件的
//     Env（组件自己声明的同名 env 优先，不覆盖用户显式配置）；
//   - docker registry mirror 交给执行面（DockerExec.SetRegistryMirror）在 pull 时改写
//     镜像地址；只改写 Docker Hub 引用，其它 registry 原样保留（不凭空假设镜像存在）。
//
// 读对象失败=按「没有全局网络配置」降级，安装照跑；解析不到的坏 YAML 不阻塞安装，
// 但会在 State.Network.Warnings 里留一行，让页面能解释「为什么这次没带上代理」。
package setup

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// ObjectReader 安装面对象读半边（repository.ObjectSource 满足；nil=不读全局配置）。
type ObjectReader interface {
	Get(ctx context.Context, kind, scope, name string) (*repository.Object, error)
	List(ctx context.Context, kind, scope string) ([]*repository.Object, error)
}

// NetworkConfig 本次安装解析出的全局网络配置（State.Network 可读投影，零凭据）。
type NetworkConfig struct {
	Provider       string   `json:"provider,omitempty"`       // 选用的 Provider kind=network 名
	Proxy          string   `json:"proxy,omitempty"`          // 注入 HTTP(S)_PROXY 的地址
	NoProxy        []string `json:"noProxy,omitempty"`        // 注入 NO_PROXY 的清单
	MirrorSource   string   `json:"mirrorSource,omitempty"`   // 选用的 MirrorSource 名（或 network Provider 的内嵌 mirror）
	DockerRegistry string   `json:"dockerRegistry,omitempty"` // registry mirror 前缀
	NPM            string   `json:"npm,omitempty"`
	Go             string   `json:"go,omitempty"`
	Apt            string   `json:"apt,omitempty"`
	Warnings       []string `json:"warnings,omitempty"`
	// proxyRaw 注入 env 用的原值（State 投影里的 Proxy 已去 userinfo，凭据只进容器 env）。
	proxyRaw string
}

// Empty 是否没有任何可消费配置（页面据此显示「未配置」）。
func (n NetworkConfig) Empty() bool {
	return n.Proxy == "" && n.DockerRegistry == "" && n.NPM == "" && n.Go == "" && n.Apt == ""
}

// stringList 兼容 YAML 里字符串/数组两种 noProxy/servers 写法。
type stringList []string

func (s *stringList) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		var v string
		if err := node.Decode(&v); err != nil {
			return err
		}
		*s = splitCSV(v)
		return nil
	case yaml.SequenceNode:
		var vs []string
		if err := node.Decode(&vs); err != nil {
			return err
		}
		*s = splitCSV(strings.Join(vs, ","))
		return nil
	default:
		return nil
	}
}

func splitCSV(v string) stringList {
	var out []string
	for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// networkObject 只取安装面关心的字段（未知字段忽略）。
type networkObject struct {
	Spec struct {
		Kind   string `yaml:"kind"`
		Config struct {
			Proxy struct {
				HTTP    string     `yaml:"http"`
				HTTPS   string     `yaml:"https"`
				NoProxy stringList `yaml:"noProxy"`
			} `yaml:"proxy"`
			DNS struct {
				Servers stringList `yaml:"servers"`
			} `yaml:"dns"`
			Mirror struct {
				DockerRegistry string `yaml:"dockerRegistry"`
				NPM            string `yaml:"npm"`
				Go             string `yaml:"go"`
				Apt            string `yaml:"apt"`
			} `yaml:"mirror"`
		} `yaml:"config"`
	} `yaml:"spec"`
	// MirrorSource 的字段在 spec 顶层。
	DockerRegistry string `yaml:"dockerRegistry"`
	NPM            string `yaml:"npm"`
	Go             string `yaml:"go"`
	Apt            string `yaml:"apt"`
}

func parseNetworkObject(raw []byte) (networkObject, error) {
	var o networkObject
	if err := yaml.Unmarshal(raw, &o); err != nil {
		return networkObject{}, err
	}
	// MirrorSource 的 spec 顶层字段落在匿名结构外的 spec 里；用二次解析兜底。
	var top struct {
		Spec struct {
			DockerRegistry string `yaml:"dockerRegistry"`
			NPM            string `yaml:"npm"`
			Go             string `yaml:"go"`
			Apt            string `yaml:"apt"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(raw, &top); err == nil {
		if o.DockerRegistry == "" {
			o.DockerRegistry = top.Spec.DockerRegistry
		}
		if o.NPM == "" {
			o.NPM = top.Spec.NPM
		}
		if o.Go == "" {
			o.Go = top.Spec.Go
		}
		if o.Apt == "" {
			o.Apt = top.Spec.Apt
		}
	}
	return o, nil
}

// resolveNetwork 从对象库解析全局网络配置（确定性：按名字排序取首个可用项）。
func (s *Service) resolveNetwork(ctx context.Context) NetworkConfig {
	var out NetworkConfig
	if s.Objects == nil {
		return out
	}
	providers, err := s.Objects.List(ctx, "Provider", "global")
	if err != nil {
		out.Warnings = append(out.Warnings, "读 Provider 清单失败："+err.Error())
	} else {
		sort.Slice(providers, func(i, j int) bool { return providers[i].Name < providers[j].Name })
		for _, p := range providers {
			o, perr := parseNetworkObject(p.Content)
			if perr != nil {
				out.Warnings = append(out.Warnings, "Provider/"+p.Name+" YAML 解析失败："+perr.Error())
				continue
			}
			if strings.TrimSpace(o.Spec.Kind) != "network" {
				continue
			}
			proxy := strings.TrimSpace(o.Spec.Config.Proxy.HTTPS)
			if proxy == "" {
				proxy = strings.TrimSpace(o.Spec.Config.Proxy.HTTP)
			}
			if out.Provider == "" && (proxy != "" || strings.TrimSpace(o.Spec.Config.Mirror.DockerRegistry) != "") {
				out.Provider = p.Name
				out.Proxy = proxy
				out.NoProxy = append([]string(nil), o.Spec.Config.Proxy.NoProxy...)
				out.DockerRegistry = strings.TrimSpace(o.Spec.Config.Mirror.DockerRegistry)
				out.NPM = strings.TrimSpace(o.Spec.Config.Mirror.NPM)
				out.Go = strings.TrimSpace(o.Spec.Config.Mirror.Go)
				out.Apt = strings.TrimSpace(o.Spec.Config.Mirror.Apt)
			}
		}
	}
	mirrors, err := s.Objects.List(ctx, "MirrorSource", "global")
	if err != nil {
		out.Warnings = append(out.Warnings, "读 MirrorSource 清单失败："+err.Error())
	} else {
		sort.Slice(mirrors, func(i, j int) bool { return mirrors[i].Name < mirrors[j].Name })
		for _, m := range mirrors {
			o, perr := parseNetworkObject(m.Content)
			if perr != nil {
				out.Warnings = append(out.Warnings, "MirrorSource/"+m.Name+" YAML 解析失败："+perr.Error())
				continue
			}
			if strings.TrimSpace(o.DockerRegistry) == "" && o.NPM == "" && o.Go == "" && o.Apt == "" {
				continue
			}
			out.MirrorSource = m.Name
			// 独立 MirrorSource 优先于 network Provider 的内嵌 mirror（用户显式建模=更强意图）。
			if v := strings.TrimSpace(o.DockerRegistry); v != "" {
				out.DockerRegistry = v
			}
			if v := strings.TrimSpace(o.NPM); v != "" {
				out.NPM = v
			}
			if v := strings.TrimSpace(o.Go); v != "" {
				out.Go = v
			}
			if v := strings.TrimSpace(o.Apt); v != "" {
				out.Apt = v
			}
			break
		}
	}
	out.proxyRaw = out.Proxy
	out.Proxy = sanitizeProxyForState(out.Proxy)
	return out
}

// sanitizeProxyForState 状态投影不带 URL 里的用户名/密码（env 仍用原值注入）。
func sanitizeProxyForState(raw string) string {
	if raw == "" {
		return ""
	}
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if at := strings.Index(rest, "@"); at >= 0 {
			return raw[:i+3] + rest[at+1:]
		}
	}
	return raw
}

// networkEnv 代理地址 → 容器环境变量（已有同名声明由组件自己持有，调用方先过滤）。
func networkEnv(nc NetworkConfig) []string {
	proxy := nc.proxyRaw
	if proxy == "" {
		proxy = nc.Proxy
	}
	if proxy == "" {
		return nil
	}
	out := []string{"HTTP_PROXY=" + proxy, "HTTPS_PROXY=" + proxy}
	if len(nc.NoProxy) > 0 {
		out = append(out, "NO_PROXY="+strings.Join(nc.NoProxy, ","))
	}
	return out
}

// applyNetworkToComponents 把全局网络配置落到组件 Env（组件显式声明同名 env 优先）。
func applyNetworkToComponents(comps []Component, nc NetworkConfig) []Component {
	env := networkEnv(nc)
	if len(env) == 0 {
		return comps
	}
	out := make([]Component, len(comps))
	copy(out, comps)
	for i := range out {
		have := map[string]bool{}
		for _, kv := range out[i].Env {
			if k := strings.TrimSpace(strings.SplitN(kv, "=", 2)[0]); k != "" {
				have[strings.ToUpper(k)] = true
			}
		}
		for _, kv := range env {
			k := strings.ToUpper(strings.SplitN(kv, "=", 2)[0])
			if have[k] {
				continue
			}
			out[i].Env = append(out[i].Env, kv)
			have[k] = true
		}
	}
	return out
}

// NetworkSummary 页面/日志可读一行（不含凭据）。
func (n NetworkConfig) Summary() string {
	parts := make([]string, 0, 3)
	if n.Proxy != "" {
		parts = append(parts, "proxy="+n.Proxy)
	}
	if n.DockerRegistry != "" {
		parts = append(parts, "dockerRegistry="+n.DockerRegistry)
	}
	if n.MirrorSource != "" {
		parts = append(parts, "mirror="+n.MirrorSource)
	}
	if len(parts) == 0 {
		return "未配置全局网络出口/镜像源"
	}
	return strings.Join(parts, "；")
}

// networkWarningsLine 供安装 lastError/detail 之外的诚实提示（当前仅测试/日志使用）。
func networkWarningsLine(n NetworkConfig) string {
	if len(n.Warnings) == 0 {
		return ""
	}
	return fmt.Sprintf("网络配置告警 %d 条：%s", len(n.Warnings), strings.Join(n.Warnings, "；"))
}
