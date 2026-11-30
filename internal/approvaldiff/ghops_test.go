package approvaldiff

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type fakeGHOps struct {
	ops    []string
	lastOp string
	lastP  map[string]any
	out    []byte
	err    error
}

func (f *fakeGHOps) Type() string    { return "connectops-gh" }
func (f *fakeGHOps) Version() string { return "test" }
func (f *fakeGHOps) Ops() []string   { return f.ops }
func (f *fakeGHOps) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	f.lastOp = op
	_ = json.Unmarshal(params, &f.lastP)
	return f.out, f.err
}
func (f *fakeGHOps) Probe(ctx context.Context) error { return nil }

func withGHConnector(t *testing.T, f *fakeGHOps) {
	t.Helper()
	prev, had := connectors.LookupOpsConnector("connectops-gh")
	connectors.RegisterOpsConnector(f)
	t.Cleanup(func() {
		if had {
			connectors.RegisterOpsConnector(prev)
		}
	})
}

func TestIssueListViaOpsUsesConnector(t *testing.T) {
	f := &fakeGHOps{ops: []string{"issue-list", "issue-get"}, out: []byte(`[{"number":7,"title":"t","body":"b"}]`)}
	withGHConnector(t, f)
	raw := ghIssueListViaOps(context.Background(), "org/repo")
	if len(raw) == 0 || string(raw) != string(f.out) {
		t.Fatalf("应原样返回连接器回执: %s", raw)
	}
	if f.lastOp != "issue-list" || f.lastP["owner"] != "org" || f.lastP["repo"] != "repo" || f.lastP["state"] != "open" {
		t.Fatalf("参数错误: op=%s params=%v", f.lastOp, f.lastP)
	}
}

func TestIssueGetViaOpsUsesConnector(t *testing.T) {
	f := &fakeGHOps{ops: []string{"issue-get"}, out: []byte(`{"title":"t","body":"b"}`)}
	withGHConnector(t, f)
	raw := ghIssueGetViaOps(context.Background(), "repo", "12")
	if len(raw) == 0 || f.lastOp != "issue-get" || f.lastP["number"] != "12" {
		t.Fatalf("issue-get 未走连接器: op=%s p=%v raw=%s", f.lastOp, f.lastP, raw)
	}
}

func TestOpsAbsentReturnsNilNoREST(t *testing.T) {
	f := &fakeGHOps{ops: []string{"issue-close"}} // issue-list 未声明
	withGHConnector(t, f)
	if raw := ghIssueListViaOps(context.Background(), "repo"); raw != nil {
		t.Fatalf("op 缺席应返回 nil: %s", raw)
	}
	if f.lastOp != "" {
		t.Fatalf("op 缺席不应调用连接器: %s", f.lastOp)
	}
}

func TestGeneratorIssueBatchViaOps(t *testing.T) {
	f := &fakeGHOps{ops: []string{"issue-list"}, out: []byte(`[{"number":9,"title":"修复标题","body":"正文","labels":[{"name":"needs-triage"}]}]`)}
	withGHConnector(t, f)
	g := &Generator{}
	r := &Runner{G: g}
	// issueBatch 先查 memo（缺席）→ ghListIssues（connector）
	raw := r.issueBatch(context.Background(), structRun("repo"))
	var rows []struct {
		Key   string `json:"key"`
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 || rows[0].Key != "9" || rows[0].Body != "正文" {
		t.Fatalf("批量数据未走连接器全文: %s %v", raw, err)
	}
}

func structRun(involved string) workflow.RunRecord {
	return workflow.RunRecord{Run: 1, Involved: involved}
}
