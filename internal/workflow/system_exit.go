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
	Node, Attempt, Session, Reason         string
	Blocked, LaunchFailed, SessionReviewed bool
}

func PollSystemExit(run RunRecord, records []AgentCLISpawnRecord) (SystemExit, bool) {
	var none SystemExit
	if !strings.HasPrefix(run.Involved, "ChangePlan/") || run.ParentRun != 0 ||
		(run.Status != RunFailed && (run.Status != RunSuspended || run.SuspendWhy != SuspendAgentCLI)) ||
		pendingPrerequisite(run) != "" || len(run.History) == 0 {
		return none, false
	}
	phase := run.Phase
	blockedExit := false
	node, executable := agentCLINodeOf(run.Nodes, phase)
	if !executable && run.Status == RunFailed {
		// A blocked agent receipt may follow a declared transition
		// (Phase -> Failed on blocked) and then settle in the terminal phase.
		// Recover the agent phase and node from that entry so the lifecycle can
		// turn the blocked result into a recovery question instead of dropping
		// it as an opaque failed run.
		for i := len(run.History) - 1; i >= 0; i-- {
			h := run.History[i]
			if h.To == run.Phase && h.From != run.Phase && (h.On == "blocked" || h.On == "verify-blocked") {
				if n, ok := agentCLINodeOf(run.Nodes, h.From); ok {
					phase, node, executable, blockedExit = h.From, n, true, true
					break
				}
			}
		}
	}
	// Archived outlines intentionally omit the provider. Only use them to
	// identify an administratively reviewed failure, never for execution.
	if !executable {
		if run.Worker == nil || run.Worker.LaunchFailure == nil && run.Worker.SessionFailure == nil {
			return none, false
		}
		archived, ok := nodeOfPhase(run.TraceNodes, run.Phase)
		if !ok || archived.Unit != schemelib.NodeUnitAgent || archived.Name != run.Worker.Node {
			return none, false
		}
		node = archived
	}
	last := run.History[len(run.History)-1]
	if blockedExit {
		for i := len(run.History) - 1; i >= 0; i-- {
			h := run.History[i]
			if h.To == run.Phase && h.From == run.Phase {
				continue
			}
			if h.To == run.Phase && h.From == phase && (h.On == "blocked" || h.On == "verify-blocked") {
				last = h
			} else if h.To != run.Phase {
				break
			}
		}
	} else if last.To != run.Phase || last.From != run.Phase {
		return none, false
	}
	closed := run.Status == RunFailed && (last.On == systemExitEdge || blockedExit)
	if run.Status == RunFailed && !closed && last.On != EdgeAgentCLIError {
		return none, false
	}
	for i := len(run.History) - 1; i >= 0; i-- {
		h := run.History[i]
		if blockedExit && h.To == run.Phase {
			continue
		}
		if h.To != phase || h.On == EdgeAgentCLIResume && run.Status != RunFailed {
			return none, false
		}
		if h.On == EdgeAgentCLISpawn || h.On == EdgeAgentCLIRetry || h.On == EdgePrerequisiteReady {
			break
		}
	}
	attempt := AttemptID(run)
	if blockedExit {
		attempt = ""
		for i := len(run.History) - 1; i >= 0; i-- {
			h := run.History[i]
			if h.To == run.Phase {
				continue
			}
			if h.To != phase {
				break
			}
			if h.On == EdgeAgentCLISpawn || h.On == EdgeAgentCLIRetry || h.On == EdgePrerequisiteReady {
				attempt = h.At
				break
			}
		}
	}
	start, _ := time.Parse(time.RFC3339Nano, attempt)
	if start.IsZero() || start.After(time.Now()) {
		return none, false
	}
	var failed, seen bool
	for i := len(records) - 1; i >= 0; i-- {
		s := records[i]
		if s.Run != run.Run || s.Workflow != run.Workflow || s.Phase != phase || s.Node != node.Name || s.At.Before(start) {
			continue
		}
		if s.Status == SpawnAgentCLIStarted {
			return none, false
		}
		seen = true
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
	if w := run.Worker; w != nil && w.SessionFailure != nil && w.matches(run) {
		if seen && !failed || !confirmedSessionFailure(run, node.Name, start, closed) {
			return none, false
		}
		exit.Session, exit.SessionReviewed = w.Session, true
		exit.Reason = "会话失败。管理员已核对执行机日志、进程退出和工作区解锁，等待恢复决定"
		return exit, true
	}
	if (!seen || failed) && confirmedLaunchFailure(run, node.Name, start, closed) {
		exit.LaunchFailed = true
		exit.Reason = "启动器失败，未产生会话回执。管理员已核对执行机日志、进程退出和工作区解锁"
		return exit, true
	}
	if !executable {
		return none, false
	}
	for i := len(run.NodeArtifacts) - 1; i >= 0; i-- {
		a := run.NodeArtifacts[i]
		if a.Kind != schemelib.ArtifactKindAgentSessionReceipt || a.Node != node.Name || a.Phase != phase {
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
