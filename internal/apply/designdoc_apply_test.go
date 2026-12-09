// designdoc_apply_test.go —— issue #350 回归：DesignDoc 草稿 apply 全链（draft→apply→落稿
// 设计仓 git 假面成功→清稿）+ 真野 kind 仍被拒（野对象闸语义保持）。
package apply

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
)

// fakeDesignApplier 设计文档落稿假面（记录请求；sha 恒 "head1"=命中乐观锁基准）。
type fakeDesignApplier struct {
	readErr  error
	lastReq  docrepo.ApplyRequest
	applyErr error
	action   string
	eventVld bool
}

func (f *fakeDesignApplier) Read(repo, path string) (*docrepo.Doc, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	return &docrepo.Doc{Repo: repo, Path: path, Sha: "head1"}, nil
}

func (f *fakeDesignApplier) Apply(ctx context.Context, req docrepo.ApplyRequest) (*docrepo.Result, error) {
	f.lastReq = req
	if f.applyErr != nil {
		return nil, f.applyErr
	}
	return &docrepo.Result{Action: f.action, Sha: "newsha"}, nil
}

// lister 满足 DesignLister（design 先行闸读面）占位。
type lister struct{}

func (lister) List() ([]docrepo.File, error) { return nil, nil }

// designEngine 组装：真实依赖链 + 草稿缓存 + 设计文档假面（e.DesignDocs 挂双能力面）。
func designEngine(t *testing.T, da DesignDocApplier) *Engine {
	t.Helper()
	w := newWorld(t)
	w.engine.Drafts = draft.NewStore(nil)
	w.engine.DesignDocs = struct {
		lister
		DesignDocApplier
	}{DesignDocApplier: da}
	return w.engine
}

const designDraftBody = "# 规则补全草稿\n\n<!-- provenance: issue=350 -->\n"

// TestDesignDocDraftApplyChain 全链：draft → ApplyDraft → docrepo 假面落稿成功 → 清稿。
func TestDesignDocDraftApplyChain(t *testing.T) {
	fa := &fakeDesignApplier{action: "update"}
	e := designEngine(t, fa)
	d := &draft.Draft{Kind: docrepo.DraftKind, Scope: "core_design", Name: "concepts/rule/rule_ctx.md",
		Content: []byte(designDraftBody), FieldManager: "console:approve"}
	if err := e.Drafts.Put(d); err != nil {
		t.Fatalf("Put: %v", err)
	}
	res, err := e.ApplyDraft(context.Background(), docrepo.DraftKind, "core_design", "concepts/rule/rule_ctx.md",
		Options{FieldManager: "console:approve", Subject: &permission.Subject{User: "human:1"}})
	if err != nil {
		t.Fatalf("ApplyDraft: %v", err)
	}
	if res.Action != "update" {
		t.Fatalf("action=%s, 要 update", res.Action)
	}
	if fa.lastReq.Repo != "core_design" || fa.lastReq.Path != "concepts/rule/rule_ctx.md" {
		t.Fatalf("落稿目标漂移: %+v", fa.lastReq)
	}
	if string(fa.lastReq.Content) != designDraftBody {
		t.Fatalf("正文漂移: %q", fa.lastReq.Content)
	}
	if fa.lastReq.BaseSha != "head1" { // Read 面读到的 HEAD sha 作乐观锁基准
		t.Fatalf("BaseSha=%q, 要 head1", fa.lastReq.BaseSha)
	}
	if fa.lastReq.FieldManager != "console:approve" {
		t.Fatalf("fieldManager 漂移: %q", fa.lastReq.FieldManager)
	}
	// rule 6：apply 后清稿。
	if _, err := e.Drafts.Get(docrepo.DraftKind, "core_design", "concepts/rule/rule_ctx.md"); !errors.Is(err, draft.ErrNoDraft) {
		t.Fatalf("稿未清: %v", err)
	}
}

// TestDesignDocDraftApplyDryRunNoClear dry-run：零副作用（假面 DryRun=true 透传、稿保留）。
func TestDesignDocDraftApplyDryRunNoClear(t *testing.T) {
	fa := &fakeDesignApplier{action: "dry-run"}
	e := designEngine(t, fa)
	if err := e.Drafts.Put(&draft.Draft{Kind: docrepo.DraftKind, Scope: "r", Name: "a.md", Content: []byte(designDraftBody), FieldManager: "console:approve"}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	res, err := e.ApplyDraft(context.Background(), docrepo.DraftKind, "r", "a.md", Options{FieldManager: "console:approve", DryRun: true})
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if res.Action != "dry-run" || fa.lastReq.DryRun != true {
		t.Fatalf("dry-run 语义漂移: res=%+v req=%+v", res, fa.lastReq)
	}
	if _, err := e.Drafts.Get(docrepo.DraftKind, "r", "a.md"); err != nil {
		t.Fatalf("dry-run 不应清稿: %v", err)
	}
}

// TestDesignDocDraftApplyRejectKeepsDraft 拒绝路径：docrepo 闸拒绝 → 稿保留（数据无损）。
func TestDesignDocDraftApplyRejectKeepsDraft(t *testing.T) {
	fa := &fakeDesignApplier{applyErr: docrepo.ErrDirty}
	e := designEngine(t, fa)
	if err := e.Drafts.Put(&draft.Draft{Kind: docrepo.DraftKind, Scope: "r", Name: "a.md", Content: []byte(designDraftBody), FieldManager: "console:approve"}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if _, err := e.ApplyDraft(context.Background(), docrepo.DraftKind, "r", "a.md", Options{FieldManager: "console:approve"}); !errors.Is(err, docrepo.ErrDirty) {
		t.Fatalf("要 Conflict 透传, 得 %v", err)
	}
	if _, err := e.Drafts.Get(docrepo.DraftKind, "r", "a.md"); err != nil {
		t.Fatalf("拒绝路径不应清稿: %v", err)
	}
}

// TestDesignDocFaceMissingGivesWayOut 装配缺席：DesignDocs 无落稿能力 → 拒绝并给出去路（不冒充落稿）。
func TestDesignDocFaceMissingGivesWayOut(t *testing.T) {
	fa := &fakeDesignApplier{action: "update"}
	e := designEngine(t, fa)
	e.DesignDocs = lister{} // 仅清单读面、无落稿能力=装配缺席
	if err := e.Drafts.Put(&draft.Draft{Kind: docrepo.DraftKind, Scope: "r", Name: "a.md", Content: []byte(designDraftBody), FieldManager: "console:approve"}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	_, err := e.ApplyDraft(context.Background(), docrepo.DraftKind, "r", "a.md", Options{FieldManager: "console:approve"})
	if err == nil || !strings.Contains(err.Error(), "设计文档面未装配") {
		t.Fatalf("要「设计文档面未装配」拒绝, 得 %v", err)
	}
}

// TestWildKindStillRejected 真野 kind 仍被 admit 野对象闸拒绝（#350 语义保持）。
func TestWildKindStillRejected(t *testing.T) {
	fa := &fakeDesignApplier{action: "update"}
	e := designEngine(t, fa)
	if err := e.Drafts.Put(&draft.Draft{Kind: "Nope", Scope: "global", Name: "x", Content: agentYAML("x", ""), FieldManager: "console:approve"}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	_, err := e.ApplyDraft(context.Background(), "Nope", "global", "x", Options{FieldManager: "console:approve"})
	if !errors.Is(err, ErrNotRegistered) {
		t.Fatalf("真野 kind 应 ErrNotRegistered, 得 %v", err)
	}
	if fa.lastReq.Repo != "" {
		t.Fatalf("野 kind 不应触达设计文档面: %+v", fa.lastReq)
	}
}
