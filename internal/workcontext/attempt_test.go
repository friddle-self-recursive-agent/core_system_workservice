package workcontext

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
	"path/filepath"
	"testing"
	"time"
)

func TestGraphitiImmutableAttemptSQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.db")
	open := func() *Library {
		db, err := sqlcompat.Open(sqlcompat.SQLite, path)
		if err != nil {
			t.Fatal(err)
		}
		lib, err := New(db, nil)
		if err != nil {
			t.Fatal(err)
		}
		return lib
	}
	l := open()
	a := AttemptRecord{Run: 7, Node: "test", Attempt: "first", At: time.Now(), Pending: []string{"pending"}}
	if err := l.SaveAttempt(a); err != nil {
		t.Fatal(err)
	}
	if err := l.db.Close(); err != nil {
		t.Fatal(err)
	}
	l = open()
	defer l.db.Close()
	a.At = a.At.Add(time.Hour)
	if err := l.SaveAttempt(a); err != nil {
		t.Fatal(err)
	}
	a.Pending = []string{"replace"}
	if err := l.SaveAttempt(a); err == nil {
		t.Fatal("conflicting value")
	}
	saved := l.Attempt(7, "test", "first")
	if saved == nil || saved.Pending[0] != "pending" || saved.At.After(time.Now()) {
		t.Fatal(saved)
	}
	r := LessonReview{Source: 7, Verifier: 8, Criterion: "check", Proof: "digest"}
	if err := l.SaveReview("event", r); err != nil {
		t.Fatal(err)
	}
	r.Verifier = 9
	if err := l.SaveReview("event", r); err == nil {
		t.Fatal("duplicate changed review")
	}
	if got := l.Review("event"); got == nil || got.Verifier != 8 {
		t.Fatal(got)
	}
}
