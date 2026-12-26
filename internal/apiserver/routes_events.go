// routes_events.go —— 事件域路由组（R-ENG-7 server.go 拆分：纯搬家零语义变化——
// 事件注入/事件归档查询/关注报告/收件箱/会话活性面与各自请求体、错误映射 helper
// 自 server.go 原位迁入，handler 体逐字节保持不动；装配与公共 helper 仍在 server.go）。
package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/humanattention"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/i18n"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/metricsinfo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionliveness"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// registerEventRoutes 事件域路由注册（events / attention / inbox / sessions——纯搬家）。
func registerEventRoutes(d *deps, mux *http.ServeMux) {
	sch := d.sch
	objects := d.objects
	applier := d.applier
	drafts := d.drafts
	runs := d.runs
	wakes := d.wakes
	publisher := d.publisher
	o := d.o
	eventLog := o.eventLog
	agentScopes := o.agentScopes
	// 事件注入面（v0.20 发布面首段，concepts/event.md 规则 8；写面随 --allow-apply 门控，
	// 未开启恒 405 与 apply 写面同口径）：POST /v1/events——类型注册校验（Scheme.eventTypes，
	// 事件只校验类型注册）→ 主体发布权判定（publish × events 资源域，与 apply 写权限域分立）
	// → level 缺省=注册表 defaultLevel 投影 → 总线发布（与引擎内部事件同一条主干：窗口去重/
	// 订阅派发/event_log 归档零旁路）。注入通道 source 由服务侧判定恒 human，载荷声明的 source
	// 不采纳（来源标注是审计事实不是请求参数）；回执 {id,type,dedupKey,level,source,involved}
	// 与留痕 eventId 同源。旧构建（face 缺席）经兜底 handler 返回 405=代际判别器。
	mux.HandleFunc("POST /v1/events", func(w http.ResponseWriter, r *http.Request) {
		if publisher == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "事件注入面未开启（cored 缺 --allow-apply；缺省只读）"})
			return
		}
		var req eventsRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		if req.Source != "" && req.Source != eventpub.SourceHuman {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("载荷声明的 source=%q 不采纳：来源标注由服务侧判定（注入通道恒 %s）", req.Source, eventpub.SourceHuman)})
			return
		}
		subject := subjectFrom(r, req.Subject)
		if authenticatedSubject(r) && req.Type == workflow.SignalResume {
			req.Actor = subject.ID()
		}
		ev, err := publisher.Publish(eventpub.Request{
			Type: req.Type, Involved: req.Involved, Level: req.Level, DedupKey: req.DedupKey,
			Scope: req.Scope, Run: req.Run, Decision: req.Decision,
			FilesTouched: req.FilesTouched, Verdict: req.Verdict, Lessons: req.Lessons, // #217 改动账透传
			Actor: req.Actor, Note: req.Note, DelegatedBy: req.DelegatedBy, // #276 人工介入主体/理由/代批透传
			SessionID: req.SessionID, TranscriptPath: req.TranscriptPath, Transcript: req.Transcript, // #331 会话 transcript 引用/正文透传
		}, subject)
		if err != nil {
			writePublishErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id": ev.ID, "type": ev.Type, "dedupKey": ev.DedupKey,
			"level": ev.Level, "source": ev.Source, "involved": ev.Involved,
			"scope": ev.Scope, // metadata.scope 回执（BUG-010——显式声明或 involved 推导回填后的生效词）
		})
	})
	// 关注报告（R-UX-6 / concepts/attention.md；2026-11-26）：读侧派生，确定性候选+facts+
	// 证据链；v1 规则版（generatedBy=rules，LLM 叙述/缓存/权限指纹后续段）。数据源=objects+
	// runs+eventLog+inbox；face 缺席=degraded 报告（不 405，不空白）。只读 GET。
	mux.HandleFunc("GET /v1/attention", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, attentionReport(r.Context(), objects, runs, o, sch.HiddenEventTypes(), drafts))
	})
	// 通知中心收件箱投影面（v0.56 R-10——console-adoption.md §1.25「待你处理收件箱」页面兜底
	// 首段 + notification.md 规则 6「未配置通知通道=仅页面展示」的机读落点）。四类判定分类
	// （机械判定=读面现读自分类——console 不自建持久状态红线 2）：NeedsHuman（归档 NeedsHuman
	// ∧Escalate 行——acceptance.md §9 接管链）；ApprovalNeeded（归档行——审批提升人注意终态族）
	// ∧批准投影挂起行（v0.56 派单 ask 批准动作面——flowbind.SyncApprovals 同一投影）；Proposal
	// 待批（status=submitted 提案——capability B 状态机词汇）；DocReview（草稿缓存行——代改代审
	// 的家，apply.md §6）。载荷 {count, classes, items, watchdog}；行含 class/kind/name/scope/
	// digest/eventId/at/link（link=console 深链路由——规则 6 页面兜底入口恒达操作面）。
	// face 缺席=503（防御面）；旧构建 405=代际判别器。watchdog 投影={approvals, pending,
	// approveIdle}——真实形态（approveIdle=true=批准投影无挂起待决，非停摆）。
	// #36 后端第一段：Accept-Language → context → digest 译词（zh 恒等；en 查 en.json，
	// 缺译回退中文键本身）。机读分类词/深链/事件锚零变更——只碰展示用 digest。
	mux.HandleFunc("GET /v1/inbox/notices", personalNotices)
	mux.HandleFunc("GET /v1/inbox", func(w http.ResponseWriter, r *http.Request) {
		if o.inbox == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "通知中心收件箱面未接线（装配缺 flowbind 批准投影 sink）"})
			return
		}
		ctx := i18n.WithLocale(r.Context(), i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language")))
		writeJSON(w, http.StatusOK, inboxPayloadLocalized(ctx, objects, drafts, o.inbox, o.eventLog, runs, o.runStore))
	})
	// 会话活性面（KI-003，event.md 规则 14；agent-session.md §7）：
	// POST /v1/sessions/heartbeat=会话侧心跳注册（--allow-apply 门控——写面动作与注入面同开关）；
	// GET /v1/sessions=查询面恒开（判定态=state 词 suspected-stall 判定词 SuspectedStall 的 DB 形态）。
	mux.HandleFunc("POST /v1/sessions/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		if o.sessionLiveness == nil {
			writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "sessionliveness: 会话活性面未装配（--session-watch-interval）"})
			return
		}
		var req sessionliveness.Heartbeat
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sessionliveness: 心跳载荷解析失败: " + err.Error()})
			return
		}
		// 心跳防伪（v0.56——agent-session.md §7 心跳面唯一口径）：watchdog 自身动作的续租
		// （source=watchdog——注入「继续」后的活性观测心跳）不可经本面自报（来源伪冒=自续租
		// 死循环）；watchdog 侧经 BeatSource 落行，HTTP 面一律拒收（形态校验前置于写面门控）。
		// 判定/注入动作不续租语义（v0.54 既有：状态迁移不续租）随行不变。
		if req.Source == "watchdog" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sessionliveness: 心跳来源=watchdog 不可经注册面上报（判定面自续租禁入——agent-session.md §7 心跳面唯一口径）"})
			return
		}
		if applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "写面关断（--allow-apply 未开启）——心跳注册面随写面门控"})
			return
		}
		if err := o.sessionLiveness.Beat(req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sessionId": req.SessionID, "at": time.Now().UTC().Format(time.RFC3339Nano)})
	})
	mux.HandleFunc("GET /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		if o.sessionLiveness == nil {
			writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "sessionliveness: 会话活性面未装配（--session-watch-interval）"})
			return
		}
		limit := atoiDefault(r.URL.Query().Get("limit"), 200)
		rows, err := o.sessionLiveness.Heartbeats(limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count": len(rows), "sessions": rows,
			"watchdog": map[string]any{
				"enabled":        o.sessionLiveness.Enabled(),
				"interval":       o.sessionLiveness.Interval().String(),
				"stallThreshold": o.sessionLiveness.Threshold().String(),
				"healRetryLimit": o.sessionLiveness.HealLimit(),
			},
		})
	})
	// 事件归档查询面（v0.36 console 读面首段，cored-bridge.md §2 `GET /v1/events`）：
	// event_log 归档行的最新优先查询投影（limit/type/level/involved/since/until 六参最小集；
	// limit≤0=缺省 50，>500 收敛 500——读面防拖库，全量走重建/导出面）。since/until=半开窗
	// [since, until)（until 严格不含端点——E7 向后分页游标：取上一页最旧行 ts 翻页，零重叠）。
	// 只读投影恒开（face 随 ops DB 装配恒在）；旧构建（face 缺席路由未注册）经兜底 handler
	// 返回 405=代际判别器。数据来源=归档（event.md：审计素材）， Welcome 最近重要事件与
	// 事件流页（E6）共用本面——渲染数据无双源红线（console-adoption.md §5 规则 2）。
	// visibility 过滤（BUG-010，event.md 规则 18）：默认视窗只出 tier≠infra（生效形态
	// default-hidden）的类型——type→tier/visibility 映射以 scheme 注册表为唯一权威逐请求
	// 现取（热刷新跟随；未注册类型不在隐藏集=按 domain/default-visible 处理不误伤）；
	// `?showInfra=true` 显式展开（调试视图勾选）。`?agent=<锚>` 消费闸（BUG-010 规则 19③）：
	// 逐行过 flowbind.AgentScopeGate 同一判定（与派发闸共用 Resolver）——Agent 会话取事件
	// 越界行服务侧过滤（不可见即不可消费），行级拦截不逐条告警（请求级注记一次）。
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
		if eventLog == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "事件归档查询面未接线（装配缺 ops DB 口面）"})
			return
		}
		hidden := sch.HiddenEventTypes() // 注册表现取（type→tier/visibility 唯一权威；未注册不误伤）
		q := opslog.EventQuery{
			Type:        r.URL.Query().Get("type"),
			Level:       r.URL.Query().Get("level"),
			Involved:    r.URL.Query().Get("involved"),
			Limit:       atoiDefault(r.URL.Query().Get("limit"), 0),
			HiddenTypes: hidden,
			ShowInfra:   r.URL.Query().Get("showInfra") == "true",
		}
		if raw := r.URL.Query().Get("since"); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("since 不可解析（需 RFC3339）: %v", err)})
				return
			}
			q.Since = t
		}
		if raw := r.URL.Query().Get("until"); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("until 不可解析（需 RFC3339）: %v", err)})
				return
			}
			q.Until = t
		}
		// 消费闸（BUG-010 规则 19③）：agent 参数给出=Agent 取事件视窗，行级过闸过滤。
		var consumer string
		if raw := r.URL.Query().Get("agent"); raw != "" {
			if agentScopes == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "消费闸未接线（装配缺 Agent scope 解析面——cored 缺文档库）"})
				return
			}
			consumer = raw
		}
		if r.URL.Query().Get("view") == "catalog" {
			if consumer != "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Agent 订阅查询请使用事件窗口"})
				return
			}
			d.serveEventCatalogue(w, r, eventLog, sch, q)
			return
		}
		rows, err := eventLog.QueryEvents(q)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		// 消费闸（T-ENG-01 两级隔离同源——soft scope 只作订阅路由放行，hard 走 BUG-010 拦阻）。
		gate := &flowbind.AgentScopeGate{Resolver: agentScopes, Isolation: sch}
		blocked := 0
		items := make([]map[string]any, 0, len(rows))
		for _, e := range rows {
			if consumer != "" {
				ok, blk := gate.JudgeConsume(e.Scope, consumer)
				if !ok {
					blocked++ // 越界行不投毒给消费面：服务侧过滤（不可见即不可消费——规则 19③）
					log.Printf("apiserver: %s\n", blk.BlockedNote())
					continue
				}
			}
			items = append(items, eventRowOf(sch, e)) // 行投影构造器（清单与 snapshot events 聚合零双源）
		}
		resp := map[string]any{"count": len(items), "events": items}
		if consumer != "" {
			resp["agent"] = consumer
			resp["scopeBlocked"] = blocked // 请求级拦截注记（可见不静默；行级不逐条刷屏）
		}
		writeJSON(w, http.StatusOK, resp)
	})
	// 单事件详情读面（v0.66 R-ENG §3——`GET /v1/events/{eventId}`；G-08 补强：事件详情↔
	// 最近 loop↔session 链）：归档行直投（EventQuery.EventID 精确直取，404=不在归档——
	// + **顶层形态平铺**（console 详情屏读顶层 type/level/ts/involved/run/
	// agentSession/session/wake——归档行键同源直投零新源；结构化 event 键保持不动零迁移；
	// involvedRef=involved 三段对象键解析，畸形/非对象引用=null 不编造）。关联链：
	// ① 同 eventId 的 run（runs face 环内过滤——face 缺席=null）+ 顶层便利词 run/runPhase/
	//    runStatus（console 链路条深链读词，取最近一条命中）；
	// ② 同 dedupKey 后续事件（EventQuery.DedupKey 查询，剔除本行，limit 20 有界——dedupKey
	//    空=无聚合键无后续）；
	// ③ loop wake（wakes face 同 eventId 的 LoopRequested 唤醒序号——事件页「循环唤醒」
	//    链路条；face 缺席/未命中=null）；
	// ④ session/agentSession：词位预留恒 null（真实启动=agent-session 域 declared-deferred，
	//    本构建无事件→会话数据源——不编造，console 缺词不渲染）。
	// 详情面 ShowInfra=true（显式单事件查阅——visibility 默认窗不适用于直取详情，与
	// `?showInfra=true` 调试视图同口径）。face 缺席=503（防御面同 GET /v1/events）。
	mux.HandleFunc("GET /v1/events/{eventId}", func(w http.ResponseWriter, r *http.Request) {
		if eventLog == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "事件归档查询面未接线（装配缺 ops DB 口面）"})
			return
		}
		id := r.PathValue("eventId")
		if id == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "eventId 必填"})
			return
		}
		rows, err := eventLog.QueryEvents(opslog.EventQuery{EventID: id, Limit: 1, ShowInfra: true})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if len(rows) == 0 {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "事件不在归档（归档行不删不改—— eventId 与发布回执同源）", "eventId": id})
			return
		}
		e := rows[0]
		evRow := eventRowOf(sch, e) // 归档行直投（与清单/snapshot events 同一构造器零双源）
		out := map[string]any{
			"event":        evRow,                     // 结构化直投（v0.66 形态保持——既有消费者零迁移）
			"involvedRef":  involvedRefOf(e.Involved), // involved 三段对象键解析（对象引用才非 null）
			"session":      nil,                       // 词位预留（declared-deferred——不编造）
			"agentSession": nil,                       // 词位预留（declared-deferred——不编造）
		}
		// 顶层形态平铺（console 详情屏 known 词表——归档行键同源直投；involved 顶层=原文字形）。
		for k, v := range evRow {
			out[k] = v
		}
		// A completion signal targets an existing run. A trigger can start several.
		projection := func(rr workflow.RunRecord, relation string) map[string]any {
			return map[string]any{
				"run": rr.Run, "workflow": rr.Workflow, "workflowScope": rr.WorkflowScope,
				"phase": rr.Phase, "status": rr.Status, "relation": relation,
				"startedAt": rr.StartedAt.UTC().Format(time.RFC3339Nano),
			}
		}
		var runRef map[string]any
		var matched []map[string]any
		if runs != nil {
			matched = []map[string]any{}
			for _, rr := range runs.State().Runs {
				if e.Run > 0 && e.Run == rr.Run {
					runRef = projection(rr, "target")
					matched = append(matched, runRef)
				} else if rr.EventID == e.EventID {
					ref := projection(rr, "trigger")
					matched = append(matched, ref)
					if e.Run <= 0 {
						runRef = ref
					}
				}
			}
		}
		if e.Run > 0 && runRef == nil {
			if rr, ok := findRunForTrace(nil, o.runStore, e.Run); ok {
				runRef = projection(rr, "target")
				matched = append(matched, runRef)
			}
		}
		out["runs"] = matched
		if runRef != nil {
			out["runRef"] = runRef
			out["run"] = runRef["run"]
			out["runPhase"] = runRef["phase"]
			out["runStatus"] = runRef["status"]
		}
		// 关联链②：同 dedupKey 后续事件（本行剔除；空 dedupKey=无聚合键=null）。
		out["followUps"] = faceOrNil(e.DedupKey != "", func() any {
			dups, err := eventLog.QueryEvents(opslog.EventQuery{DedupKey: e.DedupKey, Limit: 20, ShowInfra: true})
			if err != nil {
				return nil // 读失败=null （诚实投影）
			}
			follows := []map[string]any{}
			for _, d := range dups {
				if d.EventID == e.EventID {
					continue
				}
				follows = append(follows, map[string]any{
					"ts": d.Ts.UTC().Format(time.RFC3339Nano), "eventId": d.EventID,
					"type": d.Type, "level": d.Severity, "dedupKey": d.DedupKey,
				})
			}
			return follows
		})
		// 关联链③：loop wake（wakes face 同 eventId 的 LoopRequested 唤醒序号；face 缺席/未命中=null）。
		if wakes != nil {
			st := wakes.State()
			for i := len(st.Wakes) - 1; i >= 0; i-- {
				if st.Wakes[i].EventID == e.EventID && st.Wakes[i].Type == schemelib.EventTypeLoopRequested {
					out["wake"] = st.Wakes[i].Wake
					break
				}
			}
		}
		writeJSON(w, http.StatusOK, out)
	})
	// 会话文档修改留痕面（issue #35 docface）：POST=会话内 dsh edit/write 成功后的留痕+
	// 设计仓草稿回填（同轮发 SessionDocEdited 事件 + DesignDoc 草稿 upsert——inbox DocReview
	// 待批；Apply 前 docsRoot 零变更）；GET=会话详情页「文档修改」清单（归档事件+草稿+Apply
	// 状态三面合并投影，零二次源）。写面随 --allow-apply 门控（publisher/designDocs 同开关）。
	registerSessionDocEditRoutes(d, mux)
}

// ───────────────── 会话文档修改留痕面（issue #35 [docface]） ─────────────────

// sessionDocEditPath 会话文档留痕文件的后缀判据（正文=.md；属性调整=<md>.metadatainfo 侧车）。
// 与 docrepo 侧车白名单（validateSidecarPath）同形态，非文档文件（.ts/.go…）零留痕。
func isSessionDocPath(path string) bool {
	return strings.HasSuffix(path, ".md") || strings.HasSuffix(path, ".metadatainfo")
}

// sessionDocEdgeKey 会话文档事件的归档键（dedupKey 唯一自由载荷位——event_log 归档行无 detail 列）：
// `sessiondoc:<session>:<repo>/<path>:<hash8>:<action>:<oldLines>→<newLines>`。
// 同会话同文件同内容重入=同键（5s 窗口聚合——重复触发不刷屏）；实质变更=新 hash 键=新归档行。
func sessionDocEdgeKey(sessionID, repo, path, action, content string, oldLines, newLines int) (string, string) {
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])[:8]
	if repo == "" {
		repo = "workspace"
	}
	return fmt.Sprintf("sessiondoc:%s:%s/%s:%s:%s:%d→%d", sessionID, repo, path, hash, action, oldLines, newLines), hash
}

// sessionDocKeyParts 归档键 → 投影（冒号分隔；path 自身不含冒号——repo/path 形如 core_design/rule/rule.md）。
// 畸形键（旧行/外部注入）=零值不编造；面向 UI 的诚实降级。
func sessionDocKeyParts(key, sessionID string) (repo, path, action, hash string, oldLines, newLines int) {
	rest := strings.TrimPrefix(key, "sessiondoc:"+sessionID+":")
	if rest == key {
		return
	}
	seg := strings.SplitN(rest, ":", 4)
	if len(seg) != 4 {
		return
	}
	loc := seg[0]
	if i := strings.IndexByte(loc, '/'); i > 0 {
		repo, path = loc[:i], loc[i+1:]
	} else {
		path = loc
	}
	hash = seg[1]
	action = seg[2]
	fmt.Sscanf(seg[3], "%d→%d", &oldLines, &newLines)
	return
}

// sessionDocEditRequest POST /v1/sessions/{id}/doc-edits 载荷（dsh 插件 docface 桥注入）。
// repo=设计仓注册名（core_design|core_system_instance）；空=工作区普通文档（只留痕不落草稿）。
type sessionDocEditRequest struct {
	ExpectedUpdatedAt *string `json:"expectedUpdatedAt"`
	BaseSHA           string  `json:"baseSha"`

	Repo     string          `json:"repo"`
	Path     string          `json:"path"`
	Tool     string          `json:"tool"`
	Action   string          `json:"action"`
	Content  string          `json:"content"`
	Summary  string          `json:"summary"`
	OldLines int             `json:"oldLines"`
	NewLines int             `json:"newLines"`
	Subject  *subjectRequest `json:"subject"`
}

// sessionDocEditFieldManager / sessionDocEditReasonRef 草稿溯源串（DocReview 行 digest 带会话锚——
// inbox 一眼可见「哪个会话的哪次文档修改待审」；fieldManager 与 reasonRef 双锚同源零硬编码）。
func sessionDocEditFieldManager(sessionID string) string { return "session:docface:" + sessionID }
func sessionDocEditReasonRef(sessionID, repo, path string) string {
	return "session-doc:" + sessionID + ":" + repo + "/" + path
}

// registerSessionDocEditRoutes 会话文档修改面路由注册（POST 写+GET 读——随 registerEventRoutes 装配）。
func registerSessionDocEditRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/sessions/{sessionId}/doc-edits", func(w http.ResponseWriter, r *http.Request) {
		if d.publisher == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "会话文档留痕写面未开启（cored 缺 --allow-apply）"})
			return
		}
		sessionID := strings.TrimSpace(r.PathValue("sessionId"))
		if sessionID == "" || strings.ContainsAny(sessionID, "/\\ \t\r\n") || len(sessionID) > 128 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sessionId 不合法"})
			return
		}
		if d.o != nil && d.o.chat != nil {
			mode, err := resolveSessionChatMode(d, r, sessionID, "")
			if err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
				return
			}
			if !mode.Gate(sessionchat.ModeChatEdit, sessionchat.CapabilityDocEdit) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前 chat 模式未启用文档编辑"})
				return
			}
		}
		var req sessionDocEditRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		path := strings.TrimSpace(req.Path)
		if !isSessionDocPath(path) || strings.Contains(path, "..") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "path 须为 .md 或 .metadatainfo 文档路径（路径穿越拒绝）"})
			return
		}
		repo := strings.TrimSpace(req.Repo)
		if repo == builtinDesignRepo {
			writeDesignDocErr(w, docrepo.ErrForbidden)
			return
		}
		action := strings.TrimSpace(req.Action)
		if action == "" {
			action = "edit"
		}
		dedupKey, hash := sessionDocEdgeKey(sessionID, repo, path, action, req.Content, req.OldLines, req.NewLines)
		// 事件先发：权限/类型注册闸门前置——失败则草稿不落（不留「有草稿无留痕」的半截面）。
		ev, err := d.publisher.Publish(eventpub.Request{
			Type: schemelib.EventTypeSessionDocEdited, Involved: sessionliveness.SessionScope(sessionID),
			Level: "info", DedupKey: dedupKey, Scope: "global",
		}, subjectFrom(r, req.Subject))
		if err != nil {
			writePublishErr(w, err)
			return
		}
		out := map[string]any{"ok": true, "eventId": ev.ID, "involved": ev.Involved,
			"dedupKey": dedupKey, "hash": hash, "draft": false}
		// 设计仓文件=草稿进审（代改代审闭环）：白名单闸在 docrepo（未注册仓/越权路径拒绝）；
		// 侧车 .metadatainfo 走 ReadSidecar 校验（剥离后缀后须过 .md 白名单）。
		if repo != "" {
			dd, drafts := d.o.designDocs, d.drafts
			if dd == nil || !dd.WriteEnabled() {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "设计文档写面未开启（--design-repo 需随 --allow-apply）"})
				return
			}
			if drafts == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "草稿缓存未配置"})
				return
			}
			var rdErr error
			if strings.HasSuffix(path, ".metadatainfo") {
				_, rdErr = dd.ReadSidecar(repo, path)
			} else {
				_, rdErr = dd.Read(repo, path)
			}
			if rdErr != nil && !errors.Is(rdErr, docrepo.ErrNotFound) {
				writeDesignDocErr(w, rdErr)
				return
			}
			nd := &draft.Draft{
				Kind: docrepo.DraftKind, Scope: repo, Name: path, Content: []byte(req.Content),
				FieldManager: sessionDocEditFieldManager(sessionID),
				ReasonRef:    sessionDocEditReasonRef(sessionID, repo, path),
				Summary:      strings.TrimSpace(req.Summary), BaseRV: 0,
			}
			nd.BaseSHA = req.BaseSHA
			if err := saveDesignDraft(drafts, nd, req.ExpectedUpdatedAt); err != nil {
				writeDraftErr(w, err)
				return
			}
			out["draft"] = true
			out["updatedAt"] = nd.UpdatedAt.UTC().Format(time.RFC3339Nano)
			out["resource"] = docrepo.ObjectKey(repo, path)
		}
		writeJSON(w, http.StatusOK, out)
	})
	// 读面恒开（与 GET /v1/events 同族）：归档事件为骨，草稿+Apply 状态为投影——
	// 三面同源现读（会话详情页「文档修改」清单唯一数据源）。
	mux.HandleFunc("GET /v1/sessions/{sessionId}/doc-edits", func(w http.ResponseWriter, r *http.Request) {
		sessionID := strings.TrimSpace(r.PathValue("sessionId"))
		if sessionID == "" || strings.ContainsAny(sessionID, "/\\ \t\r\n") || len(sessionID) > 128 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sessionId 不合法"})
			return
		}
		if d.o.eventLog == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "事件归档查询面未接线（装配缺 ops DB 口面）"})
			return
		}
		involved := sessionliveness.SessionScope(sessionID)
		rows, err := d.o.eventLog.QueryEvents(opslog.EventQuery{
			Type: schemelib.EventTypeSessionDocEdited, Involved: involved, Limit: 500,
			HiddenTypes: d.sch.HiddenEventTypes(),
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		// 关联面（同进程现读，零二次源）：草稿按会话溯源串筛；SystemChannel 按 DesignDoc 锚筛。
		var drafts []*draft.Draft
		if d.drafts != nil {
			for _, x := range d.drafts.List() {
				if x != nil && (x.FieldManager == sessionDocEditFieldManager(sessionID) ||
					strings.HasPrefix(x.ReasonRef, "session-doc:"+sessionID+":")) {
					drafts = append(drafts, x)
				}
			}
		}
		var applied []opslog.EventLog
		if d.o.eventLog != nil {
			applied, _ = d.o.eventLog.QueryEvents(opslog.EventQuery{Type: schemelib.EventTypeSystemChannel, Limit: 500,
				HiddenTypes: d.sch.HiddenEventTypes()})
		}
		items := make([]map[string]any, 0, len(rows))
		for _, e := range rows {
			repo, path, action, hash, oldLines, newLines := sessionDocKeyParts(e.DedupKey, sessionID)
			resource := docrepo.ObjectKey(repo, path)
			var draftRow map[string]any
			for _, x := range drafts {
				if x.Scope == repo && x.Name == path {
					draftRow = map[string]any{"present": true, "summary": x.Summary,
						"fieldManager": x.FieldManager, "updatedAt": x.UpdatedAt.UTC().Format(time.RFC3339Nano)}
					break
				}
			}
			appliedAt := ""
			for _, a := range applied {
				if a.Involved == resource && a.Ts.After(e.Ts) {
					appliedAt = a.Ts.UTC().Format(time.RFC3339Nano)
					break
				}
			}
			status := "untracked"
			if appliedAt != "" {
				status = "applied"
			} else if draftRow != nil {
				status = "review"
			}
			items = append(items, map[string]any{
				"ts": e.Ts.UTC().Format(time.RFC3339Nano), "eventId": e.EventID,
				"type": e.Type, "involved": e.Involved, "dedupKey": e.DedupKey,
				"repo": repo, "path": path, "resource": resource, "hash": hash,
				"action": action, "oldLines": oldLines, "newLines": newLines,
				"summary": nilIfEmpty(draftSummaryOf(draftRow)), "draft": draftRow,
				"appliedAt": nilIfEmpty(appliedAt), "status": status,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count": len(items), "sessionId": sessionID, "involved": involved, "items": items,
		})
	})
}

// draftSummaryOf 草稿摘要投影。
func draftSummaryOf(row map[string]any) string {
	if row == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(row["summary"]))
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// inboxNeedsHumanWindow NeedsHuman 类实际收敛窗（F-09 ④/2026-11-26 扫描整改——append-only
// 归档历史不等于待办：收件箱行集按 level-triggered 口径只投影窗内行，窗外陈旧 Escalate/
// NeedsHuman 不再以 64 条无字行注水待办面；窗口缺省 72h=同因聚合 dedup 窗（10m）的量级
// 上界，覆盖「人一个工作周期」的注意力半径，window 用尽=该原因已过实际注意期）。
const inboxNeedsHumanWindow = 72 * time.Hour

// inboxPayload GET /v1/inbox 载荷构造器（原 handler 内联体原样上提——snapshot 面与路由
// 共用同一构造器零双源，R-ENG-7 拆分注记；face 缺席由调用方先行判 nil）。
func inboxPayload(objects ObjectSource, drafts DraftStaging, face InboxFace, eventLog EventLogFace, runs RunFace, runStore RunRecordStore) map[string]any { // runStore=#245 扩展：运行环外 run 终态判读（nil=缺席保守保留）
	var evs []opslog.EventLog
	if eventLog != nil {
		// 三类人注意事件各拉一窗（type 精确过滤——归档窗 SystemChannel 刷屏不挤占人注意行；
		// 半开窗语义=QueryEvents 既有 limit 口径）。NeedsHuman 族实际收敛：since=now-窗
		// （level-triggered 口径，2026-11-26 F-09——窗外陈旧行不再注水收件箱）。
		humanSince := time.Now().Add(-inboxNeedsHumanWindow)
		for _, typ := range []string{schemelib.EventTypeNeedsHuman, schemelib.EventTypeEscalate, schemelib.EventTypeApprovalNeeded} {
			q := opslog.EventQuery{Type: typ, Limit: 100, Since: humanSince} // 2026-12-01：三类统一窗内（ApprovalNeeded 历史行不再注水——真挂起由 pendRows 投影兜底）
			if rows, err := eventLog.QueryEvents(q); err == nil {
				evs = append(evs, rows...)
			}
		}
	}
	var draftRows []flowbind.InboxDraftRow
	bindDraftMeta := map[string]*draft.Draft{}
	if drafts != nil {
		for _, d := range drafts.List() {
			if d == nil || d.SupersededBy != "" || probeSource.MatchString(d.FieldManager) || strings.HasSuffix(strings.ToLower(d.Name), "-probe") || strings.HasSuffix(strings.ToLower(d.FieldManager), "-probe") {
				continue
			}
			draftRows = append(draftRows, flowbind.InboxDraftRow{Kind: d.Kind, Scope: d.Scope,
				Name: d.Name, FieldManager: d.FieldManager, UpdatedAt: d.UpdatedAt.UTC().Format(time.RFC3339Nano)})
			if d.Kind == proposalKind && (strings.HasPrefix(d.Name, "bind-friddle-") || d.FieldManager == "judge:bind-friddle") {
				bindDraftMeta[d.Scope+"/"+d.Name] = d
			}
		}
	}
	var propRows []flowbind.InboxProposalRow
	registered := make(map[string]bool)
	knownProposals := map[string]bool{}
	if objects != nil {
		if props, err := objects.List(context.Background(), proposalKind, ""); err == nil {
			for _, po := range props {
				registered[po.Scope+"/"+po.Name] = true
				if spec, ok := proposal.Parse(po.Content); ok {
					knownProposals[po.Scope+"/"+po.Name] = true
					propRows = append(propRows, flowbind.InboxProposalRow{Name: po.Name, Scope: po.Scope,
						Title: spec.Title, Status: spec.Status, UpdatedAt: ""})
				}
			}
		}
	}
	st := face.State()
	var pendRows []flowbind.InboxRow
	for _, r := range st.Records {
		if r.State != flowbind.ApprovalPending {
			continue // v0.58：终态行（已判定）零挂起行——回链闭环轮即生效（动作面 console 动作化）
		}
		scope := r.Scope
		if scope == "" {
			scope = "global"
		}
		if r.Proposal != "" && knownProposals[scope+"/"+r.Proposal] {
			continue
		}
		// v0.57 挂起行进行集（console-adoption.md §1.32 L59-UI-02——幽灵计数缺口收口）：
		// ask 批准投影挂起行=ApprovalNeeded 类条目行（行集与计数同源不翻倍——加法投影
		// 摘除，计数=行数）。落点=派单投影所在 wf 详情配置 tab（#/wf/<锚>——批准动作=
		// Apply workflow:approve 判定链路）。
		name := r.Connector
		anchor := r.Workflow
		if r.Kind == flowbind.DispatchKindProposal || r.Proposal != "" {
			name = r.Proposal
			anchor = r.Proposal
		}
		pendRows = append(pendRows, flowbind.InboxRow{
			Class: flowbind.InboxClassApprovalNeeded, Kind: "dispatch", Name: name, Scope: r.Scope,
			Digest:  "派单待批（" + anchor + " · autoLevel=" + r.AutoLevel + "）",
			EventID: r.EventID, At: r.At.UTC().Format(time.RFC3339Nano),
			Link:          "#/wf/" + anchor,
			Assignee:      r.Assignee,
			AssigneeBasis: r.AssigneeBasis,
			Channel:       r.Channel,
		})
	}
	// #183 gate 型待批渲染通路：run 审批闸挂起（status=suspended ∧ phase=AwaitingApproval
	// ）不走派单批准投影（SyncApprovals 只记 dispatch 形）——计数有、卡无可批的幽灵
	// 计数缺口。本处把 gate 型挂起 run 补进 pending 行集（kind=workflow）：行集与
	// 计数同源不翻倍，批准动作落 #/approvals 页（workflow:approve 判定链路同源）。
	// （#318 escalate-pause 行已在前段入 pendRows——计数同源不翻倍。）
	gateRows := 0
	if runs != nil {
		for _, gr := range runs.State().Runs {
			if gr.Status != workflow.RunSuspended || gr.SuspendWhy == "self-approve" || workflow.Phase(gr.Phase) != workflow.AwaitingApproval {
				continue
			}
			gateRows++
			gscope := gr.Owner
			if gscope == "" {
				gscope = "global"
			}
			row := flowbind.InboxRow{
				Class: flowbind.InboxClassApprovalNeeded, Kind: "workflow", Name: gr.Workflow, Run: gr.Run, Scope: gscope,
				Digest:  "run 闸待批（run=" + strconv.FormatInt(gr.Run, 10) + " · workflow=" + gr.Workflow + "）",
				EventID: gr.EventID, At: workflow.LastSuspendedAt(gr).UTC().Format(time.RFC3339Nano),
				Link: "#/approvals",
			}
			if review := workflow.ReviewForRun(gr); review != nil && review.Complete {
				row.Digest = fmt.Sprintf("%s · %s · #%d", review.Action, review.Target, gr.Run)
				row.Link = fmt.Sprintf("#/approvals/%d", gr.Run)
			}
			// 审批绑定主体（req-approval-bind-user-feishu）：run 闸挂起同样落到具体用户。
			if bf, ok := face.(interface {
				ApprovalBinding(string) (string, string, string)
			}); ok {
				row.Assignee, row.AssigneeBasis, row.Channel = bf.ApprovalBinding("Workflow/" + gscope + "/" + gr.Workflow)
			}
			pendRows = append(pendRows, row)
		}
	}
	// #318 escalate-pause 挂起渲染通路：run 升级停等（status=suspended ∧ phase=Paused ∧
	// suspendWhy=escalate）此前零卡片零动作入口（页头「Workflow 等你批的都在这里」承诺落空，
	// 22 个 developer-loop escalate run 只能 API 逐条处理）。本处补进 pending 行集（kind=escalate
	// ——挂起行集与计数同源不翻倍）：批准=#/approvals/:run（ApprovalGranted→EscalateResume 续行，
	// 既有引擎通路）；驳回=#/approvals/:run（ApprovalRejected→run 终态 Failed）。
	escRows := 0
	if runs != nil {
		for _, gr := range runs.State().Runs {
			if gr.Status != workflow.RunSuspended || workflow.Phase(gr.Phase) != workflow.Paused ||
				gr.SuspendWhy != workflow.SuspendEscalate {
				continue
			}
			escRows++
			gscope := gr.Owner
			if gscope == "" {
				gscope = "global"
			}
			pendRows = append(pendRows, flowbind.InboxRow{
				Class: flowbind.InboxClassApprovalNeeded, Kind: "escalate", Name: gr.Workflow, Run: gr.Run, Scope: gscope,
				Digest:  "run " + strconv.FormatInt(gr.Run, 10) + " 升级停等（escalate-pause）· workflow=" + gr.Workflow + " · 等人裁决",
				EventID: gr.EventID, At: workflow.LastSuspendedAt(gr).UTC().Format(time.RFC3339Nano),
				Link: "#/approvals/" + strconv.FormatInt(gr.Run, 10),
			})
		}
	}
	box := flowbind.BuildInbox(evs, draftRows, propRows, nil)
	// 2026-12-01 用户令「Escalate 不需要我处理」：报告类拆桶——NeedsHuman/Escalate 行=观测
	// 报告（升级自判已放行的通知/历史升级账），外挂 reports 桶不占待处理计数；count/classes
	// 只计可行动类（审批 pending/DocReview）。console 侧后续在报告区展示（#210 Agent辅助）。
	reports := make([]flowbind.InboxRow, 0, len(box.Items))
	actionable := box.Items[:0]
	for _, it := range box.Items {
		if it.Class == schemelib.EventTypeNeedsHuman { // escalate 事件行同落 NeedsHuman 类（BuildInbox 形态）
			reports = append(reports, it)
			continue
		}
		actionable = append(actionable, it)
	}
	box.Items = actionable
	if len(pendRows) > 0 {
		box.Items = append(box.Items, pendRows...) // 人注意优先类序由 BuildInbox 排序——挂起行同类合并后重排
		flowbind.SortInboxRows(box.Items)
		if box.Classes == nil {
			box.Classes = map[string]int{}
		}
		box.Classes[flowbind.InboxClassApprovalNeeded] += len(pendRows)
	}
	// The inbox contains actionable requests. The event log retains terminal and removed runs.
	stale := dropInactiveRunApprovals(box, evs, runs, runStore)
	box.Count = len(box.Items) // 报告类剥离后重算（reports 不计入）
	// 2026-12-01 用户令「我批啥了？待批申请我在批啥？」：审批行摘要必须自证内容——
	// ApprovalNeeded 行带 run 号（从 dedupKey approval-needed:<run> 取）+ 计划摘要（WorkflowPlan 实体
	// summary 首句）+ 风险（判决 DocumentDiff risk）+ 深链（#/approvals/<run>）。缺证据=诚实缺席形态，
	// 不编造。
	if runs != nil {
		evByID := map[string]opslog.EventLog{}
		for _, e := range evs {
			evByID[e.EventID] = e
		}
		runByNo := map[int64]workflow.RunRecord{}
		for _, rr := range runs.State().Runs {
			runByNo[rr.Run] = rr
		}
		for i := range box.Items {
			row := box.Items[i]
			if row.Class != flowbind.InboxClassApprovalNeeded || !strings.HasPrefix(row.Digest, schemelib.EventTypeApprovalNeeded) {
				continue
			}
			e, ok := evByID[row.EventID]
			if !ok {
				continue
			}
			// #400 键解析单点（workflow.RunOfApprovalNeededDedup——构造/解析同源）。
			runNo, _ := workflow.RunOfApprovalNeededDedup(e.DedupKey)
			if runNo == 0 {
				row.Digest += "（审批锚缺席——dedupKey 无 run 号，诚实缺口）"
				box.Items[i] = row
				continue
			}
			rr, ok := runByNo[runNo]
			if !ok {
				row.Digest = fmt.Sprintf("run %d 审批闸（run 不在投影——已回收/换代）", runNo)
				row.Link = "#/approvals"
				box.Items[i] = row
				continue
			}
			plan := planSummaryOf(objects, runNo)
			risk := approvalRiskOf(objects, runNo)
			row.Digest = fmt.Sprintf("run %d 待批 · 风险=%s · %s", runNo, risk, plan)
			row.Link = fmt.Sprintf("#/approvals/%d", runNo)
			_ = rr
			box.Items[i] = row
		}
	}
	// #155 链接先验证在册（#142/#146 同族纪律）：ApprovalNeeded 类 Proposal 行
	// 指向的对象未入库（intake prop-<hash> 孤儿——草稿未提交或被隔离闸拦截）
	// 时不再造对象深链——行集显式翻「提案对象不在册」形态 + 链接降级事件
	// 详情，（实测 prop-e52-b 死链课题的投影面根因）。
	if objects != nil {
		for i := range box.Items {
			r := box.Items[i]
			if r.Class == flowbind.InboxClassApprovalNeeded && r.Kind == schemelib.KindProposal && !registered[r.Scope+"/"+r.Name] {
				r.Digest = "提案对象不在册：" + r.Digest
				if r.EventID != "" {
					r.Link = "#/event/" + r.EventID
				} else {
					r.Link = ""
				}
				box.Items[i] = r
			}
		}
	}
	// #345 bind-friddle 审批项收件箱投影增强：带裁决点摘要、审批中心直达深链与主体绑定。
	if len(bindDraftMeta) > 0 {
		for i := range box.Items {
			r := box.Items[i]
			if r.Class != flowbind.InboxClassDocReview || r.Kind != proposalKind {
				continue
			}
			bd, ok := bindDraftMeta[r.Scope+"/"+r.Name]
			if !ok {
				continue
			}
			if s := strings.TrimSpace(bd.Summary); s != "" {
				r.Digest = s
			}
			r.Link = "#/approval/" + r.Name
			if bf, ok := face.(interface {
				ApprovalBinding(string) (string, string, string)
			}); ok {
				r.Assignee, r.AssigneeBasis, r.Channel = bf.ApprovalBinding("Proposal/" + r.Scope + "/" + r.Name)
			}
			if r.Assignee == "" {
				r.Assignee = "friddle"
				r.AssigneeBasis = flowbind.AssigneeBasisExplicit
			}
			box.Items[i] = r
		}
	}
	if eventLog != nil {
		for _, typ := range []string{schemelib.EventTypeApprovalGranted, schemelib.EventTypeApprovalRejected} {
			if decisions, err := eventLog.QueryEvents(opslog.EventQuery{Type: typ, Limit: 500}); err == nil {
				evs = append(evs, decisions...)
			}
		}
	}
	projection := humanattention.Project(append(box.Items, attentionRequests(objects, eventLog, evs)...), evs)
	box.Items, box.Count = projection.Rows, len(projection.Rows)
	// Older clients also read report totals here. They are never actionable.
	box.Classes = projection.Classes
	box.Classes[schemelib.EventTypeNeedsHuman] = len(reports)
	return map[string]any{
		"count": box.Count, "classes": box.Classes, "items": box.Items,
		// #245 已失效待批（所属 run 已终态）——不进计数，只报数（读面对账结果如实可见）。
		"stale":   stale,
		"reports": map[string]any{"count": len(reports), "items": reports},
		// #283 审批待办计数与审批屏同源：pending 改为对最终行集（stale 对账+挂起行合并后）
		// 逐行归类计数（ApprovalNeeded∧Proposal∧DocReview）——不再只数派单批准投影
		// （st.Records），items 里的待批提案不再出现「pending=0 但待批 1 件」的两面账。
		// #543（R-ENG-20 badge/tab/API 字段同源同值）：pending 语义单点=len(projection.Items)
		// ——消费面（badge/tab/胶囊/详情屏）读 items.length 或 pending 恒同值；
		// approvals.count=判定账全集（已决行含），明示不进待办
		// （core_design concepts/notification.md §6 规则 7 判定句②）。
		"approvals": map[string]any{"count": len(st.Records), "pending": len(projection.Items),
			"items": projection.Items, "records": approvalsPayload(st.Records)},
		"watchdog": map[string]any{"approvals": len(st.Records), "pending": len(projection.Items),
			"approveIdle": face.ApproveIdle()},
		// #543 判定句③（缓存回写代次闸时钟）：asOf=本次投影账时刻（RFC3339 UTC）——
		// 前端缓存回写只接受 asOf 不早于当前账的载荷，旧 snapshot 晚到不得复活旧数。
		"asOf": time.Now().UTC().Format(time.RFC3339Nano),
	}
}

func dropInactiveRunApprovals(box *flowbind.Inbox, events []opslog.EventLog, runs RunFace, store RunRecordStore) int {
	if len(box.Items) == 0 || (runs == nil && store == nil) {
		return 0
	}
	inactive := make(map[int64]bool)
	phaseByRun := make(map[int64]string)
	if runs != nil {
		for _, run := range runs.State().Runs {
			phaseByRun[run.Run] = run.Phase
			if metricsinfo.TerminalRunStatus(run.Status) {
				inactive[run.Run] = true
			}
		}
	}
	runByEvent := make(map[string]int64, len(events))
	gateEvent := make(map[string]bool)
	for _, event := range events {
		run := event.Run
		if event.Type == schemelib.EventTypeApprovalNeeded {
			if gateRun, ok := workflow.RunOfApprovalNeededDedup(event.DedupKey); ok {
				if run <= 0 {
					run = gateRun
				}
				gateEvent[event.EventID] = run == gateRun
			}
		}
		runByEvent[event.EventID] = run
	}
	runOf := func(row flowbind.InboxRow) int64 {
		if row.Run > 0 {
			return row.Run
		}
		if run := runByEvent[row.EventID]; run > 0 {
			return run
		}
		if text, ok := strings.CutPrefix(strings.TrimSpace(row.Digest), "run "); ok {
			id, _, _ := strings.Cut(text, " ")
			run, _ := strconv.ParseInt(id, 10, 64)
			return run
		}
		return 0
	}
	need := make(map[int64]bool)
	for _, row := range box.Items {
		if row.Class == flowbind.InboxClassApprovalNeeded {
			if run := runOf(row); run > 0 && !inactive[run] {
				need[run] = true
			}
		}
	}
	if retired, ok := store.(interface {
		RemovedRuns([]int64) ([]int64, error)
	}); ok && len(need) > 0 {
		ids := make([]int64, 0, len(need))
		for id := range need {
			ids = append(ids, id)
		}
		if removed, err := retired.RemovedRuns(ids); err == nil {
			for _, id := range removed {
				inactive[id] = true
				delete(need, id)
			}
		}
	}
	if len(need) > 0 && store != nil {
		// Read terminal rows outside the in-memory run window in one pass.
		queryable, hasPushdown := store.(RunQueryStore)
		var since int64
		for page := 0; page < 64; page++ {
			var rows []runtimestore.RunRow
			var err error
			if hasPushdown {
				rows, err = queryable.ListRunsQuery(runtimestore.RunQuery{Since: since, Limit: runStoreMergePage, Slim: true})
			} else {
				rows, err = store.ListRuns(runStoreMergePage, since)
			}
			if err != nil || len(rows) == 0 {
				break
			}
			for _, row := range rows {
				if need[row.Run] {
					if metricsinfo.TerminalRunStatus(row.Status) {
						inactive[row.Run] = true
					}
					if _, exists := phaseByRun[row.Run]; !exists {
						phaseByRun[row.Run] = row.Phase
					}
				}
			}
			if len(rows) < runStoreMergePage {
				break
			}
			since = rows[len(rows)-1].Cursor
		}
	}
	stale := 0
	kept := box.Items[:0]
	for _, row := range box.Items {
		if row.Class == flowbind.InboxClassApprovalNeeded {
			run := runOf(row)
			phase := phaseByRun[run]
			pastGate := row.Run == 0 && gateEvent[row.EventID] && phase != "" && phase != string(workflow.AwaitingApproval)
			if inactive[run] || pastGate {
				stale++
				continue
			}
		}
		kept = append(kept, row)
	}
	box.Items = kept
	if stale > 0 && box.Classes != nil {
		box.Classes[flowbind.InboxClassApprovalNeeded] = max(0, box.Classes[flowbind.InboxClassApprovalNeeded]-stale)
	}
	return stale
}

// inboxPayloadLocalized #36 收件箱 locale 钩子：原载荷构造器零改动（快照面继续走 zh 原形），
// 仅在 HTTP 读面对 items[].digest 按 context 语言翻译；locale 字段回显判定结果供消费方核对。
// 判定词 class/kind/eventId/link/计数一律不翻译（机读语义零漂移）。
//
// #313 慢因注记：1.7-2.4s 的主因不是多源并读本身，而是 #245 运行环外终态判读的「每个待判
// run 号各做一次全表页扫」（O(need×64页×2000行)）——已就地改单遍扫（下方），读面即回
// 亚秒级；短 TTL 缓存会破坏「批准→挂起行立即消失」的写穿透可见契约（inbox_face_test
// 同秒断言），故不取缓存形态。
func inboxPayloadLocalized(ctx context.Context, objects ObjectSource, drafts DraftStaging, face InboxFace, eventLog EventLogFace, runs RunFace, runStore RunRecordStore) map[string]any {
	out := inboxPayload(objects, drafts, face, eventLog, runs, runStore)
	out["locale"] = i18n.FromContext(ctx)
	if items, ok := out["items"].([]flowbind.InboxRow); ok {
		for i := range items {
			tr, _ := i18n.TranslateDigest(ctx, items[i].Digest)
			items[i].Digest = tr
		}
		out["items"] = items
	}
	// reports 桶同翻译（2026-12-01 报告类拆桶配套——locale 面双桶一致）。
	if rep, ok := out["reports"].(map[string]any); ok {
		if items, ok := rep["items"].([]flowbind.InboxRow); ok {
			for i := range items {
				tr, _ := i18n.TranslateDigest(ctx, items[i].Digest)
				items[i].Digest = tr
			}
			rep["items"] = items
		}
	}
	return out
}

// involvedRefOf involved 投影 → 对象键解析（kind/scope/name 三段——单事件详情关联链③；
// 畸形/非对象引用（段数不足或键空）=nil 不编造——与 run.go workflowRefOf 同构保守口径）。
func involvedRefOf(involved string) map[string]any {
	segs := strings.Split(involved, "/")
	if len(segs) < 3 || segs[0] == "" || segs[2] == "" {
		return nil
	}
	return map[string]any{"kind": segs[0], "scope": segs[1], "name": segs[2]}
}

// eventsRequest POST /v1/events 请求体（v0.20 发布面；source 仅接受 human 值或缺省——
// 服务侧强制判定，其他值=400）。
type eventsRequest struct {
	Type     string          `json:"type"`
	Involved string          `json:"involved"`
	Level    string          `json:"level"`
	DedupKey string          `json:"dedupKey"`
	Scope    string          `json:"scope"`    // 可选：metadata.scope 四层词显式声明（BUG-010；越词 400，缺席按 involved 推导）
	Run      int64           `json:"run"`      // 可选：审批信号目标 run 序号（0=按锚最新挂起 run；>0=定向 run）
	Decision string          `json:"decision"` // 可选：判断词（2026-11-28 workflow 分叉——完成回执携带的分叉边词，透传 Event.Decision）
	Source   string          `json:"source"`   // 载荷声明不采纳：非 human 值直接拒绝（来源=服务侧判定）
	Subject  *subjectRequest `json:"subject"`
	// #217 结构化改动账（可选——session_writeback 回整三词随 ServiceSessionCompleted 携带：
	// filesTouched[]/verdict/lessons[] 零校验透传 Event 同名键——装配层桥转交回写触发点入库）。
	FilesTouched []string `json:"filesTouched"`
	Verdict      string   `json:"verdict"`
	Lessons      []string `json:"lessons"`
	// #276 人工介入留痕：审批主体/代批委托方/审批理由或 escalation 答复内容。
	Actor       string `json:"actor"`
	Note        string `json:"note"`
	DelegatedBy string `json:"delegatedBy"`
	// #331 service 会话完成回执 transcript 引用/正文（ServiceSessionCompleted 携带）。
	SessionID      string `json:"sessionId"`
	TranscriptPath string `json:"transcriptPath"`
	Transcript     string `json:"transcript"`
}

// writePublishErr 发布面错误 → HTTP 状态码映射（cored-bridge.md §2.3 v0.20）。
func writePublishErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, eventpub.ErrNotRegistered):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case errors.Is(err, eventpub.ErrDenied):
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
	case errors.Is(err, eventpub.ErrNoType), errors.Is(err, eventpub.ErrLevel),
		errors.Is(err, eventpub.ErrScope), errors.Is(err, eventbus.ErrRejected):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

// eventRowOf 归档行 → 投影行（GET /v1/events 清单、单事件详情 event 直投与 snapshot
// events 聚合共用同一构造器零双源——tier/visibility 分层词随行，规则 18 机读判据；
// scope=metadata.scope 投影——BUG-010 归档行强制携带，旧行读侧推导兜底）。
func eventRowOf(sch *scheme.Scheme, e opslog.EventLog) map[string]any {
	tier, visibility := eventTierOf(sch, e.Type)
	row := map[string]any{
		"ts": e.Ts.UTC().Format(time.RFC3339Nano), "eventId": e.EventID,
		"type": e.Type, "source": e.Source, "involved": e.Involved,
		"dedupKey": e.DedupKey, "level": e.Severity, "routedTo": e.RoutedTo,
		"scope": e.Scope, "tier": tier, "visibility": visibility,
		// #168 审批族事件 run 一等锚：console pendingItems 按 run 号精确出队/建卡，
		// 不再退化到同 Workflow 锚误杀同锚其它挂起 run。
		"run": e.Run,
		// issue #324 载荷注记（openai CLI 登录 URL 透出等）：归档行原样回投——console
		// 事件流/审批卡据此渲染可点 URL；空=未携带。
		"note": e.Note,
	}
	if e.Type == schemelib.EventTypeSystemChannel {
		row["ref"] = eventbus.SystemRef(e.Source, e.Scope, e.EventID, e.Involved)
		if e.Source == "apply" {
			row["document"] = map[string]any{"kind": "DocApply", schemelib.EnvelopeFieldMetadata: map[string]string{"name": e.EventID, "scope": e.Scope}, schemelib.EnvelopeFieldSpec: map[string]any{"target": e.Involved, "action": e.Note, "versionKey": e.DedupKey, "at": e.Ts}}
		}
	}
	return row
}

// eventTierOf type→(tier, visibility) 投影（BUG-010，event.md 规则 18——注册表唯一权威；
// 未注册类型=domain/default-visible 缺省形态，不误伤野类型/旧类型行）。
func eventTierOf(sch *scheme.Scheme, typ string) (string, string) {
	if et, err := sch.LookupEventType(typ); err == nil {
		return et.EffectiveTier(), et.EffectiveVisibility()
	}
	return scheme.TierDomain, scheme.VisibilityDefaultVisible
}

// approvalsPayload 收件箱批准投影行（/v1/inbox approvals.records 载荷——pending/approved/
// rejected 三态形态随行；judgedAt 零值=未判定不投影）。
func approvalsPayload(rs []flowbind.ApprovalRecord) []map[string]any {
	out := make([]map[string]any, 0, len(rs))
	for _, r := range rs {
		out = append(out, map[string]any{
			"seq": r.Seq, "kind": r.Kind, "workflow": r.Workflow, "scope": r.Scope,
			"connector": r.Connector, "proposal": r.Proposal, "state": r.State,
			"autoLevel": r.AutoLevel, "rv": r.RV, "eventId": r.EventID,
			"approvalId": r.ApprovalID, "judgedBy": r.JudgedBy,
			// req-approval-bind-user-feishu 主体三键随行（issue #287：飞书回复裁决的权限
			// 判定消费 assignee——仅绑定人有效；空=未绑定，owner 兜底/拒绝不猜）。
			"assignee": r.Assignee, "assigneeBasis": r.AssigneeBasis, "channel": r.Channel,
			"judgedAt": nilIfZero(r.JudgedAt), "at": r.At.UTC().Format(time.RFC3339Nano),
		})
	}
	return out
}

// nilIfZero 零值时刻不投影（nil=未判定——与 SessionView HealedAt 同口径）。
func nilIfZero(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// planSummaryOf WorkflowPlan 实体 plan-run<N> 的 summary 首句（审批卡「批什么」证据；缺席=诚实形态）。
func planSummaryOf(objects ObjectSource, runNo int64) string {
	if objects == nil {
		return "计划摘要缺席（对象库未装配）"
	}
	o, err := objects.Get(context.Background(), schemelib.KindWorkflowPlan, "global", fmt.Sprintf("plan-run%d", runNo))
	if err != nil || o == nil {
		return "计划摘要缺席（plan-run" + strconv.FormatInt(runNo, 10) + " 不在册）"
	}
	var doc workflowPlanDoc
	if yaml.Unmarshal(o.Content, &doc) == nil {
		v := strings.TrimSpace(doc.Spec.Summary)
		if v != "" {
			v, _, _ = strings.Cut(v, "\n")
			if r := []rune(v); len(r) > 90 {
				return string(r[:90]) + "…"
			}
			return v
		}
	}
	return "计划摘要缺席（summary 键不在计划文档）"
}

// approvalRiskOf 判决 DocumentDiff inneragent-approval-run<N> 的 risk 词（缺席=unknown 诚实形态）。
func approvalRiskOf(objects ObjectSource, runNo int64) string {
	if objects == nil {
		return "unknown"
	}
	o, err := objects.Get(context.Background(), schemelib.KindDocumentDiff, "global", fmt.Sprintf("inneragent-approval-run%d", runNo))
	if err != nil || o == nil {
		return "unknown（判决文档不在册）"
	}
	for _, ln := range strings.Split(string(o.Content), "\n") {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "risk:") {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(t, "risk:")), "\"")
		}
	}
	return "unknown"
}
