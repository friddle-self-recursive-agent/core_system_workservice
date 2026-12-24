// requires.go —— 依赖声明 requires 的形态准入与宿主探活（2026-12-03 用户裁决）。
//
// 背景：旧的 `requires` 只能表达 `{interface, version, level}`——说得清「要哪个接口」，说不清
// 「宿主得装了什么 CLI」「得先有哪个 ConnectorOps」。于是像 chrome-driverless-ops 这种要 docker
// 的工具，只能等 run 跑到节点才炸（运行期 500），而不是 apply 阶段就被拦住。
//
// 新形态（向后兼容 interface）：
//
//	requires:
//	  - {type: cli,        name: docker.io, version: ">=24", scope: host}
//	  - {type: connectOps, name: github.com/friddle/chrome-driverless, op: screenshot}
//
// 纪律：
//   - type ∈ cli | connectOps | interface（空=interface，兼容旧声明）；
//   - type=connectOps 的 name **必须**带 `github.` 前缀（github.com/<owner>/<repo> 或 github.<owner>/<repo>）——
//     裸名定位不到来源，安装器无从 clone/注册，所以写裸名=拒绝；
//   - type=cli 的 name 必须非空（可执行名）；带 version 时探活=`--version` 输出 + 约束比较，
//     不是只 which 一下就谎称满足；
//   - level=must（缺省）未满足=准入拒绝并给平台安装指引；level=optional/disable 只记录不阻塞。
package scheme

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 依赖类型形态。
const (
	RequireTypeCLI        = "cli"
	RequireTypeConnectOps = "connectOps"
	RequireTypeInterface  = "interface"
	RequireTypeAuth       = "auth" // #406：auth 型——凭据在账探活（secretRef 经 secretstore 解析命中）
	// RequireTypeComponent #416：component 型——市场（fio_market）组件依赖。形态：
	//
	//	requires:
	//	  - {type: component, from: market, key: connectops-codex}
	//
	// from 缺省=market（现期唯一供给端）；key=market index.json 条目名。preflight 遇到→
	// 在账探活（HostProbe.HasComponent）→未在账=结构化 gap（action=component-install，
	// 安装器走 market-lookup→下载→落位→入库全链，install 包 component-install 执行面）。
	RequireTypeComponent = "component"
	// RequireTypeRemote #430：remote 型——machine Provider ssh 连通探活。形态：
	//
	//	requires:
	//	  - {type: remote, name: <machine provider 名>, endpoint: ssh://user@host}
	//
	// name=machine Provider 名（必填）；endpoint 可选声明（缺席→探活面按 Provider 读面
	// 解析，MachineEndpoint 注入）。首版探活=TCP 22 可达即 healthy（ProbeSSH）；auth 命中
	// 在后续。
	RequireTypeRemote = "remote"
)

// 依赖级别形态（缺省 must）。
const (
	RequireLevelMust     = "must"
	RequireLevelOptional = "optional"
	RequireLevelDisable  = "disable"
)

// RequireDecl 一条依赖声明（type 决定 name 的语义）。
type RequireDecl struct {
	Type      string // cli | connectOps | interface | auth | component | remote
	Name      string // cli=可执行名；connectOps=github.<owner>/<repo>；interface=接口引用放在 Interface；auth=凭据名（如 gh）；remote=machine Provider 名
	Interface string // 旧形态兼容（type=interface 时使用）
	Version   string
	Op        string // 仅依赖某几个 op（可选）
	Scope     string // host | cluster（可选；探活层）
	Level     string // must | optional | disable
	SecretRef string // #406 仅 type=auth：凭据引用式取值（secret:/env:/vault:/keychain: 前缀——明文拒绝，provider.md 规则 2 同口径）
	From      string // #416 仅 type=component：供给端（缺省 market——现期唯一供给端）
	Key       string // #416 仅 type=component：market index.json 条目名
	Endpoint  string // #430 仅 type=remote：ssh://[user@]host[:port]（可选；缺席→MachineEndpoint 注入解析）
}

// RequiresOfSpec 从 spec map 解析 requires（缺省/类型不符=空集，不报错——格式问题由 ValidateRequires 负责）。
func RequiresOfSpec(spec map[string]any) []RequireDecl {
	raw, ok := spec[schemelib.ServiceDescFieldRequires]
	if !ok || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]RequireDecl, 0, len(list))
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue // 形如字符串的旧写法：跳过（ValidateRequires 拿不到就不管，避免误伤存量）
		}
		str := func(k string) string {
			v, _ := m[k].(string)
			return strings.TrimSpace(v)
		}
		r := RequireDecl{Type: str("type"), Name: str("name"), Interface: str("interface"),
			Version: str("version"), Op: str("op"), Scope: str("scope"), Level: str("level"),
			SecretRef: str("secretRef"), From: str("from"), Key: str("key"), Endpoint: str("endpoint")}
		if r.Type == "" {
			r.Type = RequireTypeInterface
		}
		if r.Level == "" {
			r.Level = RequireLevelMust
		}
		out = append(out, r)
	}
	return out
}

// HasGithubPrefix connectOps 依赖的 name 是否带 github. 前缀（github.com/x/y 或 github.x/y）。
func HasGithubPrefix(name string) bool {
	n := strings.TrimPrefix(strings.TrimSpace(name), "https://")
	n = strings.TrimPrefix(n, "http://")
	n = strings.TrimPrefix(n, "git@")
	if strings.HasPrefix(n, "github:") { // git@github.com:owner/repo 去掉 ssh 前缀后
		return true
	}
	return strings.HasPrefix(n, "github.")
}

// NormalizeGithubRepo 把 connectOps 依赖名归一为 `github.com/<owner>/<repo>`。
// 支持 github.com/a/b、github.a/b、https://github.com/a/b、git@github.com:a/b（.git 后缀剥掉）。
// 非 github 形态=空串（调用方按形态错误处理，不猜来源）。
func NormalizeGithubRepo(name string) string {
	n := strings.TrimSpace(name)
	n = strings.TrimPrefix(n, "https://")
	n = strings.TrimPrefix(n, "http://")
	n = strings.TrimPrefix(n, "git@")
	n = strings.TrimSuffix(n, ".git")
	n = strings.TrimSuffix(n, "/")
	switch {
	case strings.HasPrefix(n, "github:"):
		n = "github.com/" + strings.TrimPrefix(n, "github:")
	case strings.HasPrefix(n, "github.com:"):
		// git@github.com:owner/repo（TrimPrefix("git@") 后）——ssh 冒号是路径分隔符
		n = "github.com/" + strings.TrimPrefix(n, "github.com:")
	case strings.HasPrefix(n, "github.com/"):
		// 已是规范形
	case strings.HasPrefix(n, "github."):
		n = strings.Replace(n, "github.", "github.com/", 1)
	default:
		return ""
	}
	parts := strings.Split(strings.Trim(n, "/"), "/")
	if len(parts) != 3 || parts[0] != "github.com" || parts[1] == "" || parts[2] == "" {
		return ""
	}
	return strings.Join(parts, "/")
}

// levelOf 生效级别（空=must，与解析缺省一致——直接构造的 RequireDecl 不填 level 也按 must 算）。
func levelOf(r RequireDecl) string {
	if strings.TrimSpace(r.Level) == "" {
		return RequireLevelMust
	}
	return r.Level
}

// ValidateRequires 形态准入（纯函数）。返回聚合错误（写路径 400 直达作者）。
func ValidateRequires(rs []RequireDecl) error {
	var errs []string
	seen := map[string]bool{}
	for i, r := range rs {
		key := r.Type + "|" + r.Name + "|" + r.Op + "|" + r.Key
		if seen[key] {
			errs = append(errs, fmt.Sprintf("requires[%d] 重复声明（%s %s）", i, r.Type, r.Name))
		}
		seen[key] = true
		switch r.Type {
		case RequireTypeCLI:
			if r.Name == "" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=cli 缺 name（可执行名，如 docker.io / lark-cli）", i))
			}
			if _, err := ParseVersionConstraint(r.Version); err != nil {
				errs = append(errs, fmt.Sprintf("requires[%d] type=cli version=%q 不可解析: %v", i, r.Version, err))
			}
		case RequireTypeConnectOps:
			if r.Name == "" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=connectOps 缺 name", i))
			} else if !HasGithubPrefix(r.Name) {
				errs = append(errs, fmt.Sprintf("requires[%d] type=connectOps 的 name=%q 必须带 github. 前缀（例 github.com/friddle/chrome-driverless）——裸名定位不到来源，安装器无从 clone/注册", i, r.Name))
			} else if NormalizeGithubRepo(r.Name) == "" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=connectOps 的 name=%q 不是 github.<owner>/<repo> 形态", i, r.Name))
			}
		case RequireTypeAuth:
			if r.Name == "" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=auth 缺 name（凭据名，如 gh）", i))
			}
			if !isReferenceFormSource(r.SecretRef) {
				errs = append(errs, fmt.Sprintf("requires[%d] type=auth 的 secretRef=%q 须为引用式取值（secret:/env:/vault:/keychain: 前缀）——明文凭据拒绝入库（provider.md 规则 2）", i, r.SecretRef))
			}
		case RequireTypeComponent:
			// #416 component 型形态准入：from 只认 market（现期唯一供给端——其他词=拒绝
			// 不猜来源）；key=market 条目名（非空）。Name/Interface 面不消费。
			if from := componentFromOf(r); from != "market" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=component 的 from=%q 不在形态 [market]（现期唯一供给端=fio_market）", i, from))
			}
			if r.Key == "" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=component 缺 key（market index.json 条目名，如 connectops-codex）", i))
			}
		case RequireTypeRemote:
			// #430 remote 型形态准入：name=machine Provider 名（必填）；endpoint 若声明
			// 必须是 ssh:// 形态（探活面用）。
			if r.Name == "" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=remote 缺 name（machine Provider 名）", i))
			}
			if r.Endpoint != "" {
				if _, err := ParseSSHEndpoint(r.Endpoint); err != nil {
					errs = append(errs, fmt.Sprintf("requires[%d] type=remote endpoint=%q 不合法: %v（形态 ssh://[user@]host[:port]）", i, r.Endpoint, err))
				}
			}
		case RequireTypeInterface:
			if r.Interface == "" && r.Name == "" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=interface 缺 interface/name", i))
			}
		default:
			errs = append(errs, fmt.Sprintf("requires[%d] type=%q 不在形态 [cli|connectOps|interface|auth|component|remote]", i, r.Type))
		}
		switch levelOf(r) {
		case RequireLevelMust, RequireLevelOptional, RequireLevelDisable:
		default:
			errs = append(errs, fmt.Sprintf("requires[%d] level=%q 不在形态 [must|optional|disable]", i, r.Level))
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("requires 形态不合法（%d 项）：%s", len(errs), strings.Join(errs, "；"))
}

// Version 语义化版本（只解析数字段；预发布/构建元数据忽略——依赖判定不玩文字游戏）。
type Version struct {
	nums []int
	raw  string
}

// ParseVersion 从任意版本输出里摘第一个 x.y[.z] 数字段（"Docker version 24.0.7, build ..." → 24.0.7）。
func ParseVersion(s string) (Version, bool) {
	m := versionNumRe.FindString(strings.TrimSpace(s))
	if m == "" {
		return Version{}, false
	}
	parts := strings.Split(m, ".")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return Version{}, false
		}
		nums = append(nums, n)
	}
	return Version{nums: nums, raw: m}, true
}

var versionNumRe = regexp.MustCompile(`\d+(?:\.\d+){0,3}`)

// VersionConstraint 约束（op + 版本；空=任意）。
type VersionConstraint struct {
	Op   string // >= > <= < = （空=任意）
	Nums []int
	Raw  string
}

// ParseVersionConstraint 解析 ">=24" / ">=24.0.7" / "=1.2" / ""（空=任意）。
func ParseVersionConstraint(s string) (*VersionConstraint, error) {
	raw := strings.TrimSpace(s)
	if raw == "" || raw == "*" {
		return nil, nil
	}
	op := ""
	for _, cand := range []string{">=", "<=", "==", ">", "<", "="} {
		if strings.HasPrefix(raw, cand) {
			op = cand
			raw = strings.TrimSpace(strings.TrimPrefix(raw, cand))
			break
		}
	}
	if op == "" {
		op = "=" // 裸版本号按等值处理（"24" 不猜成 ">=24"）
	}
	v, ok := ParseVersion(raw)
	if !ok {
		return nil, fmt.Errorf("版本 %q 里没有 x.y[.z] 数字段", raw)
	}
	return &VersionConstraint{Op: op, Nums: v.nums, Raw: strings.TrimSpace(s)}, nil
}

// Satisfies v 是否满足约束（缺段补 0 比较：24 ≡ 24.0.0）。
func (c *VersionConstraint) Satisfies(v Version) bool {
	if c == nil {
		return true
	}
	cmp := compareNums(v.nums, c.Nums)
	switch c.Op {
	case ">=":
		return cmp >= 0
	case ">":
		return cmp > 0
	case "<=":
		return cmp <= 0
	case "<":
		return cmp < 0
	case "=", "==":
		return cmp == 0
	default:
		return false
	}
}

func compareNums(a, b []int) int {
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		av, bv := 0, 0
		if i < len(a) {
			av = a[i]
		}
		if i < len(b) {
			bv = b[i]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	return 0
}

// HostProbe 宿主探活实现（装配层可注入；缺省=真 which/--version）。
type HostProbe struct {
	LookPath      func(string) (string, error)         // 缺省 exec.LookPath
	Version       func(string) (string, error)         // 缺省 <path> --version（5s 上限）
	HasOps        func(name, op string) (bool, string) // connectOps 在册判定；nil=未知→提示不阻塞
	ResolveSecret func(source string) (string, error)  // #406 auth 型探活（secretstore.Resolve 同形）；nil=未知→提示不阻塞
	// HasComponent #416 component 型在账探活（key=market 条目名→安装登记表/装配面在册判定）；
	// nil=未知→提示不阻塞（不误杀）。
	HasComponent func(key string) (bool, string)
	// MachineEndpoint #430 remote 型端点解析（name=machine Provider 名→ssh:// 端点）；
	// nil/未命中=未知→提示不阻塞（声明里带 endpoint 形态的探活不受影响）。
	MachineEndpoint func(name string) (string, bool)
	// DialSSH #430 remote 型探活注入（ProbeSSH 的 dial 面——测试/装配可换）；nil=net.DialTimeout。
	DialSSH func(network, addr string, t time.Duration) (net.Conn, error)
	GOOS    string           // 安装指引平台（缺省 runtime.GOOS）
	Now     func() time.Time // 预留（测试确定化；nil=time.Now）
}

// ProbeRequires 未满足的依赖（只对 level=must 判定阻塞；其余返回为提示）。
// 返回值一是阻塞项（含安装指引），二是提示项。纯函数（探活函数可注入，便于测试）。
func ProbeRequires(rs []RequireDecl, p HostProbe) (blocking []string, advisory []string) {
	look := p.LookPath
	if look == nil {
		look = exec.LookPath
	}
	goos := p.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	for _, r := range rs {
		if lv := levelOf(r); lv != RequireLevelMust {
			advisory = append(advisory, fmt.Sprintf("%s %s（level=%s，未满足不阻塞）", r.Type, r.Name, lv))
			continue
		}
		switch r.Type {
		case RequireTypeCLI:
			path, err := lookExecutable(look, r.Name)
			if err != nil {
				blocking = append(blocking, fmt.Sprintf(
					"require cli %q 未满足：宿主找不到该可执行文件——%s", r.Name, InstallHint(r.Name, goos, look)))
				continue
			}
			if strings.TrimSpace(r.Version) == "" {
				continue
			}
			cons, err := ParseVersionConstraint(r.Version)
			if err != nil {
				blocking = append(blocking, fmt.Sprintf("require cli %q version=%q 不可解析: %v", r.Name, r.Version, err))
				continue
			}
			if cons == nil {
				continue
			}
			out, err := versionOutput(path, p.Version)
			if err != nil {
				blocking = append(blocking, fmt.Sprintf(
					"require cli %q 版本探活失败（%s --version）: %v", r.Name, path, err))
				continue
			}
			v, ok := ParseVersion(out)
			if !ok {
				blocking = append(blocking, fmt.Sprintf(
					"require cli %q 版本输出里没有 x.y 版本号（got %q，要求 %s）", r.Name, truncateText(out, 120), cons.Raw))
				continue
			}
			if !cons.Satisfies(v) {
				blocking = append(blocking, fmt.Sprintf(
					"require cli %q 版本不满足：宿主 %s，要求 %s——%s", r.Name, v.raw, cons.Raw, InstallHint(r.Name, goos, look)))
			}
		case RequireTypeAuth:
			// #406 auth 型探活：secretRef 经部署侧秘密库解析命中=满足；未命中=凭据不在账
			// （未登录形态，#321 错误二分同口径）；解析器缺席=提示不阻塞（不误杀）。
			if p.ResolveSecret == nil {
				advisory = append(advisory, fmt.Sprintf("require auth %q 未接秘密库解析器（不阻塞——装配层注入后按声明判定）", r.Name))
				continue
			}
			if _, err := p.ResolveSecret(r.SecretRef); err != nil {
				blocking = append(blocking, fmt.Sprintf(
					"require auth %q 未满足：凭据不在账（secretRef=%s 解析失败：%v）——解决动作 input-secret（对话逐字录入落秘密库，零明文回显）", r.Name, r.SecretRef, err))
				continue
			}
		case RequireTypeConnectOps:
			repo := NormalizeGithubRepo(r.Name)
			if repo == "" {
				repo = r.Name
			}
			if p.HasOps == nil {
				advisory = append(advisory, fmt.Sprintf("require connectOps %q 未接在册解析器（不阻塞——装配层注入后按声明判定）", repo))
				continue
			}
			ok, detail := p.HasOps(repo, r.Op)
			if !ok {
				if detail == "" {
					detail = "该 ConnectorOps 未在册（声明对象缺席）"
				}
				blocking = append(blocking, fmt.Sprintf(
					"require connectOps %q 未满足：%s——安装器执行 connector-install 从 %s clone 并按 service.yaml 注册后再 apply",
					repo, detail, repo))
			}
		case RequireTypeRemote:
			// #430 remote 型探活：machine Provider ssh 连通（TCP 可达即 healthy 首版）。
			// 端点=声明 endpoint 优先，缺席→MachineEndpoint 注入解析；解析缺席=提示不阻塞。
			endpoint := r.Endpoint
			if endpoint == "" {
				if p.MachineEndpoint == nil {
					advisory = append(advisory, fmt.Sprintf("require remote %q 未接端点解析器（不阻塞——装配层注入 Provider 读面后按声明判定）", r.Name))
					continue
				}
				ep, ok := p.MachineEndpoint(r.Name)
				if !ok || strings.TrimSpace(ep) == "" {
					blocking = append(blocking, fmt.Sprintf(
						"require remote %q 未满足：machine Provider 不在册或缺 endpoint（Provider spec.endpoint 形态 ssh://[user@]host[:port]）", r.Name))
					continue
				}
				endpoint = ep
			}
			if err := ProbeSSH(endpoint, 5*time.Second, p.DialSSH); err != nil {
				blocking = append(blocking, fmt.Sprintf(
					"require remote %q 未满足：%v——失败域形态 %s（机器失联=其上 run 标 offline 终态，无自动续跑）", r.Name, err, FailureMachineOffline))
			}
		case RequireTypeComponent:
			// #416 component 型探活：在账判定由装配层注入（安装登记表/market 索引缓存）；
			// 未在账=阻塞并给 market 安装指引（component-install 执行面形态）。
			if p.HasComponent == nil {
				advisory = append(advisory, fmt.Sprintf("require component %q 未接在账解析器（不阻塞——装配层注入后按声明判定）", r.Key))
				continue
			}
			ok, detail := p.HasComponent(r.Key)
			if !ok {
				if detail == "" {
					detail = "market 无此条目或组件未安装"
				}
				blocking = append(blocking, fmt.Sprintf(
					"require component %q 未满足：%s——安装器执行 component-install（market-lookup→下载→落位→入库，依赖树 install-cli 逐项回执）后再 apply",
					r.Key, detail))
			}
		}
	}
	return blocking, advisory
}

// componentFromOf component 型供给端词（#416：缺省=market——现期唯一供给端）。
func componentFromOf(r RequireDecl) string {
	if strings.TrimSpace(r.From) == "" {
		return "market"
	}
	return strings.TrimSpace(r.From)
}

// lookExecutable 可执行名查找（包名/命令名差异的兼容：docker.io ↔ docker）。
func lookExecutable(look func(string) (string, error), name string) (string, error) {
	cands := []string{name}
	if name == "docker.io" || name == "docker" {
		cands = []string{"docker.io", "docker"}
	}
	var firstErr error
	for _, c := range cands {
		if p, err := look(c); err == nil && strings.TrimSpace(p) != "" {
			return p, nil
		} else if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("not found")
	}
	return "", firstErr
}

// versionOutput 默认 <path> --version（5s 上限；失败回显 stderr 便于定位）。
func versionOutput(path string, fn func(string) (string, error)) (string, error) {
	if fn != nil {
		return fn(path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%w: %s", err, truncateText(string(out), 160))
	}
	return string(out), nil
}

// installArgvEntry 安装命令表行（#399 律五收敛：argv 数组对象化——零 shell 内联，
// 执行面 Runner(ctx, "", argv[0], argv[1:]...) 直跑；note=人读指引尾注）。
type installArgvEntry struct {
	bin  string   // 探测本机包管理器在册判据
	argv []string // 安装命令 argv（元素零拼接零引号语义）
}

// installCommandTable 平台安装命令单点声明表（#399：requires.go 安装命令表此前内联
// 在 InstallHint 的 switch 里、install.go sh -c 直跑字符串——两处漂移面收敛为本表单一
// 声明；新增平台/工具/包名只改本表。docker 行=按发行版包名差异逐行列出）。
var installCommandTable = []installArgvEntry{
	{"apt-get", []string{"sudo", "apt-get", "install", "-y", "docker.io"}},
	{"dnf", []string{"sudo", "dnf", "install", "-y", "docker-ce"}},
	{"yum", []string{"sudo", "yum", "install", "-y", "docker-ce"}},
	{"apk", []string{"sudo", "apk", "add", "docker"}},
	{"pacman", []string{"sudo", "pacman", "-S", "docker"}},
	{"zypper", []string{"sudo", "zypper", "install", "-y", "docker"}},
}

// InstallArgv 平台安装命令 argv（#399 律五：对象化出参——调用方 argv 直跑不经 shell；
// nil=本机无可声明命令，走人读指引兜底）。
func InstallArgv(name, goos string, look func(string) (string, error)) []string {
	if look == nil {
		look = exec.LookPath
	}
	command := strings.TrimSpace(name)
	isDocker := command == "docker.io" || command == "docker"
	switch {
	case isDocker && goos == "darwin":
		return []string{"brew", "install", "--cask", "docker"}
	case isDocker && goos == "windows":
		return []string{"winget", "install", "-e", "--id", "Docker.DockerDesktop"}
	case isDocker && goos == "linux":
		for _, row := range installCommandTable {
			if _, err := look(row.bin); err == nil {
				return row.argv
			}
		}
		return nil
	case goos == "darwin":
		return []string{"brew", "install", command}
	case goos == "windows":
		return []string{"winget", "install", command}
	}
	return nil // linux 非 docker 工具：无通用包名声明——人读指引（不猜包管理器）
}

// installHintNote argv 缺席时的平台人读指引（与 InstallArgv 同一判别面——零第二份平台表）。
func installHintNote(name, goos string) string {
	command := strings.TrimSpace(name)
	switch {
	case goos == "darwin":
		return "brew install " + command + "（或按项目 README 安装后确保在 PATH）"
	case goos == "windows":
		return "winget install " + command + "（或按项目 README 安装后确保在 PATH）"
	}
	return "按 " + command + " 官方文档安装并确保在 PATH"
}

// InstallHint 平台安装命令（人读形态——显示面；执行面走 InstallArgv argv 直跑不经
// shell，#399 律五）。docker 行按包管理器探测给出具体命令；不猜包管理器。
func InstallHint(name, goos string, look func(string) (string, error)) string {
	if look == nil {
		look = exec.LookPath
	}
	if argv := InstallArgv(name, goos, look); argv != nil {
		return strings.Join(argv, " ")
	}
	if strings.TrimSpace(name) == "docker" || strings.TrimSpace(name) == "docker.io" {
		return "安装 docker（发行版包名 docker.io/docker-ce）并启动 daemon"
	}
	return installHintNote(name, goos)
}

func truncateText(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// isReferenceFormSource 引用式取值前缀闸（provider.md 规则 2——与 repository/credential.go
// 同一前缀集合：secret:/env:/vault:/keychain:；明文/其余形态=false）。
func isReferenceFormSource(src string) bool {
	for _, p := range []string{"secret:", "env:", "vault:", "keychain:"} {
		if strings.HasPrefix(src, p) {
			return true
		}
	}
	return false
}

// RequireGap 一条未满足依赖的结构化缺口（#406 开启前置检查——每项 gap 携带可执行解决
// 动作词；对话引导态逐项消费）。
type RequireGap struct {
	Type      string `json:"type"`                // cli | connectOps | interface | auth
	Name      string `json:"name"`                // 依赖名
	SecretRef string `json:"secretRef,omitempty"` // auth 型凭据引用
	Version   string `json:"version,omitempty"`   // cli 型版本约束
	Op        string `json:"op,omitempty"`        // connectOps 型 op
	Reason    string `json:"reason"`              // 未满足原因（形态即原因，不编造）
	Action    string `json:"action"`              // 解决动作：input-secret | install-cli | bind-connectOps
	Install   string `json:"install,omitempty"`   // cli 型安装命令（argv 空格拼接——对象面 InstallArgv 同源）
}

// RequireGapActions 解决动作形态（对话引导态消费单点）。
const (
	GapActionInputSecret    = "input-secret"    // 对话框逐字录入 → secretstore（零明文回显）
	GapActionInstallCLI     = "install-cli"     // 附平台安装命令
	GapActionBindConnectOps = "bind-connectOps" // 跳转 connector 绑定
	// GapActionProbeMachine #430：machine ssh 连通复探（探活面 ProbeSSH——TCP 可达即
	// healthy；不通=失败域形态 machine-offline，终态标注无自动续跑）。
	GapActionProbeMachine = "probe-machine"
	// GapActionInstallComponent #416：market 组件安装（component-install 执行面——
	// market-lookup→下载→落位→入库；依赖树 install-cli 逐项回执）。
	GapActionInstallComponent = "component-install"
)

// RequireGaps 全量结构化探活（#406 enable preflight 消费面）：仅 level=must 出 gap；
// action 按 type 判别（auth→input-secret / cli→install-cli / connectOps→bind-connectOps /
// interface→bind-connectOps 兜底）。探活函数注入与 ProbeRequires 同一 HostProbe 面。
func RequireGaps(rs []RequireDecl, p HostProbe) []RequireGap {
	look := p.LookPath
	if look == nil {
		look = exec.LookPath
	}
	goos := p.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	blocking, _ := ProbeRequires(rs, p)
	if len(blocking) == 0 {
		return nil
	}
	// 逐声明独立复探（gap 行=单声明原因，与 blocking 汇总词一一对应——不拼接不编造）。
	gaps := make([]RequireGap, 0, len(rs))
	for _, r := range rs {
		if levelOf(r) != RequireLevelMust {
			continue
		}
		subBlocking, _ := ProbeRequires([]RequireDecl{r}, p)
		if len(subBlocking) == 0 {
			continue
		}
		gap := RequireGap{Type: r.Type, Name: r.Name, SecretRef: r.SecretRef,
			Version: r.Version, Op: r.Op, Reason: strings.Join(subBlocking, "；")}
		if r.Type == RequireTypeComponent {
			gap.Name = r.Key // component 型依赖名=market 条目 key（Name 面不消费）
		}
		switch r.Type {
		case RequireTypeAuth:
			gap.Action = GapActionInputSecret
		case RequireTypeCLI:
			gap.Action = GapActionInstallCLI
			gap.Install = InstallHint(r.Name, goos, look)
		case RequireTypeComponent:
			gap.Action = GapActionInstallComponent // #416：component-install 执行面（install 包）
		case RequireTypeRemote:
			gap.Action = GapActionProbeMachine // #430：probe-machine（ssh 连通复探）
		default:
			gap.Action = GapActionBindConnectOps
		}
		gaps = append(gaps, gap)
	}
	return gaps
}
