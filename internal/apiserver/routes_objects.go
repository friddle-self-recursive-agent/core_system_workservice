// routes_objects.go —— 对象域路由组（R-ENG-7 server.go 拆分首件：纯搬家零语义变化——
// objects 读面 / apply 写面 / secrets 秘密面 / drafts 草稿面与各自请求体、错误映射 helper
// 自 server.go 原位迁入，handler 体逐字节保持不动；装配与公共 helper 仍在 server.go）。
package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/objectmanager"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// registerObjectRoutes 对象域路由注册（objects / apply / secrets / drafts——纯搬家）。
func registerObjectRoutes(d *deps, mux *http.ServeMux) {
	sch := d.sch
	objects := d.objects
	applier := d.applier
	drafts := d.drafts
	o := d.o
	secrets := o.secrets
	approval := o.approval
	applyLog := o.applyLog
	inbox := o.inbox
	logApproval := d.logApproval
	mux.HandleFunc("GET /v1/run-documents", d.runDocuments)
	mux.HandleFunc("GET /v1/system-facets", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, 200, readSystemFacets(r.Context(), objects, sch))
	})
	mux.HandleFunc("GET /v1/object-refs", func(w http.ResponseWriter, r *http.Request) { serveObjectCatalog(w, r, objects, sch) })
	mux.HandleFunc("GET /v1/objects/{kind}", func(w http.ResponseWriter, r *http.Request) {
		if objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "对象存储未配置（cored 缺 --docs）"})
			return
		}
		kind, scope := r.PathValue("kind"), r.URL.Query().Get("scope")
		// #309 读面形态准入：kind 或 docType 注册命中皆可枚举（DocumentDiff 等判决文档
		// 形态在 scheme 注册为 docType 非 kind——kind 注册表缺席不再等于读面拒绝）。
		if !sch.ReadAdmitted(kind) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("scheme: kind %q not registered（读面准入=kind/docType 注册表）", kind)})
			return
		}
		query := r.URL.Query()
		page, err := pagination.Parse(query, "objects/"+kind)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if page.Active && kind == schemelib.KindSessionLog && query.Get("view") == "runs" {
			d.serveRunSessionPage(w, r, objects, scope, page)
			return
		}
		ctx := r.Context()
		if kind == schemelib.KindProvider {
			ctx = context.WithValue(ctx, providerFilterKey{}, query.Get("system"))
		}
		objs, total, next, more, err := objectMetaPage(ctx, objects, kind, scope, query.Get("q"), page)
		if err != nil {
			writeObjErr(w, err)
			return
		}
		items := make([]map[string]any, 0, len(objs))
		for _, o := range objs {
			ref := objRef(o)
			if kind == schemelib.KindProvider {
				ref["system"] = providerOwner(o)
				if query.Get("view") == "model-services" {
					_, _, _, ok := providerModelBinding(scheme.SpecOfYAMLDoc(o.Content))
					ref["modelService"] = ok && o.Scope == "global"
				}
			}
			items = append(items, ref)
		}
		out := map[string]any{"count": total, "kind": kind, "scope": scope, "objects": items}
		page.Add(out, items, next, more)
		writeJSON(w, http.StatusOK, out)
	})
	// 单取双形态（#309）：查询形 /{kind}/{name}?scope=s 与锚形态 /{kind}/{scope}/{name}
	// （trace/审批视图产物 chips 直出的锚=kind/scope/name 三段——此前无路由落 405 兜底，
	// 直读「失败」）；两形态同一读面（存库现读，见 handler 内 #309 注）。
	mux.HandleFunc("GET /v1/objects/{kind}/{name}", readObjectHandler(d))
	mux.HandleFunc("GET /v1/objects/{kind}/{scope}/{name}", readObjectHandler(d))
	// 删除面（2026-11-26 假数据清理批）：DELETE /v1/objects/{kind}/{name}?scope=s——
	// 写面同门（--allow-apply 关=405）；能力面（后端未实现 ObjectDeleter=501 显式缺席，
	// git 后端现况）；主体=X-Core-Subject 头（同 apply），权限=write×对象 scope（与 apply
	// 同域判定）；expectRV 查询参数=乐观锁期望（0=不设防）。删除落三账：doc_history 终态行
	// +ops apply_log "deleted"+DocDeleted 事件（类型未注册=best-effort 记日志不回滚——
	// 删除已成事实，账面缺口可见但不阻塞）。
	mux.HandleFunc("DELETE /v1/objects/{kind}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "删除写路径未开启（cored 缺 --allow-apply；缺省只读）"})
			return
		}
		if objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "对象存储未配置（cored 缺 --docs）"})
			return
		}
		del, ok := objects.(repository.ObjectDeleter)
		if !ok {
			writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "存储后端未实现删除能力（git 后端缺席——sqlite docs DB 后端在册）"})
			return
		}
		kind, name := r.PathValue("kind"), r.PathValue("name")
		if kind == schemelib.KindServiceDesc && sch != nil && sch.ReadAdmitted(schemelib.KindChangePlan) {
			writeJSON(w, 409, map[string]any{"error": "请使用系统变更计划。系统须先停用、再待删除，保留历史回执。"})
			return
		}
		// #476：builtin 注册表在册 Workflow同受不可删除保护。
		if kind == schemelib.KindWorkflow && (workflow.IsBuiltin(name) || (sch != nil && sch.IsUndeletableWorkflow(name))) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "内置核心工作流禁止删除 (undeletable: " + name + ")"})
			return
		}
		scope := r.URL.Query().Get("scope")
		if repository.ScopedRuntimeObject(kind, scope) && !repository.DocumentAllowed(r.Context(), scope, "write") {
			http.NotFound(w, r)
			return
		}
		if scope == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "repository: scope 与 storage 模板不相容: 写入/读取需显式 scope"})
			return
		}
		if _, err := sch.Lookup(kind); err != nil {
			docType, ok := sch.LookupDocType(kind)
			if !ok || !docType.IsWorkTrace() {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
				return
			}
		}
		sub := subjectFrom(r, nil)
		if o.perm != nil {
			if err := o.perm.Check(*sub, scope, "write", permission.ByRole); err != nil {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "删除被权限判定拒绝: " + err.Error()})
				return
			}
		}
		var expectRV int64
		if v := r.URL.Query().Get("expectRV"); v != "" {
			if n, perr := strconv.ParseInt(v, 10, 64); perr == nil && n > 0 {
				expectRV = n
			}
		}
		fm := r.URL.Query().Get("fieldManager")
		if fm == "" {
			fm = "console:delete"
		}
		if kind == schemelib.KindDeliveryLease || kind == schemelib.KindChangePlan {
			writeJSON(w, 403, map[string]string{"error": "不可手动删除变更回执"})
			return
		}
		if sch != nil && sch.ReadAdmitted(schemelib.KindChangePlan) && scheme.SystemInput(kind) {
			states, err := lc.Statuses(r.Context(), objects)
			s := states[lc.SystemOf(kind+"/"+scope+"/"+name)]
			if err != nil || s.State == "delete" || s.State == "predelete" {
				writeJSON(w, 409, lc.Map{"error": "系统冻结或状态不可读"})
				return
			}
		}
		rv, err := del.Delete(kind, scope, name, expectRV, fm, r.URL.Query().Get("reasonRef"))
		if err != nil {
			writeObjErr(w, err)
			return
		}
		if d.o.bus != nil {
			id := fmt.Sprintf("%s/%s/%s", kind, scope, name)
			if err := d.o.bus.Publish(&eventbus.Event{Type: schemelib.EventTypeSystemChannel, Source: "apply", Action: "delete", Involved: id, Revision: fmt.Sprint(rv), DedupKey: fmt.Sprintf("delete:%s:%d", id, rv)}); err != nil {
				log.Printf("SystemChannel: %v", err)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "kind": kind, "scope": scope, "name": name, "resourceVersion": rv})
	})
	// 2026-11-28 用户裁决：文档导出独立配置面（GET/PUT /v1/docs-export/config）已删——
	// 「git提交这个不是功能。做成workflow的一个节点」：导出=release 节点执行面
	// （connectops-docs git-push/release-publish），过滤=scheme.yaml docTypes 声明唯一真相源。
	// 写入口（缺省关闭）：POST /v1/apply——收敛到 apply 管线三步闸门，不旁路存储。
	// 未开启（applier=nil）时恒 405，缺省只读面语义不变。
	// 主体（v0.9 请求级）：请求体 subject 字段（优先）或 X-Core-Subject 头（同形 JSON）；
	// 两者皆缺=匿名主体照判（无 role 落点 → 403，进程级本地信任不兜底 HTTP 匿名请求）。
	// fromDraft=true：稿→面入库（cored-bridge.md §2.2）——差异以草稿缓存为准，不携带 content。
	mux.HandleFunc("POST /v1/apply", func(w http.ResponseWriter, r *http.Request) {
		if applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "apply 写路径未开启（cored 缺 --allow-apply；缺省只读）"})
			return
		}
		var req applyRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		opt := apply.Options{
			DryRun: req.DryRun, Force: req.Force,
			FieldManager: req.FieldManager, ReasonRef: req.ReasonRef,
			ExpectedDraftUpdatedAt: req.ExpectedDraftUpdatedAt,
			DesignAck:              req.DesignAck, // #277 三批②：design 先行闸确认词
			Subject:                resolveSubject(r, &req),
			TriggerLabels:          req.triggerLabels(), // #336 结构化触发元数据 labels
			AutoValidate:           req.AutoValidate,    // 2026-12-17 chat/页面开关（nil=scheme 缺省）
		}
		if req.CreateOnly && (req.FromDraft || req.ResourceVersion != 0) {
			writeJSON(w, 400, map[string]string{"error": "新建请使用完整正文和版本 0"})
			return
		}
		var res *apply.Result
		if req.FromDraft {
			if req.Content != "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "fromDraft=true 不携带 content（差异以草稿缓存为准）"})
				return
			}
			if req.ResourceVersion != 0 {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "fromDraft=true 不携带 resourceVersion（乐观锁期望值以草稿 baseResourceVersion 为准）"})
				return
			}
			if req.Kind == "" || req.Scope == "" || req.Name == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "对象键不全（需 kind、scope、name）"})
				return
			}
			var err error
			res, err = applier.ApplyDraft(r.Context(), req.Kind, req.Scope, req.Name, opt)
			if err != nil {
				syncDeniedJudgmentRow(req, opt, err, inbox) // v0.57：denied 判定行随行同步（观测投影零旁路——账本照落）
				writeApplyErr(w, err)
				return
			}
		} else {
			obj := &repository.Object{
				Kind: req.Kind, Name: req.Name, Scope: req.Scope,
				ResourceVersion: req.ResourceVersion, Content: []byte(req.Content), CreateOnly: req.CreateOnly,
			}
			var err error
			res, err = applier.Apply(r.Context(), obj, opt)
			if err != nil {
				syncDeniedJudgmentRow(req, opt, err, inbox) // v0.57：denied 判定行随行同步（观测投影零旁路——账本照落）
				writeApplyErr(w, err)
				return
			}
		}
		resp := map[string]any{
			"resource": fmt.Sprintf("%s/%s/%s", req.Kind, req.Scope, req.Name),
			"rv":       res.RV, "action": res.Action, "dryRun": req.DryRun,
		}
		if res.ChangePlan != "" {
			resp["changePlan"] = res.ChangePlan
		}
		if o.managedObjects != nil && !req.DryRun {
			if state, managed := o.managedObjects.Status(r.Context(), objectmanager.Key{Kind: req.Kind, Scope: req.Scope, Name: req.Name}); managed {
				resp["runtime"] = state
			}
		}
		if res.SchemeUpdated {
			resp["schemeUpdated"] = true
		}
		// #144 非阻断写面警告（Task 关联锚全空）——照常入库，回执携带警告供 CLI/console 显示。
		if res.Warning != "" {
			resp["warning"] = res.Warning
		}
		if len(res.TriggerLabels) > 0 {
			resp["triggerLabels"] = res.TriggerLabels
		}
		// 审批判定入库（v0.46 审批独立账，ops-log.md §2；v0.51 对称扩展）：console:approve 批准 /
		// console:reject 驳回判定——fromDraft ∧ 非 dry-run ∧ 判定成功即落对应行（dry-run=预检非判定；
		// 非 fromDraft=直接入库非审批屏动作；noop 幂等重入照落，rv=面上现值——判定发生了，零变更可落）。
		decision := ""
		switch req.FieldManager {
		case ApproveFieldManager, flowbind.ApprovalManager: // console:approve | workflow:approve（v0.56 派单批准动作面——§11.5）
			decision = opslog.DecisionGranted
		case RejectFieldManager, flowbind.ApprovalRejecter: // console:reject | workflow:reject
			decision = opslog.DecisionRejected
		}
		// 派单 ask 批准动作面（v0.56 R-10——workflow-runtime.md §11.5 批准投影翻转判定源）：
		// workflow:approve|workflow:reject 溯源串行=派单批准判定（Apply ok/noop 成功事实即翻转
		// 依据——flowbind.SyncApprovals.Sync 消费 apply_log 行集）。判定权威=apply_log 审计行；
		// 本翻转面=观测投影同步（失败不翻转写路径结果，下一轮派单查询面重扫自愈）。
		// v0.58 同轮判定行在账（workflow-runtime.md §11.5 动作面 console 动作化——判定行是
		// 账本事实，动作返回后立即读得到：实际判定窗「批准动作 → inbox 下一次装载反映」等价
		// 缩到「动作返回轮」——历轮重扫自愈路径保持不变作兜底）。判据语义锚不变（记录新增行）。
		if inbox != nil && decision != "" && !req.DryRun && res != nil && applyLog != nil {
			if rows, err := applyLog.QueryApplies(fmt.Sprintf("%s/%s/%s", req.Kind, req.Scope, req.Name), 5); err == nil {
				for _, row := range rows {
					if row.FieldManager == req.FieldManager {
						inbox.Sync([]opslog.ApplyLog{row}) // v0.58 判定行在账（含 denied 形账本行零旁路——匹配判定不发明）
						break
					}
				}
			}
		}
		if inbox != nil && decision != "" && !req.DryRun && res != nil {
			row := opslog.ApplyLog{
				Ts: time.Now(), FieldManager: req.FieldManager, Subject: func() string {
					if opt.Subject != nil {
						return opt.Subject.SourceID()
					}
					return "anonymous"
				}(), Obj: fmt.Sprintf("%s/%s/%s", req.Kind, req.Scope, req.Name),
				ResourceVersion: res.RV, Result: func() string {
					if res.Action == "noop" {
						return "noop"
					}
					return "ok"
				}(),
			}
			inbox.Sync([]opslog.ApplyLog{row}) // 同步翻转（观测投影——失败仅丢本轮，下一轮重扫自愈）
		}
		// 审批判定入库（三账同源：apply_log 承入库流水、approval_log 承判定、事件族承通知）。
		// 2026-12-16 修复：判定行不因 fromDraft 缺席而数据丢失——草稿缺席时审批屏降级为当前直写
		// （fromDraft=false + decisionFallback=true），此前 approval_log/ApprovalGranted 被
		// `req.FromDraft` 门挡掉，导致「批准 ok 了仍显示待批」+ 已决记录零行；裸写仍不判定。
		// fromDraft/dry-run 差异只在稿消费与审计时机，不影响判定事实。
		if approval != nil && !req.DryRun && decision != "" && (req.FromDraft || req.DecisionFallback) {
			judged := "anonymous"
			if opt.Subject != nil {
				judged = opt.Subject.SourceID()
			}
			objKey := fmt.Sprintf("%s/%s/%s", req.Kind, req.Scope, req.Name)
			logApproval(opslog.ApprovalLog{
				Ts: time.Now(), ApprovalID: "draft:" + objKey,
				Obj: objKey, Decision: decision,
				JudgedBy: judged, FieldManager: req.FieldManager,
				ResourceVersion: res.RV, ReasonRef: req.ReasonRef,
			})
			// 审批信号族事件随行（v0.51，event.md 规则 11/15——判定是人经 console 做出的，
			// 经发布面同管线 source=human；involved=判定对象——非 Workflow 引用不命中 run 域迁移，
			// dispatch 派发面对审批族无目标=dead-letter 行，零副作用；发布失败不翻转 apply 结果——
			// 事件是通知，判定权威=approval_log 行）。
			if d.publisher != nil && req.Kind == schemelib.KindProposal && opt.Subject != nil {
				typ := schemelib.EventTypeApprovalGranted
				if decision == opslog.DecisionRejected {
					typ = schemelib.EventTypeApprovalRejected
				}
				if et, err := sch.LookupEventType(typ); err == nil { // 注册表闸门前置
					if _, err := d.publisher.Publish(eventpub.Request{
						Type: typ, Involved: objKey, DedupKey: "approval:" + objKey, Level: et.DefaultLevel,
					}, opt.Subject); err != nil {
						log.Printf("apiserver: %s 事件发布未遂（非权威，判定不受影响）: %v", typ, err)
					}
				}
			}
		}
		if res.Event != nil {
			resp["event"] = map[string]any{"id": res.Event.ID, "type": res.Event.Type, "dedupKey": res.Event.DedupKey}
		}
		writeJSON(w, http.StatusOK, resp)
	})

	// 秘密存储面（v0.34 secret 存储落地首段，provider.md 规则 2/6 运行时面；cored
	// --secrets-db 装配）：GET /v1/secrets 列表只出名称与更新时刻（**值永不回显**——脱敏
	// 红线）；POST /v1/secrets 落值（受理即吞值，回执零值）；DELETE /v1/secrets/{name} 幂等
	// 删除。写操作与 apply/events 写面同门控（--allow-apply；未开启恒 405=代际判别器）；
	// face 未注入（--secrets-db 未配置）时全部 503（面注册但能力缺席，关断口径可见）。
	mux.HandleFunc("GET /v1/secrets", func(w http.ResponseWriter, r *http.Request) {
		if secrets == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "秘密存储未配置（cored 缺 --secrets-db）"})
			return
		}
		rows, err := secrets.List()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		var consumers map[string][]string
		if r.URL.Query().Get("view") == "providers" && objects != nil {
			providers, err := objects.List(r.Context(), schemelib.KindProvider, "global")
			if err != nil {
				writeJSON(w, 500, map[string]string{"error": "Provider 列表读取失败"})
				return
			}
			consumers = secretConsumers(r.Context(), providers, r.URL.Query().Get("system"))
			w.Header().Set("Cache-Control", "private, no-store")
		}
		type row struct {
			Providers []string  `json:"providers,omitempty"`
			System    string    `json:"system"`
			Name      string    `json:"name"`
			UpdatedAt time.Time `json:"updatedAt"`
		}
		out := make([]row, 0, len(rows))
		for _, r0 := range rows {
			owner := r0.System
			if owner == "" {
				owner = "all"
			}
			if owner != "all" && (!visibility(r.Context()).system(owner) || r.URL.Query().Get("system") != "" && r.URL.Query().Get("system") != owner) {
				continue
			}
			out = append(out, row{Name: r0.Name, UpdatedAt: r0.UpdatedAt, System: owner, Providers: consumers[r0.Name]})
		}
		writeJSON(w, http.StatusOK, map[string]any{"count": len(out), "secrets": out})
	})
	mux.HandleFunc("POST /v1/secrets", func(w http.ResponseWriter, r *http.Request) {
		if applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "写路径未开启（cored 缺 --allow-apply；缺省只读）"})
			return
		}
		if secrets == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "秘密存储未配置（cored 缺 --secrets-db）"})
			return
		}
		var req struct {
			Name   string `json:"name"`
			System string `json:"system"`
			Value  string `json:"value"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		if req.Name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name 必填"})
			return
		}
		var setErr error
		if req.System != "" {
			setter, ok := secrets.(interface {
				SetForSystem(string, string, string) error
			})
			if !ok || req.System != "all" && !visibility(r.Context()).system(req.System) {
				writeJSON(w, 403, map[string]string{"error": "无权指定所属系统"})
				return
			}
			setErr = setter.SetForSystem(req.Name, req.Value, req.System)
		} else {
			setErr = secrets.Set(req.Name, req.Value)
		}
		if err := setErr; err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		// 回执零值（受理即吞值——请求体里的 value 不出现在任何响应/留痕）。
		writeJSON(w, http.StatusOK, map[string]any{"name": req.Name, "set": true})
	})
	mux.HandleFunc("DELETE /v1/secrets/{name}", func(w http.ResponseWriter, r *http.Request) {
		if applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "写路径未开启（cored 缺 --allow-apply；缺省只读）"})
			return
		}
		if secrets == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "秘密存储未配置（cored 缺 --secrets-db）"})
			return
		}
		name := r.PathValue("name")
		if name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name 必填"})
			return
		}
		if err := secrets.Delete(name); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": name, "deleted": true})
	})

	// 草稿缓存面（cored-bridge.md §2.2；apply.md §1 编辑与发布分离）：GET 属查询面恒开；
	// 写操作（写入/弃稿）与 fromDraft apply 随写面开关（缺省 405）。
	mux.HandleFunc("GET /v1/drafts", func(w http.ResponseWriter, _ *http.Request) {
		if drafts == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "草稿缓存未配置"})
			return
		}
		items := make([]map[string]any, 0)
		for _, d := range drafts.List() {
			items = append(items, draftRef(d))
		}
		writeJSON(w, http.StatusOK, map[string]any{"count": len(items), "drafts": items})
	})
	// Proxies may normalize an escaped slash before the request reaches Go.
	// The entire tail is a single draft key, never a filesystem path.
	mux.HandleFunc("GET /v1/drafts/{kind}/{name...}", func(w http.ResponseWriter, r *http.Request) {
		if drafts == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "草稿缓存未配置"})
			return
		}
		kind, name := r.PathValue("kind"), r.PathValue("name")
		scope := r.URL.Query().Get("scope")
		// Console clients omit the default object scope. For design docs the
		// repository name must still be explicit.
		if scope == "" && kind != docrepo.DraftKind {
			scope = "global"
		}
		staged, err := drafts.Get(kind, scope, name)
		if err != nil {
			writeDraftErr(w, err)
			return
		}
		response := map[string]any{
			"kind": staged.Kind, "name": staged.Name, "scope": staged.Scope,
			"fieldManager": staged.FieldManager, "reasonRef": staged.ReasonRef,
			"summary":             staged.Summary,
			"anchor":              staged.AnchorKey(),
			"stale":               staged.Stale(),
			"supersededBy":        staged.SupersededBy,
			"supersededAt":        draftOptionalStamp(staged.SupersededAt),
			"supersedeReason":     staged.SupersedeReason,
			"supersedeBy":         staged.SupersedeBy,
			"baseResourceVersion": staged.BaseRV,
			"baseSha":             staged.BaseSHA,
			"createdAt":           staged.CreatedAt.UTC().Format(time.RFC3339Nano),
			"updatedAt":           staged.UpdatedAt.UTC().Format(time.RFC3339Nano),
			"content":             string(staged.Content),
		}
		if r.URL.Query().Get("view") == "editor" {
			w.Header().Set("Cache-Control", "private, no-store")
			response["editable"] = objectEditable(d, r, &repository.Object{
				Kind: staged.Kind, Scope: staged.Scope, Name: staged.Name, Content: staged.Content,
			})
		}
		writeJSON(w, http.StatusOK, response)
	})
	mux.HandleFunc("POST /v1/drafts", func(w http.ResponseWriter, r *http.Request) {
		if applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "草稿写面未开启（cored 缺 --allow-apply；草稿读面恒开）"})
			return
		}
		if drafts == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "草稿缓存未配置"})
			return
		}
		var req draftRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		if repository.ScopedRuntimeObject(req.Kind, req.Scope) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "文档请使用文档写入入口"})
			return
		}
		d := &draft.Draft{
			Kind: req.Kind, Scope: req.Scope, Name: req.Name,
			Content: []byte(req.Content), FieldManager: req.FieldManager,
			ReasonRef: req.ReasonRef, Summary: req.Summary, BaseRV: req.BaseResourceVersion,
			Anchor: req.Anchor,
		}
		stage := drafts.Put
		if req.CreateOnly {
			store, ok := drafts.(interface{ PutIfAbsent(*draft.Draft) error })
			if !ok {
				writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "当前草稿存储不支持防覆盖写入"})
				return
			}
			stage = store.PutIfAbsent
		}
		if err := stage(d); err != nil {
			writeDraftErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"resource": fmt.Sprintf("%s/%s/%s", req.Kind, req.Scope, req.Name),
			"action":   "staged", "baseResourceVersion": req.BaseResourceVersion,
			"anchor": d.AnchorKey(),
		})
	})
	mux.HandleFunc("POST /v1/drafts/supersede", func(w http.ResponseWriter, r *http.Request) {
		if applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "草稿写面未开启（cored 缺 --allow-apply；草稿读面恒开）"})
			return
		}
		if drafts == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "草稿缓存未配置"})
			return
		}
		var req supersedeRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		kind, scope, name, ok := splitDraftID(req.Keep)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "keep 必填且须为 kind/scope/name"})
			return
		}
		by := subjectFrom(r, nil).ID()
		reason := strings.TrimSpace(req.ReasonRef)
		if reason == "" {
			reason = "draft-supersede"
		}
		count, superseded, err := drafts.Supersede(strings.TrimSpace(req.Anchor), kind, scope, name, by, reason)
		if err != nil {
			writeDraftErr(w, err)
			return
		}
		items := make([]map[string]any, 0, len(superseded))
		for _, d := range superseded {
			items = append(items, draftRef(d))
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"anchor": strings.TrimSpace(req.Anchor), "keep": req.Keep,
			"count": count, "superseded": items,
		})
	})
	mux.HandleFunc("DELETE /v1/drafts/{kind}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "草稿写面未开启（cored 缺 --allow-apply；草稿读面恒开）"})
			return
		}
		if drafts == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "草稿缓存未配置"})
			return
		}
		kind, name := r.PathValue("kind"), r.PathValue("name")
		scope := r.URL.Query().Get("scope")
		var removed *draft.Draft
		var err error
		if store, ok := drafts.(interface {
			Discard(string, string, string) (*draft.Draft, error)
		}); ok {
			removed, err = store.Discard(kind, scope, name)
		} else if removed, err = drafts.Get(kind, scope, name); err == nil {
			err = drafts.Delete(kind, scope, name)
		}
		if err != nil {
			writeDraftErr(w, err)
			return
		}
		// Only discarding a review request is a rejection.
		if approval != nil && !removed.SessionOnly() {
			logApproval(opslog.ApprovalLog{
				Ts: time.Now(), ApprovalID: "draft:" + fmt.Sprintf("%s/%s/%s", kind, scope, name),
				Obj: fmt.Sprintf("%s/%s/%s", kind, scope, name), Decision: opslog.DecisionRejected,
				JudgedBy: subjectFrom(r, nil).SourceID(), FieldManager: "draft:delete",
				ReasonRef: "draft-delete",
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"resource": fmt.Sprintf("%s/%s/%s", kind, scope, name), "action": "discarded",
		})
	})
}

// readObjectHandler 对象单取读面（#309 查询形/锚形态共用）：存库现读——单取面不再前置
// kind 注册闸，存储后端按行在即可读（sqlite 存库现读兜底；git 后端无 docType 形态路径
// 模板=诚实 ErrNotRegistered 404）。未注册且行不在 → 后端给诚实形态（未注册且对象不在
// 库）。写面 apply 闸不受影响。scope=路径段优先，缺席回退查询参。
// #388：设计仓 Doc 形态（scope=design/<repo>，name=仓内路径；兼容 design:<repo> 冒号形）
// 不在 docs DB——先按 repo/path 路由到 docrepo 读面（git HEAD 权威），读写同仓零第二副本；
// 非设计形态/设计面缺席的路径仍走原对象读面（workservice 仓零翻转）。
func readObjectHandler(d *deps) http.HandlerFunc {
	objects, designDocs, manager := d.objects, d.o.designDocs, d.o.managedObjects
	return func(w http.ResponseWriter, r *http.Request) {
		kind, name := r.PathValue("kind"), r.PathValue("name")
		scope := r.PathValue("scope")
		if scope == "" {
			scope = r.URL.Query().Get("scope")
		}
		if !visibility(r.Context()).visible(kind, scope, name) {
			http.NotFound(w, r)
			return
		}
		if kind == "DocApply" {
			w.Header().Set("Cache-Control", "private, no-store")
			if d.o.eventLog == nil {
				http.NotFound(w, r)
				return
			}
			rows, err := d.o.eventLog.QueryEvents(opslog.EventQuery{EventID: name, Limit: 1, ShowInfra: true})
			if err != nil || len(rows) != 1 || rows[0].Type != schemelib.EventTypeSystemChannel || rows[0].Source != "apply" || rows[0].Scope != scope {
				http.NotFound(w, r)
				return
			}
			content, _ := json.MarshalIndent(eventRowOf(d.sch, rows[0])["document"], "", "  ")
			writeJSON(w, 200, map[string]any{"kind": kind, "scope": scope, "name": name, "content": string(content), "readOnly": true})
			return
		}
		editor := r.URL.Query().Get("view") == "editor"
		if editor || repository.ScopedRuntimeObject(kind, scope) {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		if repo, p, ok := designObjKey(kind, scope, name); ok {
			readDesignObject(w, designDocs, kind, scope, name, repo, p)
			return
		}
		if kind == attentionObjectKind && name == attentionObjectName && (scope == "" || scope == attentionObjectScope) {
			w.Header().Set("Cache-Control", "private, no-store")
			content, err := d.attentionObjectContent(r.Context())
			if err != nil {
				writeObjErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"kind": kind, "name": name, "scope": attentionObjectScope,
				"resourceVersion": 0, "content": string(content), "editable": false, "draftable": false,
				"presentation": d.sch.ObjectPresentation(kind)})
			return
		}
		if objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "对象存储未配置（cored 缺 --docs）"})
			return
		}
		o, err := objects.Get(r.Context(), kind, scope, name)
		if err != nil {
			writeObjErr(w, err)
			return
		}
		if kind == schemelib.KindProvider && !providerVisible(r.Context(), o, r.URL.Query().Get("system")) {
			http.NotFound(w, r)
			return
		}
		out := map[string]any{
			"kind": o.Kind, "name": o.Name, "scope": o.Scope,
			"resourceVersion": o.ResourceVersion, "content": string(o.Content),
		}
		if db, ok := objects.(*repository.SQLiteRepo); ok && db.IsBuiltin(o.Kind, o.Scope, o.Name) {
			out["builtin"] = true
			out["undeletable"] = true
		}
		if editor {
			out["tagRelevanceDefault"] = d.sch.TagRelevanceDefault()
			out["documentRefFields"] = d.sch.DocumentRefFields(defaultDocRefFields())
			out["editable"] = objectEditable(d, r, o)
			out["draftable"] = !repository.ScopedRuntimeObject(o.Kind, o.Scope)
			out["presentation"] = d.sch.ObjectPresentation(o.Kind)
		}
		if manager != nil {
			if state, managed := manager.Status(r.Context(), objectmanager.Key{Kind: kind, Scope: scope, Name: name}); managed {
				out["runtime"] = state
			}
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// objectEditable projects the existing write permission for the console's read view.
func objectEditable(d *deps, r *http.Request, o *repository.Object) bool {
	if d.applier == nil || d.o.perm == nil || (repository.ScopedRuntimeObject(o.Kind, o.Scope) &&
		!repository.DocumentAllowed(r.Context(), o.Scope, "write")) {
		return false
	}
	reg, err := d.sch.Lookup(o.Kind)
	if err != nil || !catalogEditorKind(d.sch, reg, o.Kind) {
		return false
	}
	return catalogEditorObject(reg, o, catalogMetadata(o.Kind, o.Content)) &&
		d.o.perm.Check(*subjectFrom(r, nil), o.Scope, "write", permission.ByRole) == nil
}

// applyRequest POST /v1/apply 请求体（cored-bridge.md 契约；content=文档原文）。
type applyRequest struct {
	CreateOnly             bool   `json:"createOnly,omitempty"`
	Kind                   string `json:"kind"`
	Scope                  string `json:"scope"`
	Name                   string `json:"name"`
	ResourceVersion        int64  `json:"resourceVersion"`
	Content                string `json:"content"`
	FieldManager           string `json:"fieldManager"`
	ReasonRef              string `json:"reasonRef"`
	DryRun                 bool   `json:"dryRun"`
	Force                  bool   `json:"force"`
	ExpectedDraftUpdatedAt string `json:"expectedDraftUpdatedAt,omitempty"`
	FromDraft              bool   `json:"fromDraft"` // true=稿→面（§2.2）；content/resourceVersion 须缺省
	// DecisionFallback 判定降级直写标记（2026-12-16）：草稿缺席时审批屏当前直写——与裸
	// fieldManager=console:approve 的普通写区分，只有显式判定通路才落 approval_log/事件。
	DecisionFallback bool `json:"decisionFallback,omitempty"`
	// DesignAck design 先行闸确认词（issue #277 三批②——与 scheme_tunable.go 同形态）：
	// kind∈{Workflow,Scheme} 写对象 spec.designRef 缺席时默认 409 design-first，
	// 确认后随请求带 designAck=true 重放。
	DesignAck bool            `json:"designAck"`
	Subject   *subjectRequest `json:"subject"` // 请求级主体（v0.9）；缺席回退 X-Core-Subject 头
	// AutoValidate 入库后自动 validate 开关（2026-12-17 用户令——autovalidate.go）：
	// chat/页面开关接口（非 nil=请求级覆盖；nil=scheme 配置面缺省 runtime.apply.autoValidate）。
	AutoValidate *bool `json:"autoValidate,omitempty"`
	// #336 结构化触发元数据（显式字段与 labels map 双收，写入对象 metadata.labels + apply_log）。
	Labels       map[string]string `json:"labels,omitempty"`
	TriggerRun   string            `json:"triggerRun,omitempty"`
	TriggerEvent string            `json:"triggerEvent,omitempty"`
	TriggerIssue string            `json:"triggerIssue,omitempty"`
	TriggerKind  string            `json:"triggerKind,omitempty"`
	LessonRepeat string            `json:"lessonRepeat,omitempty"`
}

func (r *applyRequest) triggerLabels() map[string]string {
	out := map[string]string{}
	for k, v := range r.Labels {
		if apply.IsTriggerLabelKey(k) && strings.TrimSpace(v) != "" {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	setIf := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			out[k] = v
		}
	}
	setIf(apply.LabelTriggerRun, r.TriggerRun)
	setIf(apply.LabelTriggerEvent, r.TriggerEvent)
	setIf(apply.LabelTriggerIssue, r.TriggerIssue)
	setIf(apply.LabelTriggerKind, r.TriggerKind)
	setIf(apply.LabelLessonRepeat, r.LessonRepeat)
	if len(out) == 0 {
		return nil
	}
	return out
}

// subjectRequest 请求级主体（v0.9，permission.md §3 的 HTTP 投影）：
// user=主体标识（user-system 目录侧未接前由调用方断言，审计留痕）；
// roles/groups=主体断言的持有关系——权限只由文档面 Role/Group 对象授予，断言名须能对上装载的对象。
type subjectRequest struct {
	User     string   `json:"user"`
	Roles    []string `json:"roles"`
	Groups   []string `json:"groups"`
	Workflow string   `json:"workflow"` // #458 围栏解析锚（执行链声明——只作收敛面解析，零授权）
}

// SubjectHeader 主体头名（与请求体 subject 字段同形 JSON；桥接方不便改体时用头）。
const SubjectHeader = "X-Core-Subject"

// ApproveFieldManager 批准判定的 fieldManager 约定串（E6 审批屏批准=Apply 全流程复用；
// v0.46 审批独立账判定识别键——console 客户端与 cored 判定面共用此约定，双账并存：
// apply_log 承入库流水，approval_log 承审批判定）。
const ApproveFieldManager = "console:approve"

// RejectFieldManager 驳回判定的 fieldManager 约定串（v0.51 能力 B 对称扩展——Proposal 屏
// 驳回=对象态写 rejected 的判定动作（rv=入库后版本，approval_log rejected 行+ApprovalRejected
// 事件）；与弃稿 DELETE（rv=0 零文档面动作）两分——两种「不采纳」的判定都在账）。
const RejectFieldManager = "console:reject"

// subjectFrom 请求级主体解析（apply/events 写面共用）。
// 认证层在场（cert/session，来源随请求上下文下传）→ 只认认证结论注入的 X-Core-Subject，
// 请求体 subject 与客户端显式头一律忽略（permission.md 规则 8）；头缺席/不可解析=匿名
// （不降级本地信任，防零成本提权）。无认证装配（local-trust）→ 请求体 subject 优先、缺席
// 回退显式 X-Core-Subject；两者皆缺=匿名——来源词随主体落审计列。
func subjectFrom(r *http.Request, sr *subjectRequest) *permission.Subject {
	if authenticatedSubject(r) {
		src := subjectSourceOf(r)
		if h := r.Header.Get(SubjectHeader); h != "" {
			var s subjectRequest
			if err := json.Unmarshal([]byte(h), &s); err == nil {
				return &permission.Subject{User: s.User, Roles: s.Roles, Groups: s.Groups, Source: src}
			}
		}
		return &permission.Subject{Source: src} // 认证在场但头异常=匿名（不静默降级成本地信任）
	}
	if sr != nil {
		return &permission.Subject{User: sr.User, Roles: sr.Roles, Groups: sr.Groups, Workflow: sr.Workflow, Source: SubjectSourceLocalTrust}
	}
	if h := r.Header.Get(SubjectHeader); h != "" {
		var s subjectRequest
		if err := json.Unmarshal([]byte(h), &s); err == nil {
			return &permission.Subject{User: s.User, Roles: s.Roles, Groups: s.Groups, Workflow: s.Workflow, Source: SubjectSourceLocalTrust}
		}
		// 头不可解析=视为未携带（匿名照判拒绝；不静默降级成本地信任）。
	}
	// #458 围栏解析锚直传头（X-Core-Workflow——桥接方不便改 subject 体时的轻形态；
	// 只作收敛面解析锚，零授权语义）。
	return &permission.Subject{Workflow: strings.TrimSpace(r.Header.Get("X-Core-Workflow")), Source: SubjectSourceLocalTrust}
}

// resolveSubject POST /v1/apply 请求级主体解析（subjectFrom 的 apply 侧入口）。
func resolveSubject(r *http.Request, req *applyRequest) *permission.Subject {
	return subjectFrom(r, req.Subject)
}

// draftRequest POST /v1/drafts 请求体（cored-bridge.md §2.2）。
type draftRequest struct {
	Kind                string `json:"kind"`
	Scope               string `json:"scope"`
	Name                string `json:"name"`
	Content             string `json:"content"`
	FieldManager        string `json:"fieldManager"`
	ReasonRef           string `json:"reasonRef"`
	Summary             string `json:"summary,omitempty"` // LLM 中文小结（#51）
	CreateOnly          bool   `json:"createOnly,omitempty"`
	BaseResourceVersion int64  `json:"baseResourceVersion"` // 写入所基于的文档面 rv（0=预期创建）
	// Anchor 同源锚（req-proposal-discuss-and-reapply）：空=按对象键退化（旧客户端零改）。
	Anchor string `json:"anchor,omitempty"`
}

// supersedeRequest POST /v1/drafts/supersede 请求体（cored-bridge.md §2.2 v0.67）：
// anchor 必填；keep=保留稿 ID（kind/scope/name）且必须属于同 anchor；其余同 anchor 未终态
// 稿标 supersededBy=keep（物理保留可审计），keep 若曾 stale 则重新激活。
type supersedeRequest struct {
	Anchor       string `json:"anchor"`
	Keep         string `json:"keep"`
	FieldManager string `json:"fieldManager,omitempty"`
	ReasonRef    string `json:"reasonRef,omitempty"`
}

// splitDraftID 草稿 ID（kind/scope/name；name 可含 `/` 之外的段——SplitN 三段的 name 保留
// 其余 `/`，与对象键规则一致）。
func splitDraftID(id string) (kind, scope, name string, ok bool) {
	parts := strings.SplitN(strings.TrimSpace(id), "/", 3)
	if len(parts) != 3 {
		return "", "", "", false
	}
	kind, scope, name = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
	if kind == "" || scope == "" || name == "" {
		return "", "", "", false
	}
	return kind, scope, name, true
}

// draftOptionalStamp 可空时间戳：零值=空串（未作废），否则 RFC3339Nano。
func draftOptionalStamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// writeApplyErr Apply 管线错误 → HTTP 状态码映射（cored-bridge.md §2.1 错误表）。
func writeApplyErr(w http.ResponseWriter, err error) {
	if errors.Is(err, apply.ErrDraftChanged) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	var conflict *repository.ConflictError
	var designFirst *apply.DesignFirstError
	switch {
	case errors.As(err, &designFirst):
		// design 先行闸（issue #277 三批②）：409 reason=design-first + designDoc 锚——
		// 形态对齐 scheme_tunable.go 的 tunable designAck 闸（400 形态判据优先已在其前）。
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": designFirst.Error(), "reason": "design-first",
			"designDoc": map[string]any{"repo": designFirst.Repo, "path": designFirst.Path},
		})
	case errors.Is(err, draft.ErrSuperseded):
		// stale 稿 fromDraft apply：409 + superseded:true（与版本冲突同码、以键区分；稿保留）。
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "superseded": true})
	case errors.As(err, &conflict):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": err.Error(), "expected": conflict.Expected, "current": conflict.Current,
		})
	case errors.Is(err, apply.ErrNotRegistered), errors.Is(err, repository.ErrNotRegistered),
		errors.Is(err, repository.ErrNotFound), errors.Is(err, draft.ErrNoDraft):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case errors.Is(err, apply.ErrDenied):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
	case errors.Is(err, docrepo.ErrForbidden):
		// #462：docrepo 路径白名单拒绝（标题误落 name / 非 .md / 越权路径）是用户可诊断的
		// 请求错误——403 + reason=path-not-whitelisted。不落 default 500：脱敏会把真实原因
		// 截成裸 {"error":"docrepo"}，审批中心只见无名失败。
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": err.Error(), "reason": "path-not-whitelisted",
		})
	case errors.Is(err, apply.ErrNoFieldManager), errors.Is(err, apply.ErrObject),
		errors.Is(err, apply.ErrSpecInvalid), errors.Is(err, apply.ErrTriggerLabelInvalid),
		errors.Is(err, repository.ErrScope), errors.Is(err, repository.ErrIdentity),
		errors.Is(err, repository.ErrContent), errors.Is(err, repository.ErrAlreadyExists),
		errors.Is(err, repository.ErrNoFieldManager), errors.Is(err, repository.ErrCredentialSource):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, repository.ErrClosed):
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

// writeDraftErr 草稿面错误 → HTTP 状态码映射（cored-bridge.md §2.2）。
func writeDraftErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, draft.ErrChanged):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
	case errors.Is(err, draft.ErrNoDraft):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case errors.Is(err, draft.ErrAnchor):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, draft.ErrAlreadyStaged):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "alreadyStaged": true})
	case errors.Is(err, draft.ErrSuperseded):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "superseded": true})
	case errors.Is(err, draft.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, draft.ErrNoStore):
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

// syncDeniedJudgmentRow denied 判定行随行同步（v0.57——批准投影翻转判定的 denied 形态补口：
// apply_log 审计=判定权威（引擎 denied 行照落——apply.go audit），观测投影此前只喂 ok/noop
// 行=denied 判定缺席的投影缺口（判定行重扫形态与账本行集分叉）。本函数只投影账本既有事实，
// 零新写路径零旁路（Sync 匹配判定零翻转——denied 不判定，TestSyncApprovalsFlipByApplyRows
// 锚定）；applyLog face 缺席/非判定串=静默零投影）。
func syncDeniedJudgmentRow(req applyRequest, opt apply.Options, err error, face InboxFace) {
	if face == nil {
		return
	}
	switch req.FieldManager {
	case ApproveFieldManager, flowbind.ApprovalManager, RejectFieldManager, flowbind.ApprovalRejecter:
	default:
		return // 非判定溯源串=零投影（普通 apply 拒绝不参与批准判定面）
	}
	if !errors.Is(err, apply.ErrDenied) && !errors.Is(err, apply.ErrNotRegistered) {
		return // 非 deny 族错误（conflict/传输层）不投——判定行形态=denied 族
	}
	sub := "anonymous"
	if opt.Subject != nil {
		sub = opt.Subject.ID()
	}
	face.Sync([]opslog.ApplyLog{{
		Ts: time.Now(), FieldManager: req.FieldManager, Subject: sub,
		Obj:    fmt.Sprintf("%s/%s/%s", req.Kind, req.Scope, req.Name),
		Result: "denied", PolicyDecisions: err.Error(),
	}})
}
