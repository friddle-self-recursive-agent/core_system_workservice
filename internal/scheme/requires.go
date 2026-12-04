// requires.go —— 依赖声明 requires 的词形准入与宿主探活（2026-12-03 用户裁决）。
//
// 背景：旧的 `requires` 只能表达 `{interface, version, level}`——说得清「要哪个接口」，说不清
// 「宿主得装了什么 CLI」「得先有哪个 ConnectorOps」。于是像 chrome-driverless-ops 这种要 docker
// 的工具，只能等 run 跑到节点才炸（运行期 500），而不是 apply 阶段就被拦住。
//
// 新词形（向后兼容 interface）：
//
//	requires:
//	  - {type: cli,        name: docker.io, version: ">=24", scope: host}
//	  - {type: connectOps, name: github.com/friddle/chrome-driverless, op: screenshot}
//
// 纪律：
//   - type ∈ cli | connectOps | interface（空=interface，兼容旧声明）；
//   - type=connectOps 的 name **必须**带 `github.` 前缀（github.com/<owner>/<repo> 或 github.<owner>/<repo>）——
//     裸名定位不到来源，安装器无从 clone/注册，所以写裸名=拒绝；
//   - type=cli 的 name 必须非空（可执行名）；
//   - level=must（缺省）未满足=准入拒绝并给安装指引；level=optional/disable 只记录不阻塞。
package scheme

import (
	"fmt"
	"os/exec"
	"strings"
)

// 依赖类型词形。
const (
	RequireTypeCLI        = "cli"
	RequireTypeConnectOps = "connectOps"
	RequireTypeInterface  = "interface"
)

// 依赖级别词形（缺省 must）。
const (
	RequireLevelMust     = "must"
	RequireLevelOptional = "optional"
	RequireLevelDisable  = "disable"
)

// RequireDecl 一条依赖声明（type 决定 name 的语义）。
type RequireDecl struct {
	Type      string // cli | connectOps | interface
	Name      string // cli=可执行名；connectOps=github.<owner>/<repo>；interface=接口引用放在 Interface
	Interface string // 旧词形兼容（type=interface 时使用）
	Version   string
	Op        string // 仅依赖某几个 op（可选）
	Scope     string // host | cluster（可选；探活层）
	Level     string // must | optional | disable
}

// RequiresOfSpec 从 spec map 解析 requires（缺省/类型不符=空集，不报错——格式问题由 ValidateRequires 负责）。
func RequiresOfSpec(spec map[string]any) []RequireDecl {
	raw, ok := spec["requires"]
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
			Version: str("version"), Op: str("op"), Scope: str("scope"), Level: str("level")}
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

// levelOf 生效级别（空=must，与解析缺省一致——直接构造的 RequireDecl 不填 level 也按 must 算）。
func levelOf(r RequireDecl) string {
	if strings.TrimSpace(r.Level) == "" {
		return RequireLevelMust
	}
	return r.Level
}

// ValidateRequires 词形准入（纯函数）。返回聚合错误（写路径 400 直达作者）。
func ValidateRequires(rs []RequireDecl) error {
	var errs []string
	seen := map[string]bool{}
	for i, r := range rs {
		key := r.Type + "|" + r.Name + "|" + r.Op
		if seen[key] {
			errs = append(errs, fmt.Sprintf("requires[%d] 重复声明（%s %s）", i, r.Type, r.Name))
		}
		seen[key] = true
		switch r.Type {
		case RequireTypeCLI:
			if r.Name == "" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=cli 缺 name（可执行名，如 docker.io / lark-cli）", i))
			}
		case RequireTypeConnectOps:
			if r.Name == "" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=connectOps 缺 name", i))
			} else if !HasGithubPrefix(r.Name) {
				errs = append(errs, fmt.Sprintf("requires[%d] type=connectOps 的 name=%q 必须带 github. 前缀（例 github.com/friddle/chrome-driverless）——裸名定位不到来源，安装器无从 clone/注册", i, r.Name))
			}
		case RequireTypeInterface:
			if r.Interface == "" && r.Name == "" {
				errs = append(errs, fmt.Sprintf("requires[%d] type=interface 缺 interface/name", i))
			}
		default:
			errs = append(errs, fmt.Sprintf("requires[%d] type=%q 不在词形 [cli|connectOps|interface]", i, r.Type))
		}
		switch levelOf(r) {
		case RequireLevelMust, RequireLevelOptional, RequireLevelDisable:
		default:
			errs = append(errs, fmt.Sprintf("requires[%d] level=%q 不在词形 [must|optional|disable]", i, r.Level))
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("requires 词形不合法（%d 项）：%s", len(errs), strings.Join(errs, "；"))
}

// HostProbe 宿主探活实现（装配层可注入；缺省=真 which）。
type HostProbe struct {
	LookPath func(string) (string, error) // 缺省 exec.LookPath
	HasOps   func(string) bool            // connectOps 是否注册（nil=不探，视为未知→不阻塞）
}

// ProbeRequires 未满足的依赖（只对 level=must 判定阻塞；其余返回为提示）。
// 返回值一是阻塞项（含安装指引），二是提示项。纯函数（探活函数可注入，便于测试）。
func ProbeRequires(rs []RequireDecl, p HostProbe) (blocking []string, advisory []string) {
	look := p.LookPath
	if look == nil {
		look = exec.LookPath
	}
	for _, r := range rs {
		if lv := levelOf(r); lv != RequireLevelMust {
			advisory = append(advisory, fmt.Sprintf("%s %s（level=%s，未满足不阻塞）", r.Type, r.Name, lv))
			continue
		}
		switch r.Type {
		case RequireTypeCLI:
			if _, err := look(r.Name); err != nil {
				blocking = append(blocking, fmt.Sprintf(
					"require cli %q 未满足：宿主找不到该可执行文件——请先安装（如 apt-get install docker.io / brew install docker），装完重试 apply",
					r.Name))
			}
		case RequireTypeConnectOps:
			if p.HasOps != nil && !p.HasOps(r.Name) {
				blocking = append(blocking, fmt.Sprintf(
					"require connectOps %q 未满足：该 ConnectorOps 未注册——安装器需从 %s clone 并按 service.yaml 注册后再 apply",
					r.Name, r.Name))
			}
		}
	}
	return blocking, advisory
}
