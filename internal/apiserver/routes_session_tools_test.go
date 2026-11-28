package apiserver

import (
	"net/http"
	"testing"
)

// TestSessionToolsChatZeroExec 判据「chat 会话工具面零执行 ops（机械可测）」的 HTTP 面：
// GET /v1/session-tools?profile=chat 的 execOps 恒空；缺省档=fail-closed 到 chat。
func TestSessionToolsChatZeroExec(t *testing.T) {
	ts := testServer(t)
	defer ts.Close()
	for _, path := range []string{"/v1/session-tools?profile=chat", "/v1/session-tools"} {
		code, body := get(t, ts, path)
		if code != http.StatusOK {
			t.Fatalf("GET %s: %d %v", path, code, body)
		}
		if body["profile"] != "chat" {
			t.Fatalf("缺省档应为 chat: %v", body["profile"])
		}
		exec, ok := body["execOps"].([]any)
		if !ok || len(exec) != 0 {
			t.Fatalf("chat 档 execOps 应为空数组: %v", body["execOps"])
		}
		tools, ok := body["tools"].([]any)
		if !ok || len(tools) == 0 {
			t.Fatalf("chat 档只读工具集不应为空: %v", body["tools"])
		}
	}
	// headless 档含执行 ops。
	code, body := get(t, ts, "/v1/session-tools?profile=headless")
	if code != http.StatusOK {
		t.Fatalf("GET headless: %d %v", code, body)
	}
	if exec, _ := body["execOps"].([]any); len(exec) == 0 {
		t.Fatalf("headless 档应含执行 ops: %v", body["execOps"])
	}
	// 未知档 400（fail-closed，不放大权限）。
	if code, _ := get(t, ts, "/v1/session-tools?profile=bogus"); code != http.StatusBadRequest {
		t.Fatalf("未知档应 400，实得 %d", code)
	}
}

// TestSessionToolsGate 批量过闸：chat 档遇执行 op 机械拦下，headless 放行。
func TestSessionToolsGate(t *testing.T) {
	ts := testServer(t)
	defer ts.Close()
	names := []string{"context.find", "git.clone", "build.run"}
	code, body := post(t, ts, "/v1/session-tools/gate", map[string]any{"profile": "chat", "tools": names})
	if code != http.StatusOK || body["ok"] != false {
		t.Fatalf("chat gate 应拦下执行 op: %d %v", code, body)
	}
	denied, _ := body["denied"].([]any)
	if len(denied) != 2 {
		t.Fatalf("chat gate denied 应为 2 条: %v", body["denied"])
	}
	code, body = post(t, ts, "/v1/session-tools/gate", map[string]any{"profile": "headless", "tools": names})
	if code != http.StatusOK || body["ok"] != true {
		t.Fatalf("headless gate 应放行: %d %v", code, body)
	}
	code, _ = post(t, ts, "/v1/session-tools/gate", map[string]any{"profile": "bogus", "tools": names})
	if code != http.StatusBadRequest {
		t.Fatalf("未知档 gate 应 400，实得 %d", code)
	}
}
