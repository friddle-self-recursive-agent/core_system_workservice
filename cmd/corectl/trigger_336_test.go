// trigger_336_test.go —— #336 流程问题 2：CLI 从 git commit / 侧车提取结构化触发元数据并走
// design-apply (/v1/design-docs/apply) 与 apply (/v1/apply) 通路闭环单测。
package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTestGitRepo(t *testing.T, relPath, docContent, commitMsg string) string {
	t.Helper()
	dir := t.TempDir()
	full := filepath.Join(dir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(docContent), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	runGit("add", relPath)
	runGit("commit", "-q", "-m", commitMsg)
	return dir
}

func TestDesignApplyFromGitCommitExtractsTriggerMetadata(t *testing.T) {
	dir := initTestGitRepo(t, "rule/rule_ctx.md",
		"# R-CTX-7\n\n记忆插入纪律正文\n",
		"docs(ctx): 补齐 R-CTX-7\n\ncore/trigger-run: 28886\ncore/trigger-event: evt-336\ncore/trigger-issue: Repository/global/core_system_workservice#336\ncore/trigger-kind: rule-gap\ncore/lesson-repeat: 2\n",
	)
	var gotApply map[string]any
	var gotGetPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/design-docs/") {
			gotGetPath = r.URL.Path
			io.WriteString(w, `{"sha":"deadbeef1234"}`)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1/design-docs/apply" {
			if err := json.NewDecoder(r.Body).Decode(&gotApply); err != nil {
				t.Fatal(err)
			}
			io.WriteString(w, `{"action":"update","commit":"abc123","resource":"DesignDoc/core_design/rule/rule_ctx.md"}`)
			return
		}
		t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
	}))
	defer ts.Close()

	code, _, errOut := runCLI(t, "--server", ts.URL, "design-apply",
		"--repo", "core_design", "--dir", dir, "--path", "rule/rule_ctx.md")
	if code != 0 {
		t.Fatalf("design-apply exit=%d stderr=%s", code, errOut)
	}
	if gotGetPath != "/v1/design-docs/core_design/rule/rule_ctx.md" {
		t.Fatalf("baseSha 回读路径不符: %q", gotGetPath)
	}
	if gotApply["baseSha"] != "deadbeef1234" {
		t.Fatalf("未自动带入 baseSha: %+v", gotApply)
	}
	if gotApply["triggerRun"] != "28886" ||
		gotApply["triggerEvent"] != "evt-336" ||
		gotApply["triggerIssue"] != "Repository/global/core_system_workservice#336" ||
		gotApply["triggerKind"] != "rule-gap" ||
		gotApply["lessonRepeat"] != "2" {
		t.Fatalf("未从 git commit 提取完整结构化触发元数据: %+v", gotApply)
	}
	reasonRef, _ := gotApply["reasonRef"].(string)
	if !strings.Contains(reasonRef, "core/trigger-run=28886") || !strings.Contains(reasonRef, "core/trigger-kind=rule-gap") {
		t.Fatalf("reasonRef 未结构化回链: %q", reasonRef)
	}
}

func TestApplyFromGitAndRejectInvalidTriggerLabel(t *testing.T) {
	dir := initTestGitRepo(t, "agent.yaml",
		"---\nkind: Agent\nscope: global\nname: cli-agent\n---\napiVersion: core/v1\n",
		"feat: cli agent\n\ncore/trigger-run: 28886\ncore/trigger-issue: Repository/global/core_system_workservice#336\n",
	)
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/apply" {
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"resource":"Agent/global/cli-agent","rv":1,"action":"create"}`)
	}))
	defer ts.Close()

	f := filepath.Join(dir, "agent.yaml")
	code, _, errOut := runCLI(t, "--server", ts.URL, "apply", "-f", f, "--from-git", "--design-ack")
	if code != 0 {
		t.Fatalf("apply --from-git exit=%d stderr=%s", code, errOut)
	}
	if got["triggerRun"] != "28886" || got["designAck"] != true {
		t.Fatalf("apply 载荷缺触发元数据或 designAck: %+v", got)
	}
	if reason, _ := got["reasonRef"].(string); !strings.Contains(reason, "core/trigger-run=28886") {
		t.Fatalf("reasonRef 未携带触发元数据: %q", reason)
	}

	// 非法 trigger-run 客户端前置拒
	badCode, _, badErr := runCLI(t, "--server", ts.URL, "apply", "-f", f, "--trigger-run", "not-num")
	if badCode == 0 || !strings.Contains(badErr, "core/trigger-run") {
		t.Fatalf("非法 trigger-run 应前置报错退出，实得 code=%d err=%q", badCode, badErr)
	}
}
