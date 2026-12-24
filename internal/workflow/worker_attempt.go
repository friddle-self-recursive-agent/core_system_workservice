package workflow

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// WorkerReport is a supervisor observation, never an agent's prose or the controller Pod.
type WorkerReport struct {
	LaunchFailure  *LaunchFailure `json:"launchFailure,omitempty"`
	SessionFailure *FailureReview `json:"sessionFailure,omitempty"`
	WorkerID       string         `json:"workerId,omitempty"`
	Run            int64          `json:"run"`
	Plan           string         `json:"plan"`
	Node           string         `json:"node"`
	Attempt        string         `json:"attempt"`
	Process        string         `json:"process"`
	WorkspaceLock  string         `json:"workspaceLock"`
	Pod            string         `json:"pod,omitempty"`
	Session        string         `json:"session,omitempty"`
	ObservedAt     time.Time      `json:"observedAt"`
}

func AttemptID(run RunRecord) string {
	for i := len(run.History) - 1; i >= 0; i-- {
		h := run.History[i]
		if h.To != run.Phase {
			break
		}
		if h.On == EdgeAgentCLISpawn || h.On == EdgeAgentCLIRetry || h.On == EdgePrerequisiteReady {
			return h.At
		}
	}
	return ""
}
func (w WorkerReport) matches(run RunRecord) bool {
	return w.Run == run.Run && w.Plan == run.Involved && w.Attempt != "" && w.Attempt == AttemptID(run) && run.Phase != "" &&
		(nodeInPhase(run.Nodes, run.Phase, w.Node) || nodeInPhase(run.TraceNodes, run.Phase, w.Node))
}
func nodeInPhase(nodes []NodeView, phase, node string) bool {
	for _, n := range nodes {
		if n.Phase == phase && n.Name == node {
			return true
		}
	}
	return false
}

func (r *RunLog) ObserveWorker(w WorkerReport) error {
	if w.LaunchFailure != nil || w.SessionFailure != nil {
		return errors.New("failure evidence requires administrator review")
	}
	return r.observeWorker(w, nil)
}

func (r *RunLog) observeWorker(w WorkerReport, records []AgentCLISpawnRecord) error {
	w.ObservedAt = w.ObservedAt.UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.indexOfRunLocked(w.Run)
	if i < 0 {
		return errors.New("unknown run")
	}
	run := r.ring[i]
	if !w.matches(run) {
		return errors.New("worker attempt is no longer current")
	}
	if w.Process != "running" && w.Process != "exited" || w.WorkspaceLock != "held" && w.WorkspaceLock != "released" && w.WorkspaceLock != "unknown" || w.Pod == "" && w.Session == "" && w.WorkerID == "" || len(w.WorkerID) > 256 || len(w.Pod) > 256 || len(w.Session) > 256 || strings.ContainsAny(w.Pod+w.Session+w.WorkerID, "\r\n\x00") {
		return errors.New("incomplete worker observation")
	}
	start, err := time.Parse(time.RFC3339Nano, w.Attempt)
	if err != nil || w.ObservedAt.Before(start) || w.ObservedAt.After(time.Now().Add(5*time.Second)) {
		return errors.New("invalid observation time")
	}
	if prev := run.Worker; prev != nil && prev.matches(run) {
		if prev.SessionFailure != nil || w.SessionFailure != nil {
			if prev.SessionFailure != nil && w.SessionFailure != nil && *prev.SessionFailure == *w.SessionFailure &&
				prev.ObservedAt.Equal(w.ObservedAt) && prev.WorkerID == w.WorkerID && prev.Pod == w.Pod &&
				prev.Session == w.Session && prev.Node == w.Node && prev.Process == w.Process && prev.WorkspaceLock == w.WorkspaceLock {
				return nil
			}
			return errors.New("已有本次执行机观察，不允许用复核记录覆写")
		}
		if prev.LaunchFailure != nil {
			if w.LaunchFailure != nil && *prev.LaunchFailure != *w.LaunchFailure {
				return errors.New("conflicting launcher evidence")
			}
			if w.Node != prev.Node || w.Session != prev.Session || w.Pod != prev.Pod {
				return errors.New("conflicting launcher identity")
			}
			w.LaunchFailure = prev.LaunchFailure
		}
		if prev.LaunchFailure == w.LaunchFailure && prev.ObservedAt.Equal(w.ObservedAt) && prev.Process == w.Process && prev.WorkspaceLock == w.WorkspaceLock && prev.Session == w.Session && prev.Pod == w.Pod && prev.WorkerID == w.WorkerID {
			return nil
		}
		if !w.ObservedAt.After(prev.ObservedAt) || prev.Process == "exited" && w.Process != "exited" || prev.Process == "exited" && prev.WorkspaceLock == "released" && w.WorkspaceLock != "released" || prev.Session != "" && w.Session != prev.Session || prev.Pod != "" && w.Pod != prev.Pod || prev.WorkerID != "" && prev.WorkerID != w.WorkerID {
			return errors.New("stale or conflicting worker observation")
		}
	}
	run.Worker = &w
	if w.SessionFailure != nil {
		exit, ok := PollSystemExit(run, records)
		if !ok || !exit.SessionReviewed || !hasFailedSpawn(run, w, records) {
			return errors.New("当前尝试缺少唯一匹配的失败进程记录、会话或报告")
		}
	}
	if w.LaunchFailure != nil {
		if exit, ok := PollSystemExit(run, records); !ok || !exit.LaunchFailed {
			return errors.New("失败证据与当前尝试、启动器错误或执行状态不匹配")
		}
	}
	if r.opts.Store != nil {
		if err := r.opts.Store.AppendRun(runToRow(run)); err != nil {
			return err
		}
	}
	r.ring[i] = run
	return nil
}

// New reviewed plans require the supervisor's observation before redispatch.
func (run RunRecord) HasReviewedInputs() bool {
	return run.Delivery != nil || run.PlanInputs != nil
}

// A stopped process alone cannot prove the outcome or release a workspace.
func RecoveryReady(run RunRecord) bool {
	w := run.Worker
	if w == nil || w.SessionFailure != nil || !w.matches(run) || w.Process != "exited" || w.WorkspaceLock != "released" {
		return false
	}
	for _, a := range run.NodeArtifacts {
		if a.Node != w.Node || a.Phase != run.Phase || a.Kind != schemelib.ArtifactKindAgentSessionReceipt {
			continue
		}
		var receipt struct{ Attempt, SessionID, Status, Decision string }
		if json.Unmarshal([]byte(a.Summary), &receipt) == nil && receipt.Attempt == w.Attempt && receipt.SessionID != "" && (w.Session == "" || w.Session == receipt.SessionID) && (receipt.Status == "failed" || receipt.Status == "completed" && receipt.Decision == "blocked") {
			return true
		}
	}
	return false
}
