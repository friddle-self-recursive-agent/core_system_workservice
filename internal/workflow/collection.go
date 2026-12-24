package workflow

import (
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// A scheduled collect is a single sample. Its error is a final receipt for
// this tick. A subsequent tick reads the last committed provider watermark.
func scheduledCollection(r RunRecord) bool {
	if r.Type != timerTickType || r.ParentRun != 0 || len(r.SubRuns) != 0 || len(r.Interventions) != 0 || pendingPrerequisite(r) != "" {
		return false
	}
	n, ok := nodeExecuteNodeOf(r.Nodes, r.Phase)
	if !ok || n.Op != "judge" {
		return ok && n.Op == "collect"
	}
	// A read-only follow-up can defer to the next timer tick only with a
	// typed transport failure from the same sampler. Ignore ordinary failures.
	if n.NodeExecute == "" || len(r.History) == 0 {
		return false
	}
	h := r.History[len(r.History)-1]
	if h.On != EdgeNodeExecuteError || h.To != r.Phase || !strings.Contains(h.Note, "collector-transport step=judge ") {
		return false
	}
	for _, node := range r.Nodes {
		if node.Unit == schemelib.NodeUnitNodeExecute && node.Op == "collect" && node.NodeExecute == n.NodeExecute {
			return true
		}
	}
	return false
}

func closeCollectionError(r *RunRecord) bool {
	if !scheduledCollection(*r) || len(r.History) == 0 || r.History[len(r.History)-1].On != EdgeNodeExecuteError {
		return false
	}
	r.Status, r.SuspendWhy = RunFailed, ""
	return true
}

// Recognize transport receipts from current and older connector versions.
// A bad schema, invalid transition or local execution error is still a
// workflow fault. Never classify arbitrary agent output using this matcher.
var transportError = regexp.MustCompile("(?i)\\b(?:collector-transport|urlerror|timeouterror|connection(?:reset|refused)error|context deadline exceeded|i/o timeout|http(?:error| status)[: ]+(?:408|429|5[0-9]{2}))\\b")

func ExternalCollectionFailure(r RunRecord) bool {
	if !scheduledCollection(r) {
		return false
	}
	for i := len(r.History) - 1; i >= 0; i-- {
		h := r.History[i]
		switch h.On {
		case EdgeNodeExecuteError:
			return h.To == r.Phase && transportError.MatchString(h.Note)
		case EdgeNodeExecuteRun, EdgeNodeExecuteResume, EdgeManualResume:
			return false
		}
	}
	return false
}

// UnsupportedOutcome covers both an explicit decision from a workflow node
// and a fatal interface receipt. Ignore child completion bookkeeping, but
// never infer the decision from untrusted errors in an arbitrary log.
func UnsupportedOutcome(r RunRecord) bool {
	if r.Status != RunFailed {
		return false
	}
	for i := len(r.History) - 1; i >= 0; i-- {
		h := r.History[i]
		if h.On == EdgeChildConverged {
			continue
		}
		return h.On == "unsupported" || h.On == EdgeOpsFatal && strings.HasPrefix(h.Note, "不支持")
	}
	return false
}
