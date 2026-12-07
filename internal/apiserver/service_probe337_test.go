// service_probe337_test.go —— issue #337 runsPayload 监控位验收：
// serviceTimedOut / serviceProbeRetried / serviceProbeTimedOut 随 GET /v1/workflows/runs 投影可读。
package apiserver

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func Test337RunsPayloadExposesServiceProbeCounters(t *testing.T) {
	out := runsPayload(workflow.RunState{
		ServiceTimedOut:      3,
		ServiceProbeRetried:  5,
		ServiceProbeTimedOut: 2,
	})
	if out["serviceTimedOut"] != int64(3) {
		t.Fatalf("serviceTimedOut 应 3，得 %v", out["serviceTimedOut"])
	}
	if out["serviceProbeRetried"] != int64(5) {
		t.Fatalf("serviceProbeRetried 应 5，得 %v", out["serviceProbeRetried"])
	}
	if out["serviceProbeTimedOut"] != int64(2) {
		t.Fatalf("serviceProbeTimedOut 应 2，得 %v", out["serviceProbeTimedOut"])
	}
}
