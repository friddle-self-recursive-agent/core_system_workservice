package scheme

import "testing"

// #416 component 型 requires 词形准入与探活测试。
func TestValidateRequiresComponent416(t *testing.T) {
	ok := []RequireDecl{{Type: RequireTypeComponent, From: "market", Key: "connectops-codex"}}
	if err := ValidateRequires(ok); err != nil {
		t.Fatalf("component+market+key 词形应过: %v", err)
	}
	// from 缺省=market
	if err := ValidateRequires([]RequireDecl{{Type: RequireTypeComponent, Key: "connectops-codex"}}); err != nil {
		t.Fatalf("from 缺省应按 market 放行: %v", err)
	}
	cases := [][]RequireDecl{
		{{Type: RequireTypeComponent, From: "npm", Key: "x"}},          // 未知供给端
		{{Type: RequireTypeComponent, From: "market"}},                  // 缺 key
		{{Type: RequireTypeComponent, Key: ""}},                         // 缺 key（from 缺省）
	}
	for i, rs := range cases {
		if err := ValidateRequires(rs); err == nil {
			t.Fatalf("case %d 应拒绝", i)
		}
	}
}

func TestProbeRequiresComponent416(t *testing.T) {
	rs := []RequireDecl{{Type: RequireTypeComponent, Key: "connectops-codex"}}
	// 解析器缺席=提示不阻塞
	blocking, advisory := ProbeRequires(rs, HostProbe{})
	if len(blocking) != 0 || len(advisory) == 0 {
		t.Fatalf("nil HasComponent 应只提示: blocking=%v advisory=%v", blocking, advisory)
	}
	// 在账=过
	b, _ := ProbeRequires(rs, HostProbe{HasComponent: func(string) (bool, string) { return true, "" }})
	if len(b) != 0 {
		t.Fatalf("在账不应阻塞: %v", b)
	}
	// 未在账=阻塞并给 component-install 指引
	b, _ = ProbeRequires(rs, HostProbe{HasComponent: func(string) (bool, string) { return false, "market 无此条目" }})
	if len(b) != 1 || !containsSub(b[0], "component-install") {
		t.Fatalf("未在账应阻塞并指引: %v", b)
	}
}

func TestRequireGapsComponent416(t *testing.T) {
	rs := []RequireDecl{{Type: RequireTypeComponent, Key: "connectops-codex"}}
	gaps := RequireGaps(rs, HostProbe{HasComponent: func(string) (bool, string) { return false, "" }})
	if len(gaps) != 1 {
		t.Fatalf("应出 1 项 gap: %+v", gaps)
	}
	g := gaps[0]
	if g.Action != GapActionInstallComponent || g.Name != "connectops-codex" || g.Type != "component" {
		t.Fatalf("gap 词形不符（action=component-install，name=key）: %+v", g)
	}
}

func containsSub(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
