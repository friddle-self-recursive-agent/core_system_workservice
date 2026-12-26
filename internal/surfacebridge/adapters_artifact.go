package surfacebridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

// DocumentAdapter and ModelAdapter expose one local artifact file (optionally
// produced by a conversion command) as a document/model surface. The console
// renderer fetches it through the cored artifact route.
type DocumentAdapter struct {
	AllowedRoots []string
	MaxBytes     int64
	AdapterName  string
}

func (a *DocumentAdapter) Info() AdapterInfo {
	return AdapterInfo{
		Kind: surfaces.KindDocument, Adapter: adapterName(a.AdapterName, "file"), Profiles: []string{"file"},
		Capabilities: surfaces.DefaultCapabilities(surfaces.KindDocument),
	}
}

func (a *DocumentAdapter) Open(ctx context.Context, surfaceID string, raw json.RawMessage) (HostSurface, error) {
	return openFileSurface(ctx, surfaces.KindDocument, raw, a.AllowedRoots, a.MaxBytes)
}

// ModelAdapter exposes 3D model files (OBJ/STL/GLB or converted output).
type ModelAdapter struct {
	AllowedRoots []string
	MaxBytes     int64
	AdapterName  string
}

func (a *ModelAdapter) Info() AdapterInfo {
	return AdapterInfo{
		Kind: surfaces.KindModel, Adapter: adapterName(a.AdapterName, "file"), Profiles: []string{"file"},
		Capabilities: surfaces.DefaultCapabilities(surfaces.KindModel),
	}
}

func (a *ModelAdapter) Open(ctx context.Context, surfaceID string, raw json.RawMessage) (HostSurface, error) {
	return openFileSurface(ctx, surfaces.KindModel, raw, a.AllowedRoots, a.MaxBytes)
}

func adapterName(v, fallback string) string {
	if s := strings.TrimSpace(v); s != "" {
		return s
	}
	return fallback
}

type artifactOpenRequest struct {
	Path    string `json:"path"`
	Name    string `json:"name,omitempty"`
	Command any    `json:"command,omitempty"`
	Format  string `json:"format,omitempty"`
}

type fileSurface struct {
	kind        string
	path        string
	name        string
	contentType string
	size        int64
	maxBytes    int64
	tmpDir      string
	once        sync.Once
}

func openFileSurface(ctx context.Context, kind string, raw json.RawMessage, roots []string, maxBytes int64) (HostSurface, error) {
	var req artifactOpenRequest
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("artifact 请求不可解析: %w", err)
		}
	}
	path := strings.TrimSpace(req.Path)
	if path == "" || !filepath.IsAbs(path) {
		return nil, errors.New("artifact surface 需要绝对文件 path")
	}
	path = filepath.Clean(path)
	if err := checkArtifactRoot(path, roots); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = 64 << 20
	}
	s := &fileSurface{kind: kind, maxBytes: maxBytes}
	if commandPresent(req.Command) {
		converted, cleanup, err := convertArtifact(ctx, path, req.Command)
		if err != nil {
			return nil, err
		}
		s.tmpDir = cleanup
		path = converted
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		if s.tmpDir != "" {
			_ = os.RemoveAll(s.tmpDir)
		}
		return nil, errors.New("artifact 文件不存在或不是普通文件")
	}
	if info.Size() > maxBytes {
		if s.tmpDir != "" {
			_ = os.RemoveAll(s.tmpDir)
		}
		return nil, fmt.Errorf("artifact 超过大小上限（%d bytes）", maxBytes)
	}
	s.path = path
	s.size = info.Size()
	s.name = strings.TrimSpace(req.Name)
	if s.name == "" {
		s.name = filepath.Base(path)
	}
	s.contentType = detectArtifactType(path, req.Format)
	return s, nil
}

func commandPresent(raw any) bool {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v) != ""
	case []any:
		return len(v) > 0
	case []string:
		return len(v) > 0
	}
	return false
}

func checkArtifactRoot(path string, roots []string) error {
	if len(roots) == 0 {
		return nil
	}
	for _, root := range roots {
		root = filepath.Clean(strings.TrimSpace(root))
		if root == "" {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return nil
		}
	}
	return errors.New("artifact 路径不在宿主允许目录内")
}

func convertArtifact(ctx context.Context, input string, raw any) (string, string, error) {
	argv, err := commandArgv(raw)
	if err != nil || len(argv) == 0 {
		return "", "", errors.New("artifact convert command 非法")
	}
	tmp, err := os.MkdirTemp("", "surface-artifact-")
	if err != nil {
		return "", "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, argv[0], argv[1:]...)
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(), "SURFACE_INPUT="+input, "SURFACE_OUTPUT_DIR="+tmp)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		_ = os.RemoveAll(tmp)
		return "", "", fmt.Errorf("artifact 转换命令失败: %w", err)
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return "", "", err
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		return filepath.Join(tmp, ent.Name()), tmp, nil
	}
	_ = os.RemoveAll(tmp)
	return "", "", errors.New("artifact 转换命令没有产出文件")
}

func detectArtifactType(path, hint string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if hint = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(hint, "."))); hint != "" {
		ext = hint
	}
	if ct := mime.TypeByExtension("." + ext); ct != "" {
		return ct
	}
	switch ext {
	case "md":
		return "text/markdown; charset=utf-8"
	case "txt", "log":
		return "text/plain; charset=utf-8"
	case "yaml", "yml":
		return "text/yaml; charset=utf-8"
	case "json":
		return "application/json"
	case "glb":
		return "model/gltf-binary"
	case "gltf":
		return "model/gltf+json"
	case "obj":
		return "model/obj"
	case "stl":
		return "model/stl"
	case "pdf":
		return "application/pdf"
	case "html", "htm":
		return "text/html; charset=utf-8"
	}
	return "application/octet-stream"
}

func (s *fileSurface) Meta() map[string]any {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(s.path)), ".")
	return map[string]any{"format": ext, "filename": s.name, "size": s.size, "contentType": s.contentType}
}
func (s *fileSurface) Capabilities() []string {
	return surfaces.DefaultCapabilities(s.kind)
}
func (s *fileSurface) Read([]byte) (int, error) { return 0, io.EOF }
func (s *fileSurface) Write([]byte) (int, error) {
	return 0, errUnsupportedProfile
}
func (s *fileSurface) Resize(int, int) error { return nil }
func (s *fileSurface) HTTP(context.Context, HTTPRequest, io.Reader) (HTTPResponse, error) {
	return HTTPResponse{}, errUnsupportedProfile
}
func (s *fileSurface) WS(context.Context, HTTPRequest) (WSUpgrade, error) {
	return WSUpgrade{}, errUnsupportedProfile
}
func (s *fileSurface) NextFrame(context.Context) ([]byte, error) {
	return nil, errUnsupportedProfile
}
func (s *fileSurface) Input([]InputEvent) error { return errUnsupportedProfile }

func (s *fileSurface) Artifact(path string) (io.ReadCloser, string, int64, error) {
	p := strings.TrimSpace(path)
	if p != "" && p != "/" && p != s.name && p != "/"+s.name {
		return nil, "", 0, errors.New("artifact 路径不存在")
	}
	f, err := os.Open(s.path)
	if err != nil {
		return nil, "", 0, err
	}
	return f, s.contentType, s.size, nil
}

func (s *fileSurface) Close() error {
	s.once.Do(func() {
		if s.tmpDir != "" {
			_ = os.RemoveAll(s.tmpDir)
		}
	})
	return nil
}

var _ = http.StatusOK
