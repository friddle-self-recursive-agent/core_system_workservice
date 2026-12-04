// requires_test.go —— 依赖声明 requires 的词形与宿主探活（2026-12-03 用户裁决）机械判别。
package scheme

import (
	"errors"
	"strings"
	"testing"
)

func TestHasGithubPrefix(t *testing.T) {
	for _, ok := range []string{
		"github.com/friddle/chrome-driverless",
		"github.friddle/chrome-driverless",
		"https://github.com/friddle/chrome-driverless",
		"git@github.com:friddle/chrome-driverless",
	} {
		if !HasGithubPrefix(ok) {
			t.Fatalf("%q 应判为带 github 前缀", ok)
		}
	}
	for _, bad := range []string{"chrome-driverless", "friddle/chrome-driverless", "gitlab.com/a/b"} {
		if HasGithubPrefix(bad) {
			t.Fatalf("%q 不该判为 github 前缀", bad)
		}
	}
}

func TestValidateRequires_Words(t *testing.T) {
	cases := []struct {
		name string
		r    RequireDecl
		bad  string // 期望错误里出现的片段（空=应通过）
	}{
		{"cli 合法", RequireDecl{Type: RequireTypeCLI, Name: "docker.io", Level: RequireLevelMust}, ""},
		{"cli 缺名", RequireDecl{Type: RequireTypeCLI, Level: RequireLevelMust}, "缺 name"},
		{"connectOps 带前缀", RequireDecl{Type: RequireTypeConnectOps, Name: "github.com/friddle/chrome-driverless"}, ""},
		{"connectOps 裸名", RequireDecl{Type: RequireTypeConnectOps, Name: "chrome-driverless"}, "github. 前缀"},
		{"interface 旧词形", RequireDecl{Type: RequireTypeInterface, Interface: "interface/ops"}, ""},
		{"未知 type", RequireDecl{Type: "network", Name: "x"}, "不在词形"},
		{"未知 level", RequireDecl{Type: RequireTypeCLI, Name: "go", Level: "urgent"}, "不在词形"},
	}
	for _, c := range cases {
		err := ValidateRequires([]RequireDecl{c.r})
		if c.bad == "" {
			if err != nil {
				t.Fatalf("%s: 应通过，got %v", c.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.bad) {
			t.Fatalf("%s: 应报 %q，got %v", c.name, c.bad, err)
		}
	}
}

func TestValidateRequires_Duplicate(t *testing.T) {
	rs := []RequireDecl{
		{Type: RequireTypeCLI, Name: "docker.io"},
		{Type: RequireTypeCLI, Name: "docker.io"},
	}
	err := ValidateRequires(rs)
	if err == nil || !strings.Contains(err.Error(), "重复声明") {
		t.Fatalf("重复声明应拒绝，got %v", err)
	}
}

func TestProbeRequires_Blocking(t *testing.T) {
	notFound := func(string) (string, error) { return "", errors.New("not found") }
	found := func(s string) (string, error) { return "/usr/bin/" + s, nil }

	// cli 缺失 + level=must → 阻塞，且带安装指引
	blocking, _ := ProbeRequires([]RequireDecl{{Type: RequireTypeCLI, Name: "docker.io", Level: RequireLevelMust}},
		HostProbe{LookPath: notFound})
	if len(blocking) != 1 || !strings.Contains(blocking[0], "apt-get install docker.io") {
		t.Fatalf("缺 docker 应阻塞并给安装指引，got %v", blocking)
	}

	// cli 在位 → 不阻塞
	if blocking, _ := ProbeRequires([]RequireDecl{{Type: RequireTypeCLI, Name: "docker.io"}}, HostProbe{LookPath: found}); len(blocking) != 0 {
		t.Fatalf("在位不应阻塞，got %v", blocking)
	}

	// level=optional → 只提示不阻塞
	blocking, advisory := ProbeRequires([]RequireDecl{{Type: RequireTypeCLI, Name: "lark-cli", Level: RequireLevelOptional}},
		HostProbe{LookPath: notFound})
	if len(blocking) != 0 || len(advisory) != 1 {
		t.Fatalf("optional 应只提示，got blocking=%v advisory=%v", blocking, advisory)
	}

	// connectOps 未注册 → 阻塞（带 clone 指引）
	blocking, _ = ProbeRequires([]RequireDecl{{Type: RequireTypeConnectOps, Name: "github.com/friddle/chrome-driverless"}},
		HostProbe{HasOps: func(string) bool { return false }})
	if len(blocking) != 1 || !strings.Contains(blocking[0], "clone") {
		t.Fatalf("ops 未注册应阻塞并给 clone 指引，got %v", blocking)
	}
}

func TestRequiresOfSpec(t *testing.T) {
	spec := map[string]any{"requires": []any{
		map[string]any{"type": "cli", "name": "docker.io", "level": "must"},
		map[string]any{"name": "x"}, // type 缺省=interface
		"旧字符串形式",                  // 跳过
	}}
	rs := RequiresOfSpec(spec)
	if len(rs) != 2 {
		t.Fatalf("应解析 2 条，got %d (%+v)", len(rs), rs)
	}
	if rs[0].Type != RequireTypeCLI || rs[0].Level != RequireLevelMust {
		t.Fatalf("第一条解析错: %+v", rs[0])
	}
	if rs[1].Type != RequireTypeInterface || rs[1].Level != RequireLevelMust {
		t.Fatalf("缺省 type/level 应为 interface/must: %+v", rs[1])
	}
}
