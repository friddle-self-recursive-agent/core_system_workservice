// terminate_face.go —— run 人工终止路由（POST /v1/workflows/runs/terminate）。
// 载荷 {runs:[int64], reason:string}；能力缺席（旧构建代际）=405。事件留痕：
// 每 Applied 行发 NeedsHuman（dedup=run-terminated:<run>——防重复放重复）。
package apiserver

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// RunTerminatorFace run 人工终止口面（workflow.RunLog 满足；代际判别用）。
type RunTerminatorFace interface {
	TerminateRuns(now time.Time, runs []int64, reason string) workflow.TerminateReport
}

func registerRunTerminateRoute(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/workflows/runs/terminate", func(w http.ResponseWriter, r *http.Request) {
		if d.publisher == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "run 终止为写面（需 cored --allow-apply 事件发布链）；缺省只读"})
			return
		}
		if _, ok := controlWriteGate(d, w, r); !ok {
			return
		}
		sub := subjectFrom(r, nil)
		if d.o != nil && d.o.perm != nil {
			if err := d.o.perm.Check(*sub, eventpub.PublishDomain, eventpub.PublishAction, permission.ByRole); err != nil {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "终止需要发布审计事件的权限"})
				return
			}
		}
		term, ok := d.runs.(RunTerminatorFace)
		if !ok || term == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "run 投影面不具备人工终止能力（旧构建代际判别器）"})
			return
		}
		var req struct {
			RunIDs []int64 `json:"runs"`
			Reason string  `json:"reason"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "载荷非法（期望 {runs:[int64], reason}）: " + err.Error()})
			return
		}
		if len(req.RunIDs) == 0 || len(req.RunIDs) > 200 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "runs 必须包含 1 至 200 个运行编号"})
			return
		}
		rep := term.TerminateRuns(time.Now(), req.RunIDs, controlActor(sub, "")+"："+strings.TrimSpace(req.Reason))
		var eventsFailed []string
		for _, dec := range rep.Decisions {
			if !dec.Applied {
				continue
			}
			involved := dec.Involved
			if involved == "" {
				involved = "Workflow/builtin/" + dec.Workflow
			}
			if _, err := d.publisher.Publish(eventpub.Request{
				Type: schemelib.EventTypeNeedsHuman, Involved: involved,
				DedupKey: "run-terminated:" + strconv.FormatInt(dec.Run, 10),
			}, sub); err != nil {
				eventsFailed = append(eventsFailed, strconv.FormatInt(dec.Run, 10)+": "+err.Error())
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"requested": rep.Requested, "terminated": rep.Terminated,
			"decisions": rep.Decisions, "eventsFailed": eventsFailed,
		})
	})
}
