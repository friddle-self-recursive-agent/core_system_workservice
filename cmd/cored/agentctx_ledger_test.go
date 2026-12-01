package main

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// #217 跨任务记忆结构化改动账：fakeRepo 实现 memoryFetcher（session_writeback 读侧），
// 装配器注入段可见「上次本仓改动账」+「仓级 lessons」——下一任务从文件热点入手。
type wbFakeRepo struct {
	repository.Repository
	rows []repository.SessionWriteback
}

func (f *wbFakeRepo) LastSessionWritebacks(ctx context.Context, n int) ([]repository.SessionWriteback, error) {
	return f.rows, nil
}

func mustLedgerScheme(t *testing.T) *scheme.Scheme {
	t.Helper()
	s, err := scheme.Load([]byte("apiVersion: core/v1\nkind: Scheme\nmetadata: {name: t, scope: global}\nspec:\n  version: t\n  kinds:\n    - {kind: Scheme, builtin: true, storage: \"t.yaml\", spec: {version: \"!string\"}}\n"))
	if err != nil {
		t.Fatalf("scheme: %v", err)
	}
	return s
}

func TestAgentCtxLedgerInjection(t *testing.T) {
	fake := &wbFakeRepo{rows: []repository.SessionWriteback{
		{At: "2026-12-01T01:00:00Z", Resource: "core_system_workservice/internal/repository/session_config.go",
			Verdict: "done", FilesTouched: []string{"internal/repository/session_config.go"},
			Lessons: []string{"build 前先 go mod tidy"}},
		{At: "2026-12-01T00:00:00Z", Resource: "core_system_workservice/cmd/cored/agentctx.go",
			Verdict: "done", FilesTouched: []string{"cmd/cored/agentctx.go", "internal/repository/session_config.go"},
			Lessons: []string{"build 前先 go mod tidy", "worktree 先补符号链接"}},
		{At: "2026-11-30T00:00:00Z", Resource: "core_design/other.md", FilesTouched: []string{"core_design/noise.md"}}, // 跨仓噪声
	}}
	a := newAgentCtxAssembler(nil, fake, mustLedgerScheme(t))
	if a == nil || a.mem == nil || a.wbRows == nil {
		t.Fatalf("装配器/记忆读源/改动账读源缺席")
	}
	// ix=nil → Pack nil（降级零翻转）——改动账段拼在 Pack 内，须带真索引才出 prompt。
	// 直接走 Pack 的拼装段不可达时，验 glue 层过滤与聚合词形：
	mems := a.mem("Repository/global/core_system_workservice#217")
	if len(mems) != 2 { // 跨仓噪声被过滤
		t.Fatalf("记忆过滤不符 n=%d: %+v", len(mems), mems)
	}
	if mems[0].Verdict != "done" || len(mems[0].FilesTouched) != 1 || len(mems[0].Lessons) != 1 {
		t.Fatalf("改动账三词未随记忆行: %+v", mems[0])
	}
	lessons := repository.AggregateLessonsByRepo(a.wbRows(""))["core_system_workservice"]
	if len(lessons) != 2 || lessons[0] != "build 前先 go mod tidy" {
		t.Fatalf("仓级 lessons 聚合不符: %v", lessons)
	}
}

// #217 注入段端到端：真索引+真改动账 → Pack prompt 含「上次本仓改动账」「仓级 lessons」段。
func TestAgentCtxLedgerPromptSection(t *testing.T) {
	fake := &wbFakeRepo{rows: []repository.SessionWriteback{
		{At: "2026-12-01T01:00:00Z", Resource: "core_system_workservice/internal/x.go",
			Verdict: "done", FilesTouched: []string{"internal/repository/session_config.go", "cmd/cored/agentctx.go"},
			Lessons: []string{"build 前先 go mod tidy"}},
	}}
	ix := contextidx.New(nil, func() []string { return nil }) // 空索引=Degraded 装配（记忆段仍拼）
	a := newAgentCtxAssembler(ix, fake, nil)
	pack := a.Pack("Repository/global/core_system_workservice#217", "session_writeback 结构化")
	if pack == nil {
		t.Fatal("Pack nil（空索引 Degraded 应出包）")
	}
	prompt, _ := pack["prompt"].(string)
	if !strings.Contains(prompt, "上次本仓改动账") {
		t.Fatalf("注入段缺「上次本仓改动账」: %s", truncPrompt(prompt, 400))
	}
	if !strings.Contains(prompt, "internal/repository/session_config.go") || !strings.Contains(prompt, "cmd/cored/agentctx.go") {
		t.Fatalf("注入段缺 filesTouched 热点: %s", truncPrompt(prompt, 400))
	}
	if !strings.Contains(prompt, "仓级 lessons") || !strings.Contains(prompt, "build 前先 go mod tidy") {
		t.Fatalf("注入段缺仓级 lessons: %s", truncPrompt(prompt, 400))
	}
	if strings.Contains(prompt, "noise.md") {
		t.Fatal("跨仓噪声泄漏进改动账")
	}
}

func truncPrompt(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
