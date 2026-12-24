package workflow

import (
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// LaunchFailure is an operator attestation about an executor log. The digest
// identifies the log for audit. It is not a session receipt or a delivery.
type LaunchFailure struct {
	FinishedAt time.Time `json:"finishedAt"`
	LogSHA256  string    `json:"logSHA256"`
	ReviewedBy string    `json:"reviewedBy,omitempty"`
}

func (r *RunLog) ObserveLaunchFailure(w WorkerReport, reviewer string, records []AgentCLISpawnRecord) error {
	if w.LaunchFailure == nil || w.LaunchFailure.ReviewedBy != "" || strings.TrimSpace(reviewer) == "" || time.Since(w.ObservedAt) > 10*time.Minute {
		return errors.New("需要管理员核对最近十分钟内的执行机观察和原始失败日志")
	}
	proof := *w.LaunchFailure
	proof.ReviewedBy = reviewer
	w.LaunchFailure = &proof
	return r.observeWorker(w, records)
}

// Recheck the persisted evidence after restart, including the original error
// edge after CloseSystemExit has appended its own transition.
func confirmedLaunchFailure(run RunRecord, node string, start time.Time, closed bool) bool {
	w := run.Worker
	if w == nil || w.LaunchFailure == nil || !w.matches(run) || w.Node != node || w.Process != "exited" || w.WorkspaceLock != "released" ||
		strings.TrimSpace(w.WorkerID) == "" || w.Session != "" || run.SessionID != "" || len(run.RawSessions) != 0 || run.PlanInputs == nil || run.Delivery != nil {
		return false
	}
	proof := w.LaunchFailure
	hash, err := hex.DecodeString(proof.LogSHA256)
	if err != nil || len(hash) != 32 || proof.ReviewedBy == "" || proof.FinishedAt.Before(start) {
		return false
	}
	i := len(run.History) - 1
	if closed {
		i--
	}
	if i < 0 {
		return false
	}
	h := run.History[i]
	end, err := time.Parse(time.RFC3339Nano, h.At)
	if err != nil || h.On != EdgeAgentCLIError || h.From != run.Phase || h.To != run.Phase || end.After(w.ObservedAt) || end.After(time.Now()) {
		return false
	}
	for _, event := range run.History {
		if event.SessionID != "" {
			return false
		}
	}
	// Constrain the exception to a single failed launcher. Any session,
	// conflicting receipt or deliverable continues to require normal recovery.
	if len(run.NodeArtifacts) != 1 {
		return false
	}
	a := run.NodeArtifacts[0]
	at, err := time.Parse(time.RFC3339Nano, a.At)
	return err == nil && !at.Before(proof.FinishedAt) && !at.After(end) &&
		a.Node == node && a.Phase == run.Phase && a.Attempt == w.Attempt && a.Kind == schemelib.ArtifactKindAgentReport && a.Role == "error" && strings.TrimSpace(a.Summary) != ""
}
