// manual_run_face.go —— 人工触发一条 workflow run（POST /v1/workflows/{name}/runs）。
//
// 背景（2026-12-04 缺口）：timer 是 daily-page-audit 的定时入口，但等 24h 到点前「想跑一次」
// 没有任何面——console 无按钮、CLI 无命令、事件面 LoopRequested 又被显式表首行路由到
// root-agent（不建 workflow run）。本路由补一条点名触发面：直接投 RunLog.StartRun，
// Route=workflows/<name>，来源=manual（run 视图来源列可读），受理结果（run 号/被哪道闸跳过）
// 原样回给调用方——不静默、不排队、。
//
// 纪律（与写面同一门控）：只读部署（--allow-apply 关）返回 405；写面开启时按 write×global
// 过权限判定（与 apply/delete 同一 *permission.System、同一 X-Core-Subject 主体解析）；
// 对象库读失败与「对象不存在」分开报（不把 IO 故障谎称 404）。手动触发是人对某个 workflow
// 的运营动作，不进事件归档（运营动作不是外部事实）；run 投影/运行列表照常可见。
package apiserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ManualRunFace 人工触发口面（*workflow.RunLog 满足：StartRunOutcome 带受理结果）。
type ManualRunFace interface {
	StartRunOutcome(rec workflow.TriggerRecord, b workflow.ExecutorBinding) workflow.StartOutcome
}

// WithManualRun 注入人工触发面（nil=路由不注册，404 诚实缺席）。
func WithManualRun(f ManualRunFace) Option {
	return func(o *options) { o.manualRun = f }
}

// isRepositoryAnchor involved 锚形态判定（Repository/<scope>/<name>[#<n>]）。
func isRepositoryAnchor(inv string) bool {
	parts := strings.Split(inv, "/")
	if len(parts) != 3 || parts[0] != "Repository" || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
		return false
	}
	name := parts[2]
	if i := strings.Index(name, "#"); i >= 0 {
		num := name[i+1:]
		if num == "" {
			return false
		}
		for _, c := range num {
			if c < 48 || c > 57 {
				return false
			}
		}
		name = name[:i]
	}
	return strings.TrimSpace(name) != ""
}

const chatVisualCheckWorkflow = "chat-page-self-check"

func chatVisualCheckAnchor(workflowName, involved string) bool {
	if workflowName != chatVisualCheckWorkflow {
		return false
	}
	id, ok := strings.CutPrefix(involved, "Session/cored/")
	return ok && id != "" && len(id) <= MaxSessionIDLen && !strings.ContainsAny(id, "/\\ \t\r\n")
}

// registerManualRunRoute 人工触发路由注册。
func registerManualRunRoute(d *deps, mux *http.ServeMux) {
	face := ManualRunFace(nil)
	if d.o != nil {
		face = d.o.manualRun
	}
	if face == nil {
		return
	}
	mux.HandleFunc("GET /v1/workflows/one-shot", d.oneShotRun)
	mux.HandleFunc("POST /v1/workflows/one-shot", d.oneShotRun)
	mux.HandleFunc("POST /v1/workflows/{name}/runs", func(w http.ResponseWriter, r *http.Request) {
		// 写面门控（与 apply/delete/terminate 同一条 --allow-apply 边界）：只读部署不提供
		// 点名触发能力——否则任意本机调用者都能借 workflow 的 nodeExecute 落对象。
		if d.applier == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "人工触发为写面（需 cored --allow-apply）；只读部署缺省不提供"})
			return
		}
		name := strings.TrimSpace(r.PathValue("name"))
		if name == "" || strings.ContainsAny(name, "/\\") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "workflow 名非法（单段名，不带 scope 路径）"})
			return
		}
		if d.o != nil && d.o.perm != nil {
			sub := subjectFrom(r, nil)
			// #458 作业口径 3：手动 run/无 workflow 上下文=无围栏面——按 agent 自身 role 判定
			// （上限缺席=不收窄）。主体形态显式清空 Workflow 锚（body 头携带也不采纳），围栏
			// 解析面拿不到锚=不收窄；run 快照零围栏形态=引擎侧③档/①段全按既有权威判定。
			sub.Workflow = ""
			if err := d.o.perm.Check(*sub, "global", "write", permission.ByRole); err != nil {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "人工触发被权限判定拒绝: " + err.Error()})
				return
			}
		}
		var req struct {
			Reason    string `json:"reason"`
			Note      string `json:"note"`
			Involved  string `json:"involved"`
			DedupKey  string `json:"dedupKey"`
			ReplayRun int64  `json:"replayRun"`
			ForkRun   int64  `json:"forkRun"`
		}
		if r.Body != nil {
			// 空体=零值合法；非空但解析失败=400（坏体不静默当零值启动 run）。
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "载荷非法（期望 {reason?,dedupKey?}）: " + err.Error()})
				return
			}
		}
		fork := req.ForkRun != 0
		if fork {
			if req.ReplayRun != 0 || req.ForkRun < 0 {
				writeJSON(w, 400, map[string]string{"error": "Fork 只能指定一个来源运行编号"})
				return
			}
			if !d.sch.RunGovernance().ForkRun {
				writeJSON(w, 403, map[string]string{"error": "运行治理规则已关闭 Fork"})
				return
			}
			req.ReplayRun = req.ForkRun
		}
		if req.ReplayRun != 0 && (req.ReplayRun < 0 || req.Involved != "" || req.DedupKey != "") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "重放需要原运行编号，不能覆盖涉及对象或去重键"})
			return
		}
		scope := "global"
		var original workflow.RunRecord
		if req.ReplayRun > 0 {
			var store RunRecordStore
			if d.o != nil {
				store = d.o.runStore
			}
			var found bool
			original, found = findRunForTrace(d.runs, store, req.ReplayRun)
			if !found || original.Workflow != name {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": "找不到此工作流的原运行"})
				return
			}
			if !fork && original.Status != workflow.RunFailed {
				writeJSON(w, http.StatusConflict, map[string]any{"error": "只允许重放失败运行"})
				return
			}
			scope = defaultStr(original.WorkflowScope, scope)
			if !runScopeAllowed(d, w, r, scope) {
				return
			}
			if fork && !runWorkerReleased(original) {
				writeJSON(w, 409, map[string]string{"error": "工作进程尚未退出或工作区未释放"})
				return
			}
		}
		// 存在性校验：只对文档库里在册的 Workflow 开放（避免拼错名字造出一条空相位 run）。
		// 读失败与不存在分立：ErrNotFound=404；其余 IO/存储故障=503（不把故障谎称不存在）。
		if d.objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "文档库未挂载——无法校验 workflow 是否存在"})
			return
		}
		// Global retains precedence. A scoped workflow visible in the definition
		// list may also be started when its name resolves unambiguously.
		_, lookupErr := d.objects.Get(r.Context(), schemelib.KindWorkflow, scope, name)
		if req.ReplayRun == 0 && errors.Is(lookupErr, repository.ErrNotFound) {
			rows, listErr := d.objects.List(r.Context(), schemelib.KindWorkflow, "")
			if listErr != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "无法查询工作流作用域"})
				return
			}
			for _, row := range rows {
				if row == nil || row.Name != name || row.Scope == "" {
					continue
				}
				if scope != "global" && scope != row.Scope {
					writeJSON(w, http.StatusConflict, map[string]any{"error": "多个作用域存在同名工作流"})
					return
				}
				scope = row.Scope
			}
			if !runScopeAllowed(d, w, r, scope) {
				return
			}
			if scope != "global" {
				_, lookupErr = d.objects.Get(r.Context(), schemelib.KindWorkflow, scope, name)
			}
		}
		if err := lookupErr; err != nil {
			if errors.Is(err, repository.ErrNotFound) && req.ReplayRun > 0 && scope == "global" && workflow.IsBuiltin(name) {
				// Built-in workflows can be replayed without a stored override.
			} else if errors.Is(err, repository.ErrNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("Workflow/%s/%s 不存在", scope, name)})
				return
			} else {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "读 Workflow 失败（存储面故障，不是「不存在」）: " + err.Error()})
				return
			}
		}
		// 触发锚（2026-12-05 空运行根因收口）：involved 硬编码 Workflow 形态导致嵌套链全程
		// 无 Repository 锚——briefing 无 issue 原文，developer 会话诚实 blocked=修复链全天空运行。
		inv := strings.TrimSpace(req.Involved)
		if req.ReplayRun == 0 && inv != "" && !isRepositoryAnchor(inv) && !chatVisualCheckAnchor(name, inv) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "involved 形态非法（需 Repository/<scope>/<name> 或 Repository/<scope>/<name>#<issue 号）: " + inv})
			return
		}
		now := time.Now().UTC()
		dedup := strings.TrimSpace(req.DedupKey)
		if dedup == "" {
			dedup = "manual:" + name + ":" + fmt.Sprint(now.UnixNano())
		}
		if inv == "" {
			inv = "Workflow/" + scope + "/" + name
		}
		note := strings.TrimSpace(req.Reason)
		if note == "" {
			note = strings.TrimSpace(req.Note)
		}
		rec := workflow.TriggerRecord{
			Type: schemelib.TriggerTypeManualRun, DedupKey: dedup, Source: "manual",
			Involved: inv, Level: "info",
			At: now, ReceivedAt: now,
			Route: "workflows/" + name, For: "manual",
			Note: note,
		}
		if scope != "global" {
			rec.ReplayWorkflowScope = scope
		}
		if req.ReplayRun > 0 {
			if original.RunRequest != nil && original.RunRequest.Stage == "" {
				writeJSON(w, 409, map[string]string{"error": "请从一次性任务入口核对意图和上下文后 Fork"})
				return
			}
			if original.HasReviewedInputs() || original.RunRequest != nil && original.RunRequest.Stage != "" {
				writeJSON(w, 409, map[string]string{"error": "请通过交付计划恢复或重新派发"})
				return
			}
			rec.Type = defaultStr(original.Type, schemelib.TriggerTypeManualRun)
			rec.EventID = original.EventID
			rec.Involved = defaultStr(original.Involved, inv)
			rec.Owner = original.Owner
			rec.DedupKey = fmt.Sprintf("replay:%s:%d", name, original.Run)
			rec.Note = fmt.Sprintf("人工重放运行 #%d。%s", original.Run, note)
			rec.ReplayOf = original.Run
			rec.ReplayWorkflowScope = original.WorkflowScope
			rec.Actor = controlActor(subjectFrom(r, nil), "")
			if fork {
				rec.QueueFork = true
				rec.Note = fmt.Sprintf("从 Run #%d Fork 重新排队。%s", original.Run, note)
				for _, h := range original.History {
					if h.On == "chat-request" {
						rec.ForkRequest = h.Note
						break
					}
				}
			}
		}
		out := face.StartRunOutcome(rec, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: name})
		if !out.Accepted {
			writeJSON(w, http.StatusConflict, map[string]any{
				"accepted": false, "workflow": name, "reason": out.Reason,
				"error": "未受理（规则关断/去重/冷却/预算闸）——原因见 reason",
			})
			return
		}
		response := map[string]any{
			"accepted": true, "workflow": name, "run": out.RunID, "reason": out.Reason,
			"replayRun": req.ReplayRun,
			// #473 裁定：spec.enabled=false 的 workflow 人工触发=显式意图放行，但响应体如实
			// 注明停用态（disabled-rule-manual 形态——引擎受理闸回执，口径与 enabled.go 同源）。
			"note": disabledManualNote(out),
		}
		if fork {
			response["forkRun"], response["status"] = req.ForkRun, workflow.RunQueued
		}
		writeJSON(w, http.StatusAccepted, response)
	})
}

// disabledManualNote #473：受理回执 reason=disabled-rule-manual（enabled=false 锚的人工显式
// 放行）时给出停用态注记形态；其余受理（含常规受理 reason 空）=空串零噪声。
func disabledManualNote(out workflow.StartOutcome) string {
	if out.Reason == workflow.StartReasonDisabledManual {
		return "workflow spec.enabled=false（规则停用中）——人工显式触发放行，自动触发面（事件/timer）仍被门禁拦截"
	}
	return ""
}
