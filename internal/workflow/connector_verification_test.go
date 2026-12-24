package workflow

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
)

func TestConnectorVerification(t *testing.T) {
	node := NodeView{Unit: "agent", Phase: "Checking", Name: "test", Provider: ProviderOpenAICLI, Op: "verify", Connector: "worker", AgentWorkRef: "WorkScheme/sample/check", SchemeVersions: map[string]int64{"ConnectorOps/global/worker": 1}}
	record := RunRecord{Run: 22, Involved: "ChangePlan/sample/first", WorkflowScope: "sample", Nodes: []NodeView{node}, Status: RunSuspended, Phase: "Checking", SuspendWhy: SuspendAgentCLI}
	r := &RunLog{ring: []RunRecord{record}}
	var p ConnectorVerification
	if err := json.Unmarshal([]byte(`{"run":22,"plan":"ChangePlan/sample/first","revision":"`+strings.Repeat("a", 64)+`","checks":[{"id":"tests","passed":true,"evidenceSha256":"`+strings.Repeat("b", 64)+`"}]}`), &p); err != nil {
		t.Fatal(err)
	}
	reject := func() {
		t.Helper()
		if r.RecordConnectorVerification(record, node, &p, "tests") == nil || r.ring[0].Verify != nil {
			t.Fatal("unexpected acceptance")
		}
	}
	p.Run++
	reject()
	p.Run--
	p.Plan += "x"
	reject()
	p.Plan = record.Involved
	p.Checks[0].Passed = false
	reject()
	p.Checks[0].Passed = true
	p.Checks = append(p.Checks, p.Checks[0])
	reject()
	p.Checks = p.Checks[:1]
	r.ring[0].Phases = []string{"Verifying"}
	reject()
	r.ring[0].Phases = nil
	r.ring[0].Status = RunFailed
	reject()
	r.ring[0].Status = RunSuspended
	if r.RecordConnectorVerification(record, node, &p, "tests,missing") == nil {
		t.Fatal("missing check")
	}
	if err := r.RecordConnectorVerification(record, node, &p, "tests"); err != nil || r.ring[0].Verify.PassChecks != 1 {
		t.Fatal(err)
	}
	if r.RecordConnectorVerification(record, node, &p, "tests") == nil {
		t.Fatal("replayed receipt")
	}
}

func TestDeliveryVerificationRequiresMatchingPlanSlice(t *testing.T) {
	node := NodeView{Unit: "agent", Phase: "Verify", Name: "check", Provider: ProviderOpenAICLI, Op: "verify", Connector: "worker", AgentWorkRef: "WorkScheme/test/verify", SchemeVersions: map[string]int64{"ConnectorOps/global/worker": 1}}
	a := &delivery.Assignment{Stage: "verification", Digest: "snapshot", Unit: delivery.Unit{Name: "buyer"}, Acceptance: map[string]delivery.Criterion{"buy": {Owner: "buyer", Level: "contract", Evidence: []string{"balance"}}}}
	run := RunRecord{Run: 7, Phase: node.Phase, WorkflowScope: "global", SuspendWhy: SuspendAgentCLI, Status: RunSuspended, Involved: "ChangePlan/store/approved", Nodes: []NodeView{node}, Delivery: a}
	run.History = []HistoryRow{{To: node.Phase, On: EdgeAgentCLISpawn, At: "2026-01-10T00:00:00Z"}}
	var proof ConnectorVerification
	err := json.Unmarshal([]byte(`{"run":7,"plan":"ChangePlan/store/approved","revision":"`+strings.Repeat("a", 64)+`","checks":[{"id":"balance","passed":true,"evidenceSha256":"`+strings.Repeat("b", 64)+`"}]}`), &proof)
	if err != nil {
		t.Fatal(err)
	}
	proof.InputDigest = a.Digest
	proof.Proofs = []delivery.Proof{{Criterion: "buy", Owner: "seller", Level: "contract", Checks: []string{"balance"}}}
	log := &RunLog{ring: []RunRecord{run}}
	if err := log.RecordConnectorVerification(run, node, &proof, ""); err == nil {
		t.Fatal("foreign owner passed")
	}
	proof.Proofs[0].Owner = "buyer"
	stale := run
	stale.History = []HistoryRow{{To: node.Phase, On: EdgeAgentCLISpawn, At: "2026-01-09T00:00:00Z"}}
	if log.RecordConnectorVerification(stale, node, &proof, "") == nil {
		t.Fatal("receipt from the preceding attempt passed")
	}
	log.ring[0].History = append(log.ring[0].History, HistoryRow{To: node.Phase, On: "agentcli-transcript", At: "2026-01-10T00:00:01Z"})
	if err := log.RecordConnectorVerification(run, node, &proof, ""); err != nil {
		t.Fatal(err)
	}
	v := runFromRow(runToRow(log.ring[0])).Verify
	if v.InputDigest != a.Digest || len(v.Proofs) != 1 || v.Proofs[0].Owner != "buyer" {
		t.Fatal(v)
	}
}

func TestDesignLoopRemoteRejection(t *testing.T) {
	node := NodeView{Unit: "agent", Phase: "Checking", Name: "check", Provider: ProviderOpenAICLI, Op: "verify", Connector: "worker", AgentWorkRef: "WorkScheme/app/check", SchemeVersions: map[string]int64{"ConnectorOps/global/worker": 2}}
	at := "2026-12-10T00:00:00Z"
	run := RunRecord{Run: 8, Involved: "ChangePlan/app/approved", WorkflowScope: "app", Status: RunSuspended, SuspendWhy: SuspendAgentCLI, Phase: node.Phase, Nodes: []NodeView{node}, PlanInputs: &delivery.Bindings{}, History: []HistoryRow{{To: node.Phase, On: EdgeAgentCLISpawn, At: at}}}
	run.Worker = &WorkerReport{Run: 8, Plan: run.Involved, Node: node.Name, Session: "worker", Attempt: at, Process: "exited", WorkspaceLock: "held"}
	raw := `{"status":"completed","decision":"blocked","attempt":"` + at + `","sessionId":"worker","verification":{"run":8,"plan":"ChangePlan/app/approved","revision":"` + strings.Repeat("f", 64) + `","checks":[{"id":"login","passed":false,"evidenceSha256":"` + strings.Repeat("a", 64) + `"}]}}`
	run.NodeArtifacts = []NodeArtifact{{Node: node.Name, Phase: node.Phase, Kind: "AgentSessionReceipt", Summary: raw}}
	log := &RunLog{ring: []RunRecord{run}}
	reject := func(value string) {
		t.Helper()
		if err := log.RecordConnectorRejection(run, node, []byte(value), "login"); err == nil || log.ring[0].Verify != nil {
			t.Fatal("unsafe receipt accepted")
		}
	}
	reject(raw)
	run.Worker.WorkspaceLock = "released"
	for _, pair := range [][2]string{{"false", "true"}, {`"passed":false,`, ""}, {"blocked", "advance"}, {"approved", "old"}, {"login", "other"}} {
		reject(strings.Replace(raw, pair[0], pair[1], 1))
	}
	partial := strings.Replace(raw, `"checks":`, `"notRun":["commit"],"checks":`, 1)
	reject(partial)
	copyLog := &RunLog{ring: []RunRecord{run}}
	if err := copyLog.RecordConnectorRejection(run, node, []byte(partial), "login,commit"); err != nil {
		t.Fatal(err)
	}
	if v := copyLog.ring[0].Verify; v.OK || v.PassChecks != 0 || v.Findings[1].Severity != "skipped" {
		t.Fatal(v)
	}
	if err := log.RecordConnectorRejection(run, node, []byte(raw), "login"); err != nil {
		t.Fatal(err)
	}
	v := runFromRow(runToRow(log.ring[0])).Verify
	if v == nil || v.OK || v.RejectedAttempt != at || v.ErrorFindings != 1 || v.PassChecks != 0 || v.Findings[0].Rule != "login" {
		t.Fatal(v)
	}
}
