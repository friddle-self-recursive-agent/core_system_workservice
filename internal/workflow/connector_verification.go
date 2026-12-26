package workflow

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
)

// ConnectorVerification is a machine receipt from a configured verification CLI.
// It never comes from the model's summary or the text of an approval.
type ConnectorVerification struct {
	NotRun      []string         `json:"notRun,omitempty"`
	InputDigest string           `json:"inputDigest,omitempty"`
	Proofs      []delivery.Proof `json:"proofs,omitempty"`
	Run         int64            `json:"run"`
	Plan        string           `json:"plan"`
	Revision    string           `json:"revision"`
	Checks      []ConnectorCheck `json:"checks"`
}

// ConnectorCheck is one machine-verified criterion. Evidence and Screenshots
// are optional human-readable additions; old verifiers that only send the
// evidence digest remain valid.
type ConnectorCheck struct {
	ID             string   `json:"id"`
	Passed         bool     `json:"passed"`
	EvidenceSHA256 string   `json:"evidenceSha256"`
	Evidence       string   `json:"evidence,omitempty"`
	Screenshots    []string `json:"screenshots,omitempty"`
}

var (
	evidenceHash = regexp.MustCompile("^[a-f0-9]{64}$")
	checkName    = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$")
)

func cleanCheckEvidence(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", nil
	}
	if len([]rune(text)) > 4000 || strings.ContainsRune(text, 0) {
		return "", fmt.Errorf("invalid verification evidence text")
	}
	return text, nil
}

func cleanCheckScreenshots(items []string) ([]string, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if len(items) > 12 {
		return nil, fmt.Errorf("too many verification screenshots")
	}
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, raw := range items {
		ref := strings.TrimSpace(raw)
		if ref == "" || seen[ref] {
			continue
		}
		if len(ref) > 2048 || strings.ContainsAny(ref, "\r\n\x00") {
			return nil, fmt.Errorf("invalid verification screenshot reference")
		}
		if !strings.HasPrefix(ref, "https://") && !strings.HasPrefix(ref, "http://") &&
			!strings.HasPrefix(ref, "/") && !strings.HasPrefix(ref, "file://") {
			return nil, fmt.Errorf("unsupported verification screenshot reference")
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out, nil
}

// Require every configured check, a pinned artifact, and the current system plan.
// No generic command evaluation or substitution for an existing Verifying gate.
func (r *RunLog) RecordConnectorVerification(start RunRecord, node NodeView, proof *ConnectorVerification, required string) error {
	return r.recordConnectorChecks(start, node, proof, required, false)
}

// Only a completed remote verifier may report an explicit rejection. Missing
// booleans are not false evidence, and this path can never attest success.
func (r *RunLog) RecordConnectorRejection(start RunRecord, node NodeView, raw json.RawMessage, required string) error {
	var envelope struct {
		Status, Decision, Model string
		Verification            json.RawMessage
	}
	var fields struct{ Checks []struct{ Passed *bool } }
	var proof ConnectorVerification
	if !start.HasReviewedInputs() || json.Unmarshal(raw, &envelope) != nil || envelope.Status != "completed" || envelope.Decision != "blocked" || envelope.Model != "" ||
		json.Unmarshal(envelope.Verification, &proof) != nil || json.Unmarshal(envelope.Verification, &fields) != nil {
		return fmt.Errorf("missing rejection receipt")
	}
	for _, c := range fields.Checks {
		if c.Passed == nil {
			return fmt.Errorf("missing check outcome")
		}
	}
	return r.recordConnectorChecks(start, node, &proof, required, true)
}

func (r *RunLog) recordConnectorChecks(start RunRecord, node NodeView, proof *ConnectorVerification, required string, reject bool) error {
	planPrefix := "ChangePlan/" + start.WorkflowScope + "/"
	if start.HasReviewedInputs() {
		// A reviewed plan can explicitly bind a global workflow.
		planPrefix = "ChangePlan/"
	}
	if r == nil || proof == nil || start.Run <= 0 || start.Run != proof.Run || start.Involved != proof.Plan || start.WorkflowScope == "" || !strings.HasPrefix(proof.Plan, planPrefix) || !evidenceHash.MatchString(proof.Revision) || len(proof.Checks) == 0 || len(proof.Checks) > 128 {
		return fmt.Errorf("missing or mismatched verification receipt")
	}
	seen := map[string]bool{}
	v := VerifyVerdict{OK: true, AuditID: proof.Revision, Note: "checked release artifact"}
	for _, c := range proof.Checks {
		if !checkName.MatchString(c.ID) || seen[c.ID] || (!reject && !c.Passed) || !evidenceHash.MatchString(c.EvidenceSHA256) {
			return fmt.Errorf("invalid or failed verification evidence")
		}
		evidence, err := cleanCheckEvidence(c.Evidence)
		if err != nil {
			return err
		}
		screenshots, err := cleanCheckScreenshots(c.Screenshots)
		if err != nil {
			return err
		}
		seen[c.ID] = true
		severity := "pass"
		if c.Passed {
			v.PassChecks++
		} else {
			severity = "error"
			v.ErrorFindings++
		}
		v.Findings = append(v.Findings, VerifyFinding{
			Rule: c.ID, Severity: severity, Message: "evidence sha256=" + c.EvidenceSHA256,
			Evidence: evidence, Screenshots: screenshots,
		})
	}
	if reject {
		if v.ErrorFindings == 0 {
			return fmt.Errorf("missing failed check")
		}
		v.OK = false
		v.Note = "remote verification rejected"
		v.RejectedAttempt = AttemptID(start)
	}
	if a := start.Delivery; a != nil {
		if a.Stage != "verification" || proof.InputDigest != a.Digest {
			return fmt.Errorf("验收回执与派发输入不符")
		}
		// For rejection, check the proof structure and ownership only. The
		// rejected verdict is always negative, even with complete coverage.
		if err := a.Verify(proof.Proofs, seen); err != nil {
			return err
		}
		v.InputDigest = a.Digest
		v.Proofs = proof.Proofs
	}
	// A rejected gate can stop before a later side effect (for example a
	// commit). Such steps are not evidence and never count as passed.
	if len(proof.NotRun) > 0 {
		if !reject || start.Delivery != nil {
			return fmt.Errorf("incomplete verification")
		}
		allowed := map[string]bool{}
		for _, key := range strings.Split(required, ",") {
			allowed[strings.TrimSpace(key)] = true
		}
		failedRequired := false
		for _, f := range v.Findings {
			if f.Severity == "error" && allowed[f.Rule] {
				failedRequired = true
			}
		}
		if !failedRequired {
			return fmt.Errorf("no required gate rejected")
		}
		for _, key := range proof.NotRun {
			if seen[key] || !allowed[key] || !checkName.MatchString(key) {
				return fmt.Errorf("invalid unexecuted check")
			}
			seen[key] = true
			v.Findings = append(v.Findings, VerifyFinding{Rule: key, Severity: "skipped", Message: "未执行"})
		}
	}
	for _, id := range strings.Split(required, ",") {
		if start.Delivery != nil && required == "" {
			break
		}
		if !seen[strings.TrimSpace(id)] {
			return fmt.Errorf("required check absent")
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.indexOfRunLocked(start.Run)
	if i < 0 {
		return fmt.Errorf("verification run not found")
	}
	run := &r.ring[i]
	sameAttempt := LastSuspendedAt(*run).Equal(LastSuspendedAt(start))
	if start.HasReviewedInputs() {
		sameAttempt = AttemptID(start) != "" && AttemptID(start) == AttemptID(*run)
	}
	if run.Involved != start.Involved || run.WorkflowScope != start.WorkflowScope || run.Status != RunSuspended || run.SuspendWhy != SuspendAgentCLI || run.Phase != node.Phase || !sameAttempt || run.Verify != nil {
		return fmt.Errorf("verification no longer current")
	}
	actual, ok := agentCLINodeOf(run.Nodes, run.Phase)
	if !ok || actual.Name != node.Name || actual.Op != node.Op || actual.Connector != node.Connector || actual.AgentWorkRef != node.AgentWorkRef || actual.AgentWorkRef == "" || actual.SchemeVersions["ConnectorOps/global/"+node.Connector] <= 0 {
		return fmt.Errorf("verification node mismatch")
	}
	for _, p := range run.Phases {
		if p == string(Verifying) {
			return fmt.Errorf("use the configured verification gate")
		}
	}
	if reject && !RecoveryReady(*run) {
		return fmt.Errorf("verification worker has not safely exited")
	}
	run.Verify = &v
	if r.opts.Store != nil {
		persistAppend("connector verification", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return nil
}
