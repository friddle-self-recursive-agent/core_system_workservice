package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"gopkg.in/yaml.v3"
)

func loadDefaultSchemeForTest(t *testing.T) *scheme.Scheme {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "setup", "default_scheme.yaml"))
	if err != nil {
		t.Fatalf("读取 default_scheme.yaml: %v", err)
	}
	sch, err := scheme.Load(raw)
	if err != nil {
		t.Fatalf("载入 default_scheme.yaml: %v", err)
	}
	return sch
}

func TestArchiveServiceSessionRawPreservesVerbatimTranscript(t *testing.T) {
	sch := loadDefaultSchemeForTest(t)
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	runs := workflow.NewRunLog(nil)
	out := runs.StartRunOutcome(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", Route: "workflows/builtin-devops-core", Involved: "Repository/global/core_system_workservice#276",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/builtin-devops-core"})
	if !out.Accepted {
		t.Fatalf("StartRunOutcome 失败: %+v", out)
	}

	rawTranscript := "=== RAW AGENT CONVERSATION ===\nuser: 请修复 #276\nassistant: 已编辑 trace276.go\ntool: go test ./...\nresult: PASS\n[decision:done]\n"
	logFile := filepath.Join(t.TempDir(), "service-builtin-devops-core_1_developer-system.log")
	if err := os.WriteFile(logFile, []byte(rawTranscript), 0o600); err != nil {
		t.Fatal(err)
	}

	b := &serviceSpawnBridge{repo: repo, runs: runs, logf: func(string, ...any) {}}
	runRec := runs.State().Runs[0]
	spawnRec := workflow.ServiceSpawnRecord{
		Run: runRec.Run, Workflow: runRec.Workflow, Node: "developer-system",
		Phase: "Executing", LogPath: logFile,
	}
	b.archiveServiceSessionRaw(runRec, spawnRec, "session-raw-test-1")

	docName := sessionRawDocName(runRec.Run, "developer-system")
	obj, err := repo.Get(context.Background(), "SessionLog", "global", docName)
	if err != nil || obj == nil {
		t.Fatalf("raw SessionLog 未落库: err=%v", err)
	}
	var parsed struct {
		Kind string `yaml:"kind"`
		Spec struct {
			Run       int64  `yaml:"run"`
			Node      string `yaml:"node"`
			SessionID string `yaml:"sessionId"`
			Format    string `yaml:"format"`
			Raw       string `yaml:"raw"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(obj.Content, &parsed); err != nil {
		t.Fatalf("解析 SessionLog YAML 失败: %v", err)
	}
	if parsed.Kind != "SessionLog" || parsed.Spec.Format != "raw" || parsed.Spec.SessionID != "session-raw-test-1" {
		t.Fatalf("SessionLog 元数据不符: %+v", parsed)
	}
	if parsed.Spec.Raw != rawTranscript {
		t.Fatalf("raw 正文被修改/摘要:\ngot:  %q\nwant: %q", parsed.Spec.Raw, rawTranscript)
	}
	gotRun := runs.State().Runs[0]
	if len(gotRun.RawSessions) != 1 || gotRun.RawSessions[0].DocName != docName {
		t.Fatalf("run.RawSessions 未回填: %+v", gotRun.RawSessions)
	}
	if len(gotRun.NodeArtifacts) != 1 || gotRun.NodeArtifacts[0].Kind != "SessionLog" {
		t.Fatalf("run.NodeArtifacts 未同步挂入 SessionLog: %+v", gotRun.NodeArtifacts)
	}
}

func TestStartDocCleanupDefaultOffByScheme(t *testing.T) {
	sch := loadDefaultSchemeForTest(t)
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	state := startDocCleanup(repo, sch)
	if !strings.HasPrefix(state, "off(") {
		t.Fatalf("default_scheme.yaml 默认关闭清理，startDocCleanup 应返回 off(...)，得 %q", state)
	}
}
