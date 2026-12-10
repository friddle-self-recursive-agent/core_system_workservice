// chatdirect451_test.go —— default-task v2 chat 直达通道引擎侧对账（issue #451）。
//
// 设计依据：core_system_instance runtime/workflows/default-task-design.md §5——
// ChatTaskSubmitted 触发 → chat-direct 相位序列（无审批闸）；老 TaskStateChanged 入口
// 经典链保留；安全兜底=brakes+写面闸+maxRiskLevel（免的是人工放行不是纪律）。
package workflow

import (
	"strings"
	"testing"
	"time"
)

func TestChatDirectSpecHasNoApprovalGate(t *testing.T) {
	spec := chatDirectSpec()
	for _, p := range spec.Phases {
		if Phase(p) == AwaitingApproval {
			t.Fatalf("chat-direct 序列含审批闸相位 %s（§5.2 免审=无 AwaitingApproval）", p)
		}
	}
	// 相邻 advance 行物化完整（Idle→…→Reporting 首尾贯通）。
	cur := Idle
	steps := 0
	for {
		next, ok := spec.Can(cur, EdgeAdvance)
		if !ok {
			break
		}
		cur = next
		steps++
	}
	if cur != Reporting || steps != len(chatDirectPhases)-1 {
		t.Fatalf("chat-direct advance 链不贯通: end=%s steps=%d want end=Reporting steps=%d", cur, steps, len(chatDirectPhases)-1)
	}
	// ChatTaskSubmitted 入口边在册（Idle --entry:ChatTaskSubmitted--> Analyzing）。
	if to, ok := spec.Can(Idle, "entry:"+ChatTaskEvent); !ok || to != Analyzing {
		t.Fatalf("ChatTaskSubmitted 入口边缺失或落点错: to=%s ok=%v", to, ok)
	}
}

func TestChatTaskStartLandsChatDirect(t *testing.T) {
	rl := NewRunLog(&RunOptions{RingSize: 64})
	out := rl.StartRunOutcome(TriggerRecord{
		Seq: 1, Type: ChatTaskEvent, DedupKey: "chattask:sc-1:abc",
		ReceivedAt: time.Now(), Route: "workflows/default-task",
		Involved: "Session/cored/sc-1",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "default-task"})
	if !out.Accepted {
		t.Fatalf("ChatTaskSubmitted 受理被拒: reason=%s", out.Reason)
	}
	st := rl.State()
	if len(st.Runs) != 1 {
		t.Fatalf("run 数=%d want 1", len(st.Runs))
	}
	run := st.Runs[0]
	if run.Workflow != "default-task" || run.SpecSource != SpecBuiltin {
		t.Fatalf("锚解析错: wf=%s source=%s", run.Workflow, run.SpecSource)
	}
	if run.Status != RunRunning {
		t.Fatalf("chat 直达受理应 running（无闸挂起）: status=%s", run.Status)
	}
	if run.Phase != string(Planning) {
		t.Fatalf("入口步+首步 advance 应落 Planning（Idle→entry→Analyzing→advance→Planning）: phase=%s", run.Phase)
	}
	// 相位投影=chat-direct 序列（无 AwaitingApproval 词形）。
	for _, p := range run.Phases {
		if p == string(AwaitingApproval) {
			t.Fatalf("run 相位投影含 AwaitingApproval（chat 直达序列被经典序列遮蔽）: %v", run.Phases)
		}
	}
	// history 含入口行 entry:ChatTaskSubmitted。
	sawEntry := false
	for _, h := range run.History {
		if strings.HasPrefix(h.On, "entry:"+ChatTaskEvent) {
			sawEntry = true
		}
	}
	if !sawEntry {
		t.Fatalf("history 缺 entry:ChatTaskSubmitted 行: %+v", run.History)
	}
}

func TestClassicTaskTriggerKeepsClassicPhases(t *testing.T) {
	rl := NewRunLog(&RunOptions{RingSize: 64})
	out := rl.StartRunOutcome(TriggerRecord{
		Seq: 1, Type: "TaskStateChanged", DedupKey: "task:t1:queued",
		ReceivedAt: time.Now(), Route: "workflows/default-task",
		Involved: "Task/global/t1",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "default-task"})
	if !out.Accepted {
		t.Fatalf("经典触发受理被拒: reason=%s", out.Reason)
	}
	run := rl.State().Runs[0]
	sawApproval := false
	for _, p := range run.Phases {
		if p == string(AwaitingApproval) {
			sawApproval = true
		}
	}
	if !sawApproval {
		t.Fatalf("经典链相位投影应保留 AwaitingApproval（老入口零翻转）: %v", run.Phases)
	}
}
