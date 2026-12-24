package docrepo

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// The real bus synchronously asks the lifecycle planner to resolve workflow
// inputs. A single write followed by a read in that callback must suffice.
func TestApplyPlanReadsCommittedRevision(t *testing.T) {
	for _, kind := range []string{"git", "sidecar", "builtin"} {
		t.Run(kind, func(t *testing.T) {
			const path = "systems/shop/docs/design.md"
			s, err := NewSet("example=" + fixture(t, map[string]string{path: "# Before"}))
			if err != nil {
				t.Fatal(err)
			}
			repo := "example"
			if kind == "builtin" {
				db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), &scheme.Scheme{}, nil, "")
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				repo = BuiltinRepo
				if err := s.MountBuiltins(db, map[string][]byte{path: []byte("# Before")}); err != nil {
					t.Fatal(err)
				}
			}
			base, err := s.Read(repo, path)
			if err != nil {
				t.Fatal(err)
			}
			req := ApplyRequest{Repo: repo, Path: path, FieldManager: "test", BaseSha: base.Sha, Content: []byte("# After")}
			apply, read := s.Apply, s.Read
			if kind == "sidecar" {
				req.Path += ".metadatainfo"
				req.BaseSha = ""
				req.Content = []byte("labels: {}")
				apply, read = s.ApplySidecar, s.ReadSidecar
			}
			const plan = "ChangePlan/shop/update"
			bus := eventbus.NewBus(nil)
			bus.OnSystemChannel(func(e eventbus.Event) string {
				d, err := read(repo, req.Path)
				if err != nil || d.Sha != e.Revision || d.ContentStr != string(req.Content) {
					return "bad revision"
				}
				return plan
			})
			s.BindEngine(&Engine{Bus: bus, Perm: fakePerm{allow: true}})
			done := make(chan error, 1)
			go func() {
				result, err := apply(t.Context(), req)
				if err == nil && (result.Event == nil || result.ChangePlan != plan || result.Event.Revision != result.Sha) {
					err = errors.New("missing or wrong synchronous plan receipt")
				}
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("SystemChannel callback blocked reading committed document")
			}
		})
	}
}
