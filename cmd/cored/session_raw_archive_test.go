package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/klauspost/compress/zstd"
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

/* ---------- #331 真实 session-* 锚 service 会话 transcript 落稿锚测 ---------- */

// TestArchiveServiceSessionRawRealSessionAnchorTranscriptCaptured #331 核心回归：
// 宿主 service-session.mjs 对所有 service 会话锚都落侧车，旧口径只认 pid 锚读侧车导致真实
// session-* 锚 transcript 恒不落稿（run 详情只读会话恒空）。真实锚必须同样从侧车捕获正文。
func TestArchiveServiceSessionRawRealSessionAnchorTranscriptCaptured(t *testing.T) {
	sch := loadDefaultSchemeForTest(t)
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	runs := workflow.NewRunLog(nil)
	out := runs.StartRunOutcome(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", Route: "workflows/builtin-devops-core", Involved: "Repository/global/core_system_workservice#331",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/builtin-devops-core"})
	if !out.Accepted {
		t.Fatalf("StartRunOutcome 失败: %+v", out)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	spawnRec := workflow.ServiceSpawnRecord{Run: 1, Workflow: "builtin-devops-core", Node: "developer-system", Phase: "Executing"}
	tag := serviceSessionTag(spawnRec)
	// 宿主侧车（真实 session-* 锚也必须读——#331 修复点）
	makeSidecar(t, filepath.Join(home, "logs", "service-"+tag+".session.jsonl.zstd"), dshSessionJsonlForTest())
	b := &serviceSpawnBridge{repo: repo, runs: runs, logf: func(string, ...any) {}}
	runRec := runs.State().Runs[0]
	b.archiveServiceSessionRaw(runRec, spawnRec, "session-aa6d2b92-4a0c-40eb-b713-473ae7b9f8a6")

	obj, err := repo.Get(context.Background(), "SessionLog", "global", sessionRawDocName(1, "developer-system"))
	if err != nil || obj == nil {
		t.Fatalf("真实 session-* 锚 SessionLog 未落库: err=%v", err)
	}
	var parsed struct {
		Spec struct {
			SessionID      string `yaml:"sessionId"`
			Format         string `yaml:"format"`
			Transcript     string `yaml:"transcript"`
			TranscriptPath string `yaml:"transcriptPath"`
			TranscriptNote string `yaml:"transcriptNote"`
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
		t.Fatalf("真实 session-* 锚 transcript 缺 prompt/response 对:\n%s", parsed.Spec.Transcript)
	}
	if parsed.Spec.TranscriptPath == "" {
		t.Fatalf("真实 session-* 锚 transcriptPath 缺席（侧车来源未记）: %+v", parsed.Spec)
	}
	if parsed.Spec.TranscriptNote != "" {
		t.Fatalf("已捕获不得带未捕获词形: %q", parsed.Spec.TranscriptNote)
	}
	if got := runs.State().Runs[0].RawSessions[0]; got.SessionID != "session-aa6d2b92-4a0c-40eb-b713-473ae7b9f8a6" {
		t.Fatalf("run.RawSessions 回填 sessionId 不符: %+v", got)
	}
}

// TestArchiveServiceSessionRawRealSessionAnchorDshStoreFallback #331 兜底：
// 宿主侧车缺席但 dsh 会话存储里有真实 sid 的 session.v4.jsonl.zstd——直读兜底也须落正文。
func TestArchiveServiceSessionRawRealSessionAnchorDshStoreFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sid := "session-fallback-test-id"
	// 无宿主侧车（logs/ 缺席），只在 dsh 会话存储放一份。
	makeSidecar(t, filepath.Join(home, ".dsh", "sessions", "slug-from-cwd", sid, "session.v4.jsonl.zstd"), dshSessionJsonlForTest())
	spawnRec := workflow.ServiceSpawnRecord{Run: 33, Workflow: "wf", Node: "developer-system", Phase: "Executing"}
	p, tr, note := findSessionTranscript(spawnRec, sid)
	if strings.TrimSpace(tr) == "" {
		t.Fatalf("dsh 会话存储兜底未捕获 transcript: path=%q note=%q", p, note)
	}
	if !strings.Contains(tr, "已补 transcript 捕获并全绿") || note != "" {
		t.Fatalf("兜底 transcript 内容/词形不符: tr=%q note=%q", tr, note)
	}
	if !strings.Contains(p, sid) {
		t.Fatalf("兜底来源路径未记真实 sid: %q", p)
	}
}

// TestSessionDshStoreCandidatesRejectsTraversal #331 安全：会话锚词形非法（含 / 或 .. 穿越）
// 不得进 Glob 候选，杜绝路径注入。
func TestSessionDshStoreCandidatesRejectsTraversal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, bad := range []string{"../../etc/passwd", "session/../x", "", "session with space"} {
		if got := sessionDshStoreCandidates(bad); len(got) != 0 {
			t.Fatalf("非法会话锚 %q 不应产出候选: %v", bad, got)
		}
	}
}

// TestArchiveServiceSessionRawReceiptPathAndLLMSnapshot #331 端到端回归：
// ServiceSessionCompleted 携带 sessionId + transcriptPath（或内联 transcript）→ 落 SessionLog、
// 填 run.rawSessions，且同步把 prompt + 回复/transcript 快照落入 run.llmSnapshots（透明面板可见）。
func TestArchiveServiceSessionRawReceiptPathAndLLMSnapshot(t *testing.T) {
	sch := loadDefaultSchemeForTest(t)
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	runs := workflow.NewRunLog(nil)
	out := runs.StartRunOutcome(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", Route: "workflows/builtin-devops-core", Involved: "Repository/global/core_system_workservice#331",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/builtin-devops-core"})
	if !out.Accepted {
		t.Fatalf("StartRunOutcome 失败: %+v", out)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	spawnRec := workflow.ServiceSpawnRecord{Run: 1, Workflow: "builtin-devops-core", Node: "developer-system", Phase: "Executing", Op: "develop"}
	tag := serviceSessionTag(spawnRec)
	// 首轮 prompt 落盘
	if err := os.MkdirAll(filepath.Join(home, ".dsh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".dsh", "service-session-"+tag+".md"), []byte("开发作业首轮 prompt #331\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 非默认路径的回执 transcriptPath（验证 ServiceSessionCompleted 显式路径优先于默认侧车）
	receiptSidecar := filepath.Join(t.TempDir(), "explicit-receipt.session.jsonl.zstd")
	makeSidecar(t, receiptSidecar, dshSessionJsonlForTest())

	b := &serviceSpawnBridge{repo: repo, runs: runs, logf: func(string, ...any) {}}
	runRec := runs.State().Runs[0]
	rec := workflow.TriggerRecord{
		Type:           "ServiceSessionCompleted",
		SessionID:      "session-receipt-331",
		TranscriptPath: receiptSidecar,
	}
	b.archiveServiceSessionRawWithReceipt(runRec, spawnRec, rec.SessionID, rec)

	// ① SessionLog 落稿验证
	docName := sessionRawDocName(1, "developer-system")
	obj, err := repo.Get(context.Background(), "SessionLog", "global", docName)
	if err != nil || obj == nil {
		t.Fatalf("SessionLog 未落库: err=%v", err)
	}
	var parsed struct {
		Spec struct {
			SessionID      string `yaml:"sessionId"`
			Format         string `yaml:"format"`
			Prompt         string `yaml:"prompt"`
			Transcript     string `yaml:"transcript"`
			TranscriptPath string `yaml:"transcriptPath"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(obj.Content, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Spec.Format != "raw" || parsed.Spec.TranscriptPath != receiptSidecar {
		t.Fatalf("回执 transcriptPath 未优先落稿: %+v", parsed.Spec)
	}
	if !strings.Contains(parsed.Spec.Transcript, "已补 transcript 捕获并全绿") {
		t.Fatalf("transcript 正文缺席: %q", parsed.Spec.Transcript)
	}
	// ② LLM 透明面板快照落账验证（service-session 含 prompt + response + SessionLog ref）
	snaps := runs.State().Runs[0].LLMSnapshots
	if len(snaps) != 1 {
		t.Fatalf("期望 1 条 service-session LLM 快照，得 %d", len(snaps))
	}
	if snaps[0].Kind != "service-session" || snaps[0].Node != "developer-system" {
		t.Fatalf("LLM 快照元数据不符: %+v", snaps[0])
	}
	if !strings.Contains(snaps[0].Prompt, "开发作业首轮 prompt #331") {
		t.Fatalf("LLM 快照缺首轮 prompt: %q", snaps[0].Prompt)
	}
	if !strings.Contains(snaps[0].Response, "已补 transcript 捕获并全绿") {
		t.Fatalf("LLM 快照缺回复/transcript: %q", snaps[0].Response)
	}
	wantRef := "SessionLog/global/" + docName
	hasRef := false
	for _, r := range snaps[0].Refs {
		if r == wantRef {
			hasRef = true
		}
	}
	if !hasRef {
		t.Fatalf("LLM 快照 refs 缺 SessionLog 锚 %q: %v", wantRef, snaps[0].Refs)
	}

	// ③ 内联 transcript 回执（无文件侧车，直接随 ServiceSessionCompleted 带正文）
	p2, tr2, note2 := findSessionTranscriptWithReceipt(spawnRec, "pid:1", workflow.TriggerRecord{
		Transcript: "【user】inline\n【assistant】done #331",
	})
	if tr2 != "【user】inline\n【assistant】done #331" || note2 != "" || p2 != "" {
		t.Fatalf("内联 transcript 未直接采纳: path=%q tr=%q note=%q", p2, tr2, note2)
	}
}

// TestArchiveServiceSessionRawUncapturedStillLandsLLMSnapshot #331：无正文时显式未捕获词形
// 同样落 LLM 快照（透明面板见显式词形而非「旧代 run 未留快照」）。
func TestArchiveServiceSessionRawUncapturedStillLandsLLMSnapshot(t *testing.T) {
	sch := loadDefaultSchemeForTest(t)
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	runs := workflow.NewRunLog(nil)
	out := runs.StartRunOutcome(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", Route: "workflows/builtin-devops-core", Involved: "Repository/global/core_system_workservice#331",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/builtin-devops-core"})
	if !out.Accepted {
		t.Fatalf("StartRunOutcome 失败: %+v", out)
	}
	t.Setenv("HOME", t.TempDir())
	b := &serviceSpawnBridge{repo: repo, runs: runs, logf: func(string, ...any) {}}
	runRec := runs.State().Runs[0]
	spawnRec := workflow.ServiceSpawnRecord{Run: runRec.Run, Workflow: runRec.Workflow, Node: "developer-system", Phase: "Executing", Op: "develop"}
	b.archiveServiceSessionRawWithReceipt(runRec, spawnRec, "pid:404", workflow.TriggerRecord{})

	snaps := runs.State().Runs[0].LLMSnapshots
	if len(snaps) != 1 {
		t.Fatalf("全源缺席也应落显式未捕获 LLM 快照，得 %d", len(snaps))
	}
	if !strings.HasPrefix(snaps[0].Response, sessionTranscriptUncapturedPrefix) {
		t.Fatalf("无正文时 LLM 快照 response 应为显式未捕获词形，得 %q", snaps[0].Response)
	}
}

// TestServiceSignalEndToEndTranscriptAndSnapshot331 #331 全链路回归：
// eventpub.PublishAs(ServiceSessionCompleted{sessionId, transcriptPath}) → eventbus → TriggerHub →
// serviceSpawnBridge.ServiceSignal → 升级 pid 锚为真实 session-* → 落 SessionLog + run.RawSessions
// + run.LLMSnapshots（prompt+回复）+ run 续行带真实 session 锚。
func TestServiceSignalEndToEndTranscriptAndSnapshot331(t *testing.T) {
	sch := loadDefaultSchemeForTest(t)
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CORE_SYSTEM_DEV_ROOT", t.TempDir())

	runs := seedSuspendedDevRun330(t, 331)
	// 挂 1 条 commit 证据使 #330 闸放行，验证全链路续行带真实 sessionId。
	runs.RecordCommits(331, []workflow.RunCommitRef{{SHA: "abcdef1234567", Short: "abcdef1", Message: "fix: #331"}})
	spawns := workflow.NewServiceSpawnLog(nil)
	rec := spawns.Dispatch(workflow.ServiceSpawnRecord{
		Run: 331, Workflow: "builtin-devops-core", Node: "developer-system",
		Phase: "Executing", Service: "developer-system", Op: "develop", Status: workflow.SpawnSpawned,
	})
	spawns.AttachSessionMeta(rec.Seq, "pid:777", "")
	// 落首轮 prompt + 回执侧车
	tag := serviceSessionTag(rec)
	if err := os.MkdirAll(filepath.Join(home, ".dsh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".dsh", "service-session-"+tag+".md"), []byte("E2E prompt #331\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sidecar := filepath.Join(t.TempDir(), "e2e-331.session.jsonl.zstd")
	makeSidecar(t, sidecar, dshSessionJsonlForTest())

	b := &serviceSpawnBridge{spawns: spawns, runs: runs, repo: repo, logf: func(string, ...any) {}}
	bus := eventbus.NewBus(nil)
	hub := workflow.NewTriggerHub(nil)
	hub.BindServiceSignals(b)
	detach := hub.Attach(bus, workflow.SignalServiceDone)
	defer detach()

	pub := &eventpub.Publisher{Sch: sch, Bus: bus}
	if _, err := pub.PublishAs(eventpub.Request{
		Type:           workflow.SignalServiceDone,
		Involved:       "Workflow/global/builtin-devops-core",
		Run:            331,
		Level:          "info",
		DedupKey:       "service-session:e2e:331",
		SessionID:      "session-e2e-331",
		TranscriptPath: sidecar,
	}, eventpub.SourceAgent); err != nil {
		t.Fatalf("发布 ServiceSessionCompleted 失败: %v", err)
	}
	// 异步 bus 派发，短轮询等完成落账
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r := runs.State().Runs[0]
		if len(r.RawSessions) > 0 && len(r.LLMSnapshots) > 0 && r.Status != workflow.RunSuspended {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	r := runs.State().Runs[0]
	if len(r.RawSessions) == 0 || r.RawSessions[0].SessionID != "session-e2e-331" {
		t.Fatalf("run.RawSessions 未落账或未升级真实 sessionId: %+v", r.RawSessions)
	}
	if len(r.LLMSnapshots) == 0 || !strings.Contains(r.LLMSnapshots[0].Response, "已补 transcript 捕获并全绿") || !strings.Contains(r.LLMSnapshots[0].Prompt, "E2E prompt #331") {
		t.Fatalf("run.LLMSnapshots 未落 prompt+回复: %+v", r.LLMSnapshots)
	}
	if r.Status == workflow.RunSuspended {
		t.Fatalf("run 应已续行，仍挂起: %+v", r)
	}
	obj, err := repo.Get(context.Background(), "SessionLog", "global", sessionRawDocName(331, "developer-system"))
	if err != nil || obj == nil || !strings.Contains(string(obj.Content), "已补 transcript 捕获并全绿") {
		t.Fatalf("SessionLog 正文未落库: err=%v", err)
	}
}

func TestArchiveServiceSessionRawWritesStructuredRefs333(t *testing.T) {
	sch := loadDefaultSchemeForTest(t)
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	runs := workflow.NewRunLog(nil)
	out := runs.StartRunOutcome(workflow.TriggerRecord{
		Seq:      1,
		Type:     "GhIssueEvent",
		Route:    "workflows/builtin-devops-core",
		Involved: "Repository/global/core_system_workservice#333",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/builtin-devops-core"})
	if !out.Accepted {
		t.Fatalf("StartRunOutcome 失败: %+v", out)
	}
	runID := runs.State().Runs[0].Run
	runs.RecordCommits(runID, []workflow.RunCommitRef{{
		SHA:     "abcdef1234567890",
		Short:   "abcdef1",
		Repo:    "core_system_workservice",
		Branch:  "agent/issue-333",
		Message: "fix: SessionLog raw 会话页重构 #333",
		URL:     "https://github.com/friddle-self-recursive-agent/core_system_workservice/commit/abcdef1234567890",
		Files:   []string{"cmd/cored/session_raw_archive.go", "web/src/screens/session-log-view.js"},
	}})
	runs.RecordArtifact(runID, workflow.NodeArtifact{
		Node: "batch-judge", Phase: "Planning", Kind: "WorkflowPlan", Scope: "global", Name: "plan-run1", Role: "plan",
	})

	logFile := filepath.Join(t.TempDir(), "service.log")
	if err := os.WriteFile(logFile, []byte("【user】\n实现 #333\n\n【assistant】\n已完成\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	b := &serviceSpawnBridge{repo: repo, runs: runs, logf: func(string, ...any) {}}
	runRec := runs.State().Runs[0]
	spawnRec := workflow.ServiceSpawnRecord{
		Run:      runRec.Run,
		Workflow: runRec.Workflow,
		Node:     "developer-system",
		Phase:    "Executing",
		Status:   workflow.SpawnCompleted,
		LogPath:  logFile,
	}
	b.archiveServiceSessionRaw(runRec, spawnRec, "session-raw-333")

	docName := sessionRawDocName(runRec.Run, "developer-system")
	obj, err := repo.Get(context.Background(), "SessionLog", "global", docName)
	if err != nil || obj == nil {
		t.Fatalf("SessionLog 未落库: err=%v", err)
	}
	// scheme 校验必须放行新 spec.refs 与 spec.status 字段。
	k, err := sch.Lookup("SessionLog")
	if err != nil {
		t.Fatalf("scheme 应注册 SessionLog: %v", err)
	}
	if err := scheme.ValidateDoc(k, obj.Content); err != nil {
		t.Fatalf("带 spec.refs 的 SessionLog 必须通过 scheme.ValidateDoc: %v\n%s", err, string(obj.Content))
	}

	var parsed struct {
		Spec struct {
			Status string         `yaml:"status"`
			Refs   sessionLogRefs `yaml:"refs"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(obj.Content, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Spec.Status != "completed" {
		t.Fatalf("SpawnCompleted 应落 spec.status=completed，得 %q", parsed.Spec.Status)
	}
	r := parsed.Spec.Refs
	if r.Run != runID || r.Workflow != "builtin-devops-core" || r.Node != "developer-system" || r.Phase != "Executing" {
		t.Fatalf("refs 基础锚不符: %+v", r)
	}
	if r.Involved != "Repository/global/core_system_workservice#333" {
		t.Fatalf("refs.involved 不符: %q", r.Involved)
	}
	if r.Issue == nil || r.Issue.Repo != "core_system_workservice" || r.Issue.Number != 333 || r.Issue.Key != "333" {
		t.Fatalf("refs.issue 推导不符: %+v", r.Issue)
	}
	if len(r.Commits) != 1 || r.Commits[0].Short != "abcdef1" || r.Commits[0].Branch != "agent/issue-333" {
		t.Fatalf("refs.commits 不符: %+v", r.Commits)
	}
	if len(r.Docs) != 1 || r.Docs[0].Kind != "WorkflowPlan" || r.Docs[0].Name != "plan-run1" {
		t.Fatalf("refs.docs 不符（应含关联文档且排除自身）: %+v", r.Docs)
	}
}

/* ---------- #359 run 任务名随落稿入档锚测 ---------- */

// TestArchiveSessionLogRefsCarriesRunTitle #359 ③：落稿 refs.title=run 任务名（#339 人读名）
// ——会话页标题带任务名不再只读「节点 · run #N」；缺席=词形不出（omitempty，不冒充）。
func TestArchiveSessionLogRefsCarriesRunTitle(t *testing.T) {
	sch := loadDefaultSchemeForTest(t)
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	runs := workflow.NewRunLog(nil)
	out := runs.StartRunOutcome(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", Route: "workflows/builtin-devops-core",
		Involved: "Repository/global/core_system_workservice#359",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/builtin-devops-core"})
	if !out.Accepted {
		t.Fatalf("StartRunOutcome 失败: %+v", out)
	}
	runRec := runs.State().Runs[0]
	// #339 任务名回填（SetTitle 同词形——自动补名面/人工重命名都会落 ring Title）。
	if !runs.SetTitle(runRec.Run, "#359 SessionLog 页样式四缺陷") {
		t.Fatalf("SetTitle 未命中 run #%d", runRec.Run)
	}
	runRec = runs.State().Runs[0]
	if runRec.Title != "#359 SessionLog 页样式四缺陷" {
		t.Fatalf("ring Title 未落: %q", runRec.Title)
	}

	rawTranscript := "user: 请修复 #359\nassistant: 已完成\n"
	logFile := filepath.Join(t.TempDir(), "service-builtin-devops-core_1_developer-system.log")
	if err := os.WriteFile(logFile, []byte(rawTranscript), 0o600); err != nil {
		t.Fatal(err)
	}

	b := &serviceSpawnBridge{repo: repo, runs: runs, logf: func(string, ...any) {}}
	spawnRec := workflow.ServiceSpawnRecord{
		Run: runRec.Run, Workflow: runRec.Workflow, Node: "developer-system",
		Phase: "Executing", LogPath: logFile,
	}
	b.archiveServiceSessionRaw(runRec, spawnRec, "session-raw-title-1")

	docName := sessionRawDocName(runRec.Run, "developer-system")
	obj, err := repo.Get(context.Background(), "SessionLog", "global", docName)
	if err != nil || obj == nil {
		t.Fatalf("raw SessionLog 未落库: err=%v", err)
	}
	var parsed struct {
		Spec struct {
			Refs struct {
				Title string `yaml:"title"`
				Run   int64  `yaml:"run"`
			} `yaml:"refs"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(obj.Content, &parsed); err != nil {
		t.Fatalf("解析 SessionLog YAML 失败: %v", err)
	}
	if parsed.Spec.Refs.Run != runRec.Run {
		t.Fatalf("refs.run 不符: got=%d want=%d", parsed.Spec.Refs.Run, runRec.Run)
	}
	if parsed.Spec.Refs.Title != "#359 SessionLog 页样式四缺陷" {
		t.Fatalf("refs.title 未随落稿入档: got=%q", parsed.Spec.Refs.Title)
	}
}

// TestBuildSessionLogRefsTitleAbsentOmitsKey #359：run 无任务名（旧投影/未补名）=refs.title
// 键整体缺席（omitempty——YAML 无 title 键，前端走 issue 锚合成兜底，不冒充空标题）。
func TestBuildSessionLogRefsTitleAbsentOmitsKey(t *testing.T) {
	refs := buildSessionLogRefs("session-raw-run1-n", workflow.RunRecord{Run: 1, Workflow: "wf"},
		workflow.ServiceSpawnRecord{Node: "n"}, nil, "")
	out, err := yaml.Marshal(refs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "title:") {
		t.Fatalf("无任务名时不应落 title 键:\n%s", string(out))
	}
}
