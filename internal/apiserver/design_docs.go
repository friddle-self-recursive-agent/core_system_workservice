// design_docs.go —— 设计文档受限文件面（能力 A——console 屏幕 6 直接编辑设计文档 md →
// Apply → git commit；任务书裁决路线②）。读面=docrepo（git HEAD 权威）；写面=三检查
// （白名单 403 / R-PUB-1 lint 400 / 乐观锁 409）+ 权限准入（permission.md 机读）+ 审计
// （apply_log 行 + SystemChannel 事件 involved=DesignDoc/<repo>/<path>）。草稿=与对象草稿同一
// 缓存同一持久化面（kind=DesignDoc, scope=<repo>, name=<path>——baseSha 在 apply 请求随行，
// 草稿同时保留编辑时的原始版本）。设计依据：core_system_instance/runtime/cored-bridge.md §2.4（v0.52）。
package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
)

// DesignDocs 设计文档面（docrepo.Set 满足；接口化便于测试注入假面）。
type DesignDocs interface {
	List() ([]docrepo.File, error)
	Read(repo, path string) (*docrepo.Doc, error)
	// ReadSidecar 侧车只读（R-DOC-6 `<md>.metadatainfo`——metadatainfo 展示数据源）。
	ReadSidecar(repo, path string) (*docrepo.Doc, error)
	Apply(ctx context.Context, req docrepo.ApplyRequest) (*docrepo.Result, error)
	// WriteEnabled 写面就绪态（引擎装配=--design-repo ∧ --allow-apply；未就绪=写路由 405）。
	WriteEnabled() bool
}

// draftDocKey 设计文档草稿的缓存键（draft.Store=(kind,scope,name)；kind=docrepo.DraftKind）。
func draftDocKey(repo, path string) (kind, scope, name string) {
	return docrepo.DraftKind, repo, path
}

// designDocRepos 设计文档清单投影：{count, repos:[{name, files:[{path,sha}]}], docs:[…]}。
// docs=扁平行集（树渲染直吃的第二种投影，与 repos 同源同轮——零二次拉取）。
func designDocRepos(files []docrepo.File, states ...map[string]docstatus.Snapshot) ([]map[string]any, []map[string]any) {
	byRepo := map[string][]map[string]any{}
	var order []string
	docs := make([]map[string]any, 0, len(files))
	var state map[string]docstatus.Snapshot
	if len(states) > 0 {
		state = states[0]
	}
	for _, f := range files {
		if _, ok := byRepo[f.Repo]; !ok {
			byRepo[f.Repo] = []map[string]any{}
			order = append(order, f.Repo)
		}
		row := map[string]any{"path": f.Path, "sha": f.Sha}
		doc := map[string]any{"repo": f.Repo, "path": f.Path, "sha": f.Sha}
		if snap, ok := state[designStateKey(f.Repo, f.Path)]; ok {
			for _, target := range []map[string]any{row, doc} {
				target["status"] = snap.Status
				target["effectiveStatus"] = snap.EffectiveStatus
				if snap.BaseStatus != "" {
					target["baseStatus"] = snap.BaseStatus
				}
				target["version"] = snap.Version
				if snap.Draft {
					target["draft"] = true
					if snap.DraftUpdatedAt != "" {
						target["draftUpdatedAt"] = snap.DraftUpdatedAt
					}
				}
				if snap.DocScope != "" {
					target["docScope"] = snap.DocScope
				}
				if len(snap.Environments) > 0 {
					target["environments"] = snap.Environments
				}
				if snap.ReferenceOnly {
					target["referenceOnly"] = true
				}
				if snap.Disabled {
					target["disabled"] = true
				}
			}
		}
		if f.Repo == builtinDesignRepo && !f.BuiltinEditable {
			row["readOnly"], doc["readOnly"] = true, true
		}
		byRepo[f.Repo] = append(byRepo[f.Repo], row)
		docs = append(docs, doc)
	}
	repos := make([]map[string]any, 0, len(order))
	for _, name := range order {
		repos = append(repos, map[string]any{"name": name, "count": len(byRepo[name]), "files": byRepo[name]})
	}
	return repos, docs
}

// writeDesignDocErr 设计文档面错误 → HTTP 状态码映射（cored-bridge.md §2.4 错误表）。
func writeDesignDocErr(w http.ResponseWriter, err error) {
	code, data := designDocError(err)
	writeJSON(w, code, data)
}

func designDocError(err error) (int, map[string]any) {
	var conflict *docrepo.ConflictError
	var lintErr *docrepo.LintError
	switch {
	case errors.As(err, &conflict):
		return http.StatusConflict, map[string]any{
			"error": err.Error(), "expected": conflict.Expected, "current": conflict.Current,
		}
	case errors.As(err, &lintErr):
		return http.StatusBadRequest, map[string]any{
			"error":      err.Error(),
			"violations": lintErr.Violations, // 违规路径/行号在册——任务书判据「400 含违规路径」
		}
	case errors.Is(err, docrepo.ErrNoRepo), errors.Is(err, docrepo.ErrNotFound):
		return http.StatusNotFound, map[string]any{"error": err.Error()}
	case errors.Is(err, docrepo.ErrForbidden), errors.Is(err, docrepo.ErrDenied):
		return http.StatusForbidden, map[string]any{"error": err.Error()}
	case errors.Is(err, docrepo.ErrConflictMarker), errors.Is(err, docrepo.ErrNoFieldManager), errors.Is(err, docrepo.ErrInvalid):
		return http.StatusBadRequest, map[string]any{"error": err.Error()}
	case errors.Is(err, docrepo.ErrNoEngine):
		return http.StatusMethodNotAllowed, map[string]any{"error": err.Error()}
	case errors.Is(err, docrepo.ErrDirty):
		// 工作树有未提交改动=乐观锁族（重整后再落）——409 与冲突同族（原因字段区分）。
		return http.StatusConflict, map[string]any{"error": err.Error(), "reason": "dirty-worktree"}
	case errors.Is(err, draft.ErrNoDraft):
		return http.StatusNotFound, map[string]any{"error": err.Error()}
	default:
		log.Printf("[apiserver] design-docs internal error: %v", err)
		return http.StatusInternalServerError, map[string]any{"error": "设计文档操作失败"}
	}
}

// designApplyRequest POST /v1/design-docs/apply 请求体（cored-bridge.md §2.4）。
type designApplyRequest struct {
	PreviewSeq      *int            `json:"previewSeq,omitempty"` // 会话中 present_document 的助手消息，区别于独立文档缓存。
	DesignConfirmed bool            `json:"designConfirmed"`
	ExpectedDraft   string          `json:"expectedDraft"`
	ExpectedDraftAt string          `json:"expectedDraftAt"`
	Repo            string          `json:"repo"`
	Path            string          `json:"path"`
	BaseSha         string          `json:"baseSha"` // 乐观锁基准=打开时读到的 HEAD blob sha（""=预期创建）
	Content         string          `json:"content"` // fromDraft=true 时须缺省（差异以草稿缓存为准）
	FieldManager    string          `json:"fieldManager"`
	ReasonRef       string          `json:"reasonRef"`
	DryRun          bool            `json:"dryRun"`
	FromDraft       bool            `json:"fromDraft"`
	Subject         *subjectRequest `json:"subject"`
	// 回答来源入库的 ref 冲突判定（session.md §4.1 / R-SESSION-1）：与写入同一口径——
	// fromAnswer=true 时必须 checked=true 且 conflicts 为空，冲突未消前 apply 直接 409。
	FromAnswer bool          `json:"fromAnswer,omitempty"`
	RefCheck   draftRefCheck `json:"refCheck,omitempty"`
	SessionID  string        `json:"sessionId,omitempty"` // 第三段复盘·元数据回写记账锚（可选）
	MetaTags   []string      `json:"metaTags,omitempty"`  // 第三段并入侧车的会话 tag（可选；缺=仅 importance 回写）
	// #335 缺口 2：触发源三元组（apply 请求携带，引擎写入时校验形态）——
	// 落侧车 metadata.labels + apply_log 留痕行（judge→文档补全提案自动携带同一组）。
	TriggerRun   string `json:"triggerRun,omitempty"`
	TriggerEvent string `json:"triggerEvent,omitempty"`
	TriggerIssue string `json:"triggerIssue,omitempty"`
}

// designLifecycleRequest POST /v1/design-docs/lifecycle（与 DELETE /v1/design-docs/{repo}/{path}）请求体。
type designLifecycleRequest struct {
	Action       string          `json:"action"` // disable | enable | delete（DELETE 路由恒为 delete）
	Repo         string          `json:"repo"`
	Path         string          `json:"path"`
	BaseSha      string          `json:"baseSha"`         // 必填：打开时读到的 HEAD 正文 blob sha（乐观锁）
	Confirm      bool            `json:"confirm"`         // delete 必填 true：物理删除不可恢复，须二次确认
	Force        bool            `json:"force,omitempty"` // delete：已有引用时仍要删除（引用方未清理，显式担责）
	FieldManager string          `json:"fieldManager"`
	ReasonRef    string          `json:"reasonRef"`
	DryRun       bool            `json:"dryRun"`
	Subject      *subjectRequest `json:"subject"`
	// #335 触发源三元组（可选，形态校验同 apply）。
	TriggerRun   string `json:"triggerRun,omitempty"`
	TriggerEvent string `json:"triggerEvent,omitempty"`
	TriggerIssue string `json:"triggerIssue,omitempty"`
}

// sessionMetaWriteback 第三段·整理复盘·元数据回写（session.md §5 默认自动——规则版）：
// 侧车 importance +5 封顶 100 + 会话 tag 并入（tag_type: session）+ 账行落
// session_writeback。LLM 判断回写=declared-deferred（Mode=rule-default 诚实标注）；
// 回写失败只记 Note 不影响 apply 主结果（回写是附带动作不是闸门）。
func sessionMetaWriteback(ctx context.Context, dd DesignDocs, store repository.SessionConfigStore, repo, path, subject, sessionID string, tags []string) *repository.SessionWriteback {
	wb := &repository.SessionWriteback{
		At: time.Now().UTC().Format(time.RFC3339), Resource: repo + "/" + path,
		Subject: subject, SessionID: sessionID, Mode: "rule-default",
	}
	sidePath := path + ".metadatainfo"
	d, err := dd.Read(repo, sidePath)
	if err != nil {
		// #176 环节 3（metadatainfo 生成）：侧车缺席不再「仅记账不动侧车」（存量全断——
		// 线上 0 个 .metadatainfo=tag 数据源头空的根因），而是生成缺省侧车落盘：
		// tags=路径段派生（目录=domain 形态、文件名形态），importance 缺省 50——
		// 后续 Bump/Merge 在真实侧车上增量演化，contextidx parse 从此有 tag 源。
		seed := sidecarSeedOf(path)
		if _, aerr := dd.Apply(ctx, docrepo.ApplyRequest{
			Repo: repo, Path: sidePath, Content: []byte(seed),
			FieldManager: "session:sidecar-seed", ReasonRef: "session:writeback:" + repo + "/" + path,
		}); aerr != nil {
			wb.Note = "侧车缺席且生成失败（" + sidePath + "：" + aerr.Error() + "）——仅记账不动侧车"
		} else {
			wb.Note = "侧车缺席已生成缺省侧车（#176 metadatainfo 生成环节——tags=路径段派生）"
			if tags, _, ok := repository.ParseSidecarMeta(seed); ok && len(tags) > 0 {
				for _, tg := range tags {
					wb.TagsAdded = append(wb.TagsAdded, tg.Tag)
				}
			}
		}
		_ = store.AppendSessionWriteback(ctx, *wb)
		return wb
	}
	content := d.ContentStr
	if newC, delta, ok := repository.BumpSidecarImportance(content, 5); ok {
		content = newC
		wb.ImportanceDelta = delta
	}
	if len(tags) > 0 {
		if newC, added := repository.MergeSidecarTags(content, tags); len(added) > 0 {
			content = newC
			wb.TagsAdded = added
		}
	}
	if _, err := dd.Apply(ctx, docrepo.ApplyRequest{
		Repo: repo, Path: sidePath, BaseSha: d.Sha, Content: []byte(content),
		FieldManager: "session:meta-writeback", ReasonRef: "session:writeback:" + repo + "/" + path,
	}); err != nil {
		wb.Note = "侧车回写失败：" + err.Error()
	}
	_ = store.AppendSessionWriteback(ctx, *wb)
	return wb
}

// sidecarSeedOf #176 缺省侧车内容（种子在 docrepo.SidecarSeed——与停用置位共用同一份；
// 路径段派生 tags：目录段=domain 形态、文件名（去扩展名）=domain 形态；importance 缺省 50）。
func sidecarSeedOf(path string) string {
	return docrepo.SidecarSeed(path)
}

// sidecarApplier 侧车写口面（docrepo.Set 实现；旧/假面缺席=provenance 只落 apply_log，
// 诚实降级）。不并入 DesignDocs 冻结接口，避免波及既有实现与测试替身。
type sidecarApplier interface {
	ApplySidecar(ctx context.Context, req docrepo.ApplyRequest) (*docrepo.Result, error)
}

// designLifecycle 生命周期口面（docrepo.Set 实现；旧/假面缺席=生命周期路由 405 诚实降级）。
// 与 sidecarApplier 同理不并入 DesignDocs 冻结接口。
type designLifecycle interface {
	Lifecycle(ctx context.Context, action string, req docrepo.LifecycleRequest) (*docrepo.Result, error)
}

// designDisabled 停用态口面（docrepo.Set 实现；缺席=一律视为未停用）。
type designDisabled interface {
	Disabled(repo, path string) (bool, error)
}

// withoutDisabledDocs 搜索面剔除停用文档（侧车 disabled: true）。只作用于「按词找文档」的读面
// （目录 / 清单搜索 / @ 引用搜索）；按路径解析与单篇直读不过本函数——停用文档直链仍可读。
func withoutDisabledDocs(ctx context.Context, docs DesignDocs, files []docrepo.File) []docrepo.File {
	contents := readDesignCatalogContents(ctx, docs, files)
	out := make([]docrepo.File, 0, len(files))
	for _, f := range files {
		if !repository.SidecarDisabled(string(contents[f].Sidecar)) {
			out = append(out, f)
		}
	}
	return out
}

// provenanceWriteback #335 缺口 2：触发源三元组落侧车 metadata.labels（文档元数据面可反查
// run/event/issue）。apply 成功后附带动作（失败只注记不翻转主结果——sessionMetaWriteback 同口径）；
// 空 provenance=零动作诚实缺席。先于 sessionMetaWriteback 调用，后者现读侧车故不冲突。
func provenanceWriteback(ctx context.Context, dd DesignDocs, repo, path string, prov docrepo.Provenance, sub *permission.Subject) {
	if prov.Empty() {
		return
	}
	writer, ok := dd.(sidecarApplier)
	if !ok {
		return // 面未实现侧车写口=只落 apply_log（诚实降级）
	}
	sidePath := path + ".metadatainfo"
	content, baseSha := "", ""
	if d, err := dd.ReadSidecar(repo, sidePath); err == nil {
		content, baseSha = d.ContentStr, d.Sha
	} else {
		content = sidecarSeedOf(path) // 侧车缺席=生成缺省侧车（与 sessionMetaWriteback 同款种子）
	}
	newContent, added := repository.MergeSidecarLabels(content, prov.Labels())
	if len(added) == 0 {
		return // 同值幂等，零提交
	}
	_, _ = writer.ApplySidecar(ctx, docrepo.ApplyRequest{
		Repo: repo, Path: sidePath, BaseSha: baseSha, Content: []byte(newContent),
		FieldManager: "apply:provenance", ReasonRef: "provenance:" + prov.String(), Subject: sub,
	})
}

// draftRefConflict 一条「回答 vs ref 条款」冲突（机读给前端/CLI；条款原文给人判）。
// ref=冲突条款所在文档（repo/path#section 或对象 ref）；clause=条款原文；answer=回答中的冲突点。
type draftRefConflict struct {
	Ref    string `json:"ref"`
	Clause string `json:"clause"`
	Answer string `json:"answer,omitempty"`
}

// draftRefCheck 回答写入前的 ref 冲突判定声明（session.md §4.1 / R-SESSION-1）：
// fromAnswer=false 的直改稿不适用（零翻转）；fromAnswer=true 时 checked 必须为真且
// conflicts 为空——有冲突先请用户裁决/改答，不得产稿。
type draftRefCheck struct {
	Checked   bool               `json:"checked"`
	Conflicts []draftRefConflict `json:"conflicts,omitempty"`
}

// refConflictList 冲突条款人话摘要（最多 3 条，其余给条数——不吞冲突、不刷屏）。
func refConflictList(cs []draftRefConflict) string {
	const max = 3
	parts := make([]string, 0, max+1)
	for i, c := range cs {
		if i >= max {
			parts = append(parts, fmt.Sprintf("…另 %d 条", len(cs)-max))
			break
		}
		ref := strings.TrimSpace(c.Ref)
		if ref == "" {
			ref = "（ref 未声明）"
		}
		clause := strings.TrimSpace(c.Clause)
		if clause == "" {
			clause = "（条款原文未给）"
		}
		parts = append(parts, ref+"："+clause)
	}
	return strings.Join(parts, "；")
}

// answerRefGate 回答来源（fromAnswer=true）的 ref 冲突判定机械闸（session.md §4.1 /
// R-SESSION-1，req-ask-answer-ref-conflict-gate）：写入与入库同一口径——声明已比对
// （checked=true）且无冲突才放行；有冲突 409 并回条款，未声明 409 ref-check-missing。
// 代码只校验声明，语义比对归 LLM（规则原文随提示词下发，见 internal/promptrule）。
// 返回 (HTTP 状态码, 错误形态)；(0,"")=放行。
func answerRefGate(fromAnswer bool, rc draftRefCheck) (int, string) {
	if !fromAnswer {
		return 0, "" // 非回答来源（console/直改稿）——不闸，零翻转
	}
	if len(rc.Conflicts) > 0 {
		return http.StatusConflict, "ref-conflict：回答与既有规则/设计文档冲突——" + refConflictList(rc.Conflicts) +
			"。先请用户裁决或改答；冲突未消前不得写入/apply"
	}
	if !rc.Checked {
		return http.StatusConflict, "ref-check-missing：回答写入/入库前必须先按 ref 规则与现有设计文档比对" +
			"（fromAnswer 须携 refCheck.checked=true）；无冲突才可写入/apply"
	}
	return 0, ""
}

// sessionDraftGate 先答后改 + 中文小结 + 回答 ref 冲突判定闸（session.md §4/§4.1；
// req-ask-answer-ref-conflict-gate）。先答后改/小结只对 chat 会话产稿（sessionId 非空）生效——
// 控制台直接编辑（无会话锚）走既有管道不闸，零翻转；回答 ref 闸只看来源声明
// （fromAnswer=true），不受 sessionId 限制——回答稿无论走哪条会话锚都不能绕过。
// 回答来源的稿必须声明已按 ref 规则/现有设计文档比对且无冲突；冲突未消前直接 409
// 拦下并给冲突条款，不静默写入。返回 (HTTP 状态码, 错误形态)；(0,"")=放行。
func sessionDraftGate(sessionID, summary string, planConfirmed, fromAnswer bool, rc draftRefCheck) (int, string) {
	// 回答来源闸前置于会话锚早退：fromAnswer=true 且无 sessionId 的稿同样拦（draft 端
	// 曾在 sessionId 空时直接放行，回答稿可在未比对/带冲突时进草稿缓存——漏闸补口）。
	if code, msg := answerRefGate(fromAnswer, rc); code != 0 {
		return code, msg
	}
	if strings.TrimSpace(sessionID) == "" {
		return 0, "" // 非会话产稿（console 编辑器直存）——先答后改/小结不闸
	}
	if !planConfirmed {
		return http.StatusConflict, "先答后改：会话须先回答用户问题并经 PLAN 确认后才可产 draft（无 PLAN 不改文档）"
	}
	if strings.TrimSpace(summary) == "" {
		return http.StatusBadRequest, "会话 draft 必须附 LLM 中文小结（改了什么/为什么/影响，华夏语境人话）"
	}
	return 0, ""
}

// designApplyResult 响应投影（commit 仅真实入库在册；event 仅真实入库在册）。
func designApplyResult(res *docrepo.Result) map[string]any {
	out := map[string]any{"action": res.Action, "sha": res.Sha}
	if res.Commit != nil {
		out["commit"] = map[string]any{"sha": res.Commit.Sha, "subject": res.Commit.Subject,
			"at": res.Commit.At.UTC().Format(time.RFC3339Nano)}
	}
	if res.Event != nil {
		out["event"] = map[string]any{"id": res.Event.ID, "type": res.Event.Type, "dedupKey": res.Event.DedupKey}
	}
	return out
}

// registerDesignDocRoutes 设计文档面路由注册（New() 内调用——路由表统一收口）。
// objects 供第三段复盘账存储（SessionConfigStore——sqlite docs DB 后端才有；缺席=不回写只 Apply）。
func registerDesignDocRoutes(mux *http.ServeMux, designDocs DesignDocs, drafts DraftStaging, applyLog ApplyLogFace, objects ObjectSource, sch *scheme.Scheme, logApproval func(opslog.ApprovalLog), chats ...*sessionchat.Service) {
	registerDesignDocRoutesWithBatch(mux, designDocs, drafts, applyLog, objects, sch, logApproval, nil, chats...)
}

func registerDesignDocRoutesWithBatch(mux *http.ServeMux, designDocs DesignDocs, drafts DraftStaging, applyLog ApplyLogFace, objects ObjectSource, sch *scheme.Scheme, logApproval func(opslog.ApprovalLog), batchPlan func(context.Context, []eventbus.Event) []string, chats ...*sessionchat.Service) {
	// #280 功能巡检核对面（异常/优化/失效分 scope 核对——先注册更具体的字面段路由，
	// Go ServeMux 按最具体模式优先，不与 {repo}/{path...} 通配抢路）。
	registerDesignInspectionRoutes(mux, designDocs, objects)
	// 读面清单：{count, repos, docs}——面未装配=503；只读 GET 恒开（装配即可读）。
	mux.HandleFunc("GET /v1/design-docs", func(w http.ResponseWriter, r *http.Request) {
		if designDocs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"})
			return
		}
		query := r.URL.Query()
		files, err := designDocs.List()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if query.Get("view") == "catalog" {
			serveDesignCatalogue(w, r, designDocs, files, sch, readSystemFacets(r.Context(), objects, sch), drafts)
			return
		}
		page, err := pagination.Parse(query, "design-docs")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		search, repo := strings.TrimSpace(query.Get("q")), query.Get("repo")
		if search != "" {
			// 搜索面不出现停用文档（直链解析走无 q 的全量清单，不受影响）。
			if !designIncludeDisabled(query) {
				files = withoutDisabledDocs(r.Context(), designDocs, files)
			}
			filtered := make([]docrepo.File, 0, len(files))
			for _, file := range files {
				if (repo == "" || file.Repo == repo) && pagination.Matches(search, file.Repo, file.Path) {
					filtered = append(filtered, file)
				}
			}
			files = filtered
		} else if repo != "" {
			filtered := make([]docrepo.File, 0, len(files))
			for _, file := range files {
				if file.Repo == repo {
					filtered = append(filtered, file)
				}
			}
			files = filtered
		}
		count := len(files)
		files, next, more := pagination.Slice(files, page, func(file docrepo.File) string { return file.Repo + "\x00" + file.Path })
		states := designCatalogStates(r.Context(), designDocs, drafts, files)
		repos, docs := designDocRepos(files, states)
		out := map[string]any{"count": count, "repos": repos, "docs": docs}
		page.Add(out, docs, next, more)
		writeJSON(w, http.StatusOK, out)
	})
	// 读面单文档：HEAD 正文+blob sha+最近提交；白名单外=403；未注册仓/HEAD 缺席=404。
	mux.HandleFunc("GET /v1/design-docs/{repo}/{path...}", func(w http.ResponseWriter, r *http.Request) {
		if designDocs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"})
			return
		}
		repo, path := r.PathValue("repo"), r.PathValue("path")
		d, err := designDocs.Read(repo, path)
		if err != nil {
			writeDesignDocErr(w, err)
			return
		}
		desc := contextidx.DescribeRepoDesignDoc(d.Repo, d.Path, catalogDocBytes(d))
		if (desc.StorageSystem != "" || scheme.IsReferenceDoc(desc.DocType)) && !visibility(r.Context()).designAccess(desc.System, desc.SystemGroup, desc.StorageSystem) {
			writeDesignDocErr(w, docrepo.ErrNotFound)
			return
		}
		if r.URL.Query().Get("format") == "pdf" {
			if view := visibility(r.Context()); view != nil {
				row := designCatalogueRow(docrepo.File{Repo: d.Repo, Path: d.Path, BuiltinEditable: d.BuiltinEditable}, docrepo.CatalogContent{Body: catalogDocBytes(d)})
				if row.System == "" && row.Group == "" {
					facets := readSystemFacets(r.Context(), objects, sch)
					row.System = facets.owner(row.Scope)
					if row.System == "" && !row.ReadOnly {
						row.System = facets.owner(d.Path)
					}
				}
				if !view.designAccess(row.System, row.Group, row.storageSystem) {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "没有此文档的导出权限"})
					return
				}
			}
			serveDesignPDF(w, r, d, desc.Title)
			return
		}
		sidecarContent := ""
		if side, serr := designDocs.ReadSidecar(repo, path+".metadatainfo"); serr == nil && side != nil {
			sidecarContent = side.ContentStr
		}
		snap := designSnapshotOfWithEnv(drafts, repo, path, desc.DocType, sidecarContent, d.Sha, desc.Environments)
		out := map[string]any{
			"repo": d.Repo, "path": d.Path, "sha": d.Sha, "bytes": d.Bytes, "content": d.ContentStr,
			"docType": desc.DocType, "docRole": sch.DocTypeRole(desc.DocType), "referenceOnly": snap.ReferenceOnly, "system": desc.System, "system_group": desc.SystemGroup,
			"title": desc.Title, "tagRelevanceDefault": sch.TagRelevanceDefault(),
			"documentRefFields": sch.DocumentRefFields(defaultDocRefFields()),
		}
		snap.Apply(out)
		if d.Repo == builtinDesignRepo {
			out["source"] = "builtin"
			out["readOnly"] = !d.BuiltinEditable
		}
		if d.Bytes == 0 { // #301 存量空文件检测形态：GET 显式标记，供清理
			out["empty"] = "bytes:0 空文件——疑似 apply 落空稿，请补全 content 或删除清理"
		}
		if d.LastCommit != nil {
			out["lastCommit"] = map[string]any{"sha": d.LastCommit.Sha, "subject": d.LastCommit.Subject,
				"at": d.LastCommit.At.UTC().Format(time.RFC3339Nano)}
		}
		// 侧车元数据投影（2026-11-28 用户裁决：metadatainfo 展示）——`<path>.metadatainfo`
		// HEAD 现读（tags/importance）；缺席=不带 meta 键零编造。
		if side, serr := designDocs.ReadSidecar(repo, path+".metadatainfo"); serr == nil {
			if meta, ok := repository.ReadSidecarMetadata(side.ContentStr); ok {
				out["meta"] = meta
			}
			// #335 provenance 区（侧车 metadata.labels 反查；缺席=不带 prov 键零编造）
			if labels := repository.ParseSidecarLabels(side.ContentStr); len(labels) > 0 {
				out["provenance"] = labels
			}
		}
		writeJSON(w, http.StatusOK, out)
	})
	// 应用史投影面：apply_log 行（obj=DesignDoc/<repo>/<path> 精确过滤——rv 恒 0，按时刻降序）。
	mux.HandleFunc("GET /v1/design-docs/history/{repo}/{path...}", func(w http.ResponseWriter, r *http.Request) {
		if designDocs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"})
			return
		}
		if q := r.URL.Query(); q.Has("versions") || q.Has("version") {
			serveDesignVersions(w, r, designDocs)
			return
		}
		if applyLog == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "应用史查询面未接线（装配缺 ops DB 口面）"})
			return
		}
		repo, path := r.PathValue("repo"), r.PathValue("path")
		obj := docrepo.ObjectKey(repo, path)
		limit := atoiDefault(r.URL.Query().Get("limit"), 0)
		rows, err := applyLog.QueryApplies(obj, limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, a := range rows {
			row := map[string]any{
				"ts": a.Ts.UTC().Format(time.RFC3339Nano), "rv": a.ResourceVersion,
				"result": a.Result, "fieldManager": a.FieldManager, "subject": a.Subject,
				"reasonRef": a.ReasonRef,
			}
			if p := docrepo.ParseProvenance(a.Provenance); !p.Empty() { // #335 apply_log 触发源反查
				row["provenance"] = p.Labels()
			}
			items = append(items, row)
		}
		writeJSON(w, http.StatusOK, map[string]any{"count": len(items), "obj": obj, "entries": items})
	})
	// 草稿读面（恒开）：kind=DesignDoc, scope=<repo>, name=<path>。
	mux.HandleFunc("GET /v1/design-docs/draft/{repo}/{path...}", func(w http.ResponseWriter, r *http.Request) {
		if designDocs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"})
			return
		}
		if drafts == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "草稿缓存未配置"})
			return
		}
		repo, path := r.PathValue("repo"), r.PathValue("path")
		kind, scope, name := draftDocKey(repo, path)
		d, err := drafts.Get(kind, scope, name)
		if err != nil {
			writeDraftErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"kind": d.Kind, "repo": d.Scope, "path": d.Name, "baseSha": d.BaseSHA,
			"status": "draft", "draftRevision": d.UpdatedAt.UTC().Format(time.RFC3339Nano),
			"fieldManager": d.FieldManager, "reasonRef": d.ReasonRef,
			"summary":   d.Summary, // LLM 中文小结（#51；缺席=空串，人可据此改稿再 apply）
			"createdAt": d.CreatedAt.UTC().Format(time.RFC3339Nano),
			"updatedAt": d.UpdatedAt.UTC().Format(time.RFC3339Nano),
			"content":   string(d.Content),
		})
	})
	// 写入（upsert，写面门控=引擎装配）：{repo, path, content, fieldManager, reasonRef}。
	mux.HandleFunc("POST /v1/design-docs/draft", func(w http.ResponseWriter, r *http.Request) {
		if designDocs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"})
			return
		}
		var req struct {
			ExpectedUpdatedAt *string `json:"expectedUpdatedAt"`
			BaseSHA           string  `json:"baseSha"`
			Repo              string  `json:"repo"`
			Path              string  `json:"path"`
			Content           string  `json:"content"`
			FieldManager      string  `json:"fieldManager"`
			ReasonRef         string  `json:"reasonRef"`
			Summary           string  `json:"summary,omitempty"`       // LLM 中文小结（#51；会话产稿必填）
			SessionID         string  `json:"sessionId,omitempty"`     // 会话锚（非空=chat 会话产稿，过先答后改闸）
			PlanConfirmed     bool    `json:"planConfirmed,omitempty"` // PLAN 已答并经用户确认（先答后改闸）
			// 回答来源稿的 ref 冲突判定（session.md §4.1 / R-SESSION-1）：fromAnswer=true
			// 时必须 checked=true 且 conflicts 为空——有冲突=409 拦下并给条款。
			FromAnswer bool          `json:"fromAnswer,omitempty"`
			RefCheck   draftRefCheck `json:"refCheck,omitempty"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		if req.Repo == "" || req.Path == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "repo 与 path 必填"})
			return
		}
		if strings.TrimSpace(req.Repo) == builtinDesignRepo && !managedBuiltin(designDocs, req.Path) {
			writeDesignDocErr(w, docrepo.ErrForbidden)
			return
		}
		if !designDocs.WriteEnabled() {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "设计文档写面未开启（引擎未装配——--design-repo 需随 --allow-apply）"})
			return
		}
		if drafts == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "草稿缓存未配置"})
			return
		}
		// 先答后改 + 中文小结 + 回答 ref 冲突判定闸（session.md §4/§4.1；仅会话产稿生效，console 直存零翻转）。
		// Scheme-backed chats review design changes at final Apply. Keep the
		// legacy PLAN gate for clients that do not use session schemes.
		reviewAtApply := len(chats) > 0 && chats[0] != nil && chats[0].Schemes && (req.FieldManager == "console:doc-chat" || req.FieldManager == "console:chat")
		if code, msg := sessionDraftGate(req.SessionID, req.Summary, reviewAtApply || req.PlanConfirmed, req.FromAnswer, req.RefCheck); code != 0 {
			body := map[string]any{"error": msg, "sessionId": req.SessionID}
			if len(req.RefCheck.Conflicts) > 0 {
				body["refConflicts"] = req.RefCheck.Conflicts // 机读冲突条款（UI/CLI 直接展示给人裁决）
			}
			writeJSON(w, code, body)
			return
		}
		// 白名单闸前置（草稿也只收白名单内 .md——越权路径 403 与写面同口径）。
		if _, err := designDocs.Read(req.Repo, req.Path); err != nil && !errors.Is(err, docrepo.ErrNotFound) {
			// HEAD 缺席=新文件草稿合法；其余（未注册仓/越权路径）原样映射。
			writeDesignDocErr(w, err)
			return
		}
		kind, scope, name := draftDocKey(req.Repo, req.Path)
		d := &draft.Draft{
			Kind: kind, Scope: scope, Name: name, Content: []byte(req.Content),
			FieldManager: req.FieldManager, ReasonRef: req.ReasonRef, Summary: req.Summary,
			BaseSHA: req.BaseSHA,
		}
		if err := saveDesignDraft(drafts, d, req.ExpectedUpdatedAt); err != nil {
			writeDraftErr(w, err)
			return
		}
		out := map[string]any{
			"resource": docrepo.ObjectKey(req.Repo, req.Path), "action": "staged", "status": "draft",
			"updatedAt": d.UpdatedAt.UTC().Format(time.RFC3339Nano),
		}
		if warning := docrepo.SelfStatusWarning([]byte(req.Content)); warning != "" {
			out["warnings"] = []string{warning}
		}
		writeJSON(w, http.StatusOK, out)
	})
	// 弃稿（写面门控；幂等 404）。
	mux.HandleFunc("DELETE /v1/design-docs/draft/{repo}/{path...}", func(w http.ResponseWriter, r *http.Request) {
		if designDocs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"})
			return
		}
		if r.PathValue("repo") == builtinDesignRepo && !managedBuiltin(designDocs, r.PathValue("path")) {
			writeDesignDocErr(w, docrepo.ErrForbidden)
			return
		}
		if !designDocs.WriteEnabled() {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "设计文档写面未开启（引擎未装配——--design-repo 需随 --allow-apply）"})
			return
		}
		if drafts == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "草稿缓存未配置"})
			return
		}
		repo, path := r.PathValue("repo"), r.PathValue("path")
		kind, scope, name := draftDocKey(repo, path)
		var err error
		if expected := r.URL.Query().Get("expectedUpdatedAt"); expected != "" {
			revision, parseErr := time.Parse(time.RFC3339Nano, expected)
			if parseErr != nil || revision.IsZero() {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "草稿版本无效"})
				return
			}
			store, ok := drafts.(interface {
				DeleteAt(kind, scope, name string, expectedUpdatedAt time.Time) error
			})
			if !ok {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "草稿缓存不支持按版本清理"})
				return
			}
			err = store.DeleteAt(kind, scope, name, revision)
		} else {
			err = drafts.Delete(kind, scope, name)
		}
		if errors.Is(err, draft.ErrChanged) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		if err != nil {
			writeDraftErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"resource": docrepo.ObjectKey(repo, path), "action": "discarded",
		})
	})
	// Apply（写面门控；dry-run 三检查零副作用；fromDraft 取稿/清稿）。
	applyOne := func(r *http.Request, req designApplyRequest) (int, map[string]any) {
		if designDocs == nil {
			return http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"}
		}
		if strings.TrimSpace(req.Repo) == builtinDesignRepo && !managedBuiltin(designDocs, req.Path) {
			return designDocError(docrepo.ErrForbidden)
		}
		if !designDocs.WriteEnabled() {
			return http.StatusMethodNotAllowed, map[string]any{"error": "设计文档写面未开启（引擎未装配——--design-repo 需随 --allow-apply）"}
		}
		if req.Repo == "" || req.Path == "" {
			return http.StatusBadRequest, map[string]any{"error": "repo 与 path 必填"}
		}
		// 会话消息可以修订后提交，不消费其他编辑器保存在同一路径的草稿。
		if req.PreviewSeq != nil {
			if req.SessionID == "" || req.FieldManager != "console:chat" || req.FromDraft || req.ExpectedDraftAt != "" ||
				strings.TrimSpace(req.Content) == "" || req.Repo == builtinDesignRepo {
				return 400, map[string]any{"error": "会话草稿需要会话、文档仓库和完整正文"}
			}
			if len(chats) == 0 || chats[0] == nil {
				return 503, map[string]any{"error": "会话服务不可用"}
			}
			if err := chats[0].CheckDocumentPreview(r, req.SessionID, *req.PreviewSeq); err != nil {
				return 403, map[string]any{"error": err.Error()}
			}
			if !req.DryRun && !req.DesignConfirmed {
				return 409, map[string]any{"error": "请确认设计文档修改"}
			}
			req.ReasonRef = fmt.Sprintf("chat:%s:%d", req.SessionID, *req.PreviewSeq)
		}
		var policy *sessionpolicy.Effective
		if req.FieldManager == "console:doc-chat" || req.FieldManager == "console:chat" {
			var plan sessionpolicy.Effective
			var err error
			if len(chats) > 0 && chats[0] != nil {
				plan, err = chats[0].PolicyForRequest(r, req.SessionID, "global")
			} else {
				plan, err = sessionpolicy.Resolve(r.Context(), objects, "global", "", nil)
			}
			if err != nil {
				return 422, map[string]any{"error": err.Error()}
			}
			policy = &plan
			if !req.DryRun && policy.Plan.DesignApply == "confirm" && !req.DesignConfirmed {
				return 409, map[string]any{"error": "请确认设计文档修改"}
			}
		}
		var acceptedDraft time.Time
		// #301 缺少全文且未指定缓存草稿时拒绝创建空文件。
		if !req.FromDraft && req.Content == "" {
			return http.StatusBadRequest, map[string]any{"error": "缺 content——新建走 draft 或带全文（apply 不落空稿）"}
		}
		if req.FromDraft && req.Content != "" {
			return http.StatusBadRequest, map[string]any{"error": "fromDraft=true 不携带 content（差异以草稿缓存为准）"}
		}
		content := []byte(req.Content)
		if req.FromDraft {
			if drafts == nil {
				return http.StatusServiceUnavailable, map[string]any{"error": "草稿缓存未配置"}
			}
			kind, scope, name := draftDocKey(req.Repo, req.Path)
			d, err := drafts.Get(kind, scope, name)
			if err != nil {
				return designDocError(err) // 无草稿=404（与 noop 可区分）
			}
			content = d.Content
			acceptedDraft = d.UpdatedAt
			if d.BaseSHA != "" && d.BaseSHA != req.BaseSha {
				return 409, map[string]any{"error": "草稿基于较旧版本，请对比最新原文后重新确认"}
			}
			if req.ExpectedDraft != "" && req.ExpectedDraft != string(content) {
				return 409, map[string]any{"error": "草稿已变化，请重新确认"}
			}
			if len(content) == 0 { // #301 草稿正文为空同样拒绝——落盘必是空文件
				return http.StatusBadRequest, map[string]any{"error": "缺 content——草稿正文为空，拒绝落空稿；请补全草稿后重试"}
			}
		}
		if req.ExpectedDraftAt != "" && req.FromDraft && acceptedDraft.UTC().Format(time.RFC3339Nano) != req.ExpectedDraftAt {
			return 409, map[string]any{"error": "草稿已变化，请重新确认"}
		}
		if req.ExpectedDraftAt != "" && !req.FromDraft {
			if drafts == nil {
				return 503, map[string]any{"error": "草稿暂不可读"}
			}
			draft, err := drafts.Get(draftDocKey(req.Repo, req.Path))
			if err != nil || draft.UpdatedAt.UTC().Format(time.RFC3339Nano) != req.ExpectedDraftAt {
				return 409, map[string]any{"error": "草稿已变化，请重新确认"}
			}
			acceptedDraft = draft.UpdatedAt
		}
		// 回答≠直接入库：直接携内容的应用同样先过 ref 冲突判定（session.md §4.1 / R-SESSION-1）——
		// 与写入闸同一口径；有冲突 409 并回条款，未声明已比对 409 ref-check-missing。
		if err := validateDocumentRefs(content, sch.DocumentRefFields(defaultDocRefFields())); err != nil {
			return http.StatusUnprocessableEntity, map[string]any{"error": err.Error()}
		}
		if code, msg := answerRefGate(req.FromAnswer, req.RefCheck); code != 0 {
			out := map[string]any{"error": msg, "resource": docrepo.ObjectKey(req.Repo, req.Path), "sessionId": req.SessionID}
			if len(req.RefCheck.Conflicts) > 0 {
				out["refConflicts"] = req.RefCheck.Conflicts
			}
			return code, out
		}
		// #335 触发源三元组校验（apply 请求携带，引擎写入时校验形态；越词 400）。
		// fromDraft=true 时，若草稿正文带 rule-gap 补全提案 provenance 注释头（#335 缺口 2 #3），
		// 自动补齐请求中未显式覆盖的触发源三元组，确保提案→apply 追溯链零手工补填不断裂。
		prov := docrepo.Provenance{TriggerRun: req.TriggerRun, TriggerEvent: req.TriggerEvent, TriggerIssue: req.TriggerIssue}
		if req.FromDraft {
			prov = prov.FillMissing(docrepo.ExtractCommentProvenance(string(content)))
		}
		if err := prov.Validate(); err != nil {
			return http.StatusBadRequest, map[string]any{"error": "触发源 provenance 形态非法: " + err.Error()}
		}
		sub := subjectFrom(r, req.Subject)
		batch := designBatchOf(r.Context())
		res, err := designDocs.Apply(r.Context(), docrepo.ApplyRequest{
			Repo: req.Repo, Path: req.Path, BaseSha: req.BaseSha, Content: content,
			FieldManager: req.FieldManager, ReasonRef: req.ReasonRef, DryRun: req.DryRun,
			Subject: sub, Provenance: prov, DeferPlan: batch != nil && batch.DeferPlan,
		})
		if err != nil {
			return designDocError(err)
		}
		if !req.DryRun && batch != nil && res.Event != nil {
			batch.Events = append(batch.Events, *res.Event)
		}
		// Runtime DiffReport: every committed apply produces a report describing
		// the change relative to the previously effective version. It has no
		// document status; the ChangePlan references it as evidence.
		diffReportRef := ""
		if !req.DryRun && res.Action != "noop" && res.Action != "dry-run" {
			if writer := reportWriterOf(objects); writer != nil {
				reportCtx := repository.WithDocumentAccess(r.Context(), "apply:report", func(_, a string) bool { return a == "read" || a == "write" })
				if ref, derr := report.RecordDiff(reportCtx, writer, report.DiffInput{
					Repo: req.Repo, Path: req.Path, Action: res.Action,
					FromSha: res.PreviousSha, ToSha: res.Sha,
					Old: res.PreviousContent, New: res.NewContent,
					ReasonRef: req.ReasonRef, Source: req.FieldManager,
				}); derr != nil {
					log.Printf("[apiserver] DiffReport 记录失败 %s/%s: %v", req.Repo, req.Path, derr)
				} else {
					diffReportRef = ref
				}
			}
			// #335 触发源落侧车 metadata.labels（dry-run 零副作用不写；先于 session 回写）。
			provenanceWriteback(r.Context(), designDocs, req.Repo, req.Path, prov, sub)
		}
		// rule 6「apply 后清空」：create/update/noop 都算确认消费（dry-run 不清稿）。
		if !acceptedDraft.IsZero() && !req.DryRun {
			kind, scope, name := draftDocKey(req.Repo, req.Path)
			if drafts != nil {
				if store, ok := drafts.(interface {
					DeleteAt(string, string, string, time.Time) error
				}); ok {
					_ = store.DeleteAt(kind, scope, name, acceptedDraft)
				} else {
					_ = drafts.Delete(kind, scope, name)
				}
			}
		}
		out := designApplyResult(res)
		if len(res.Warnings) > 0 {
			out["warnings"] = res.Warnings
		}
		if diffReportRef != "" {
			out["diffReport"] = diffReportRef
		}
		if req.PreviewSeq != nil {
			out["previewSeq"] = *req.PreviewSeq
		}
		out["resource"] = docrepo.ObjectKey(req.Repo, req.Path)
		out["dryRun"] = req.DryRun
		if res.ChangePlan != "" {
			out["changePlan"] = res.ChangePlan
		}
		// 第三段·整理复盘·元数据回写（session.md §5：apply 触发默认自动；dry-run 零副作用不回写）。
		if !req.DryRun && res.Action != "noop" && (policy == nil || policy.Memory.Enabled && policy.Memory.Writeback) {
			if store, ok := objects.(repository.SessionConfigStore); ok {
				if cfg, err := store.GetSessionConfig(r.Context()); err == nil && cfg.MetaAutoUpdate {
					wb := sessionMetaWriteback(r.Context(), designDocs, store, req.Repo, req.Path,
						sub.ID(), req.SessionID, req.MetaTags)
					out["writeback"] = wb
				}
			}
		}
		return http.StatusOK, out
	}
	// 引用查询：谁指向这篇文档（同仓文档的链接/地址 + 实例对象里的 descRef 等）。
	// 只读；删除前的预检与发布前的一致性扫描都用它。
	mux.HandleFunc("GET /v1/design-docs/impact", func(w http.ResponseWriter, r *http.Request) {
		if designDocs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"})
			return
		}
		q := r.URL.Query()
		repo, docPath := strings.TrimSpace(q.Get("repo")), strings.TrimSpace(q.Get("path"))
		if repo == "" || docPath == "" || docrepo.ValidateDocPath(docPath) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "需要 repo 与有效的文档 path"})
			return
		}
		if _, err := designDocs.Read(repo, docPath); err != nil {
			writeDesignDocErr(w, err)
			return
		}
		refs := collectDesignDocReferences(r.Context(), designDocs, objects, sch, repo, docPath)
		writeJSON(w, http.StatusOK, map[string]any{"repo": repo, "path": docPath, "documents": refs.Documents, "objects": refs.Objects})
	})
	mux.HandleFunc("POST /v1/design-docs/apply-batch", designBatchHandler(applyOne, logApproval, batchPlan))
	mux.HandleFunc("POST /v1/design-docs/apply", func(w http.ResponseWriter, r *http.Request) {
		var req designApplyRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		code, out := applyOne(r, req)
		writeJSON(w, code, out)
	})
	// 生命周期面：停用 / 恢复 / 物理删除。闸门与 apply 同源（写面门控、fieldManager、乐观锁 baseSha），
	// 删除另加 confirm=true 二次确认闸——可写用户确认后直接物理删除并记审计，不设审批环节。
	lifecycleOne := func(r *http.Request, req designLifecycleRequest) (int, map[string]any) {
		if designDocs == nil {
			return http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"}
		}
		action := strings.TrimSpace(req.Action)
		if !docrepo.LifecycleAction(action) {
			return http.StatusBadRequest, map[string]any{"error": "action 须为 disable | enable | delete | reference | active"}
		}
		if req.Repo == "" || req.Path == "" {
			return http.StatusBadRequest, map[string]any{"error": "repo 与 path 必填"}
		}
		if !designDocs.WriteEnabled() {
			return http.StatusMethodNotAllowed, map[string]any{"error": "设计文档写面未开启（引擎未装配——--design-repo 需随 --allow-apply）"}
		}
		writer, ok := designDocs.(designLifecycle)
		if !ok {
			return http.StatusMethodNotAllowed, map[string]any{"error": "设计文档面不支持停用/恢复/删除"}
		}
		if req.BaseSha == "" {
			return http.StatusBadRequest, map[string]any{"error": "缺 baseSha——停用/恢复/删除须携带打开时读到的 HEAD sha"}
		}
		resource := docrepo.ObjectKey(req.Repo, req.Path)
		var refs designDocReferences
		withReferences := func(out map[string]any) map[string]any {
			if action == docrepo.ActionDelete {
				out["references"] = refs.Documents
				out["objectReferences"] = refs.Objects
			}
			return out
		}
		if action == docrepo.ActionDelete {
			refs = collectDesignDocReferences(r.Context(), designDocs, objects, sch, req.Repo, req.Path)
		}
		if action == docrepo.ActionDelete && !req.DryRun && !req.Confirm {
			// 未确认=409 携 needsConfirm，零副作用；调用方据此弹二次确认后带 confirm=true 重发。
			return http.StatusConflict, withReferences(map[string]any{
				"error": "物理删除不可恢复（正文与元数据侧车一并移除）——请二次确认", "needsConfirm": true, "resource": resource,
			})
		}
		if action == docrepo.ActionDelete && !req.DryRun && !req.Force && len(refs.Documents)+len(refs.Objects) > 0 {
			// 仍有对象或文档指向它：先清理引用再删，或显式 force 担责。
			return http.StatusConflict, withReferences(map[string]any{
				"error":      fmt.Sprintf("仍有 %d 篇文档、%d 个对象引用该文档，请先更新引用后再删除；确认忽略时携带 force=true", len(refs.Documents), len(refs.Objects)),
				"needsForce": true, "resource": resource,
			})
		}
		prov := docrepo.Provenance{TriggerRun: req.TriggerRun, TriggerEvent: req.TriggerEvent, TriggerIssue: req.TriggerIssue}
		if err := prov.Validate(); err != nil {
			return http.StatusBadRequest, map[string]any{"error": "触发源 provenance 形态非法: " + err.Error()}
		}
		res, err := writer.Lifecycle(r.Context(), action, docrepo.LifecycleRequest{
			Repo: req.Repo, Path: req.Path, BaseSha: req.BaseSha, FieldManager: req.FieldManager, ReasonRef: req.ReasonRef,
			DryRun: req.DryRun, Subject: subjectFrom(r, req.Subject), Provenance: prov,
		})
		if err != nil {
			return designDocError(err)
		}
		// 文档已物理移除：在途草稿不再有落点，随删除一并丢弃（dry-run 不清稿）。
		if action == docrepo.ActionDelete && !req.DryRun && res.Action == docrepo.ActionDelete && drafts != nil {
			kind, scope, name := draftDocKey(req.Repo, req.Path)
			_ = drafts.Delete(kind, scope, name)
		}
		out := designApplyResult(res)
		out["resource"] = resource
		out["dryRun"] = req.DryRun
		out["sidecar"] = res.Sidecar
		if res.DocStatus != "" {
			out["docStatus"] = res.DocStatus
		}
		if action == docrepo.ActionDelete && req.Force && len(refs.Documents)+len(refs.Objects) > 0 {
			out["forced"] = true
		}
		return http.StatusOK, withReferences(out)
	}
	mux.HandleFunc("POST /v1/design-docs/lifecycle", func(w http.ResponseWriter, r *http.Request) {
		var req designLifecycleRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		code, out := lifecycleOne(r, req)
		writeJSON(w, code, out)
	})
	// DELETE /v1/design-docs/{repo}/{path}：物理删除的 REST 形态（与 lifecycle action=delete 同一闸）。
	// 基线与确认可走查询串（部分代理会丢弃 DELETE 请求体）；请求体在位时以请求体为准、查询串补缺。
	mux.HandleFunc("DELETE /v1/design-docs/{repo}/{path...}", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		req := designLifecycleRequest{Action: docrepo.ActionDelete, Repo: r.PathValue("repo"), Path: r.PathValue("path"),
			BaseSha: q.Get("baseSha"), Confirm: q.Get("confirm") == "true", Force: q.Get("force") == "true", FieldManager: q.Get("fieldManager"),
			ReasonRef: q.Get("reasonRef"), DryRun: q.Get("dryRun") == "true"}
		if r.ContentLength > 0 {
			var body designLifecycleRequest
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
				return
			}
			if body.BaseSha == "" {
				body.BaseSha = req.BaseSha
			}
			if !body.Confirm {
				body.Confirm = req.Confirm
			}
			if body.FieldManager == "" {
				body.FieldManager = req.FieldManager
			}
			if body.ReasonRef == "" {
				body.ReasonRef = req.ReasonRef
			}
			if !body.DryRun {
				body.DryRun = req.DryRun
			}
			if !body.Force {
				body.Force = req.Force
			}
			body.Action, body.Repo, body.Path = docrepo.ActionDelete, req.Repo, req.Path
			req = body
		}
		code, out := lifecycleOne(r, req)
		writeJSON(w, code, out)
	})
}
