package permission

import (
	"strings"
	"testing"
)

func TestParseMode(t *testing.T) {
	cases := []struct {
		in   any
		want Mode
		ok   bool
	}{
		{"auto", ModeAuto, true},
		{"PASS", ModePass, true},
		{" deny ", ModeDeny, true},
		{"Ask", ModeAsk, true},
		{"bogus", DefaultMode, false},
		{"", DefaultMode, false},
		{nil, DefaultMode, false},
		{7, DefaultMode, false},
	}
	for _, c := range cases {
		got, ok := ParseMode(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseMode(%v) = (%q,%t), want (%q,%t)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseAuthLevel(t *testing.T) {
	cases := []struct {
		in   any
		want int
		ok   bool
	}{
		{1, 1, true}, {5, 5, true}, {int64(3), 3, true}, {float64(2), 2, true},
		{"4", 4, true}, {" 2 ", 2, true},
		{0, 1, false}, {6, 1, false}, {"x", 1, false}, {nil, 1, false},
	}
	for _, c := range cases {
		got, ok := ParseAuthLevel(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseAuthLevel(%v) = (%d,%t), want (%d,%t)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestCheckModeFourStates(t *testing.T) {
	s := loadFixtures(t)
	allowedSub := Subject{User: "agent:ci", Roles: []string{"role/devtools-admin"}}
	deniedSub := Subject{User: "agent:guest", Roles: []string{"role/guest"}}
	callScope := "ops/onedev-ci" // 敏感度 3

	// pass：即使主体无任何 role，也直接放行。
	v := s.CheckMode(deniedSub, callScope, "call", ByRole, ModePass, 1)
	if !v.Allow || v.NeedApproval || v.Mode != ModePass {
		t.Fatalf("pass 应放行: %+v", v)
	}

	// deny：即使主体有全权 role，也全拒。
	v = s.CheckMode(allowedSub, callScope, "call", ByRole, ModeDeny, 1)
	if v.Allow || v.NeedApproval || v.Mode != ModeDeny {
		t.Fatalf("deny 应拒绝: %+v", v)
	}

	// ask + 档 1：敏感度 3 < 4 → 放行（只有高敏动作才问）。
	v = s.CheckMode(deniedSub, callScope, "call", ByRole, ModeAsk, 1)
	if !v.Allow || v.NeedApproval || v.Sensitivity != 3 {
		t.Fatalf("ask/档1 低敏动作应放行: %+v", v)
	}

	// ask + 档 5：任意动作抬到 5 ≥ 4 → 升级审批（几乎每个动作都问）。
	v = s.CheckMode(deniedSub, callScope, "read", ByRole, ModeAsk, 5)
	if v.Allow || !v.NeedApproval || v.Sensitivity != 5 {
		t.Fatalf("ask/档5 应升级审批: %+v", v)
	}

	// ask + 档 3：高敏动作（approve，内在 5）→ 升级。
	v = s.CheckMode(deniedSub, "global", "approve", ByRole, ModeAsk, 3)
	if v.Allow || !v.NeedApproval {
		t.Fatalf("ask/档3 高敏动作应升级: %+v", v)
	}

	// auto 缺省档 1：role 通过 = 放行（既有语义零翻转）。
	v = s.CheckMode(allowedSub, callScope, "call", ByRole, ModeAuto, 1)
	if !v.Allow || v.NeedApproval || v.Reason == "" {
		t.Fatalf("auto 命中 role 应放行且留痕: %+v", v)
	}

	// auto 缺省 auto+1：无 role + 低敏动作 = 既有拒绝（零审批摩擦——不升级 ask）。
	v = s.CheckMode(deniedSub, callScope, "call", ByRole, ModeAuto, 1)
	if v.Allow || v.NeedApproval {
		t.Fatalf("auto+1 无 role 应维持拒绝不升级 ask: %+v", v)
	}

	// auto + 档 5：自评未通过 + 高敏动作升级 ask。
	v = s.CheckMode(deniedSub, "global", "approve", ByRole, ModeAuto, 5)
	if v.Allow || !v.NeedApproval {
		t.Fatalf("auto/档5 自评失败高敏动作应升级 ask: %+v", v)
	}
}

func TestCheckModeFailClosedDefaults(t *testing.T) {
	s := &System{}
	// 非法 mode/authLevel 回落 auto/1：无 role → 既有拒绝（不误放行）。
	v := s.CheckMode(Subject{User: "u"}, "global", "read", ByRole, Mode("bogus"), 99)
	if v.Mode != ModeAuto || v.AuthLevel != 1 || v.Allow {
		t.Fatalf("非法参数应 fail-closed 回落 auto/1 拒绝: %+v", v)
	}
	if !strings.Contains(v.AuditLine(), "mode=auto") || !strings.Contains(v.AuditLine(), "authLevel=1") {
		t.Fatalf("审计行缺档位锚: %s", v.AuditLine())
	}
}

func TestSandboxMapping(t *testing.T) {
	// 四态为权威词表；宿主沙箱档只是落地参数（不混用两套词表）。
	if got := ModeToSandbox(ModePass); got != "danger-full-access" {
		t.Errorf("pass 沙箱=%q", got)
	}
	if got := ModeToSandbox(ModeAuto); got != "danger-full-access" {
		t.Errorf("auto 沙箱=%q", got)
	}
	if got := ModeToSandbox(ModeAsk); got != "workspace-write" {
		t.Errorf("ask 沙箱=%q", got)
	}
	if got := ModeToSandbox(ModeDeny); got != "plan" {
		t.Errorf("deny 沙箱=%q", got)
	}
	// 反向兼容既有 scheme 词形；未知 fail-safe 到 auto 不放大权限。
	for in, want := range map[string]Mode{
		"danger-full-access": ModeAuto, "accept-edits": ModeAuto,
		"workspace-write": ModeAsk, "plan": ModeDeny, "weird": ModeAuto, "": ModeAuto,
	} {
		if got := SandboxToMode(in); got != want {
			t.Errorf("SandboxToMode(%q)=%q want %q", in, got, want)
		}
	}
	// 既有缺省 danger-full-access 往返后仍是同一沙箱档（零翻转）。
	if got := ModeToSandbox(SandboxToMode("danger-full-access")); got != "danger-full-access" {
		t.Errorf("既有缺省档往返漂移: %q", got)
	}
}
