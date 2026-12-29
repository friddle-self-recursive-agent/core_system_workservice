// routes_run_control.go —— #278 run 视图人工介入控制写面：
//   - POST /v1/workflows/runs/{run}/manual-resume  手动继续（skip=跳过等待按 advance 续行 /
//     respawn=重派本节点 session）；审批闸挂起显式拒绝（批准走既有 ApprovalGranted 通路）
//   - POST /v1/workflows/runs/{run}/node-params    修改下一步入参（phase→JSON；旧值→新值落痕）
//   - POST /v1/workflows/runs/{run}/plan-items     修改下一步计划项（WorkflowPlan plan-run<N>
//     计划项面编辑 + run 上下文账 planItems 同轮覆写 + 介入点落痕）后按表放行（respawn/skip）
//
// 权限与门控（与 apply/delete/manual-run 同口径）：--allow-apply 写面边界 + write×global
// 过 *permission.System（X-Core-Subject 主体解析，admin 角色默认可用）。全部动作经引擎
// ManualResume 落 history 行（on=manual-resume）+ HumanIntervention 一等介入点，不旁路状态机。
package apiserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// RunManualControlFace 手动继续口面（workflow.RunLog 满足；代际判别用）。
type RunManualControlFace interface {
	ManualResume(runID int64, action, actor, note string) workflow.ManualOutcome
}

// RunNodeParamsFace 修改下一步入参口面（workflow.RunLog 满足）。
type RunNodeParamsFace interface {
	SetNodeParams(runID int64, phase, paramsJSON, actor, note string) (string, string, bool)
	NodeParamsOf(runID int64) map[string]string
}

// WithRunMemo 注入 run 上下文账（#278 计划项编辑后同轮覆写 planItems——重派/续行会话的
// briefing 读源；nil=计划项只落文档库，memo 侧不覆写，诚实降级）。
func WithRunMemo(m *workflow.RunMemo) Option {
	return func(o *options) { o.runMemo = m }
}

// controlWriteGate 写面门控（--allow-apply 边界 + write×global 权限判定）。通过=true。
// 失败时已写响应（405/403），调用方直接 return。
func controlWriteGate(d *deps, w http.ResponseWriter, r *http.Request) (*permission.Subject, bool) {
	sub, status, reason := controlWriteAccess(d, r)
	if status != 0 {
		writeJSON(w, status, map[string]any{"error": reason})
		return nil, false
	}
	return sub, true
}

func controlWriteAccess(d *deps, r *http.Request) (*permission.Subject, int, string) {
	if d.applier == nil {
		return nil, http.StatusMethodNotAllowed, "人工介入控制为写面（需 cored --allow-apply）；只读部署不提供"
	}
	if d.o == nil || d.o.perm == nil {
		return nil, 0, ""
	}
	sub := subjectFrom(r, nil)
	if err := d.o.perm.Check(*sub, "global", "write", permission.ByRole); err != nil {
		return nil, http.StatusForbidden, "人工介入被权限判定拒绝: " + err.Error()
	}
	return sub, 0, ""
}

// controlActor 主体 → 留痕 actor 形态（主体缺席=console-operator 显式形态，不留空壳）。
func controlActor(sub *permission.Subject, fallback string) string {
	if sub != nil {
		if id := sub.ID(); id != "" {
			return id
		}
	}
	if fallback != "" {
		return fallback
	}
	return "console-operator"
}

// parseRunPathValue run 路径参数解析（正整数；坏形态已写 400）。
func parseRunPathValue(w http.ResponseWriter, r *http.Request) (int64, bool) {
	runID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("run")), 10, 64)
	if err != nil || runID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run 序号必须是正整数"})
		return 0, false
	}
	return runID, true
}

// decodeControlBody 请求体解码（空体=零值合法；坏体=400）。
func decodeControlBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Body == nil {
		return true
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil && err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不可解析: " + err.Error()})
		return false
	}
	return true
}

func isEOFErr(err error) bool { return err == io.EOF || strings.Contains(err.Error(), "EOF") }

type runOperator interface {
	ControlRun(id int64, action, expected, actor string) workflow.ManualOutcome
}

func runScopeAllowed(d *deps, w http.ResponseWriter, r *http.Request, scope string) bool {
	if !canCallRunScope(d, r, scope) {
		writeJSON(w, 403, map[string]string{"error": "工作流作用域没有调用权限"})
		return false
	}
	return true
}

func canCallRunScope(d *deps, r *http.Request, scope string) bool {
	if scope == "" || scope == "global" || d.o == nil || d.o.perm == nil {
		return true
	}
	sub := *subjectFrom(r, nil)
	sub.Workflow = ""
	return d.o.perm.Check(sub, scope, "call", permission.ByRole) == nil
}

func runWorkerReleased(run workflow.RunRecord) bool {
	return run.Worker == nil || run.Worker.Process == "exited" && run.Worker.WorkspaceLock == "released"
}

// The list and trace expose the same actions. The write path rechecks both
// permissions and the current state, including changes since the page loaded.
func (d *deps) runControls(run workflow.RunRecord) []string {
	actions := []string{}
	if d.applier == nil || run.PlanManaged() {
		return actions
	}
	cfg := d.sch.RunGovernance()
	if _, ok := d.runs.(runOperator); ok {
		switch run.Status {
		case workflow.RunRunning, workflow.RunSuspended, workflow.RunQueued, workflow.RunTriggered:
			if cfg.ManualPause {
				actions = append(actions, "pause")
			}
		case workflow.RunPaused:
			actions = append(actions, "resume")
		case workflow.RunFailed:
			if cfg.ResumeFailed && run.ParentRun == 0 && runWorkerReleased(run) && (run.RunRequest == nil || !slices.ContainsFunc(run.History, func(h workflow.HistoryRow) bool { return h.On == "one-shot-version-mismatch" })) {
				actions = append(actions, "resume")
			}
		}
	}
	if d.o != nil && d.o.manualRun != nil && cfg.ForkRun && runWorkerReleased(run) {
		if run.RunRequest == nil {
			actions = append(actions, "fork")
		}
		if !strings.HasPrefix(run.Involved, "ChangePlan/") {
			actions = append(actions, "one-shot")
		}
	}
	return actions
}

func registerRunControlRoutes(d *deps, mux *http.ServeMux) {
	for _, action := range []string{"pause", "resume"} {
		mux.HandleFunc("POST /v1/workflows/runs/{run}/"+action, func(w http.ResponseWriter, r *http.Request) {
			if _, ok := controlWriteGate(d, w, r); !ok {
				return
			}
			face, ok := d.runs.(runOperator)
			if !ok {
				writeJSON(w, 405, map[string]string{"error": "运行控制不可用"})
				return
			}
			id, ok := parseRunPathValue(w, r)
			if !ok {
				return
			}
			var body struct {
				Expected string `json:"expectedStatus"`
			}
			if !decodeControlBody(w, r, &body) {
				return
			}
			var store RunRecordStore
			if d.o != nil {
				store = d.o.runStore
			}
			run, found := findRunForTrace(d.runs, store, id)
			if !found {
				writeJSON(w, 404, map[string]string{"error": "找不到运行"})
				return
			}
			if !runScopeAllowed(d, w, r, run.WorkflowScope) || run.RunRequest != nil && !runScopeAllowed(d, w, r, run.RunRequest.System) {
				return
			}
			cfg := d.sch.RunGovernance()
			if action == "pause" && !cfg.ManualPause || action == "resume" && run.Status == workflow.RunFailed && !cfg.ResumeFailed {
				writeJSON(w, 403, map[string]string{"error": "运行治理规则已关闭此操作"})
				return
			}
			if body.Expected != "" && body.Expected != run.Status {
				writeJSON(w, 409, map[string]string{"error": "状态已变化，请刷新后重试"})
				return
			}
			out := face.ControlRun(id, action, run.Status, controlActor(subjectFrom(r, nil), ""))
			if !out.Applied {
				code := 409
				if out.Busy {
					code = 503
				}
				writeJSON(w, code, map[string]string{"error": out.Reason})
				return
			}
			writeJSON(w, 200, map[string]any{"run": id, "action": action, "status": out.Status, "applied": true})
		})
	}
	// POST /v1/workflows/runs/{run}/manual-resume —— 手动继续（skip|respawn）。
	mux.HandleFunc("POST /v1/workflows/runs/{run}/manual-resume", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := controlWriteGate(d, w, r); !ok {
			return
		}
		face, ok := d.runs.(RunManualControlFace)
		if !ok || face == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "run 投影面不具备手动继续能力（旧构建代际判别器）"})
			return
		}
		runID, ok := parseRunPathValue(w, r)
		if !ok {
			return
		}
		var req struct {
			Action string `json:"action"` // skip | respawn
			Note   string `json:"note"`
			Actor  string `json:"actor"`
		}
		if !decodeControlBody(w, r, &req) {
			return
		}
		actor := controlActor(subjectFrom(r, nil), strings.TrimSpace(req.Actor))
		out := face.ManualResume(runID, strings.TrimSpace(req.Action), actor, strings.TrimSpace(req.Note))
		code := http.StatusOK
		if !out.Applied {
			code = http.StatusConflict // 未受理=冲突态可见
		}
		writeJSON(w, code, map[string]any{"ok": out.Applied, "run": out.Run, "action": out.Action, "reason": out.Reason})
	})

	// POST /v1/workflows/runs/{run}/node-params —— 修改下一步入参（旧值→新值落痕）。
	mux.HandleFunc("POST /v1/workflows/runs/{run}/node-params", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := controlWriteGate(d, w, r); !ok {
			return
		}
		face, ok := d.runs.(RunNodeParamsFace)
		if !ok || face == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "run 投影面不具备入参编辑能力（旧构建代际判别器）"})
			return
		}
		runID, ok := parseRunPathValue(w, r)
		if !ok {
			return
		}
		var req struct {
			Phase  string          `json:"phase"`
			Params json.RawMessage `json:"params"`
			Note   string          `json:"note"`
			Actor  string          `json:"actor"`
		}
		if !decodeControlBody(w, r, &req) {
			return
		}
		phase := strings.TrimSpace(req.Phase)
		if phase == "" || len(req.Params) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "phase 与 params 必填（params=入参 JSON 对象）"})
			return
		}
		actor := controlActor(subjectFrom(r, nil), strings.TrimSpace(req.Actor))
		oldV, newV, ok := face.SetNodeParams(runID, phase, string(req.Params), actor, strings.TrimSpace(req.Note))
		if !ok {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "入参编辑未受理（run 不在环内或载荷不可解析）"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": runID, "phase": phase, "old": oldV, "new": newV})
	})

	// POST /v1/workflows/runs/{run}/plan-items —— 修改下一步计划项（WorkflowPlan 计划项面）。
	mux.HandleFunc("POST /v1/workflows/runs/{run}/plan-items", func(w http.ResponseWriter, r *http.Request) {
		sub, ok := controlWriteGate(d, w, r)
		if !ok {
			return
		}
		runID, ok := parseRunPathValue(w, r)
		if !ok {
			return
		}
		var req struct {
			Key   string          `json:"key"`  // 计划项键（同 run 内唯一）
			Item  json.RawMessage `json:"item"` // 计划项新载荷（整项替换——JSON 对象）
			Note  string          `json:"note"`
			Actor string          `json:"actor"`
		}
		if !decodeControlBody(w, r, &req) {
			return
		}
		key := strings.TrimSpace(req.Key)
		if key == "" || len(req.Item) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "key 与 item 必填（item=计划项 JSON 对象，整项替换）"})
			return
		}
		if d.objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "文档库未挂载——计划项面无从编辑"})
			return
		}
		rec, found := findRunForTrace(d.runs, d.o.runStore, runID)
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("run #%d 不在册", runID)})
			return
		}
		planName := fmt.Sprintf("plan-run%d", runID)
		ctx := r.Context()
		obj, err := d.objects.Get(ctx, schemelib.KindWorkflowPlan, "global", planName)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("WorkflowPlan/global/%s 不在册（该 run 无执行计划实体）: %v", planName, err)})
			return
		}
		actor := controlActor(sub, strings.TrimSpace(req.Actor))
		oldLine, newLine, items, err := rewritePlanItem(string(obj.Content), key, []byte(req.Item))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		// 写穿透走既有 apply 引擎（同一写面/审计账 apply_log 落痕；fieldManager=console 主体形态）。
		newObj := &repository.Object{Kind: schemelib.KindWorkflowPlan, Scope: defaultStr(obj.Scope, "global"), Name: planName,
			ResourceVersion: obj.ResourceVersion, Content: []byte(strings.Join(items, "\n") + "\n")}
		if _, err := d.applier.Apply(ctx, newObj, apply.Options{
			FieldManager: "console-operator", ReasonRef: "manual-plan-edit:run" + fmt.Sprint(runID),
			Subject: sub,
		}); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "计划项入库被拒（apply 判定）: " + err.Error()})
			return
		}
		// run 上下文账同轮覆写 planItems（重派/续行会话 briefing 读源——人改后的为准）。
		if d.o != nil && d.o.runMemo != nil {
			if parsed := planItemsFromLines(items); parsed != nil {
				d.o.runMemo.Set(runID, "planItems", parsed)
			}
		}
		// 介入点落痕（旧值→新值随行——编辑了什么可溯）。
		type interventionRecorder interface {
			RecordIntervention(int64, workflow.HumanIntervention) bool
		}
		if rec2, can := d.runs.(interventionRecorder); can {
			diff := "计划项编辑 key=" + key + "：" + diffSummary(oldLine, newLine)
			if note := strings.TrimSpace(req.Note); note != "" {
				diff += "（" + note + "）"
			}
			rec2.RecordIntervention(runID, workflow.HumanIntervention{
				Kind: workflow.InterventionManualPlanEdit, Phase: rec.Phase,
				Actor: actor, At: time.Now().UTC().Format(time.RFC3339Nano),
				Decision: "修改下一步计划项", Content: diff,
				DocRef: "WorkflowPlan/global/" + planName,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": runID, "key": key,
			"plan": "WorkflowPlan/global/" + planName, "old": diffSummary(oldLine, ""), "new": newLine})
	})
}

// rewritePlanItem 计划项改写内核（WorkflowPlan 正文=逐行 `- {json}`）：按 key 定位项整项
// 替换；其余行原样保留。返回 (旧行原文, 新行原文, 全量行集, 错误)。键缺席/坏载荷=显式错误。
func rewritePlanItem(content, key string, item []byte) (string, string, []string, error) {
	var compact bytes.Buffer
	if err := json.Compact(&compact, item); err != nil {
		return "", "", nil, fmt.Errorf("item 不是合法 JSON 对象: %v", err)
	}
	var probe map[string]any
	if json.Unmarshal(compact.Bytes(), &probe) != nil || probe == nil {
		return "", "", nil, fmt.Errorf("item 必须是 JSON 对象")
	}
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	out := make([]string, 0, len(lines))
	oldLine, newLine := "", ""
	found := false
	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		if !strings.HasPrefix(s, "- {") {
			out = append(out, ln) // 非计划项行原样保留（标题/空行/注释）
			continue
		}
		var m struct {
			Key string `json:"key"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(s, "- ")), &m) == nil && m.Key == key {
			found = true
			oldLine = s
			newLine = "- " + compact.String()
			out = append(out, newLine)
			continue
		}
		out = append(out, ln)
	}
	if !found {
		return "", "", nil, fmt.Errorf("计划项 key=%q 不在该 run 的执行计划中（整项替换不做新增——新增请走计划面重排）", key)
	}
	return oldLine, newLine, out, nil
}

// planItemsFromLines 行集 → memo planItems 形态（[]map[string]any——fanout 桥 decodeItems
// 同源 JSON 键；不可解析项跳过=诚实降级不编造）。
func planItemsFromLines(lines []string) []map[string]any {
	out := make([]map[string]any, 0, len(lines))
	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		if !strings.HasPrefix(s, "- {") {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(strings.TrimPrefix(s, "- ")), &m) == nil && m != nil {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// diffSummary 旧值→新值摘要（留痕 Content 形态）。
func diffSummary(oldLine, newLine string) string {
	switch {
	case oldLine == "" && newLine == "":
		return "无变化"
	case oldLine == "":
		return "无 → " + newLine
	case newLine == "":
		return oldLine + " → 无"
	default:
		return oldLine + " → " + newLine
	}
}
