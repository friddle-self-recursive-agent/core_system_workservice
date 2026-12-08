package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func makeTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 验收 1：默认 connectors 清单含 official 与 thirdParty 两段，来源词形为 official|third-party，
// 且第三方 connectops-ldap 默认 enabled=true、bundledInImage=true。
func TestDefaultConnectorsManifestIncludesLDAPThirdParty(t *testing.T) {
	m, err := DefaultConnectorsManifest()
	if err != nil {
		t.Fatalf("默认清单应合法: %v", err)
	}
	if len(m.Spec.Official) == 0 {
		t.Fatal("official 段不应为空")
	}
	if len(m.Spec.ThirdParty) == 0 {
		t.Fatal("thirdParty 段不应为空")
	}
	for _, e := range m.Spec.Official {
		if e.Source != SourceOfficial {
			t.Fatalf("official 段 %s source=%q 非法", e.Name, e.Source)
		}
	}
	var ldap *ConnectorEntry
	for i := range m.Spec.ThirdParty {
		e := &m.Spec.ThirdParty[i]
		if e.Source != SourceThirdParty {
			t.Fatalf("thirdParty 段 %s source=%q 非法", e.Name, e.Source)
		}
		if e.Name == "connectops-ldap" {
			ldap = e
		}
	}
	if ldap == nil {
		t.Fatal("thirdParty 段必须默认包含 connectops-ldap")
	}
	if !ldap.Enabled || !ldap.BundledInImage {
		t.Fatalf("connectops-ldap 必须默认 enabled=true 且 bundledInImage=true: %+v", ldap)
	}
	objYAML := ConnectorOpsObjectYAML(*ldap, "")
	if !strings.Contains(objYAML, "name: connectops-ldap") ||
		!strings.Contains(objYAML, "source: third-party") ||
		!strings.Contains(objYAML, "binary: /usr/local/bin/ldap-cli") {
		t.Fatalf("connectops-ldap 声明对象形态不符:\n%s", objYAML)
	}

	// 非法 source 必须显式拒绝。
	bad := []byte("kind: ConnectorsManifest\nspec:\n  thirdParty:\n    - {name: x, source: unknown, enabled: true}\n")
	if _, err := ParseConnectorsManifest(bad); err == nil {
		t.Fatal("非法 source 必须被拒绝")
	}
}

// 验收 2a：有 release 资产时走 gh-release 快路径，校验 checksum/版本锚并产出同构目录与留痕。
func TestDualPathGHReleaseFastPathAndChecksum(t *testing.T) {
	binPayload := []byte("#!/bin/sh\necho ok\n")
	archive := makeTarGz(t, map[string][]byte{"demo-ops": binPayload})
	archSum := sha256.Sum256(archive)
	archHex := hex.EncodeToString(archSum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/demo-ops/releases/latest":
			_ = json.NewEncoder(w).Encode(ReleaseInfo{
				TagName: "v1.2.3",
				Assets: []ReleaseAsset{
					{Name: "demo-ops_linux_amd64.tar.gz", BrowserDownloadURL: srv.URL + "/dl/demo-ops_linux_amd64.tar.gz"},
					{Name: "checksums.txt", BrowserDownloadURL: srv.URL + "/dl/checksums.txt"},
				},
			})
		case "/dl/demo-ops_linux_amd64.tar.gz":
			_, _ = w.Write(archive)
		case "/dl/checksums.txt":
			_, _ = io.WriteString(w, archHex+"  demo-ops_linux_amd64.tar.gz\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	artDir := filepath.Join(root, "connectors")

	runnerCalled := false
	in := New(Options{
		Execute:         true,
		SkipRuntime:     true,
		SkipObjects:     true,
		RequireChecksum: true,
		CloneRoot:       filepath.Join(root, "src"),
		BinDir:          binDir,
		ArtifactsDir:    artDir,
		GitHubAPIBase:   srv.URL,
		TargetOS:        "linux",
		TargetArch:      "amd64",
		HTTP:            srv.Client(),
		Runner: func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
			runnerCalled = true
			return nil, errors.New("快路径不应调用 clone/build")
		},
	})

	rep, err := in.Run(context.Background(), []scheme.RequireDecl{{
		Type: scheme.RequireTypeConnectOps, Name: "github.com/acme/demo-ops", Level: scheme.RequireLevelMust,
	}})
	if err != nil {
		t.Fatalf("gh-release 直下应成功: %v (steps=%+v)", err, rep.Steps)
	}
	if runnerCalled {
		t.Fatal("有 release 资产时不应触发 clone/build")
	}
	if len(rep.Traces) != 1 || rep.Traces[0].WhichPath != PathGHRelease {
		t.Fatalf("安装留痕应标注 whichPath=gh-release: %+v", rep.Traces)
	}
	if rep.Traces[0].Version != "v1.2.3" || !rep.Traces[0].ChecksumOK {
		t.Fatalf("留痕缺版本锚或校验确认: %+v", rep.Traces[0])
	}
	ver, tr, err := VerifyIsomorphicLayout(artDir, "demo-ops")
	if err != nil {
		t.Fatalf("同构产物校验失败: %v", err)
	}
	if ver.WhichPath != PathGHRelease || tr.WhichPath != PathGHRelease || ver.Version != "v1.2.3" {
		t.Fatalf("同构元数据不符: ver=%+v tr=%+v", ver, tr)
	}
	if got, err := os.ReadFile(filepath.Join(binDir, "demo-ops")); err != nil || !bytes.Equal(got, binPayload) {
		t.Fatalf("BinDir 二进制内容不符: err=%v got=%q", err, got)
	}
}

// 验收 2b：无 release（404）或 checksum 不匹配时自动降级 clone-build（develop default-task），
// 产出与 gh-release 同构的目录布局与 version.json，并标注 whichPath=clone-build 与降级原因。
func TestDualPathFallbackToCloneBuildDevelopDefaultTask(t *testing.T) {
	cases := []struct {
		name           string
		handler        http.HandlerFunc
		wantReasonPart string
	}{
		{
			name: "no-release-404",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.NotFound(w, r)
			},
			wantReasonPart: "404",
		},
		{
			name: "checksum-mismatch-fallback",
			handler: func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/acme/norel-ops/releases/latest":
					_ = json.NewEncoder(w).Encode(ReleaseInfo{
						TagName: "v0.9.0",
						Assets: []ReleaseAsset{
							{Name: "norel-ops_linux_amd64", BrowserDownloadURL: "http://" + r.Host + "/dl/bin", Digest: "sha256:" + strings.Repeat("0", 64)},
						},
					})
				case "/dl/bin":
					_, _ = w.Write([]byte("corrupted-bytes"))
				default:
					http.NotFound(w, r)
				}
			},
			wantReasonPart: "sha256",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()

			root := t.TempDir()
			cloneRoot := filepath.Join(root, "src")
			repoDir := filepath.Join(cloneRoot, "norel-ops")
			if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			_ = os.WriteFile(filepath.Join(repoDir, ".git", "HEAD"), []byte("1234567890abcdef1234567890abcdef12345678\n"), 0o644)
			svcYAML := "apiVersion: core/v1\nkind: ConnectorService\nmetadata: {name: norel-ops}\nspec:\n  repo: github.com/acme/norel-ops\n  build: {package: ./cmd/norel-ops, binary: norel-ops}\n"
			_ = os.WriteFile(filepath.Join(repoDir, "service.yaml"), []byte(svcYAML), 0o644)

			binDir := filepath.Join(root, "bin")
			artDir := filepath.Join(root, "connectors")
			runner := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
				switch {
				case name == "git" && (args[0] == "fetch" || args[0] == "pull"):
					return []byte("ok"), nil
				case name == "go" && args[0] == "build":
					return nil, os.WriteFile(args[2], []byte("built-binary"), 0o755)
				default:
					return nil, errors.New("unexpected: " + name)
				}
			}

			in := New(Options{
				Execute:       true,
				SkipRuntime:   true,
				SkipObjects:   true,
				CloneRoot:     cloneRoot,
				BinDir:        binDir,
				ArtifactsDir:  artDir,
				GitHubAPIBase: srv.URL,
				TargetOS:      "linux",
				TargetArch:    "amd64",
				HTTP:          srv.Client(),
				Runner:        runner,
			})
			rep, err := in.Run(context.Background(), []scheme.RequireDecl{{
				Type: scheme.RequireTypeConnectOps, Name: "github.com/acme/norel-ops", Level: scheme.RequireLevelMust,
			}})
			if err != nil {
				t.Fatalf("降级 clone-build 应成功: %v (steps=%+v)", err, rep.Steps)
			}
			if len(rep.Traces) != 1 {
				t.Fatalf("期望 1 条留痕，得 %+v", rep.Traces)
			}
			tr := rep.Traces[0]
			if tr.WhichPath != PathCloneBuild || tr.TaskWorkflow != DevelopWorkflow {
				t.Fatalf("应标注 whichPath=clone-build 与 workflow=default-task: %+v", tr)
			}
			if !strings.Contains(tr.FallbackReason, tc.wantReasonPart) {
				t.Fatalf("降级原因应含 %q，实得 %q", tc.wantReasonPart, tr.FallbackReason)
			}
			ver, diskTr, err := VerifyIsomorphicLayout(artDir, "norel-ops")
			if err != nil {
				t.Fatalf("编译路同构产物校验失败: %v", err)
			}
			if ver.WhichPath != PathCloneBuild || diskTr.TaskWorkflow != DevelopWorkflow || ver.Version != "git-1234567890ab" {
				t.Fatalf("同构元数据不符: ver=%+v tr=%+v", ver, diskTr)
			}
		})
	}
}

// 验收 3：断网/无 release 情况下，编译路可复用本地源码成功构建（不因 git fetch 断网阻断）。
func TestDualPathOfflineAndNetworkDownCompilePathWorks(t *testing.T) {
	root := t.TempDir()
	cloneRoot := filepath.Join(root, "src")
	repoDir := filepath.Join(cloneRoot, "stand-user-system")
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repoDir, ".git", "HEAD"), []byte("abcdef1234567890abcdef1234567890abcdef12\n"), 0o644)

	binDir := filepath.Join(root, "bin")
	artDir := filepath.Join(root, "connectors")

	// 模拟完全断网：HTTP 不可达 + git fetch 报 network unreachable，但 go build 可在本地编译。
	runner := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && args[0] == "fetch" {
			return []byte("fatal: unable to access github"), errors.New("network unreachable")
		}
		if name == "go" && args[0] == "build" {
			// 验证使用了清单里的 buildPackage ./cmd/ldap-cli（无 service.yaml 也能编）
			if args[3] != "./cmd/ldap-cli" {
				return nil, errors.New("unexpected pkg: " + args[3])
			}
			return nil, os.WriteFile(args[2], []byte("ldap-cli-binary"), 0o755)
		}
		return nil, errors.New("unexpected command: " + name + " " + strings.Join(args, " "))
	}

	// 子例 1：显式 Offline=true，零网络调用。
	inOffline := New(Options{
		Execute:      true,
		Offline:      true,
		SkipRuntime:  true,
		SkipObjects:  true,
		CloneRoot:    cloneRoot,
		BinDir:       binDir,
		ArtifactsDir: artDir,
		Runner:       runner,
	})
	rep, err := inOffline.Run(context.Background(), []scheme.RequireDecl{{
		Type: scheme.RequireTypeConnectOps, Name: "github.com/friddle-self-recursive-agent/stand-user-system", Level: scheme.RequireLevelMust,
	}})
	if err != nil {
		t.Fatalf("离线编译路应可用: %v (steps=%+v)", err, rep.Steps)
	}
	if len(rep.Traces) != 1 || rep.Traces[0].WhichPath != PathCloneBuild || rep.Traces[0].Connector != "connectops-ldap" {
		t.Fatalf("离线编译留痕不符: %+v", rep.Traces)
	}
	if _, _, err := VerifyIsomorphicLayout(artDir, "connectops-ldap"); err != nil {
		t.Fatalf("离线编译产物同构校验失败: %v", err)
	}

	// 子例 2：未显式设 Offline，但 GitHub API 断网不可达且 git fetch 断网 → 仍自动降级复用本地源编译成功。
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedURL := closedSrv.URL
	closedSrv.Close()

	inNetDown := New(Options{
		Execute:       true,
		Offline:       false,
		SkipRuntime:   true,
		SkipObjects:   true,
		CloneRoot:     cloneRoot,
		BinDir:        binDir,
		ArtifactsDir:  artDir,
		GitHubAPIBase: closedURL,
		Runner:        runner,
	})
	rep2, err := inNetDown.Run(context.Background(), []scheme.RequireDecl{{
		Type: scheme.RequireTypeConnectOps, Name: "github.com/friddle-self-recursive-agent/stand-user-system", Level: scheme.RequireLevelMust,
	}})
	if err != nil {
		t.Fatalf("断网自动降级编译路应可用: %v (steps=%+v)", err, rep2.Steps)
	}
	if len(rep2.Traces) != 1 || rep2.Traces[0].WhichPath != PathCloneBuild {
		t.Fatalf("断网降级留痕不符: %+v", rep2.Traces)
	}
}

// 失败词形纪律：gh-release 与 clone-build 两路都失败 → 显式缺口报错，不静默。
func TestDualPathBothFailExplicitGap(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	root := t.TempDir()
	in := New(Options{
		Execute:       true,
		SkipRuntime:   true,
		SkipObjects:   true,
		CloneRoot:     filepath.Join(root, "src"),
		BinDir:        filepath.Join(root, "bin"),
		ArtifactsDir:  filepath.Join(root, "connectors"),
		GitHubAPIBase: srv.URL,
		HTTP:          srv.Client(),
		Runner: func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
			return []byte("git clone permission denied"), errors.New("exit 128")
		},
	})
	rep, err := in.Run(context.Background(), []scheme.RequireDecl{{
		Type: scheme.RequireTypeConnectOps, Name: "github.com/acme/broken-ops", Level: scheme.RequireLevelMust,
	}})
	if err == nil {
		t.Fatal("两路都失败必须显式报错，严禁静默成功")
	}
	if rep == nil || rep.Satisfied {
		t.Fatalf("两路都失败 rep.Satisfied 必须为 false: %+v", rep)
	}
	if len(rep.Traces) != 1 || rep.Traces[0].WhichPath != PathFailed {
		t.Fatalf("两路都失败留痕必须标 whichPath=failed: %+v", rep.Traces)
	}
	if rep.Traces[0].ReleaseError == "" || rep.Traces[0].BuildError == "" {
		t.Fatalf("两路失败留痕必须同时记录 releaseError 与 buildError: %+v", rep.Traces[0])
	}
}

// 验收 1（CLI 安装器侧）：InstallDefaults 默认注册第三方 connectops-ldap（镜像预装或双路补齐）并在册。
func TestInstallDefaultsRegistersThirdPartyLDAP(t *testing.T) {
	var applied []map[string]any
	coredSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/apply" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			applied = append(applied, body)
			_, _ = io.WriteString(w, `{"action":"create","rv":1}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer coredSrv.Close()

	root := t.TempDir()
	// 模拟镜像预装的 ldap-cli 二进制 + 自定义清单指向该路径。
	fakeLDAP := filepath.Join(root, "ldap-cli")
	if err := os.WriteFile(fakeLDAP, []byte("#!/bin/sh\necho '{\"ok\":true}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rawManifest := strings.ReplaceAll(string(DefaultConnectorsManifestBytes()), "/usr/local/bin/ldap-cli", fakeLDAP)
	mfPath := filepath.Join(root, "connectors.yaml")
	if err := os.WriteFile(mfPath, []byte(rawManifest), 0o644); err != nil {
		t.Fatal(err)
	}

	in := New(Options{
		Execute:      true,
		ManifestPath: mfPath,
		BinDir:       filepath.Join(root, "bin"),
		ArtifactsDir: filepath.Join(root, "connectors"),
		CoredURL:     coredSrv.URL,
		HTTP:         coredSrv.Client(),
	})
	rep, err := in.InstallDefaults(context.Background())
	if err != nil {
		t.Fatalf("InstallDefaults 应成功: %v (steps=%+v)", err, rep.Steps)
	}
	if !rep.Satisfied {
		t.Fatal("InstallDefaults 完成后应 satisfied=true")
	}
	var sawLDAPApply bool
	for _, a := range applied {
		if a["kind"] == "ConnectorOps" && a["name"] == "connectops-ldap" {
			sawLDAPApply = true
		}
	}
	if !sawLDAPApply {
		t.Fatalf("InstallDefaults 应自动将 connectops-ldap apply 在册: applied=%+v", applied)
	}
	ver, tr, err := VerifyIsomorphicLayout(filepath.Join(root, "connectors"), "connectops-ldap")
	if err != nil {
		t.Fatalf("connectops-ldap 产物同构校验失败: %v", err)
	}
	if ver.Source != SourceThirdParty || tr.WhichPath != PathBundledImage {
		t.Fatalf("connectops-ldap 留痕不符: ver=%+v tr=%+v", ver, tr)
	}
}
