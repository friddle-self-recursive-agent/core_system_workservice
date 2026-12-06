package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/klauspost/compress/zstd"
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

/* ---------- #312 pid 锚会话 transcript 落稿锚测 ---------- */

// makeSidecar 把 dsh 会话导出 jsonl 压成 zstd 侧车（宿主 service-session.mjs 同产物词形）。
func makeSidecar(t *testing.T, path string, jsonl string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	zw, err := zstd.NewWriter(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write([]byte(jsonl)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func dshSessionJsonlForTest() string {
	return strings.Join([]string{
		`{"type":"session","id":"s-abc","cwd":"/home/x/repo"}`,
		`{"type":"user/message","data":{"content":[{"type":"text","text":"请修复 #312 的落稿缺口"}]}}`,
		`{"type":"assistant/message","data":{"message":{"content":[{"type":"reasoning","text":"先看落稿面"},{"type":"tool-call","name":"bash","arguments":"{\"command\":\"go test ./...\"}"},{"type":"text","text":"已补 transcript 捕获并全绿"}]}}}`,
		`{"type":"usage","data":{"tokens":1}}`,
		"",
	}, "\n")
}

func TestExtractDshSessionTranscriptPidPairs(t *testing.T) {
	tr := extractDshSessionTranscript([]byte(dshSessionJsonlForTest()))
	for _, want := range []string{
		"<!-- dsh session id=s-abc",
		"【user】\n请修复 #312 的落稿缺口",
		"【assistant】",
		"（思考）先看落稿面",
		"⚙ bash {\"command\":\"go test ./...\"}",
		"已补 transcript 捕获并全绿",
	} {
		if !strings.Contains(tr, want) {
			t.Fatalf("transcript 缺词形 %q:\n%s", want, tr)
		}
	}
	// 无关事件（usage）不入 transcript
	if strings.Contains(tr, "tokens") {
		t.Fatalf("非对话事件混入 transcript:\n%s", tr)
	}
	// 空/坏输入=空串（调用方落显式未捕获词形）
	if extractDshSessionTranscript([]byte("not-json\n")) != "" {
		t.Fatal("坏 jsonl 应得空 transcript")
	}
}

func TestArchiveServiceSessionRawPidAnchorTranscriptCaptured(t *testing.T) {
	sch := loadDefaultSchemeForTest(t)
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	runs := workflow.NewRunLog(nil)
	out := runs.StartRunOutcome(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", Route: "workflows/builtin-devops-core", Involved: "Repository/global/core_system_workservice#312",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/builtin-devops-core"})
	if !out.Accepted {
		t.Fatalf("StartRunOutcome 失败: %+v", out)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	spawnRec := workflow.ServiceSpawnRecord{Run: 1, Workflow: "builtin-devops-core", Node: "developer-system", Phase: "Executing"}
	tag := serviceSessionTag(spawnRec)
	// ① dsh 会话侧车（pid 锚 transcript 来源）
	makeSidecar(t, filepath.Join(home, "logs", "service-"+tag+".session.jsonl.zstd"), dshSessionJsonlForTest())
	// ② 首轮 prompt 落盘（service-session.mjs 同词形）
	if err := os.MkdirAll(filepath.Join(home, ".dsh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".dsh", "service-session-"+tag+".md"), []byte("首轮 prompt 原文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := &serviceSpawnBridge{repo: repo, runs: runs, logf: func(string, ...any) {}}
	runRec := runs.State().Runs[0]
	b.archiveServiceSessionRaw(runRec, spawnRec, "pid:134822")

	obj, err := repo.Get(context.Background(), "SessionLog", "global", sessionRawDocName(1, "developer-system"))
	if err != nil || obj == nil {
		t.Fatalf("pid 锚 SessionLog 未落库: err=%v", err)
	}
	var parsed struct {
		Spec struct {
			SessionID      string `yaml:"sessionId"`
			Format         string `yaml:"format"`
			Prompt         string `yaml:"prompt"`
			Transcript     string `yaml:"transcript"`
			TranscriptPath string `yaml:"transcriptPath"`
			TranscriptNote string `yaml:"transcriptNote"`
			Raw            string `yaml:"raw"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(obj.Content, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Spec.Format != "raw" {
		t.Fatalf("侧车在场必须 format=raw，得 %q", parsed.Spec.Format)
	}
	if !strings.Contains(parsed.Spec.Transcript, "请修复 #312 的落稿缺口") ||
		!strings.Contains(parsed.Spec.Transcript, "已补 transcript 捕获并全绿") {
		t.Fatalf("transcript 缺 prompt/response 对:\n%s", parsed.Spec.Transcript)
	}
	if parsed.Spec.TranscriptPath == "" || parsed.Spec.Prompt != "首轮 prompt 原文" {
		t.Fatalf("prompt/侧车路径元数据缺席: %+v", parsed.Spec)
	}
	if parsed.Spec.TranscriptNote != "" {
		t.Fatalf("已捕获不得带未捕获词形: %q", parsed.Spec.TranscriptNote)
	}
	if got := runs.State().Runs[0].RawSessions[0]; got.Bytes <= 0 || got.SessionID != "pid:134822" {
		t.Fatalf("run.RawSessions 回填不符: %+v", got)
	}
}

func TestArchiveServiceSessionRawPidAnchorUncapturedExplicit(t *testing.T) {
	sch := loadDefaultSchemeForTest(t)
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	runs := workflow.NewRunLog(nil)
	out := runs.StartRunOutcome(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", Route: "workflows/builtin-devops-core", Involved: "Repository/global/core_system_workservice#312",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/builtin-devops-core"})
	if !out.Accepted {
		t.Fatalf("StartRunOutcome 失败: %+v", out)
	}
	home := t.TempDir()
	t.Setenv("HOME", home) // 侧车/日志/prompt 全缺席
	b := &serviceSpawnBridge{repo: repo, runs: runs, logf: func(string, ...any) {}}
	runRec := runs.State().Runs[0]
	spawnRec := workflow.ServiceSpawnRecord{Run: runRec.Run, Workflow: runRec.Workflow, Node: "developer-system", Phase: "Executing"}
	b.archiveServiceSessionRaw(runRec, spawnRec, "pid:99")

	// 全源缺席也必须落稿（显式未捕获词形），不再静默缺席。
	obj, err := repo.Get(context.Background(), "SessionLog", "global", sessionRawDocName(runRec.Run, "developer-system"))
	if err != nil || obj == nil {
		t.Fatalf("全源缺席时 SessionLog 也应落稿（显式未捕获词形）: err=%v", err)
	}
	var parsed struct {
		Spec struct {
			Format         string `yaml:"format"`
			Raw            string `yaml:"raw"`
			Transcript     string `yaml:"transcript"`
			TranscriptNote string `yaml:"transcriptNote"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(obj.Content, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Spec.Format == "raw" || strings.TrimSpace(parsed.Spec.Raw) != "" || strings.TrimSpace(parsed.Spec.Transcript) != "" {
		t.Fatalf("无源不得冒充 raw: %+v", parsed.Spec)
	}
	if !strings.HasPrefix(parsed.Spec.TranscriptNote, "transcript 未捕获（原因：") {
		t.Fatalf("缺显式未捕获词形: %q", parsed.Spec.TranscriptNote)
	}
}
