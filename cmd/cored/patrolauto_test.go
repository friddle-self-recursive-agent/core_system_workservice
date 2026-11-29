// patrolauto_test.go —— cored 装配半边测试：缺省关断/草稿装配状态锚/非法 seen 路径显式拒绝。
// 不启动定时器、不发 HTTP、不写 GitHub。
package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
)

func autoAuditTestFlags(interval time.Duration, state string, dryRun bool) *coredFlags {
	max, min := 3, 2
	dedup := 48 * time.Hour
	return &coredFlags{
		AutoAuditInterval: &interval,
		AutoAuditMax:      &max,
		AutoAuditMinCount: &min,
		AutoAuditDedup:    &dedup,
		AutoAuditState:    &state,
		AutoAuditRepo:     strPtr("core_system_workservice"),
		AutoAuditOwner:    strPtr("friddle-self-recursive-agent"),
		AutoAuditDryRun:   &dryRun,
		AutoAuditPublish:  boolPtr(false),
	}
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

// TestAutoAuditSetupOffByDefault 缺省 interval=0 关断：零定时器零状态文件零副作用。
func TestAutoAuditSetupOffByDefault(t *testing.T) {
	fl := autoAuditTestFlags(0, filepath.Join(t.TempDir(), "seen.json"), true)
	if got := setupAutoAuditPatrol(fl, eventbus.NewBus(&eventbus.Options{}), nil, nil); got != "off" {
		t.Fatalf("缺省应关断，实际 %q", got)
	}
}

// TestAutoAuditSetupDryRunState 草稿装配：状态锚含 dry-run/48h/上限/事件 off，且不在公开仓落文件。
func TestAutoAuditSetupDryRunState(t *testing.T) {
	state := filepath.Join(t.TempDir(), "dsh", "seen.json")
	fl := autoAuditTestFlags(time.Minute, state, true)
	got := setupAutoAuditPatrol(fl, eventbus.NewBus(&eventbus.Options{}), nil, nil)
	for _, want := range []string{"on(1m0s", "max=3", "dedup=48h0m0s", "sink=dry-run", "events=off", state} {
		if !strings.Contains(got, want) {
			t.Errorf("装配锚 %q 缺 %q", got, want)
		}
	}
}

// TestAutoAuditSetupRejectsRelativeState 相对 seen 路径显式拒绝（不得落公开工作树）。
func TestAutoAuditSetupRejectsRelativeState(t *testing.T) {
	fl := autoAuditTestFlags(time.Minute, "relative/seen.json", true)
	if got := setupAutoAuditPatrol(fl, eventbus.NewBus(&eventbus.Options{}), nil, nil); !strings.HasPrefix(got, "state-error(") {
		t.Fatalf("相对路径应显式拒绝，实际 %q", got)
	}
}
