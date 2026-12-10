package scheme

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSpawnAddrSchemeFirst(t *testing.T) {
	dir := t.TempDir()
	s := &Scheme{}
	s.Spec.Runtime = map[string]any{
		"serviceSpawn": map[string]any{"addr": "127.0.0.1:40001"},
	}
	if got := s.SpawnAddr("service", "env:1"); got != "127.0.0.1:40001" {
		t.Fatalf("scheme addr 应最优先: %s", got)
	}
	s.Spec.Runtime = map[string]any{
		"serviceSpawn": map[string]any{"addrFile": filepath.Join(dir, "svc.addr")},
	}
	os.WriteFile(filepath.Join(dir, "svc.addr"), []byte("127.0.0.1:40002\n"), 0o600)
	if got := s.SpawnAddr("service", "env:1"); got != "127.0.0.1:40002" {
		t.Fatalf("addrFile 次之: %s", got)
	}
	// 文件缺席回退 env（旧代兜底）。
	os.Remove(filepath.Join(dir, "svc.addr"))
	if got := s.SpawnAddr("service", "env:1"); got != "env:1" {
		t.Fatalf("全缺席应回退 env: %s", got)
	}
	// 零声明：nil scheme 走缺省 addrFile（宿主桥回写词形）——文件在=回文件值，文件缺席=env。
	got := (*Scheme)(nil).SpawnAddr("task", "env:2")
	if got != "env:2" && got == "" {
		t.Fatalf("nil scheme 应得缺省路径文件值或 env: %q", got)
	}
}
