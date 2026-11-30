// patrolauto_test.go —— cored 装配半边测试：缺省关断/草稿装配状态锚/非法 seen 路径显式拒绝。
// 不启动定时器、不发 HTTP、不写 GitHub。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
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

// fakeGHOpsConnector issue-list 假连接器（只在本测试进程注册，零真实 HTTP/GitHub）。
type fakeGHOpsConnector struct {
	raw string
	err error
}

func (f *fakeGHOpsConnector) Type() string    { return "connectops-gh" }
func (f *fakeGHOpsConnector) Version() string { return "test" }
func (f *fakeGHOpsConnector) Ops() []string   { return []string{"issue-list"} }
func (f *fakeGHOpsConnector) Probe(context.Context) error {
	return nil
}
func (f *fakeGHOpsConnector) Invoke(_ context.Context, op string, params []byte) ([]byte, error) {
	if op != "issue-list" {
		return nil, errors.New("unexpected op " + op)
	}
	var req map[string]any
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, err
	}
	if req["state"] != "open" {
		return nil, errors.New("missing state=open")
	}
	if f.err != nil {
		return nil, f.err
	}
	return []byte(f.raw), nil
}

// TestOpenIncubationIssuesFiltersAndSorts 客户端二次过滤 state/labels + 号码升序（防连接器忽略筛选参数）。
func TestOpenIncubationIssuesFiltersAndSorts(t *testing.T) {
	connectors.RegisterOpsConnector(&fakeGHOpsConnector{raw: `{"count":4,"items":[
		{"number":126,"state":"open","labels":["needs-triage"]},
		{"number":108,"state":"OPEN","labels":["needs-triage","bug"]},
		{"number":112,"state":"closed","labels":["needs-triage"]},
		{"number":114,"state":"open","labels":["bug"]}
	]}`})
	refs, err := openIncubationIssues(context.Background(), "org", "repo")
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{108, 126}; !reflect.DeepEqual(refs, want) {
		t.Fatalf("refs=%v 期望 %v", refs, want)
	}
}

// TestOpenIncubationIssuesInvokeErrorVisible 连接器调用失败显式上报（调用方据此零补发）。
func TestOpenIncubationIssuesInvokeErrorVisible(t *testing.T) {
	connectors.RegisterOpsConnector(&fakeGHOpsConnector{err: errors.New("gh down")})
	if _, err := openIncubationIssues(context.Background(), "org", "repo"); err == nil || !strings.Contains(err.Error(), "gh down") {
		t.Fatalf("调用失败应可见，err=%v", err)
	}
}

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
