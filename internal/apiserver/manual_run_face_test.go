// manual_run_face_test.go —— 人工触发 workflow run 路由验收（POST /v1/workflows/{name}/runs）。
package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type fakeManualRun struct {
	rec   workflow.TriggerRecord
	bind  workflow.ExecutorBinding
	calls int
	out   workflow.StartOutcome
}

func (f *fakeManualRun) StartRunOutcome(rec workflow.TriggerRecord, b workflow.ExecutorBinding) workflow.StartOutcome {
	f.rec, f.bind, f.calls = rec, b, f.calls+1
	return f.out
}

// fakeWriteApplier 写面门控替身（只证明 --allow-apply 开；路由本身不写文档）。
type fakeWriteApplier struct{}

func (fakeWriteApplier) Apply(context.Context, *repository.Object, apply.Options) (*apply.Result, error) {
	return &apply.Result{}, nil
}
func (fakeWriteApplier) ApplyDraft(context.Context, string, string, string, apply.Options) (*apply.Result, error) {
	return &apply.Result{}, nil
}

func manualRunServer(t *testing.T, write bool, opts ...Option) (*httptest.Server, *fakeManualRun) {
	t.Helper()
	sch := testSchemeRaw(t, wfFaceFixture)
	repo, err := repository.NewGit(t.TempDir(), sch, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	obj := repository.Object{Kind: "Workflow", Name: "daily-page-audit", Scope: "global",
		Content: []byte(wfObjectYaml("daily-page-audit", "global", nil, []string{"Idle", "Analyzing", "Reporting"}, ""))}
	if _, _, err := repo.Write(context.Background(), &obj, "seed", ""); err != nil {
		t.Fatalf("seed: %v", err)
	}
	var ap Applier
	if write {
		ap = fakeWriteApplier{}
	}
	face := &fakeManualRun{out: workflow.StartOutcome{Accepted: true, RunID: 77}}
	all := append([]Option{WithManualRun(face)}, opts...)
	ts := httptest.NewServer(New(sch, repo, ap, nil, fakeTriggers{}, nil, nil, nil, nil, all...))
	return ts, face
}

func postManualRun(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(url, "application/json", bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestManualRunAccepted(t *testing.T) {
	ts, face := manualRunServer(t, true)
	defer ts.Close()
	code, body := postManualRun(t, ts.URL+"/v1/workflows/daily-page-audit/runs", `{"reason":"验收一次"}`)
	if code != http.StatusAccepted {
		t.Fatalf("应 202，得 %d %v", code, body)
	}
	if body["run"].(float64) != 77 || body["accepted"] != true {
		t.Fatalf("回执不对: %v", body)
	}
	if face.calls != 1 {
		t.Fatalf("应调用 1 次，得 %d", face.calls)
	}
	if face.bind.Executor != workflow.ExecWorkflow || face.bind.Target != "daily-page-audit" {
		t.Fatalf("执行绑定不对: %+v", face.bind)
	}
	if face.rec.Route != "workflows/daily-page-audit" || face.rec.Source != "manual" ||
		face.rec.Involved != "Workflow/global/daily-page-audit" {
		t.Fatalf("触发记录词形不对: %+v", face.rec)
	}
	if face.rec.DedupKey == "" {
		t.Fatal("缺 dedupKey（重放锚）")
	}
}

func TestManualRunReadOnly405(t *testing.T) {
	ts, face := manualRunServer(t, false)
	defer ts.Close()
	code, body := postManualRun(t, ts.URL+"/v1/workflows/daily-page-audit/runs", "")
	if code != http.StatusMethodNotAllowed {
		t.Fatalf("只读部署应 405，得 %d %v", code, body)
	}
	if face.calls != 0 {
		t.Fatal("只读部署不应调用执行面")
	}
}

func TestManualRunPermissionDenied(t *testing.T) {
	ts, face := manualRunServer(t, true, WithPerm(&permission.System{}))
	defer ts.Close()
	code, body := postManualRun(t, ts.URL+"/v1/workflows/daily-page-audit/runs", "")
	if code != http.StatusForbidden {
		t.Fatalf("匿名主体应 403，得 %d %v", code, body)
	}
	if face.calls != 0 {
		t.Fatal("权限拒绝不应调用执行面")
	}
}

func TestManualRunBadBody400(t *testing.T) {
	ts, face := manualRunServer(t, true)
	defer ts.Close()
	code, body := postManualRun(t, ts.URL+"/v1/workflows/daily-page-audit/runs", `{broken`)
	if code != http.StatusBadRequest {
		t.Fatalf("坏载荷应 400，得 %d %v", code, body)
	}
	if face.calls != 0 {
		t.Fatal("坏载荷不应启动 run")
	}
}

func TestManualRunRejectedGate(t *testing.T) {
	ts, face := manualRunServer(t, true)
	defer ts.Close()
	face.out = workflow.StartOutcome{Accepted: false, Reason: workflow.StartReasonCooldown}
	code, body := postManualRun(t, ts.URL+"/v1/workflows/daily-page-audit/runs", "")
	if code != http.StatusConflict {
		t.Fatalf("闸拒绝应 409，得 %d %v", code, body)
	}
	if body["reason"] != workflow.StartReasonCooldown {
		t.Fatalf("应回可归因跳过原因: %v", body)
	}
}

func TestManualRunUnknownWorkflow404(t *testing.T) {
	ts, face := manualRunServer(t, true)
	defer ts.Close()
	code, body := postManualRun(t, ts.URL+"/v1/workflows/no-such-wf/runs", "")
	if code != http.StatusNotFound {
		t.Fatalf("未在册 workflow 应 404，得 %d %v", code, body)
	}
	if face.calls != 0 {
		t.Fatal("未在册不应调用执行面")
	}
}

func TestManualRunReplayUsesStoredFailureInputs(t *testing.T) {
	store := &runtimestore.MemoryStore{}
	base := runtimestore.RunRow{
		Run: 9, Workflow: "daily-page-audit", Status: workflow.RunFailed,
		Type: "TimerTick", Involved: "Task/global/check", Owner: "global",
	}
	if err := store.AppendRun(base); err != nil {
		t.Fatal(err)
	}
	base.Run, base.Status = 10, workflow.RunRunning
	if err := store.AppendRun(base); err != nil {
		t.Fatal(err)
	}
	ts, face := manualRunServer(t, true, WithRunRecordStore(store))
	defer ts.Close()
	url := ts.URL + "/v1/workflows/daily-page-audit/runs"
	code, body := postManualRun(t, url, `{"replayRun":9}`)
	if code != http.StatusAccepted || body["replayRun"] != float64(9) {
		t.Fatalf("replay not accepted: %d %v", code, body)
	}
	if face.rec.Type != "TimerTick" || face.rec.Involved != "Task/global/check" ||
		face.rec.DedupKey != "replay:daily-page-audit:9" || face.rec.ReplayOf != 9 ||
		face.rec.Source != "manual" {
		t.Fatalf("lost replay origin or trigger inputs: %+v", face.rec)
	}
	if code, _ := postManualRun(t, url, `{"replayRun":10}`); code != http.StatusConflict {
		t.Fatalf("active run not rejected: %d", code)
	}
	if code, _ := postManualRun(t, url, `{"replayRun":9,"involved":"Repository/global/other"}`); code != http.StatusBadRequest {
		t.Fatalf("caller-supplied override not rejected: %d", code)
	}
	if face.calls != 1 {
		t.Fatalf("unexpected calls after invalid replays: %d", face.calls)
	}
}

func TestWorkflowRecoveryEvidenceIsSparse(t *testing.T) {
	item := map[string]any{}
	projectRecoveryEvidence(item, runtimestore.RunRow{
		Status: workflow.RunSuspended, Phase: "Paused",
		HistoryJSON: `[{"on":"escalate-pause","to":"Paused","at":"2026-12-10T02:02:02Z","note":"operator check"}]`,
	})
	if item["suspendedAt"] != "2026-12-10T02:02:02Z" || item["suspendDetail"] != "operator check" || len(item) != 2 {
		t.Fatalf("unexpected suspension evidence: %v", item)
	}
	clear(item)
	projectRecoveryEvidence(item, runtimestore.RunRow{
		Status:      workflow.RunFailed,
		HistoryJSON: `[{"on":"ApprovalRejected","to":"Failed","note":"declined"}]`,
	})
	if item["failureEdge"] != "ApprovalRejected" || item["failureReason"] != "declined" || len(item) != 2 {
		t.Fatalf("unexpected failure evidence: %v", item)
	}
}
