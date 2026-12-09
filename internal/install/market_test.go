package install

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// marketTestIndex #416 验收样例：connectops-codex（fio_market issue#1 在架）+ gh 种子条目。
const marketTestIndex = `schemaVersion: 1
updatedAt: "2026-12-09T03:44:41Z"
items:
  - name: connectops-codex
    category: ops
    type: connector
    origin: official
    package: github.com/friddle-self-recursive-agent/connectops-codex
    version: v0.1.0
    digest: 4ff757c14595bafb68727f720e52c368ec237cafb038ea33e937a8232f966864
    entry: ops/connectops-codex.md
    description: Codex CLI 运行面 + AuthOps 终端授权编排
    submittedBy: "1"
    serves: [codex-terminal, auth-orchestration]
  - name: connectops-gh
    category: ops
    type: connector
    origin: builtin
    package: github.com/friddle-self-recursive-agent/connectops-gh
    version: v0.1.0
    entry: ops/connectops-gh.md
    description: gh issue/仓库操作连接器
`

// marketServer 本地 market 假源（index + 组件仓 clone 的 git 词形替换——Runner 注入不真 clone）。
func marketServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/index.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(marketTestIndex))
	})
	return httptest.NewServer(mux)
}

// fakeRunner 记录命令词（不真执行——git clone 只记词）；遇到要读组件仓的步骤由 fixture 目录供料。
func fakeRunner(log *[]string, cloneDir func(name string) string) Runner {
	return func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		*log = append(*log, name+" "+strings.Join(args, " "))
		// git clone https://github.com/x/y.git <dir> → 预置组件仓 fixture（service.yaml+scheme.yaml）
		if name == "git" && args[0] == "clone" && len(args) == 3 {
			src := cloneDir(filepath.Base(args[2]))
			if src != "" {
				_ = os.MkdirAll(args[2], 0o755)
				raw, _ := os.ReadFile(filepath.Join(src, "service.yaml"))
				_ = os.WriteFile(filepath.Join(args[2], "service.yaml"), raw, 0o644)
				sch, _ := os.ReadFile(filepath.Join(src, "scheme.yaml"))
				_ = os.WriteFile(filepath.Join(args[2], "scheme.yaml"), sch, 0o644)
			}
		}
		return []byte("ok"), nil
	}
}

// fixtureRepo codex 样例组件仓（依赖树：codex must → gotty/tmux optional + auth）。
func fixtureRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "service.yaml"), []byte(`apiVersion: core/v1
kind: ConnectorOps
metadata: {name: connectops-codex, scope: global}
spec:
  repo: github.com/friddle-self-recursive-agent/connectops-codex
  objects: [scheme.yaml]
`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "scheme.yaml"), []byte(`apiVersion: core/v1
kind: ConnectorOps
metadata: {name: connectops-codex, scope: global}
spec:
  requires:
    - {type: cli, name: codex, level: must}
    - {type: cli, name: gotty, level: optional}
    - {type: auth, name: codex-auth, secretRef: secret:codex/auth}
`), 0o644)
	return dir
}

// TestComponentInstallHappyPath 全链走查：lookup→clone→落位（依赖树逐项回执）→落账。
func TestComponentInstallHappyPath(t *testing.T) {
	srv := marketServer(t)
	defer srv.Close()
	var log []string
	root := t.TempDir()
	fix := fixtureRepo(t)
	in := New(Options{
		Execute:    true,
		SkipRuntime: true,
		SkipObjects: true, // cored 缺席——对象落位面另测；本测断言依赖树+台账链
		CloneRoot:  root,
		IndexURL:   srv.URL + "/index.json",
		LedgerPath: filepath.Join(root, "ledger.jsonl"),
		Runner:     fakeRunner(&log, func(name string) string { return fix }),
		LookPath:   func(string) (string, error) { return "/bin/true", nil }, // 探活确定性：不依赖宿主真装了 codex
		Now:        func() time.Time { return time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC) },
	})
	rep, err := in.Run(ctxBG(), []scheme.RequireDecl{
		{Type: scheme.RequireTypeComponent, From: "market", Key: "connectops-codex"},
	})
	if err != nil {
		t.Fatalf("component-install 应过（codex CLI 本机在位与否不影响回执链——依赖树 optional 不阻塞）: %v\n%+v", err, rep)
	}
	kinds := map[string]Step{}
	for _, s := range rep.Steps {
		kinds[s.Kind] = s
	}
	if s := kinds["market-lookup"]; s.Status != "done" || !strings.Contains(s.Detail, "connectops-codex") {
		t.Fatalf("market-lookup 步回执不符: %+v", s)
	}
	cloneHit := false
	for _, l := range log {
		if strings.HasPrefix(l, "git clone https://github.com/friddle-self-recursive-agent/connectops-codex.git") {
			cloneHit = true
		}
	}
	if !cloneHit {
		t.Fatalf("应有 https 词形 clone 命令: %v", log)
	}
	tree := kinds["requires-tree"]
	if tree.Status != "done" || !strings.Contains(tree.Detail, "cli:codex") {
		t.Fatalf("依赖树步回执不符: %+v", tree)
	}
	ledger := kinds["ledger"]
	if ledger.Status != "done" || !strings.Contains(ledger.Detail, "v0.1.0") {
		t.Fatalf("落账步回执不符: %+v", ledger)
	}
	if !LedgerContains(filepath.Join(root, "ledger.jsonl"), "connectops-codex") {
		t.Fatal("台账应在账（HasComponent 探活缺省实现）")
	}
}

// TestComponentInstallLookupMiss 查无条目=显式 failed（不猜来源）。
func TestComponentInstallLookupMiss(t *testing.T) {
	srv := marketServer(t)
	defer srv.Close()
	var log []string
	root := t.TempDir()
	in := New(Options{
		Execute: true, CloneRoot: root, IndexURL: srv.URL + "/index.json",
		LedgerPath: filepath.Join(root, "ledger.jsonl"),
		Runner:     fakeRunner(&log, func(string) string { return "" }),
	})
	rep, err := in.Run(ctxBG(), []scheme.RequireDecl{
		{Type: scheme.RequireTypeComponent, From: "market", Key: "no-such-key"},
	})
	if err == nil {
		t.Fatalf("查无条目应失败: %+v", rep)
	}
	found := false
	for _, s := range rep.Steps {
		if s.Kind == "market-lookup" && s.Status == "failed" && strings.Contains(s.Detail, "no-such-key") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应有 market-lookup failed 回执: %+v", rep.Steps)
	}
}

// TestComponentInstallDryRun 干跑：只出计划不落动作（缺省词形）。
func TestComponentInstallDryRun(t *testing.T) {
	srv := marketServer(t)
	defer srv.Close()
	var log []string
	root := t.TempDir()
	in := New(Options{CloneRoot: root, IndexURL: srv.URL + "/index.json",
		Runner: fakeRunner(&log, func(string) string { return "" })})
	rep, err := in.Run(ctxBG(), []scheme.RequireDecl{
		{Type: scheme.RequireTypeComponent, From: "market", Key: "connectops-codex"},
	})
	if err != nil {
		t.Fatalf("干跑不应失败: %v", err)
	}
	for _, s := range rep.Steps {
		if s.Status == "done" {
			t.Fatalf("干跑不得有 done 步: %+v", rep.Steps)
		}
	}
	if len(log) != 0 {
		t.Fatalf("干跑不得执行命令: %v", log)
	}
}

func ctxBG() context.Context { return context.Background() }
