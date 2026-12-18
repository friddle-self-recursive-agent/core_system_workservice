package agentquestions

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func sampleRecord() *Record {
	return &Record{
		CallID: "call-1", Source: SourceSession, SessionID: "sc-1",
		Questions: []Question{
			{ID: "q1", Question: "用哪个分支？", Header: "确认", Options: []QuestionOption{{Label: "main", Description: "主干"}, {Label: "feat"}}},
			{ID: "q2", Question: "还要补测试吗？", MultiSelect: true, Options: []QuestionOption{{Label: "要"}, {Label: "不要"}}},
		},
		AskAt: 1,
	}
}

func TestPutGetPendingSettle(t *testing.T) {
	s := New("")
	rec := sampleRecord()
	if err := s.Put(rec); err != nil {
		t.Fatal(err)
	}
	if len(s.Pending(0)) != 1 {
		t.Fatal("pending before settle")
	}
	if _, err := s.Settle("call-1", []AnswerItem{{ID: "q1", Selected: []string{"main"}}}); err != nil {
		t.Fatal(err)
	}
	if len(s.Pending(0)) != 0 || len(s.Decided(0)) != 1 {
		t.Fatal("after settle")
	}
	// 二次作答=拒绝。
	if _, err := s.Settle("call-1", []AnswerItem{{ID: "q1", Selected: []string{"feat"}}}); err == nil {
		t.Fatal("double settle accepted")
	}
	// 缺席 callId。
	if _, err := s.Settle("nope", nil); err == nil {
		t.Fatal("missing settle accepted")
	}
}

func TestExpiryWindow(t *testing.T) {
	s := New("")
	rec := sampleRecord()
	rec.ExpiresAt = 10 // ms
	if err := s.Put(rec); err != nil {
		t.Fatal(err)
	}
	base := time.UnixMilli(0)
	s.SetNow(func() time.Time { return base })
	if _, err := s.Settle("call-1", []AnswerItem{{ID: "q1", Selected: []string{"main"}}}); err != nil {
		t.Fatal("answer inside window rejected", err)
	}
	// 重置账再测过期。
	s2 := New("")
	rec2 := sampleRecord()
	rec2.ExpiresAt = 10
	_ = s2.Put(rec2)
	at := time.UnixMilli(11)
	s2.SetNow(func() time.Time { return at })
	if len(s2.Pending(0)) != 0 || len(s2.Decided(0)) != 1 {
		t.Fatal("expired should leave pending and appear decided")
	}
	if _, err := s2.Settle("call-1", []AnswerItem{{ID: "q1", Selected: []string{"main"}}}); err == nil {
		t.Fatal("late answer accepted")
	}
}

func TestPersistenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.Put(sampleRecord()); err != nil {
		t.Fatal(err)
	}
	s2 := New(dir)
	if s2.Get("call-1") == nil || len(s2.Pending(0)) != 1 {
		t.Fatal("record lost across reopen")
	}
}

func TestValidate(t *testing.T) {
	rec := sampleRecord()
	if err := Validate(rec, nil); err == nil {
		t.Fatal("empty answers accepted")
	}
	if err := Validate(rec, []AnswerItem{{ID: "q1", Selected: []string{"main"}}}); err == nil {
		t.Fatal("partial answers accepted")
	}
	if err := Validate(rec, []AnswerItem{{ID: "q1"}, {ID: "q9"}}); err == nil {
		t.Fatal("unknown id accepted")
	}
	if err := Validate(rec, []AnswerItem{{ID: "q1"}, {ID: "q2"}}); err != nil {
		t.Fatal("valid batch rejected", err)
	}
}

func TestAnswerText(t *testing.T) {
	rec := sampleRecord()
	text := AnswerText(rec, []AnswerItem{
		{ID: "q1", Selected: []string{"main"}, Custom: "顺带跑 CI"},
		{ID: "q2", Selected: []string{"要"}},
	})
	for _, want := range []string{
		"[decision:answer_to_pending_question] call=call-1",
		"用哪个分支？（确认）", "选项：main / feat", "回答：main", "main=主干", "补充：顺带跑 CI",
		"选项：要 / 不要（多选）", "回答：要",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	// 跳过的题显式标未作答，不编默认选。
	text2 := AnswerText(rec, []AnswerItem{{ID: "q1", Selected: []string{"main"}}})
	if !strings.Contains(text2, "未作答——用户跳过") {
		t.Fatalf("missing skip marker in:\n%s", text2)
	}
	if strings.Contains(text2, "回答：（未作答——用户跳过，不得当默认选）\n   回答：") {
		t.Fatal("double render")
	}
}

func TestFormatOneUnknownQuestion(t *testing.T) {
	line := formatOne(nil, &AnswerItem{ID: "x", Selected: []string{"a"}})
	if !line.Missing {
		t.Fatal("unknown question should be missing")
	}
}

func TestWaitWakesOnSettle(t *testing.T) {
	s := New("")
	if err := s.Put(sampleRecord()); err != nil {
		t.Fatal(err)
	}
	done := make(chan *Record, 1)
	errCh := make(chan error, 1)
	go func() {
		rec, err := s.Wait(context.Background(), "call-1")
		if err != nil {
			errCh <- err
			return
		}
		done <- rec
	}()
	deadline := time.Now().Add(time.Second)
	for !s.HasWaiter("call-1") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !s.HasWaiter("call-1") {
		t.Fatal("waiter not registered")
	}
	if _, err := s.SettleBy("call-1", []AnswerItem{
		{ID: "q1", Selected: []string{"main"}},
		{ID: "q2", Selected: []string{"要"}},
	}, "user/global/alice"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errCh:
		t.Fatal(err)
	case rec := <-done:
		if rec.AnsweredBy != "user/global/alice" || !strings.Contains(rec.AnswerText, "回答：main") {
			t.Fatalf("unexpected settled rec: %+v", rec)
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not wake on settle")
	}
}

func TestFailedWritesRemainRetryable(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	rec := sampleRecord()
	s.dir = dir + "/missing"
	if err := os.WriteFile(s.dir, []byte("busy"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.Put(rec) == nil || s.Get(rec.CallID) != nil {
		t.Fatal("phantom question after failed registration")
	}
	bad := s.dir
	s.dir = dir
	if err := s.Put(rec); err != nil {
		t.Fatal(err)
	}
	waiter := make(chan *Record, 1)
	s.waiters[rec.CallID] = []chan *Record{waiter}
	s.dir = bad
	answers := []AnswerItem{{ID: "q1", Custom: "answer"}}
	if _, err := s.SettleBy(rec.CallID, answers, "editor"); err == nil || s.Get(rec.CallID).Settled() || !s.HasWaiter(rec.CallID) {
		t.Fatal("failed answer consumed question or waiter")
	}
	s.dir = dir
	if _, err := s.SettleBy(rec.CallID, answers, "editor"); err != nil {
		t.Fatal(err)
	}
	if reply := <-waiter; reply.AnsweredBy != "editor" {
		t.Fatal("reply lost")
	}
	s.dir = bad
	if s.MarkResumed(rec.CallID, true, "") == nil || s.Get(rec.CallID).Resumed {
		t.Fatal("phantom resumption")
	}
	s.dir = dir
	if err := s.MarkResumed(rec.CallID, true, ""); err != nil || !New(dir).Get(rec.CallID).Resumed {
		t.Fatal("retry did not persist")
	}
}
