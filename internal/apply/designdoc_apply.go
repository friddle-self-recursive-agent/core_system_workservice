// designdoc_apply.go —— DesignDoc 草稿 apply 路由（issue #350）：读面认的 kind apply 面必认。
//
// 形态根因：DesignDoc 是设计仓草稿形态（docrepo.DraftKind，draft.Store 键 scope=仓、name=路径），
// 读面（design-docs 面/contextidx/docrepo）全认它，但 scheme kind/docType 注册表都没有它——
// 审批中心 console:approve / lessongap 提案链走通用 /v1/apply fromDraft → 引擎 admit ①
// scheme 准入 Lookup("DesignDoc") 直接 denied（apply_log 实证 `console:approve|denied|
// scheme: kind "DesignDoc" not registered`），judge 规则补全提案全部写入失败。
//
// 修法=路由不入库：DesignDoc 草稿不入 docs DB，apply 面收敛到 docrepo 同一写路径
// （白名单→lint→乐观锁→权限→git commit，docrepo.Apply 自带闸门与 apply_log/SystemChannel），
// 与 /v1/design-docs/apply 零第二写路径。真野 kind 仍被 admit 野对象闸拒绝（语义保持）。
//
// 装配：复用 engine.DesignDocs（*docrepo.Set 满足 DesignDocApplier）；缺席/能力不足=
// 拒绝并给出去路（设计文档面未装配）。
package apply

import (
	"context"
	"fmt"

	"log"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
)

// DesignDocApplier 设计文档草稿写入面（*docrepo.Set 满足——与 apiserver.DesignDocs 读写
// 子集同源同轮；接口化便于测试注入假面）。
type DesignDocApplier interface {
	// Read HEAD 读面（BaseSha 权威来源；ErrNotFound=新文件，BaseSha=""=预期创建）。
	Read(repo, path string) (*docrepo.Doc, error)
	// Apply 设计文档写路径三检查 → git commit（docrepo.ApplyRequest 全语义照透）。
	Apply(ctx context.Context, req docrepo.ApplyRequest) (*docrepo.Result, error)
}

// designDocApplier 设计文档写入面能力解析（e.DesignDocs 类型断言——零新装配点；
// 装配了 --design-repo 即有，缺席=拒绝并给出去路）。
func (e *Engine) designDocApplier() (DesignDocApplier, error) {
	if da, ok := e.DesignDocs.(DesignDocApplier); ok && da != nil {
		return da, nil
	}
	return nil, fmt.Errorf("%w: 设计文档面未装配（cored 缺 --design-repo）——DesignDoc 草稿只落设计仓，请经 /v1/design-docs/apply 或装配后重试", ErrNotRegistered)
}

// applyDesignDocDraft DesignDoc 草稿 → 设计仓 git（不进 docs DB、不过 admit 的
// kind/spec 闸——docrepo.Apply 自带白名单/lint/乐观锁/权限四闸与 apply_log 审计行，
// 拒绝路径审计形态与对象写面同口径 denied）。成功=同源锚自动收敛 + 清稿（与对象稿同口径，
// rule 6「apply 后清空」）；dry-run 零副作用不清稿。
func (e *Engine) applyDesignDocDraft(ctx context.Context, objKey string, d *draft.Draft, opt Options) (*Result, error) {
	da, err := e.designDocApplier()
	if err != nil {
		return nil, err
	}
	// 触发元数据 labels 形态校验（#336 同闸：坏形态如实拒绝，不旁路）。
	if err := ValidateTriggerLabels(opt.TriggerLabels); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTriggerLabelInvalid, err)
	}
	// 乐观锁基准：HEAD 现存 sha（缺席=新文件 ""=预期创建——docrepo.Apply 口径）。
	baseSha := ""
	if doc, rerr := da.Read(d.Scope, d.Name); rerr == nil {
		baseSha = doc.Sha
	} // 其余读错误不提前翻车：Apply 侧 headFile 重读兜底（ErrNoRepo/ErrGit 照实上报）
	// #335 触发源三元组：草稿正文 provenance 注释头自动补齐（与 design-docs apply 端点同轮）。
	prov := (docrepo.Provenance{}).FillMissing(docrepo.ExtractCommentProvenance(string(d.Content)))
	res, err := da.Apply(ctx, docrepo.ApplyRequest{
		Repo: d.Scope, Path: d.Name, BaseSha: baseSha, Content: d.Content,
		FieldManager: opt.FieldManager, ReasonRef: opt.ReasonRef,
		DryRun: opt.DryRun, Subject: opt.Subject, Provenance: prov,
	})
	if err != nil {
		return nil, err // 拒绝/冲突路径不清稿：稿仍在（与对象稿同语义）
	}
	if opt.DryRun {
		return &Result{Action: "dry-run", Warning: taskRefWarning(d.Kind, d.Content), TriggerLabels: opt.TriggerLabels}, nil
	}
	if res.Action != "noop" && res.Action != "dry-run" && e.Repo != nil {
		reportCtx := report.WithWriteAccess(ctx)
		if _, derr := report.RecordDiff(reportCtx, e.Repo, report.DiffInput{
			Repo: d.Scope, Path: d.Name, Action: res.Action,
			FromSha: res.PreviousSha, ToSha: res.Sha,
			Old: res.PreviousContent, New: res.NewContent,
			ReasonRef: opt.ReasonRef, Source: opt.FieldManager,
		}); derr != nil {
			log.Printf("apply: DiffReport 记录失败 %s/%s: %v", d.Scope, d.Name, derr)
		}
	}
	// 同源锚自动收敛：kept 稿成功写入后，同 anchor 其余未终态稿一律标 stale（作废失败如实上报且稿保留，重试幂等）。
	if _, _, serr := e.Drafts.Supersede(d.AnchorKey(), d.Kind, d.Scope, d.Name,
		opt.FieldManager, "apply:"+objKey); serr != nil {
		return nil, fmt.Errorf("apply: 写入成功（%s）但同 anchor 自动作废失败: %w", res.Action, serr)
	}
	// rule 6「apply 后清空」：create/update/noop 都算 apply 已确认。清稿失败=写入成功但缓存脏，如实上报。
	if err := e.Drafts.Delete(d.Kind, d.Scope, d.Name); err != nil {
		return nil, fmt.Errorf("apply: 写入成功（%s）但清稿失败: %w", res.Action, err)
	}
	plan := res.ChangePlan
	return &Result{ChangePlan: plan, RV: 0, Action: res.Action, Event: res.Event, TriggerLabels: opt.TriggerLabels}, nil
}
