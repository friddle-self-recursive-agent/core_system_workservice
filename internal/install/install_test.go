package install

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestRunCLIMissingDryRun(t *testing.T) {
	look := func(name string) (string, error) {
		if name == "apt-get" {
			return "/usr/bin/apt-get", nil
		}
		return "", errors.New("not found")
	}
	in := New(Options{LookPath: look})
	rep, err := in.Run(context.Background(), []scheme.RequireDecl{{
		Type: scheme.RequireTypeCLI, Name: "docker.io", Version: ">=24", Level: scheme.RequireLevelMust,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Steps) != 1 || rep.Steps[0].Status != "planned" {
		t.Fatalf("干跑应只出 planned 步骤: %+v", rep.Steps)
	}
	want := "apt-get install"
	if runtime.GOOS == "darwin" {
		want = "brew install --cask docker"
	}
	if !strings.Contains(rep.Steps[0].Action, want) {
		t.Fatalf("应给平台安装命令: %+v", rep.Steps[0])
	}
	if rep.Satisfied {
		t.Fatal("干跑不该谎称已满足")
	}
}

func TestRunConnectOpsExecute(t *testing.T) {
	// 健康检查 + cored apply 共用一台假服务。
	var applied []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			io.WriteString(w, `{"status":"ok"}`)
		case "/v1/apply":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			applied = append(applied, body)
			io.WriteString(w, `{"action":"create","rv":1}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	repoDir := filepath.Join(root, "chrome-driverless")
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repoDir, "objects"), 0o755); err != nil {
		t.Fatal(err)
	}
	serviceYAML := "apiVersion: core/v1\nkind: ConnectorService\nmetadata: {name: chrome-driverless}\n" +
		"spec:\n  connector: chrome-driverless-ops\n  repo: github.com/friddle/chrome-driverless\n" +
		"  build: {package: ./cmd/chrome-driverless-ops, binary: chrome-driverless-ops}\n" +
		"  runtime:\n    kind: docker\n    image: ghcr.io/friddle/chrome-driverless:latest\n" +
		"    container: chrome-driverless\n    restart: unless-stopped\n    ports: [127.0.0.1:9223:9223]\n" +
		"    health: {url: \"" + srv.URL + "/health\", timeoutSec: 5}\n" +
		"  objects: [objects/connectorops-chrome-driverless-ops.yaml]\n"
	if err := os.WriteFile(filepath.Join(repoDir, "service.yaml"), []byte(serviceYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	obj := "apiVersion: core/v1\nkind: ConnectorOps\nmetadata: {name: chrome-driverless-ops, scope: global}\nspec:\n  workservice: chrome-driverless\n  ops: [screenshot]\n"
	if err := os.WriteFile(filepath.Join(repoDir, "objects", "connectorops-chrome-driverless-ops.yaml"), []byte(obj), 0o644); err != nil {
		t.Fatal(err)
	}

	binDir := filepath.Join(root, "bin")
	var ran []string
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		switch {
		case name == "git" && args[0] == "fetch", name == "git" && args[0] == "pull":
			return []byte("ok"), nil
		case name == "go" && args[0] == "build":
			out := args[2] // -o <path>
			return []byte(""), os.WriteFile(out, []byte("binary"), 0o755)
		case name == "docker" && args[0] == "inspect":
			return nil, errors.New("not found")
		case name == "docker" && args[0] == "run":
			return []byte("container-id\n"), nil
		default:
			return nil, errors.New("unexpected command: " + name + " " + strings.Join(args, " "))
		}
	}
	in := New(Options{
		Execute: true, CloneRoot: root, BinDir: binDir, CoredURL: srv.URL,
		FieldManager: "task:global/req-chrome-driverless-ops", Runner: run,
		LookPath: func(string) (string, error) { return "/usr/bin/docker", nil },
	})
	rep, err := in.Run(context.Background(), []scheme.RequireDecl{{
		Type: scheme.RequireTypeConnectOps, Name: "github.com/friddle/chrome-driverless", Level: scheme.RequireLevelMust,
	}})
	if err != nil {
		t.Fatalf("安装失败: %v (steps=%+v)", err, rep.Steps)
	}
	if len(applied) != 1 {
		t.Fatalf("apply 调用 %d 次，期望 1", len(applied))
	}
	if applied[0]["fieldManager"] != "task:global/req-chrome-driverless-ops" {
		t.Fatalf("fieldManager 透传错: %v", applied[0])
	}
	if !strings.Contains(applied[0]["content"].(string), "chrome-driverless-ops") {
		t.Fatalf("apply content 错: %v", applied[0])
	}
	if _, err := os.Stat(filepath.Join(binDir, "chrome-driverless-ops")); err != nil {
		t.Fatalf("CLI 二进制未落盘: %v", err)
	}
	var sawDockerRun, sawHealth bool
	for _, s := range rep.Steps {
		if s.Kind == "runtime" && s.Status == "done" && strings.Contains(s.Action, "docker run") {
			sawDockerRun = true
		}
		if s.Kind == "health" && s.Status == "done" {
			sawHealth = true
		}
		if s.Status == "failed" {
			t.Fatalf("步骤失败: %+v", s)
		}
	}
	if !sawDockerRun || !sawHealth {
		t.Fatalf("缺 runtime/health 证据: %+v", rep.Steps)
	}
	_ = ran
}

func TestRunExecuteOptionalMissingNotFailing(t *testing.T) {
	look := func(string) (string, error) { return "", errors.New("not found") }
	in := New(Options{Execute: true, LookPath: look})
	rep, err := in.Run(context.Background(), []scheme.RequireDecl{
		{Type: scheme.RequireTypeCLI, Name: "lark-cli", Level: scheme.RequireLevelOptional},
		{Type: scheme.RequireTypeCLI, Name: "go", Level: scheme.RequireLevelDisable},
	})
	if err != nil {
		t.Fatalf("optional/disable 缺失不该真装失败: %v", err)
	}
	if !rep.Satisfied {
		t.Fatal("可选依赖缺失不应判 require 未满足")
	}
	for _, s := range rep.Steps {
		if s.Status != "skipped" || !strings.Contains(s.Detail, "不安装") {
			t.Fatalf("可选依赖缺失应显式跳过不装: %+v", s)
		}
	}
}

func TestRequiresFromDoc(t *testing.T) {
	plain := []byte("apiVersion: core/v1\nkind: ConnectorOps\nmetadata: {name: x, scope: global}\nspec:\n  requires:\n    - {type: cli, name: docker.io}\n")
	if got := RequiresFromDoc(plain); len(got) != 1 || got[0].Name != "docker.io" {
		t.Fatalf("纯 YAML 解析错: %+v", got)
	}
	fm := []byte("---\napiVersion: core/v1\nkind: ConnectorOps\nmetadata: {name: x, scope: global}\nspec:\n  requires:\n    - {type: connectOps, name: github.com/a/b}\n---\n# body\n")
	if got := RequiresFromDoc(fm); len(got) != 1 || got[0].Type != scheme.RequireTypeConnectOps {
		t.Fatalf("frontmatter 解析错: %+v", got)
	}
}

func TestReadServiceManifest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "service.yaml")
	os.WriteFile(path, []byte("spec:\n  repo: github.com/a/b\n  runtime: {kind: docker, image: img}\n"), 0o644)
	mf, err := ReadServiceManifest(path)
	if err != nil || mf.Spec.Repo != "github.com/a/b" {
		t.Fatalf("解析失败: %v %+v", err, mf)
	}
	os.WriteFile(path, []byte("spec: {}\n"), 0o644)
	if _, err := ReadServiceManifest(path); err == nil {
		t.Fatal("空清单应显式失败")
	}
	if _, err := ReadServiceManifest(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("缺文件应显式失败")
	}
}

func TestParseObjectKey(t *testing.T) {
	key, err := parseObjectKey([]byte("---\nkind: ConnectorOps\nmetadata: {name: chrome-driverless-ops, scope: global}\nspec: {}\n---\n"))
	if err != nil || key.Kind != "ConnectorOps" || key.Scope != "global" || key.Name != "chrome-driverless-ops" {
		t.Fatalf("key 解析错: %v %+v", err, key)
	}
	if _, err := parseObjectKey([]byte("kind: X\n")); err == nil {
		t.Fatal("缺 metadata.name 应报错")
	}
}
