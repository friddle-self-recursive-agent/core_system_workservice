// lifecycle.go —— 设计文档生命周期动作（停用 disable / 恢复 enable / 物理删除 delete）。
//
// 语义（全部文档类型统一支持，能力落在文档库通用层——不做类型特判）：
//   - disable：侧车 `<md>.metadatainfo` 顶层置 `disabled: true` 并提交。正文零字节变化，
//     所以直链仍可读；搜索与目录在读面按侧车排除（apiserver 目录/清单/@ 引用、contextidx 索引）。
//   - enable：同一行置回 false 并提交（保留原 reference/active 状态）。
//   - reference / active：侧车 `status:` 行切换参考/生效状态；reference 不触发系统同步。
//   - delete：正文与侧车在同一提交里 git rm（物理删除；历史版本仍在 git，可按 sha 找回）。
//
// 闸门与 Apply 同一把尺、同一条队（applyMu）：白名单 → 权限（core/design-docs write）→
// 工作树脏 → 乐观锁 baseSha（=打开时读到的正文 HEAD blob sha，必填）→ dry-run 零副作用 →
// git commit → apply_log 审计行 + SystemChannel 事件（action=disable|enable|delete|reference|active）。
// 红线同 Apply：不 push；内置文档（随版本发布）不提供停用/恢复/删除。
package docrepo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/yamldoc"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 生命周期动作词（路由 / 事件 Action / 审计行 / 提交说明共用同一词汇）。
// disable/enable 切换停用标记；reference/active 切换文档状态（参考/生效）；
// delete 物理删除。状态与停用相互独立，恢复停用会保留原 reference/active 状态。
const (
	ActionDisable   = "disable"
	ActionEnable    = "enable"
	ActionDelete    = "delete"
	ActionReference = "reference"
	ActionActive    = "active"
)

// LifecycleAction 动作词合法性（apiserver 路由前置校验与 docrepo 同一词汇）。
func LifecycleAction(action string) bool {
	return action == ActionDisable || action == ActionEnable || action == ActionDelete ||
		action == ActionReference || action == ActionActive
}

// LifecycleRequest 一次生命周期动作的输入（apiserver 投影；二次确认在装配层）。
type LifecycleRequest struct {
	Repo         string
	Path         string
	BaseSha      string              // 必填：打开时读到的正文 HEAD blob sha（乐观锁——与 Apply 同一把尺）
	FieldManager string              // 必填（apply.md rule 2 同语义）
	ReasonRef    string              // 审计回链
	Provenance   Provenance          // #335 触发源三元组（可选）
	DryRun       bool                // 零副作用预检（与实际执行同闸门）
	Subject      *permission.Subject // 请求级主体（nil=匿名照判——HTTP 匿名不享受本地信任）
}

func (s *Set) Disable(ctx context.Context, req LifecycleRequest) (*Result, error) {
	return s.Lifecycle(ctx, ActionDisable, req)
}

func (s *Set) Enable(ctx context.Context, req LifecycleRequest) (*Result, error) {
	return s.Lifecycle(ctx, ActionEnable, req)
}

func (s *Set) Delete(ctx context.Context, req LifecycleRequest) (*Result, error) {
	return s.Lifecycle(ctx, ActionDelete, req)
}

// Lifecycle 按动作词执行一次生命周期写路径（越词=ErrInvalid）。
func (s *Set) Lifecycle(ctx context.Context, action string, req LifecycleRequest) (*Result, error) {
	if !LifecycleAction(action) {
		return nil, fmt.Errorf("%w: 未知生命周期动作 %q（disable|enable|delete|reference|active）", ErrInvalid, action)
	}
	if req.FieldManager == "" {
		return nil, ErrNoFieldManager
	}
	if req.Repo == "" || req.Path == "" {
		return nil, ErrInvalid
	}
	if err := req.Provenance.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return s.commit(func() (*Result, error) { return s.lifecycleLocked(ctx, action, req) })
}

// Disabled 文档停用态（侧车 `disabled: true`）；侧车缺席=false，内置文档恒 false。
func (s *Set) Disabled(repoName, path string) (bool, error) {
	if repoName == BuiltinRepo {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.repo(repoName)
	if !ok {
		return false, ErrNoRepo
	}
	if err := validatePath(repoName, path); err != nil {
		return false, err
	}
	_, sidecar, err := s.headFile(r, path+".metadatainfo")
	if err != nil {
		return false, err
	}
	return repository.SidecarDisabled(string(sidecar)), nil
}

// SidecarSeed 缺省侧车内容（路径段派生 tags：目录段与文件名去扩展名=domain 形态；importance 缺省 50）。
// 侧车缺席时的生成种子——Apply 回写（#176 侧车生成环节）与停用置位共用同一份，形态可增量演化。
func SidecarSeed(path string) string {
	segs := strings.Split(strings.TrimSuffix(path, ".metadatainfo"), "/")
	seen := map[string]bool{}
	lines := []string{"# 元数据侧车（R-DOC-6）：正文以同名 .md 为准；导出/GitHub 镜像保留", "tags:"}
	for _, seg := range segs {
		seg = strings.TrimSuffix(strings.TrimSpace(seg), ".md")
		if seg == "" || seen[seg] {
			continue
		}
		seen[seg] = true
		lines = append(lines, "  - domain:"+seg)
	}
	lines = append(lines, "importance: 50")
	return strings.Join(lines, "\n") + "\n"
}

func (s *Set) lifecycleLocked(ctx context.Context, action string, req LifecycleRequest) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.Repo == BuiltinRepo { // 随版本发布的内置文档：要下线=改发布内容，不经本面
		return nil, fmt.Errorf("%w: 内置文档不支持停用/恢复/删除", ErrForbidden)
	}
	r, ok := s.repo(req.Repo)
	if !ok {
		return nil, ErrNoRepo
	}
	if err := validatePath(req.Repo, req.Path); err != nil {
		return nil, err
	}
	dep := s.deps
	if dep == nil {
		return nil, ErrNoEngine
	}
	if req.Subject == nil {
		req.Subject = &permission.Subject{} // 匿名主体照判（不享受本地信任——cored-bridge §2.1 同口径）
	}
	auditReq := ApplyRequest{Repo: req.Repo, Path: req.Path, FieldManager: req.FieldManager, ReasonRef: req.ReasonRef, Provenance: req.Provenance}
	domain := dep.Domain
	if domain == "" {
		domain = "core/design-docs"
	}
	// 权限准入与 Apply 同域同动作：可写用户即可停用/恢复/删除（permission.md 机读判定）。
	if err := dep.Perm.Check(*req.Subject, domain, "write", permission.ByRole); err != nil {
		s.audit(dep, auditReq, 0, "denied", err.Error(), req.Subject)
		return nil, fmt.Errorf("%w: %v", ErrDenied, err)
	}
	docSha, body, err := s.headFile(r, req.Path)
	if err != nil {
		return nil, fmt.Errorf("%w: 读 HEAD 基线失败: %v", ErrGit, errTail(err))
	}
	if body == nil {
		return nil, fmt.Errorf("%w: %s/%s", ErrNotFound, req.Repo, req.Path)
	}
	sidePath := req.Path + ".metadatainfo"
	_, sidecar, err := s.headFile(r, sidePath)
	if err != nil {
		return nil, fmt.Errorf("%w: 读 HEAD 侧车基线失败: %v", ErrGit, errTail(err))
	}
	paths := []string{req.Path}
	if sidecar != nil {
		paths = append(paths, sidePath)
	}
	// 工作树未提交改动=拒绝（不吞他人未提交编辑——Apply 同闸）。侧车路径无论 HEAD 有无都查：
	// 未入库的游离侧车同样是在途编辑，置位会把它盖掉。
	for _, p := range []string{req.Path, sidePath} {
		if d, derr := s.dirty(r, p); derr == nil && d {
			return nil, ErrDirty
		}
	}
	if req.BaseSha != docSha {
		return nil, &ConflictError{Repo: req.Repo, Path: req.Path, Expected: req.BaseSha, Current: docSha}
	}
	hasSidecar := sidecar != nil
	if req.DryRun { // 零副作用：与实际执行同一准入结论+现版本
		return &Result{Action: action, Sha: docSha, Sidecar: hasSidecar}, nil
	}
	if action == ActionDelete {
		return s.removeLocked(ctx, r, req, auditReq, paths, docSha, hasSidecar, body)
	}
	if action == ActionReference || action == ActionActive {
		docType, _, _ := yamldoc.DocumentClass(body)
		want := docstatus.Active
		if action == ActionReference {
			want = docstatus.Reference
		}
		if docstatus.Underlying(docType, string(sidecar)) == want { // 幂等：已是目标状态=noop
			s.audit(dep, auditReq, 0, "noop", action, req.Subject)
			return &Result{Action: "noop", Sha: docSha, Sidecar: hasSidecar}, nil
		}
		return s.statusLocked(ctx, r, req, auditReq, action, docSha, sidePath, sidecar, want, body, docType)
	}
	want := action == ActionDisable
	if repository.SidecarDisabled(string(sidecar)) == want { // 幂等：已是目标态=noop（零提交零事件；noop 审计行照落）
		s.audit(dep, auditReq, 0, "noop", action, req.Subject)
		return &Result{Action: "noop", Sha: docSha, Sidecar: hasSidecar}, nil
	}
	return s.flagLocked(ctx, r, req, auditReq, action, docSha, sidePath, sidecar, want, body)
}

// flagLocked 停用/恢复落盘：侧车置位后走与 Apply 同款的 写文件 → git add → git commit -- path
// （只提交该路径，不卷走索引里他人的在途暂存）。侧车缺席时按缺省种子生成后再置位。
func (s *Set) flagLocked(ctx context.Context, r *Repo, req LifecycleRequest, auditReq ApplyRequest, action, docSha, sidePath string, sidecar []byte, disabled bool, body []byte) (*Result, error) {
	content := sidecar
	if content == nil {
		content = []byte(SidecarSeed(req.Path))
	}
	next, _ := repository.SetSidecarDisabled(string(content), disabled)
	if err := os.WriteFile(filepath.Join(r.Root, filepath.FromSlash(sidePath)), []byte(next), 0o644); err != nil {
		return nil, fmt.Errorf("%w: 写侧车文件失败: %v", ErrGit, errTail(err))
	}
	if _, err := r0gitCtx(ctx, r.Root, "--literal-pathspecs", "add", "--", sidePath); err != nil {
		return nil, fmt.Errorf("%w: git add 失败: %v", ErrGit, errTail(err))
	}
	verb := "恢复"
	if disabled {
		verb = "停用"
	}
	msg := fmt.Sprintf("docs(%s): %s设计文档 %s（生命周期动作 %s；fieldManager=%s）", req.Repo, verb, req.Path, action, req.FieldManager)
	if _, err := r0gitCtx(ctx, r.Root, "--literal-pathspecs", "commit", "-m", msg, "--", sidePath); err != nil {
		return nil, fmt.Errorf("%w: git commit 失败（侧车文件已更新）: %v", ErrGit, errTail(err))
	}
	commit, err := s.headCommit(ctx, r)
	if err != nil {
		return nil, err
	}
	nowDisabled := repository.SidecarDisabled(next)
	docType, _, _ := yamldoc.DocumentClass(body)
	status := repository.SidecarStatus(next)
	effective := docstatus.EffectiveWithDisabled(docType, status, nowDisabled)
	fm := docstatus.ParseFrontmatter(body)
	scope := docstatus.MergeScope(repository.SidecarDocScope(next), fm.DocScope)
	envs := docstatus.MergeEnvironments(repository.SidecarEnvironments(next), fm.Environments)
	return s.lifecycleResult(req, auditReq, action, docSha, commit, body, true, effective, scope, envs)
}

// statusLocked 切换文档状态（reference/active）落盘：侧车 status 行置位后与 Apply 同款
// 提交（只提交侧车路径），不触碰 disabled 标记（停用期间改状态，恢复后按新状态生效）。
func (s *Set) statusLocked(ctx context.Context, r *Repo, req LifecycleRequest, auditReq ApplyRequest, action, docSha, sidePath string, sidecar []byte, status string, body []byte, docType string) (*Result, error) {
	content := sidecar
	if content == nil {
		content = []byte(SidecarSeed(req.Path))
	}
	next, _ := repository.SetSidecarStatus(string(content), status)
	if err := os.WriteFile(filepath.Join(r.Root, filepath.FromSlash(sidePath)), []byte(next), 0o644); err != nil {
		return nil, fmt.Errorf("%w: 写侧车文件失败: %v", ErrGit, errTail(err))
	}
	if _, err := r0gitCtx(ctx, r.Root, "--literal-pathspecs", "add", "--", sidePath); err != nil {
		return nil, fmt.Errorf("%w: git add 失败: %v", ErrGit, errTail(err))
	}
	verb := "设为参考"
	if action == ActionActive {
		verb = "设为生效"
	}
	msg := fmt.Sprintf("docs(%s): %s文档 %s（文档状态 %s；fieldManager=%s）", req.Repo, verb, req.Path, status, req.FieldManager)
	if _, err := r0gitCtx(ctx, r.Root, "--literal-pathspecs", "commit", "-m", msg, "--", sidePath); err != nil {
		return nil, fmt.Errorf("%w: git commit 失败（侧车文件已更新）: %v", ErrGit, errTail(err))
	}
	commit, err := s.headCommit(ctx, r)
	if err != nil {
		return nil, err
	}
	nowDisabled := repository.SidecarDisabled(next)
	effective := docstatus.EffectiveWithDisabled(docType, status, nowDisabled)
	fm := docstatus.ParseFrontmatter(body)
	scope := docstatus.MergeScope(repository.SidecarDocScope(next), fm.DocScope)
	envs := docstatus.MergeEnvironments(repository.SidecarEnvironments(next), fm.Environments)
	return s.lifecycleResult(req, auditReq, action, docSha, commit, body, true, effective, scope, envs)
}

// removeLocked 物理删除：正文与侧车在同一提交里移除（git rm → git commit -- paths）。
// git rm 自带保险：文件相对 HEAD 另有暂存或未提交改动时拒绝（上面的脏检查之外的第二道）。
func (s *Set) removeLocked(ctx context.Context, r *Repo, req LifecycleRequest, auditReq ApplyRequest, paths []string, docSha string, hasSidecar bool, body []byte) (*Result, error) {
	if _, err := r0gitCtx(ctx, r.Root, append([]string{"--literal-pathspecs", "rm", "--quiet", "--"}, paths...)...); err != nil {
		return nil, fmt.Errorf("%w: git rm 失败: %v", ErrGit, errTail(err))
	}
	msg := fmt.Sprintf("docs(%s): 删除设计文档 %s（生命周期动作 delete，物理删除；fieldManager=%s）", req.Repo, req.Path, req.FieldManager)
	if _, err := r0gitCtx(ctx, r.Root, append([]string{"--literal-pathspecs", "commit", "-m", msg, "--"}, paths...)...); err != nil {
		return nil, fmt.Errorf("%w: git commit 失败（工作树文件已移除）: %v", ErrGit, errTail(err))
	}
	commit, err := s.headCommit(ctx, r)
	if err != nil {
		return nil, err
	}
	fm := docstatus.ParseFrontmatter(body)
	return s.lifecycleResult(req, auditReq, ActionDelete, docSha, commit, body, hasSidecar, docstatus.Deleted, fm.DocScope, fm.Environments)
}

// headCommit 最近一次提交投影（调用方持 applyMu——HEAD 即本面刚落的提交）。
func (s *Set) headCommit(ctx context.Context, r *Repo) (*Commit, error) {
	full, err := r0gitCtx(ctx, r.Root, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("%w: 读新提交 sha 失败: %v", ErrGit, errTail(err))
	}
	commit := &Commit{Sha: full}
	if log, err := r0gitCtx(ctx, r.Root, "log", "-1", "--format=%H%x1f%s%x1f%aI"); err == nil {
		if parts := strings.SplitN(log, "\x1f", 3); len(parts) == 3 {
			at, _ := time.Parse(time.RFC3339, strings.TrimSpace(parts[2]))
			commit = &Commit{Sha: parts[0], Subject: parts[1], At: at}
		}
	}
	return commit, nil
}

// lifecycleResult 审计行（ok；判定摘要列记动作词——apply_log 无动作列）+ SystemChannel 事件。
// 事件 involved=正文而非侧车：索引跟随路据此重读或摘除该文档。dedupKey 带提交 sha——同一文档
// 「停用→恢复→停用」的第二次停用不得被聚合窗口当作重复吞掉。
func (s *Set) lifecycleResult(req LifecycleRequest, auditReq ApplyRequest, action, docSha string, commit *Commit, body []byte, sidecar bool, status, docScope string, docEnvs []string) (*Result, error) {
	dep := s.deps
	s.audit(dep, auditReq, 0, "ok", action, req.Subject)
	res := &Result{Action: action, Sha: docSha, Commit: commit, Sidecar: sidecar, DocStatus: status, DocScope: docScope, DocEnvironments: docEnvs}
	if dep.Bus != nil {
		docType, _, _ := yamldoc.DocumentClass(body)
		res.Event = &eventbus.Event{
			DocType: docType, DocStatus: status, DocScope: docScope, DocEnvironments: docEnvs,
			Type: schemelib.EventTypeSystemChannel, Source: "apply", Revision: docSha, Action: action,
			Involved: ObjectKey(req.Repo, req.Path),
			DedupKey: fmt.Sprintf("%s:%s:%s", action, ObjectKey(req.Repo, req.Path), commit.Sha),
			Level:    "info",
		}
	}
	return res, nil
}
