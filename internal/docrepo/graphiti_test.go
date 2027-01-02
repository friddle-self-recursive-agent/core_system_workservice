package docrepo

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGraphitiVersionAt(t *testing.T) {
	path := "concepts/test.md"
	root := fixture(t, map[string]string{path: "# original\n"})
	store, err := NewSet("core=" + root)
	if err != nil {
		t.Fatal(err)
	}
	versions, err := store.Versions(t.Context(), "core", path, 0, 5)
	if err != nil || len(versions) != 1 {
		t.Fatal(versions, err)
	}
	old := versions[0]
	if err := os.WriteFile(filepath.Join(root, path), []byte("# next\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_COMMITTER_DATE", old.At.Add(2*time.Hour).Format(time.RFC3339))
	if _, err := r0git(root, "commit", "-am", "update"); err != nil {
		t.Fatal(err)
	}
	body, sha, at, err := store.DesignVersionAt(t.Context(), "core", path, old.At)
	if err != nil || string(body) != "# original\n" || sha != old.Sha || !at.Equal(old.At) {
		t.Fatal(string(body), sha, at, err)
	}
	if d, _, err := store.VersionAt(t.Context(), "core", path, old.At.Add(-time.Hour)); err != nil || d != nil {
		t.Fatal(d, err)
	}
	if _, _, err := store.VersionAt(t.Context(), "core", "not-a-file.md", old.At); err == nil {
		t.Fatal("not in current tree")
	}
}
