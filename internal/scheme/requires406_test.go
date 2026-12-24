package scheme

import (
	"errors"
	"strings"
	"testing"
)

// TestAuthRequireProbe #406 requires auth 型：secretRef 探活（命中=满足 / 未命中=未满足
// gap=凭据不在账形态 / 解析器缺席=提示不阻塞）。
func TestAuthRequireProbe(t *testing.T) {
	rs := []RequireDecl{{Type: RequireTypeAuth, Name: "gh", SecretRef: "secret:cored-gh-token", Level: RequireLevelMust}}
	if err := ValidateRequires(rs); err != nil {
		t.Fatalf("合法 auth 声明被拒: %v", err)
	}
	// 明文 secretRef=拒绝入库（provider.md 规则 2 同口径）
	if err := ValidateRequires([]RequireDecl{{Type: RequireTypeAuth, Name: "gh", SecretRef: "ghp_plaintext"}}); err == nil || !strings.Contains(err.Error(), "引用式") {
		t.Fatalf("明文 secretRef 应拒绝: %v", err)
	}
	// 命中=无阻塞
	blocking, _ := ProbeRequires(rs, HostProbe{ResolveSecret: func(string) (string, error) { return "tok", nil }})
	if len(blocking) != 0 {
		t.Fatalf("凭据在账应满足: %v", blocking)
	}
	// 未命中=阻塞且带 input-secret 解决动作词
	blocking, _ = ProbeRequires(rs, HostProbe{ResolveSecret: func(string) (string, error) { return "", errors.New("未在账") }})
	if len(blocking) != 1 || !strings.Contains(blocking[0], "input-secret") {
		t.Fatalf("凭据不在账应阻塞并带引导动作: %v", blocking)
	}
	// 解析器缺席=不阻塞（提示）
	blocking, _ = ProbeRequires(rs, HostProbe{})
	if len(blocking) != 0 {
		t.Fatalf("解析器缺席应只提示: %v", blocking)
	}
}

// TestRequireGaps #406 结构化 gap 清单：cli→install-cli、auth→input-secret、
// connectOps→bind-connectOps；level=optional 不出 gap。
func TestRequireGaps(t *testing.T) {
	rs := []RequireDecl{
		{Type: RequireTypeCLI, Name: "gh", Version: ">=2", Level: RequireLevelMust},
		{Type: RequireTypeAuth, Name: "gh", SecretRef: "secret:cored-gh-token", Level: RequireLevelMust},
		{Type: RequireTypeCLI, Name: "optional-tool", Level: RequireLevelOptional},
	}
	missing := func(string) (string, error) { return "", errors.New("not found") }
	gaps := RequireGaps(rs, HostProbe{LookPath: missing, ResolveSecret: func(string) (string, error) { return "", errors.New("未在账") }})
	byAction := map[string]bool{}
	for _, g := range gaps {
		byAction[g.Action] = true
	}
	if len(gaps) != 2 || !byAction[GapActionInstallCLI] || !byAction[GapActionInputSecret] {
		t.Fatalf("gap 清单不符（应 2 项且动作词齐）：%+v", gaps)
	}
	// 全过=空清单（放行开启）
	gaps = RequireGaps(rs[:1], HostProbe{LookPath: func(string) (string, error) { return "/mock/gh", nil }, Version: func(string) (string, error) { return "gh version 2.0.0", nil }})
	if len(gaps) != 0 {
		t.Fatalf("全过应零 gap: %+v", gaps)
	}
}
