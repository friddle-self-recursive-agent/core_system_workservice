// authorization_grant_outcome_test.go —— GrantStore 结局账机读锚（issue #293）：
// 连败 GrantOutcomeFailureLimit（2）次→记忆行自动失效（Check 未命中）+invalidated 回执；
// 成功清零连败；同 (run,键) 重复回写幂等零计数。
package apiserver

import "testing"

func TestGrantStoreOutcomeLedger(t *testing.T) {
	s := NewGrantStore("")
	s.Grant("wf-a", "workflow.trigger:devplan", 7, "human")

	if ok, _ := s.Check("wf-a", "workflow.trigger:devplan", 7); !ok {
		t.Fatal("预置：记忆应命中")
	}
	// 第 1 败：阈值下，不失效不升级。
	if inv := s.RecordOutcome("wf-a", "workflow.trigger:devplan", 101, false); inv {
		t.Fatal("1 败不应触发失效")
	}
	if ok, _ := s.Check("wf-a", "workflow.trigger:devplan", 7); !ok {
		t.Fatal("1 败不应失效记忆行")
	}
	// 幂等：同 run 重复回写零计数。
	if inv := s.RecordOutcome("wf-a", "workflow.trigger:devplan", 101, false); inv {
		t.Fatal("同 run 重复回写应幂等零计数")
	}
	// 第 2 败（新 run）：连败达 GrantOutcomeFailureLimit——自动失效 + invalidated=true。
	if inv := s.RecordOutcome("wf-a", "workflow.trigger:devplan", 102, false); !inv {
		t.Fatal("连败达阈值应回执 invalidated=true")
	}
	if ok, _ := s.Check("wf-a", "workflow.trigger:devplan", 7); ok {
		t.Fatal("连败达阈值应自动失效记忆行（Check 未命中=闸锚拒绝放行）")
	}
	// 失效后再败（无行可失效）：invalidated=false。
	if inv := s.RecordOutcome("wf-a", "workflow.trigger:devplan", 103, false); inv {
		t.Fatal("记忆行已失效后再败不应再回执 invalidated")
	}
	// 人工再批重建 + 成功清账：半途一败不误杀。
	s.Grant("wf-a", "workflow.trigger:devplan", 7, "human")
	if inv := s.RecordOutcome("wf-a", "workflow.trigger:devplan", 104, true); inv {
		t.Fatal("成功回写不应触发失效")
	}
	if inv := s.RecordOutcome("wf-a", "workflow.trigger:devplan", 105, false); inv {
		t.Fatal("成功清账后 1 败不应触发失效（阈值从零起算）")
	}
	if ok, _ := s.Check("wf-a", "workflow.trigger:devplan", 7); !ok {
		t.Fatal("成功清账后记忆应延续")
	}
	// 失效落盘语义：持久化文件下同键失效状态随 save 落账（重建仅经人批 Grant 通路）。
	s2 := NewGrantStore("")
	s2.Grant("wf-b", "workflow.trigger:x", 1, "human")
	s2.RecordOutcome("wf-b", "workflow.trigger:x", 201, false)
	s2.RecordOutcome("wf-b", "workflow.trigger:x", 202, false)
	if ok, _ := s2.Check("wf-b", "workflow.trigger:x", 1); ok {
		t.Fatal("独立键连败 2 应失效")
	}
	if ok, _ := s.Check("wf-a", "workflow.trigger:devplan", 7); !ok {
		t.Fatal("键间隔离：wf-a 记忆不应被 wf-b 连败波及")
	}
}
