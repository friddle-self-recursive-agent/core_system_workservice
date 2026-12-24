package workflow

import (
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// RunRequest is input to one run. It has no executor, credentials, prompt
// template, approval decision or mutation of the workflow graph.
type RunRequest struct {
	Stage            string `json:"stage,omitempty"`
	Intent           string `json:"intent"`
	Context          string `json:"context,omitempty"`
	System           string `json:"system,omitempty"`
	SourceWorkflow   string `json:"sourceWorkflow,omitempty"`
	WorkflowRef      string `json:"workflowRef"`
	WorkflowRevision int64  `json:"workflowRevision"`
	PolicyRef        string `json:"policyRef"`
	PolicyRevision   int64  `json:"policyRevision"`
}

func (q RunRequest) Title() string {
	title, _, _ := strings.Cut(q.Intent, "\n")
	if s := []rune(title); len(s) > 90 {
		return string(s[:89]) + "…"
	}
	return title
}

func (t TriggerRecord) queued() bool {
	return t.QueueFork || t.RunRequest != nil && t.Type != ChatTaskEvent
}

func acceptsRequest(view SpecView) bool {
	for _, node := range view.Nodes {
		if node.Unit == schemelib.NodeUnitAgent && slices.Contains(node.ContextFields, "trigger") {
			return true
		}
	}
	return false
}
