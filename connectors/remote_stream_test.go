package connectors

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Opt-in transport check. Uses the operator's existing pinned SSH trust; the
// remote only needs python3 and receives a synthetic task without credentials.
func TestRemoteSessionRoundTrip(t *testing.T) {
	target := os.Getenv("CORED_TEST_SSH_TARGET")
	if target == "" {
		t.Skip("set CORED_TEST_SSH_TARGET to exercise real SSH")
	}
	script := `python3 -c 'import sys,json,time
packet=json.load(sys.stdin)
assert packet["sessionEvents"] and packet["op"]=="probe"
print(chr(30)+json.dumps({"sessionId":"probe-1"}),flush=True)
time.sleep(1)
print(json.dumps({"ok":True,"result":{"sessionId":"probe-1","status":"completed","report":{"summary":"probe-ok"}}}))'`
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var observed time.Time
	reply, err := invokeWithSession(ctx, "ssh", []string{"-T", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes", "--", target, script}, "probe", nil, nil, func(id string) error {
		if id != "probe-1" {
			t.Error("incorrect session")
		}
		observed = time.Now()
		return nil
	})
	elapsed := time.Since(observed)
	if err != nil || observed.IsZero() || elapsed < 500*time.Millisecond || !strings.Contains(string(reply), "probe-ok") {
		t.Fatalf("session notice or report missing, gap=%v err=%v", elapsed, err)
	}
	t.Logf("session observed %v before final report", elapsed)
}
