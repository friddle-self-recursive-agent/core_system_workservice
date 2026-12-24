package workflow

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const systemExitEdge = "system-agent-exited"

// SystemExit is evidence of a terminal attempt, never permission to publish.
// The attempt timestamp fences a late signal from a previous spawn of the same node.
type SystemExit struct {
	Node, Attempt, Session, Reason string
	Blocked                        bool
}

func PollSystemExit(run RunRecord, records []AgentCLISpawnRecord) (SystemExit, bool) {
	var none SystemExit
	if !strings.HasPrefix(run.Involved, "ChangePlan/") || run.ParentRun != 0 ||
		(run.Status != RunFailed && (run.Status != RunSuspended || run.SuspendWhy != SuspendAgentCLI)) ||
		pendingPrerequisite(run) != "" || len(run.History) == 0 {
		return none, false
	}
	node, ok := agentCLINodeOf(run.Nodes, run.Phase)
	if !ok {
		return none, false
	}
	last := run.History[len(run.History)-1]
	if last.To != run.Phase || last.From != run.Phase {
		return none, false
	}
	closed := run.Status == RunFailed && last.On == systemExitEdge
	if run.Status == RunFailed && !closed && last.On != EdgeAgentCLIError {
		return none, false
	}
	for i := len(run.History) - 1; i >= 0; i-- {
		h := run.History[i]
		if h.To != run.Phase || h.On == EdgeAgentCLIResume && run.Status != RunFailed {
			return none, false
		}
		if h.On == EdgeAgentCLISpawn || h.On == EdgeAgentCLIRetry || h.On == EdgePrerequisiteReady {
			break
		}
	}
	attempt := AttemptID(run)
	start, _ := time.Parse(time.RFC3339Nano, attempt)
	if start.IsZero() || start.After(time.Now()) {
		return none, false
	}
	var failed bool
	for i := len(records) - 1; i >= 0; i-- {
		s := records[i]
		if s.Run != run.Run || s.Workflow != run.Workflow || s.Phase != run.Phase || s.Node != node.Name || s.At.Before(start) {
			continue
		}
		if s.Status == SpawnAgentCLIStarted {
			return none, false
		}
		failed = s.Status == SpawnAgentCLIFailed
		break
	}
	// On restart the spawn ring can be empty. In that case require both
	// the persisted failure edge and the matching artifact.
	if !closed && last.On != EdgeAgentCLIError && !failed {
		return none, false
	}
	end, err := time.Parse(time.RFC3339Nano, last.At)
	if err != nil || end.Before(start) || end.After(time.Now()) {
		return none, false
	}
	exit := SystemExit{Node: node.Name, Attempt: stampNano(start), Reason: "执行器报告失败，缺少可确认交付状态的回执"}
	for i := len(run.NodeArtifacts) - 1; i >= 0; i-- {
		a := run.NodeArtifacts[i]
		if a.Kind != schemelib.ArtifactKindAgentSessionReceipt || a.Node != node.Name || a.Phase != run.Phase {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, a.At)
		if err != nil || at.Before(start) || at.After(time.Now()) || ((last.On == EdgeAgentCLIError || closed) && at.After(end)) {
			return none, false
		}
		var receipt struct {
			Status, Decision, SessionID, Summary, Attempt string
			Delivery                                      json.RawMessage
		}
		if json.Unmarshal([]byte(a.Summary), &receipt) != nil || receipt.SessionID == "" || run.HasReviewedInputs() && receipt.Attempt != attempt ||
			(last.SessionID != "" && last.SessionID != receipt.SessionID) {
			return none, false
		}
		if receipt.Status != "failed" && !(run.Status == RunFailed && receipt.Status == "completed" && receipt.Decision == "blocked") {
			return none, false
		}
		// The runtime owns its bounded, zero-command proxy retry.
		if run.Status == RunSuspended && transientModelFailure(a.Summary) && agentCLIRetryCount(run.History) < agentCLIMaxRetries {
			return none, false
		}
		exit.Session = receipt.SessionID
		exit.Blocked = receipt.Decision == "blocked" && len(receipt.Delivery) == 0
		exit.Reason = "执行失败"
		if exit.Blocked {
			exit.Reason = "执行受阻"
		}
		if detail := strings.TrimSpace(RedactSecrets(receipt.Summary)); detail != "" {
			exit.Reason += "。" + truncateRunNote(detail)
		}
		return exit, true
	}
	// Failure without a receipt cannot establish delivery or rejection.
	// Ask for inspection even if the completion event was lost.
	return exit, closed || failed
}

// CloseSystemExit commits a failed attempt before the lifecycle considers
// a replacement. A concurrent resume, retry or manual termination wins.
func (r *RunLog) CloseSystemExit(old RunRecord, exit SystemExit, records []AgentCLISpawnRecord) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.ring {
		run := &r.ring[i]
		if run.Run != old.Run {
			continue
		}
		if run.Status != RunSuspended || run.Involved != old.Involved || run.Workflow != old.Workflow || run.Phase != old.Phase || run.DedupKey != old.DedupKey || len(run.History) != len(old.History) {
			return false, nil
		}
		if fresh, ok := PollSystemExit(*run, records); !ok || fresh != exit {
			return false, nil
		}
		next := *run
		next.Status, next.SuspendWhy = RunFailed, ""
		next.History = append(slices.Clone(run.History), HistoryRow{From: run.Phase, To: run.Phase, On: systemExitEdge, At: stampNano(time.Now()), SessionID: exit.Session, Note: truncateRunNote("SystemLoop 核实进程已退出，转入判断。" + exit.Reason)})
		next.NodeVerdicts = slices.Clone(run.NodeVerdicts)
		landNodeVerdict(&next, exit.Node, systemExitEdge, exit.Reason)
		if r.opts.Store != nil {
			if err := r.opts.Store.AppendRun(runToRow(next)); err != nil {
				return false, err
			}
		}
		*run = next
		r.notifyParentLocked(run)
		return true, nil
	}
	return false, nil
}
