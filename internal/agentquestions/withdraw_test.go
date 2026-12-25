package agentquestions

import (
	"strings"
	"testing"
)

func TestWithdrawClosesWithoutChoosing(t *testing.T) {
	s := New("")
	rec := &Record{CallID: "c1", Source: SourceLifecycle, Plan: "ChangePlan/unit/a", Questions: []Question{{ID: "recovery", Question: "如何处理？", Options: []QuestionOption{{Label: "重新派发"}, {Label: "停止"}}}}}
	if err := s.Put(rec); err != nil {
		t.Fatal(err)
	}
	if err := s.Withdraw("c1", "计划已被重新规划取代", "admin"); err != nil {
		t.Fatal(err)
	}
	got := s.Get("c1")
	if !got.Settled() || got.AnsweredBy != "admin" || len(got.Answers) != 1 || got.Answers[0].ID != "recovery" ||
		len(got.Answers[0].Selected) != 0 || !strings.Contains(got.Answers[0].Custom, "取代") {
		t.Fatalf("%+v", got)
	}
	if len(s.Pending(0)) != 0 {
		t.Fatal("withdrawn record still pending")
	}
	// A settled record keeps its first answer.
	if err := s.Withdraw("c1", "again", "admin2"); err != nil || s.Get("c1").AnsweredBy != "admin" {
		t.Fatal("withdraw overwrote a settled answer")
	}
	if err := s.Withdraw("missing", "x", "admin"); err != nil {
		t.Fatal(err)
	}
}
