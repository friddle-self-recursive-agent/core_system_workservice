package apiserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

var oneShotSystem = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
var oneShotKey = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,100}$`)

type oneShotInput struct {
	System     string                     `json:"system"`
	ForkRun    int64                      `json:"forkRun"`
	Intent     string                     `json:"intent"`
	Context    string                     `json:"context"`
	RequestKey string                     `json:"requestKey"`
	Route      sessionpolicy.OneShotRoute `json:"route"`
}

// A preview chooses an existing definition. A submission repeats admission
// using that exact rule and workflow revision. Neither path writes objects.
func (d *deps) oneShotRun(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, detail string) { writeJSON(w, status, map[string]string{"error": detail}) }
	if _, ok := controlWriteGate(d, w, r); !ok {
		return
	}
	var in oneShotInput
	preview := r.Method == http.MethodGet
	if preview {
		in.System = r.URL.Query().Get("system")
		if n := r.URL.Query().Get("forkRun"); n != "" {
			id, err := strconv.ParseInt(n, 10, 64)
			if err != nil || id <= 0 {
				fail(400, "来源运行编号无效")
				return
			}
			in.ForkRun = id
		}
	} else {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || in.ForkRun < 0 || !oneShotKey.MatchString(in.RequestKey) {
			fail(400, "只能提交运行意图、上下文和预览确认信息，请检查请求键和来源编号")
			return
		}
		in.Intent = strings.TrimSpace(in.Intent)
		in.Context = strings.TrimSpace(in.Context)
		if in.Intent == "" || len(in.Intent) > 4096 || len(in.Context) > 16<<10 {
			fail(400, "请填写意图，意图最多 4 KiB，上下文最多 16 KiB")
			return
		}
		if workflow.RedactSecrets(in.Intent) != in.Intent || workflow.RedactSecrets(in.Context) != in.Context {
			fail(400, "请移除敏感值，改用受控引用")
			return
		}
	}
	var sourceRef, sourceTitle string
	if in.ForkRun > 0 {
		if !d.sch.RunGovernance().ForkRun {
			fail(403, "运行规则已关闭 Fork")
			return
		}
		src, ok := findRunForTrace(d.runs, d.o.runStore, in.ForkRun)
		if !ok {
			fail(404, "找不到来源运行")
			return
		}
		if !runScopeAllowed(d, w, r, src.WorkflowScope) {
			return
		}
		if src.PlanManaged() || strings.HasPrefix(src.Involved, "ChangePlan/") {
			fail(409, "计划管理的运行请通过 SystemLoop 处理")
			return
		}
		if !runWorkerReleased(src) {
			fail(409, "来源工作进程或工作区锁未释放")
			return
		}
		scope, sys := runScopeSystem(src)
		if sys == "" && scope != "global" {
			sys = scope
		}
		if in.System != "" && in.System != sys {
			fail(409, "不能更改来源运行所属系统")
			return
		}
		in.System = sys
		sourceRef = "Workflow/" + scope + "/" + src.Workflow
		sourceTitle = workflow.RedactSecrets(src.Title)
		if preview && src.RunRequest != nil {
			in.Intent, in.Context = src.RunRequest.Intent, src.RunRequest.Context
		}
		if preview && in.Intent == "" {
			for _, h := range src.History {
				if h.On == "chat-request" {
					in.Intent = workflow.RedactSecrets(h.Note)
					break
				}
			}
		}
	}
	if in.System != "" && (!oneShotSystem.MatchString(in.System) || strings.Contains(in.System, "..") || in.System == "builtin") {
		fail(400, "无效的系统标识")
		return
	}
	if !runScopeAllowed(d, w, r, in.System) {
		return
	}
	route, err := sessionpolicy.ResolveOneShot(r.Context(), d.objects, in.System)
	if err != nil {
		fail(409, err.Error())
		return
	}
	_, scope, name, _ := sessionpolicy.Split(route.WorkflowRef)
	if !runScopeAllowed(d, w, r, scope) {
		return
	}
	if preview {
		writeJSON(w, 200, map[string]any{"route": route, "system": in.System, "sourceWorkflow": sourceRef, "sourceTitle": sourceTitle, "intent": in.Intent, "context": in.Context})
		return
	}
	if in.Route != route {
		fail(409, "一次性入口或规则版本已变化，请重新预览")
		return
	}
	out := d.startOneShot(r, in, sourceRef, "")
	if !out.Accepted || out.RunID < 1 {
		fail(409, defaultStr(out.Reason, "任务未受理"))
		return
	}
	status := workflow.RunQueued
	if out.Reason == workflow.StartReasonDedup {
		status = ""
		if run, ok := findRunForTrace(d.runs, d.o.runStore, out.RunID); ok {
			status = run.Status
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run": out.RunID, "workflow": name, "status": status, "accepted": true, "forkRun": in.ForkRun})
}

func (d *deps) startOneShot(r *http.Request, in oneShotInput, sourceRef, session string) workflow.StartOutcome {
	route := in.Route
	_, scope, name, _ := sessionpolicy.Split(route.WorkflowRef)
	actor := controlActor(subjectFrom(r, nil), "")
	now := time.Now().UTC()
	rec := workflow.TriggerRecord{
		SessionID: session, Type: "ManualRun", Source: "manual", Actor: actor, For: "manual", Level: "info", At: now, ReceivedAt: now,
		Route: "workflows/" + name, Scope: in.System, Involved: route.WorkflowRef,
		ReplayWorkflowScope: scope, ReplayOf: in.ForkRun, QueueFork: in.ForkRun > 0,
		DedupKey: "one-shot:" + actor + ":" + in.RequestKey,
		RunRequest: &workflow.RunRequest{System: in.System, Intent: in.Intent, Context: in.Context, SourceWorkflow: sourceRef,
			WorkflowRef: route.WorkflowRef, WorkflowRevision: route.WorkflowRevision, PolicyRef: route.PolicyRef, PolicyRevision: route.PolicyRevision},
		Note: "一次性任务已排队",
	}
	if in.ForkRun > 0 {
		rec.Note = fmt.Sprintf("从 %s 的 Run #%d 派生一次性任务", sourceRef, in.ForkRun)
	}
	return d.o.manualRun.StartRunOutcome(rec, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: name})
}
