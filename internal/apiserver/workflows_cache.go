// workflows_cache.go —— GET /v1/workflows 读面快照缓存（issue #420 P0 回归修复）。
//
// 根因（115 产线 be82767 实证）：`GET /v1/workflows` 的聚合链在请求路径上同步触碰
// 引擎两把热锁（TriggerHub.mu / RunLog.mu）与两处全量扫描（opslog.GroupEvents ×2 每次扫
// 至 20000 行；applyLog.QueryApplies 全表）。而引擎写路径是「锁内嵌套+锁内 IO」结构：
// trigger.go recordLocked 持 hub.mu 同步调 StartRun/Advance（内层再取 RunLog.mu 并逐 run
// persistAppend 入库），advance.go/run.go Advance・SweepStaleSuspended 持 RunLog.mu 做运行环全量
// 扫描+逐行入库。写路径任一拍在 IO 上滞留（单连接池排队/入库重试），hub.mu 即被长期占住，
// 所有 State() 读面（/v1/triggers、/v1/workflows/runs/summary、本面）全部无限期挂死——
// 产线实证 >240s 零字节（http code 000），同机 /v1/scheme、/v1/objects 毫秒级 200。
//
// 修复形态（读面自治，零改引擎语义）：聚合投影移出请求路径——
//
//	① 路由注册即启动**单只**后台刷新 goroutine（先刷后歇）：阻塞发生在后台 goroutine 里，
//	   不随请求堆积（引擎锁被占住时最多挂起一只 goroutine，读面照常出旧快照）；
//	② handler 只读快照原子投递（RWMutex 快照替换，持锁纳秒级）——任何时刻 ≤100ms 出响应；
//	③ 冷启动兜底：快照未就绪时做一次 ≤100ms 预算的内联尝试（goroutine + select 超时），
//	   超预算=200 + stale:true + refreshing:true 诚实缺面形态（console 下轮轮询即得全量），
//	   绝不阻塞、绝不 5xx、绝不编造行。
//
// 快照载荷=原 handler 全量形态原样搬入 buildWorkflowsPayload（单点构造零双源），另增
// cachedAt / stale 两个代际判别键（新载荷键=代际判别器惯例）。
package apiserver

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// workflowsRefreshInterval 快照后台刷新周期（console 轮询粒度秒级，10s 足够新鲜）。
const workflowsRefreshInterval = 10 * time.Second

// workflowsFreshWindow 快照新鲜窗（0=每请求都尝试内联重采：face 健康时出与旧实现完全一致
// 的现读投影——本面是 console 行集权威读面，零退化；快照只在 face 慢/被引擎锁占住时兜底）。
const workflowsFreshWindow = 0

// workflowsColdBudget 请求面内联重采预算（需求红线：请求路径绝不阻塞 >100ms）。
const workflowsColdBudget = 100 * time.Millisecond

// workflowsWarmBudget 装配期预热等待预算（New 时同步等首刷一小段——正常部署首请求即得
// 全量快照；face 慢/锁被占=超预算放行走冷启动形态，启动只多等这一段）。
const workflowsWarmBudget = 900 * time.Millisecond

// workflowsCache GET /v1/workflows 快照缓存（单写多读——后台单只 goroutine 写，handler 读）。
type workflowsCache struct {
	display    runtimestore.DisplayStore
	mu         sync.RWMutex
	snapshot   map[string]any
	at         time.Time
	refreshing atomic.Bool // 引擎锁被占住时后台刷新滞留的可见形态
	attempting atomic.Bool // 请求面内联重采单飞闸——阻塞 face 上请求堆积时 goroutine 不发散
}

// newWorkflowsCache 构建缓存并启动后台刷新（先刷后歇——注册即预热门；face 缺席=快照恒空
// 缺面形态，零 goroutine 空运行风险照旧收口在 collect 内 nil 判）。
func newWorkflowsCache(sch *scheme.Scheme, objects ObjectSource, runs RunFace, triggers TriggerFace, eventLog EventLogFace, applyLog ApplyLogFace, stores ...runtimestore.DisplayStore) *workflowsCache {
	c := &workflowsCache{}
	if len(stores) > 0 {
		c.display = stores[0]
	}
	go func() {
		for {
			snap := buildWorkflowsPayload(context.Background(), sch, objects, runs, triggers, eventLog, applyLog, c.display)
			c.refreshing.Store(false)
			c.mu.Lock()
			c.snapshot, c.at = snap, time.Now()
			c.mu.Unlock()
			time.Sleep(workflowsRefreshInterval)
		}
	}()
	// 装配期预热：正常部署下首刷毫秒级完成——同步等一小段，首请求即得全量快照（console
	// 首屏不落 stale 形态）；face 慢/被引擎锁占住=超预算放行，请求面冷启动形态兜底。
	for start := time.Now(); time.Since(start) < workflowsWarmBudget; time.Sleep(5 * time.Millisecond) {
		if _, _, ok := c.snapshotNow(); ok {
			break
		}
	}
	return c
}

// snapshot 取当前快照（无=nil——调用方走冷启动兜底）。
func (c *workflowsCache) snapshotNow() (map[string]any, time.Time, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.snapshot == nil {
		return nil, time.Time{}, false
	}
	return c.snapshot, c.at, true
}

// serveWorkflowsFace GET /v1/workflows 出口（延迟预算=workflowsColdBudget，任何路径不超）：
//   - 快照新鲜窗内 → 快照快投（纳秒级）；
//   - 快照过期/缺席 → 内联重采（goroutine+select ≤100ms；快 face 毫秒级完成=近实时出全量，
//     与旧实现「现读」语义等价；face 被引擎锁占住 → 预算内离场，出上一份好快照 stale:true，
//     无快照=冷启动诚实缺面形态）。
//     单飞闸：内联重采同时至多一只——阻塞 face 上 console 多页轮询请求堆积时 goroutine 不发散，
//     后到请求直接走 stale 形态（它们本就得等下一份快照）。
func (c *workflowsCache) serveWorkflowsFace(w http.ResponseWriter, sch *scheme.Scheme, objects ObjectSource, runs RunFace, triggers TriggerFace, eventLog EventLogFace, applyLog ApplyLogFace) {
	snap, at, have := c.snapshotNow()
	if have && time.Since(at) < workflowsFreshWindow {
		c.serveSnapshot(w, snap, at)
		return
	}
	if c.attempting.CompareAndSwap(false, true) {
		defer c.attempting.Store(false)
		type result struct{ payload map[string]any }
		ch := make(chan result, 1)
		go func() {
			ch <- result{buildWorkflowsPayload(context.Background(), sch, objects, runs, triggers, eventLog, applyLog, c.display)}
		}()
		select {
		case r := <-ch:
			now := time.Now()
			c.mu.Lock()
			c.snapshot, c.at = r.payload, now
			c.mu.Unlock()
			c.serveSnapshot(w, r.payload, now)
			return
		case <-time.After(workflowsColdBudget):
			// 预算尽：face 慢/锁被占——出上一份好快照（有）或冷启动缺面形态（无）。
		}
	}
	c.refreshing.Store(true)
	if have {
		out := clonePayloadTop(snap)
		out["cachedAt"] = at.UTC().Format(time.RFC3339Nano)
		out["stale"] = true // 诚实标注：快照过期但仍出（可用性优先，下一轮刷新自愈）
		writeJSON(w, http.StatusOK, out)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count": 0, "window": "24h", "scanned": int64(0), "scanCapped": false,
		"aliases": sch.WorkflowAliases(), "adapters": sch.WorkflowAdapters(), "llm": sch.LLMRuntime(),
		"nodeUnits":     workflow.NodeUnits(sch),
		"connectopsRun": sch.FacesOver(scheme.FacesConfig{}).ConnectOpsRun == "on",
		"workflows":     []map[string]any{},
		"stale":         true, "refreshing": true, // 诚实缺面：行集不编造，后台刷新完成前每请求同形态
	})
}

// serveSnapshot 快照出站（顶层浅拷贝+代际键；行切片只读共享——本面恒序列化输出）。
func (c *workflowsCache) serveSnapshot(w http.ResponseWriter, snap map[string]any, at time.Time) {
	out := clonePayloadTop(snap)
	out["cachedAt"] = at.UTC().Format(time.RFC3339Nano)
	out["stale"] = false
	writeJSON(w, http.StatusOK, out)
}

// clonePayloadTop 快照顶层浅拷贝（workflows 行切片只读共享——本面恒序列化输出，无原地改写）。
func clonePayloadTop(snap map[string]any) map[string]any {
	out := make(map[string]any, len(snap)+2)
	for k, v := range snap {
		out[k] = v
	}
	return out
}

// buildWorkflowsPayload GET /v1/workflows 载荷构造器（原 handler 内联体原样上提——快照
// 后台刷新与冷启动内联尝试同一构造器零双源）。
func buildWorkflowsPayload(ctx context.Context, sch *scheme.Scheme, objects ObjectSource, runs RunFace, triggers TriggerFace, eventLog EventLogFace, applyLog ApplyLogFace, stores ...runtimestore.DisplayStore) map[string]any {
	var displays map[string]runtimestore.WorkflowDisplay
	if len(stores) > 0 && stores[0] != nil {
		displays, _ = stores[0].WorkflowDisplays()
	}
	rows, scanned, capped := collectWorkflowRowsWithScheme(ctx, sch, objects, runs, triggers, eventLog, applyLog)
	var directory sessionpolicy.WorkflowDirectory
	if len(rows) > 0 && sch != nil && sch.ReadAdmitted("RuleScheme") {
		directory = sessionpolicy.ReadWorkflowDirectory(ctx, objects)
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		specMap, rawYaml, primaryScope, primaryRV := primaryWfSpecAndRaw(row.Name, row.Objects)
		objectsJSON := workflowObjectsJSON(row.Objects)
		for i, o := range row.Objects {
			applyWorkflowDisplay(objectsJSON[i], displays, o.Scope, row.Name)
			if e, ok := directory.Entries["Workflow/"+o.Scope+"/"+row.Name]; ok && e.Revision == o.ResourceVersion && e.DesignKey != "" {
				objectsJSON[i]["designKey"] = e.KeyForDesign()
			}
		}
		items = append(items, map[string]any{
			"name": row.Name, "title": row.Title, "specSource": row.SpecSource, "phases": row.Phases,
			"objects": objectsJSON, "effective": row.Effective,
			"latest": row.Latest, "runsTotal": row.RunsTotal, "runs24h": row.Runs24h,
			"pendingApprovals": row.PendingApprovals,
			"execution":        row.Execution, // v0.49 R-7 执行模型绑定面（新载荷键=代际判别器）
			// v0.55 R-9 构建生效链判别面（console-adoption.md §1.29——骨架 rv ↔ 绑定 apply 行
			// rv 对账+骨架节点接线投影；新载荷键=代际判别器）。
			"reconcile":        row.Reconcile,
			"executionFlow":    flowNodesJSON(row.Reconcile),
			"executionDigest":  executionDigest(row.Reconcile),
			"executionHistory": workflowHistoryRef(row),
			// 2026-11-27 Scheme 解释器声明投影（供前端全节点可视化配置器直读直编）
			// #476：builtin 注册表在册名同 undeletable——
			// scheme 声明与代码注册表并集，任一命中即保护。
			"undeletable":               sch.IsUndeletableWorkflow(row.Name) || workflow.IsBuiltin(row.Name) || isBuiltinWorkflow(objects, row.Name),
			"immutableNodes":            row.Name == "core-system-developer-loop" && specMap["immutableNodes"] != false,
			schemelib.EnvelopeFieldSpec: specMap,
			"rawYaml":                   rawYaml,
			"primaryScope":              primaryScope,
			"primaryRv":                 primaryRV,
		})
		if row.SpecSource != "" || len(row.Objects) > 0 {
			applyWorkflowDisplay(items[len(items)-1], displays, primaryScope, row.Name)
		}
		if entry, ok := directory.Entries["Workflow/"+primaryScope+"/"+row.Name]; ok && entry.Revision == primaryRV {
			items[len(items)-1]["catalog"] = entry
		}
	}
	return map[string]any{
		"count": len(items), "window": "24h",
		"scanned": scanned, "scanCapped": capped, // 计数=有界窗如实标注
		"aliases":  sch.WorkflowAliases(),
		"adapters": sch.WorkflowAdapters(),
		"llm":      sch.LLMRuntime(),
		// 2026-11-28 #21：connectops 引擎挂接态现读投影（与 cmd/cored 装配同一
		// CORE_SYSTEM_CONNECTOPS_RUN=on 判据）——决策面执行状态三值（bound/partial/
		// unbound）的引擎门输入。缺席/on 之外的取值一律 false。
		"nodeUnits":      workflow.NodeUnits(sch),
		"connectopsRun":  sch.FacesOver(scheme.FacesConfig{}).ConnectOpsRun == "on", // #270 B5
		"workflows":      items,
		"designSections": directory.Sections,
	}
}
