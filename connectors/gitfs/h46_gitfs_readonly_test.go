// h46_gitfs_readonly_test.go —— H6/A1：gitfs 默认 op 只读探活常绿面。
// 机械锚：固定 argv、只含 rev-parse/status；写动词与路径逃逸一律拒绝。
package gitfs

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

type h46GitRunner struct {
	calls [][]string
	out   []byte
	err   error
}

func (f *h46GitRunner) Run(_ context.Context, binary string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{binary}, args...))
	return f.out, f.err
}

func h46NewGit(t *testing.T, r Runner) *Connector {
	t.Helper()
	c := New(WithRunner(r))
	if err := c.ApplyConfig([]byte(`{"root":"/tmp/h46-gitfs-repo"}`)); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestH46GitfsReadOnlyProbeStatus(t *testing.T) {
	r := &h46GitRunner{out: []byte(" M doc.md\n")}
	c := h46NewGit(t, r)
	ctx := context.Background()
	if err := c.Probe(ctx); err != nil {
		t.Fatalf("probe 应常绿: %v", err)
	}
	out, err := c.Invoke(ctx, OpStatus, nil)
	if err != nil {
		t.Fatalf("status 应可执行: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil || !got["ok"].(bool) ||
		!strings.Contains(got["output"].(string), "doc.md") {
		t.Fatalf("status 结果应带只读输出，得 %s err=%v", out, err)
	}
	if len(r.calls) != 2 {
		t.Fatalf("应恰两次固定 argv 调用，得 %+v", r.calls)
	}
	for _, call := range r.calls {
		if len(call) < 4 || call[0] != "git" || call[1] != "-C" || call[2] != "/tmp/h46-gitfs-repo" {
			t.Fatalf("调用须为 git -C <root> <只读子命令>，得 %+v", call)
		}
		if call[3] != "rev-parse" && call[3] != "status" {
			t.Fatalf("只读闸外子命令被执行: %+v", call)
		}
	}
}

func TestH46GitfsRejectsWriteOpsAndPathEscape(t *testing.T) {
	r := &h46GitRunner{out: []byte("ok")}
	c := h46NewGit(t, r)
	ctx := context.Background()
	for _, op := range []string{"commit", "push", "checkout", "reset", "clean", "restore", "add", "gc"} {
		if _, err := c.Invoke(ctx, op, nil); err == nil {
			t.Fatalf("写 op %q 不得可执行（文档轨写走人审+Apply）", op)
		}
	}
	for _, params := range []string{`{"subdir":"../../etc"}`, `{"subdir":"/etc"}`, `{"subdir":"a/../../../b"}`} {
		if _, err := c.Invoke(ctx, OpStatus, []byte(params)); err == nil {
			t.Fatalf("路径逃逸参数须拒绝: %s", params)
		}
	}
	if len(r.calls) != 0 {
		t.Fatalf("拒绝路径不得触达执行器，得 %+v", r.calls)
	}
	if err := c.ApplyConfig([]byte(`{"root":"relative/path"}`)); err == nil {
		t.Fatal("root 须绝对路径（不猜测 cwd）")
	}
}

func TestH46GitfsProbeFailureVisible(t *testing.T) {
	c := h46NewGit(t, &h46GitRunner{err: errors.New("not a worktree")})
	if err := c.Probe(context.Background()); err == nil || !strings.Contains(err.Error(), "not a worktree") {
		t.Fatalf("探活失败须显式可见，不得冒充常绿: %v", err)
	}
}

func TestH46GitfsRegisteredAsBuiltin(t *testing.T) {
	c, ok := connectors.LookupOpsConnector(TypeName)
	if !ok {
		t.Fatal("gitfs 未注册为 builtin OpsConnector（A1 常绿承诺落空）")
	}
	ops := c.Ops()
	if len(ops) != 2 || !connectors.HasOp(c, OpProbe) || !connectors.HasOp(c, OpStatus) {
		t.Fatalf("gitfs 声明集应仅 probe/status，得 %v", ops)
	}
}
