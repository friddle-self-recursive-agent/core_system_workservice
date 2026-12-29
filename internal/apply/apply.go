// Package apply 文档面唯一写路径（core_system/concepts/apply.md）：
// scheme 准入（kind 注册 + spec 结构校验）→ 权限系统准入 → repository.Write（乐观锁/幂等，事务边界在存储串行队列）
// → SystemChannel 事件必发（noop/无差异不发，防自我唤醒）。
// 设计依据：concepts/apply.md §1/§3/§6、concepts/revision.md、instance 仓 runtime/ops-log.md。
package apply

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheduler"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/yamldoc"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 拒绝哨兵（读面/桥按此映射状态码；存储层哨兵原样透传）。
var (
	// ErrNoFieldManager 无主写入拒绝（apply.md rule 2：任何文档写入必须携带 fieldManager）。
	ErrNoFieldManager = errors.New("apply: 写入必须携带 fieldManager（无主写入拒绝）")
	// ErrNotRegistered 野对象拒绝：kind 未在 Scheme 注册（concepts/core.md 闸门）。
	ErrNotRegistered = errors.New("apply: kind 未注册（野对象拒绝）")
	// ErrDenied 权限系统准入拒绝（Permission Check / HardRules）。
	ErrDenied = errors.New("apply: 权限准入拒绝")
	// ErrObject 对象键不全（kind/scope/name 缺项）。
	ErrObject = errors.New("apply: 对象键不全（需 kind、scope、name）")
	// ErrSpecInvalid spec 结构准入拒绝：对象文档 spec 区未过该 kind 注册声明
	// （scheme.yaml 机读子集；R-TYPE 有规则即有 checker，checker 在 scheme 包）。
	ErrSpecInvalid = errors.New("apply: spec 结构未过准入（kind 注册声明校验拒绝）")
)

// Options Apply 选项（concepts/apply.md §3）。
var ErrDraftChanged = errors.New("apply: 草稿已变更，请重新读取")

type Options struct {
	PreviewWorks           []*repository.Object `json:"-" yaml:"-"`
	ExpectedDraftUpdatedAt string
	DryRun                 bool   // 零副作用 + 与实际执行一致的准入判定（v1 计划=准入+现版本，语义 diff 归 LLM，A33）
	Force                  bool   // 预留：跳过待审区直达（跨系统提案场景；v1 未接线）
	FieldManager           string // 必填（rule 2）
	ReasonRef              string // 指向 DriftReport/Event/工单（审计回链）
	// Subject 请求级主体（v0.9，permission.md §3）：HTTP 写面按请求解析携带（subject 字段/X-Core-Subject），
	// 指针非 nil 即按请求判定——空主体照判（无 role 落点 → 拒绝，匿名请求不享受 fallback）；
	// nil=引擎缺省 fallback（e.Subject 进程级本地信任：程序化调用如 bootstrap/工作流自写）。
	Subject *permission.Subject
	// DesignAck design 先行闸确认词（issue #277 三批②）：true=人已确认（tunable designAck
	// 同形态），对象 spec.designRef 缺席也放行。仅 HTTP 写面判定（Subject 非 nil）生效。
	DesignAck bool
	// TriggerLabels #336 结构化触发元数据 labels（core/trigger-run / trigger-event /
	// trigger-issue / trigger-kind / lesson-repeat）：经校验后写入对象 metadata.labels
	// 并随 reasonRef 落 apply_log 留痕。
	TriggerLabels map[string]string
	// AutoValidate 入库后自动 validate 开关（2026-12-17 用户令——autovalidate.go）：
	// 非 nil=请求级覆盖（chat/页面开关接口——chat 会话可开关这个）；nil=scheme 配置面缺省
	// （runtime.apply.autoValidate，缺省 true）。语义=有 validate 定义的 kind 入库后默认
	// 跑一次内置 validate 工具并把报告落 Proposal（chat/agent session 同路径）。
	AutoValidate *bool
}

// ObjectPolicy optionally enforces a subject-dependent domain rule on a write
// after structure/semantics admission (for example the cross-system assistance
// permission gate). Rejections use ErrSpecInvalid semantics and are audited.
type ObjectPolicy func(permission.Subject, *repository.Object) error

// Result 一次 Apply 的结果。
type Result struct {
	ChangePlan    string
	RV            int64             // 入库后 resourceVersion（noop=现版本；dry-run=现版本，缺席=0）
	Action        string            // create | update | noop；dry-run 恒为 "dry-run"
	Event         *eventbus.Event   // SystemChannel 回执（noop/dry-run 无差异=nil，apply.md §3）
	Warning       string            // 非阻断写面警告（Task 关联锚全空）——入库照常，回执携带（#144）
	TriggerLabels map[string]string // #336 生效的结构化触发元数据标签（缺席=nil）
	SchemeUpdated bool
}

// Engine 写路径引擎。文档面写入的唯一编排点——任何写端点都收敛到这里。
type Engine struct {
	Sch  *scheme.Scheme
	Repo repository.Repository
	Perm *permission.System
	Bus  *eventbus.Bus
	// Ops ops DB（拒绝路径审计：denied 行；ok/noop/conflict 行由 repository 双写钩子落）。
	// nil=拒绝不落审计（不推荐：审计可追溯依赖此表，ops-log.md §2）。
	Ops opslog.Store
	// Subject 缺省写入主体（权限判定 fallback 输入）。v0.9 请求级主体落地后：
	// HTTP 写面一律按请求解析（Options.Subject 非 nil 即请求级，不再读本字段）；
	// 本字段退化为程序化调用的缺省 fallback（cored 本地信任面=显式开启时持 DefaultAdmin）。
	Subject permission.Subject
	// Drafts 草稿缓存（apply.md §1 编辑与发布分离）。nil=无草稿面（只读部署不受影响）；
	// 配置后 ApplyDraft 从缓存取稿走同一三步闸门，成功入库即清稿。
	Drafts *draft.Store
	// SpecSemantics kind→声明语义校验器（2026-11-28 用户令「apply 文档的时候 validate scheme
	// 了吗？没有就实现下」——准入闸 ③b：结构准入过≠声明可用，跨字段一致性在此闸）。注册制
	// （装配层 SetSpecSemantics 注入；缺席 kind=既有行为面零翻转——纯结构口径不变）。
	SpecSemantics   map[string]func(raw []byte) error
	PreviewWorkflow func([]byte, []*repository.Object) error
	ExpandWorkflow  func([]byte, string, string, func(string, string, int64) ([]byte, error)) ([]byte, error)
	specSemanticsMu sync.RWMutex
	chatModeWrites  sync.Mutex
	// RequiresResolver connectOps 依赖在册解析（装配层注入；nil=未知→只提示不阻塞）。
	// 返回 (满足, 缺口说明)：name 已归一为 github.com/<owner>/<repo>，op 可为空（整个连接器）。
	RequiresResolver func(name, op string) (bool, string)
	// SecretResolve auth 型依赖探活解析面（#406——secretstore.Resolve 同形；装配层注入；
	// nil=未知→auth 依赖只提示不阻塞）。
	SecretResolve func(source string) (string, error)
	// SupplyChainResolver #418 workflow spec.supplyChain 在账判定（组件+pin——装配层接
	// market 索引缓存/安装登记表；nil=未知→只提示不阻塞，形态校验仍是权威闸）。
	SupplyChainResolver func(component, pin string) (bool, string)
	// ExecutorRefLookup #418 节点 executor ref 形态在册判定（供给端组件对象读面；nil=未知→
	// fail-closed 提示不阻塞——ref 解析器缺席按形态校验放行，命中判定留给装配面）。
	ExecutorRefLookup func(ref string) (bool, string)
	// DesignDocs design 先行闸读面（issue #277 三批②——internal/apply/designfirst.go）：
	// kind∈{Workflow,Scheme} 的 HTTP 写对象须 spec.designRef 在册且指向设计仓现存文档，
	// 缺席=409 design-first（Options.DesignAck=true 确认重放；tunable designAck 同形态）。
	// nil=闸缺席零翻转。
	DesignDocs DesignLister
	// draftLocks 同 anchor 草稿 apply 串行闸（req-proposal-discuss-and-reapply）：stale 检查 →
	// 入库 → 自动作废必须原子，防两个不同对象同 anchor 的 ApplyDraft 同时通过 stale 检查双落。
	draftLocks    sync.Map // anchor string -> *sync.Mutex
	schemeRefresh sync.Mutex
	// ObjectPolicy optional subject-dependent write policy (nil = no extra rule).
	ObjectPolicy ObjectPolicy
}

// lockDraftAnchor 取同源锚互斥（进程内单写者；anchor 空=不锁）。返回解锁函数。
func (e *Engine) lockDraftAnchor(anchor string) func() {
	anchor = strings.TrimSpace(anchor)
	if anchor == "" {
		return func() {}
	}
	v, _ := e.draftLocks.LoadOrStore(anchor, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// SetSpecSemantics 注册 kind 域语义校验器（幂等覆盖；fn=nil=注销该 kind——装配序解耦，
// 启动后注入）。
func (e *Engine) SetSpecSemantics(kind string, fn func(raw []byte) error) {
	e.specSemanticsMu.Lock()
	defer e.specSemanticsMu.Unlock()
	if e.SpecSemantics == nil {
		e.SpecSemantics = map[string]func([]byte) error{}
	}
	if fn == nil {
		delete(e.SpecSemantics, kind)
		return
	}
	e.SpecSemantics[kind] = fn
}

// taskRefWarning Task 写面关联锚警告（#144）：sourceRef/ownerRefs/touches 全空=回执携带警告，
// 不拦写入（写面警告不拦）。其它 kind / 解析失败=无警告（读面宽松，不在写路径放大形变）。
func taskRefWarning(kind string, content []byte) string {
	if kind != schemelib.KindTask {
		return ""
	}
	spec, _, ok := scheduler.Parse(content)
	if !ok || spec.HasRefs() {
		return ""
	}
	return "任务未声明 sourceRef/ownerRefs/touches——详情页「相关」区将显示空态；建议补上关联锚（不阻断提交）"
}

// prepareTriggerMetadata #336 触发元数据前置处理：校验 Options.TriggerLabels 并并入对象
// metadata.labels；再提取校验正文所携触发标签；最终合并成 reasonRef 回链形态落 apply_log。
func prepareTriggerMetadata(o *repository.Object, opt Options) (*repository.Object, Options, map[string]string, error) {
	if err := ValidateTriggerLabels(opt.TriggerLabels); err != nil {
		return nil, opt, nil, err
	}
	obj := *o
	if len(opt.TriggerLabels) > 0 {
		merged, err := MergeTriggerLabelsIntoContent(obj.Content, opt.TriggerLabels)
		if err != nil {
			return nil, opt, nil, err
		}
		obj.Content = merged
	}
	fromContent, err := ExtractTriggerLabels(obj.Content)
	if err != nil {
		return nil, opt, nil, err
	}
	combined := mergeTriggerMaps(fromContent, opt.TriggerLabels)
	if len(combined) > 0 {
		opt.ReasonRef = FormatTriggerReasonRef(opt.ReasonRef, combined)
	}
	return &obj, opt, combined, nil
}

// finishWithWarning 入库收尾 + 非阻断写面警告（Apply / ApplyDraft 同一口径）。
func (e *Engine) finishWithWarning(ctx context.Context, objKey string, rv int64, action string, o *repository.Object, triggerLabels map[string]string, schemeUpdated bool) (*Result, error) {
	res, err := e.finish(objKey, rv, action, o.Content, ctx.Value(changePlanKey{}) != nil)
	if err != nil {
		return nil, err
	}
	res.Warning = taskRefWarning(o.Kind, o.Content)
	res.TriggerLabels = triggerLabels
	res.SchemeUpdated = schemeUpdated
	return res, nil
}

// Apply 执行写路径三步闸门。幂等：同内容重入 no-op，不产生提交、不发事件。
func (e *Engine) Apply(ctx context.Context, o *repository.Object, opt Options) (*Result, error) {
	if o != nil && (o.Kind == schemelib.KindDeliveryLease || o.Kind == schemelib.KindChangePlan) {
		return nil, fmt.Errorf("ChangePlan 由内置变更引擎维护")
	}
	if opt.FieldManager == "" {
		return nil, ErrNoFieldManager
	}
	if o == nil || o.Kind == "" || o.Name == "" || o.Scope == "" {
		return nil, ErrObject
	}
	if o.Kind == schemelib.KindChatMode && !opt.DryRun {
		e.chatModeWrites.Lock()
		defer e.chatModeWrites.Unlock()
	}
	objKey := fmt.Sprintf("%s/%s/%s", o.Kind, o.Scope, o.Name)

	o, opt, trigLabels, err := prepareTriggerMetadata(o, opt)
	if err != nil {
		return nil, err
	}

	if err := e.protectSystem(ctx, o); err != nil {
		return nil, err
	}
	if err := e.admit(ctx, objKey, o, opt); err != nil {
		return nil, err
	}

	// ③ dry-run：零副作用（不发事件、不落审计），返回与实际执行一致的准入结论 + 现版本。
	// 语义 diff 计划（哪里变了/是否冲突/合并提案）= LLM 语义活（A33），v1 不做字段级合并。
	if opt.DryRun {
		cur, err := e.Repo.Get(ctx, o.Kind, o.Scope, o.Name)
		if err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				return &Result{RV: 0, Action: "dry-run", Warning: taskRefWarning(o.Kind, o.Content), TriggerLabels: trigLabels}, nil // 将创建
			}
			return nil, err
		}
		if o.CreateOnly {
			return nil, repository.ErrAlreadyExists
		}
		return &Result{RV: cur.ResourceVersion, Action: "dry-run", Warning: taskRefWarning(o.Kind, o.Content), TriggerLabels: trigLabels}, nil
	}

	// ④ 乐观锁入库（串行队列=事务边界；幂等去 rv 规范比对在存储层）。
	rv, action, err := e.Repo.Write(ctx, o, opt.FieldManager, opt.ReasonRef)
	if err != nil {
		// conflict 审计行由 repository 落（它持有现库版本）；其余错误透传。
		return nil, err
	}
	res, ferr := e.finishWithWarning(ctx, objKey, rv, action, o, trigLabels, e.refreshScheme(ctx, o, action))
	if ferr != nil {
		return nil, ferr
	}
	// ⑤ 入库后自动 validate（2026-12-17 用户令——autovalidate.go）：有 validate 定义的 kind
	// 默认一跑内置 validate 工具，报告落 Proposal（chat/agent session 同路径；失败不阻断原对象）。

	e.AutoValidateAfterApply(ctx, o, rv, action, opt)
	// ⑥ 人机协同透传（human-collab.md §3 规则 1——一事实一事件一通知）：AgentAuthReq 提交
	// 自产 ApprovalNeeded（source=authreq，dedup=authreq:<obj>——声明面 672c9580），
	// 送达 grantee/角色持有者。noop 不产（无状态变化）。
	e.emitAuthReqSubmitted(o, action)
	return res, nil
}

// ApplyDraft 稿→面入库（apply.md §1「人确定后调用 apply 命令」）：取草稿差异走同一三步闸门，
// 以草稿 BaseRV 为乐观锁期望值——文档面前移则 Conflict（草稿保留，后写者重读后重整草稿）；
// 成功（create|update|noop）即清稿（rule 6「apply 后清空」）；无草稿 → draft.ErrNoDraft。
func (e *Engine) ApplyDraft(ctx context.Context, kind, scope, name string, opt Options) (*Result, error) {
	if kind == schemelib.KindDeliveryLease || kind == schemelib.KindChangePlan {
		return nil, fmt.Errorf("ChangePlan 由内置变更引擎维护")
	}
	if opt.FieldManager == "" {
		return nil, ErrNoFieldManager
	}
	if kind == "" || scope == "" || name == "" {
		return nil, ErrObject
	}
	if e.Drafts == nil {
		return nil, draft.ErrNoStore
	}
	if kind == schemelib.KindChatMode && !opt.DryRun {
		e.chatModeWrites.Lock()
		defer e.chatModeWrites.Unlock()
	}
	d, err := e.Drafts.Get(kind, scope, name)
	if err != nil {
		return nil, err // ErrNoDraft 原样透传（读面映射 404）
	}
	// 同 anchor 串行（req-proposal-discuss-and-reapply）：stale 检查→入库→自动作废在同一
	// 锚锁内，两个不同对象同 anchor 的 ApplyDraft 不会同时通过 stale 检查双落。锁后重读：
	// 等锁期间同源 kept 稿可能已把本稿作废/清稿。
	unlock := e.lockDraftAnchor(d.AnchorKey())
	defer unlock()
	if d, err = e.Drafts.Get(kind, scope, name); err != nil {
		return nil, err
	}
	// 同源锚收敛硬约束（req-proposal-discuss-and-reapply）：已作废稿不可再 apply——防旧稿
	// 覆盖新稿/同源重复落地；稿物理保留（审计可查），需重新编辑或显式 supersede 激活。
	if opt.ExpectedDraftUpdatedAt != "" && d.UpdatedAt.UTC().Format(time.RFC3339Nano) != opt.ExpectedDraftUpdatedAt {
		return nil, ErrDraftChanged
	}
	// A saved chat draft may still be linked by an old approval card.
	if d.SessionOnly() {
		switch opt.FieldManager {
		case "console:approve", "console:reject", "workflow:approve", "workflow:reject":
			return nil, fmt.Errorf("%w: 会话草稿未提交审批", ErrDraftChanged)
		}
	}
	if d.Stale() {
		return nil, fmt.Errorf("%w: 保留稿=%s", draft.ErrSuperseded, d.SupersededBy)
	}
	objKey := fmt.Sprintf("%s/%s/%s", kind, scope, name)
	// issue #350：DesignDoc 草稿路由设计仓（读面认的 kind apply 面必认）——设计仓文档
	// 不入 docs DB，收敛到 docrepo 同一写路径（designdoc_apply.go），不经 admit 的
	// kind/spec 闸（docrepo.Apply 自带白名单/lint/乐观锁/权限四闸）。真野 kind 仍被
	// admit 野对象闸拒绝，语义保持。
	if kind == docrepo.DraftKind {
		return e.applyDesignDocDraft(ctx, objKey, d, opt)
	}
	// 稿即写者输入：内容=草稿正文，期望版本=写入所基于的文档面版本。
	o := &repository.Object{Kind: kind, Scope: scope, Name: name, ResourceVersion: d.BaseRV, Content: d.Content}

	// A proposal decision must also transition a submitted draft. Do not
	// change generic drafts, where approval just publishes the edited content.
	if kind == schemelib.KindProposal && opt.ReasonRef == opt.FieldManager+":"+name && (opt.FieldManager == "console:approve" || opt.FieldManager == "console:reject") {
		want := "approved"
		if opt.FieldManager == "console:reject" {
			want = "rejected"
		}
		updated, ok := yamldoc.FlipSpecStatus(o.Content, "submitted", want)
		if !ok {
			return nil, fmt.Errorf("%w: 请核对草稿的 spec.status，只有 submitted 可以判定", ErrDraftChanged)
		}
		o.Content = updated
	}

	o, opt, trigLabels, err := prepareTriggerMetadata(o, opt)
	if err != nil {
		return nil, err
	}

	if err := e.protectSystem(ctx, o); err != nil {
		return nil, err
	}
	if err := e.admit(ctx, objKey, o, opt); err != nil {
		return nil, err // 拒绝路径不清稿：稿仍在，改正后再落
	}
	if opt.DryRun {
		// 零副作用：不清稿、不入库，返回与实际执行一致的准入结论 + 现版本。
		cur, err := e.Repo.Get(ctx, kind, scope, name)
		if err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				return &Result{RV: 0, Action: "dry-run", Warning: taskRefWarning(o.Kind, o.Content), TriggerLabels: trigLabels}, nil // 将创建
			}
			return nil, err
		}
		return &Result{RV: cur.ResourceVersion, Action: "dry-run", Warning: taskRefWarning(o.Kind, o.Content), TriggerLabels: trigLabels}, nil
	}

	rv, action, err := e.Repo.Write(ctx, o, opt.FieldManager, opt.ReasonRef)
	if err != nil {
		return nil, err // Conflict：草稿保留（乐观锁语义，apply.md §3「后写者重读」）
	}
	schemeUpdated := e.refreshScheme(ctx, o, action)
	// 同源锚自动收敛（req-proposal-discuss-and-reapply）：kept 稿成功入库后，同 anchor 其余
	// 未终态稿一律标 stale——同源多稿只可能一份生效，不依赖 UI 先调 supersede。先作废后清稿：
	// 作废失败如实上报且 kept 稿保留，重试幂等（入库 noop→再收敛→清稿），不静默留活旧稿。
	if _, _, serr := e.Drafts.Supersede(d.AnchorKey(), kind, scope, name,
		opt.FieldManager, "apply:"+objKey); serr != nil {
		return nil, fmt.Errorf("apply: 入库成功（rv=%d action=%s）但同 anchor 自动作废失败: %w", rv, action, serr)
	}
	// rule 6「apply 后清空」：create/update/noop 都算 apply 已确认（noop=稿与面一致，
	// 空差异无操作不入库不发事件，但稿已被确认消费）。清稿失败=入库成功但缓存脏，如实上报。
	if err := e.Drafts.Delete(kind, scope, name); err != nil {
		return nil, fmt.Errorf("apply: 入库成功（rv=%d action=%s）但清稿失败: %w", rv, action, err)
	}
	res, ferr := e.finishWithWarning(ctx, objKey, rv, action, o, trigLabels, schemeUpdated)
	if ferr != nil {
		return nil, ferr
	}
	// ⑤ 入库后自动 validate（autovalidate.go——与 Apply 同口径）。

	e.AutoValidateAfterApply(ctx, o, rv, action, opt)
	// ⑥ 人机协同透传（human-collab.md §3）：AgentAuthReq 提交自产 ApprovalNeeded（同 Apply）。
	e.emitAuthReqSubmitted(o, action)
	return res, nil
}

func (e *Engine) refreshScheme(ctx context.Context, o *repository.Object, action string) bool {
	if o.Kind != schemelib.KindScheme || action == "noop" || e.Sch == nil || !e.Sch.IsActiveObject(o.Scope, o.Name) {
		return false
	}
	e.schemeRefresh.Lock()
	defer e.schemeRefresh.Unlock()
	committed, err := e.Repo.Get(context.WithoutCancel(ctx), o.Kind, o.Scope, o.Name)
	if err != nil {
		return false
	}
	if next, err := scheme.Load(committed.Content); err == nil {
		e.Sch.Replace(next)
		return true
	}
	return false
}

// admit 写路径前置闸门（① scheme 准入 ② 权限准入）；拒绝路径落 denied 审计行。
// Apply 与 ApplyDraft 共用同一条闸门——草稿不旁路 scheme/权限（apply.md：准入是写路径的一环）。
// 主体解析：Options.Subject 非 nil=请求级主体（空主体照判，匿名不享受 fallback）；
// nil=引擎缺省 fallback（e.Subject 进程级本地信任，程序化调用）。
func (e *Engine) admit(ctx context.Context, objKey string, o *repository.Object, opt Options) error {
	if o.Kind == "Judge" || o.Kind == schemelib.KindReport {
		return fmt.Errorf("%w: 节点运行文档仅可由工作流引擎提交", ErrObject)
	}
	if repository.ScopedRuntimeObject(o.Kind, o.Scope) && !repository.DocumentAllowed(ctx, o.Scope, "write") {
		return ErrDenied
	}
	sub := e.Subject
	if opt.Subject != nil {
		sub = *opt.Subject // 请求级主体：非 nil 即按请求判定（空主体照判，匿名不享受 fallback）
	}
	// ① Scheme 准入：野对象拒绝（concepts/core.md：未注册 kind 不入库）。
	if e.Sch == nil {
		return fmt.Errorf("%w: scheme 注册表未配置", ErrNotRegistered)
	}
	k, err := e.Sch.Lookup(o.Kind)
	if err != nil {
		e.audit(opt, objKey, 0, "denied", err.Error(), sub)
		return fmt.Errorf("%w: %v", ErrNotRegistered, err)
	}

	// ② 权限系统准入（apply.md：准入是写路径的一环；A44 硬规则代码级不可放宽）。
	// 权限只来自文档面 Role/Group 对象（permission.System 装载面）；主体断言本身不授权。
	if e.Perm == nil {
		return fmt.Errorf("%w: 权限系统未配置", ErrDenied)
	}
	if err := e.Perm.Check(sub, o.Scope, "write", permission.ByRole); err != nil {
		e.audit(opt, objKey, 0, "denied", err.Error(), sub)
		e.emitApprovalNeeded(o.Kind, objKey, opt) // 人审档拒绝：自产 ApprovalNeeded（拒绝结论不变，事件是通知）
		return fmt.Errorf("%w: %v", ErrDenied, err)
	}
	if err := permission.HardRules(objKey, "write"); err != nil {
		e.audit(opt, objKey, 0, "denied", err.Error(), sub)
		return fmt.Errorf("%w: %v", ErrDenied, err)
	}

	// ③ spec 结构准入（v0.14）：对象文档 spec 区须过该 kind 注册声明（scheme.yaml 机读子集；
	// R-TYPE：声明即规则，checker 在 scheme 包 ValidateDoc）。dry-run 与实际执行同闸门（准入结论一致）；
	// 准入先于幂等比对——坏内容即使与库内现存一致也拒绝（现存对象由声明校验器验证全合规）。
	// 解析失败不在此判（存储层 ErrContent 管辖）。⑬E 收口：坏对象从授权面兜底升为写入口拦截。
	if o.Kind == schemelib.KindWorkflow && e.ExpandWorkflow != nil {
		expanded, err := e.ExpandWorkflow(o.Content, o.Scope, o.Name, func(scope, name string, rv int64) ([]byte, error) {
			if e.Perm.Check(sub, scope, "read", permission.ByRole) != nil || permission.HardRules("Workflow/"+scope+"/"+name, "read") != nil {
				return nil, ErrDenied
			}
			src, err := e.Repo.Get(ctx, schemelib.KindWorkflow, scope, name)
			if err != nil || src == nil || src.ResourceVersion != rv {
				return nil, fmt.Errorf("nodeRef source unavailable or revision changed")
			}
			return src.Content, nil
		})
		if err != nil {
			e.audit(opt, objKey, 0, "denied", err.Error(), sub)
			return fmt.Errorf("%w: %v", ErrSpecInvalid, err)
		}
		o.Content = expanded
	}
	if err := scheme.ValidateDoc(k, o.Content); err != nil {
		e.audit(opt, objKey, 0, "denied", err.Error(), sub)
		return fmt.Errorf("%w: %v", ErrSpecInvalid, err)
	}
	// ③b 声明语义准入（2026-11-28 用户令——结构过≠声明可用：Workflow phases/transitions/
	// nodes/entryPoints/triggers 五面一致性；run#127 卡 triggered 实证缺口）。校验器注册制
	// （装配层注入——apply 不感知域语义）；拒绝形态与 ③ 同类 ErrSpecInvalid（400 直达作者）。
	e.specSemanticsMu.RLock()
	vf := e.SpecSemantics[o.Kind]
	// A preview can resolve approved siblings from the same lifecycle plan. Real
	// writes always resolve through the committed repository.
	if opt.DryRun && o.Kind == schemelib.KindWorkflow && len(opt.PreviewWorks) > 0 && e.PreviewWorkflow != nil {
		vf = func(raw []byte) error { return e.PreviewWorkflow(raw, opt.PreviewWorks) }
	}
	e.specSemanticsMu.RUnlock()
	if vf != nil {
		if err := vf(o.Content); err != nil {
			e.audit(opt, objKey, 0, "denied", err.Error(), sub)
			return fmt.Errorf("%w: %v", ErrSpecInvalid, err)
		}
	}
	if e.ObjectPolicy != nil {
		if err := e.ObjectPolicy(sub, o); err != nil {
			e.audit(opt, objKey, 0, "denied", err.Error(), sub)
			return fmt.Errorf("%w: %v", ErrSpecInvalid, err)
		}
	}
	// R-UX-2 / R-PUB-1：Scheme 本体与 Proposal 提案正文走同一 R-PUB-1 lint 与结构闸门（禁止绕过 lint/准入直接改动）。
	if o.Kind == schemelib.KindScheme || o.Kind == schemelib.KindProposal {
		if vs := docrepo.Lint(o.Content); len(vs) > 0 {
			msg := fmt.Sprintf("R-PUB-1 lint 未过（%d 处违规：line=%d rule=%s %q）", len(vs), vs[0].Line, vs[0].Rule, vs[0].Text)
			e.audit(opt, objKey, 0, "denied", msg, sub)
			return fmt.Errorf("%w: %s", ErrSpecInvalid, msg)
		}
	}
	if o.Kind == schemelib.KindScheme {
		if _, err := scheme.Load(o.Content); err != nil {
			e.audit(opt, objKey, 0, "denied", err.Error(), sub)
			return fmt.Errorf("%w: %v", ErrSpecInvalid, err)
		}
	}
	// ③b' #430 machine 声明面准入：Provider 子类型形态（未知 type fail-closed）+
	// spec.remote 引用闸（指向 Provider 在册且 type=machine——否则形态可见拒绝）。
	if err := e.admitMachineDecl(ctx, o, specOfRaw(o.Content)); err != nil {
		e.audit(opt, objKey, 0, "denied", err.Error(), sub)
		return fmt.Errorf("%w: %v", ErrSpecInvalid, err)
	}
	// ③b'' Alias 声明面准入：目标引用形态 + 禁嵌套 + 目标 kind 已注册（concepts/alias.md）。
	if err := e.admitAliasDecl(o); err != nil {
		e.audit(opt, objKey, 0, "denied", err.Error(), sub)
		return fmt.Errorf("%w: %v", ErrSpecInvalid, err)
	}
	// ③b4 TaskTemplate 契约准入：字段/输出闭合、类型词表与占位符覆盖（concepts/task-template.md）。
	if err := e.admitTaskTemplateDecl(o); err != nil {
		e.audit(opt, objKey, 0, "denied", err.Error(), sub)
		return fmt.Errorf("%w: %v", ErrSpecInvalid, err)
	}
	// ③c Scope/KindView 声明语义准入（#170 C1/C2）：Scope 注册表引用 + (scope,kind)
	// 字段视图绑定；defaults 注入在此完成（准入后、入库前，dry-run 同口径零副作用）。
	if err := e.admitScope(o); err != nil {
		e.audit(opt, objKey, 0, "denied", err.Error(), sub)
		return fmt.Errorf("%w: %v", ErrSpecInvalid, err)
	}
	// ③d design 先行闸（issue #277 三批②——designfirst.go）：kind∈{Workflow,Scheme} 的
	// HTTP 写对象须 spec.designRef 在册且指向设计仓现存文档，缺席=409 design-first；
	// DesignAck=true 确认重放（tunable designAck 同形态）；程序化写（Subject nil）豁免。
	// dry-run 与实际执行同闸门（准入结论一致）。
	if err := designFirstCheck(o.Kind, o.Content, e.DesignDocs, opt.DesignAck, opt.Subject); err != nil {
		e.audit(opt, objKey, 0, "denied", err.Error(), sub)
		return err
	}
	return nil
}

// finish 入库后的收尾：SystemChannel 必发（apply.md rule 1；noop 无差异不发——防自我唤醒循环）。
// fieldManager 白名单豁免（Workflow 自写回执抑制）随 workflow 引擎接入（declared-deferred）。
func (e *Engine) finish(objKey string, rv int64, action string, content []byte, owned bool) (*Result, error) {
	res := &Result{RV: rv, Action: action}
	kind, rest, _ := strings.Cut(objKey, "/")
	scope, _, _ := strings.Cut(rest, "/")
	if end := strings.LastIndexByte(rest, '/'); end >= 0 {
		scope = rest[:end]
	}
	if action == "noop" || repository.ScopedRuntimeObject(kind, scope) {
		return res, nil
	}
	dedupKey := fmt.Sprintf("apply:%s:%d", objKey, rv)
	if strings.HasPrefix(objKey, "Scheme/") && len(content) > 0 {
		sum := sha256.Sum256(content)
		dedupKey = fmt.Sprintf("apply:%s:%x", objKey, sum[:6])
	}
	evt := eventbus.Event{
		Type: schemelib.EventTypeSystemChannel, Revision: fmt.Sprint(rv), Action: action,
		Source:   "apply",
		Involved: objKey,
		DedupKey: dedupKey, // 同对象同版本=同因，窗口内聚合（Scheme 原文保真无 rv 字段时以内容摘要区分不同次提交）
		Level:    "info",
	}
	if kind == schemelib.KindDoc {
		evt.DocType, _, _ = yamldoc.DocumentClass(content)
	}
	if owned {
		evt.ChangePlan = "parent"
	}
	if e.Bus != nil {
		if err := e.Bus.Publish(&evt); err != nil {
			return nil, fmt.Errorf("apply: SystemChannel 发布失败（入库已成功 rv=%d）: %w", rv, err)
		}
	}
	res.Event = &evt
	if !owned {
		res.ChangePlan = evt.ChangePlan
	}
	return res, nil
}

// emitApprovalNeeded 人审档拒绝的自产事件（v0.21 引擎内部真实事件源首段）：
// 写路径权限准入拒绝 ∧ 被拒对象属人审档（permission.HumanReviewKind=授权面装载类
// Role|Group——permission.md §4 机读判定 + event.md 规则 9）时自产 ApprovalNeeded 进总线，
// 走与注入/引擎内部事件同一条主干（窗口去重/订阅派发/event_log 归档零旁路），主路
// notification/* 送达（scheme.yaml 派发行）。与注入面同主干差异三处（event.md 规则 9）：
// source 服务侧判定恒 "permission"；类型注册闸门前置——ApprovalNeeded 未注册即不发布
// （注册表是引擎内部源的唯一开关）；level 缺省=注册表 defaultLevel 投影。
// dedupKey="permission:<obj>"（注册表 dedup "<rule>:<obj>" 的机读实例：同对象待审变更
// 窗口聚合防风暴）。dry-run 零副作用不产事件；发布失败不改变拒绝结论（拒绝与审计留痕
// 是权威，事件是通知——audit 已先行落行）。hard rules 拒绝在独立分支，不经此路径。
func (e *Engine) emitApprovalNeeded(kind, objKey string, opt Options) {
	if opt.DryRun || e.Bus == nil || e.Sch == nil {
		return
	}
	if !permission.HumanReviewKind(kind) {
		return
	}
	et, err := e.Sch.LookupEventType(schemelib.EventTypeApprovalNeeded)
	if err != nil {
		return // 未注册不发布（注册表闸门，声明先行的机械落点）
	}
	evt := eventbus.Event{
		Type:     schemelib.EventTypeApprovalNeeded,
		Source:   "permission",
		Involved: objKey,
		DedupKey: "permission:" + objKey,
		Level:    et.DefaultLevel, // 注册表缺省投影（ApprovalNeeded→warn）；空值由总线归一 info
	}
	_ = e.Bus.Publish(&evt) // 发布失败不改变拒绝结论（可丢语义，event.md §1）
}

// emitAuthReqSubmitted AgentAuthReq 授权申请提交的自产事件（human-collab.md §4 透传缺口
// 收口——2026-12-17 用户令「agent 对 agent 的申请也要到得了 user」）：AgentAuthReq 对象
// create（提交即入库形态）时自产 ApprovalNeeded（source=authreq，dedup=authreq:<obj>——
// 同申请待审窗口聚合防风暴），主路 notification/* 送达 grantee/角色持有者（绑定形态与
// ApprovalNeeded 同族——assigneeBasis=role-holder/explicit 解析单点不双建）。
// 判定后（approved/rejected 翻转=update）不产——等待人工事实已决，通知链由判定账承担。
// 类型注册闸门前置（未注册即不发布）；发布失败不改变提交事实（可丢语义）。
func (e *Engine) emitAuthReqSubmitted(o *repository.Object, action string) {
	if e.Bus == nil || e.Sch == nil || o == nil || o.Kind != "AgentAuthReq" || action != "create" {
		return
	}
	et, err := e.Sch.LookupEventType(schemelib.EventTypeApprovalNeeded)
	if err != nil {
		return
	}
	objKey := fmt.Sprintf("AgentAuthReq/%s/%s", o.Scope, o.Name)
	evt := eventbus.Event{
		Type:     schemelib.EventTypeApprovalNeeded,
		Source:   "authreq",
		Involved: objKey,
		DedupKey: "authreq:" + objKey,
		Level:    et.DefaultLevel,
	}
	_ = e.Bus.Publish(&evt)
}

// audit 拒绝路径审计（denied 行，携主体标识——permission.md 规则 3 判定留痕）。
// 审计失败不改变拒绝结论（流水非权威）。
func (e *Engine) audit(opt Options, objKey string, rv int64, result, decision string, sub permission.Subject) {
	if e.Ops == nil {
		return
	}
	_ = e.Ops.AppendApply(opslog.ApplyLog{
		Ts: time.Now(), FieldManager: opt.FieldManager, Subject: sub.SourceID(), Obj: objKey,
		ResourceVersion: rv, Result: result, PolicyDecisions: decision, ReasonRef: opt.ReasonRef,
	})
}
