package workflow

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

// issue #339 —— run 任务名：确定性源优先、LLM 异步兜底、人工重命名保护、写穿透恢复。

func titleBind(name string) ExecutorBinding { return ExecutorBinding{Executor: ExecWorkflow, Target: name} }

// TitleOfLatest 最新 run 的任务名（环内）。
func titleOfLatest(t *testing.T, r *RunLog) RunRecord {
	t.Helper()
	st := r.State()
	if len(st.Runs) == 0 {
		t.Fatal("run 未落环")
	}
	return st.Runs[len(st.Runs)-1]
}

func TestRunTitleTimerTick(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	r.StartRun(TriggerRecord{Seq: 1, Type: TypeTimerTick, DedupKey: "timer:1",
		ReceivedAt: time.Date(2026, 12, 7, 15, 4, 0, 0, time.UTC),
		Route: "workflows/gh-issue-trigger", Involved: "Workflow/global/gh-issue-trigger"},
		titleBind("gh-issue-trigger"))
	got := titleOfLatest(t, r)
	if got.Title != "gh-issue-trigger 12-07 15:04" {
		t.Fatalf("timer 任务名词形不符: %q", got.Title)
	}
}

func TestRunTitleDocApplied(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	r.StartRun(TriggerRecord{Seq: 1, Type: "DocApplied", DedupKey: "apply:1",
		ReceivedAt: time.Now(), Route: "owner-workflow", Involved: "Workflow/core/core-workflow"},
		titleBind("core-workflow"))
	if got := titleOfLatest(t, r); got.Title != "应用 core-workflow" {
		t.Fatalf("DocApplied 任务名词形不符: %q", got.Title)
	}
}

func TestRunTitleIssueCacheHit(t *testing.T) {
	r := NewRunLog(&RunOptions{IssueTitle: func(repo string, num int64) (string, bool) {
		if repo != "core_system_workservice" || num != 339 {
			t.Fatalf("repo/num 不符: %s#%d", repo, num)
		}
		return "runs 缺任务名：创建时应命名任务", true
	}})
	r.StartRun(TriggerRecord{Seq: 1, Type: "GhIssueEvent", DedupKey: "gh-issue:x:339",
		ReceivedAt: time.Now(), Route: "owner-workflow",
		Involved: "Repository/global/core_system_workservice#339"},
		titleBind("gh-issue-trigger"))
	got := titleOfLatest(t, r)
	if got.Title != "#339 runs 缺任务名：创建时应命名任务" {
		t.Fatalf("issue 词形任务名不符: %q", got.Title)
	}
}

func TestRunTitleFallbackInvolvedName(t *testing.T) {
	r := NewRunLog(&RunOptions{}) // 无任何补名面——确定性 involved 提炼兜底
	r.StartRun(TriggerRecord{Seq: 1, Type: "CustomEvent", DedupKey: "c:1",
		ReceivedAt: time.Now(), Route: "owner-workflow",
		Involved: "Agent/global/core-headless"},
		titleBind("developer-loop"))
	if got := titleOfLatest(t, r); got.Title != "core-headless" {
		t.Fatalf("involved 提炼任务名不符: %q", got.Title)
	}
}

func TestRunTitleAsyncLLMAndManualProtection(t *testing.T) {
	summarized := make(chan string, 1)
	r := NewRunLog(&RunOptions{
		TitleSummarizer: func(ctx context.Context, run RunRecord) (string, error) {
			summarized <- "修复 issue 审批链路"
			return "修复 issue 审批链路", nil
		},
	})
	r.StartRun(TriggerRecord{Seq: 1, Type: "GhIssueEvent", DedupKey: "gh-issue:x:1",
		ReceivedAt: time.Now(), Route: "owner-workflow",
		Involved: "Repository/global/core_system_workservice#1"},
		titleBind("gh-issue-trigger")) // 缓存缺席→异步 LLM 补名
	select {
	case <-summarized:
	case <-time.After(3 * time.Second):
		t.Fatal("LLM 摘要未被异步调用")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if titleOfLatest(t, r).Title == "修复 issue 审批链路" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := titleOfLatest(t, r); got.Title != "修复 issue 审批链路" {
		t.Fatalf("异步补名未落: %q", got.Title)
	}
	// 人工重命名覆盖 + manual 标记 + 不再被自动补名覆盖
	if !r.RenameTitle(titleOfLatest(t, r).Run, "我改的任务名") {
		t.Fatal("RenameTitle 未命中")
	}
	got := titleOfLatest(t, r)
	if got.Title != "我改的任务名" || got.TitleSource != TitleSourceManual {
		t.Fatalf("人工重命名未落/无 manual 标记: %q %q", got.Title, got.TitleSource)
	}
	if !r.SetTitle(got.Run, "自动词不该进来") {
		t.Fatal("SetTitle 应命中但拒绝覆盖")
	}
	if titleOfLatest(t, r).Title != "我改的任务名" {
		t.Fatal("人工词被自动回填覆盖")
	}
}

func TestRunTitlePersistRoundTrip(t *testing.T) {
	store := mustOpenStore(t)
	r := NewRunLog(&RunOptions{Store: store})
	r.StartRun(TriggerRecord{Seq: 1, Type: "DocApplied", DedupKey: "apply:1",
		ReceivedAt: time.Now(), Route: "owner-workflow", Involved: "Document/core/部署手册"},
		titleBind("developer-loop"))
	rows, err := store.ListRuns(10, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("store 行集不符: %v %d", err, len(rows))
	}
	if rows[0].Title != "应用 部署手册" {
		t.Fatalf("写穿透 title 列缺席: %q", rows[0].Title)
	}
	// 人工重命名写穿透 + TitleSource 侧车恢复
	run := titleOfLatest(t, r)
	if !r.RenameTitle(run.Run, "手工命名") {
		t.Fatal("RenameTitle 未命中")
	}
	rows, _ = store.ListRuns(10, 0)
	if rows[0].Title != "手工命名" {
		t.Fatalf("重命名未写穿透: %q", rows[0].Title)
	}
}

// mustOpenStore 测试存储（内存实现——registry 同款词形）。
func mustOpenStore(t *testing.T) runtimestore.Store {
	t.Helper()
	s, err := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "title.db"))
	if err != nil {
		t.Fatalf("store 打开失败: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
