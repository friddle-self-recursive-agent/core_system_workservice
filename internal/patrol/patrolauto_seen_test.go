// patrolauto_seen_test.go —— seen 状态文件测试：48h 去重窗口/部署侧路径拒绝相对/
// 损坏显式报错/0600+0700 权限/缺省 HOME 路径。
package patrol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestAutoAuditSeen48hWindow 48h 内同签名已见过，过期后放行；窗口可配。
func TestAutoAuditSeen48hWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "patrol-auto-seen.json")
	s, err := NewSeenStore(path)
	if err != nil {
		t.Fatalf("NewSeenStore: %v", err)
	}
	t0 := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	if err := s.Mark([]string{"sig-a"}, t0, AutoAuditDefaultDedup); err != nil {
		t.Fatalf("Mark: %v", err)
	}
	for _, tc := range []struct {
		at   time.Time
		want bool
	}{
		{t0.Add(47 * time.Hour), true},
		{t0.Add(49 * time.Hour), false},
	} {
		got, err := s.IsSeen("sig-a", tc.at, AutoAuditDefaultDedup)
		if err != nil {
			t.Fatalf("IsSeen(%s): %v", tc.at, err)
		}
		if got != tc.want {
			t.Errorf("IsSeen(%s)=%v 期望 %v", tc.at, got, tc.want)
		}
	}
	seen, err := s.IsSeen("sig-b", t0, AutoAuditDefaultDedup)
	if err != nil || seen {
		t.Errorf("未记账签名应未见：seen=%v err=%v", seen, err)
	}
}

// TestAutoAuditSeenAtomicAndPerms 原子写产物为合法 JSON、文件 0600、目录 0700。
func TestAutoAuditSeenAtomicAndPerms(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dsh")
	path := filepath.Join(dir, "patrol-auto-seen.json")
	s, err := NewSeenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Mark([]string{"sig-x"}, time.Now(), 48*time.Hour); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f seenFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("状态文件非 JSON：%v", err)
	}
	if f.Entries["sig-x"] == "" {
		t.Fatalf("缺签名条目：%+v", f)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("状态文件权限=%o 期望 600", fi.Mode().Perm())
	}
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("状态目录权限=%o 期望 700", di.Mode().Perm())
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, ".patrol-auto-seen-*.tmp")); len(matches) != 0 {
		t.Errorf("临时文件未清理：%v", matches)
	}
}

// TestAutoAuditSeenRejectsRelativePath 相对路径显式拒绝（不得把 seen 误落公开工作树）。
func TestAutoAuditSeenRejectsRelativePath(t *testing.T) {
	if _, err := NewSeenStore("relative/seen.json"); err == nil {
		t.Fatal("相对路径应显式拒绝")
	}
}

// TestAutoAuditSeenCorruptExplicitError 损坏状态文件显式报错，不静默重建绕过去重。
func TestAutoAuditSeenCorruptExplicitError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corrupt.json")
	if err := os.WriteFile(path, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := NewSeenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.IsSeen("sig", time.Now(), 48*time.Hour); err == nil {
		t.Fatal("损坏状态文件应显式报错")
	}
}

// TestAutoAuditSeenDefaultHomePath 缺省路径落 $HOME/.dsh（部署侧，不在公开仓）。
func TestAutoAuditSeenDefaultHomePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, err := NewSeenStore("")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".dsh", "patrol-auto-seen.json")
	if s.Path != want {
		t.Errorf("缺省路径=%s 期望 %s", s.Path, want)
	}
}

// TestAutoAuditSeenMarkPrunesExpired Mark 时清理过期/损坏条目（状态可重建不冒充有效）。
func TestAutoAuditSeenMarkPrunesExpired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	s, err := NewSeenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := s.Mark([]string{"old"}, old, 48*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.Mark([]string{"fresh"}, time.Now(), 48*time.Hour); err != nil {
		t.Fatal(err)
	}
	seen, err := s.IsSeen("old", time.Now(), 48*time.Hour)
	if err != nil || seen {
		t.Errorf("过期条目应清出：seen=%v err=%v", seen, err)
	}
}
