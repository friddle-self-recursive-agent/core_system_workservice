// spec.go —— 推荐组件的「可执行规格」规范化（issue #240）。
//
// 现象：向导第 4 步的组件清单是 LLM 编的文案——镜像不存在（fio/cored:latest）、容器内
// 端口与宿主端口混为一谈（nginx 容器内 80，宿主 18099→18099 必然 connection reset）、
// 没有卷/环境变量/健康路径，页面也没有就地改参数的入口。真执行第一步就挂。
//
// 本文件把「推荐」收成可执行规格：
//   - 镜像可探测（Docker Engine /distribution，缺省不假装校验过）；
//   - containerPort（容器内）与 ports（宿主）分列，已知镜像按真实端口补全；
//   - 宿主端口冲突预检（本机监听 + Docker 已发布端口），冲突端口从推荐里移除并标黄；
//   - volumes / env / healthPath 随组件走；
//   - 所有自动修正都写进 Warnings，页面可改、提交前可复验。
package setup

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strings"
)

// 镜像可拉取性状态。
const (
	ImageStateOK      = "ok"
	ImageStateMissing = "missing"
	ImageStateUnknown = "unknown"
)

// ImageProber 镜像存在性探测面（DockerExec 实现；nil=没有真执行面，一律 unknown）。
type ImageProber interface {
	ImageExists(ctx context.Context, image string) (bool, error)
}

// PortPublishedChecker Docker 已发布端口读面（宿主端口被别的容器占用时也算冲突）。
type PortPublishedChecker interface {
	PortPublished(ctx context.Context, port int) (bool, error)
}

// NormalizeComponents 把推荐/提交的组件清单规范成可执行规格，返回硬阻塞项（镜像不存在）。
// portFree 由调用方注入（本机监听 + Docker 已发布端口），nil=跳过端口预检（测试/离线面）。
// 自动修正（补 containerPort/healthPath/移除冲突端口）写进 Warnings，不静默改用户输入。
func NormalizeComponents(ctx context.Context, comps []Component, probe ImageProber, portFree func(int) bool) ([]Component, []string) {
	out := make([]Component, 0, len(comps))
	var problems []string
	for _, in := range comps {
		c := in
		c.Name = strings.TrimSpace(c.Name)
		c.Image = strings.TrimSpace(c.Image)
		c.Why = strings.TrimSpace(c.Why)
		c.Warnings = nil
		if c.Image == "" {
			c.Image = c.Name
		}
		if c.Name == "" {
			problems = append(problems, "组件缺少 name——无法生成安装步骤")
			continue
		}
		if c.ContainerPort <= 0 {
			c.ContainerPort = knownContainerPort(c.Image, c.Name)
		}
		if c.ContainerPort <= 0 && len(c.Ports) > 0 {
			c.ContainerPort = c.Ports[0]
		}
		if c.HealthPath == "" {
			c.HealthPath = knownHealthPath(c.Image, c.Name)
		}
		c.Volumes = cleanList(c.Volumes)
		c.Env = cleanList(c.Env)
		// #249：宿主侧网络配置也是可执行规格——格式不对的条目丢弃并标黄，不静默送进
		// Docker（否则会在起容器那步才报一句难懂的 400）。
		c.ExtraHosts, c.Warnings = normalizeExtraHosts(c.ExtraHosts, c.Warnings)
		c.ExtraNetworks, c.Warnings = normalizeExtraNetworks(c.ExtraNetworks, c.NetworkMode, c.Warnings)

		// 镜像预检：只在有真执行面时探测；无探测面=unknown（诚实缺口，不编造 ok）。
		switch {
		case c.Image == "":
			c.ImageState = ImageStateUnknown
		case probe == nil:
			c.ImageState = ImageStateUnknown
		default:
			ok, err := probe.ImageExists(ctx, c.Image)
			switch {
			case err != nil:
				c.ImageState = ImageStateUnknown
				c.Warnings = append(c.Warnings, fmt.Sprintf("镜像 %s 未能校验（%v）——提交前请确认镜像存在", c.Image, err))
			case !ok && strings.Contains(c.Image, "@"):
				// digest 固定镜像：/distribution 只按仓库名探测，不能据此断言 digest 不存在；
				// 诚实标 unknown（提交时按 digest 拉取，拉不到会在 pull 步骤报原文）。
				c.ImageState = ImageStateUnknown
				c.Warnings = append(c.Warnings, fmt.Sprintf("镜像 %s 固定了 digest，未能通过仓库探测——提交时按 digest 拉取", c.Image))
			case !ok:
				c.ImageState = ImageStateMissing
				c.Warnings = append(c.Warnings, fmt.Sprintf("镜像 %s 不存在（manifest 探测失败）——请改成可拉取的镜像", c.Image))
				problems = append(problems, fmt.Sprintf("组件 %s：镜像 %s 不存在", c.Name, c.Image))
			default:
				c.ImageState = ImageStateOK
			}
		}

		// 宿主端口冲突预检：cored 是当前进程自身占用的端口（升级场景），不算冲突；
		// 其它组件冲突端口直接移除并标黄，避免用户照默认值提交后才在拉取/起服务阶段挂。
		if portFree != nil && c.Name != "cored" && len(c.Ports) > 0 {
			kept := make([]int, 0, len(c.Ports))
			for _, p := range c.Ports {
				if p <= 0 {
					continue
				}
				if !portFree(p) {
					c.Warnings = append(c.Warnings, fmt.Sprintf("宿主端口 %d 已被占用，已从推荐中移除——请改成空闲端口", p))
					continue
				}
				kept = append(kept, p)
			}
			if len(kept) == 0 {
				c.Ports = nil
			} else {
				c.Ports = kept
			}
		}
		out = append(out, c)
	}
	return out, problems
}

// host 部分只要求非空、不含空白与冒号（Docker 对 host 段不做字符级校验，占位符如
// <yicoson-domain> 也要放行）；IP 段由 net.ParseIP 校验，比正则更诚实。
var dockerHostEntryRe = regexp.MustCompile(`^[^\s:]+:(?:\[[0-9A-Fa-f:]+\]|[^\s:]+)$`)
var dockerNetworkNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// normalizeExtraHosts 只保留 Docker 能接受的 "host:ip" 条目（IPv6 允许 [addr]）；非法项
// 丢弃并在 Warnings 里给原文，避免用户填错后在起容器阶段才看到 Docker 400（#249）。
func normalizeExtraHosts(in, warnings []string) ([]string, []string) {
	out := make([]string, 0, len(in))
	at := map[string]int{}
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !dockerHostEntryRe.MatchString(s) {
			warnings = append(warnings, fmt.Sprintf("extraHosts 条目 %q 不是 host:ip 形式，已忽略", s))
			continue
		}
		// #465：host 段 Docker 不校验，IP 段必须真是 IP——这里按 net.ParseIP 判，
		// 别把占位符 host（含 <>）之类合法条目误杀成整集为空。
		ipPart := strings.SplitN(s, ":", 2)[1]
		if strings.HasPrefix(ipPart, "[") && strings.HasSuffix(ipPart, "]") {
			ipPart = ipPart[1 : len(ipPart)-1]
		}
		if net.ParseIP(ipPart) == nil {
			warnings = append(warnings, fmt.Sprintf("extraHosts 条目 %q 的 IP 段不是合法 IP，已忽略", s))
			continue
		}
		key := strings.ToLower(s[:strings.Index(s, ":")])
		if i, ok := at[key]; ok {
			out[i] = s // 同 host 后者覆盖前者，避免请求里重复条目。
			continue
		}
		at[key] = len(out)
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, warnings
	}
	return out, warnings
}

// normalizeExtraNetworks 过滤非法网络名；host 网络模式下列表无意义（Docker 会拒绝
// 额外网络），直接清空并标黄，不让用户在提交后才撞 400（#249）。
func normalizeExtraNetworks(in []string, networkMode string, warnings []string) ([]string, []string) {
	items := cleanList(in)
	if len(items) == 0 {
		return nil, warnings
	}
	if strings.TrimSpace(networkMode) == "host" {
		return nil, append(warnings, "网络模式为 host，extraNetworks 不生效，已忽略")
	}
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, s := range items {
		if !dockerNetworkNameRe.MatchString(s) {
			warnings = append(warnings, fmt.Sprintf("extraNetworks 条目 %q 不是合法网络名，已忽略", s))
			continue
		}
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, warnings
	}
	return out, warnings
}

func cleanList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// knownContainerPort 已知镜像的真实容器内端口（#240 的根因修复：nginx 容器内是 80，
// 不是宿主映射的 18099）。未知镜像=0，由调用方回落到宿主端口（保持旧行为）。
func knownContainerPort(image, name string) int {
	base := imageBase(image)
	switch {
	case base == "nginx" || base == "nginx-ingress" || base == "caddy" || base == "httpd" || base == "traefik":
		return 80
	case base == "redis":
		return 6379
	case base == "postgres" || base == "postgresql":
		return 5432
	case base == "prometheus":
		return 9090
	case base == "cored" || strings.Contains(image, "/cored"):
		return 36711
	case name == "cored":
		return 36711
	default:
		return 0
	}
}

// knownHealthPath 已知镜像的健康检查路径；"-"=非 HTTP 服务（只验容器在跑）。
func knownHealthPath(image, name string) string {
	base := imageBase(image)
	switch {
	case base == "cored" || strings.Contains(image, "/cored") || name == "cored":
		return "/v1/version"
	case base == "prometheus":
		return "/-/healthy"
	case base == "redis" || base == "postgres" || base == "postgresql":
		return "-"
	default:
		return "/"
	}
}

// imageBase 取镜像短名（去 registry/namespace/tag/digest）：ghcr.io/x/cored:latest → cored。
func imageBase(image string) string {
	base := strings.TrimSpace(image)
	if i := strings.Index(base, "@"); i >= 0 {
		base = base[:i]
	}
	slash := strings.LastIndex(base, "/")
	if i := strings.LastIndex(base, ":"); i > slash {
		base = base[:i]
	}
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	return strings.ToLower(base)
}

// PortAvailable 本机 127.0.0.1:port 是否可监听（true=空闲）。只看本机监听面，不探测
// 防火墙/NAT；Docker 已发布端口由 PortPublished 补足（见 Service.portFree）。
func PortAvailable(port int) bool {
	if port <= 0 || port > 65535 {
		return false
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// portFreeFor 组合本机监听与 Docker 已发布端口：任一占用=冲突（探测失败按本机结果判，
// 不因 Engine 读面失败把空闲端口误报成冲突）。
func (s *Service) portFreeFor(ctx context.Context) func(int) bool {
	var checker PortPublishedChecker
	if pc, ok := s.Exec.(PortPublishedChecker); ok {
		checker = pc
	}
	return func(port int) bool {
		if !PortAvailable(port) {
			return false
		}
		if checker != nil {
			if used, err := checker.PortPublished(ctx, port); err == nil && used {
				return false
			}
		}
		return true
	}
}

// normalizeComponents 服务内统一入口：有真执行面才探测镜像，端口预检始终做（本机监听）。
func (s *Service) normalizeComponents(ctx context.Context, comps []Component) ([]Component, []string) {
	var probe ImageProber
	if p, ok := s.Exec.(ImageProber); ok {
		probe = p
	}
	return NormalizeComponents(ctx, comps, probe, s.portFreeFor(ctx))
}
