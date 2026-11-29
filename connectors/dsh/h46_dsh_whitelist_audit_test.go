// h46_dsh_whitelist_audit_test.go —— H6/A3：dsh 白名单闸与每次调用审计。
// 机械锚：白名单内=直 exec+审计 allowed；白名单外=ApprovalNeeded 人审且零执行；
// 审计口缺席/失败=fail-closed；ops DB event_log 有可回查判定行。
package dsh

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
)

type h46AuditSink struct {
	records []AuditRecord
	err     error
}

func (f *h46AuditSink) Record(_ context.Context, r AuditRecord) error {
	if f.err != nil {
		return f.err
	}
	f.records = append(f.records, r)
	return nil
}

type h46DshRunner struct {
	calls [][]string
	out   []byte
	err   error
}

func (f *h46DshRunner) Run(_ context.Context, binary string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{binary}, args...))
	return f.out, f.err
}

func h46Params(argv ...string) []byte {
	b, _ := json.Marshal(ExecParams{Argv: argv, PermissionMode: "danger-full-access", TaskID: "task-h46", SessionID: "sess-h46"})
	return b
}

func TestH46DshWhitelistAllowsExactArgvAndAudits(t *testing.T) {
	sink, runner := &h46AuditSink{}, &h46DshRunner{out: []byte("dsh 1.0\n")}
	c := New(WithAuditSink(sink), WithRunner(runner))
	out, err := c.Invoke(context.Background(), OpExec, h46Params("dsh", "--version"))
	if err != nil {
		t.Fatalf("白名单内命令应执行: %v", err)
	}
	if !strings.Contains(string(out), "dsh 1.0") || len(runner.calls) != 1 {
		t.Fatalf("白名单内应直 exec 一次，得 out=%s calls=%+v", out, runner.calls)
	}
	if len(sink.records) != 1 || sink.records[0].Decision != DecisionAllowed ||
		sink.records[0].TaskID != "task-h46" || sink.records[0].PermissionMode != "danger-full-access" {
		t.Fatalf("审计须随行主体/任务/权限档，得 %+v", sink.records)
	}
}

func TestH46DshOutOfWhitelistApprovalNeededNoExec(t *testing.T) {
	sink, runner := &h46AuditSink{}, &h46DshRunner{out: []byte("should not run")}
	c := New(WithAuditSink(sink), WithRunner(runner))
	for _, argv := range [][]string{
		{"git", "push", "--force"},
		{"dsh", "--version", "&&", "rm", "-rf", "/"}, // shell 注入串单参数也不得匹配白名单
		{"rm", "-rf", "/tmp"},
		{},
	} {
		_, err := c.Invoke(context.Background(), OpExec, h46Params(argv...))
		if !errors.Is(err, ErrApprovalNeeded) || Decision(err) != DecisionApprovalNeeded {
			t.Fatalf("白名单外须 ErrApprovalNeeded，argv=%v err=%v", argv, err)
		}
	}
	if len(runner.calls) != 0 {
		t.Fatalf("白名单外不得触达执行器，得 %+v", runner.calls)
	}
	if len(sink.records) != 4 {
		t.Fatalf("每次调用（含被拒）都要审计，得 %d 行", len(sink.records))
	}
	for _, r := range sink.records {
		if r.Decision != DecisionApprovalNeeded || r.Reason == "" {
			t.Fatalf("被拒审计须带判定与理由，得 %+v", r)
		}
	}
}

func TestH46DshAuditFailClosed(t *testing.T) {
	runner := &h46DshRunner{out: []byte("should not run")}
	c := New(WithRunner(runner)) // 无审计口
	if _, err := c.Invoke(context.Background(), OpExec, h46Params("dsh", "--version")); err == nil ||
		!strings.Contains(err.Error(), "审计口未装配") {
		t.Fatalf("审计缺席须拒绝执行，得 %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("审计缺席不得执行命令，得 %+v", runner.calls)
	}

	failing := &h46AuditSink{err: errors.New("ops DB down")}
	c2 := New(WithAuditSink(failing), WithRunner(runner))
	if _, err := c2.Invoke(context.Background(), OpExec, h46Params("dsh", "--version")); err == nil ||
		!strings.Contains(err.Error(), "ops DB down") {
		t.Fatalf("审计写失败须拒绝执行，得 %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("审计写失败不得执行命令，得 %+v", runner.calls)
	}
}

func TestH46DshAuditsIntoOpsDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ops.db")
	store, err := opslog.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c := New(WithAuditSink(NewOpsAuditSink(store, "tester")), WithRunner(&h46DshRunner{out: []byte("ok")}))
	ctx := context.Background()
	if _, err := c.Invoke(ctx, OpExec, h46Params("dsh", "--version")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Invoke(ctx, OpExec, h46Params("git", "push")); !errors.Is(err, ErrApprovalNeeded) {
		t.Fatal(err)
	}
	if _, err := c.Invoke(ctx, OpExec, []byte(`{oops`)); err == nil {
		t.Fatal("参数不可解析须显式失败")
	}
	rows, err := store.QueryEvents(opslog.EventQuery{Type: AuditEventType, Limit: 10})
	if err != nil || len(rows) != 3 {
		t.Fatalf("ops DB 应有 3 条 dsh 调用审计，得 %d err=%v", len(rows), err)
	}
	joined := ""
	for _, r := range rows {
		joined += r.DedupKey + "\n"
		if r.Source != "connector" || r.Involved != "ConnectorOps/dsh" || r.EventID == "" {
			t.Fatalf("审计行字段不全: %+v", r)
		}
	}
	for _, want := range []string{DecisionAllowed, DecisionApprovalNeeded, DecisionInvalid, "--version", "push"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("审计行缺 %q，得 %s", want, joined)
		}
	}
}

func TestH46DshConfigAllowOverride(t *testing.T) {
	sink, runner := &h46AuditSink{}, &h46DshRunner{out: []byte("echo ok")}
	c := New(WithAuditSink(sink), WithRunner(runner))
	if err := c.ApplyConfig([]byte(`{"allow":[["echo","ok"]]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Invoke(context.Background(), OpExec, h46Params("echo", "ok")); err != nil {
		t.Fatalf("覆写白名单内命令应可执行: %v", err)
	}
	if _, err := c.Invoke(context.Background(), OpExec, h46Params("dsh", "--version")); !errors.Is(err, ErrApprovalNeeded) {
		t.Fatalf("覆写后旧白名单项须失效: %v", err)
	}
	if err := c.ApplyConfig([]byte(`{"allow":[]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Invoke(context.Background(), OpExec, h46Params("echo", "ok")); !errors.Is(err, ErrApprovalNeeded) {
		t.Fatalf("空白名单=全部人审: %v", err)
	}
}

func TestH46DshRegisteredAsBuiltin(t *testing.T) {
	c, ok := connectors.LookupOpsConnector(TypeName)
	if !ok || !connectors.HasOp(c, OpExec) {
		t.Fatal("dsh 未注册为 builtin OpsConnector 或缺 exec op（A1/A3 承诺落空）")
	}
}
