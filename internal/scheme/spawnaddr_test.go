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
		"spawnBridges": map[string]any{"serviceSpawn": map[string]any{"addr": "127.0.0.1:40001"}},
	}
	if got := s.SpawnAddr("service"); got != "127.0.0.1:40001" {
		t.Fatalf("scheme addr 应最优先: %s", got)
	}
	s.Spec.Runtime = map[string]any{
		"spawnBridges": map[string]any{"serviceSpawn": map[string]any{"addrFile": filepath.Join(dir, "svc.addr")}},
	}
	os.WriteFile(filepath.Join(dir, "svc.addr"), []byte("127.0.0.1:40002\n"), 0o600)
	if got := s.SpawnAddr("service"); got != "127.0.0.1:40002" {
		t.Fatalf("addrFile 次之: %s", got)
	}
	// 文件缺席=空串（off 显式可见——无 env 兜底，2026-12-10 用户裁定）。
	os.Remove(filepath.Join(dir, "svc.addr"))
	if got := s.SpawnAddr("service"); got != "" {
		t.Fatalf("全缺席应空串: %q", got)
	}
}

func TestSpawnAddrBridgesNesting(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "wake.addr")
	os.WriteFile(f, []byte("127.0.0.1:41001"), 0o600)
	s := &Scheme{}
	s.Spec.Runtime = map[string]any{
		"spawnBridges": map[string]any{
			"wakeSpawn": map[string]any{"addrFile": f},
		},
	}
	if got := s.SpawnAddr("wake"); got != "127.0.0.1:41001" {
		t.Fatalf("spawnBridges 嵌套叶应生效: %q", got)
	}
}
