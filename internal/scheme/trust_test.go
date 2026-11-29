// trust_test.go —— BUG-014 / issue #43 scheme adapter 词形投影验收。
package scheme

import "testing"

func TestEffectiveTrustLevelFailSafe(t *testing.T) {
	cases := []struct {
		name string
		spec map[string]any
		want string
	}{
		{"缺省 external 防呆", map[string]any{}, TrustLevelExternal},
		{"非法词 external", map[string]any{"trustLevel": "maybe"}, TrustLevelExternal},
		{"显式 internal", map[string]any{"trustLevel": "trusted"}, TrustLevelTrusted},
		{"显式 external", map[string]any{"trustLevel": "external"}, TrustLevelExternal},
		{"大小写归一", map[string]any{"trustLevel": "Trusted"}, TrustLevelTrusted},
		{"nil spec", nil, TrustLevelExternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EffectiveTrustLevel(tc.spec); got != tc.want {
				t.Fatalf("EffectiveTrustLevel()=%q want %q", got, tc.want)
			}
		})
	}
}

func TestBuiltinConnectorTrustLevel(t *testing.T) {
	for _, name := range []string{"gitfs", "dsh", "codeaudit", "deployhealth", "docsdocs"} {
		if !IsBuiltinInternalConnector(name) {
			t.Fatalf("%s 应为 builtin 内部连接器", name)
		}
		if got := EffectiveConnectorTrustLevel(nil, name); got != TrustLevelTrusted {
			t.Fatalf("%s 缺省应为 trusted，得 %s", name, got)
		}
	}
	// 外部连接器（含 connectops-gh）缺省 external 防呆
	if IsBuiltinInternalConnector("connectops-gh") || EffectiveConnectorTrustLevel(nil, "connectops-gh") != TrustLevelExternal {
		t.Fatal("connectops-gh 必须缺省 external")
	}
	// 显式声明覆盖代码内建清单（防呆优先）
	if got := EffectiveConnectorTrustLevel(map[string]any{"trustLevel": "external"}, "gitfs"); got != TrustLevelExternal {
		t.Fatalf("显式 external 应覆盖 builtin 缺省，得 %s", got)
	}
}

func TestParseTrustGatePolicy(t *testing.T) {
	// 未声明/关断=零翻转
	for _, raw := range []any{nil, map[string]any{"enabled": false}, "garbage"} {
		if p, ok := ParseTrustGatePolicy(raw); ok || p.Enabled {
			t.Fatalf("未点亮声明被误判为闸门: %+v ok=%v", p, ok)
		}
	}
	// 设计文档词形（enabled+mode+verifierRef+onReject）
	p, ok := ParseTrustGatePolicy(map[string]any{
		"enabled": true, "mode": "agent", "verifierRef": "connectops-code-audit/verify-external", "onReject": "ask",
	})
	if !ok || !p.Enabled || p.Mode != "agent" || p.OnReject != "ask" || p.VerifierRef == "" {
		t.Fatalf("设计词形解析失败: %+v ok=%v", p, ok)
	}
	// 实施要点词形（直接 mode + skipFor）；缺省 mode/onReject 走保守值
	p, ok = ParseTrustGatePolicy(map[string]any{
		"mode": "whatever", "skipFor": []any{"connectops-internal", "provider/local"},
	})
	if !ok || p.Mode != "code" || p.OnReject != "sanitize" || len(p.SkipFor) != 2 {
		t.Fatalf("skipFor/缺省归一化失败: %+v ok=%v", p, ok)
	}
	// both 模式
	if p, ok := ParseTrustGatePolicy(map[string]any{"enabled": true, "mode": "both"}); !ok || p.Mode != "both" {
		t.Fatalf("both 模式解析失败: %+v ok=%v", p, ok)
	}
	// workflow adapter 兜底入口（scheme.yaml 未注册该行时零翻转）
	sch := loadCoreScheme(t)
	if p, ok := sch.TrustGateAdapter(); ok || p.Enabled {
		t.Fatalf("scheme.yaml 未声明 adapter.trustGate 时不应冒充点亮：%+v ok=%v", p, ok)
	}
	// 从 workflow spec 整体取
	w, ok := WorkflowTrustGate(map[string]any{"trustGate": map[string]any{"enabled": true, "mode": "code"}})
	if !ok || w.Mode != "code" {
		t.Fatalf("WorkflowTrustGate 失败: %+v ok=%v", w, ok)
	}
}

func TestNewTrustFieldsAdmission(t *testing.T) {
	sch := loadCoreScheme(t)
	k, err := sch.Lookup("Workflow")
	if err != nil {
		t.Fatal(err)
	}
	doc := `---
kind: Workflow
scope: global
name: wf-trust-accept
spec:
  phases: [{name: p1}]
  trustGate:
    enabled: true
    mode: both
    verifierRef: "connectops-code-audit/verify-external"
    onReject: sanitize
    skipFor: [provider/local]
  flow:
    nodes:
      - {name: n1, phase: p1, unit: connectops, connector: connectops-gh, contextPassing: {previousRound: true, fields: [issue]}}
---
# wf
`
	if err := ValidateDoc(k, []byte(doc)); err != nil {
		t.Fatalf("trustGate + contextPassing 文档被准入拒绝: %v", err)
	}
	// 枚举越词必须被拦（出现即校验）
	bad := `---
kind: Workflow
scope: global
name: wf-trust-bad
spec:
  phases: [{name: p1}]
  trustGate: {enabled: true, mode: wizard, onReject: sanitize}
---
# wf
`
	if err := ValidateDoc(k, []byte(bad)); err == nil {
		t.Fatal("trustGate.mode 越词未被准入拒绝（枚举闸门回潮）")
	}
}
