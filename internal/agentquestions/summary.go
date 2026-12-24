package agentquestions

import (
	"context"
	"reflect"
	"strings"
	"time"
)

// SummarizePending runs serially outside the question and lifecycle locks.
// A provider outage leaves each question readable and answerable.
func (s *Store) SummarizePending(ctx context.Context, summarize func(context.Context, string) (string, error)) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	retry := map[string]time.Time{}
	for {
		next := map[string]time.Time{}
		for _, q := range s.Pending(0) {
			if ctx.Err() != nil {
				return
			}
			if q.ContextSummary != "" || q.Run <= 0 || q.Source != SourceLifecycle && q.Source != SourceConnector {
				continue
			}
			if until := retry[q.CallID]; time.Now().Before(until) {
				next[q.CallID] = until
				continue
			}
			if !s.summarizeOne(ctx, q, summarize) {
				next[q.CallID] = time.Now().Add(10 * time.Minute)
			}
		}
		retry = next
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Store) summarizeOne(ctx context.Context, q *Record, summarize func(context.Context, string) (string, error)) bool {
	// Only include the question itself and its user-facing context. No session
	// transcripts, option values, execution payloads or credentials.
	var b strings.Builder
	b.WriteString(q.Workflow + " / " + q.Node + " / " + q.Stage + "\n")
	for _, item := range q.Questions {
		b.WriteString(item.Header + " " + item.Question + "\n" + item.Detail + "\n")
		if b.Len() >= 12000 {
			break
		}
	}
	raw := []rune(b.String())
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	text, err := summarize(c, string(raw[:min(len(raw), 4000)]))
	text = strings.Join(strings.Fields(text), " ")
	if err != nil || c.Err() != nil || text == "" || len([]rune(text)) > 180 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.all[q.CallID]
	if current == nil || current.Settled() || current.Expired(s.now()) || !reflect.DeepEqual(*current, *q) {
		return false
	}
	next := *current
	next.ContextSummary = text
	if s.persist(&next) != nil {
		return false
	}
	s.all[q.CallID] = &next
	return true
}
