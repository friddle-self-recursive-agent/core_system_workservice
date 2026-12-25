// snapshot.go —— console 首屏聚合快照（v0.66：GET /v1/snapshot + /v1/stream 推送共用）。
// 设计依据：cored-bridge.md §2 读面最小集扩展（R-ENG 任务书 §2）——一次返回 console
// 首屏聚合载荷 {schemeKinds, eventTypes, objects:{kind:[refs]}, inbox, events, runs摘要, tasks,
// sessions, deliveries, wakes, dispatches, proposals, drafts, metrics, writeGate, generatedAt}。组装纪律：
// 内部直接复用 apiserver 现有各 face 的查询函数与各路由 handler 的既有载荷构造器
// （triggersPayload/runsPayload/deliveriesPayload/wakesPayload/dispatchesPayload/inboxPayload/
// eventRowOf——routes_*.go 与本件共用同一构造器零双源），不发明新查询；face 缺席的字段=null
// 本面只读零副作用。
package apiserver

import (
	"context"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// snapshotKeyGeneratedAt generatedAt 载荷键（diff 不参与——重算时刻抖动不产生 patch 噪音，
// 消费方本地该键随初装快照定格；数据键全部参与 diff）。
const snapshotKeyGeneratedAt = "generatedAt"

// snapshotPayload 组装首屏聚合快照（纯读面现读；face 缺席=null）。
func snapshotPayload(d *deps) map[string]any {
	o := d.o
	out := map[string]any{
		snapshotKeyGeneratedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	// schemeKinds：注册表 kind 名清单（issue #437 nil 闸：sch 缺席=null 诚实缺面——
	// 后台刷新 goroutine 先于 scheme 装配触发时不再 nil deref panic）。
	out["schemeKinds"] = faceOrNil(d.sch != nil, func() any { return schemeKindNames(d.sch) })
	// eventTypes：scheme.eventTypes 注册名清单（#209 事件管控发事件表单类型词表直出——
	// 与 POST /v1/events 的类型注册闸同一权威；声明序，零前端自维词表。#437：sch 缺席=null）。
	out["eventTypes"] = faceOrNil(d.sch != nil, func() any { return d.sch.EventTypeNames() })
	// objects：{kind:[refs]} 跨 kind 现读（objects face 缺席=null；单 kind 读失败=该 kind
	// 跳过）。
	out["objects"] = objectsByKind(d.objects, d.sch)
	// inbox：通知中心收件箱投影（face 缺席=null）。
	out["inbox"] = faceOrNil(o.inbox != nil, func() any {
		return inboxPayload(d.objects, d.drafts, o.inbox, o.eventLog, d.runs, o.runStore)
	})
	// events：事件归档最近窗投影（G-02 聚合完整性——console 事件流页快照聚合源，前端 store
	// events() 直读；face 缺席=null。GET /v1/events 同一行投影构造器零双源：默认视窗
	// tier≠infra + 有界窗——快照聚合面，全量走 GET /v1/events 翻页面）。
	out["events"] = faceOrNil(o.eventLog != nil, func() any {
		return eventsRowsSnapshot(o.eventLog, d.sch)
	})
	// runs 摘要（face 缺席=null；State() 同一查询——摘要=行集有界
	// 全量走 GET /v1/workflows/runs）。#182：与 runs face 同源合并持久投影——审批页
	// pendingItems 读快照 runs 建 run 卡，运行环外挂起 run 不得缺席（否则不可批）。
	out["runs"] = faceOrNil(d.runs != nil, func() any {
		return runsSummaryWithScheme(mergedRunState(d.runs, o.runStore), d.sch)
	})
	// tasks：文档库 Task 简表 ∪ runs 非终态投影（#356——GET /v1/tasks 聚合读面同源：
	// 快照 tasks 与 /v1/tasks 口径分离曾让任务中心首屏 run 行缺席；#184 同一 union 函数）。
	out["tasks"] = faceOrNil(d.objects != nil, func() any { return tasksRowsSnapshot(d.objects, d.sch, d.runs, o.runStore) })
	// sessions：会话活性心跳行（face 缺席=null；limit 与 GET /v1/sessions 缺省同口径；
	// 读失败=null ）。
	out["sessions"] = faceOrNil(o.sessionLiveness != nil, func() any {
		rows, err := o.sessionLiveness.Heartbeats(200)
		if err != nil {
			return nil
		}
		return rows
	})
	// deliveries/wakes/dispatches：各投影面载荷（face 缺席=null）。
	out["deliveries"] = faceOrNil(d.deliveries != nil, func() any {
		return deliveriesPayload(d.deliveries.State())
	})
	out["wakes"] = faceOrNil(d.wakes != nil, func() any { return wakesPayload(d.wakes.State()) })
	out["dispatches"] = faceOrNil(o.dispatch != nil, func() any {
		return dispatchesPayload(o.dispatch.State(), o.inbox)
	})
	// proposals：文档库 Proposal 简表（objects 缺席=null）。
	out["proposals"] = faceOrNil(d.objects != nil, func() any { return proposalsRowsSnapshot(d.objects, d.sch) })
	// drafts：草稿瘦身清单（缓存缺席=null）。
	out["drafts"] = faceOrNil(d.drafts != nil, func() any {
		items := make([]map[string]any, 0)
		for _, dd := range d.drafts.List() {
			items = append(items, draftRef(dd))
		}
		return items
	})
	// metrics：数据面指标清单（face 缺席=null——与 /v1/metrics 恒注册空投影形态分立：
	// 快照面缺席=缺席）。
	out["metrics"] = faceOrNil(o.metrics != nil, func() any { return metricsItems(o.metrics) })
	// codeAudit：connectops-code-audit 只读 findings 投影。
	out["codeAudit"] = codeAuditSnapshotPayload()
	// usagePlugin：#202 devops usage plugin 开关镜像（恒在场——缺省关由 plugin 自身保证；
	// 只投影开关/声明形态，绝不带 token 值）。
	out["usagePlugin"] = usagePluginSnapshot(usagePluginOf(d))
	// writeGate：#185 写面同门投影（--allow-apply=apply face 装配即开）——前端删除/Apply 等
	// 写动作按钮按此置灰，与后端 405 同源形态；只报开关态，不携带任何凭据。
	out["writeGate"] = map[string]any{"open": d.applier != nil, "hint": "--allow-apply"}
	return out
}

// eventsRowsSnapshot 事件归档最近窗投影（G-02 聚合完整性——GET /v1/events 同一行投影
// 构造器 eventRowOf 零双源；默认视窗隐藏 infra 分层、50 行有界窗；读失败=空清单）。
func eventsRowsSnapshot(eventLog EventLogFace, sch *scheme.Scheme) []map[string]any {
	// issue #437 nil 闸：sch 缺席=空清单（与「读失败=空清单」同形态——可见性过滤面缺席，
	// 不编造 tier/visibility 词）。
	if sch == nil {
		return []map[string]any{}
	}
	rows, err := eventLog.QueryEvents(opslog.EventQuery{Limit: 50, HiddenTypes: sch.HiddenEventTypes()})
	if err != nil {
		return []map[string]any{}
	}
	items := make([]map[string]any, 0, len(rows))
	for _, e := range rows {
		items = append(items, eventRowOf(sch, e))
	}
	return items
}

// faceOrNil face 缺席→nil（JSON null）的兜底器（face 在=构造器求值）。
func faceOrNil(present bool, build func() any) any {
	if !present {
		return nil
	}
	return build()
}

// schemeKindNames 注册表 kind 名清单（ListKinds 顺序投影；issue #437 nil 闸——sch 缺席=
// 空清单，objectsByKind 等聚合面随之空投影，不再 nil deref）。
func schemeKindNames(sch *scheme.Scheme) []string {
	if sch == nil {
		return nil
	}
	kinds := sch.ListKinds()
	names := make([]string, 0, len(kinds))
	for _, k := range kinds {
		names = append(names, k.Name)
	}
	return names
}

// objectsByKind {kind:[refs]} 跨 kind 现读（List 跨 scope 通配——GET /v1/objects/{kind}
// 同一查询语义；G-15：refs 投影只需键/rv——元数据直读优先，读失败=该 kind 跳过；空清单
// kind 不占键——载荷瘦身）。
func objectsByKind(objects ObjectSource, sch *scheme.Scheme) map[string][]map[string]any {
	if objects == nil {
		return nil
	}
	out := map[string][]map[string]any{}
	for _, name := range schemeKindNames(sch) {
		// Global Refs can belong to a scoped service. Only project the owner,
		// never the reference payload or provider configuration.
		list := listMetaOrList
		if name == "Ref" || name == "AgentAuthReq" {
			list = ObjectSource.List
		}
		objs, err := list(objects, context.Background(), name, "")
		if err != nil {
			continue // 读面降级：单 kind 缺席
		}
		if len(objs) == 0 {
			continue
		}
		refs := make([]map[string]any, 0, len(objs))
		for _, ob := range objs {
			ref := objRef(ob)
			if name == "AgentAuthReq" {
				spec := scheme.SpecOfYAMLDoc(ob.Content)
				req := scheme.PermissionRequestOf(spec)
				ref["reviewText"] = sch.RenderPermissionReview(req)
				ref["applicant"], ref["grantee"], ref["permission"] = req.Initiator, req.Agent, req.Permission
				for _, field := range []string{"status", "title", "reason"} {
					if value, ok := spec[field].(string); ok {
						ref[field] = value
					}
				}
			}
			if name == "Ref" {
				if owner := catalogMetadata(name, ob.Content).owner; owner != "" {
					ref["service"] = owner
				}
			}
			refs = append(refs, ref)
		}
		out[name] = refs
	}
	return out
}

// runsSummary run 投影摘要（State() 同一查询——计数全量投影 + 最近 10 条 run 行瘦身；
// #168：闸锚挂起 run 全量并入 recent——审批中心按 run 锚建卡不能漏在途挂起行，
// 同 Workflow 多 run（#484/#492）时旧窗口只留最近 10 条会丢待批 run）。
func runsSummary(st workflow.RunState) map[string]any {
	return runsSummaryWithScheme(st, nil)
}

func runsSummaryWithScheme(st workflow.RunState, sch *scheme.Scheme) map[string]any {
	recent := st.Runs
	if len(recent) > 10 {
		recent = recent[len(recent)-10:]
	}
	// 挂起 run 补齐：最近窗之外的 suspended/AwaitingApproval run 仍须出现在审批屏。
	seen := map[int64]bool{}
	for _, r := range recent {
		seen[r.Run] = true
	}
	for _, r := range st.Runs {
		if seen[r.Run] || (r.Status != workflow.RunSuspended && workflow.Phase(r.Phase) != workflow.AwaitingApproval) {
			continue
		}
		seen[r.Run] = true
		recent = append(recent, r)
	}
	rows := make([]map[string]any, 0, len(recent))
	for _, r := range recent {
		item := map[string]any{
			"run": r.Run, "workflow": r.Workflow, "phase": r.Phase, "status": r.Status,
			"eventId": r.EventID, "involved": r.Involved, "agent": r.Agent,
			// #168：owner/suspendWhy 随行——审批卡锚（Workflow/<owner>/<wf>）与非闸挂起
			// 过滤（fanout/service/self-approve）在快照窗口内与 /v1/workflows/runs 同口径。
			"owner": r.Owner, "suspendWhy": r.SuspendWhy,
			"startedAt": r.StartedAt.UTC().Format(time.RFC3339Nano),
		}
		if review := workflow.ReviewForRun(r); review != nil {
			review.Format(sch)
			item["approvalReview"] = review
		}
		rows = append(rows, item)
	}
	return map[string]any{
		"started": st.Started, "dropped": st.Dropped, "advances": st.Advances,
		"braked": st.Braked, "capped": st.Capped, "disabled": st.Disabled,
		"count": len(st.Runs), "recent": rows,
	}
}

// tasksRowsSnapshot Task 简表（GET /v1/tasks 同一查询语义：List+taskRowOf+sortTasks，
// 无过滤参数——首屏全量口径）。#356：runs 非终态投影同面聚合（与 GET /v1/tasks 的
// #184 union 同一函数——两读面单源，快照首屏 run 行不再缺席；faces 缺席=零 union ）。
func tasksRowsSnapshot(objects ObjectSource, sch *scheme.Scheme, runs RunFace, runStore RunRecordStore) []taskRow {
	// issue #437 nil 闸：sch 缺席=空简表（与 kind 未注册同形态）。
	if sch == nil {
		return []taskRow{}
	}
	if _, err := sch.Lookup(taskKind); err != nil {
		return []taskRow{} // kind 未注册=空简表（scheme 闸门语义与路由面同口径）
	}
	objs, err := objects.List(context.Background(), taskKind, "")
	if err != nil {
		return []taskRow{} // 读面降级
	}
	rows := make([]taskRow, 0, len(objs))
	for _, o := range objs {
		row := taskRowOf(o.Name, o.Scope, o.ResourceVersion, o.Content)
		if row.Source == "" {
			row.Source = taskSourceTask // 既有源 chip 显式化（#184 聚合扩源代际形态）
		}
		rows = append(rows, row)
	}
	if runs != nil {
		rows = append(rows, runTaskRows(mergedRunState(runs, runStore))...)
	}
	sortTasks(rows)
	return rows
}

// proposalsRowsSnapshot Proposal 简表（GET /v1/proposals 同一查询语义）。
func proposalsRowsSnapshot(objects ObjectSource, sch *scheme.Scheme) []proposalRow {
	// issue #437 nil 闸：sch 缺席=空简表。
	if sch == nil {
		return []proposalRow{}
	}
	if _, err := sch.Lookup(proposalKind); err != nil {
		return []proposalRow{}
	}
	objs, err := objects.List(context.Background(), proposalKind, "")
	if err != nil {
		return []proposalRow{}
	}
	rows := make([]proposalRow, 0, len(objs))
	for _, o := range objs {
		rows = append(rows, proposalRowOf(o.Name, o.Scope, o.ResourceVersion, o.Content))
	}
	sortProposals(rows)
	return rows
}

// metricsItems 数据面指标清单投影（GET /v1/metrics 同一构造）。
func metricsItems(m MetricsFace) []map[string]any {
	items := []map[string]any{}
	for _, name := range m.Metrics() {
		items = append(items, map[string]any{"name": name, "samples": m.Count(name)})
	}
	return items
}

// stripGeneratedAt 拷贝去掉 generatedAt 键（diff 基线——重算时刻不产生 patch 噪音）。
func stripGeneratedAt(snap map[string]any) map[string]any {
	out := make(map[string]any, len(snap))
	for k, v := range snap {
		if k == snapshotKeyGeneratedAt {
			continue
		}
		out[k] = v
	}
	return out
}
