package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestOwnedWorkspaceLockAndScope(t *testing.T) {
	home := t.TempDir()
	owner := workspaceOwner{17, strings.Repeat("a", 24)}
	other := workspaceOwner{18, strings.Repeat("b", 24)}
	parent := sessionDirectory(home)
	for _, o := range []workspaceOwner{owner, other} {
		if err := createOwnedSession(home, o); err != nil {
			t.Fatal(err)
		}
		if err := createOwnedSession(home, o); err == nil {
			t.Fatal("adopted existing session")
		}
		if err := os.WriteFile(filepath.Join(parent, o.Key, "lock"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(parent, owner.Key)
	if err := os.Symlink(filepath.Join(parent, other.Key), filepath.Join(root, "workspace")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []workspaceOwner{{0, owner.Key}, {18, owner.Key}, {17, "../"}, {17, other.Key}} {
		if err := releaseOwnedSession(home, bad); err == nil {
			t.Fatal("unowned workspace removed")
		}
	}
	lock, err := os.Open(filepath.Join(root, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err = releaseOwnedSession(home, owner); err == nil {
		t.Fatal("busy session removed")
	}
	lock.Close()
	for range 2 {
		if err = releaseOwnedSession(home, owner); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("workspace leaked")
	}
	if _, err = os.Stat(filepath.Join(parent, other.Key, "owner.json")); err != nil {
		t.Fatal("neighbor removed")
	}
	if err = os.Symlink(filepath.Join(parent, other.Key), root); err != nil {
		t.Fatal(err)
	}
	if releaseOwnedSession(home, owner) == nil {
		t.Fatal("followed symlink")
	}
}
