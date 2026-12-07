package main

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lessongap"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type memDocReader335 struct {
	content string
}

func (m *memDocReader335) Read(repo, path string) (*docrepo.Doc, error) {
	return &docrepo.Doc{Repo: repo, Path: path, ContentStr: m.content}, nil
}

type memDesignSource335 struct{ docs *memDocReader335 }

func (s memDesignSource335) List() ([]contextidx.DesignFile, error) {
	return []contextidx.DesignFile{{Repo: "core_design", Path: lessongap.DefaultTargetDoc}}, nil
}

func (s memDesignSource335) Read(repo, path string) ([]byte, error) {
	return []byte(s.docs.content), nil
}

// #335 缺口 1 端到端闭环：
// 1. judge lessons 分类 → rule-gap 产出目标文档补全草稿（带触发 run/event/issue），
//    未合入前保留单前缀在记忆面（不叠双前缀）；task-lesson 进记忆面；
// 2. 合入前 agentCtxAssembler.Pack 照常召回该 rule-gap lesson；
// 3. 补全稿合入目标规则文档后，agentCtxAssembler.Pack 自动降权剔除同 lesson（task-lesson 保留），
//    且再次回写同一 rule-gap 时 DraftProposalSink 返回 applied=true 直接降权不重复产稿。
func TestLessonGapEndToEndProposalAndDownweight335(t *testing.T) {
	docs := &memDocReader335{content: "# R-CTX 装配规则\n"}
	dr := draft.NewStore(nil)
	spy := &wbSpyStore{}
	b := newServiceSpawnBridge(workflow.NewServiceSpawnLog(nil), "127.0.0.1:1", nil, nil, nil, func(string, ...any) {})
	b.SetWritebackStore(spy)
	b.SetLessonGapSink(&lessongap.DraftProposalSink{Repo: "core_design", Docs: docs, Drafts: dr})

	const gapLesson = "rule-gap: 装配注入必须满足锚实体非空"
	const taskLesson = "task-lesson: build 前保持 go.mod 整洁"
	b.wbRecordSessionWriteback(workflow.TriggerRecord{
		Type:     workflow.SignalServiceDone,
		EventID:  "evt-28477",
		Involved: "Repository/global/core_system_workservice#335",
		Verdict:  "blocked",
		Lessons:  []string{gapLesson, taskLesson},
	}, 28477, "sess-28477")

	// 1. 补全稿已落草稿缓存且携带触发源三元组
	d, err := dr.Get(docrepo.DraftKind, "core_design", lessongap.DefaultTargetDoc)
	if err != nil {
		t.Fatalf("rule-gap 草稿未产出: %v", err)
	}
	prov := docrepo.ExtractCommentProvenance(string(d.Content))
	if prov.TriggerRun != "28477" || prov.TriggerEvent != "evt-28477" ||
		prov.TriggerIssue != "Repository/global/core_system_workservice#335" {
		t.Fatalf("草稿未携带完整 provenance: %+v\ncontent=%s", prov, string(d.Content))
	}
	// 未合入前留在记忆面且不出现 rule-gap:rule-gap: 双前缀
	if len(spy.appended) != 1 || len(spy.appended[0].Lessons) != 2 {
		t.Fatalf("writeback lessons 异常: %+v", spy.appended)
	}
	for _, l := range spy.appended[0].Lessons {
		if strings.Contains(l, "rule-gap:rule-gap:") {
			t.Fatalf("出现双前缀污染: %q", l)
		}
	}

	// 2. 合入前 Pack 记忆段仍包含未合入的 rule-gap 与 task-lesson
	fakeRepo := &wbFakeRepo{rows: spy.appended}
	ix := contextidx.New(nil, func() []string { return nil })
	asm := newAgentCtxAssembler(ix, fakeRepo, nil)
	asm.SetLessonDocReader("core_design", docs)
	packBefore := asm.Pack("Repository/global/core_system_workservice#335", "装配规则")
	promptBefore, _ := packBefore["prompt"].(string)
	if !strings.Contains(promptBefore, "装配注入必须满足锚实体非空") ||
		!strings.Contains(promptBefore, "build 前保持 go.mod 整洁") {
		t.Fatalf("合入前应保留未合入 lesson: %s", promptBefore)
	}

	// 3. 模拟补全稿经 apply 合入目标文档（DocApplied 触发 BuildDesignDocs 递增索引版本）→ 下一次装配自动降权移除同 lesson，task-lesson 仍在
	docs.content = string(d.Content)
	if err := ix.BuildDesignDocs(memDesignSource335{docs: docs}); err != nil {
		t.Fatalf("BuildDesignDocs: %v", err)
	}
	packAfter := asm.Pack("Repository/global/core_system_workservice#335", "装配规则")
	promptAfter, _ := packAfter["prompt"].(string)
	if strings.Contains(promptAfter, "装配注入必须满足锚实体非空") {
		t.Fatalf("合入后同 rule-gap lesson 未降权: %s", promptAfter)
	}
	if !strings.Contains(promptAfter, "build 前保持 go.mod 整洁") {
		t.Fatalf("task-lesson 不应被误降权: %s", promptAfter)
	}
	// MemoryItem.Lessons 同样降权
	mems := asm.mem("Repository/global/core_system_workservice#335")
	if len(mems) != 1 || len(mems[0].Lessons) != 1 || mems[0].Lessons[0] != taskLesson {
		t.Fatalf("MemoryItem.Lessons 未同步降权: %+v", mems)
	}

	// 4. 合入后再次收到相同 rule-gap：writeback 阶段即降权且不重复落稿
	_ = dr.Delete(docrepo.DraftKind, "core_design", lessongap.DefaultTargetDoc)
	spy.appended = nil
	b.wbRecordSessionWriteback(workflow.TriggerRecord{
		Type:     workflow.SignalServiceDone,
		EventID:  "evt-28478",
		Involved: "Repository/global/core_system_workservice#335",
		Verdict:  "done",
		Lessons:  []string{gapLesson, taskLesson},
	}, 28478, "sess-28478")
	if _, err := dr.Get(docrepo.DraftKind, "core_design", lessongap.DefaultTargetDoc); err == nil {
		t.Fatal("已合入条款不应重复产稿")
	}
	if len(spy.appended) != 1 || len(spy.appended[0].Lessons) != 1 || spy.appended[0].Lessons[0] != taskLesson {
		t.Fatalf("已合入 rule-gap 应在 writeback 阶段直接降权: %+v", spy.appended)
	}
}
