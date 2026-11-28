// stale_reap_face_test.go —— 僵尸 run 批量回收写面验收（issue #33）：
// 写面关断=405 / fail 参数透传（慎重默认只读报告）/ 逐 Applied 行走同一 Publisher 发 NeedsHuman
// / 发布失败如实列 eventsFailed 且不翻转回收报告 / 旧投影面无能力=405。
package apiserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// reapFakeRun 满足 RunFace+RunReaperFace 的测试替身（返回固定报告并记录调用参数）。
type reapFakeRun struct {
	report    workflow.StaleReapReport
	gotFail   bool
	gotLookup bool
	calls     int
}

func (f *reapFakeRun) State() workflow.RunState { return workflow.RunState{} }

func (f *reapFakeRun) ReapStale(now time.Time, lookup workflow.StaleApprovalLookup, th workflow.StaleThresholds, fail bool) workflow.StaleReapReport {
	f.calls++
	f.gotFail = fail
	f.gotLookup = lookup != nil
	rep := f.report // 真实现：fail=false 只读报告（Applied 全 false、Failed 0）
	if !fail {
		rep.Failed, rep.NeedHuman = 0, 0
		rep.Decisions = append([]workflow.StaleDecision(nil), f.report.Decisions...)
		for i := range rep.Decisions {
			rep.Decisions[i].Applied = false
		}
	}
	return rep
}

// reapFakePub 记录发布请求的 PublisherFace 替身。
type reapFakePub struct {
	reqs []eventpub.Request
	err  error
}

func (p *reapFakePub) Publish(req eventpub.Request, sub *permission.Subject) (*eventbus.Event, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.reqs = append(p.reqs, req)
	return &eventbus.Event{
		ID: "ev-" + strconv.Itoa(len(p.reqs)), Type: req.Type,
		Involved: req.Involved, DedupKey: req.DedupKey, At: time.Now(), Source: eventpub.SourceHuman,
	}, nil
}

func reapReport() workflow.StaleReapReport {
	return workflow.StaleReapReport{
		Scanned: 2, Failed: 1, NeedHuman: 1, Kept: 0,
		Decisions: []workflow.StaleDecision{
			{Run: 3, Workflow: "core-workflow", Involved: "Task/global/old", Action: workflow.StaleFail, Approval: workflow.ApprovalRejected, Applied: true, Reason: "rejected"},
			{Run: 9, Workflow: "core-workflow", Involved: "Proposal/global/old", Action: workflow.StaleNeedHuman, Approval: workflow.ApprovalNone, Applied: true, Reason: "no record"},
			{Run: 11, Workflow: "core-workflow", Involved: "Task/global/live", Action: workflow.StaleKeep, Applied: false},
		},
	}
}

// TestStaleReapWriteGate 写面未开启（publisher=nil）→ 405；未接线 RunReaperFace 的旧投影面 → 405。
func TestStaleReapWriteGate(t *testing.T) {
	noPub := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, &reapFakeRun{report: reapReport()}, nil, nil, nil))
	defer noPub.Close()
	r, _ := http.Post(noPub.URL+"/v1/workflows/runs/reap?fail=true", "application/json", nil)
	if r.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("写面关断应 405，得 %d", r.StatusCode)
	}
	r.Body.Close()

	fake := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, nil, nil, nil, &reapFakePub{}))
	defer fake.Close()
	r2, _ := http.Post(fake.URL+"/v1/workflows/runs/reap?fail=true", "application/json", nil)
	if r2.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("无批量能力旧面应 405，得 %d", r2.StatusCode)
	}
	r2.Body.Close()
}

// TestStaleReapBatchEvents fail=true 逐 Applied 行走发布链发 NeedsHuman（keep 行不发）；
// fail=false 只读报告不发布不落地（慎重面）。
func TestStaleReapBatchEvents(t *testing.T) {
	run := &reapFakeRun{report: reapReport()}
	pub := &reapFakePub{}
	ts := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, run, nil, nil, pub))
	defer ts.Close()

	r, err := http.Post(ts.URL+"/v1/workflows/runs/reap?fail=true", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("批量回收应 200，得 %d", r.StatusCode)
	}
	var body struct {
		Applied    bool     `json:"applied"`
		Scanned    int      `json:"scanned"`
		Failed     int      `json:"failed"`
		NeedHuman  int      `json:"needHuman"`
		Events     []string `json:"events"`
		FailedList []string `json:"eventsFailed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.Applied || body.Failed != 1 || body.NeedHuman != 1 || len(body.Events) != 2 {
		t.Fatalf("回执={%+v}（欲 applied failed=1 needHuman=1 events=2）", body)
	}
	if len(pub.reqs) != 2 {
		t.Fatalf("应发 2 条 NeedsHuman（keep 不发），得 %d：%+v", len(pub.reqs), pub.reqs)
	}
	for _, req := range pub.reqs {
		if req.Type != "NeedsHuman" || req.DedupKey == "" {
			t.Fatalf("事件应走 NeedsHuman+dedupKey：%+v", req)
		}
	}
	if !run.gotFail || !run.gotLookup {
		t.Fatalf("fail/lookup 未透传：fail=%v lookup=%v", run.gotFail, run.gotLookup)
	}

	// 只读复跑：fail 不落地、不发布。
	pub2 := &reapFakePub{}
	ts2 := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, &reapFakeRun{report: reapReport()}, nil, nil, pub2))
	defer ts2.Close()
	r2, err2 := http.Post(ts2.URL+"/v1/workflows/runs/reap", "application/json", nil)
	if err2 != nil {
		t.Fatal(err2)
	}
	defer r2.Body.Close()
	if r2.StatusCode != http.StatusOK || len(pub2.reqs) != 0 {
		t.Fatalf("只读报告不应发布事件：code=%d reqs=%d", r2.StatusCode, len(pub2.reqs))
	}
}

// TestStaleReapPublishFailureNonFatal 事件发布失败如实列 eventsFailed，不翻转回收报告。
func TestStaleReapPublishFailureNonFatal(t *testing.T) {
	pub := &reapFakePub{err: errors.New("bus down")}
	ts := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, &reapFakeRun{report: reapReport()}, nil, nil, pub))
	defer ts.Close()
	r, err := http.Post(ts.URL+"/v1/workflows/runs/reap?fail=true", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("发布失败不应翻转回收结果，得 %d", r.StatusCode)
	}
	var body struct {
		Failed     int      `json:"failed"`
		FailedList []string `json:"eventsFailed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Failed != 1 || len(body.FailedList) != 2 {
		t.Fatalf("应保留回收结果并列 2 条发布失败：%+v", body)
	}
}
