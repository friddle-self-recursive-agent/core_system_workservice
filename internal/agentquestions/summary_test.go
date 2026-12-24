package agentquestions

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSummaryIsOptionalAndCannotAnswerOrReviveQuestion(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	q := &Record{CallID: "sample", Run: 4, Source: SourceConnector, ResumeKey: "do-not-send", Questions: []Question{{ID: "ask", Question: "如何处理？", Detail: strings.Repeat("文", 5000), Options: []QuestionOption{{Label: "停止"}}}}}
	if err := s.Put(q); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if s.summarizeOne(ctx, s.Get(q.CallID), func(context.Context, string) (string, error) { return "", errors.New("offline") }) {
		t.Fatal("failure saved")
	}
	done := s.summarizeOne(ctx, s.Get(q.CallID), func(_ context.Context, input string) (string, error) {
		if len([]rune(input)) > 4000 || strings.Contains(input, "do-not-send") || strings.Contains(input, "停止") {
			t.Fatal("summary input")
		}
		return "需要决定是否继续", nil
	})
	q = New(dir).Get(q.CallID)
	if !done || q.ContextSummary != "需要决定是否继续" || len([]rune(q.Questions[0].Detail)) != 5000 || q.Settled() {
		t.Fatal("summary missing or changed original")
	}
	if s.summarizeOne(ctx, q, func(context.Context, string) (string, error) {
		_, err := s.SettleBy(q.CallID, []AnswerItem{{ID: "ask", Selected: []string{"停止"}}}, "operator")
		if err != nil {
			t.Fatal(err)
		}
		return "late", nil
	}) || !s.Get(q.CallID).Settled() {
		t.Fatal("late model response overwrote answer")
	}
}
