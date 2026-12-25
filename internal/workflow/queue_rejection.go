package workflow

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const EdgeQueueRejected = "queue-rejected"
const QueueRejectedReason = "执行队列拒绝派发，本次未进入业务执行"

// QueueRejection requires the connector's failed receipt for the same attempt.
// It never substitutes for a worker exit, unlock, delivery or success record.
// Old controllers appended a timeout after a recorded admission refusal.
func QueueRejection(r RunRecord) bool {
	if len(r.History) == 0 || !strings.HasPrefix(r.Involved, "ChangePlan/") {
		return false
	}
	last := r.History[len(r.History)-1]
	if last.On == EdgeQueueRejected {
		return true
	}
	if last.On != EdgeAgentCLIError && last.On != EdgeAgentCLITimeout {
		return false
	}
	session := ""
	for i := len(r.History) - 1; i >= 0; i-- {
		h := r.History[i]
		if h.To != r.Phase {
			break
		}
		if h.On == EdgeAgentCLIError {
			session = h.SessionID
			break
		}
		if h.On != EdgeAgentCLITimeout {
			break
		}
	}
	attempt := AttemptID(r)
	if attempt == "" || session == "" {
		return false
	}
	if w := r.Worker; w != nil && w.Attempt == attempt && (w.Process != "exited" || w.WorkspaceLock != "released") {
		return false
	}
	matched := false
	for _, a := range r.NodeArtifacts {
		if a.Phase != r.Phase || a.Attempt != attempt {
			continue
		}
		if a.Kind == schemelib.ArtifactKindNodeResult {
			return false
		}
		if a.Kind != schemelib.ArtifactKindAgentSessionReceipt || a.Role != "session" {
			continue
		}
		var rec struct{ Attempt, SessionID, Status, Decision, ErrorCode, Summary string }
		if matched || a.Node == "" || a.Name != a.Node+":"+session ||
			(len(r.Nodes) > 0 || len(r.TraceNodes) > 0) && !nodeInPhase(r.Nodes, r.Phase, a.Node) && !nodeInPhase(r.TraceNodes, r.Phase, a.Node) ||
			json.Unmarshal([]byte(a.Summary), &rec) != nil || rec.Attempt != attempt || rec.SessionID != session ||
			rec.Status != "failed" || rec.Decision != "blocked" {
			return false
		}
		// Legacy launchers use a dedicated admission session instead of errorCode.
		matched = rec.ErrorCode == "queue_rejected" ||
			rec.ErrorCode == "" && strings.HasPrefix(session, "worker-lock-check-") &&
				strings.HasSuffix(rec.Summary, " system paused")
		if !matched {
			return false
		}
	}
	return matched
}

// Close only a bound admission error. A restored signal is part of the audit
// history, so append the terminal edge instead of changing the stored event.
func (r *RunLog) closeQueueRejectionLocked(run *RunRecord, restored bool) bool {
	if len(run.History) == 0 || run.History[len(run.History)-1].On != EdgeAgentCLIError || !QueueRejection(*run) {
		return false
	}
	h := &run.History[len(run.History)-1]
	if restored {
		run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase,
			At: stampNano(time.Now()), SessionID: h.SessionID})
		h = &run.History[len(run.History)-1]
	}
	h.On, h.Note = EdgeQueueRejected, QueueRejectedReason
	landNodeVerdict(run, run.PhaseNodeOf(""), EdgeQueueRejected, QueueRejectedReason)
	run.Status, run.SuspendWhy = RunFailed, ""
	if r.opts.Store != nil {
		persistAppend("run queue rejection", r.opts.Store.AppendRun(runToRow(*run)))
	}
	r.notifyParentLocked(run)
	return true
}
