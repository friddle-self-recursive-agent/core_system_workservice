package docrepo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const (
	lifeGuide = "systems/demo/docs/guide.md"
	lifeOther = "systems/demo/docs/other.md"
)

var lifeSidecar = "# 元数据侧车（R-DOC-6）：正文以同名 .md 为准；导出/GitHub 镜像保留\ntags:\n  - {tag: guide, tag_type: doc}\nimportance: 85\n"

// lifeFixture 临时仓：guide 带侧车、other 无侧车。
func lifeFixture(t *testing.T) (*Set, *fakeBus, *fakeOps, string) {
	t.Helper()
	root := fixture(t, map[string]string{
		lifeGuide:                   "# guide\n正文\n",
		lifeGuide + ".metadatainfo": lifeSidecar,
		lifeOther:                   "# other\n",
	})
	s, err := NewSet("core=" + root)
	if err != nil {
		t.Fatal(err)
	}
	bus, ops := &fakeBus{}, &fakeOps{}
	s.BindEngine(engine(true, bus, ops))
	return s, bus, ops, root
}

func lifeRequest(sha string) LifecycleRequest {
	return LifecycleRequest{Repo: "core", Path: lifeGuide, BaseSha: sha, FieldManager: "console:design-lifecycle",
		ReasonRef: "console:design-doc:disable", Subject: subjectOf("operator")}
}

func subjectOf(user string) *permission.Subject { return &permission.Subject{User: user} }

func docShaOf(t *testing.T, s *Set, path string) string {
	t.Helper()
	d, err := s.Read("core", path)
	if err != nil {
		t.Fatal(err)
	}
	return d.Sha
}

func sidecarHead(t *testing.T, root, path string) string {
	t.Helper()
	out, err := r0gitBytes(root, "show", "HEAD:"+path+".metadatainfo")
	if err != nil {
		t.Fatalf("sidecar %s not in HEAD: %v", path, err)
	}
	return string(out)
}

// 停用/恢复：正文零字节变化、侧车置位入库、审计行与 SystemChannel 事件同源；幂等 noop。
func TestLifecycleDisableEnable(t *testing.T) {
	s, bus, ops, root := lifeFixture(t)
	ctx := t.Context()
	sha := docShaOf(t, s, lifeGuide)
	before := commitCount(t, root)

	res, err := s.Disable(ctx, lifeRequest(sha))
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if res.Action != ActionDisable || res.Commit == nil || res.Sha != sha || !res.Sidecar {
		t.Fatalf("disable result: %+v", res)
	}
	if commitCount(t, root) != before+1 {
		t.Fatal("disable did not commit exactly once")
	}
	// 正文不动：直链仍可读，且读到的还是同一版。
	if d, err := s.Read("core", lifeGuide); err != nil || d.Sha != sha || d.ContentStr != "# guide\n正文\n" {
		t.Fatalf("disable changed the document body: %+v %v", d, err)
	}
	side := sidecarHead(t, root, lifeGuide)
	if !strings.HasPrefix(side, lifeSidecar) || !strings.HasSuffix(side, "disabled: true\n") {
		t.Fatalf("sidecar flag not appended to committed sidecar: %q", side)
	}
	if off, _ := s.Disabled("core", lifeGuide); !off {
		t.Fatal("Disabled did not read the committed flag")
	}
	if off, _ := s.Disabled("core", lifeOther); off {
		t.Fatal("document without sidecar reads disabled")
	}
	if len(bus.events) != 1 || bus.events[0].Type != "SystemChannel" || bus.events[0].Action != ActionDisable ||
		bus.events[0].Involved != "DesignDoc/core/"+lifeGuide || bus.events[0].Revision != sha ||
		!strings.HasPrefix(bus.events[0].DedupKey, "disable:DesignDoc/core/"+lifeGuide+":") {
		t.Fatalf("disable event: %+v", bus.events)
	}
	if len(ops.rows) != 1 || ops.rows[0].Result != "ok" || ops.rows[0].PolicyDecisions != ActionDisable ||
		ops.rows[0].Obj != "DesignDoc/core/"+lifeGuide || ops.rows[0].Subject != "operator" {
		t.Fatalf("disable audit row: %+v", ops.rows)
	}

	// 幂等：已停用再停用=noop（零提交零事件；noop 行照落）。
	again, err := s.Disable(ctx, lifeRequest(sha))
	if err != nil || again.Action != "noop" || again.Commit != nil || again.Event != nil {
		t.Fatalf("second disable should be noop: %+v %v", again, err)
	}
	if commitCount(t, root) != before+1 || len(bus.events) != 1 || len(ops.rows) != 2 || ops.rows[1].Result != "noop" {
		t.Fatalf("noop left side effects: commits=%d events=%d rows=%+v", commitCount(t, root)-before, len(bus.events), ops.rows)
	}

	// 乐观锁：陈旧基线=409 形（载荷携 expected/current）。
	var ce *ConflictError
	if _, err := s.Enable(ctx, lifeRequest("stale-sha")); !errors.As(err, &ce) || ce.Current != sha || ce.Expected != "stale-sha" {
		t.Fatalf("stale baseSha should conflict: %v", err)
	}

	// 恢复：同一行置回 false；事件 action=enable，dedupKey 与停用事件不同键。
	res, err = s.Enable(ctx, lifeRequest(sha))
	if err != nil || res.Action != ActionEnable || res.Commit == nil {
		t.Fatalf("enable: %+v %v", res, err)
	}
	if side = sidecarHead(t, root, lifeGuide); !strings.HasPrefix(side, lifeSidecar) || !strings.HasSuffix(side, "disabled: false\n") {
		t.Fatalf("enable sidecar: %q", side)
	}
	if off, _ := s.Disabled("core", lifeGuide); off {
		t.Fatal("enabled document still reads disabled")
	}
	if len(bus.events) != 2 || bus.events[1].Action != ActionEnable || bus.events[1].DedupKey == bus.events[0].DedupKey {
		t.Fatalf("enable event: %+v", bus.events)
	}
	// 停用→恢复→停用：第二次停用的 dedupKey 不得与第一次相同（否则被聚合窗口吞掉）。
	third, err := s.Disable(ctx, lifeRequest(sha))
	if err != nil || third.Event == nil || third.Event.DedupKey == bus.events[0].DedupKey {
		t.Fatalf("re-disable must carry a fresh dedupKey: %+v %v", third, err)
	}

	// 无侧车文档：按缺省种子生成侧车再置位。
	other := docShaOf(t, s, lifeOther)
	res, err = s.Disable(ctx, LifecycleRequest{Repo: "core", Path: lifeOther, BaseSha: other, FieldManager: "console:design-lifecycle"})
	if err != nil || res.Action != ActionDisable {
		t.Fatalf("disable without sidecar: %+v %v", res, err)
	}
	if side = sidecarHead(t, root, lifeOther); !strings.HasPrefix(side, SidecarSeed(lifeOther)) || !strings.HasSuffix(side, "disabled: true\n") {
		t.Fatalf("seeded sidecar: %q", side)
	}
	if off, _ := s.Disabled("core", lifeOther); !off {
		t.Fatal("seeded flag not read back")
	}
}

func TestLifecycleGates(t *testing.T) {
	s, bus, ops, root := lifeFixture(t)
	ctx := t.Context()
	sha := docShaOf(t, s, lifeGuide)
	req := lifeRequest(sha)

	// dry-run：零副作用（无提交无事件无审计行），准入结论与实际执行一致。
	before := commitCount(t, root)
	req.DryRun = true
	res, err := s.Enable(ctx, req)
	if err != nil || res.Action != ActionEnable || res.Commit != nil || res.Event != nil || !res.Sidecar {
		t.Fatalf("dry-run result: %+v %v", res, err)
	}
	if commitCount(t, root) != before || len(bus.events) != 0 || len(ops.rows) != 0 {
		t.Fatal("dry-run left side effects")
	}
	req.DryRun = false

	// 参数闸：未知动作 / 无主写入 / 键不全 / 缺基线。
	if _, err := s.Lifecycle(ctx, "archive", req); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown action: %v", err)
	}
	noManager := req
	noManager.FieldManager = ""
	if _, err := s.Disable(ctx, noManager); !errors.Is(err, ErrNoFieldManager) {
		t.Fatalf("missing fieldManager: %v", err)
	}
	noPath := req
	noPath.Path = ""
	if _, err := s.Disable(ctx, noPath); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing path: %v", err)
	}
	noBase := req
	noBase.BaseSha = ""
	var ce *ConflictError
	if _, err := s.Delete(ctx, noBase); !errors.As(err, &ce) || ce.Expected != "" {
		t.Fatalf("missing baseSha must conflict instead of deleting: %v", err)
	}

	// 白名单：非 .md 路径 403；未注册仓 404；HEAD 无此文件 404。
	badPath := req
	badPath.Path = "core/scheme.yaml"
	if _, err := s.Disable(ctx, badPath); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-md path: %v", err)
	}
	badRepo := req
	badRepo.Repo = "nope"
	if _, err := s.Disable(ctx, badRepo); !errors.Is(err, ErrNoRepo) {
		t.Fatalf("unregistered repo: %v", err)
	}
	missing := req
	missing.Path = "systems/demo/docs/absent.md"
	if _, err := s.Delete(ctx, missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("absent document: %v", err)
	}
	if len(ops.rows) != 0 {
		t.Fatalf("parameter rejections must not audit: %+v", ops.rows)
	}

	// 权限拒绝：denied 审计行携主体，零提交零事件。
	deniedBus, deniedOps := &fakeBus{}, &fakeOps{}
	s.BindEngine(engine(false, deniedBus, deniedOps))
	if _, err := s.Delete(ctx, req); !errors.Is(err, ErrDenied) {
		t.Fatalf("permission denial: %v", err)
	}
	if len(deniedOps.rows) != 1 || deniedOps.rows[0].Result != "denied" || deniedOps.rows[0].Subject != "operator" || len(deniedBus.events) != 0 {
		t.Fatalf("denied audit: %+v", deniedOps.rows)
	}
	s.BindEngine(engine(true, bus, ops))

	// 工作树脏：侧车有未提交改动=拒绝（正文干净也不行）；游离未入库侧车同样算脏。
	if err := os.WriteFile(filepath.Join(root, lifeGuide+".metadatainfo"), []byte(lifeSidecar+"disabled: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Disable(ctx, req); !errors.Is(err, ErrDirty) {
		t.Fatalf("dirty sidecar: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, lifeOther+".metadatainfo"), []byte("importance: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := docShaOf(t, s, lifeOther)
	if _, err := s.Disable(ctx, LifecycleRequest{Repo: "core", Path: lifeOther, BaseSha: other, FieldManager: "f"}); !errors.Is(err, ErrDirty) {
		t.Fatalf("stray sidecar: %v", err)
	}
	if commitCount(t, root) != before {
		t.Fatal("rejected lifecycle writes left commits")
	}

	// 引擎未装配=405 语义；内置文档（随版本发布）不提供停用/删除。
	plain, _ := NewSet("core=" + root)
	if _, err := plain.Disable(ctx, req); !errors.Is(err, ErrNoEngine) {
		t.Fatalf("engine missing: %v", err)
	}
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), &scheme.Scheme{}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	bundled, _ := NewSet("core=" + root)
	if err := bundled.MountBuiltins(db, map[string][]byte{"chat-modes/talk.md": []byte("# talk\n")}); err != nil {
		t.Fatal(err)
	}
	bundled.BindEngine(engine(true, &fakeBus{}, &fakeOps{}))
	builtinDoc, err := bundled.Read(BuiltinRepo, "chat-modes/talk.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{ActionDisable, ActionEnable, ActionDelete} {
		_, err := bundled.Lifecycle(ctx, action, LifecycleRequest{Repo: BuiltinRepo, Path: "chat-modes/talk.md", BaseSha: builtinDoc.Sha, FieldManager: "f"})
		if !errors.Is(err, ErrForbidden) {
			t.Fatalf("builtin %s: %v", action, err)
		}
	}
	if off, err := bundled.Disabled(BuiltinRepo, "chat-modes/talk.md"); off || err != nil {
		t.Fatalf("builtin reads disabled: %v %v", off, err)
	}
}

// 物理删除：正文与侧车同一提交移除；只提交这些路径；含 glob 元字符的路径按字面处理。
func TestLifecycleDelete(t *testing.T) {
	s, bus, ops, root := lifeFixture(t)
	ctx := t.Context()
	sha := docShaOf(t, s, lifeGuide)
	before := commitCount(t, root)

	// 索引里先暂存一处他人改动：删除提交不得把它卷走。
	otherFile := filepath.Join(root, lifeOther)
	if err := os.WriteFile(otherFile, []byte("# other\n他人在途\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r0git(root, "add", "--", lifeOther); err != nil {
		t.Fatal(err)
	}

	res, err := s.Delete(ctx, lifeRequest(sha))
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if res.Action != ActionDelete || res.Commit == nil || res.Sha != sha || !res.Sidecar {
		t.Fatalf("delete result: %+v", res)
	}
	if commitCount(t, root) != before+1 {
		t.Fatal("delete did not commit exactly once")
	}
	for _, p := range []string{lifeGuide, lifeGuide + ".metadatainfo"} {
		if _, err := os.Stat(filepath.Join(root, p)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still in worktree", p)
		}
		if _, err := r0git(root, "cat-file", "-e", "HEAD:"+p); err == nil {
			t.Fatalf("%s still in HEAD", p)
		}
	}
	if d, err := s.Read("core", lifeGuide); !errors.Is(err, ErrNotFound) || d != nil {
		t.Fatalf("deleted document still readable: %+v %v", d, err)
	}
	if _, err := s.ReadSidecar("core", lifeGuide+".metadatainfo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted sidecar still readable: %v", err)
	}
	files, _ := s.List()
	if len(files) != 1 || files[0].Path != lifeOther {
		t.Fatalf("listing after delete: %+v", files)
	}
	status, err := r0git(root, "status", "--porcelain")
	if err != nil || status != "M  systems/demo/docs/other.md" {
		t.Fatalf("delete commit swept or lost the staged change: %q %v", status, err)
	}
	committed, err := r0git(root, "show", "--stat", "--format=", "HEAD")
	if err != nil || strings.Contains(committed, lifeOther) || strings.Count(committed, "|") != 2 {
		t.Fatalf("delete commit scope: %q %v", committed, err)
	}
	if len(bus.events) != 1 || bus.events[0].Action != ActionDelete || bus.events[0].Involved != "DesignDoc/core/"+lifeGuide ||
		bus.events[0].Revision != sha || !strings.HasPrefix(bus.events[0].DedupKey, "delete:DesignDoc/core/"+lifeGuide+":") {
		t.Fatalf("delete event: %+v", bus.events)
	}
	if len(ops.rows) != 1 || ops.rows[0].Result != "ok" || ops.rows[0].PolicyDecisions != ActionDelete {
		t.Fatalf("delete audit row: %+v", ops.rows)
	}
	// 历史版本仍在 git：按提交前的 blob sha 可读回（物理删除=移出 HEAD，不是抹历史）。
	old, err := r0gitBytes(root, "cat-file", "blob", sha)
	if err != nil || string(old) != "# guide\n正文\n" {
		t.Fatalf("history must remain retrievable by sha: %v", err)
	}
	if subject, err := r0git(root, "log", "-1", "--format=%s"); err != nil || !strings.Contains(subject, "删除设计文档 "+lifeGuide) {
		t.Fatalf("delete commit subject: %q %v", subject, err)
	}

	// 删除已删文档=404；dry-run 零副作用且报告是否带侧车（先把他人的在途改动还原）。
	if _, err := s.Delete(ctx, lifeRequest(sha)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("re-delete: %v", err)
	}
	if _, err := r0git(root, "reset", "-q", "--", lifeOther); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherFile, []byte("# other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := docShaOf(t, s, lifeOther)
	probe := LifecycleRequest{Repo: "core", Path: lifeOther, BaseSha: other, FieldManager: "f", DryRun: true}
	if res, err := s.Delete(ctx, probe); err != nil || res.Sidecar {
		t.Fatalf("dry-run delete: %+v %v", res, err)
	}
	if _, err := os.Stat(otherFile); err != nil {
		t.Fatalf("dry-run removed the worktree file: %v", err)
	}
	if commitCount(t, root) != before+1 || len(bus.events) != 1 {
		t.Fatal("dry-run delete left side effects")
	}
	// 无侧车文档：只移除正文。
	probe.DryRun = false
	if _, err := s.Delete(ctx, probe); err != nil {
		t.Fatalf("delete without sidecar: %v", err)
	}
	if files, _ = s.List(); len(files) != 0 {
		t.Fatalf("listing after second delete: %+v", files)
	}

	// 路径含 glob 元字符：脏检查与删除都按字面匹配（否则 [1] 被当字符类，脏检查落空）。
	const odd = "目录/文档 [1].md"
	oddRoot := fixture(t, map[string]string{odd: "# 第一版\n", "目录/文档 1.md": "# 别的文件\n"})
	oddSet, _ := NewSet("docs=" + oddRoot)
	oddSet.BindEngine(engine(true, &fakeBus{}, &fakeOps{}))
	oddDoc, err := oddSet.Read("docs", odd)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oddRoot, odd), []byte("# 在途\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oddReq := LifecycleRequest{Repo: "docs", Path: odd, BaseSha: oddDoc.Sha, FieldManager: "f"}
	if _, err := oddSet.Delete(ctx, oddReq); !errors.Is(err, ErrDirty) {
		t.Fatalf("dirty check must treat [1] literally: %v", err)
	}
	if err := os.WriteFile(filepath.Join(oddRoot, odd), []byte("# 第一版\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := oddSet.Delete(ctx, oddReq); err != nil {
		t.Fatalf("delete literal path: %v", err)
	}
	oddFiles, _ := oddSet.List()
	if len(oddFiles) != 1 || oddFiles[0].Path != "目录/文档 1.md" {
		t.Fatalf("literal delete removed the wrong file: %+v", oddFiles)
	}
}
