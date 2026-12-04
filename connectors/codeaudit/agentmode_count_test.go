// agentmode_count_test.go —— verify-retry 死循环治理·agent 规则与 code-audit 计数分离（判据锚）：
// mode:agent/human 规则行（R-ENG-8 tmp-files、R-UX-3 brand language 族）不经 code-audit——
// 列 skipped 供对账，绝不计入 findings/errorFindings；code 行 findings 照常产出。
package codeaudit

import (
	"testing"
)

// TestAgentModeRulesNeverCountedAsCodeFindings agent 行不进 findings——只有 code 行参与计数。
// 线上 131 形态对账锚：R-ENG-8/R-UX-3（mode:agent）即使声明 severity=error 也不得落
// error findings 卡 Verify——卡 Verify 的 error findings 只能来自 mode:code 规则。
func TestAgentModeRulesNeverCountedAsCodeFindings(t *testing.T) {
	c := New()
	// 无 target 遍历面依赖：agent 行先被路由掉；code 行给未注册 checker=unbound（显式失败
	// 走 unbound 通道，也不进 findings）——两类「非 findings」通道分立可判。
	res := invokeAudit(t, c, map[string]any{
		"target": "/tmp",
		"checks": []map[string]any{
			{"rule": "R-ENG-8", "mode": "agent", "severity": "error"},
			{"rule": "R-UX-3", "mode": "agent", "severity": "error"},
			{"rule": "R-DOC-6", "mode": "code", "checker": "lint/absent.sh"},
		},
	})
	if len(res.Findings) != 0 {
		t.Fatalf("agent 规则不得计入 code-audit findings，得 %+v", res.Findings)
	}
	if len(res.Skipped) != 2 {
		t.Fatalf("agent 规则应列 skipped 供对账（2 行），得 %+v", res.Skipped)
	}
	for _, s := range res.Skipped {
		if s.Rule != "R-ENG-8" && s.Rule != "R-UX-3" {
			t.Fatalf("skipped 意外行 %q", s.Rule)
		}
	}
	if len(res.Unbound) != 1 || res.Unbound[0].Rule != "R-DOC-6" {
		t.Fatalf("code 行未注册 checker 应落 unbound（显式失败不冒充），得 %+v", res.Unbound)
	}
	// 对账：上例失败通道=unbound 非 findings——verify gate 侧 errorFindings 只数 findings，
	// agent/human 行在整个 audit 面零 findings 产出（本断言= res.Findings 已空 + skipped 满）。
}

// TestHumanModeRulesSkipped 同口径补 human 词形（不归 code-audit，不冒充零发现通道）。
func TestHumanModeRulesSkipped(t *testing.T) {
	c := New()
	res := invokeAudit(t, c, map[string]any{
		"target": "/tmp",
		"checks": []map[string]any{
			{"rule": "R-HUMAN-1", "mode": "human"},
			{"rule": "R-ENG-8", "mode": "agent"},
		},
	})
	if len(res.Findings) != 0 || len(res.Unbound) != 0 {
		t.Fatalf("agent/human 行不得产出 findings/unbound，得 findings=%+v unbound=%+v", res.Findings, res.Unbound)
	}
	if len(res.Skipped) != 2 {
		t.Fatalf("agent/human 各列一行 skipped，得 %+v", res.Skipped)
	}
}
