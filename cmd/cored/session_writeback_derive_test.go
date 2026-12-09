// session_writeback_derive_test.go —— #217 完成回执三词生产面单测：
// 会话日志机读行解析（末次胜出/占位词丢弃/decision 兜底/JSON）、involved 解析、
// git 分支 diff 兜底、enrich 端到端（日志 → 回执拷贝）。
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestParseWritebackConclusion(t *testing.T) {
	text := strings.Join([]string{
		"【会话完成回写（#217 结构账·机读，结论末尾逐行输出）】",
		"filesTouched: <本 issue 改到的仓内相对路径，逗号分隔；无改动留空>",
		"verdict: done|blocked",
		"lessons: <仓级教训，分号分隔；无则留空>",
		"……会话过程……",
		"filesTouched: cmd/cored/agentctx.go, internal/repository/session_config.go",
		"verdict: done",
		"lessons: build 前先 go mod tidy；worktree 先 go vet",
		"[decision:done]",
	}, "\n")
	files, verdict, lessons := parseWritebackConclusion(text)
	if len(files) != 2 || files[1] != "internal/repository/session_config.go" {
		t.Fatalf("files 解析不符: %+v", files)
	}
	if verdict != "done" {
		t.Fatalf("verdict=%q", verdict)
	}
	if len(lessons) != 2 || lessons[1] != "worktree 先 go vet" {
		t.Fatalf("lessons 解析不符: %+v", lessons)
	}
	// 模板占位行不冒充；[decision:blocked] 兜底 verdict
	files2, verdict2, _ := parseWritebackConclusion("filesTouched: <本 issue 改到的仓内相对路径，逗号分隔；无改动留空>\n[decision:blocked]")
	if len(files2) != 0 || verdict2 != "blocked" {
		t.Fatalf("占位/decision 兜底不符: files=%v verdict=%q", files2, verdict2)
	}
	// JSON 数组词形
	files3, _, lessons3 := parseWritebackConclusion(`filesTouched: ["a.go","b.go"]` + "\n" + `lessons: ["l1","l2"]`)
	if len(files3) != 2 || files3[0] != "a.go" {
		t.Fatalf("JSON files=%v", files3)
	}
	if len(lessons3) != 2 || lessons3[1] != "l2" {
		t.Fatalf("JSON lessons=%v", lessons3)
	}
	// 零命中=全空（诚实缺席）
	f4, v4, l4 := parseWritebackConclusion("普通结论，无结构化行")
	if len(f4) != 0 || v4 != "" || len(l4) != 0 {
		t.Fatalf("零命中应空: %v %q %v", f4, v4, l4)
	}
}

func TestInvolvedRepoAndIssue(t *testing.T) {
	cases := []struct{ in, repo, issue string }{
		{"Repository/global/core_system_workservice#217", "core_system_workservice", "217"},
		{"Repository/core_system_workservice#42", "core_system_workservice", "42"},
		{"Repository/global/core_system_workservice", "core_system_workservice", ""},
		{"Workflow/global/gh-issue-trigger", "", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		repo, issue := involvedRepoAndIssue(c.in)
		if repo != c.repo || issue != c.issue {
			t.Fatalf("involvedRepoAndIssue(%q)=(%q,%q) want=(%q,%q)", c.in, repo, issue, c.repo, c.issue)
		}
	}
}

func TestReadWritebackTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log")
	if got := readWritebackTail(path, 100); got != "" {
		t.Fatalf("缺席文件应空: %q", got)
	}
	if err := os.WriteFile(path, []byte("0123456789\nfilesTouched: a.go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := readWritebackTail(path, 20)
	if !strings.Contains(got, "filesTouched: a.go") || strings.Contains(got, "0123") {
		t.Fatalf("tail 窗口不符: %q", got)
	}
}

// newTouchedRepo 造一个带 agent/issue-42 分支的临时仓（git 兜底面）。
func newTouchedRepo(t *testing.T, root, repo string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git 不可用")
	}
	dir := filepath.Join(root, repo)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run("init", "-q", "-b", "main")
	run("config", "user.email", "t@example.com")
	run("config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(dir, "base.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-q", "-m", "base")
	run("checkout", "-q", "-b", "agent/issue-42")
	if err := os.WriteFile(filepath.Join(dir, "new.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-q", "-m", "fix #42")
	return dir
}

func TestCollectBranchTouchedFiles(t *testing.T) {
	root := t.TempDir()
	newTouchedRepo(t, root, "core_system_workservice")
	files := collectBranchTouchedFiles(root, "core_system_workservice", "42")
	if len(files) != 1 || files[0] != "new.go" {
		t.Fatalf("git 兜底改动账不符: %+v", files)
	}
	// 分支缺席/仓缺席=空（诚实缺席）
	if got := collectBranchTouchedFiles(root, "core_system_workservice", "99"); len(got) != 0 {
		t.Fatalf("缺席分支应空: %+v", got)
	}
	if got := collectBranchTouchedFiles(root, "no_such_repo", "42"); len(got) != 0 {
		t.Fatalf("缺席仓应空: %+v", got)
	}
}

// TestEnrichSessionWriteback 端到端：宿主只回 level（无三词）→ 会话日志/git 补齐。
func TestEnrichSessionWriteback(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CORE_SYSTEM_DEV_ROOT", root)
	newTouchedRepo(t, root, "core_system_workservice")
	logPath := filepath.Join(root, "session.log")
	if err := os.WriteFile(logPath, []byte(strings.Join([]string{
		"filesTouched: cmd/cored/agentctx.go, internal/repository/session_config.go",
		"verdict: done",
		"lessons: build 前先 go mod tidy；worktree 先 go vet",
	}, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &serviceSpawnBridge{logf: func(string, ...any) {}}
	rec := b.enrichSessionWriteback(workflow.TriggerRecord{
		Involved: "Repository/global/core_system_workservice#217",
	}, workflow.ServiceSpawnRecord{LogPath: logPath}, workflow.SpawnCompleted)
	if len(rec.FilesTouched) != 2 || rec.FilesTouched[0] != "cmd/cored/agentctx.go" {
		t.Fatalf("日志 files 未补齐: %+v", rec.FilesTouched)
	}
	if rec.Verdict != "done" || len(rec.Lessons) != 2 {
		t.Fatalf("verdict/lessons 未补齐: %q %+v", rec.Verdict, rec.Lessons)
	}
	// 日志缺席=git 分支 diff 兜底；失败状态=blocked
	rec2 := b.enrichSessionWriteback(workflow.TriggerRecord{
		Involved: "Repository/global/core_system_workservice#42",
	}, workflow.ServiceSpawnRecord{LogPath: filepath.Join(root, "absent.log")}, workflow.SpawnFailed)
	if len(rec2.FilesTouched) != 1 || rec2.FilesTouched[0] != "new.go" {
		t.Fatalf("git 兜底未生效: %+v", rec2.FilesTouched)
	}
	if rec2.Verdict != "blocked" {
		t.Fatalf("失败状态应 blocked: %q", rec2.Verdict)
	}
	// 回执已带三词=零翻转（不覆盖宿主显式值）
	rec3 := b.enrichSessionWriteback(workflow.TriggerRecord{
		Involved:     "Repository/global/core_system_workservice#217",
		FilesTouched: []string{"x.go"}, Verdict: "done", Lessons: []string{"l"},
	}, workflow.ServiceSpawnRecord{LogPath: logPath}, workflow.SpawnCompleted)
	if len(rec3.FilesTouched) != 1 || rec3.FilesTouched[0] != "x.go" || len(rec3.Lessons) != 1 || rec3.Lessons[0] != "l" {
		t.Fatalf("已带词应零翻转: %+v", rec3)
	}
}
