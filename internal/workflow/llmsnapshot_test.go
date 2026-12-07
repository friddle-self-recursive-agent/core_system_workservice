package workflow

import (
	"strings"
	"testing"
)

func TestRedactSecretsMasksCredentials(t *testing.T) {
	in := "call https://api.example.com/v1 with Authorization: Bearer sk-abcdef1234567890abcdef and api_key=ghp_abcdefghijklmnopqrstuv\npassword: \"hunter2secret\" normal text stays"
	out := RedactSecrets(in)
	if strings.Contains(out, "sk-abcdef1234567890") {
		t.Fatalf("bearer token 泄漏：%s", out)
	}
	if strings.Contains(out, "ghp_abcdefghijklmnopqrstuv") {
		t.Fatalf("PAT 泄漏：%s", out)
	}
	if strings.Contains(out, "hunter2secret") {
		t.Fatalf("password 泄漏：%s", out)
	}
	if !strings.Contains(out, "api_key=") || !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("键名应保留值抹除：%s", out)
	}
	if !strings.Contains(out, "normal text stays") {
		t.Fatalf("普通文本被误伤：%s", out)
	}
	if again := RedactSecrets(out); again != out {
		t.Fatalf("脱敏不幂等：%s", again)
	}
	if RedactSecrets("") != "" {
		t.Fatalf("空串应原样")
	}
}

func TestNewLLMSnapshotTruncatesAndHashes(t *testing.T) {
	long := strings.Repeat("x", LLMSnapshotPromptRunes+100)
	s := NewLLMSnapshot("batch-judge", "Analyzing", "judge-issues-batch", "judge", long, "user 段", "m", "prov", nil, []string{" rule/issue-judge ", "", "rule/issue-judge"})
	if !s.PromptTrunc || len([]rune(s.Prompt)) != LLMSnapshotPromptRunes {
		t.Fatalf("截断词形不符 trunc=%v len=%d", s.PromptTrunc, len([]rune(s.Prompt)))
	}
	if len(s.PromptHash) != 64 {
		t.Fatalf("hash 应为 sha256 hex：%s", s.PromptHash)
	}
	if s.UserTrunc {
		t.Fatalf("短 user 不应截断")
	}
	if len(s.Refs) != 1 || s.Refs[0] != "rule/issue-judge" {
		t.Fatalf("refs 去重保序失败：%v", s.Refs)
	}
	if s.Node == "" || s.At == "" {
		t.Fatalf("node/at 必填：%+v", s)
	}
	short := NewLLMSnapshot("n", "", "", "inner", "短", "", "", "", nil, nil)
	if short.Prompt != "短" || short.PromptTrunc {
		t.Fatalf("短 prompt 原样：%+v", short)
	}
}

func TestAttachLLMSnapshotRoundTripAndCap(t *testing.T) {
	r := NewRunLog(nil)
	r.StartRun(TriggerRecord{EventID: "e1", Type: "BugReport", Involved: "X/global/y"}, ExecutorBinding{})
	st := r.State()
	runNo := st.Runs[len(st.Runs)-1].Run
	for i := 0; i < LLMSnapshotCap+5; i++ {
		if !r.AttachLLMSnapshot(runNo, NewLLMSnapshot("batch-judge", "", "", "judge", "p", "u", "m", "prov", nil, nil)) {
			t.Fatalf("第 %d 次落账失败", i)
		}
	}
	rows := r.State().Runs[len(r.State().Runs)-1].LLMSnapshots
	if len(rows) != LLMSnapshotCap {
		t.Fatalf("容量钳制失败：got %d want %d", len(rows), LLMSnapshotCap)
	}
	if rows[len(rows)-1].Node != "batch-judge" {
		t.Fatalf("尾向保留失败：last=%+v", rows[len(rows)-1])
	}
	if r.AttachLLMSnapshot(99999, NewLLMSnapshot("x", "", "", "", "", "", "", "", nil, nil)) {
		t.Fatalf("未命中 run 应返回 false（缺口可见）")
	}
	if r.AttachLLMSnapshot(runNo, LLMSnapshot{}) {
		t.Fatalf("零值快照（无 node）应拒绝")
	}
}

func TestRunRowLLMSnapshotsJSONRoundTrip(t *testing.T) {
	r := NewRunLog(nil)
	r.StartRun(TriggerRecord{EventID: "e2", Type: "BugReport", Involved: "X/global/y"}, ExecutorBinding{})
	runNo := r.State().Runs[0].Run
	snap := NewLLMSnapshot("judge", "Analyzing", "judge-issues-batch", "judge",
		"prompt 带 secret: Bearer sk-abcdef1234567890abcdef", "user", "model-x", "openai-default", nil, []string{"rule/issue-judge"})
	r.AttachLLMSnapshot(runNo, snap)
	row := runToRow(r.State().Runs[0])
	back := runFromRow(row)
	if len(back.LLMSnapshots) != 1 {
		t.Fatalf("恢复丢快照：%+v", back.LLMSnapshots)
	}
	got := back.LLMSnapshots[0]
	if got.Node != "judge" || got.Model != "model-x" || got.Provider != "openai-default" {
		t.Fatalf("恢复字段漂移：%+v", got)
	}
	if len(got.Refs) != 1 || got.Refs[0] != "rule/issue-judge" {
		t.Fatalf("恢复 refs 漂移：%v", got.Refs)
	}
	if strings.Contains(got.Prompt, "sk-abcdef1234567890") {
		t.Fatalf("落盘行含未脱敏 token")
	}
	// 旧代 run（无快照）恢复=空集——读侧显式注记缺席的词形依据。
	old := runFromRow(runToRow(RunRecord{Run: 1, Workflow: "w"}))
	if len(old.LLMSnapshots) != 0 {
		t.Fatalf("旧代 run 不应有快照：%+v", old.LLMSnapshots)
	}
}

func TestLLMSnapshotWithResponseRedactsHashesAndRoundTrips(t *testing.T) {
	r := NewRunLog(nil)
	r.StartRun(TriggerRecord{EventID: "e3", Type: "BugReport", Involved: "X/global/y"}, ExecutorBinding{})
	runNo := r.State().Runs[0].Run
	snap := NewLLMSnapshot("developer-system", "Executing", "develop", "service-session",
		"首轮 prompt", "", "", "", nil, []string{"SessionLog/global/session-raw-run1-developer-system"}).
		WithResponse("assistant: 已修复 #331 token=ghp_abcdefghijklmnopqrstuv")
	if strings.Contains(snap.Response, "ghp_abcdefghijklmnopqrstuv") {
		t.Fatalf("response 未脱敏：%s", snap.Response)
	}
	if len(snap.ResponseHash) != 64 || snap.ResponseTrunc {
		t.Fatalf("response hash/trunc 不符：hash=%q trunc=%v", snap.ResponseHash, snap.ResponseTrunc)
	}
	// 空回复=零翻转
	empty := NewLLMSnapshot("developer-system", "Executing", "develop", "service-session", "p", "", "", "", nil, nil).WithResponse("   ")
	if empty.Response != "" || empty.ResponseHash != "" {
		t.Fatalf("空回复不应填 hash：%+v", empty)
	}
	r.AttachLLMSnapshot(runNo, snap)
	back := runFromRow(runToRow(r.State().Runs[0]))
	if len(back.LLMSnapshots) != 1 || !strings.Contains(back.LLMSnapshots[0].Response, "已修复 #331") {
		t.Fatalf("response 落盘回读失败：%+v", back.LLMSnapshots)
	}
}
