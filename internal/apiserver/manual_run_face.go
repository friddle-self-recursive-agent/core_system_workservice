// manual_run_face.go —— 人工触发一条 workflow run（POST /v1/workflows/{name}/runs）。
//
// 背景（2026-12-04 缺口）：timer 是 daily-page-audit 的定时入口，但等 24h 到点前「想跑一次」
// 没有任何面——console 无按钮、CLI 无命令、事件面 LoopRequested 又被显式表首行路由到
// root-agent（不建 workflow run）。本路由补一条点名触发面：直接投 RunLog.StartRun，
// Route=workflows/<name>，来源=manual（run 视图来源列可读），受理结果（run 号/被哪道闸跳过）
// 原样回给调用方——不静默、不排队、不冒充已启动。
//
// 与事件面分工：事件触发=声明订阅（triggers.events）走总线；本面=人对某个 workflow 的
// 「现在跑一次」动作，不进事件归档（运营动作不是外部事实）。
package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// ManualRunFace 人工触发口面（*workflow.RunLog 满足：StartRunOutcome 带受理结果）。
type ManualRunFace interface {
	StartRunOutcome(rec workflow.TriggerRecord, b workflow.ExecutorBinding) workflow.StartOutcome
}

// WithManualRun 注入人工触发面（nil=路由不注册，404 诚实缺席）。
func WithManualRun(f ManualRunFace) Option {
	return func(o *options) { o.manualRun = f }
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
	mux.HandleFunc("POST /v1/workflows/{name}/runs", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.PathValue("name"))
		if name == "" || strings.ContainsAny(name, "/\\") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "workflow 名非法（单段名，不带 scope 路径）"})
			return
		}
		// 存在性校验：只对文档库里在册的 Workflow 开放（避免拼错名字造出一条空相位 run）。
		if d.objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "文档库未挂载——无法校验 workflow 是否存在"})
			return
		}
		if _, err := d.objects.Get(r.Context(), "Workflow", "global", name); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("Workflow/global/%s 不存在: %v", name, err)})
			return
		}
		var req struct {
			Reason   string `json:"reason"`
			DedupKey string `json:"dedupKey"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req) // 空体=零值；坏体不致命
		}
		now := time.Now().UTC()
		dedup := strings.TrimSpace(req.DedupKey)
		if dedup == "" {
			dedup = "manual:" + name + ":" + fmt.Sprint(now.UnixNano())
		}
		rec := workflow.TriggerRecord{
			Type: "ManualRun", DedupKey: dedup, Source: "manual",
			Involved: "Workflow/global/" + name, Level: "info",
			At: now, ReceivedAt: now,
			Route: "workflows/" + name, For: "manual",
			Note: strings.TrimSpace(req.Reason),
		}
		out := face.StartRunOutcome(rec, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: name})
		if !out.Accepted {
			writeJSON(w, http.StatusConflict, map[string]any{
				"accepted": false, "workflow": name, "reason": out.Reason,
				"error": "未受理（规则关断/去重/冷却/预算闸）——原因见 reason",
			})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{
			"accepted": true, "workflow": name, "run": out.RunID, "reason": out.Reason,
		})
	})
}
