// patrolauto_engine_test.go —— 巡检作业编排测试：草稿缺省零事件/48h 去重/单轮上限/
// 真发回执才发 GhIssueEvent 同通路/ops 通道 payload/失败不记账。
package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
)

// stubSink 可控回执口（测试用；Number=0 视为草稿，不触发事件）。
type stubSink struct {
	ref IssueRef
	err error
	got []IssueDraft
}

func (s *stubSink) CreateIssue(_ context.Context, d IssueDraft) (IssueRef, error) {
	s.got = append(s.got, d)
	if s.err != nil {
		return IssueRef{}, s.err
	}
	r := s.ref
	r.Signature = d.Signature
	return r, nil
}

func autoAuditEngine(t *testing.T, sink IssueSink, opts AuditOptions) (*Engine, <-chan eventbus.Event, func()) {
	t.Helper()
	s, err := NewSeenStore(filepath.Join(t.TempDir(), "seen.json"))
	if err != nil {
		t.Fatal(err)
	}
	bus := eventbus.NewBus(&eventbus.Options{})
	ch, cancel := bus.Subscribe("")
	return &Engine{Opts: opts, Seen: s, Sink: sink, Bus: bus}, ch, cancel
}

// TestAutoAuditEngineDraftOnlyNoEvents 缺省草稿口：产草稿但零批次事件（无真实 issue 号不编造事件）。
func TestAutoAuditEngineDraftOnlyNoEvents(t *testing.T) {
	eng, ch, cancel := autoAuditEngine(t, &DraftOnlySink{}, AuditOptions{PublishEvents: true, MaxPerRound: 10})
	defer cancel()
	at := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	res := eng.Round(context.Background(), autoAuditFixtureSnapshot(at))
	if res.Submitted != 4 || res.Candidates != 4 {
		t.Fatalf("首轮应提交 4 条：%+v", res)
	}
	if res.Events != 0 {
		t.Errorf("草稿回执不得发批次事件，实际 %d", res.Events)
	}
	select {
	case ev := <-ch:
		t.Errorf("草稿路径不得产事件，收到 %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
	// 同快照次轮：48h 内同签名全跳过，草稿口零新增。
	res2 := eng.Round(context.Background(), autoAuditFixtureSnapshot(at.Add(time.Hour)))
	if res2.Submitted != 0 || res2.Skipped != 4 {
		t.Errorf("48h 去重应全跳过：%+v", res2)
	}
}

// TestAutoAuditEngineCapsPerRound 单轮上限可配，超限留下轮（seen 未记账）。
func TestAutoAuditEngineCapsPerRound(t *testing.T) {
	sink := &DraftOnlySink{}
	eng, _, cancel := autoAuditEngine(t, sink, AuditOptions{MaxPerRound: 2})
	defer cancel()
	at := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	res := eng.Round(context.Background(), autoAuditFixtureSnapshot(at))
	if res.Submitted != 2 || res.Skipped != 2 {
		t.Fatalf("上限=2 应提交 2 跳过 2：%+v", res)
	}
	if len(sink.Snapshot()) != 2 {
		t.Fatalf("草稿口应只记 2 条，实际 %d", len(sink.Snapshot()))
	}
	// 下轮同快照：前 2 条 seen 跳过，余下 2 条补提（签名序稳定）。
	res2 := eng.Round(context.Background(), autoAuditFixtureSnapshot(at.Add(time.Minute)))
	if res2.Submitted != 2 || res2.Skipped != 2 {
		t.Fatalf("次轮应补提余下 2 条：%+v", res2)
	}
}

// TestAutoAuditEnginePublishesBatchEvent 真发回执 + PublishEvents=on → GhIssueEvent 同通路。
func TestAutoAuditEnginePublishesBatchEvent(t *testing.T) {
	eng, ch, cancel := autoAuditEngine(t, &stubSink{ref: IssueRef{Number: 42, URL: "https://github.com/x/y/issues/42"}},
		AuditOptions{PublishEvents: true, Owner: "org", Repo: "repo", MaxPerRound: 1})
	defer cancel()
	snap := AuditSnapshot{At: time.Now(), Runs: []RunSample{
		{Run: 1, Workflow: "wf", Status: "failed"},
		{Run: 2, Workflow: "wf", Status: "failed"},
	}}
	res := eng.Round(context.Background(), snap)
	if res.Submitted != 1 || res.Events != 1 {
		t.Fatalf("应提交 1 发事件 1：%+v", res)
	}
	select {
	case ev := <-ch:
		if ev.Type != AutoAuditEventType {
			t.Errorf("事件类型=%s 期望 %s", ev.Type, AutoAuditEventType)
		}
		if ev.DedupKey != "gh-issue:repo:42" {
			t.Errorf("dedup=%s 期望 gh-issue:repo:42（同 gh-watch 通路）", ev.DedupKey)
		}
		if ev.Involved != "Repository/global/repo#42" {
			t.Errorf("involved=%s", ev.Involved)
		}
		if ev.Source != AutoAuditEventSource || ev.Level != "info" {
			t.Errorf("source/level=%s/%s", ev.Source, ev.Level)
		}
	case <-time.After(time.Second):
		t.Fatal("未收到孵化批次事件")
	}
}

// TestAutoAuditEnginePublishOff 真发回执但 PublishEvents=off → 零事件（防误触发显式闸）。
func TestAutoAuditEnginePublishOff(t *testing.T) {
	eng, ch, cancel := autoAuditEngine(t, &stubSink{ref: IssueRef{Number: 7}}, AuditOptions{})
	defer cancel()
	snap := AuditSnapshot{At: time.Now(), Runs: []RunSample{
		{Run: 1, Workflow: "wf", Status: "failed"},
		{Run: 2, Workflow: "wf", Status: "failed"},
	}}
	if res := eng.Round(context.Background(), snap); res.Events != 0 {
		t.Errorf("PublishEvents 关断应零事件：%+v", res)
	}
	select {
	case ev := <-ch:
		t.Errorf("关断面不得产事件，收到 %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

// TestAutoAuditEngineFailureNotMarkedSeen 提 issue 失败不记账：下一拍重试（失败≠去重成功）。
func TestAutoAuditEngineFailureNotMarkedSeen(t *testing.T) {
	sink := &stubSink{err: errors.New("gh 不可用")}
	eng, _, cancel := autoAuditEngine(t, sink, AuditOptions{})
	defer cancel()
	snap := AuditSnapshot{At: time.Now(), Runs: []RunSample{
		{Run: 1, Workflow: "wf", Status: "failed"},
		{Run: 2, Workflow: "wf", Status: "failed"},
	}}
	res := eng.Round(context.Background(), snap)
	if res.Submitted != 0 || len(res.Errors) != 1 {
		t.Fatalf("失败应显式记错：%+v", res)
	}
	sink.err = nil
	res2 := eng.Round(context.Background(), snap)
	if res2.Submitted != 1 {
		t.Fatalf("失败不记账，下一拍应重试提交：%+v", res2)
	}
}

// fakeOpsConnector 假 gh 连接器（只记录 op/payload；零 HTTP/零 GitHub 写入）。
type fakeOpsConnector struct {
	op      string
	payload []byte
	res     []byte
	err     error
}

func (f *fakeOpsConnector) Type() string                { return "connectops-gh" }
func (f *fakeOpsConnector) Version() string             { return "test" }
func (f *fakeOpsConnector) Ops() []string               { return []string{"issue-create", "issue-list"} }
func (f *fakeOpsConnector) Probe(context.Context) error { return nil }
func (f *fakeOpsConnector) Invoke(_ context.Context, op string, p []byte) ([]byte, error) {
	f.op, f.payload = op, append([]byte{}, p...)
	return f.res, f.err
}

// TestAutoAuditOpsIssueSinkPayload 真发口经既有 gh ops 通道 issue-create：payload 字段正确、
// op 正确、回执无号显式报错（不伪造批次事件锚）。全程假连接器零本地 HTTP。
func TestAutoAuditOpsIssueSinkPayload(t *testing.T) {
	fake := &fakeOpsConnector{res: []byte(`{"number":99,"html_url":"http://x/99"}`)}
	sink := &OpsIssueSink{Connector: connectors.OpsConnector(fake)}
	d := IssueDraft{Owner: "o", Repo: "r", Title: AutoAuditPrefix + " t", Body: "b",
		Labels: []string{AutoAuditLabel}, Signature: "sig"}
	ref, err := sink.CreateIssue(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if fake.op != "issue-create" || ref.Number != 99 || ref.URL != "http://x/99" {
		t.Fatalf("op/ref=%s/%+v", fake.op, ref)
	}
	var payload map[string]any
	if err := json.Unmarshal(fake.payload, &payload); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{"owner": "o", "repo": "r", "title": d.Title, "body": "b"} {
		if payload[k] != want {
			t.Errorf("payload[%s]=%v 期望 %v", k, payload[k], want)
		}
	}
	if _, ok := payload["labels"].([]any); !ok {
		t.Errorf("labels 字段形状异常：%v", payload["labels"])
	}
	if strings.Contains(string(fake.payload), "http://") {
		t.Errorf("payload 不得含真实 URL 副作用：%s", fake.payload)
	}
	// 无号回执显式失败。
	fake2 := &fakeOpsConnector{res: []byte(`{}`)}
	sink2 := &OpsIssueSink{Connector: connectors.OpsConnector(fake2)}
	if _, err := sink2.CreateIssue(context.Background(), d); err == nil {
		t.Fatal("回执无 issue number 应显式报错")
	}
	// 连接器缺席显式失败。
	if _, err := (&OpsIssueSink{}).CreateIssue(context.Background(), d); err == nil {
		t.Fatal("连接器缺席应显式失败")
	}
}
