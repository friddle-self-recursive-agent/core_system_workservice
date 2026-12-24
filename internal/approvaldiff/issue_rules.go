package approvaldiff

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Apply only to scheduled polls. A manual replay or a new upstream event
// always retains the original recovery path.
func (r *Runner) filterScheduledIssues(ctx context.Context, run workflow.RunRecord, node workflow.NodeView, issues []byte) ([]byte, string, error) {
	policy, enabled := node.Params["issueRules"]
	if !enabled || run.Type != schemelib.TriggerTypeTimerTick || run.ParentRun != 0 || len(issues) == 0 {
		return issues, "", nil
	}
	repos := r.issueRepoCandidates(ctx, run)
	if len(repos) != 1 || repos[0] == run.Workflow {
		return nil, "", fmt.Errorf("issueRules requires one repository")
	}
	in := nodeexecute.IssueCheck{Repository: repos[0], Now: run.StartedAt}
	doc, err := json.Marshal(policy)
	if err != nil {
		return nil, "", err
	}
	if err = json.Unmarshal(doc, &in.Rules); err != nil {
		return nil, "", err
	}
	if err = json.Unmarshal(issues, &in.Issues); err != nil {
		return nil, "", err
	}
	// A connector memo contains native issue-list rows. The REST fallback
	// already supplied the projected shape. Use the same PR filter for both.
	if len(in.Issues) > 0 {
		var first struct {
			Number int    `json:"number"`
			Key    string `json:"key"`
		}
		if json.Unmarshal(in.Issues[0], &first) == nil && first.Key == "" && first.Number > 0 {
			issues = r.G.projectIssueList(issues)
			if len(issues) == 0 {
				return nil, "", fmt.Errorf("invalid issue-list result")
			}
			if err = json.Unmarshal(issues, &in.Issues); err != nil {
				return nil, "", err
			}
		}
	}
	if runsReadable(r.Runs) {
		for _, prev := range runsBoundedOrEmpty(r.Runs).Runs {
			if prev.Run == run.Run || prev.Workflow != run.Workflow || prev.WorkflowScope != run.WorkflowScope || prev.ParentRun == 0 || !strings.HasPrefix(prev.Involved, "Repository/") {
				continue
			}
			key := issueOfInvolved(prev.Involved)
			if key == "" || involvedRepo(prev.Involved) != in.Repository {
				continue
			}
			in.Attempts = append(in.Attempts, nodeexecute.IssueAttempt{Repository: in.Repository, Key: key, Started: prev.StartedAt, Active: inFlightStatus(prev.Status)})
		}
	}
	res, err := nodeexecute.CheckIssues(ctx, in)
	if err != nil {
		return nil, "", err
	}
	if len(in.Issues) == 0 {
		return nil, "issue-rules: empty batch", nil
	}
	if len(res.Held) == 0 {
		return issues, "", nil
	}
	reasons, _ := json.Marshal(res.Held)
	summary := fmt.Sprintf("issue-rules: held=%d review=%d %s", len(res.Held), len(res.Keep), reasons)
	if len(res.Keep) == 0 {
		return nil, summary, nil
	}
	keep := make([]json.RawMessage, 0, len(res.Keep))
	for _, i := range res.Keep {
		keep = append(keep, in.Issues[i])
	}
	data, err := json.Marshal(keep)
	return data, summary, err
}
