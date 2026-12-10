// scheme_mode_test.go —— #456 权限模式四态 agent scheme 声明面解析锚。
package scheme

import "testing"

func TestPermissionModeAndAuthLevel(t *testing.T) {
	mk := func(runtime map[string]any) *Scheme {
		return &Scheme{Spec: SpecBody{Runtime: runtime}}
	}

	// 全缺席：auto/1（缺省组合 = 默认直给零摩擦）。
	m, a, ok := mk(nil).PermissionModeAndAuthLevel()
	if m != "auto" || a != 1 || ok {
		t.Fatalf("缺席应 auto/1，得 %q/%d/%t", m, a, ok)
	}

	// 声明齐全。
	m, a, ok = mk(map[string]any{"permission": map[string]any{
		"mode": "ask", "authLevel": 4,
	}}).PermissionModeAndAuthLevel()
	if m != "ask" || a != 4 || !ok {
		t.Fatalf("声明应 ask/4，得 %q/%d/%t", m, a, ok)
	}

	// 大小写/字符串档位归一。
	m, a, ok = mk(map[string]any{"permission": map[string]any{
		"mode": "PASS", "authLevel": "5",
	}}).PermissionModeAndAuthLevel()
	if m != "pass" || a != 5 || !ok {
		t.Fatalf("归一应 pass/5，得 %q/%d/%t", m, a, ok)
	}

	// 非法枚举 fail-closed 回落 auto 且 ok=false。
	m, a, ok = mk(map[string]any{"permission": map[string]any{
		"mode": "bogus", "authLevel": 3,
	}}).PermissionModeAndAuthLevel()
	if m != "auto" || a != 3 || ok {
		t.Fatalf("非法 mode 应回落 auto+ok=false，得 %q/%d/%t", m, a, ok)
	}

	// 越界档 fail-closed 回落 1 且 ok=false。
	m, a, ok = mk(map[string]any{"permission": map[string]any{
		"mode": "deny", "authLevel": 9,
	}}).PermissionModeAndAuthLevel()
	if m != "deny" || a != 1 || ok {
		t.Fatalf("越界档应回落 1+ok=false，得 %q/%d/%t", m, a, ok)
	}
}
