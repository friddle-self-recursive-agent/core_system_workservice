// timerstate264_test.go —— issue #264：timer 条目状态 last/next 落库重启续接，
// 触发留痕 note（受理/跳过原因）无损往返。
package runtimestore

import (
	"path/filepath"
	"testing"
)

func TestSQLiteTimerStateAndTriggerNoteRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.db")
	s, err := Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendTimerState(TimerStateRow{
		Key: "global/gh-issue-trigger", LastFire: "2026-12-02T19:43:47Z",
		NextDue: "2026-12-02T20:43:47Z", UpdatedAt: "2026-12-02T19:43:47Z",
	}); err != nil {
		t.Fatal(err)
	}
	// 同 key 覆写（upsert）：重启续接取最近一次 last/next。
	if err := s.AppendTimerState(TimerStateRow{
		Key: "global/gh-issue-trigger", LastFire: "2026-12-02T20:43:47Z",
		NextDue: "2026-12-02T21:43:47Z", UpdatedAt: "2026-12-02T20:43:47Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendTrigger(TriggerRow{
		Seq: 1, Type: "TimerTick", Source: "timer", DedupKey: "timer:global/gh-issue-trigger:1",
		Involved: "Workflow/global/gh-issue-trigger", At: "2026-12-02T20:43:47Z",
		ReceivedAt: "2026-12-02T20:43:47Z", Route: "workflows/gh-issue-trigger",
		Note: "skipped:timer-skip",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	states, err := s2.ListTimerStates()
	if err != nil || len(states) != 1 {
		t.Fatalf("重启应恢复 1 条 timer 状态：%v %v", states, err)
	}
	if states[0].Key != "global/gh-issue-trigger" ||
		states[0].LastFire != "2026-12-02T20:43:47Z" || states[0].NextDue != "2026-12-02T21:43:47Z" {
		t.Fatalf("timer 状态 upsert/往返不符：%+v", states[0])
	}
	trs, err := s2.ListTriggers(0, 0)
	if err != nil || len(trs) != 1 || trs[0].Note != "skipped:timer-skip" {
		t.Fatalf("触发留痕 note 应无损往返（跳过原因可区分）：%+v %v", trs, err)
	}
}

func TestMemoryTimerStateUpsert(t *testing.T) {
	s, err := Open("memory", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, due := range []string{"2026-12-02T20:43:47Z", "2026-12-02T21:43:47Z"} {
		if err := s.AppendTimerState(TimerStateRow{Key: "global/a", LastFire: due, NextDue: due}); err != nil {
			t.Fatal(err)
		}
	}
	states, err := s.ListTimerStates()
	if err != nil || len(states) != 1 || states[0].LastFire != "2026-12-02T21:43:47Z" {
		t.Fatalf("memory 同 key 应 upsert：%+v %v", states, err)
	}
}
