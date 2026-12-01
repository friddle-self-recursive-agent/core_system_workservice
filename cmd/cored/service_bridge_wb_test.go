package main

import (
	"context"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// #217 结构化改动账：service 桥在完成信号到达时把会话回执三词（filesTouched/verdict/lessons）
// 落 session_writeback（repo 键=Repository/<repo>[#n] 词形解析）；零词/无 store=零翻转不落空行。
type wbSpyStore struct {
	appended []repository.SessionWriteback
}

func (s *wbSpyStore) GetSessionConfig(ctx context.Context) (repository.SessionConfig, error) {
	return repository.DefaultSessionConfig(), nil
}
func (s *wbSpyStore) SetSessionConfig(ctx context.Context, c repository.SessionConfig) (repository.SessionConfig, error) {
	return c, nil
}
func (s *wbSpyStore) AppendSessionWriteback(ctx context.Context, wb repository.SessionWriteback) error {
	s.appended = append(s.appended, wb)
	return nil
}
func (s *wbSpyStore) LastSessionWritebacks(ctx context.Context, n int) ([]repository.SessionWriteback, error) {
	return s.appended, nil
}

func TestWbRecordSessionWritebackLedger(t *testing.T) {
	spy := &wbSpyStore{}
	b := newServiceSpawnBridge(workflow.NewServiceSpawnLog(nil), "127.0.0.1:1", nil, nil, nil, func(string, ...any) {})
	b.SetWritebackStore(spy)

	// 带 repo 锚词形：repo 键解析 + verdict 缺省 done + 空项剔除
	b.wbRecordSessionWriteback(workflow.TriggerRecord{
		Type: workflow.SignalServiceDone, Involved: "Repository/global/core_system_workservice#217",
		FilesTouched: []string{"internal/repository/session_config.go", "  ", "cmd/cored/agentctx.go"},
		Lessons:      []string{"build 前先 go mod tidy", ""},
	}, 911, "sess-217")
	if len(spy.appended) != 1 {
		t.Fatalf("应落一账行: n=%d", len(spy.appended))
	}
	wb := spy.appended[0]
	if wb.Resource != "core_system_workservice" {
		t.Fatalf("repo 键=%q（期望 core_system_workservice）", wb.Resource)
	}
	if wb.Verdict != "done" {
		t.Fatalf("verdict 缺省 done: %+v", wb)
	}
	if len(wb.FilesTouched) != 2 || len(wb.Lessons) != 1 {
		t.Fatalf("空项未剔除: files=%v lessons=%v", wb.FilesTouched, wb.Lessons)
	}
	if wb.SessionID != "sess-217" || wb.Subject != "service-session" {
		t.Fatalf("会话锚/主体不符: %+v", wb)
	}

	// 显式 blocked 透传（阻塞语义诚实入账）
	spy.appended = nil
	b.wbRecordSessionWriteback(workflow.TriggerRecord{
		Involved: "Repository/global/core_design", Verdict: "blocked",
		FilesTouched: []string{"a.go"},
	}, 912, "sess-912")
	if spy.appended[0].Verdict != "blocked" || spy.appended[0].Resource != "core_design" {
		t.Fatalf("blocked/resource 不符: %+v", spy.appended[0])
	}

	// 零词=不落空行（不冒充账目）
	spy.appended = nil
	b.wbRecordSessionWriteback(workflow.TriggerRecord{Involved: "Repository/global/x"}, 913, "")
	if len(spy.appended) != 0 {
		t.Fatalf("零词应零翻转: %+v", spy.appended)
	}

	// 非 Repository 词形=repo 键空不编造（仍落账——verdict/lessons 真词在册）
	spy.appended = nil
	b.wbRecordSessionWriteback(workflow.TriggerRecord{Involved: "Workflow/global/wf", Verdict: "done",
		Lessons: []string{"l1"}}, 914, "s")
	if len(spy.appended) != 1 || spy.appended[0].Resource != "" {
		t.Fatalf("非 Repository 词形应诚实空 repo 键: %+v", spy.appended[0])
	}
}

// store 缺席=零翻转（git 后端降级口径——不 panic 不落账）。
func TestWbRecordNilStoreNoop(t *testing.T) {
	b := newServiceSpawnBridge(workflow.NewServiceSpawnLog(nil), "127.0.0.1:1", nil, nil, nil, func(string, ...any) {})
	b.wbRecordSessionWriteback(workflow.TriggerRecord{Involved: "Repository/global/x",
		FilesTouched: []string{"a.go"}}, 1, "s") // 不 panic 即零翻转在位
}

// repoNameOfRef 词形表：#n 后缀剥离/非 Repository 词=空。
func TestRepoNameOfRef(t *testing.T) {
	for tc, want := range map[string]string{
		"Repository/global/core_system_workservice#217": "core_system_workservice",
		"Repository/global/core_system_workservice":     "core_system_workservice",
		"Repository/builtin/deploy-system":              "deploy-system",
		"Workflow/global/wf":                            "",
		"":                                              "",
	} {
		if got := repoNameOfRef(tc); got != want {
			t.Fatalf("repoNameOfRef(%q)=%q 期望 %q", tc, got, want)
		}
	}
}
