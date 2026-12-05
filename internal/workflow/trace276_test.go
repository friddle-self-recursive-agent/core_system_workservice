package workflow

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

func TestCleanupWorkflowDefaultDisabled(t *testing.T) {
	if !IsBuiltin(BuiltinWorkflowCleanup) {
		t.Fatalf("%s 应在 builtinSet 中注册", BuiltinWorkflowCleanup)
	}
	if !BuiltinDefaultDisabled(BuiltinWorkflowCleanup) {
		t.Fatalf("%s 必须默认关闭", BuiltinWorkflowCleanup)
	}
	runs := NewRunLog(nil)
	// 自动/定时触发必须被 disabled-rule 拦截。
	out := runs.StartRunOutcome(TriggerRecord{
		Seq: 1, Type: "TimerTick", Source: "timer",
		Route: "workflows/" + BuiltinWorkflowCleanup,
		Involved: "Workflow/global/" + BuiltinWorkflowCleanup, ReceivedAt: time.Now(),
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/" + BuiltinWorkflowCleanup})
	if out.Accepted || out.Reason != StartReasonDisabled {
		t.Fatalf("默认关闭的清理 workflow 不应被自动触发: %+v", out)
	}
	// 手动触发允许执行。
	outManual := runs.StartRunOutcome(TriggerRecord{
		Seq: 2, Type: "ManualRun", Source: "manual",
		Route: "workflows/" + BuiltinWorkflowCleanup,
		Involved: "Workflow/global/" + BuiltinWorkflowCleanup, ReceivedAt: time.Now(),
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/" + BuiltinWorkflowCleanup})
	if !outManual.Accepted || outManual.RunID == 0 {
		t.Fatalf("手动触发清理 workflow 应受理: %+v", outManual)
	}
}

func TestTrace276InterventionsArtifactsRawSessionsRelationsPersist(t *testing.T) {
	store, err := runtimestore.Open("sqlite", t.TempDir()+"/rt.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	runs := NewRunLog(&RunOptions{Store: store})
	out := runs.StartRunOutcome(TriggerRecord{
		Seq: 10, EventID: "ev-276", Type: "GhIssueEvent",
		Route:      "workflows/dev-delivery",
		Involved:   "Repository/global/core_system_workservice#276",
		ReceivedAt: time.Now(),
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-delivery"})
	if !out.Accepted {
		t.Fatalf("StartRunOutcome 失败: %+v", out)
	}
	runID := out.RunID

	// 1. 节点显式产物（含 defer 决策文档）。
	if !runs.RecordArtifact(runID, NodeArtifact{
		Node: "batch-judge", Phase: "Analyzing", Kind: "WorkflowPlan", Name: "plan-run1",
		Role: "defer", Summary: "无批可判→defer",
	}) {
		t.Fatal("RecordArtifact 应返回 true")
	}

	// 2. Raw session 落稿登记（同步挂入 NodeArtifacts）。
	if !runs.RecordRawSession(runID, RawSessionRef{
		Node: "developer-system", Phase: "Executing", SessionID: "session-dev-276",
		DocName: "session-raw-run1-developer-system", SourcePath: "/tmp/service.log", Bytes: 2048,
	}) {
		t.Fatal("RecordRawSession 应返回 true")
	}

	// 3. Commit 与 Issue 关联登记（含自动从 Involved 种子化的 #276）。
	if !runs.RecordCommits(runID, []RunCommitRef{{
		SHA: "abcdef1234567890", Repo: "core_system_workservice", Branch: "agent/issue-276",
		Message: "fix: run 全留痕 #276", Files: []string{"internal/workflow/trace276.go"},
	}}) {
		t.Fatal("RecordCommits 应返回 true")
	}
	runs.RecordIssues(runID, []RunIssueRef{{
		Repo: "core_system_workservice", Number: 275, Title: "defer 决策落稿", Action: "defer",
	}})

	// 4. 推进到 AwaitingApproval 并代批通过（approval-delegated）+ 人工答复（escalation-answer）。
	runs.Advance() // Analyzing → AwaitingApproval (suspended)
	runs.ResumeSignal(TriggerRecord{
		Type: "ApprovalGranted", TargetRun: runID, EventID: "ev-grant-1",
		Actor: "alice", DelegatedBy: "bob", Note: "已核验 diff，代 bob 批准放行",
	})
	runs.HumanAnswerSignal(TriggerRecord{
		Type: SignalEscalateAnswered, TargetRun: runID, EventID: "ev-ans-1",
		Actor: "friddle", Note: "保留全量留痕，清理开关默认关闭", At: time.Now(),
	})

	// 重建 RunLog 从 SQLite 恢复，校验所有 #276 留痕字段无损持久化与恢复。
	reloaded := NewRunLog(&RunOptions{Store: store})
	st := reloaded.State()
	if len(st.Runs) != 1 {
		t.Fatalf("恢复后 run 数量=%d，期望 1", len(st.Runs))
	}
	got := st.Runs[0]
	if len(got.NodeArtifacts) < 2 {
		t.Fatalf("恢复后 NodeArtifacts 缺席: %+v", got.NodeArtifacts)
	}
	if len(got.RawSessions) != 1 || got.RawSessions[0].DocName != "session-raw-run1-developer-system" {
		t.Fatalf("恢复后 RawSessions 不符: %+v", got.RawSessions)
	}
	if len(got.Relations.Commits) != 1 || got.Relations.Commits[0].Short != "abcdef1" {
		t.Fatalf("恢复后 Commits 不符: %+v", got.Relations.Commits)
	}
	if len(got.Relations.Issues) != 2 {
		t.Fatalf("恢复后 Issues 应含种子 #276 + 登记 #275，得 %+v", got.Relations.Issues)
	}
	var sawDelegated, sawAnswer bool
	for _, iv := range got.Interventions {
		if iv.Kind == InterventionApprovalDelegated && iv.Actor == "alice" && iv.DelegatedBy == "bob" && iv.Content != "" {
			sawDelegated = true
		}
		if iv.Kind == InterventionEscalateAnswer && iv.Actor == "friddle" && iv.Content == "保留全量留痕，清理开关默认关闭" {
			sawAnswer = true
		}
	}
	if !sawDelegated || !sawAnswer {
		t.Fatalf("恢复后人工介入节点缺席（delegated=%v answer=%v）: %+v", sawDelegated, sawAnswer, got.Interventions)
	}
}
