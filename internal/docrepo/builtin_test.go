package docrepo

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestBuiltinDocumentHistory(t *testing.T) {
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), &scheme.Scheme{}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const path = "chat-modes/talk.md"
	mount := func(body string) *Set {
		s, err := NewSet()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.MountBuiltins(db, map[string][]byte{path: []byte(body)}); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := mount("# first")
	initial, err := s.Read(BuiltinRepo, path)
	if err != nil {
		t.Fatal(err)
	}
	req := ApplyRequest{Repo: BuiltinRepo, Path: path, BaseSha: initial.Sha, Content: []byte("# second"), FieldManager: "test"}
	s.BindEngine(engine(false, &fakeBus{}, &fakeOps{}))
	if _, err := s.Apply(t.Context(), req); !errors.Is(err, ErrDenied) {
		t.Fatalf("permissions: %v", err)
	}
	bus := &fakeBus{}
	s.BindEngine(engine(true, bus, &fakeOps{}))
	req.DryRun = true
	if _, err := s.Apply(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	req.DryRun = false
	updated, err := s.Apply(t.Context(), req)
	if err != nil || len(bus.events) != 1 {
		t.Fatalf("save: %v", err)
	}
	s = mount("# later release")
	s.BindEngine(engine(true, bus, &fakeOps{}))
	if cur, err := s.Read(BuiltinRepo, path); err != nil || cur.ContentStr != "# second" {
		t.Fatalf("lost override: %v", err)
	}
	var conflict *ConflictError
	if _, err := s.Apply(t.Context(), req); !errors.As(err, &conflict) {
		t.Fatalf("stale edit: %v", err)
	}
	req.BaseSha = updated.Sha
	req.Content = initial.Content
	restored, err := s.Apply(t.Context(), req)
	if err != nil || restored.Sha == initial.Sha {
		t.Fatalf("restore: %v", err)
	}
	if prev, err := s.ReadVersion(BuiltinRepo, path, updated.Sha); err != nil || prev.ContentStr != "# second" {
		t.Fatalf("history: %v", err)
	}
	current, err := s.Read(BuiltinRepo, path)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := s.Previous(t.Context(), current)
	if err != nil || prior == nil || prior.ContentStr != "# second" || prior.Sha != updated.Sha {
		t.Fatal(prior, err)
	}
	req.Path = "chat-modes/unknown.md"
	if _, err := s.Apply(t.Context(), req); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unexpected path: %v", err)
	}
}
