// routes_workflow.go —— workflow/触发域路由组（R-ENG-7 server.go 拆分：纯搬家零语义变化——
// 触发骨架/派发决策/run/送达/唤醒/派单投影/workflow 聚合面自 server.go 原位迁入，handler 体
// 逐字节保持不动；装配与公共 helper 仍在 server.go）。
package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/metricsinfo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheduler"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// registerWorkflowRoutes workflow/触发域路由注册（纯搬家）。
func registerWorkflowRoutes(d *deps, mux *http.ServeMux) {
	triggers := d.triggers
	runs := d.runs
	deliveries := d.deliveries
	wakes := d.wakes
	objects := d.objects
	o := d.o
	dispatch := o.dispatch
	serviceSpawns := o.serviceSpawns
	serviceSpawnHealth := o.serviceSpawnHealth
	cliSpawns := o.cliSpawns // issue #324：openai CLI 启动投影读面
	eventLog := o.eventLog
	applyLog := o.applyLog
	runStore := o.runStore // #182 持久投影读面
	sch := d.sch           // 仅判定 run 可见性读面（proposal judge-run-visibility——RunGovernance 每次请求现读，Replace 后下一请求生效）
	inbox := o.inbox
	// 触发骨架面（cored-bridge.md §2.3；dispatch 接线：第二段 v0.12 订阅面动态化 →
	// 第三段 v0.13 引擎主体第一段 owner 解析激活）：GET 恒开——
	// 「apply 落面→事件→订阅收到留痕」主干第一段的机械可验查询面；
	// types=dispatch 表推导订阅集合（"*"=通配），records 携命中行投影 route/cc/for/owner
	// （全表未命中=dead-letter，死信兜底可见）。留痕是进程内观测面（账本=event_log 归档）；
	// 写面关断不影响本端点（received=0 照常 200）。
	mux.HandleFunc("GET /v1/triggers", func(w http.ResponseWriter, _ *http.Request) {
		if triggers == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "触发骨架未接线"})
			return
		}
		st := triggers.State()
		writeJSON(w, http.StatusOK, triggersPayload(st))
	})
	// 派发决策查询面（§2.3 v0.13 引擎主体第一段 → v0.14 第二段增执行投影）：对当前 dispatch
	// 表快照回答「这一事件若到达会路由到哪、由谁执行」——纯决策（零事件注入、零留痕、零派发），
	// 投影 {type, involved, matched, route, cc, for, owner, row, execution}；row=命中表行号（0 起），
	// 全表未命中 row=-1 且 route=dead-letter（合成死信，execution.route.executor=none）。
	// owner:<字面量> 谓词的 live 机械探针落点（无事件注入面也能验证 owner 解析命中）；
	// execution={route:{executor,target,wired}, cc:{…}}=route/cc 目标执行面绑定投影
	// （映射表家族收编，未知目标=unbound 缺口可见；wired=执行面接线态，装配层登记前恒 false）。
	mux.HandleFunc("GET /v1/triggers/resolve", func(w http.ResponseWriter, r *http.Request) {
		if triggers == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "触发骨架未接线"})
			return
		}
		typ := r.URL.Query().Get("type")
		if typ == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺 type 查询参数（决策必须有事件类型）"})
			return
		}
		involved := r.URL.Query().Get("involved") // 可缺省（解析为空 owner，决策照常给出）
		d := triggers.Resolve(typ, involved)
		writeJSON(w, http.StatusOK, map[string]any{
			"type": typ, "involved": involved, "matched": d.Matched,
			"route": d.Route, "cc": d.CC, "for": d.For, "owner": d.Owner, "row": d.Row,
			"execution": map[string]any{"route": d.Exec, "cc": d.CCExec},
		})
	})
	// 对账 run 投影面（§2.3 v0.15 引擎主体第三段——真实启动第一子段：workflow 触发面接线；
	// v0.23 相位推进器首段：受理即启动——引擎单步迁移判定随受理同轮完成，builtin run
	// phase=声明第二相位∧status=running；v0.25 显式迁移表首段：载荷新增 transitions=物化
	// 声明表行投影（新载荷键=代际判别器）；v0.26 异步推进首段：载荷新增 advances=累计异步
	// 推进计数（新载荷键=代际判别器）；v0.28 对象源相位投影与判定接线：object 源 run 相位/
	// 状态随对象自声明 spec 参与同一表驱动判定——未声明 phases=零投影口径不变）。run 出现 ≠
	// 对账执行完毕口径不变。旧构建（face 缺席）经兜底 handler 返回 405=代际判别器
	//（与 loop-13 固化口径一致）。
	// GET /v1/workflows/runs/summary —— 轻量计数面（2026-12-04：/v1/workflows/runs 全量响应
	// 达 12k 条/数十 MB，corectl 的 loop 安全阀读不动；这里只返「按状态计数 + 在途数」）。
	mux.HandleFunc("GET /v1/workflows/runs/summary", func(w http.ResponseWriter, _ *http.Request) {
		if runs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "run 投影面未接线"})
			return
		}
		st := runs.State()
		byStatus := map[string]int{}
		inflight := 0
		terminal := map[string]bool{} // #398/#400 终态闭合集单点声明（workflow.IsTerminalRunStatus 同源——本 map 仅保签名形状）
		for _, st := range workflow.RunTerminalStatuses() {
			terminal[st] = true
		}
		for _, r := range st.Runs {
			stt := r.Status
			if stt == "" {
				stt = "unknown"
			}
			byStatus[stt]++
			if !terminal[stt] {
				inflight++
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"total":    len(st.Runs),
			"inflight": inflight,
			"byStatus": byStatus,
		})
	})
	mux.HandleFunc("GET /v1/work-reports", d.serveWorkReports)
	mux.HandleFunc("GET /v1/workflows/runs", func(w http.ResponseWriter, r *http.Request) {
		if runs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "run 投影面未接线"})
			return
		}
		// #246 trigger_seq 事件时刻兜底：startedAt 零值时按「history 首条 at →
		// trigger_seq 对应事件时刻 → unknown」退化，不拿查询时刻谎称起始时刻。
		triggerAt := triggerRecordAt(triggers)
		// proposal judge-run-visibility：仅判定 run 列表默认可见性（scheme 每次请求现读——
		// sch.Replace 后下一请求生效零重启）。collapse=true（default-hidden 或未配置）时
		// 逐行现算 judgeOnly 证据并关掉 store Slim 读（证据需 history 轨迹——页行有界
		// limit≤2000，代价可控）；default-visible=完整列表（声明残缺 fail-open 保留记录）。
		judgeGov := sch.RunGovernance()
		judgeOnlyMode := judgeGov.JudgeOnlyVisibility
		judgeOnlyCollapse := judgeGov.JudgeOnlyCollapse()
		if r.URL.Query().Get("view") == "workspace" {
			d.serveWorkspaceRuns(w, r, judgeOnlyCollapse, judgeOnlyMode, triggerAt)
			return
		}
		// #338：默认路径（无 source）自动等价 source=store——console 每次进页拖 168MB
		// 的根因是内存环全脂投影吞掉 #313 的瘦投影/分页参数。取舍：store 已是全量账且
		// 支持过滤下推，内存环唯一不可替代的价值是「在途 run 的低延迟热形态」——故默认
		// 路径=store 瘦分页 ∪ 内存环**在途**（非终态）run 热覆盖；全量脂投影仅显式
		// full=1（旧合并读面原样保留，显式逃逸阀）。source=store 显式形态语义不变。
		// #182 持久投影读面（?source=store&since=&limit=&workflow=&full=）：内存 run 环容量有限只留
		// 新代，持久层 rt_run_records 才是全量账（启动装载已有，写穿透已有）——
		// 读面分页读全量，run 升序、since 游标、next 游栀随行；面缺席=400 显式形态不静默。
		// #313：?workflow=<name>=store 侧下推过滤（详情页不再拉全库前端自滤）；默认瘦投影
		// （history/llmSnapshots/rawSessions/interventions/nodeArtifacts/relations 不投影——
		// 详情按需走 /v1/workflows/runs/{run}/trace 单 run 面），full=1 显式回全量形态。
		// #338：pageSize=limit 别名（既有调用形态不破）；run=<n>/status=<s> 维下推。
		srcStore := r.URL.Query().Get("source") == "store"
		defaultStore := r.URL.Query().Get("source") == "" && r.URL.Query().Get("full") != "1"
		if (srcStore || defaultStore) && runStore != nil {
			if runStore == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "run 持久投影存储未接线（WithRunRecordStore 缺席）"})
				return
			}
			since := int64(0)
			if v := r.URL.Query().Get("since"); v != "" {
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil || n < 0 {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "非法 since 游标"})
					return
				}
				since = n
			}
			limit := 500
			// #338 pageSize=limit 别名（console 列表调用既有形态下推用）；两者同现=limit 优先。
			limitRaw := r.URL.Query().Get("limit")
			if limitRaw == "" {
				limitRaw = r.URL.Query().Get("pageSize")
			}
			if limitRaw != "" {
				n, err := strconv.Atoi(limitRaw)
				if err != nil || n <= 0 || n > 2000 {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "非法 limit（1..2000）"})
					return
				}
				limit = n
			}
			// #338 run/status 维过滤（按号现读与状态筛下推——不再全库窗口前端自滤）。
			runFilter := int64(0)
			if v := r.URL.Query().Get("run"); v != "" {
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil || n <= 0 {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "非法 run 号"})
					return
				}
				runFilter = n
			}
			statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
			// #393 搜索词下推（q=）：workflow 名/run 号/title/involved 全字匹配——列表页搜索
			// 不再受前端窗口限制（run 29768/daily-page-audit 窗口外仍命中）。
			qSearch := strings.TrimSpace(r.URL.Query().Get("q"))
			if len(qSearch) > 64 {
				qSearch = qSearch[:64] // 搜索词有界（防 LIKE 长词拖库）
			}
			// #313 workflow 维过滤 + 瘦投影形态（full=1=显式全量；瘦投影默认开）。
			// before=N=反向真分页（降序页，run<N——「加载更早」；与 since 互斥，before 优先）。
			wfName := strings.TrimSpace(r.URL.Query().Get("workflow"))
			full := r.URL.Query().Get("full") == "1"
			recovery := r.URL.Query().Get("recovery") == "1"
			before := int64(0)
			if v := r.URL.Query().Get("before"); v != "" {
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil || n <= 0 {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "非法 before 游标"})
					return
				}
				before = n
			}
			// Recovery reads a bounded recent page of local histories and returns only incident evidence.
			if recovery && (before == 0 || limit > 200) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "恢复工作台需要 before 游标，且最多读取 200 条"})
				return
			}
			fetch := func(l int, cur int64, bfr int64) ([]runtimestore.RunRow, error) {
				if qs, ok := runStore.(RunQueryStore); ok {
					return qs.ListRunsQuery(runtimestore.RunQuery{Workflow: wfName, Run: runFilter, Status: statusFilter, Q: qSearch, Since: cur, Before: bfr, Limit: l, Slim: !full && !recovery && !judgeOnlyCollapse})
				}
				// 旧实现（无下推能力）：页扫 + 内存过滤（before 反向页=取尾窗口内存裁剪——
				// 行为不劣化于改造前）。
				if wfName == "" && bfr == 0 && runFilter == 0 && statusFilter == "" && qSearch == "" {
					return runStore.ListRuns(l, cur)
				}
				out := []runtimestore.RunRow{}
				scan := cur
				for page := 0; page < 64; page++ {
					rows, err := runStore.ListRuns(runStoreMergePage, scan)
					if err != nil {
						return nil, err
					}
					if len(rows) == 0 {
						break
					}
					for _, rr := range rows {
						if bfr > 0 && rr.Run >= bfr {
							continue
						}
						if wfName != "" && rr.Workflow != wfName {
							continue
						}
						if runFilter > 0 && rr.Run != runFilter {
							continue
						}
						if statusFilter != "" && rr.Status != statusFilter {
							continue
						}
						// #393 搜索词兜底过滤（旧 store 无下推能力时的内存匹配——同形态）。
						if qSearch != "" && !legacyRowMatchesQ(rr, qSearch) {
							continue
						}
						out = append(out, rr)
					}
					if len(rows) < runStoreMergePage {
						break
					}
					scan = rows[len(rows)-1].Cursor
				}
				if bfr > 0 {
					if len(out) > l {
						out = out[len(out)-l:] // 最靠 before 的 l 条
					}
					for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 { // 降序输出
						out[i], out[j] = out[j], out[i]
					}
				} else if len(out) > l {
					out = out[:l] // 升序页取头 l 条
				}
				return out, nil
			}
			rows, err := fetch(limit, since, before)
			if err != nil {
				log.Printf("[apiserver] GET /v1/workflows/runs store read failed: %v", err)
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "run 持久投影读取失败"})
				return
			}
			// #313 反向真分页页（before=N）：降序输出 + hasMore/next=页尾最小 run（下页
			// before 锚）——「加载更早」不再靠 since 升序盲翻。尾窗逻辑不适用（跳过）。
			if before > 0 {
				var next int64
				if len(rows) > 0 {
					next = rows[len(rows)-1].Cursor
				}
				hasMore := false
				if next > 0 {
					if more, err2 := fetch(1, 0, next); err2 == nil && len(more) > 0 {
						hasMore = true
					}
				}
				payload := runsStorePayloadBefore(rows, !full, hasMore, next)
				enrichPendingReviews(payload, runs)
				applyJudgeOnlyRows(payload, rows, judgeOnlyCollapse)
				applyJudgeOnlyMeta(payload, judgeOnlyCollapse, judgeOnlyMode)
				if recovery {
					items, _ := payload["runs"].([]map[string]any)
					for i, row := range rows {
						if i < len(items) {
							projectRecoveryEvidence(items[i], row)
						}
					}
				}
				writeJSON(w, http.StatusOK, payload)
				return
			}
			// 2026-12-05 用户令修正：无 since 游标（首屏/详情页查询）返回**最新窗口**——
			// 原实现升序取头，limit=200 恒得最老 200 条（run 88..287），新 run 全部
			// 「不在册」（run 25904/25953 详情页空白实证）。取尾窗口保持升序输出
			// （游标语义不变；有 since=翻页升序照旧）。
			if since == 0 && len(rows) == limit && limit < 2000 {
				tail := rows
				for {
					more, err2 := fetch(2000, tail[len(tail)-1].Cursor, 0)
					if err2 != nil || len(more) == 0 {
						break
					}
					tail = append(tail, more...)
					if len(more) < 2000 {
						break
					}
				}
				if len(tail) > limit {
					tail = tail[len(tail)-limit:]
				}
				rows = tail
			}
			// #338 默认路径（无 source）补充内存环在途 run 热覆盖——store 写穿透有入库
			// 延迟，推进中的 run 以环内形态为准（终态 run 运行环外挤出席，store 基线已覆盖）。
			if defaultStore && before == 0 {
				payload := runsStorePayloadSlimWith(rows, triggerAt, !full)
				enrichPendingReviews(payload, runs)
				applyJudgeOnlyRows(payload, rows, judgeOnlyCollapse)
				mergeInflightRunItems(payload, runs, wfName, runFilter, statusFilter, triggerAt)
				applyJudgeOnlyMeta(payload, judgeOnlyCollapse, judgeOnlyMode)
				writeJSON(w, http.StatusOK, payload)
				return
			}
			payload := runsStorePayloadSlimWith(rows, triggerAt, !full)
			enrichPendingReviews(payload, runs)
			applyJudgeOnlyRows(payload, rows, judgeOnlyCollapse)
			applyJudgeOnlyMeta(payload, judgeOnlyCollapse, judgeOnlyMode)
			writeJSON(w, http.StatusOK, payload)
			return
		}
		// #182 默认读面=内存环 ∪ 持久投影（持久为基线、内存覆盖热数据）——console
		// 审批页读本面建 run 卡，运行环外 suspended/AwaitingApproval run 不得缺席。
		// #338：本面仅存于两条兜底路——full=1 显式全量脂（逃逸阀原样）；或 runStore
		// 未接线的降级（此时瘦投影在载荷层裁重键，形态同 store 瘦面）。
		st := mergedRunState(runs, runStore)
		payload := runsPayloadWith(st, triggerAt)
		applyJudgeOnlyMeta(payload, judgeOnlyCollapse, judgeOnlyMode)
		if r.URL.Query().Get("full") != "1" {
			payload = slimRunsPayload(payload)
		}
		writeJSON(w, http.StatusOK, payload)
	})
	// service 启动投影面（2026-11-27 service session 裁决「builtin 的 service 的 agent 可以用
	// session 来解决。突破下限制」——workflow.md §1.3）：run 落 unit=service 节点挂起
	// （suspendWhy=service）+ 为 service 的 agent 开执行 session 的启动投影逐条可查
	// （run/节点/服务/op/agent/上下文字段/状态/会话锚）。启动投影出现 ≠ session 已执行完毕
	// （诚实投影与 run/唤醒面同口径）。face 缺席=503（防御面）；旧构建 405 兜底=代际判别器。
	mux.HandleFunc("GET /v1/workflows/service-spawns", func(w http.ResponseWriter, _ *http.Request) {
		if serviceSpawns == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "service 启动投影面未接线（ServiceSpawner 未挂接——零翻转口径）"})
			return
		}
		st := serviceSpawns.State()
		payload := map[string]any{
			"spawned": st.Spawned, "dropped": st.Dropped, "records": st.Records,
		}
		// #247 桥端口活性/一致性检查项（巡检/控制台一眼可见 addr 漂移）：现场 1s TCP
		// 探测 env/file 两候选，bridge.reachable=false 即 spawn 桥当前不可投递；
		// bridge.consistent=false 即 env 与 addr 文件不一致（端口漂移信号）。
		if serviceSpawnHealth != nil {
			payload["bridge"] = serviceSpawnHealth()
		}
		writeJSON(w, http.StatusOK, payload)
	})
	// openai CLI 启动投影面（issue #324 feat(agent)——agent 执行单元支持 openai CLI 作为
	// LLM provider）：run 落 provider=openai-cli 的 unit=agent 节点挂起（suspendWhy=agent-cli）
	// + openai CLI 会话启动投影逐条可查（run/节点/provider/上下文字段/状态/会话锚/**登录
	// URL 透出锚**——登录 URL 随投影在案，console/事件流同源展示可点完成认证）。启动投影
	// 出现 ≠ CLI 会话已执行完毕（诚实投影与 service 启动面同口径）。face 缺席=503（防御面）。
	mux.HandleFunc("GET /v1/workflows/agent-cli-spawns", func(w http.ResponseWriter, _ *http.Request) {
		if cliSpawns == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "openai CLI 启动投影面未接线（OpenAICLISpawns 未挂接——零翻转口径）"})
			return
		}
		st := cliSpawns.State()
		writeJSON(w, http.StatusOK, map[string]any{
			"spawned": st.Spawned, "dropped": st.Dropped, "records": st.Records,
		})
	})
	// 送达投影面（§2.3 v0.16 引擎主体第四段——真实启动第二子段：notification 送达面接线；
	// v0.17 收尾：受理后的真实通道出站挂接——status 翻转 accepted→sent/failed + 出站留痕）：
	// 执行面=notification 且装配层已接线的绑定（route 主路与 cc 旁路，origin 维度留痕）推进为
	// 一条送达投影（送达已受理+通道投影；出站注入后异步翻转终态，未注入恒 accepted）。
	// 旧构建（face 缺席）经兜底 handler 返回 405=代际判别器（与 runs 面同口径）；
	// 新代新增载荷键 sent/failed/attempts/completedAt（恒在）与 error（有错才在）——
	// 键的出现/缺席=代际判别器（loop-16 口径）。
	mux.HandleFunc("GET /v1/notifications/deliveries", func(w http.ResponseWriter, _ *http.Request) {
		if deliveries == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "送达投影面未接线"})
			return
		}
		st := deliveries.State()
		writeJSON(w, http.StatusOK, deliveriesPayload(st))
	})
	// 唤醒投影面（§2.3 v0.18 引擎主体第五段——真实启动第三子段：agent 触发面接线）：
	// 执行面=agent（`<p>-agent` 族：root-agent/parent-agent）且装配层已接线的绑定（route
	// 主路与 cc 旁路，origin 维度留痕）推进为一条唤醒投影（唤醒已受理+agent 锚投影；
	// 唤醒投影出现 ≠ agent 会话已启动——诚实投影与 run/送达面同口径）。Escalate→root-agent
	// 行的机械观察点。旧构建（face 缺席）经兜底 handler 返回 405=代际判别器（runs/送达面
	// 同口径）。
	mux.HandleFunc("GET /v1/agents/wakes", func(w http.ResponseWriter, _ *http.Request) {
		if wakes == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "唤醒投影面未接线"})
			return
		}
		st := wakes.State()
		writeJSON(w, http.StatusOK, wakesPayload(st))
	})
	// 派单受理投影面（v0.50 R-8——workflow-runtime.md §11.2 启动形态首段；v0.51 扩展=第二触发源
	// Proposal 批准派单）：骨架物化动作（created|updated——「该版本实现未落」的机械签名，kind=workflow）
	// 与 Proposal 批准入库（action=approved，kind=proposal——concepts/proposal.md 规则 2）→
	// apply-workflow 锚派单受理投影；noop/skipped 不派单（无新实现可做）。载荷 {count, accepted,
	// dropped, dispatches}，行含 kind/agent/status/autoLevel/action/锚/rv/eventId（kind=workflow 行含
	// workflow/connector；kind=proposal 行含 proposal/title/summary/acceptance/priority/proposer——
	// 键恒在投影，空值=不适用）。**派单受理 ≠ agent 会话已启动**（诚实投影与 wake 面同口径：真实启动=
	// dsh 会话挂载/agent-session 域，declared-deferred）；进程内环（观测面非账本——持久态=骨架对象
	// execution.skeleton=true+apply_log 审计+Proposal 状态机，重启归零=幂等重入不重复派单）。
	// face 缺席=503（防御面，装配层 --allow-apply 随 flowbind/proposal 注入）；旧构建（路由未注册）
	// 经兜底 handler 405=代际判别器。
	mux.HandleFunc("GET /v1/agents/dispatches", func(w http.ResponseWriter, _ *http.Request) {
		if dispatch == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "派单受理投影面未接线（装配缺 flowbind 派单 sink）"})
			return
		}
		st := dispatch.State()
		writeJSON(w, http.StatusOK, dispatchesPayload(st, inbox))
	})
	// 当前/最近一轮自循环投影面（v0.66 R-ENG §3——`GET /v1/loop/current`）：**只读聚合
	// 不发明状态机**。数据锚=wakes face 最近一条 LoopRequested 唤醒投影（wake.go——自循环
	// 启动=LoopRequested 事件经 dispatch 表 root-agent 行推进的唤醒受理，corectl loop /
	// wake 桥同源）；seq/startedAt/eventId/wake 行=该锚直投（无 wake 数据=字段 null 不编造）；
	// G-08 读面补强（event 详情↔最近 loop↔session 链）：
	//   - run/phase：runs face 环内回指该 wake 的真实 RunRecord（EventID 同源优先；兜底=
	//     对账循环锚 core-workflow 最近 run——「最近一次 loop 的 run 相位」投影，不发明新
	//     run）；phase=run 相位顶层形态（console 当前循环卡读词）。runs face 缺席/无命中=null。
	//   - agent：wake 行 agent 锚直投（root/parent 等 <p>-agent 前缀段）。
	//   - session：dsh 会话 id——真实启动=agent-session 域 declared-deferred（本构建无循环
	//     会话数据源：intake 会话是录入会话——恒 null ）。
	//   - agentSession：run involved 解析为 Task 对象时回填 status.agentSession（G-08
	//     「Task 无真实 sessionId 回填」的读面半边——真实回填链；非 Task/对象缺席/未回填=null）。
	// status 机械判定词：有 LoopRequested 唤醒投影=running（唤醒已受理——真实循环态机
	// deferred 不发明 idle 判据，idle=形态预留）、无任何 wake 数据=unknown。face 缺席=
	// status unknown+字段 null。只读 GET 恒开；旧构建（路由未注册）经
	// 兜底 handler 405=代际判别器。
	mux.HandleFunc("GET /v1/loop/current", func(w http.ResponseWriter, r *http.Request) {
		var latest *workflow.WakeRecord
		if wakes != nil {
			for i := len(wakes.State().Wakes) - 1; i >= 0; i-- { // 旧→新序——尾向扫描取最近一条
				wk := wakes.State().Wakes[i]
				if wk.Type == schemelib.EventTypeLoopRequested {
					latest = &wk
					break
				}
			}
		}
		out := map[string]any{
			"seq":          nil,
			"startedAt":    nil,
			"eventId":      nil,
			"wake":         nil,
			"session":      nil, // dsh 会话 id：真实启动 deferred——无数据源恒 null 不编造（见路由注）
			"agentSession": nil, // run involved→Task status.agentSession 回填链（G-08）——无链=null
			"run":          nil, // 最近真实 RunRecord 投影（EventID 同源优先/core-workflow 兜底）——无命中=null
			"phase":        nil, // run 相位顶层形态（console 当前循环卡读词）
			"agent":        nil, // wake 行 agent 锚直投
			// issue #49：宿主启动回执（accepted≠spawned）——无回执=null 。
			"spawnStatus": nil,
			"status":      "unknown",
		}
		if latest != nil {
			out["seq"] = latest.Wake
			out["startedAt"] = latest.At.UTC().Format(time.RFC3339Nano)
			out["eventId"] = latest.EventID
			out["agent"] = latest.Agent
			if latest.Receipt != "" {
				out["spawnStatus"] = latest.Receipt
			}
			out["wake"] = map[string]any{
				"wake": latest.Wake, "agent": latest.Agent, "origin": latest.Origin,
				"status": latest.Status, "level": latest.Level, "triggerSeq": latest.TriggerSeq,
				"eventId": latest.EventID, "type": latest.Type, "dedupKey": latest.DedupKey,
				"route": latest.Route, "owner": latest.Owner, "at": latest.At.UTC().Format(time.RFC3339Nano),
				"spawn": wakeSpawn(*latest),
			}
			out["status"] = "running" // 唤醒受理态（机械词——非执行完毕非循环态机推断）
			if runs != nil {
				if rr := loopRunOf(runs.State(), latest.EventID); rr != nil {
					out["run"] = map[string]any{
						"run": rr.Run, "workflow": rr.Workflow, "phase": rr.Phase, "status": rr.Status,
						"startedAt": rr.StartedAt.UTC().Format(time.RFC3339Nano),
					}
					out["phase"] = rr.Phase
					out["agentSession"] = loopSessionOf(r.Context(), objects, rr.Involved)
				}
			}
		}
		writeJSON(w, http.StatusOK, out)
	})
	// workflow 运行管理聚合面（v0.37 console 读面第二段，E3——cored-bridge.md §2
	// `GET /v1/workflows`）：三源同投（① 声明=builtin 注册表+文档库 Workflow 对象；
	// ② 当前=run 环每锚最新 run 的相位/状态；③ 计数=event_log 归档分组 × dispatch 决议，
	// workflow.RunAnchor 与 run 投影同一锚解析）。只读 GET；旧构建（路由未注册）经兜底
	// handler 405=代际判别器。投影/构造细节见 workflows_face.go。
	// DELETE /v1/workflows/{name}/history —— 真删某 workflow 的运行时历史投影
	// （2026-12-02 用户令「B：真删」）：只清 rt_* 投影与内存环，不动 event_log/apply_log。
	mux.HandleFunc("DELETE /v1/workflows/{name}/history", func(w http.ResponseWriter, r *http.Request) {
		if d.applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "历史清理是写面（需 cored --allow-apply）"})
			return
		}
		name := strings.TrimSpace(r.PathValue("name"))
		if name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "workflow 名必填"})
			return
		}
		sys := d.o.perm
		if sys == nil {
			sys = &permission.System{}
		}
		subj := subjectFrom(r, nil)
		if err := sys.Check(*subj, "global", "write", permission.ByRole); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "历史清理被权限判定拒绝: " + err.Error()})
			return
		}
		purge, ok := runs.(interface {
			PurgeWorkflowHistory(string) runtimestore.HistoryPurge
		})
		if !ok {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "run 投影面不具备历史清理能力（旧构建代际）"})
			return
		}
		out := purge.PurgeWorkflowHistory(name)
		writeJSON(w, http.StatusOK, map[string]any{
			"purged": out.Runs, "spawns": out.Spawns, "dispatches": out.Dispatches, "workflow": name,
		})
	})
	// DELETE /v1/runs/{run} —— 真删单条运行记录（2026-12-02 用户令「运行时也可以删除」）。
	// 形态：run 号即 rt_run_records 主键（全局单调）；只清运行时投影（环 + rt_run_records
	// + 该 run 的 service 启动行），event_log/apply_log 审计账本不动。
	// 在途闸：环内命中且非终态=409（删掉执行中投影会让引擎与读面对不上，人话拒绝而不是假删）；
	// 运行环外/终态=放行；删完两处皆零行=404「run 不在册」。
	mux.HandleFunc("DELETE /v1/runs/{run}", func(w http.ResponseWriter, r *http.Request) {
		if d.applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "运行记录删除是写面（需 cored --allow-apply）"})
			return
		}
		purge, ok := runs.(interface {
			DeleteRun(int64) runtimestore.HistoryPurge
		})
		if !ok {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "run 投影面不具备单条删除能力（旧构建代际）"})
			return
		}
		id, perr := strconv.ParseInt(strings.TrimSpace(r.PathValue("run")), 10, 64)
		if perr != nil || id <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run 号非法（需正整数）"})
			return
		}
		sys := o.perm
		if sys == nil {
			sys = &permission.System{}
		}
		subj := subjectFrom(r, nil)
		if err := sys.Check(*subj, "global", "write", permission.ByRole); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "运行记录删除被权限判定拒绝: " + err.Error()})
			return
		}
		// 在途闸（环内命中才判；运行环外=历史行，直接删）
		if st, ok2 := runs.(interface{ State() workflow.RunState }); ok2 {
			for _, rr := range st.State().Runs {
				if rr.Run != id {
					continue
				}
				if !metricsinfo.TerminalRunStatus(rr.Status) {
					writeJSON(w, http.StatusConflict, map[string]any{
						"error": fmt.Sprintf("run #%d 还在跑（状态 %s）——执行中的运行记录不能删，等它收敛或失败后再删", id, rr.Status),
						"run":   id, "status": rr.Status, "inFlight": true,
					})
					return
				}
				break
			}
		}
		out := purge.DeleteRun(id)
		if out.Runs == 0 && out.Spawns == 0 {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("run #%d 不在册（可能已删除）", id), "run": id})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"deleted": true, "run": id, "purged": out.Runs, "spawns": out.Spawns,
		})
	})
	// issue #420 P0 回归修复：聚合链（引擎双热锁 TriggerHub.mu/RunLog.mu + 全量扫描）移出
	// 请求路径——快照后台单只 goroutine 刷新（先刷后歇，阻塞滞留在后台），handler 快照快投
	// （≤100ms 红线；冷启动超预算=stale:true 诚实缺面形态）。构造器/形态单点见 workflows_cache.go。
	wfCache := newWorkflowsCache(d.sch, objects, runs, triggers, eventLog, applyLog)
	mux.HandleFunc("GET /v1/workflows", func(w http.ResponseWriter, r *http.Request) {
		wfCache.serveWorkflowsFace(w, d.sch, objects, runs, triggers, eventLog, applyLog)
	})
	registerRunTraceRoutes(d, mux)
}

// matchingKeyOfRecord 派单行的批准判定键（/v1/agents/dispatches approval.approvalId——
// flowbind.DispatchRecord → matchingKeyOf 同源；空 connector/proposal 行=零值键不匹配任何投影）。
func matchingKeyOfRecord(d flowbind.DispatchRecord) string {
	return flowbind.ApprovalKeyOf(d)
}

// loopRunOf 最近一次 loop run 解析（G-08——loop/current run 相位源；环内**真实投影**零发明）：
// EventID 与 loop wake 同源的 run 优先（该次唤醒推进的对账 run）；兜底=对账循环锚
// core-system-developer-loop / core-workflow 最近 run。无命中=nil（face 环空/无 run——不编造）。
func loopRunOf(st workflow.RunState, eventId string) *workflow.RunRecord {
	for i := len(st.Runs) - 1; i >= 0; i-- {
		if st.Runs[i].EventID == eventId {
			return &st.Runs[i]
		}
	}
	for i := len(st.Runs) - 1; i >= 0; i-- {
		if st.Runs[i].Workflow == "core-system-developer-loop" || st.Runs[i].Workflow == workflow.ReconcileWorkflow {
			return &st.Runs[i]
		}
	}
	return nil
}

// loopSessionOf run involved → Task 对象 agentSession 回填链（G-08 读面半边——session 深链
// 的真实数据源）：involved 三段解析且 kind=Task → 现读 Task 对象 → scheduler.Parse 的
// status.agentSession。非 Task 引用/对象缺席/未回填=nil 不编造（诚实投影——写面回填属
// scheduler 执行域，本面只投已回填事实）。
func loopSessionOf(ctx context.Context, objects ObjectSource, involved string) any {
	segs := strings.Split(involved, "/")
	if len(segs) < 3 || segs[0] != taskKind || objects == nil {
		return nil
	}
	o, err := objects.Get(ctx, taskKind, segs[1], segs[2])
	if err != nil {
		return nil
	}
	_, st, ok := scheduler.Parse(o.Content)
	if !ok || st.AgentSession == "" {
		return nil
	}
	return st.AgentSession
}

// triggersPayload GET /v1/triggers 载荷构造器（原 handler 内联体原样上提——snapshot 面
// 与路由共用同一构造器零双源，R-ENG-7 拆分注记）。
func triggersPayload(st workflow.TriggerState) map[string]any {
	records := make([]map[string]any, 0, len(st.Records))
	for _, r := range st.Records {
		records = append(records, map[string]any{
			"seq": r.Seq, "eventId": r.EventID, "type": r.Type,
			"dedupKey": r.DedupKey, "source": r.Source, "involved": r.Involved,
			"level": r.Level, "route": r.Route, "cc": r.CC, "for": r.For, "owner": r.Owner,
			"note":       r.Note,
			"execution":  map[string]any{"route": r.Exec, "cc": r.CCExec},
			"at":         r.At.UTC().Format(time.RFC3339Nano),
			"receivedAt": r.ReceivedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	return map[string]any{
		"count": len(records), "received": st.Received, "dropped": st.Dropped,
		// issue #295：dispatch 全表未命中（dead-letter）累计数——路由缺口可见不静默。
		"dispatchMissed": st.DispatchMissed,
		// issue #230：窗口同 dedupKey 被聚合的计数+最近锚（丢事件必须可见；event_log 不伪记）。
		"dedupDropped": st.DedupDropped, "dedupDrops": st.DedupDrops,
		"types": st.Types, "records": records,
	}
}

// triggerRecordAt trigger_seq → 事件时刻查询（#246 起始时刻退化第二跳）。优先 At
// （trigger_seq 对应事件时刻，建议链原词），At 缺再退 ReceivedAt（受理时刻）；
// 环内无此行=不在册，交给 unknown 不编造。
func triggerRecordAt(triggers TriggerFace) func(int64) (time.Time, bool) {
	if triggers == nil {
		return nil
	}
	return func(seq int64) (time.Time, bool) {
		if seq <= 0 {
			return time.Time{}, false
		}
		for _, rec := range triggers.State().Records {
			if rec.Seq != seq {
				continue
			}
			t := rec.At
			if t.IsZero() {
				t = rec.ReceivedAt
			}
			return t, !t.IsZero()
		}
		return time.Time{}, false
	}
}

// resolveRunStartedAt #246 读面起始时刻退化：record → history（最早有效轨迹）→
// trigger（trigger_seq 事件时刻）→ unknown。不拿查询时刻谎称起始，不重写持久值。
func resolveRunStartedAt(r workflow.RunRecord, triggerAt func(int64) (time.Time, bool)) (time.Time, string) {
	started, source := workflow.EffectiveStartedAt(r)
	if source != "unknown" || triggerAt == nil {
		return started, source
	}
	if t, ok := triggerAt(r.TriggerSeq); ok && !t.IsZero() {
		return t, "trigger"
	}
	return time.Time{}, "unknown"
}

// formatRunStartedAt 起始时刻载荷形态：缺席=null（诚实空，不再投影 0001-01-01）。
func formatRunStartedAt(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// projectHung #246 挂起读面同源口径（巡检/页面共用）：lastSuspendedAt=进入当前挂起态
// 的 history 时刻；hungMinutes=挂起分钟数（一位小数，>20min 判 hung）。非挂起/时间源
// 缺席=不投影键，不编造 0 分钟谎称已判。
func projectHung(item map[string]any, r workflow.RunRecord, now time.Time) {
	if r.Status != workflow.RunSuspended {
		return
	}
	since := workflow.LastSuspendedAt(r)
	item["lastSuspendedAt"] = formatRunStartedAt(since)
	if d, ok := workflow.HungDuration(r, now); ok {
		item["hungMinutes"] = math.Round(d.Minutes()*10) / 10
		item["hung"] = d > workflow.HungAfter
	}
}

// runsPayload GET /v1/workflows/runs 载荷构造器（原 handler 内联体原样上提——注释同源随行）。
func runsPayload(st workflow.RunState) map[string]any {
	return runsPayloadWith(st, nil)
}

// runsPayloadWith 带 trigger_seq 事件时刻兜底的载荷构造（#246——handler 注入 trigger 环
// 查询；旧测试/只读调用无 trigger 面=history/unknown 退化，行为面零翻转）。
func runsPayloadWith(st workflow.RunState, triggerAt func(int64) (time.Time, bool)) map[string]any {
	items := make([]map[string]any, 0, len(st.Runs))
	attention := make([]map[string]any, 0) // #31 关注报告：超阈值 run 自动上榜
	now := time.Now().UTC()                // 在途 run 的时间轴以查询时刻为观测点
	for _, r := range st.Runs {
		// #246 起始时刻读面兜底：零值不投影 0001-01-01，也不拿查询时刻谎称——
		// history→trigger→unknown 依次退化并标来源；时间轴计算复用同一锚。
		started, startedSource := resolveRunStartedAt(r, triggerAt)
		if !started.IsZero() {
			r.StartedAt = started
		}
		timing, reasons := runTimeMetrics(r, now)
		// #92：终态 run（failed/converged/…）按历史相位停留生成的 attention 理由一律短路——
		// 早已结束的 run 不该占关注报告名额，真挂死（suspended）才上榜。
		if metricsinfo.TerminalRunStatus(r.Status) {
			reasons = nil
		}
		item := map[string]any{
			"run": r.Run, "workflow": r.Workflow, "specSource": r.SpecSource,
			"phases": r.Phases, "transitions": r.Transitions, "phase": r.Phase, "status": r.Status,
			"triggerSeq": r.TriggerSeq, "eventId": r.EventID, "type": r.Type,
			"dedupKey": r.DedupKey, "route": r.Route, "owner": r.Owner,
			"target": r.Target, "startedAt": formatRunStartedAt(started),
			// #246 起始时刻来源（record=落值 / history=轨迹退化 / trigger=触发留痕退化 /
			// unknown=时间源缺席）；键恒在=代际判别器，消费方不猜值从哪来。
			"startedAtSource": startedSource,
			// v0.37 console 读面第二段：来源留痕 involved 投影（run 涉及对象链第一跳——
			// 运行抽屉「涉及文档」取本字段落对象链接，无前端拼凑；新载荷键=代际判别器）。
			"involved": r.Involved,
			// #339 run 任务名（titleSource=manual 标记人工重命名——前端「已手动重命名」注记）。
			"title": r.Title, "titleSource": r.TitleSource,
			// #16 执行 agent 锚（与 involved 被涉对象正交——Agent 对象页按 agent 反查相关运行）。
			"agent": r.Agent,
			// 会话锚（G-08 loop 会话关联；空=未回填——节点/任务会话链接的真实来源，不编造）。
			"sessionId": r.SessionID,
			// v0.32 刹车首段：生效刹车值投影（声明→留痕面——spec.brakes 钳定后的每锚生效值；
			// 新载荷键=代际判别器）。
			"brakes": map[string]any{
				"cooldown":         r.Brakes.Cooldown.String(),
				"maxMutationsTick": r.Brakes.MaxMutationsTick,
				"source":           r.Brakes.Source,
			},
			// 审批策略投影（2026-11-26「Workflow 可设置 Agent 节点是否自动级别」）：
			// "auto"=闸锚自动通过；空=human 缺省（闸锚挂起等人）。新载荷键=代际判别器。
			"approvalMode": r.ApprovalMode,
			"approvalPolicy": map[string]any{
				"autoCriteria": r.ApprovalPolicy.AutoCriteria, "maxRiskLevel": r.ApprovalPolicy.MaxRiskLevel,
			},
			"suspendWhy": r.SuspendWhy, // 挂起细分（self-approve|service|inner-agent|fanout|空=人审）
			// issue #26：批量派发 parentRun/subRuns 投影——审批中心按 parentRun 聚合视图的读面锚
			// （同一父批下的子 run 各挂一条 AwaitingApproval，靠 parentRun 合并展示/整批操作）。
			"parentRun": r.ParentRun,
			"subRuns":   r.SubRuns,
			// F-04 运行轨迹投影（2026-11-26：静态迁移规则表 transitions 与运行轨迹 history
			// 分离——UI 节点图按 history 标绿已走过的真实节点，静态表不再当事件时间线展示。
			// 零轨迹=nil 形态缺席语义）。新载荷键=代际判别器。
			"history": historyRowsPayload(r.History),
			// issue #201 run 节点透明面板：LLM 调用前快照（prompt/contextPack/refs/model）——
			// 零快照=旧代 run，nil 缺席。新载荷键=代际判别器。
			"llmSnapshots": llmSnapshotsPayload(r.LLMSnapshots),
			// #354 workflow metric 体系四族（run 维度投影；侧车同源于 LLMSnapshots+History）。
			"metrics": metricsPayload(r, now),
			// issue #276 run 全留痕四面（人工介入点/节点产物/原始会话/关联图）+ 交付状态。
			"deliveryStatus": r.DeliveryStatus,
			"interventions":  r.Interventions,
			"nodeArtifacts":  r.NodeArtifacts,
			"rawSessions":    r.RawSessions,
			"relations":      r.Relations,
			"nodeVerdicts":   r.NodeVerdicts, // #353 节点终态判定结论（节点卡直接展示判定结论与原因）
			// 2026-11-29 workflow.md §9c：plan session 对话/产物可见面——sessionId 取自
			// plan 轨迹行（headless_chat 下钻锚），outputs=声明产物类型，artifacts=回执深链
			// （PlanDoc/ImplDoc 原文）。无 plan 节点的 run=nil 缺席，不编造。
			"planSession": planSessionPayload(r),
			// Verify 判定随行（G-09/G-12 已在留痕——nil=未审不投影键）。
			// proposal judge-run-visibility：仅判定证据形态（在途/子 run/失败恒 false——
			// 判定单点=workflow.IsJudgeOnlyRun；收起语义由载荷根 judgeOnly.collapse 承载）。
			"judgeOnly": workflow.IsJudgeOnlyRun(r),
		}
		// #151 失败原因展示：failed run 头部显式失败原因——history 轨迹终态行（超时族/
		// 无作业通路等 Note 词）合成一句人话，相位图灰点不再谎称「还在分析」
		//（键在才在——非失败轨迹零键，代际判别器口径）。
		projectFailure(item, r)
		projectApprovalReview(item, r)
		// #31 时间轴投影（startedAt/history 时间戳聚合——UI 不再肉眼对 events）。
		for k, v := range timing {
			item[k] = v
		}
		// #246 挂起读面同源口径：lastSuspendedAt + hungMinutes（>20min 判定与巡检共用）。
		projectHung(item, r, now)
		if len(reasons) > 0 {
			item["attentionReasons"] = reasons
			attention = append(attention, map[string]any{
				"run": r.Run, "workflow": r.Workflow, "reasons": reasons,
			})
		}
		items = append(items, item)
	}
	return map[string]any{
		"count": len(items), "started": st.Started, "dropped": st.Dropped,
		"advances":             st.Advances, // v0.26 异步推进首段：累计推进 run·步计数（新载荷键=代际判别器）
		"braked":               st.Braked,   // v0.32 刹车首段：累计冷却门禁拦截阻触发数（新载荷键=代际判别器）
		"capped":               st.Capped,   // v0.32 刹车首段：累计推进轮上限拦阻 run·步数（新载荷键=代际判别器）
		"disabled":             st.Disabled, // v0.58b enabled honoring：累计 enabled=false 锚拦阻触发数（新载荷键=代际判别器）
		"entryFiltered":        st.EntryFiltered,
		"selfApproved":         st.SelfApproved,         // 2026-11-28 #4：累计自动审批实际判决消费数
		"approvalTimedOut":     st.ApprovalTimedOut,     // issue #26：累计审批挂起超时终态数（TTL 回收闸）
		"serviceTimedOut":      st.ServiceTimedOut,      // issue #79/#337：累计 service 挂起超时终态数（含探活提前终态）
		"serviceProbeRetried":  st.ServiceProbeRetried,  // issue #337：累计 pid 探活死会话提前重试数（死进程早收口监控位）
		"serviceProbeTimedOut": st.ServiceProbeTimedOut, // issue #337：累计 pid 探活死会话提前终态数（死进程 vs 阈值超时分账监控位）
		"signalMissed":         st.SignalMissed,         // issue #65：累计审批信号零作用数（无锚/目标不存在/锚不符——缺口可见不静默）
		// issue #230：批事件按 dedupKey 分组吞掉的重复入口（不同键=不同批→各起 run；同键才吞）。
		"batchDeduped": st.BatchDeduped,
		"batchDedups":  st.BatchDedups,
		// issue #263：timer 轮撞在途预备批被互斥闸跳过的累计数（跳过不静默——run 卡片
		// 的 timer-skip 轨迹行与本计数两面可回指）。
		"timerSkipped": st.TimerSkipped,
		// #31 关注报告：悬挂>30min / 单相位>15min 的 run 自动上榜（前端横幅取本键）。
		"attention": attention,
		"runs":      items,
	}
}

// projectRecoveryEvidence keeps incident metadata available without exposing full histories.
func projectRecoveryEvidence(item map[string]any, row runtimestore.RunRow) {
	if row.Status != workflow.RunFailed && row.Status != workflow.RunSuspended {
		return
	}
	var history []workflow.HistoryRow
	if json.Unmarshal([]byte(row.HistoryJSON), &history) != nil || len(history) == 0 {
		return
	}
	if row.Status == workflow.RunFailed {
		rec := workflow.RunRecord{History: history}
		if strings.Contains(row.HistoryJSON, workflow.EdgeAgentCLITimeout) {
			rec = workflow.RunRecordFromRow(row)
		}
		reason, edge := failureReasonOf(rec)
		if edge == "" {
			for i := len(history) - 1; i >= 0; i-- {
				if history[i].To == string(workflow.Failed) {
					reason, edge = history[i].Note, history[i].On
					break
				}
			}
		}
		if edge != "" {
			item["failureEdge"] = edge
			item["failureReason"] = truncateRecoveryNote(reason)
		}
		return
	}
	for i := len(history) - 1; i >= 0; i-- {
		h := history[i]
		switch h.On {
		case "escalate-pause", workflow.EdgeFanoutSpawn, workflow.EdgePlanSpawn, workflow.EdgeInnerSpawn,
			workflow.EdgeServiceSpawn, workflow.EdgeOpsRun, workflow.EdgeNodeExecuteRun, workflow.EdgeAgentCLISpawn:
		default:
			if h.To != string(workflow.AwaitingApproval) || h.From == h.To {
				continue
			}
		}
		if h.To == row.Phase {
			item["suspendedAt"] = h.At
			item["suspendDetail"] = truncateRecoveryNote(h.Note)
			return
		}
	}
}

func truncateRecoveryNote(note string) string {
	const max = 240
	if runes := []rune(note); len(runes) > max {
		return string(runes[:max]) + "…"
	}
	return note
}

// projectFailure #151/#244 失败原因与证据投影（内存环与持久分页两面共用一个形态）：
// 失败行 Note=人话原因+时刻；Evidence=connector/op/params/原始错误（空=旧代 run 无证据，
// 不投影键）。
func projectFailure(item map[string]any, r workflow.RunRecord) {
	if r.Status != "" && r.Status != workflow.RunFailed {
		return
	}
	reason, on := failureReasonOf(r)
	if reason == "" {
		return
	}
	item["failureReason"] = reason
	item["failureEdge"] = on
	if h, ok := failureRowOf(r); ok && h.Evidence != "" {
		item["failureEvidence"] = h.Evidence
		item["failurePhase"] = h.To
	}
}

// failureReasonOf #151 失败原因合成（history 末段向前找终态/缺口行：超时族/重试词/
// 无作业通路等 Note 非空行——人话原因 + 边词 + 时刻；非失败轨迹=空不投影键）。
func failureReasonOf(r workflow.RunRecord) (string, string) {
	if workflow.QueueRejection(r) {
		return workflow.QueueRejectedReason, workflow.EdgeQueueRejected
	}
	h, ok := failureRowOf(r)
	if !ok {
		return "", ""
	}
	at := ""
	if t, err := time.Parse(time.RFC3339Nano, h.At); err == nil {
		at = t.Format("15:04:05")
	}
	reason := h.Note
	if at != "" {
		reason += "（" + at + "）"
	}
	return reason, h.On
}

// failureRowOf 失败原因/证据的来源行（history 末段向前找带缺口 Note 的终态行）。
func failureRowOf(r workflow.RunRecord) (workflow.HistoryRow, bool) {
	if r.Status == workflow.RunConverged && r.Phase != "Failed" {
		return workflow.HistoryRow{}, false
	}
	for i := len(r.History) - 1; i >= 0; i-- {
		h := r.History[i]
		if h.On == workflow.EdgeRetryFailed {
			break
		}
		if h.Note == "" {
			continue
		}
		if strings.Contains(h.Note, "失败") || strings.Contains(h.Note, "超限") ||
			strings.Contains(h.Note, "超时") || strings.Contains(h.Note, "无作业通路") ||
			strings.Contains(h.Note, "无回执") {
			return h, true
		}
	}
	return workflow.HistoryRow{}, false
}

// runsStorePayload #182 持久投影分页载荷（RunRow 直投+核心字段同词域——
// run/workflow/phase/status/involved/startedAt/sessionId/history 与内存面同名同义；
// 完整 spec/transitions 随 JSON 原文直投不二次造形）。
func runsStorePayload(rows []runtimestore.RunRow) map[string]any {
	return runsStorePayloadWith(rows, nil)
}

// runsStorePayloadSlimWith #313 瘦投影开关包装（slim=true=列表形态——重载荷字段不投影，
// 单 run 详情按需走 /v1/workflows/runs/{run}/trace；slim=false=既有全量形态零翻转）。
func runsStorePayloadSlimWith(rows []runtimestore.RunRow, triggerAt func(int64) (time.Time, bool), slim bool) map[string]any {
	if !slim {
		return runsStorePayloadWith(rows, triggerAt)
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		startedAt, _ := time.Parse(time.RFC3339Nano, r.StartedAt)
		// #246 起始时刻退化链在瘦投影下 history 段缺席（轨迹不读）——trigger→unknown
		// 退化照旧。
		rr := workflow.RunRecord{
			Run: r.Run, Workflow: r.Workflow, Phase: r.Phase, Status: r.Status,
			TriggerSeq: r.TriggerSeq, StartedAt: startedAt,
		}
		started, startedSource := resolveRunStartedAt(rr, triggerAt)
		item := map[string]any{
			"run": r.Run, "workflow": r.Workflow, "specSource": r.SpecSource,
			"phase": r.Phase, "status": r.Status,
			"triggerSeq": r.TriggerSeq, "eventId": r.EventID, "type": r.Type,
			"dedupKey": r.DedupKey, "route": r.Route, "owner": r.Owner,
			"target": r.Target, "involved": r.Involved, "sessionId": r.SessionID,
			// #339 run 任务名（title 列轻键——列表形态恒出，空=旧代 run 前端回退 workflow@target）。
			"title":     r.Title,
			"startedAt": formatRunStartedAt(started), "startedAtSource": startedSource,
			// #313 瘦投影代际判别器：键恒在=true——消费方可判「列表=形态，详情走 trace 面」。
			"slim": true,
		}
		if v := r.PhasesJSON; v != "" && v != "null" {
			var phases []string
			if json.Unmarshal([]byte(v), &phases) == nil {
				item["phases"] = phases
			}
		}
		if v := r.TransitionsJSON; v != "" && v != "null" {
			var tr []workflow.TransitionRow
			if json.Unmarshal([]byte(v), &tr) == nil {
				item["transitions"] = tr
			}
		}
		projectRunSpecSidecarSlim(item, r.SpecJSON) // #313：轻侧车字段照投影（重字段不投）
		projectHung(item, rr, time.Now().UTC())
		if r.Status == workflow.RunSuspended && r.Phase == string(workflow.AwaitingApproval) {
			projectApprovalReview(item, workflow.RunRecordFromRow(r))
		}
		items = append(items, item)
	}
	var next int64
	if len(rows) > 0 {
		next = rows[len(rows)-1].Cursor
	}
	return map[string]any{"count": len(items), "runs": items, "next": next, "slim": true}
}

// runSlimHeavyKeys #338 瘦投影重载荷键集（history/llmSnapshots/rawSessions/interventions/
// nodeArtifacts/relations——列表形态一律不出，详情按需走单 run trace 面）。
var runSlimHeavyKeys = []string{"history", "llmSnapshots", "rawSessions", "interventions", "nodeArtifacts", "relations"}

// judgeOnlyRowFlag proposal judge-run-visibility：持久行 judgeOnly 证据现算——history 轨迹 +
// SpecJSON 侧车（parentRun/replayOf/subRuns/fanoutPlan/interventions/nodeArtifacts/rawSessions）
// 还原 RunRecord 后走 workflow.IsJudgeOnlyRun 单点判定（证据不全=保留记录不收起）。
func judgeOnlyRowFlag(r runtimestore.RunRow) bool {
	var hist []workflow.HistoryRow
	if v := r.HistoryJSON; v != "" && v != "null" {
		_ = json.Unmarshal([]byte(v), &hist) // 坏 JSON=零轨迹（证据不全→保留）
	}
	rec := workflow.RunRecord{Run: r.Run, Workflow: r.Workflow, Phase: r.Phase, Status: r.Status, History: hist}
	if v := r.SpecJSON; strings.TrimSpace(v) != "" && v != "null" {
		var spec schemelib.RunRecordSpec
		if json.Unmarshal([]byte(v), &spec) == nil {
			if s := spec.ParentRun; s != "" {
				if n, err := strconv.ParseInt(s, 10, 64); err == nil {
					rec.ParentRun = n
				}
			}
			if s := spec.ReplayOf; s != "" {
				if n, err := strconv.ParseInt(s, 10, 64); err == nil {
					rec.ReplayOf = n
				}
			}
			rec.FanoutPlan = spec.FanoutPlan
			_ = json.Unmarshal([]byte(spec.SubRuns), &rec.SubRuns)
			_ = json.Unmarshal([]byte(spec.Interventions), &rec.Interventions)
			_ = json.Unmarshal([]byte(spec.NodeArtifacts), &rec.NodeArtifacts)
			_ = json.Unmarshal([]byte(spec.RawSessions), &rec.RawSessions)
		}
	}
	return workflow.IsJudgeOnlyRun(rec)
}

// applyJudgeOnlyRows proposal judge-run-visibility：collapse 态下给 store 分页载荷逐行补
// judgeOnly 证据形态（items 与 rows 同序对齐——调用点在 mergeInflightRunItems 之前；
// 热覆盖在途行 merge 自带 judgeOnly=false——在途 run 恒非仅判定）。非 collapse 态零键
// （default-visible=完整列表，行形态不添噪）。
func applyJudgeOnlyRows(p map[string]any, rows []runtimestore.RunRow, collapse bool) {
	if !collapse {
		return
	}
	items, _ := p["runs"].([]map[string]any)
	for i := range items {
		if i >= len(rows) {
			break
		}
		if n, ok := items[i]["run"].(int64); !ok || n != rows[i].Run {
			break // 序错位防御——宁可不标不误标（错位行保留可见）
		}
		flag := judgeOnlyRowFlag(rows[i])
		items[i]["judgeOnly"] = flag
	}
}

// applyJudgeOnlyMeta proposal judge-run-visibility：载荷根补可见性元数据（mode=声明形态
// 原样——空=未配置；collapse=本请求生效语义；hidden=collapse 态下被标仅判定的行数）。
// 消费方读根键判「默认收起 + 收起多少」，不再各自解析 scheme。
func applyJudgeOnlyMeta(p map[string]any, collapse bool, mode string) {
	hidden := 0
	if collapse {
		items, _ := p["runs"].([]map[string]any)
		for _, m := range items {
			if f, ok := m["judgeOnly"].(bool); ok && f {
				hidden++
			}
		}
	}
	p["judgeOnly"] = map[string]any{"mode": mode, "collapse": collapse, "hidden": hidden}
}

// slimRunsPayload #338 载荷层瘦投影（runStore 未接线的降级路）：对已构建的 runs 载荷
// 逐行裁掉重载荷键并打 slim 代际判别器——形态与 store 瘦面同（消费方不猜）。
func slimRunsPayload(p map[string]any) map[string]any {
	items, _ := p["runs"].([]map[string]any)
	for _, m := range items {
		for _, k := range runSlimHeavyKeys {
			delete(m, k)
		}
		m["slim"] = true
	}
	p["slim"] = true
	return p
}

// mergeInflightRunItems #338 默认路径的内存环在途覆盖：环内非终态（或命中 status 过滤）
// run 以环内热形态覆盖 store 基线行（写穿透有入库延迟，推进中的 phase/status 环内最新）；
// workflow/run 维过滤同样适用。终态 run 不参与（环容量有限早被挤出席，store 基线已覆盖
// ——这就是「内存环只留在途 run」的取舍：全量账归 store，环只贡献低延迟热形态）。
func mergeInflightRunItems(p map[string]any, runs RunFace, wfName string, runFilter int64, statusFilter string, triggerAt func(int64) (time.Time, bool)) {
	if runs == nil {
		return
	}
	st := runs.State()
	inflight := []workflow.RunRecord{}
	for _, r := range st.Runs {
		if statusFilter != "" {
			if r.Status != statusFilter {
				continue
			}
		} else if metricsinfo.TerminalRunStatus(r.Status) {
			continue
		}
		if wfName != "" && r.Workflow != wfName {
			continue
		}
		if runFilter > 0 && r.Run != runFilter {
			continue
		}
		inflight = append(inflight, r)
	}
	if len(inflight) == 0 {
		return
	}
	hot := runsPayloadWith(workflow.RunState{Runs: inflight}, triggerAt)
	slimRunsPayload(hot)
	items, _ := p["runs"].([]map[string]any)
	hotItems, _ := hot["runs"].([]map[string]any)
	byRun := make(map[int64]map[string]any, len(items)+len(hotItems))
	for _, m := range items {
		if n, ok := m["run"].(int64); ok {
			byRun[n] = m
		}
	}
	for _, m := range hotItems {
		if n, ok := m["run"].(int64); ok {
			byRun[n] = m // 热覆盖
		}
	}
	nums := make([]int64, 0, len(byRun))
	for n := range byRun {
		nums = append(nums, n)
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
	merged := make([]map[string]any, 0, len(nums))
	for _, n := range nums {
		merged = append(merged, byRun[n])
	}
	p["runs"] = merged
	p["count"] = len(merged)
}

// runsStorePayloadBefore #313 反向真分页载荷（before=N 降序页）：rows 已降序原样投影 +
// next=页尾最小 run（下页 before 锚）+ hasMore（更早是否还有——前端「加载更早」按钮的
// 判别器；false=已到最早，按钮不画）。
func runsStorePayloadBefore(rows []runtimestore.RunRow, slim bool, hasMore bool, next int64) map[string]any {
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		startedAt, _ := time.Parse(time.RFC3339Nano, r.StartedAt)
		rr := workflow.RunRecord{
			Run: r.Run, Workflow: r.Workflow, Phase: r.Phase, Status: r.Status,
			TriggerSeq: r.TriggerSeq, StartedAt: startedAt,
		}
		started, startedSource := resolveRunStartedAt(rr, nil)
		item := map[string]any{
			"run": r.Run, "workflow": r.Workflow, "specSource": r.SpecSource,
			"phase": r.Phase, "status": r.Status,
			"triggerSeq": r.TriggerSeq, "eventId": r.EventID, "type": r.Type,
			"dedupKey": r.DedupKey, "route": r.Route, "owner": r.Owner,
			"target": r.Target, "involved": r.Involved, "sessionId": r.SessionID,
			"title":     r.Title, // #339 run 任务名（轻键恒出——空=读侧回退 workflow@target）
			"startedAt": formatRunStartedAt(started), "startedAtSource": startedSource,
		}
		if v := r.PhasesJSON; v != "" && v != "null" {
			var phases []string
			if json.Unmarshal([]byte(v), &phases) == nil {
				item["phases"] = phases
			}
		}
		if v := r.TransitionsJSON; v != "" && v != "null" {
			var tr []workflow.TransitionRow
			if json.Unmarshal([]byte(v), &tr) == nil {
				item["transitions"] = tr
			}
		}
		if !slim {
			if v := r.HistoryJSON; v != "" && v != "null" {
				var hist []workflow.HistoryRow
				if json.Unmarshal([]byte(v), &hist) == nil && hist != nil {
					item["history"] = historyRowsPayload(hist)
				}
			}
			if v := r.VerifyJSON; v != "" && v != "null" {
				var vv workflow.VerifyVerdict
				if json.Unmarshal([]byte(v), &vv) == nil {
					item["verify"] = vv
				}
			}
			if v := r.BrakesJSON; v != "" && v != "null" {
				var bv workflow.BrakeView
				if json.Unmarshal([]byte(v), &bv) == nil {
					item["brakes"] = bv
				}
			}
			projectRunSpecSidecar(item, r.SpecJSON)
		} else {
			projectRunSpecSidecarSlim(item, r.SpecJSON)
			item["slim"] = true
		}
		if r.Status == workflow.RunFailed && (strings.Contains(r.HistoryJSON, workflow.EdgeQueueRejected) || strings.Contains(r.HistoryJSON, workflow.EdgeAgentCLITimeout)) {
			projectFailure(item, workflow.RunRecordFromRow(r))
		}
		if r.Status == workflow.RunSuspended && r.Phase == string(workflow.AwaitingApproval) {
			projectApprovalReview(item, workflow.RunRecordFromRow(r))
		}
		items = append(items, item)
	}
	return map[string]any{"count": len(items), "runs": items, "next": next, "hasMore": hasMore}
}

// runsStorePayloadWith 带 #246 起始时刻退化口径的持久分页载荷（handler 注入 trigger
// 环查询；内存面与持久面共用同一 resolveRunStartedAt/projectHung 形态）。
func runsStorePayloadWith(rows []runtimestore.RunRow, triggerAt func(int64) (time.Time, bool)) map[string]any {
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		var hist []workflow.HistoryRow
		if v := r.HistoryJSON; v != "" && v != "null" {
			_ = json.Unmarshal([]byte(v), &hist) // 坏 JSON=零轨迹
		}
		startedAt, _ := time.Parse(time.RFC3339Nano, r.StartedAt)
		rr := workflow.RunRecord{
			Run: r.Run, Workflow: r.Workflow, Phase: r.Phase, Status: r.Status,
			TriggerSeq: r.TriggerSeq, StartedAt: startedAt, History: hist,
		}
		started, startedSource := resolveRunStartedAt(rr, triggerAt)
		item := map[string]any{
			"run": r.Run, "workflow": r.Workflow, "specSource": r.SpecSource,
			"phase": r.Phase, "status": r.Status,
			"triggerSeq": r.TriggerSeq, "eventId": r.EventID, "type": r.Type,
			"dedupKey": r.DedupKey, "route": r.Route, "owner": r.Owner,
			"target": r.Target, "involved": r.Involved, "sessionId": r.SessionID,
			// #246：零 startedAt 不投影 0001-01-01；来源键恒在（record/history/trigger/unknown）。
			"startedAt": formatRunStartedAt(started), "startedAtSource": startedSource,
		}
		if v := r.PhasesJSON; v != "" && v != "null" {
			var phases []string
			if json.Unmarshal([]byte(v), &phases) == nil {
				item["phases"] = phases
			}
		}
		if v := r.TransitionsJSON; v != "" && v != "null" {
			var tr []workflow.TransitionRow
			if json.Unmarshal([]byte(v), &tr) == nil {
				item["transitions"] = tr
			}
		}
		if hist != nil {
			item["history"] = historyRowsPayload(hist)
		}
		if v := r.VerifyJSON; v != "" && v != "null" {
			var vv workflow.VerifyVerdict
			if json.Unmarshal([]byte(v), &vv) == nil {
				item["verify"] = vv
			}
		}
		if v := r.BrakesJSON; v != "" && v != "null" {
			var bv workflow.BrakeView
			if json.Unmarshal([]byte(v), &bv) == nil {
				item["brakes"] = bv
			}
		}
		projectRunSpecSidecar(item, r.SpecJSON) // #276：持久面同步投影侧车字段（人工介入/产物/rawSessions/关联图/llmSnapshots/subRuns）
		if r.Status == workflow.RunFailed && strings.Contains(r.HistoryJSON, workflow.EdgeAgentCLITimeout) {
			rr = workflow.RunRecordFromRow(r)
		}
		projectFailure(item, rr)
		projectHung(item, rr, time.Now().UTC())
		if r.Status == workflow.RunSuspended && r.Phase == string(workflow.AwaitingApproval) {
			projectApprovalReview(item, workflow.RunRecordFromRow(r))
		}
		items = append(items, item)
	}
	var next int64
	if len(rows) > 0 {
		next = rows[len(rows)-1].Cursor
	}
	return map[string]any{"count": len(items), "runs": items, "next": next}
}

// historyRowsPayload 运行轨迹行投影（F-04——nil=零轨迹不投影空数组占位；行字段直投）。
func historyRowsPayload(rows []workflow.HistoryRow) []map[string]any {
	if len(rows) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, h := range rows {
		row := map[string]any{"from": h.From, "to": h.To, "on": h.On, "at": h.At}
		if h.SessionID != "" {
			row["sessionId"] = h.SessionID
		}
		if h.UsageRef != "" {
			row["usageRef"] = h.UsageRef // #202 usage plugin：magpie session 锚（缺席=不投影键，前端诚实空态）
		}
		if h.Actor != "" {
			row["actor"] = h.Actor // #276 迁移/介入主体（console-operator/grant-memory/agent:...）
		}
		if h.Note != "" {
			row["note"] = h.Note // #276 节点回执摘要/审批说明/异常原因（缺席=不投影键）
		}
		if h.Evidence != "" {
			row["evidence"] = h.Evidence // #244 失败/派发证据（空=无证据，不投影键）
		}
		out = append(out, row)
	}
	return out
}

// metricsPayload #354 四族读面投影（run 维度；侧车同源于 LLMSnapshots+History）。
func metricsPayload(r workflow.RunRecord, now time.Time) workflow.RunMetrics {
	return workflow.BuildRunMetrics(r, now)
}

// llmSnapshotsPayload run LLM 透明快照投影（issue #201——零快照=nil 缺席形态，前端注记「旧代 run 未留快照」）。
func llmSnapshotsPayload(rows []workflow.LLMSnapshot) []workflow.LLMSnapshot {
	if len(rows) == 0 {
		return nil
	}
	return rows
}

// planSessionPayload plan session 可见面投影（workflow.md §9c 红线）：本 run 声明了 plan-design
// 节点才投影——sessionId 取 plan 轨迹行（对话过程 headless_chat 下钻锚），outputs=节点声明产物
// 类型，artifacts=完成回执的 PlanDoc/ImplDoc 原文深链。无 plan 节点=nil 缺席不编造。
func planSessionPayload(r workflow.RunRecord) map[string]any {
	var node *workflow.NodeView
	for i := range r.Nodes {
		if r.Nodes[i].Op == "plan-design" {
			node = &r.Nodes[i]
			break
		}
	}
	if node == nil {
		return nil
	}
	session := ""
	for _, h := range r.History {
		if (h.On == workflow.EdgePlanSpawn || h.On == workflow.EdgePlanResume) && h.SessionID != "" {
			session = h.SessionID // 续行行优先取最新回填锚
		}
	}
	if session == "" {
		session = r.SessionID
	}
	artifacts := make([]map[string]any, 0, len(r.PlanArtifacts))
	for _, a := range r.PlanArtifacts {
		row := map[string]any{"docType": a.DocType, "name": a.Name}
		if a.URL != "" {
			row["url"] = a.URL
		}
		artifacts = append(artifacts, row)
	}
	return map[string]any{
		"node": node.Name, "phase": node.Phase, "agent": r.Agent,
		"sessionId": session, "outputs": node.Outputs, "artifacts": artifacts,
	}
}

// #31 关注报告阈值（run 时间轴观测）：悬挂超 30min / 单相位停留超 15min 自动上榜。
const (
	attentionSuspendAfter = 30 * time.Minute
	attentionPhaseAfter   = 15 * time.Minute
)

// terminalRunStatus run 终态形态（引擎词汇 failed/converged + 恢复面兼容别名；其余=在途）。
func terminalRunStatus(st string) bool {
	return workflow.IsTerminalRunStatus(st) // #398/#400 单点声明（补 cancelled/error——此处曾缺 cancelled）
}

// runTimeMetrics 由 startedAt + history 时间戳聚合 run 时间轴（issue #31）：
// lastTransitionAt=末次真实迁移时刻（无有效 history=null 缺席，不编造）；
// totalElapsed=起始到观测点耗时（终态=末次迁移，在途=查询时刻）；
// phaseElapsed=逐相位停留（history.from 计退出前停留，在途当前相位计至今，同名累计）；
// suspendedFor=当前挂起时长；reasons=超阈值理由。时间源缺席=诚实空形态，不伪造耗时。
func runTimeMetrics(r workflow.RunRecord, now time.Time) (map[string]any, []string) {
	type timedRow struct {
		row workflow.HistoryRow
		at  time.Time
	}
	rows := make([]timedRow, 0, len(r.History))
	for _, h := range r.History {
		t, err := time.Parse(time.RFC3339Nano, h.At)
		if err != nil || t.IsZero() {
			continue // 坏时间戳
		}
		rows = append(rows, timedRow{h, t})
	}

	out := map[string]any{
		"lastTransitionAt": nil,
		"totalElapsed":     nil,
		"phaseElapsed":     []map[string]any{},
	}
	started := r.StartedAt
	var last time.Time
	if len(rows) > 0 {
		last = rows[len(rows)-1].at
		out["lastTransitionAt"] = last.UTC().Format(time.RFC3339Nano)
	}

	terminal := terminalRunStatus(r.Status)
	asOf := last
	if !terminal {
		asOf = now
	}
	if asOf.IsZero() {
		asOf = started
	}
	if !started.IsZero() && !asOf.Before(started) {
		out["totalElapsed"] = asOf.Sub(started).String()
	}

	// 逐相位停留：每段=本次迁移时刻−上一时刻，记在退出相位（h.from）名下；
	// 在途再补当前相位至今一段。同相位多次进入累计。
	type dwell struct {
		phase string
		d     time.Duration
	}
	order := []string{}
	sum := map[string]*dwell{}
	add := func(phase string, d time.Duration) {
		if phase == "" || d <= 0 {
			return
		}
		if e, ok := sum[phase]; ok {
			e.d += d
			return
		}
		sum[phase] = &dwell{phase, d}
		order = append(order, phase)
	}
	prev := started
	if prev.IsZero() && len(rows) > 0 {
		prev = rows[0].at
	}
	for _, tr := range rows {
		if !prev.IsZero() && tr.at.After(prev) {
			ph := tr.row.From
			if ph == "" {
				ph = tr.row.To
			}
			add(ph, tr.at.Sub(prev))
		}
		prev = tr.at
	}
	if !terminal && !prev.IsZero() && now.After(prev) {
		add(r.Phase, now.Sub(prev))
	}
	phaseList := make([]map[string]any, 0, len(order))
	reasons := []string{}
	for _, ph := range order {
		d := sum[ph].d
		phaseList = append(phaseList, map[string]any{"phase": ph, "elapsed": d.String()})
		if d > attentionPhaseAfter {
			reasons = append(reasons, fmt.Sprintf("相位 %s 停留 %s（阈值 %s）", ph, d.String(), attentionPhaseAfter))
		}
	}
	out["phaseElapsed"] = phaseList

	// 悬挂时长：当前挂起态=进入挂起态的 history 末条有效时刻至今（#246 同源口径）。
	// history 无有效 at=unknown，不用 startedAt 谎称——旧 run 的 startedAt 可能为零值
	// 或远早于挂起，会把「挂起多久」算成天文数字；>20min 判定同走 HungDuration。
	if r.Status == workflow.RunSuspended {
		since := workflow.LastSuspendedAt(r)
		if !since.IsZero() && now.After(since) {
			d := now.Sub(since)
			out["suspendedFor"] = d.String()
			out["suspendedSince"] = since.UTC().Format(time.RFC3339Nano)
			if d > attentionSuspendAfter {
				reasons = append(reasons, fmt.Sprintf("悬挂 %s（阈值 %s）", d.String(), attentionSuspendAfter))
			}
		}
	}

	if len(reasons) == 0 {
		reasons = nil
	}
	return out, reasons
}

// deliveriesPayload GET /v1/notifications/deliveries 载荷构造器（原 handler 内联体原样上提）。
func deliveriesPayload(st workflow.DeliveryState) map[string]any {
	items := make([]map[string]any, 0, len(st.Deliveries))
	for _, d := range st.Deliveries {
		completed := ""
		if !d.CompletedAt.IsZero() {
			completed = d.CompletedAt.UTC().Format(time.RFC3339Nano)
		}
		item := map[string]any{
			"delivery": d.Delivery, "channel": d.Channel, "origin": d.Origin,
			"status": d.Status, "triggerSeq": d.TriggerSeq, "eventId": d.EventID,
			"type": d.Type, "dedupKey": d.DedupKey, "level": d.Level,
			"route": d.Route, "owner": d.Owner, "at": d.At.UTC().Format(time.RFC3339Nano),
			"assignee": d.Assignee, "assigneeBasis": d.AssigneeBasis,
			"attempts": d.Attempts, "completedAt": completed,
		}
		if d.Error != "" {
			item["error"] = d.Error
		}
		items = append(items, item)
	}
	return map[string]any{
		"count": len(items), "accepted": st.Accepted, "sent": st.Sent, "failed": st.Failed,
		"dropped": st.Dropped,
		// v0.35 通知门链三计数（KI-001——新载荷键=代际判别器，键恒在口径）：
		// gated=阶段门禁拦截阻（非相位终态事实）；filtered=minLevel 等级过滤；deduped=窗口去重聚合。
		"gated": st.Gated, "filtered": st.Filtered, "deduped": st.Deduped,
		"deliveries": items,
	}
}

// wakeSpawn 唤醒桥宿主投递回执投影（issue #49——accepted≠spawned 诚实口径与派单面 spawn 键
// 同形）：status=宿主 ack 词；sessionId=会话锚
// （G-08 回填，空=未回填）。键恒在=代际判别器。
func wakeSpawn(w workflow.WakeRecord) map[string]any {
	return map[string]any{"status": w.Receipt, "sessionId": w.SessionID}
}

// wakesPayload GET /v1/agents/wakes 载荷构造器（原 handler 内联体原样上提）。
func wakesPayload(st workflow.WakeState) map[string]any {
	items := make([]map[string]any, 0, len(st.Wakes))
	for _, wk := range st.Wakes {
		items = append(items, map[string]any{
			"wake": wk.Wake, "agent": wk.Agent, "origin": wk.Origin,
			"status": wk.Status, "level": wk.Level, "triggerSeq": wk.TriggerSeq,
			"eventId": wk.EventID, "type": wk.Type, "dedupKey": wk.DedupKey,
			"route": wk.Route, "owner": wk.Owner, "at": wk.At.UTC().Format(time.RFC3339Nano),
			"spawn": wakeSpawn(wk),
		})
	}
	return map[string]any{
		"count": len(items), "accepted": st.Accepted, "dropped": st.Dropped, "wakes": items,
	}
}

// dispatchesPayload GET /v1/agents/dispatches 载荷构造器（原 handler 内联体原样上提；
// inbox=批准投影面——行随行 approval/spawn 键，face 缺席=零值）。
func dispatchesPayload(st flowbind.DispatchState, inbox InboxFace) map[string]any {
	items := make([]map[string]any, 0, len(st.Records))
	// v0.56 ask 批准动作面（workflow-runtime.md §11.5——启动投影面第三段）：派单行随行
	// approval 键。
	approvalIdx := map[string]string{}
	spawnIdx := map[string]flowbind.SpawnDeclaration{}
	if inbox != nil {
		for _, r := range inbox.State().Records {
			approvalIdx[r.ApprovalID] = r.State
			if d := flowbind.SpawnOf(r); d.Declared {
				spawnIdx[r.ApprovalID] = d // v0.57 spawn 接线声明投影（approved 行——wired 恒 false）
			}
		}
	}
	for _, d := range st.Records {
		kind := d.Kind
		if kind == "" {
			kind = flowbind.DispatchKindWorkflow // v0.50 形记录投影补 kind（旧 sink 兼容）
		}
		items = append(items, map[string]any{
			"seq": d.Seq, "agent": d.Agent, "status": d.Status, "autoLevel": d.AutoLevel,
			"action": d.Action, "kind": kind,
			"workflow": d.Workflow, "scope": d.Scope, "connector": d.Connector,
			// v0.51 proposal 派单载荷（键恒在=代际判别器；kind=workflow 行空值=不适用）。
			"proposal": d.Proposal, "title": d.Title, "summary": d.Summary,
			"acceptance": d.Acceptance, "priority": d.Priority, "proposer": d.Proposer,
			"rv": d.RV, "eventId": d.EventID,
			// v0.55 节点接线载荷（启动投影面首件，workflow-runtime.md §11.2 第三段——
			// apply-workflow 启动输入=骨架节点清单；kind=proposal 行空值=不适用）。
			"nodes": d.Nodes,
			// v0.56 ask 批准动作面（启动投影面第三段，workflow-runtime.md §11.5）：
			// state=pending|approved|rejected（approved≠spawn 已启动——真实执行仍 observe）。
			"approval": map[string]any{"state": approvalIdx[matchingKeyOfRecord(d)], "approvalId": matchingKeyOfRecord(d)},
			// v0.57 spawn 接线声明投影（启动投影面末段，workflow-runtime.md §11.7——零值键
			// =代际判别器）：approved 批准投影行 → {declared:true, wired:false, target, …}
			// 接线声明形态（approved≠启动——真实启动=agent-session 域 deferred，红线 a）。
			"spawn": spawnPayload(spawnIdx[matchingKeyOfRecord(d)]),
			"at":    d.At.UTC().Format(time.RFC3339Nano),
		})
	}
	return map[string]any{
		"count": len(items), "accepted": st.Accepted, "dropped": st.Dropped, "dispatches": items,
	}
}

// spawnPayload spawn 接线声明 → 载荷行（/v1/agents/dispatches spawn 键——键恒在=代际判别器；
// 零值声明=接线缺席 `{declared:false, wired:false}` 诚实形态——pending/rejected 行或批准投影
// 面缺席照落零值）。
func spawnPayload(d flowbind.SpawnDeclaration) map[string]any {
	return map[string]any{
		"declared": d.Declared, "wired": d.Wired, "target": d.Target,
		"approvalId": d.ApprovalID, "rv": d.RV, "eventId": d.EventID,
	}
}

// legacyRowMatchesQ #393 搜索词兜底匹配（旧 runStore 无下推能力时的内存过滤——与
// runtimestore SQLite/memory 实现同形态：全数字=run 号 OR 词；否则五词段包含匹配）。
func legacyRowMatchesQ(rr runtimestore.RunRow, qq string) bool {
	if n, err := strconv.ParseInt(qq, 10, 64); err == nil && n > 0 && rr.Run == n {
		return true
	}
	low := strings.ToLower(qq)
	for _, v := range []string{rr.Workflow, rr.Title, rr.Involved, rr.EventID, rr.DedupKey} {
		if strings.Contains(strings.ToLower(v), low) {
			return true
		}
	}
	return false
}

func projectApprovalReview(item map[string]any, r workflow.RunRecord) {
	if v := workflow.ReviewForRun(r); v != nil {
		item["approvalReview"] = v
	}
}

// Existing gates can predate the persisted briefing. Enrich only the same
// pending run, never a completed or unrelated record from the live ring.
func enrichPendingReviews(payload map[string]any, runs RunFace) {
	live, ok := runs.(interface {
		RunOf(int64) (workflow.RunRecord, bool)
	})
	if !ok {
		return
	}
	items, _ := payload["runs"].([]map[string]any)
	for _, item := range items {
		review, _ := item["approvalReview"].(*workflow.ApprovalReview)
		if review == nil || review.Complete {
			continue
		}
		r, found := live.RunOf(review.Run)
		if !found || r.EventID != item["eventId"] || r.Workflow != item["workflow"] || r.Status != item["status"] || r.Phase != item["phase"] {
			continue
		}
		if current := workflow.ReviewForRun(r); current != nil && current.Complete && current.Workflow == review.Workflow && current.Ticket == review.Ticket {
			item["approvalReview"] = current
		}
	}
}
