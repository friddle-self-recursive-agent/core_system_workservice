package workflow

import (
	"testing"
	"time"
)

func TestChatTaskOnlyUsesSimpleTask(t *testing.T) {
	for _, old := range []string{"default-task", "simple-shot"} {
		if IsBuiltin(old) || len(Builtin(old).Phases) != 0 {
			t.Fatal("retired task resolves to an executable workflow", old)
		}
	}
	for _, target := range []string{"install-task", "default-task", "simple-shot", "simple-task"} {
		rl := NewRunLog(&RunOptions{RingSize: 64})
		out := rl.StartRunOutcome(TriggerRecord{Type: ChatTaskEvent, Route: "workflows/" + target, Involved: "Session/cored/test"}, ExecutorBinding{Executor: ExecWorkflow, Target: target})
		if target != "simple-task" {
			if out.Accepted || out.Reason != "chat-task-route-mismatch" || rl.State().Started != 0 {
				t.Fatal(target, out)
			}
			continue
		}
		if !out.Accepted {
			t.Fatal(out)
		}
		run := rl.State().Runs[0]
		if run.Workflow != target || run.Phase != string(Executing) || len(run.Phases) != 3 {
			t.Fatalf("%+v", run)
		}
	}
}

func TestInstallTaskKeepsApproval(t *testing.T) {
	rl := NewRunLog(&RunOptions{RingSize: 64})
	out := rl.StartRunOutcome(TriggerRecord{
		Seq: 1, Type: "TaskStateChanged", Source: "setup", DedupKey: "task:t1:queued",
		ReceivedAt: time.Now(), Route: "workflows/install-task",
		Involved: "Task/global/t1",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "install-task"})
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
