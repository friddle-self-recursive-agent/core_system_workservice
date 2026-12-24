package workflow

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ObserveSessionFailure supplements a missing supervisor report for an already
// failed invocation. It can open a recovery question, never authorize replay.
func (r *RunLog) ObserveSessionFailure(w WorkerReport, reviewer string, records []AgentCLISpawnRecord) error {
	if w.LaunchFailure != nil || w.SessionFailure == nil || w.SessionFailure.ReviewedBy != "" ||
		strings.TrimSpace(reviewer) == "" || time.Since(w.ObservedAt) > 10*time.Minute {
		return errors.New("需要管理员核对最近十分钟的执行机观察和本次失败会话的原始日志")
	}
	proof := *w.SessionFailure
	proof.ReviewedBy = reviewer
	w.SessionFailure = &proof
	return r.observeWorker(w, records)
}

// The spawn ring must corroborate the session at submission time. Once
// archived, the reviewed evidence remains usable if the ring rotates.
func hasFailedSpawn(run RunRecord, w WorkerReport, records []AgentCLISpawnRecord) bool {
	start, err := time.Parse(time.RFC3339Nano, w.Attempt)
	if err != nil {
		return false
	}
	found := false
	for _, s := range records {
		if s.Run != run.Run || s.At.Before(start) {
			continue
		}
		if found || s.Workflow != run.Workflow || s.Node != w.Node || s.Phase != run.Phase ||
			s.Status != SpawnAgentCLIFailed || s.Session != w.Session || s.At.After(w.SessionFailure.FinishedAt) {
			return false
		}
		found = true
	}
	return found
}

func confirmedSessionFailure(run RunRecord, node string, start time.Time, closed bool) bool {
	w := run.Worker
	if w == nil || w.SessionFailure == nil || w.LaunchFailure != nil || !w.matches(run) ||
		w.Node != node || strings.TrimSpace(w.Session) == "" || w.Session != run.SessionID ||
		w.Process != "exited" || w.WorkspaceLock != "released" || strings.TrimSpace(w.WorkerID) == "" ||
		run.PlanInputs == nil || run.Delivery != nil {
		return false
	}
	p := w.SessionFailure
	hash, err := hex.DecodeString(p.LogSHA256)
	if err != nil || len(hash) != 32 || p.LogSHA256 == strings.Repeat("0", 64) || strings.TrimSpace(p.ReviewedBy) == "" || p.FinishedAt.Before(start) {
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
	if err != nil || h.On != EdgeAgentCLIError || h.From != run.Phase || h.To != run.Phase ||
		h.SessionID != w.Session || end.After(w.ObservedAt) || end.After(time.Now()) || p.FinishedAt.After(end) {
		return false
	}
	var raw *RawSessionRef
	for i := range run.RawSessions {
		ref := &run.RawSessions[i]
		if ref.Phase != run.Phase {
			continue
		}
		if raw != nil || ref.Node != node || ref.Attempt != w.Attempt || ref.SessionID != w.Session ||
			ref.DocKind != schemelib.KindSessionLog || ref.DocName == "" || ref.Bytes <= 0 {
			return false
		}
		raw = ref
	}
	if raw == nil {
		return false
	}
	// A delivery, a second receipt or another attempt in this phase requires
	// independent investigation. Do not infer closure from diagnostic text.
	seen := make(map[string]bool)
	for _, a := range run.NodeArtifacts {
		if a.Phase != run.Phase {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, a.At)
		if err != nil || at.Before(start) || at.After(end) || a.Node != node || seen[a.Role] ||
			(a.Attempt != w.Attempt && !(a.Role == "raw-session" && a.Attempt == "")) {
			return false
		}
		seen[a.Role] = true
		switch a.Role {
		case "raw-session":
			if a.Kind != raw.DocKind || a.Scope != raw.DocScope || a.Name != raw.DocName || a.At != raw.CapturedAt {
				return false
			}
		case "session":
			var receipt struct {
				SessionID, Status, Decision, Attempt string
				Delivery, Verification, WriteSet     json.RawMessage
			}
			if a.Kind != schemelib.ArtifactKindAgentSessionReceipt || json.Unmarshal([]byte(a.Summary), &receipt) != nil ||
				receipt.Attempt != w.Attempt || receipt.SessionID != w.Session || receipt.Status != "failed" ||
				receipt.Decision != "blocked" || len(receipt.Delivery)+len(receipt.Verification)+len(receipt.WriteSet) != 0 {
				return false
			}
		case "report", "error":
			if a.Kind != schemelib.ArtifactKindAgentReport || strings.TrimSpace(a.Summary) == "" {
				return false
			}
		default:
			return false
		}
	}
	return len(seen) == 4
}
