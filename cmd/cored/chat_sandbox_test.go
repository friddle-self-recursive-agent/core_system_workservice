package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
)

func TestSandboxToolsKeepWorkInSessionWorkspace(t *testing.T) {
	tools := &coredChatTools{workspaceRoot: t.TempDir()}
	ctx := sessionchat.WithChatOrigin(context.Background(), "sc-test-1")
	out, err := tools.Run(ctx, sessionchat.ToolSandboxExec, `{"command":"echo hi > work.txt && cat work.txt"}`)
	if err != nil || !strings.Contains(out, `"exit_code":0`) || !strings.Contains(out, "hi") {
		t.Fatalf("sandbox exec failed: %s %v", out, err)
	}
	// The escaped path must not be written outside the workspace.
	escaped, _ := tools.sandboxFileWrite(ctx, "sc-test-1", map[string]any{"path": "../escape.txt", "content": "x"})
	if !strings.Contains(escaped, `"error"`) {
		t.Fatalf("path traversal was accepted: %s", escaped)
	}
	if _, statErr := os.Stat(filepath.Join(tools.workspaceRoot, "escape.txt")); statErr == nil {
		t.Fatal("file escaped the workspace")
	}
	if out, err := tools.sandboxFileRead(ctx, "sc-test-1", map[string]any{"path": "work.txt"}); err != nil || !strings.Contains(out, "hi") {
		t.Fatalf("file read failed: %s %v", out, err)
	}
}

func TestSandboxWebFetchUsesHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("FETCH-OK"))
	}))
	defer srv.Close()
	tools := &coredChatTools{workspaceRoot: t.TempDir()}
	out, err := tools.webFetch(context.Background(), "sc-fetch", map[string]any{"url": srv.URL, "save_to": "download/result.txt"})
	if err != nil || !strings.Contains(out, "FETCH-OK") || !strings.Contains(out, `"saved_to":"download/result.txt"`) {
		t.Fatalf("web fetch failed: %s %v", out, err)
	}
	saved, err := os.ReadFile(filepath.Join(tools.workspaceRoot, "sc-fetch", "download", "result.txt"))
	if err != nil || string(saved) != "FETCH-OK" {
		t.Fatalf("saved file wrong: %v %q", err, saved)
	}
	out, err = tools.sandboxExec(context.Background(), "sc-fetch", map[string]any{"command": "wget -q -O wget.txt " + srv.URL + " && cat wget.txt"})
	if err != nil || !strings.Contains(out, "FETCH-OK") {
		t.Fatalf("wget shim failed: %s %v", out, err)
	}
}

func TestProviderPublicConfigHidesURLsAndSecrets(t *testing.T) {
	cfg := map[string]any{
		"baseUrl": "https://user:pass@git.example.test/private/path?token=secret",
		"owner":   "team", "repositories": []any{"repo-a"},
		"proxy": map[string]any{"http": "http://mihomo.example:7890/path?x=1", "https": "http://mihomo.example:7890"},
	}
	out := providerPublicConfig(cfg)
	if len(out) == 0 || out["owner"] != "team" {
		t.Fatalf("safe config missing: %v", out)
	}
	for _, bad := range []string{"baseUrl", "pass", "private", "token", "secret", "x=1"} {
		if strings.Contains(toJSONString(out), bad) {
			t.Fatalf("unsafe field leaked %q: %v", bad, out)
		}
	}
}

func toJSONString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
