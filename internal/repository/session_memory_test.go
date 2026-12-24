package repository

import (
	"context"
	"testing"
)

func TestPrivateMemoryRows(t *testing.T) {
	repo, _ := newSQLiteRepo(t)
	ctx := context.Background()
	for _, key := range []string{"memory/a", "memory/b", "memory/b"} {
		if err := repo.AppendSessionWriteback(ctx, SessionWriteback{Mode: "work-memory", Resource: key, Lessons: []string{"test, version"}}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := repo.MemoryRows(ctx, "memory/a", 1)
	if err != nil || len(rows) != 1 || rows[0].Resource != "memory/a" || len(rows[0].Lessons) != 1 {
		t.Fatal(rows, err)
	}
	rows, err = repo.LastSessionWritebacks(ctx, 10)
	if err != nil || len(rows) > 0 {
		t.Fatal(rows, err)
	}
}

func TestWorkMemoryRepeatReceipt(t *testing.T) {
	repo, _ := newSQLiteRepo(t)
	ctx := t.Context()
	for _, key := range []string{"a", "a", "b"} {
		wb := SessionWriteback{Resource: key, Mode: "work-memory", Note: "work-event/same", Verdict: "done", Lessons: []string{"lesson"}}
		if err := repo.AppendSessionWriteback(ctx, wb); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"a", "b"} {
		rows, err := repo.MemoryRows(ctx, key, 3)
		if err != nil || len(rows) != 1 {
			t.Fatal(key, err, rows)
		}
	}
}
