package apiserver

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Only use an existing system binding that is also declared by this chat
// mode. System selection and model-supplied names never grant permission.
// Staged workflows still require a system plan, never a manual run.
func (d *deps) chatChangeTask(r *http.Request, q sessionchat.ChangeRequest) (sessionchat.TaskReceipt, error) {
	var empty sessionchat.TaskReceipt
	if _, status, reason := controlWriteAccess(d, r); status != 0 {
		return empty, errors.New(reason)
	}
	if d.o.manualRun == nil || d.objects == nil {
		return empty, errors.New("变更执行入口未启用")
	}
	if !oneShotSystem.MatchString(q.System) || strings.Contains(q.System, "..") || q.System == "global" || q.System == "builtin" ||
		!visibility(r.Context()).system(q.System) || !canCallRunScope(d, r, q.System) {
		return empty, errors.New("目标系统不可用或未授权")
	}
	route, err := sessionpolicy.ResolveOneShot(r.Context(), d.objects, q.System)
	if err != nil {
		return empty, err
	}
	if route.WorkflowRef == sessionchat.SimpleTaskWorkflow || !slices.Contains(q.Workflows, route.WorkflowRef) {
		return empty, errors.New("目标系统未绑定当前对话允许的变更工作流，请核对系统运行规则。分阶段变更请通过系统计划发起")
	}
	_, scope, name, _ := sessionpolicy.Split(route.WorkflowRef)
	if !canCallRunScope(d, r, scope) {
		return empty, errors.New("工作流作用域没有调用权限")
	}
	var spec struct {
		PlanStages any `yaml:"planStages"`
	}
	rv, err := sessionpolicy.Read(r.Context(), d.objects, route.WorkflowRef, &spec)
	if err != nil || rv != route.WorkflowRevision {
		return empty, errors.New("工作流不可用或版本已变化")
	}
	if spec.PlanStages != nil {
		return empty, errors.New("分阶段变更请通过系统计划发起")
	}
	text := strings.TrimSpace(q.Text)
	if text == "" || len(text) > 12<<10 || workflow.RedactSecrets(text) != text {
		return empty, errors.New("请核对任务长度和敏感内容，使用受控引用")
	}
	intent, background, _ := strings.Cut(text, "\n")
	if len(intent) > 4096 {
		return empty, errors.New("任务首行超过 4 KiB，请分行描述")
	}
	// Same actor, session, system and original request reuse the run even
	// after a lost HTTP response. Avoid projecting the request into the key.
	key := fmt.Sprintf("chat-%x", sha256.Sum256([]byte(q.Session+"\x00"+q.System+"\x00"+text)))
	out := d.startOneShot(r, oneShotInput{System: q.System, Intent: intent, Context: background, RequestKey: key, Route: route}, "", q.Session)
	if !out.Accepted || out.RunID < 1 {
		return empty, errors.New(defaultStr(out.Reason, "系统任务未受理"))
	}
	return sessionchat.TaskReceipt{Run: out.RunID, Workflow: name}, nil
}
