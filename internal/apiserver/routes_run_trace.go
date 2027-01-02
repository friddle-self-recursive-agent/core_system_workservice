// routes_run_trace.go —— #276 workflow run 全留痕读/写面：
//   - GET  /v1/workflows/runs/{run}/trace         单 run 全链路溯源（为什么触发→节点产物→人工介入→原始会话→commit/issue/文档关联→清理策略）
//   - POST /v1/workflows/runs/{run}/interventions 人工介入提交面（escalation 答复 / 代批 / 审批附注；随 --allow-apply 门控）
//
// 兼容历史 run：无论 run 仍在内存环还是仅在 rt_run_records 持久表中，均能统一还原轨迹、
// 人工介入点（含从 history/approval_log/event_log 合成的历史记录）、文档库产物与原始 SessionLog。
package apiserver

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// bindVerdictRe #285 bind 判决形态：plan 项 reason 命中 judge: bind / needs-friddle = 人工裁决项
// （w6rule_inject.go `3 bind 注入形态同源——自动化面不动作，等 needs-friddle 人工裁决）。
var bindVerdictRe = regexp.MustCompile(`(?i)judge:\s*bind|needs-friddle|bind-friddle`)

// projectRunSpecSidecar 把 rt_run_records.SpecJSON 侧车字段解包到持久分页/追踪载荷上，
// 保证运行环外历史 run 与内存环 run 具备相同的可观测字段集。
func projectRunSpecSidecar(item map[string]any, specJSON string) {
	projectRunSpecSidecarInto(item, specJSON, false)
}

// projectRunSpecSidecarSlim #313 列表瘦投影形态：只投轻量词面字段（approvalMode/suspendWhy/
// agent/deliveryStatus/fanoutPlan/parentRun/subRuns/nodeParams），重载荷（llmSnapshots/
// interventions/nodeArtifacts/rawSessions/relations）不投影——单 run trace 面按需取。
func projectRunSpecSidecarSlim(item map[string]any, specJSON string) {
	projectRunSpecSidecarInto(item, specJSON, true)
}

func projectRunSpecSidecarInto(item map[string]any, specJSON string, slim bool) {
	if strings.TrimSpace(specJSON) == "" || specJSON == "null" {
		return
	}
	var spec schemelib.RunRecordSpec
	if json.Unmarshal([]byte(specJSON), &spec) != nil {
		return
	}
	if spec.Description != "" {
		item["description"] = spec.Description
	}
	if spec.TitleSource != "" {
		item["titleSource"] = spec.TitleSource
	}
	if v := spec.ApprovalMode; v != "" {
		item[schemelib.RunRecordFieldApprovalMode] = v
	}
	if v := spec.SuspendWhy; v != "" {
		item[schemelib.RunRecordFieldSuspendWhy] = v
	}
	if v := spec.Agent; v != "" {
		item[schemelib.RunRecordFieldAgent] = v
	}
	if v := spec.DeliveryStatus; v != "" {
		item[schemelib.RunRecordFieldDeliveryStatus] = v
	}
	if v := spec.FanoutPlan; v != "" {
		item[schemelib.RunRecordFieldFanoutPlan] = v
	}
	if v := spec.ParentRun; v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			item[schemelib.RunRecordFieldParentRun] = n
		}
	}
	if v := spec.SubRuns; v != "" && v != "null" {
		var sr []workflow.SubRunRef
		if json.Unmarshal([]byte(v), &sr) == nil && len(sr) > 0 {
			item[schemelib.RunRecordFieldSubRuns] = sr
		}
	}
	// #430 machine-offline 失败域标注投影（run 卡可见——machine 失联=offline 终态形态，
	// 无自动续跑；轻词面随 slim 投影走；标注必带 machine 标，schema 见 scheme.MachineOfflineMark）。
	if v := spec.MachineOffline; v != "" && v != "null" {
		var mk scheme.MachineOfflineMark
		if json.Unmarshal([]byte(v), &mk) == nil && mk.Machine != "" {
			item[schemelib.RunRecordFieldMachineOffline] = mk
		}
	}
	if slim { // #313 瘦投影：重载荷到此截断（轻词面已投齐）
		return
	}
	if v := spec.LLMSnapshots; v != "" && v != "null" {
		var snaps []workflow.LLMSnapshot
		if json.Unmarshal([]byte(v), &snaps) == nil && len(snaps) > 0 {
			item[schemelib.RunRecordFieldLLMSnapshots] = snaps
			// #294-4 item4 cacheWhy 读面：run 级投影末次装配命中形态（contextPack 缺席的
			// 旧代 run 不投影键——诚实缺席；此前的「contextPack 全 null 无读面」至此有 per-run
			// 形态可对账，命中率聚合在 /v1/context/cache-tune stats）。
			for i := len(snaps) - 1; i >= 0; i-- {
				if w, ok := snaps[i].ContextPack["cacheWhy"].(string); ok && w != "" {
					item["cacheWhy"] = w
					break
				}
			}
		}
	}
	if v := spec.Interventions; v != "" && v != "null" {
		var ivs []workflow.HumanIntervention
		if json.Unmarshal([]byte(v), &ivs) == nil && len(ivs) > 0 {
			// #417 安全口径：gotty URL 不进公开读面——SanitizeInterventions 脱敏单点
			// （auth-terminal 形态只留「已投递终端」事实；真 URL 只走会话/页面投递）。
			item[schemelib.RunRecordFieldInterventions] = workflow.SanitizeInterventions(ivs)
		}
	}
	// #278 修改下一步入参覆盖投影（run 视图回显——人改了什么可见）。
	if v := spec.NodeParams; v != "" && v != "null" {
		var np map[string]string
		if json.Unmarshal([]byte(v), &np) == nil && len(np) > 0 {
			item[schemelib.RunRecordFieldNodeParams] = np
		}
	}
	if v := spec.NodeArtifacts; v != "" && v != "null" {
		var arts []workflow.NodeArtifact
		if json.Unmarshal([]byte(v), &arts) == nil && len(arts) > 0 {
			item[schemelib.RunRecordFieldNodeArtifacts] = arts
		}
	}
	if v := spec.RawSessions; v != "" && v != "null" {
		var rs []workflow.RawSessionRef
		if json.Unmarshal([]byte(v), &rs) == nil && len(rs) > 0 {
			item[schemelib.RunRecordFieldRawSessions] = rs
		}
	}
	if v := spec.Relations; v != "" && v != "null" {
		var rel workflow.RunRelations
		if json.Unmarshal([]byte(v), &rel) == nil && (len(rel.Commits) > 0 || len(rel.Issues) > 0) {
			item[schemelib.RunRecordFieldRelations] = rel
		}
	}
	// #353 节点终态判定结论投影（节点卡直接展示判定结论与原因——复盘不再走 history/宿主日志考古）。
	if v := spec.NodeVerdicts; v != "" && v != "null" {
		var nv []workflow.NodeVerdict
		if json.Unmarshal([]byte(v), &nv) == nil && len(nv) > 0 {
			item[schemelib.RunRecordFieldNodeVerdicts] = nv
		}
	}
}

// Expose the same presentation used by the object reader, including custom
// Scheme docTypes. This carries no object content or additional read grants.
func outputPresentations(sch *scheme.Scheme, nodes []workflow.NodeView, artifacts []workflow.NodeArtifact) map[string]string {
	out := make(map[string]string)
	add := func(kind string) {
		if kind == "" || out[kind] != "" {
			return
		}
		if style := sch.ObjectPresentation(kind); style == "markdown" || style == "report" {
			out[kind] = style
		}
	}
	for _, node := range nodes {
		for _, kind := range node.Outputs {
			add(kind)
		}
	}
	for _, artifact := range artifacts {
		if artifact.Kind == schemelib.ArtifactKindNodeResult {
			add(artifact.Role)
		} else {
			add(artifact.Kind)
		}
	}
	return out
}

func registerRunTraceRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/workflows/runs/{run}/context", d.runContext)
	mux.HandleFunc("GET /v1/workflows/runs/{run}/trace", func(w http.ResponseWriter, r *http.Request) {
		runID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("run")), 10, 64)
		if err != nil || runID <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run 序号必须是正整数"})
			return
		}
		rec, found := findRunForTrace(d.runs, d.o.runStore, runID)
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("run #%d 不在册", runID)})
			return
		}
		if r.URL.Query().Get("view") == "approval" {
			writeJSON(w, http.StatusOK, map[string]any{
				"run": rec.Run, "workflow": rec.Workflow, "text": workflow.RecordedApprovalText(rec, d.sch),
			})
			return
		}
		review := workflow.ReviewForRun(rec)
		review.Format(d.sch)
		if len(rec.TraceNodes) > 0 {
			rec.Nodes = rec.TraceNodes
		}
		triggerAt := triggerRecordAt(d.triggers)
		started, startedSource := resolveRunStartedAt(rec, triggerAt)
		if !started.IsZero() {
			rec.StartedAt = started
		}
		ghOwner := traceGitHubOwner(r.Context(), d.objects, d.sch)
		interventions := collectRunInterventions(rec, d.o.approval, d.o.eventLog)
		artifacts, rawSessions := collectRunDocsAndRawSessions(r.Context(), rec, d.objects)
		relations := collectRunRelations(r.Context(), rec, artifacts, d.objects, ghOwner)
		var until time.Time
		if raw := r.URL.Query().Get("eventUntil"); raw != "" {
			var err error
			until, err = time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "eventUntil 需要 RFC3339 时间戳"})
				return
			}
		}
		events, nextEventPage := runTraceEvents(d.sch, d.o.eventLog, rec, until)
		if rec.ParentRun > 0 {
			if parent, ok := findRunForTrace(d.runs, d.o.runStore, rec.ParentRun); ok {
				relations["parentWorkflow"] = parent.Workflow
			}
		}

		runItem := map[string]any{
			"run": rec.Run, "workflow": rec.Workflow, "workflowScope": rec.WorkflowScope, "specSource": rec.SpecSource,
			"phases": rec.Phases, "transitions": rec.Transitions, "phase": rec.Phase, "status": rec.Status,
			"triggerSeq": rec.TriggerSeq, "eventId": rec.EventID, "type": rec.Type,
			"dedupKey": rec.DedupKey, "route": rec.Route, "owner": rec.Owner, "target": rec.Target,
			"involved": rec.Involved, "agent": rec.Agent, "sessionId": rec.SessionID,
			// #339 run 任务名 + 代际标记（manual=人工重命名——全链路展示主标题源）。
			"title": rec.Title, "titleSource": rec.TitleSource, "description": rec.Description,
			"startedAt": formatRunStartedAt(started), "startedAtSource": startedSource,
			"approvalMode": rec.ApprovalMode, "suspendWhy": rec.SuspendWhy,
			"parentRun": rec.ParentRun, "subRuns": rec.SubRuns, "replayOf": rec.ReplayOf, "controls": d.runControls(rec), "runRequest": rec.RunRequest,
			"planManaged":    rec.PlanManaged(),
			"deliveryStatus": rec.DeliveryStatus,
			"history":        historyRowsPayload(rec.History),
			"llmSnapshots":   llmSnapshotsPayload(rec.LLMSnapshots),
			"metrics":        metricsPayload(rec, time.Now().UTC()), // #354 四族起步（详情统计卡实数源）
			"nodes":          rec.Nodes,
			"verify":         rec.Verify,
			"interventions":  interventions,
			"nodeArtifacts":  artifacts,
			"rawSessions":    rawSessions,
			"relations":      relations,
			"nodeParams":     rec.NodeParams,   // #278 修改下一步入参覆盖（run 视图回显）
			"nodeVerdicts":   rec.NodeVerdicts, // #353 节点终态判定结论（节点卡直接展示判定结论与原因）
		}
		if store, ok := d.o.runStore.(runtimestore.DisplayStore); ok {
			if displays, err := store.WorkflowDisplays(); err == nil {
				if display, ok := displays[workValue(rec.WorkflowScope, "global")+"/"+rec.Workflow]; ok {
					runItem["workflowTitle"] = display.Title
				}
			}
		}
		if review != nil {
			runItem["approvalReview"] = review
		}
		if loc := runLocation(r.Context(), d, rec); loc != nil {
			runItem["execution"] = loc
		}
		projectFailure(runItem, rec)
		projectHung(runItem, rec, time.Now().UTC())

		trigger := map[string]any{
			"type": rec.Type, "involved": rec.Involved, "dedupKey": rec.DedupKey,
			"eventId": rec.EventID, "route": rec.Route, "owner": rec.Owner,
			"target": rec.Target, "triggerSeq": rec.TriggerSeq, "parentRun": rec.ParentRun,
			"startedAt": formatRunStartedAt(started), "startedAtSource": startedSource,
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"run":                 runItem,
			"trigger":             trigger,
			"interventions":       interventions,
			"artifacts":           artifacts,
			"outputPresentations": outputPresentations(d.sch, rec.Nodes, artifacts),
			"rawSessions":         rawSessions,
			"relations":           relations,
			"cleanupPolicy":       d.sch.ArtifactCleanup(),
			"events":              events,
			"eventNextUntil":      nextEventPage,
		})
	})

	// POST /v1/workflows/runs/{run}/title —— 人工重命名 run 任务名（issue #339 追加 UE 规则 2
	// ——右键「重命名」写面）。RunTitleFace 可选能力缺席（旧投影面）=405 代际判别器；
	// 重命名落 titleSource=manual（自动补名永不覆盖人工词），写穿透随 run upsert 入库。
	mux.HandleFunc("POST /v1/workflows/runs/{run}/title", func(w http.ResponseWriter, r *http.Request) {
		renamer, ok := d.runs.(workflow.RunTitleFace)
		if !ok {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "run 重命名写面未接线（旧投影面缺席——代际判别器）"})
			return
		}
		runID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("run")), 10, 64)
		if err != nil || runID <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run 序号必须是正整数"})
			return
		}
		var body struct {
			Title       string  `json:"title"`
			Description *string `json:"description"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 12<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不可解析（JSON {title}）"})
			return
		}
		title := strings.TrimSpace(body.Title)
		if title == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "title 必填（重命名为空不落）"})
			return
		}
		if len([]rune(title)) > 80 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "title 过长（≤80 字）"})
			return
		}
		if body.Description != nil || d.o.perm != nil {
			if _, ok := controlWriteGate(d, w, r); !ok {
				return
			}
		}
		if body.Description != nil {
			*body.Description = strings.TrimSpace(*body.Description)
			if len([]rune(*body.Description)) > 500 {
				writeJSON(w, 400, map[string]any{"error": "介绍最多 500 字"})
				return
			}
		}
		if editor, ok := renamer.(interface {
			EditRunDisplay(int64, string, *string) error
		}); ok {
			err := editor.EditRunDisplay(runID, title, body.Description)
			if errors.Is(err, sql.ErrNoRows) {
				writeJSON(w, 404, map[string]any{"error": "运行记录不存在"})
				return
			}
			if err != nil {
				writeJSON(w, 500, map[string]any{"error": "无法保存运行名称和介绍"})
				return
			}
		} else if body.Description != nil {
			writeJSON(w, 405, map[string]any{"error": "暂不支持编辑运行介绍"})
			return
		} else if !renamer.RenameTitle(runID, title) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("run #%d 不在册", runID)})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": runID, "title": title, "titleSource": "manual"})
	})

	// POST /v1/workflows/runs/{run}/interventions —— 提交人工介入（escalation 答复/审批附注/代批）。
	mux.HandleFunc("POST /v1/workflows/runs/{run}/interventions", func(w http.ResponseWriter, r *http.Request) {
		if d.publisher == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "人工介入写面未开启（cored 缺 --allow-apply）"})
			return
		}
		runID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("run")), 10, 64)
		if err != nil || runID <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run 序号必须是正整数"})
			return
		}
		rec, found := findRunForTrace(d.runs, d.o.runStore, runID)
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("run #%d 不在册", runID)})
			return
		}
		var req struct {
			Kind        string          `json:"kind"` // escalation-answer | approval-granted | approval-rejected | approval-delegated
			Content     string          `json:"content"`
			Note        string          `json:"note"`
			Decision    string          `json:"decision"`
			DelegatedBy string          `json:"delegatedBy"`
			Actor       string          `json:"actor"`
			Subject     *subjectRequest `json:"subject"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析: %v", err)})
			return
		}
		sub := subjectFrom(r, req.Subject)
		actor := strings.TrimSpace(req.Actor)
		if actor == "" && sub != nil {
			actor = sub.ID()
		}
		if actor == "" {
			actor = "human"
		}
		content := strings.TrimSpace(req.Content)
		if content == "" {
			content = strings.TrimSpace(req.Note)
		}
		kind := strings.TrimSpace(req.Kind)
		if kind == "" {
			kind = workflow.InterventionEscalateAnswer
		}
		anchor := fmt.Sprintf("Workflow/%s/%s", defaultStr(rec.Owner, "global"), rec.Workflow)
		evType := workflow.SignalEscalateAnswered
		switch kind {
		case workflow.InterventionApprovalGranted, workflow.InterventionApprovalDelegated:
			evType = schemelib.EventTypeApprovalGranted
		case workflow.InterventionApprovalRejected:
			evType = schemelib.EventTypeApprovalRejected
		case workflow.InterventionEscalateAnswer:
			evType = workflow.SignalEscalateAnswered
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("未知人工介入类型 %q", kind)})
			return
		}
		ev, err := d.publisher.Publish(eventpub.Request{
			Type:        evType,
			Involved:    anchor,
			Run:         runID,
			Decision:    strings.TrimSpace(req.Decision),
			Actor:       actor,
			Note:        content,
			DelegatedBy: strings.TrimSpace(req.DelegatedBy),
			DedupKey:    fmt.Sprintf("intervention:%s:run%d:%d", kind, runID, time.Now().UnixNano()),
		}, sub)
		if err != nil {
			writePublishErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "run": runID, "kind": kind, "actor": actor,
			"eventId": ev.ID, "at": ev.At.UTC().Format(time.RFC3339Nano),
		})
	})
}

func runTraceEvents(sch *scheme.Scheme, log EventLogFace, rec workflow.RunRecord, until time.Time) ([]map[string]any, string) {
	if log == nil {
		return nil, ""
	}
	targeted, err := log.QueryEvents(opslog.EventQuery{Run: rec.Run, Until: until, Limit: opslog.MaxEventLimit, ShowInfra: true})
	if err != nil {
		targeted = nil
	}
	next := ""
	if len(targeted) == opslog.MaxEventLimit {
		next = targeted[len(targeted)-1].Ts.UTC().Format(time.RFC3339Nano)
	}
	out := make([]map[string]any, 0, len(targeted)+1)
	if rec.EventID != "" {
		trigger, err := log.QueryEvents(opslog.EventQuery{EventID: rec.EventID, Limit: 1, ShowInfra: true})
		if err == nil && len(trigger) > 0 {
			out = append(out, eventRowOf(sch, trigger[0]))
		}
	}
	for _, event := range targeted {
		if event.Run == rec.Run && event.EventID != rec.EventID {
			row := eventRowOf(sch, event)
			if event.Type == workflow.SignalAgentCLIDone || event.Type == schemelib.EventTypeNodeInitializationSessionCompleted {
				parts := strings.Split(event.DedupKey, ":")
				if len(parts) == 4 && (parts[0] == "agent-cli" || parts[0] == "node-init") && parts[1] == strconv.FormatInt(rec.Run, 10) {
					row["node"] = parts[2]
				}
			}
			if event.Type == schemelib.EventTypeApprovalNeeded || event.Type == schemelib.EventTypeApprovalGranted || event.Type == schemelib.EventTypeApprovalRejected {
				row["phase"] = "AwaitingApproval"
			}
			out = append(out, row)
		}
	}
	return out, next
}

func defaultStr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// findRunForTrace 查找单条 run（优先内存环热态，缺席时回查 SQLite rt_run_records 历史表）。
func findRunForTrace(runs RunFace, store RunRecordStore, runID int64) (workflow.RunRecord, bool) {
	if runs != nil {
		for _, r := range runs.State().Runs {
			if r.Run == runID {
				return r, true
			}
		}
	}
	if store == nil {
		return workflow.RunRecord{}, false
	}
	// rt_run_records 主键升序，since = runID-1 一步精确命中目标行。
	since := runID - 1
	if since < 0 {
		since = 0
	}
	rows, err := store.ListRuns(5, since)
	if err != nil {
		return workflow.RunRecord{}, false
	}
	for _, row := range rows {
		if row.Run == runID {
			return runRecordFromStoreRow(row), true
		}
	}
	return workflow.RunRecord{}, false
}

func runRecordFromStoreRow(r runtimestore.RunRow) workflow.RunRecord {
	var phases []string
	var trans []workflow.TransitionRow
	var hist []workflow.HistoryRow
	var brk workflow.BrakeView
	_ = json.Unmarshal([]byte(r.PhasesJSON), &phases)
	_ = json.Unmarshal([]byte(r.TransitionsJSON), &trans)
	_ = json.Unmarshal([]byte(r.HistoryJSON), &hist)
	_ = json.Unmarshal([]byte(r.BrakesJSON), &brk)
	startedAt, _ := time.Parse(time.RFC3339Nano, r.StartedAt)
	rec := workflow.RunRecord{
		Run: r.Run, Workflow: r.Workflow, SpecSource: r.SpecSource,
		Phases: phases, Transitions: trans, Phase: r.Phase, Status: r.Status,
		Brakes: brk, History: hist, TriggerSeq: r.TriggerSeq, EventID: r.EventID,
		Type: r.Type, DedupKey: r.DedupKey, Route: r.Route, Owner: r.Owner,
		Target: r.Target, Involved: r.Involved, StartedAt: startedAt, SessionID: r.SessionID,
		Title: r.Title, // #339 任务名随归档读档形态
	}
	var spec schemelib.RunRecordSpec
	if json.Unmarshal([]byte(r.SpecJSON), &spec) == nil {
		_ = json.Unmarshal([]byte(spec.PlanInputs), &rec.PlanInputs)
		_ = json.Unmarshal([]byte(spec.Worker), &rec.Worker)
		_ = json.Unmarshal([]byte(spec.Delivery), &rec.Delivery)
		rec.WorkflowScope = spec.WorkflowScope
		_ = json.Unmarshal([]byte(spec.RunRequest), &rec.RunRequest)
		rec.ApprovalMode = spec.ApprovalMode
		rec.SuspendWhy = spec.SuspendWhy
		rec.Agent = spec.Agent
		rec.DeliveryStatus = spec.DeliveryStatus
		rec.TitleSource = spec.TitleSource
		rec.Description = spec.Description
		rec.FanoutPlan = spec.FanoutPlan
		rec.ReplayOf, _ = strconv.ParseInt(spec.ReplayOf, 10, 64)
		if n, err := strconv.ParseInt(spec.ParentRun, 10, 64); err == nil {
			rec.ParentRun = n
		}
		_ = json.Unmarshal([]byte(spec.SubRuns), &rec.SubRuns)
		_ = json.Unmarshal([]byte(spec.LLMSnapshots), &rec.LLMSnapshots)
		_ = json.Unmarshal([]byte(spec.Interventions), &rec.Interventions)
		_ = json.Unmarshal([]byte(spec.NodeArtifacts), &rec.NodeArtifacts)
		_ = json.Unmarshal([]byte(spec.PlanArtifacts), &rec.PlanArtifacts)
		_ = json.Unmarshal([]byte(spec.TraceNodes), &rec.Nodes)
		_ = json.Unmarshal([]byte(spec.NodeVerdicts), &rec.NodeVerdicts)
		_ = json.Unmarshal([]byte(spec.RawSessions), &rec.RawSessions)
		_ = json.Unmarshal([]byte(spec.Relations), &rec.Relations)
		_ = json.Unmarshal([]byte(spec.NodeParams), &rec.NodeParams) // #278 入参覆盖随恢复形态
	}
	_ = json.Unmarshal([]byte(r.VerifyJSON), &rec.Verify)
	return rec
}

// collectRunInterventions 合并显式记录 + history 轨迹推导 + approval_log/event_log 历史回填，
// 确保任一历史 run 也能渲染独立的人工介入节点（主体+时间+内容）。
func collectRunInterventions(rec workflow.RunRecord, approvalLog ApprovalLogFace, eventLog EventLogFace) []workflow.HumanIntervention {
	out := make([]workflow.HumanIntervention, 0, len(rec.Interventions)+4)
	seen := map[string]bool{}
	add := func(iv workflow.HumanIntervention) {
		key := iv.Kind + "|" + iv.At + "|" + iv.EventID
		if iv.EventID != "" {
			if seen["ev:"+iv.Kind+":"+iv.EventID] {
				return
			}
			seen["ev:"+iv.Kind+":"+iv.EventID] = true
		}
		if seen[key] {
			return
		}
		seen[key] = true
		if iv.ID == "" {
			iv.ID = fmt.Sprintf("iv-%d-%d", rec.Run, len(out)+1)
		}
		out = append(out, iv)
	}
	for _, iv := range rec.Interventions {
		add(iv)
	}
	// 从 history 回填（兼容老代 run 无 Interventions 侧车字段）。
	for _, h := range rec.History {
		var kind, dec, actor string
		switch h.On {
		case schemelib.EventTypeApprovalGranted:
			kind, dec, actor = workflow.InterventionApprovalGranted, "批准通过", defaultStr(h.Actor, "human")
		case schemelib.EventTypeApprovalRejected:
			kind, dec, actor = workflow.InterventionApprovalRejected, "驳回终止", defaultStr(h.Actor, "human")
		case workflow.EdgeGrantRemembered:
			kind, dec, actor = workflow.InterventionGrantRemembered, "授权记忆放行", defaultStr(h.Actor, "grant-memory")
		case workflow.EdgeApprovalEscalate:
			kind, dec, actor = workflow.InterventionApprovalEscalated, "超险转人工审批", defaultStr(h.Actor, "agent:ops_core_inner_agent")
		case workflow.EdgeApprovalTimeout:
			kind, dec, actor = workflow.InterventionApprovalTimeout, "审批超时终止", defaultStr(h.Actor, "system:timeout")
		case workflow.EdgeEscalateAnswered:
			kind, dec, actor = workflow.InterventionEscalateAnswer, "人工答复", defaultStr(h.Actor, "human")
		case workflow.EdgeManualResume:
			kind, dec, actor = workflow.InterventionManualResume, "手动继续", defaultStr(h.Actor, "console-operator")
		case workflow.EdgeManualPlanEdit:
			kind, dec, actor = workflow.InterventionManualPlanEdit, "修改下一步", defaultStr(h.Actor, "console-operator")
		default:
			continue
		}
		// 若显式 Interventions 已有同 kind+相近时间，不重复生成。
		dupExplicit := false
		for _, ex := range rec.Interventions {
			if ex.At == h.At && (ex.Kind == kind || (kind == workflow.InterventionApprovalGranted &&
				(ex.Kind == workflow.InterventionApprovalSelf || ex.Kind == workflow.InterventionApprovalDelegated))) {
				dupExplicit = true
				break
			}
		}
		if dupExplicit {
			continue
		}
		add(workflow.HumanIntervention{
			Kind: kind, Phase: defaultStr(h.From, h.To), Actor: actor,
			At: h.At, Decision: dec, Content: h.Note,
		})
	}
	// 从 approval_log 补齐历史判定主体（judgedBy）和理由引用（reasonRef）。
	anchor := fmt.Sprintf("Workflow/%s/%s", defaultStr(rec.Owner, "global"), rec.Workflow)
	if approvalLog != nil {
		if rows, err := approvalLog.QueryApprovals(opslog.ApprovalQuery{Obj: anchor, Limit: 50}); err == nil {
			runTag := fmt.Sprintf("run%d", rec.Run)
			for _, a := range rows {
				if !strings.Contains(a.ReasonRef, runTag) && !strings.Contains(a.ApprovalID, runTag) {
					continue
				}
				kind := workflow.InterventionApprovalGranted
				dec := "批准通过"
				if a.Decision == opslog.DecisionRejected {
					kind = workflow.InterventionApprovalRejected
					dec = "驳回终止"
				}
				add(workflow.HumanIntervention{
					Kind: kind, Phase: string(workflow.AwaitingApproval),
					Actor: defaultStr(a.JudgedBy, "human"), At: a.Ts.UTC().Format(time.RFC3339Nano),
					Decision: dec, Content: a.ReasonRef, DocRef: a.ReasonRef,
				})
			}
		}
	}
	// 从 event_log 补齐带 run 号的审批/答复事件。
	if eventLog != nil {
		if evs, err := eventLog.QueryEvents(opslog.EventQuery{Involved: anchor, Limit: 50, ShowInfra: true}); err == nil {
			for _, e := range evs {
				if e.Run != rec.Run {
					continue
				}
				var kind, dec string
				switch e.Type {
				case schemelib.EventTypeApprovalGranted:
					kind, dec = workflow.InterventionApprovalGranted, "批准通过"
				case schemelib.EventTypeApprovalRejected:
					kind, dec = workflow.InterventionApprovalRejected, "驳回终止"
				case workflow.SignalEscalateAnswered:
					kind, dec = workflow.InterventionEscalateAnswer, "人工答复"
				default:
					continue
				}
				add(workflow.HumanIntervention{
					Kind: kind, Phase: string(workflow.AwaitingApproval),
					Actor: defaultStr(e.Source, "human"), At: e.Ts.UTC().Format(time.RFC3339Nano),
					Decision: dec, EventID: e.EventID,
				})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At < out[j].At })
	// #417 安全口径出口统一脱敏（gotty URL 不进公开读面）。
	return workflow.SanitizeInterventions(out)
}

// A scheme can choose any report name. Only use the legacy name convention
// when the object has no run binding. No object content joins the trace.
func runOwnsReport(o *repository.Object, rec workflow.RunRecord, legacy bool) bool {
	// Most unrelated documents can be rejected without decoding their pages.
	if !legacy && !bytes.Contains(o.Content, []byte(strconv.FormatInt(rec.Run, 10))) {
		return false
	}
	var doc struct {
		Spec struct {
			Run      *string `yaml:"run"`
			Plan     string  `yaml:"plan"`
			Workflow string  `yaml:"workflow"`
		} `yaml:"spec"`
	}
	if yaml.Unmarshal(o.Content, &doc) != nil {
		return false
	}
	s := doc.Spec
	if s.Plan != "" && s.Plan != rec.Involved || s.Workflow != "" && s.Workflow != rec.Workflow {
		return false
	}
	if s.Run != nil {
		n, err := strconv.ParseInt(*s.Run, 10, 64)
		return err == nil && n == rec.Run
	}
	return legacy
}

// collectRunDocsAndRawSessions 合并 run 显式登记的节点产物/原始会话 + docs DB 中归属本 run 的所有在册对象。
func collectRunDocsAndRawSessions(ctx context.Context, rec workflow.RunRecord, objects ObjectSource) ([]workflow.NodeArtifact, []workflow.RawSessionRef) {
	arts := make([]workflow.NodeArtifact, 0, len(rec.NodeArtifacts)+4)
	seenArt := map[string]bool{}
	pushArt := func(a workflow.NodeArtifact) {
		if a.Scope == "" {
			a.Scope = "global"
		}
		k := a.Kind + "/" + a.Scope + "/" + a.Name
		if a.Kind == schemelib.ArtifactKindNodeExecutionSource || a.Kind == schemelib.ArtifactKindAgentSessionReceipt {
			k += "/" + a.Node
		}
		if seenArt[k] {
			return
		}
		seenArt[k] = true
		arts = append(arts, a)
	}
	for _, a := range rec.NodeArtifacts {
		pushArt(a)
	}
	for _, a := range rec.PlanArtifacts {
		art := workflow.NodeArtifact{Kind: a.DocType, Name: a.Name, Scope: a.Scope, Node: a.Node, Phase: a.Phase, Role: "plan"}
		if art.Scope == "" && objects != nil && rec.WorkflowScope != "" && rec.WorkflowScope != "global" {
			if _, err := objects.Get(ctx, art.Kind, rec.WorkflowScope, art.Name); err == nil {
				art.Scope = rec.WorkflowScope
			}
		}
		if art.Phase == "" {
			for _, h := range rec.History {
				if h.On == workflow.EdgePlanResume {
					art.Phase = h.To
				}
			}
		}
		if art.Node == "" {
			for _, node := range rec.Nodes {
				if node.Op == "plan-design" && (art.Phase == "" || node.Phase == art.Phase) {
					art.Node, art.Phase = node.Name, node.Phase
					break
				}
			}
		}
		pushArt(art)
	}
	raws := make([]workflow.RawSessionRef, 0, len(rec.RawSessions)+2)
	seenRaw := map[string]bool{}
	pushRaw := func(rs workflow.RawSessionRef) {
		if rs.DocKind == "" {
			rs.DocKind = schemelib.KindSessionLog
		}
		if rs.DocScope == "" {
			rs.DocScope = "global"
		}
		key := rs.DocKind + "/" + rs.DocScope + "/" + rs.DocName
		if seenRaw[key] {
			return
		}
		seenRaw[key] = true
		raws = append(raws, rs)
	}
	for _, rs := range rec.RawSessions {
		pushRaw(rs)
	}
	if objects != nil && rec.Run > 0 {
		re := regexp.MustCompile(fmt.Sprintf(`(?:^|[-_])r(?:un)?%d(?:$|[^0-9])`, rec.Run))
		scanKinds := []string{schemelib.KindWorkflowPlan, "PlanDoc", "ImplDoc", schemelib.KindDocumentDiff, schemelib.KindSessionLog, schemelib.KindAcceptanceDoc, schemelib.KindVerifyReport, "DriftReport"}
		scopes := []string{"global"}
		if rec.WorkflowScope != "" && rec.WorkflowScope != "global" {
			scopes = append(scopes, rec.WorkflowScope)
		}
		for _, kind := range scanKinds {
			var list []*repository.Object
			for _, scope := range scopes {
				rows, err := objects.List(ctx, kind, scope)
				if err == nil {
					list = append(list, rows...)
				}
			}
			for _, o := range list {
				if o == nil {
					continue
				}
				matched := re.MatchString(o.Name)
				if kind == schemelib.KindVerifyReport || kind == schemelib.KindAcceptanceDoc {
					matched = runOwnsReport(o, rec, matched)
				}
				if !matched {
					continue
				}
				role := "artifact"
				if kind == schemelib.KindSessionLog {
					role = "raw-session"
					if seenRaw[kind+"/"+defaultStr(o.Scope, "global")+"/"+o.Name] {
						continue
					}
					var archive struct {
						Spec struct {
							Run       int64  `yaml:"run"`
							Node      string `yaml:"node"`
							Phase     string `yaml:"phase"`
							SessionID string `yaml:"sessionId"`
						} `yaml:"spec"`
					}
					_ = yaml.Unmarshal(o.Content, &archive)
					if archive.Spec.Run != 0 && archive.Spec.Run != rec.Run {
						continue
					}
					pushRaw(workflow.RawSessionRef{
						DocKind: kind, DocScope: defaultStr(o.Scope, "global"), DocName: o.Name,
						Node: archive.Spec.Node, Phase: archive.Spec.Phase, SessionID: archive.Spec.SessionID,
						Bytes: len(o.Content),
					})
				} else if kind == schemelib.KindWorkflowPlan || kind == "PlanDoc" || kind == "ImplDoc" {
					role = "plan"
				} else if strings.Contains(o.Name, "approval") {
					role = "verdict"
				}
				pushArt(workflow.NodeArtifact{
					Kind: kind, Scope: defaultStr(o.Scope, "global"), Name: o.Name,
					Role: role,
				})
			}
		}
	}
	return arts, raws
}

// traceRepoTrust #374：involved 形态末段是否可信为仓名。gh-issue-trigger 父 run 的 involved
// =Repository/global/<workflow 名>#<n>（timer/触发形态）——末段是 workflow 名不是份数（仓名），
// 拿它拼 GitHub 外链必 404（r/29708 实证）。判据：末段 == run 的 workflow 名（去路径基名）
// =不可信；其余 Repository 锚末段（子 run 引擎直派的真仓名）可信。
func traceRepoTrust(repoSeg, wfName string) bool {
	repoSeg = strings.TrimSpace(repoSeg)
	if repoSeg == "" {
		return false
	}
	base := strings.TrimSpace(wfName)
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	return repoSeg != base
}

// collectRunRelations 组装结构化关联图（commits/issues/docs/parentRun/subRuns），自动补全 GitHub URL。
func collectRunRelations(ctx context.Context, rec workflow.RunRecord, arts []workflow.NodeArtifact, objects ObjectSource, ghOwner string) map[string]any {
	commits := make([]workflow.RunCommitRef, 0, len(rec.Relations.Commits))
	for _, c := range rec.Relations.Commits {
		if c.Short == "" && len(c.SHA) > 7 {
			c.Short = c.SHA[:7]
		}
		if c.URL == "" && c.Repo != "" && c.SHA != "" && ghOwner != "" {
			if strings.Contains(c.Repo, "/") {
				c.URL = fmt.Sprintf("https://github.com/%s/commit/%s", c.Repo, c.SHA)
			} else {
				c.URL = fmt.Sprintf("https://github.com/%s/%s/commit/%s", ghOwner, c.Repo, c.SHA)
			}
		}
		commits = append(commits, c)
	}
	issues := make([]workflow.RunIssueRef, 0, len(rec.Relations.Issues)+len(rec.SubRuns)+1)
	seenIssue := map[string]bool{}
	addIssue := func(it workflow.RunIssueRef) {
		if it.Number <= 0 && it.Key != "" {
			if n, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(it.Key), "#"), 10, 64); err == nil {
				it.Number = n
			}
		}
		if it.Key == "" && it.Number > 0 {
			it.Key = strconv.FormatInt(it.Number, 10)
		}
		if it.Key == "" {
			return
		}
		k := it.Repo + "#" + it.Key
		if seenIssue[k] {
			return
		}
		seenIssue[k] = true
		// #374：URL 只对可信仓名拼（involved 末段=workflow 名的入库行不再产出 404 外链）。
		if it.URL == "" && it.Repo != "" && it.Number > 0 && ghOwner != "" && traceRepoTrust(it.Repo, rec.Workflow) {
			if strings.Contains(it.Repo, "/") {
				it.URL = fmt.Sprintf("https://github.com/%s/issues/%d", it.Repo, it.Number)
			} else {
				it.URL = fmt.Sprintf("https://github.com/%s/%s/issues/%d", ghOwner, it.Repo, it.Number)
			}
		}
		issues = append(issues, it)
	}
	for _, it := range rec.Relations.Issues {
		// #374：历史入库的 Repo 可能是 timer 父 run involved 末段（workflow 名形态，gh-issue-trigger
		// 形态）——不可信时先按行内 Involved 锚重解；仍不可得=清空 Repo（不拼 404 外链，编号仍留痕）。
		if !traceRepoTrust(it.Repo, rec.Workflow) {
			if r1, _, ok := workflow.ParseInvolvedIssue(it.Involved); ok && traceRepoTrust(r1, rec.Workflow) {
				it.Repo = r1
			} else {
				it.Repo = ""
			}
		}
		addIssue(it)
	}
	if repo, num, ok := workflow.ParseInvolvedIssue(rec.Involved); ok && traceRepoTrust(repo, rec.Workflow) {
		addIssue(workflow.RunIssueRef{Repo: repo, Number: num, Key: strconv.FormatInt(num, 10), Involved: rec.Involved})
	}
	// 子流程 itemKey 补全父 run issue 维度。
	// #374：baseRepo 只取可信仓名锚——involved 末段=workflow 名（gh-issue-trigger 形态）时
	// 不猜仓（baseRepo 空 → 子流程 issue 只留编号不拼外链）；可靠来源=入库里任一行内 Involved 锚。
	baseRepo := ""
	if r0, _, ok := workflow.ParseInvolvedIssue(rec.Involved); ok && traceRepoTrust(r0, rec.Workflow) {
		baseRepo = r0
	} else if strings.HasPrefix(rec.Involved, "Repository/") {
		segs := strings.Split(strings.TrimPrefix(rec.Involved, "Repository/"), "/")
		if len(segs) > 0 {
			cand := strings.SplitN(segs[len(segs)-1], "#", 2)[0]
			if traceRepoTrust(cand, rec.Workflow) {
				baseRepo = cand
			}
		}
	}
	if baseRepo == "" {
		for _, it := range rec.Relations.Issues {
			if r1, _, ok := workflow.ParseInvolvedIssue(it.Involved); ok && traceRepoTrust(r1, rec.Workflow) {
				baseRepo = r1
				break
			}
		}
	}
	for _, sr := range rec.SubRuns {
		if sr.ItemKey == "" {
			continue
		}
		if n, err := strconv.ParseInt(strings.TrimSpace(sr.ItemKey), 10, 64); err == nil && n > 0 {
			addIssue(workflow.RunIssueRef{Repo: baseRepo, Number: n, Key: sr.ItemKey})
		}
	}
	// 兜底：若对象库有 plan-run<N> 补全 issues（历史批父 run）。
	if objects != nil && rec.Run > 0 {
		if o, err := objects.Get(ctx, schemelib.KindWorkflowPlan, "global", fmt.Sprintf("plan-run%d", rec.Run)); err == nil && o != nil {
			for _, ln := range strings.Split(string(o.Content), "\n") {
				s := strings.TrimSpace(ln)
				if !strings.HasPrefix(s, "- {") {
					continue
				}
				var m struct {
					Key      string `json:"key"`
					Title    string `json:"title"`
					Action   string `json:"action"`
					Involved string `json:"involved"`
					// #285 bind 判决可见：plan 项 reason（judge: bind / needs-friddle 形态）随行投影。
					Reason string `json:"reason"`
				}
				if json.Unmarshal([]byte(strings.TrimPrefix(s, "- ")), &m) == nil && m.Key != "" {
					repo := baseRepo
					if r1, _, ok := workflow.ParseInvolvedIssue(m.Involved); ok {
						repo = r1
					}
					// #285 bind 判定：defer 项 reason 命中 judge: bind / needs-friddle 形态=人工裁决项。
					isBind := m.Action == "defer" && bindVerdictRe.MatchString(m.Reason)
					addIssue(workflow.RunIssueRef{Repo: repo, Key: m.Key, Title: m.Title, Action: m.Action, Involved: m.Involved, Reason: m.Reason, Bind: isBind})
				}
			}
		}
	}
	docs := make([]workflow.NodeArtifact, 0, len(arts))
	for _, a := range arts {
		switch a.Kind {
		case schemelib.ArtifactKindNodeResult, schemelib.ArtifactKindNodeExecutionSource, schemelib.ArtifactKindAgentSessionReceipt, schemelib.ArtifactKindAgentSession:
		default:
			docs = append(docs, a)
		}
	}
	return map[string]any{
		"commits":   commits,
		"issues":    issues,
		"docs":      docs,
		"parentRun": rec.ParentRun,
		"subRuns":   rec.SubRuns,
	}
}

// traceGitHubOwner 解析 GitHub org（ConnectorOps connectops-gh config.owner > scheme providerResolution.defaultOrg）。
func traceGitHubOwner(ctx context.Context, objects ObjectSource, sch interface{ DefaultOrg() string }) string {
	if objects != nil {
		if o, err := objects.Get(ctx, schemelib.KindConnectorOps, "global", "connectops-gh"); err == nil && o != nil {
			for _, line := range strings.Split(string(o.Content), "\n") {
				s := strings.TrimSpace(line)
				if strings.HasPrefix(s, "owner:") {
					if v := strings.TrimSpace(strings.TrimPrefix(s, "owner:")); v != "" {
						return v
					}
				}
			}
		}
	}
	if sch != nil {
		if v := strings.TrimSpace(sch.DefaultOrg()); v != "" {
			return v
		}
	}
	return "friddle-self-recursive-agent"
}
