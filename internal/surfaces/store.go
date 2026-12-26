package surfaces

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Store persists surface runtime records. Tickets are deliberately not stored:
// a process restart invalidates open viewer tickets.
type Store interface {
	Load() ([]*Surface, error)
	Put(*Surface) error
	Delete(id string) error
}

// MemoryStore keeps nothing across process restarts (tests / ephemeral mode).
type MemoryStore struct{}

func (MemoryStore) Load() ([]*Surface, error) { return nil, nil }
func (MemoryStore) Put(*Surface) error        { return nil }
func (MemoryStore) Delete(string) error       { return nil }

// FileStore stores one JSON file per surface under dir.
type FileStore struct {
	dir string
	mu  sync.Mutex
}

// NewFileStore opens/creates the surface state directory.
func NewFileStore(dir string) (*FileStore, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, Errorf("bad_request", "surface 状态目录为空")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &FileStore{dir: dir}, nil
}

func (s *FileStore) pathOf(id string) string {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, id)
	return filepath.Join(s.dir, clean+".json")
}

// Load reads every persisted surface record.
func (s *FileStore) Load() ([]*Surface, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var out []*Surface
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.dir, ent.Name()))
		if err != nil {
			continue
		}
		var row Surface
		if json.Unmarshal(raw, &row) != nil || !strings.HasPrefix(row.ID, "srf_") {
			// A corrupt row must not crash startup; keep going and let the
			// surface be absent rather than presenting fabricated state.
			continue
		}
		out = append(out, &row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Put atomically writes one surface record.
func (s *FileStore) Put(surface *Surface) error {
	if surface == nil || surface.ID == "" {
		return Errorf("bad_request", "surface 记录缺少 id")
	}
	raw, err := json.Marshal(surface)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	target := s.pathOf(surface.ID)
	tmp, err := os.CreateTemp(s.dir, ".surface-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, target)
}

// Delete removes one persisted surface record.
func (s *FileStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.pathOf(id))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
