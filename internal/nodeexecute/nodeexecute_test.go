// nodeexecute_test.go —— NodeExecuteOps 三型执行面验收：builtin / script / generated
// （产物归档 storages/node-executes/<name>/<sha> 幂等复用、sha 入回执）。
package nodeexecute

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateModes(t *testing.T) {
	base := NodeExecuteOps{Name: "lint-quick", Implementation: Implementation{Type: ImplScript,
		Script: ScriptSpec{Runtime: "bash", Body: `printf '{}'`}}}
	if err := base.Validate(); err != nil {
		t.Fatalf("合法声明被拒: %v", err)
	}
	if mode := base.EffectiveSchemeMode(); mode != ModeOptional {
		t.Fatalf("缺省 schemeMode=%s，欲 optional", mode)
	}
	base.SchemeMode = ModeRequired
	if err := base.Validate(); err == nil || !strings.Contains(err.Error(), "schemeRef") {
		t.Fatalf("required 缺 schemeRef 应拒，得 %v", err)
	}
	base.SchemeMode = "maybe"
	if err := base.Validate(); err == nil || !strings.Contains(err.Error(), "required|optional|skip") {
		t.Fatalf("非法 schemeMode 应拒，得 %v", err)
	}
}

func TestBuiltinAndScript(t *testing.T) {
	r := NewRunner("")
	r.RegisterBuiltin("echo", "run", func(_ context.Context, _ string, in json.RawMessage) (json.RawMessage, error) {
		return in, nil
	})
	if err := r.Register(NodeExecuteOps{Name: "echo", Implementation: Implementation{Type: ImplBuiltin}, Ops: []string{"run"}}); err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background(), "echo", "run", json.RawMessage(`{"decision":"go"}`))
	if !res.OK || res.SHA == "" || res.Decision != "go" {
		t.Fatalf("builtin 执行结果: %+v", res)
	}

	if err := r.Register(NodeExecuteOps{Name: "sh", Implementation: Implementation{Type: ImplScript,
		Script: ScriptSpec{Runtime: "bash", Sandbox: SandboxHost, Body: `printf '{"from":"script"}'`}}, Ops: []string{"run"}}); err != nil {
		t.Fatal(err)
	}
	res = r.Run(context.Background(), "sh", "run", nil)
	if !res.OK || !strings.Contains(string(res.Output), "script") || res.SHA == "" {
		t.Fatalf("script 执行结果: %+v", res)
	}
}

func TestGeneratedArchiveReuse(t *testing.T) {
	archive := t.TempDir()
	r := NewRunner(archive)
	spec := NodeExecuteOps{Name: "gen-lint", Scope: "systems/developer-system",
		SchemeMode:     ModeSkip,
		Implementation: Implementation{Type: ImplGenerated, Generated: GeneratedSpec{SpecRef: "issue-59"}},
		Ops:            []string{"run"},
	}
	if err := r.Register(spec); err != nil {
		t.Fatal(err)
	}
	calls := 0
	r.SetGenerator(func(_ context.Context, name, op string, s NodeExecuteOps) (*Artifact, error) {
		calls++
		return &Artifact{Name: name, Op: op, Runtime: "bash", Body: `printf '{"from":"generated"}'`}, nil
	})
	first := r.Run(context.Background(), "gen-lint", "run", nil)
	if !first.OK || first.Reused || first.SHA == "" || calls != 1 {
		t.Fatalf("首次 generated: %+v calls=%d", first, calls)
	}
	if _, err := os.Stat(filepath.Join(archive, "gen-lint", first.SHA)); err != nil {
		t.Fatalf("产物未归档到 <name>/<sha>: %v", err)
	}
	second := r.Run(context.Background(), "gen-lint", "run", nil)
	if !second.OK || !second.Reused || second.SHA != first.SHA || calls != 1 {
		t.Fatalf("复用未命中（应不再调生成器）: %+v calls=%d", second, calls)
	}
}

func TestGeneratedWithoutGeneratorVisible(t *testing.T) {
	r := NewRunner(t.TempDir())
	if err := r.Register(NodeExecuteOps{Name: "g", Implementation: Implementation{Type: ImplGenerated,
		Generated: GeneratedSpec{SpecRef: "x"}}, Ops: []string{"run"}}); err != nil {
		t.Fatal(err)
	}
	res := r.Run(context.Background(), "g", "run", nil)
	if res.OK || !strings.Contains(res.Error, "生成器") {
		t.Fatalf("缺生成器应显式失败: %+v", res)
	}
}
