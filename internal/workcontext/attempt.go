package workcontext

import (
	"errors"
	"time"
)

// AttemptRecord is a private, immutable receipt. Its bucket is separate from
// the template key so Previous can never inject a pending lesson or audit data.
type AttemptRecord struct {
	Run               int64
	Node, Attempt     string
	Plan, Stage, Unit string
	Input, Artifact   string
	Memory, Partition string
	Session, Agent    string
	At                time.Time
	Manifest          []Entry
	Reads, Citations  []string
	Pending           []string
	Verified          bool
}

func attemptKey(run int64, node, attempt string) string {
	return ID([]any{"graphiti/attempt/v1", run, node, attempt})
}

func (l *Library) SaveAttempt(a AttemptRecord) error {
	if l == nil || a.Run <= 0 || a.Node == "" || a.Attempt == "" || a.At.IsZero() {
		return errors.New("missing attempt identity")
	}
	key := attemptKey(a.Run, a.Node, a.Attempt)
	r := Record{Run: a.Run, Event: key, Attempt: &a}
	if err := l.Complete(&Pack{Key: key}, r); err != nil {
		return err
	}
	prev := l.Attempt(a.Run, a.Node, a.Attempt)
	if prev == nil {
		return errors.New("unavailable attempt")
	}
	a.At = prev.At // a retry must not renew the retention clock
	if ID(prev) != ID(a) {
		return errors.New("conflicting or unavailable attempt")
	}
	return nil
}
func (l *Library) Attempt(run int64, node, attempt string) *AttemptRecord {
	key := attemptKey(run, node, attempt)
	r, _ := l.previous(key, nil)
	if r == nil || r.Event != key || r.Attempt == nil {
		return nil
	}
	a := r.Attempt
	if a.Run != run || a.Node != node || a.Attempt != attempt || a.At.Before(time.Now().Add(-30*24*time.Hour)) {
		return nil
	}
	return a
}

// LessonReview contains no lesson body. Always resolve both original
// attempts and their immutable inputs before reusing the review.
type LessonReview struct {
	Source, Verifier              int64
	Node, Attempt                 string
	VerifierNode, VerifierAttempt string
	Criterion, Lesson, Proof      string
	References                    []string
}

func (l *Library) SaveReview(event string, v LessonReview) error {
	if l == nil || event == "" || v.Source == v.Verifier || v.Criterion == "" || v.Proof == "" {
		return errors.New("invalid lesson review")
	}
	key := ID([]string{"graphiti/review/v1", event})
	if err := l.Complete(&Pack{Key: key}, Record{Run: v.Verifier, Event: key, Approval: &v}); err != nil {
		return err
	}
	if prior := l.Review(event); prior == nil || ID(prior) != ID(v) {
		return errors.New("conflicting lesson review")
	}
	return nil
}
func (l *Library) Review(event string) *LessonReview {
	key := ID([]string{"graphiti/review/v1", event})
	r, _ := l.previous(key, nil)
	if r == nil || r.Event != key {
		return nil
	}
	return r.Approval
}
