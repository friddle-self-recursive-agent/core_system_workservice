package apiserver

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type changeRunner struct{ calls []workflow.TriggerRecord }

func (m *changeRunner) StartRunOutcome(t workflow.TriggerRecord, _ workflow.ExecutorBinding) workflow.StartOutcome {
	m.calls = append(m.calls, t)
	return workflow.StartOutcome{Accepted: true, RunID: 37}
}

func TestChatChangeAdmission(t *testing.T) {
	const allowed = "Workflow/global/delivery"
	const policy = "spec: {type: rule, oneShotRef: " + allowed + "}"
	const definition = "spec: {enabled: true}"
	for _, tc := range []string{"accepted", "readonly", "denied", "different target", "no binding", "not allowed", "disabled", "staged", "default reader", "no executor"} {
		t.Run(tc, func(t *testing.T) {
			rule := &repository.Object{Kind: "RuleScheme", Scope: "shop", Name: sessionpolicy.WorkflowRunPolicy, ResourceVersion: 7, Content: []byte(policy)}
			wf := &repository.Object{Kind: "Workflow", Scope: "global", Name: "delivery", ResourceVersion: 4, Content: []byte(definition)}
			repo := &fakeObjSrc{objs: []*repository.Object{rule, wf, {Kind: "ServiceDesc", Scope: "shop", Name: "shop", Content: []byte("apiVersion: core/v1\nkind: ServiceDesc\nmetadata: {scope: shop, name: shop}\nspec: {}")}}}
			runs := &changeRunner{}
			d := &deps{applier: &fakeControlApplier{}, objects: repo, o: &options{manualRun: runs}}
			in := sessionchat.ChangeRequest{Session: "sc-case", System: "shop", Text: "补齐缺失字段\n再跑验证", Workflows: []string{allowed}}
			switch tc {
			case "readonly":
				d.applier = nil
			case "denied":
				d.o.perm = &permission.System{}
			case "different target":
				in.System = "another"
			case "no binding":
				rule.Content = []byte("spec: {type: rule}")
			case "not allowed":
				in.Workflows = nil
			case "disabled":
				wf.Content = []byte("spec: {enabled: false}")
			case "staged":
				wf.Content = []byte("spec: {enabled: true, planStages: []}")
			case "default reader":
				in.Workflows = []string{sessionchat.SimpleTaskWorkflow}
				rule.Content = []byte(strings.ReplaceAll(policy, allowed, sessionchat.SimpleTaskWorkflow))
				wf.Name = "simple-task"
			case "no executor":
				d.o.manualRun = nil
			}
			for _, o := range []*repository.Object{rule, wf} {
				o.Content = []byte("apiVersion: core/v1\nkind: " + o.Kind + "\nmetadata: {scope: " + o.Scope + ", name: " + o.Name + "}\n" + string(o.Content))
			}
			req := httptest.NewRequest("POST", "/", nil)
			got, err := d.chatChangeTask(req, in)
			if tc != "accepted" {
				if err == nil || len(runs.calls) != 0 || got.Run != 0 {
					t.Fatalf("unexpected dispatch: %+v %v", got, err)
				}
				return
			}
			if err != nil || len(runs.calls) != 1 || got.Workflow != "delivery" || got.Run != 37 || got.EventID != "" {
				t.Fatalf("receipt: %+v %v", got, err)
			}
			r := runs.calls[0]
			if r.SessionID != in.Session || r.RunRequest.System != "shop" || r.RunRequest.WorkflowRevision != 4 || r.RunRequest.PolicyRevision != 7 || r.RunRequest.Intent != "补齐缺失字段" || r.RunRequest.Context != "再跑验证" {
				t.Fatalf("incorrect task: %+v", r)
			}
			if _, err = d.chatChangeTask(req, in); err != nil || r.DedupKey == "" || r.DedupKey != runs.calls[1].DedupKey {
				t.Fatalf("unstable retry: %v", err)
			}
		})
	}
}
