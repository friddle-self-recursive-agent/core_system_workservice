// connectops_mode_test.go —— #456 agent 权限模式四态在 ops 调用点的判定入口锚。
package apiserver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func newModeServer(t *testing.T, mode string, authLevel int) *httptest.Server {
	t.Helper()
	sch, err := scheme.Load([]byte(connectopsFixture))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(sch, nil, nil, nil, nil, nil, nil, nil, nil,
		WithPermissionMode(mode, authLevel)))
	t.Cleanup(ts.Close)
	return ts
}

func TestConnectOpsPermissionModeGate(t *testing.T) {
	unauthorized := map[string]any{
		"subject": map[string]any{"user": "agent:guest", "roles": []string{"role/guest"}},
	}
	admin := connectopsAdminSubject()

	t.Run("pass bypasses role lookup", func(t *testing.T) {
		probe := &probeOps{}
		connectors.RegisterOpsConnector(probe)
		ts := newModeServer(t, "pass", 1)
		resp, out := postConnectops(t, ts, "connectops-perm-probe", "ping", unauthorized)
		if resp.StatusCode != http.StatusOK || out["ok"] != true {
			t.Fatalf("pass 应跳过 role 查表直接放行: %d %v", resp.StatusCode, out)
		}
		if probe.calls.Load() != 1 {
			t.Fatalf("pass 放行后 Invoke 应恰一次，得 %d", probe.calls.Load())
		}
	})

	t.Run("deny rejects even admin", func(t *testing.T) {
		probe := &probeOps{}
		connectors.RegisterOpsConnector(probe)
		ts := newModeServer(t, "deny", 1)
		resp, out := postConnectops(t, ts, "connectops-perm-probe", "ping", admin)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("deny 应全拒（含 admin）: %d %v", resp.StatusCode, out)
		}
		if probe.calls.Load() != 0 {
			t.Fatalf("deny 路径 Invoke 不得被调用，得 %d", probe.calls.Load())
		}
	})

	t.Run("ask low authLevel allows unauthorized", func(t *testing.T) {
		probe := &probeOps{}
		connectors.RegisterOpsConnector(probe)
		ts := newModeServer(t, "ask", 1)
		// ops 调用内在敏感度 3（call），档 1 → 有效 3 < 4 → 放行（无需 role）。
		resp, out := postConnectops(t, ts, "connectops-perm-probe", "ping", unauthorized)
		if resp.StatusCode != http.StatusOK || out["ok"] != true {
			t.Fatalf("ask/档1 低敏动作应放行: %d %v", resp.StatusCode, out)
		}
	})

	t.Run("ask high authLevel needs approval", func(t *testing.T) {
		probe := &probeOps{}
		connectors.RegisterOpsConnector(probe)
		ts := newModeServer(t, "ask", 5)
		resp, out := postConnectops(t, ts, "connectops-perm-probe", "ping", unauthorized)
		if resp.StatusCode != http.StatusConflict || out["needApproval"] != true {
			t.Fatalf("ask/档5 应产 ApprovalNeeded 词形（409）: %d %v", resp.StatusCode, out)
		}
		if out["mode"] != "ask" || out["authLevel"] != float64(5) {
			t.Fatalf("回执缺 mode/authLevel 审计锚: %v", out)
		}
		if probe.calls.Load() != 0 {
			t.Fatalf("需审批路径 Invoke 不得被调用，得 %d", probe.calls.Load())
		}
	})
}
