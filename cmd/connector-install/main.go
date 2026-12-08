// connector-install —— require 依赖与默认 ConnectOps 安装 CLI（cli / connectOps；issue #346 双路安装）。
//
// 用法：
//
//	connector-install --defaults --execute                      # 按清单装/核验默认连接器（含第三方 ldap）
//	connector-install --list-catalog [--json]                   # 查看 official + third-party 连接器清单
//	connector-install --from objects/connectorops-chrome-driverless-ops.yaml --execute
//	connector-install --require '- {type: cli, name: docker.io, version: ">=24"}'
//	connector-install --repo github.com/friddle/chrome-driverless --execute [--offline]
//
// 缺省干跑（只出计划/命令）；--execute 才执行双路获取（gh-release 直下 / 自动降级 clone-build 走 develop default-task）。
// 退出码：0=全部按计划完成；1=有失败项；2=用法/词形错误。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/install"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("connector-install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("from", "", "含 requires 的 YAML 文件（ConnectorOps/Workflow/service.yaml）")
	require := fs.String("require", "", "直接给 requires YAML 列表（- {type: cli, name: docker.io}）")
	repo := fs.String("repo", "", "直接装一个 connectOps 仓（github.<owner>/<repo>）")
	defaults := fs.Bool("defaults", false, "按连接器清单安装/核验默认启用的连接器（含第三方 connectops-ldap）")
	listCatalog := fs.Bool("list-catalog", false, "打印连接器清单（official + third-party）并退出")
	manifestPath := fs.String("manifest", "", "自定义 connectors 清单 YAML 路径（空=内置默认清单）")
	execute := fs.Bool("execute", false, "真执行（缺省干跑只出计划）")
	offline := fs.Bool("offline", false, "离线模式：跳过 gh-release，直接走 clone-build（develop default-task）")
	requireChecksum := fs.Bool("require-checksum", false, "强制要求 gh-release 带 checksum 校验锚（缺席则降级 clone-build）")
	skipRuntime := fs.Bool("skip-runtime", false, "不拉起 docker 容器")
	skipObjects := fs.Bool("skip-objects", false, "不 apply 声明对象")
	cloneRoot := fs.String("clone-root", "", "connectOps clone 根目录")
	binDir := fs.String("bin-dir", "", "CLI 二进制安装目录")
	artifactsDir := fs.String("artifacts-dir", "", "同构产物根目录（缺省 CORED_CONNECTORS_DIR 或 <bin-dir>/../connectors）")
	cored := fs.String("cored", "", "cored 基址（缺省 CORED_ADDR）")
	fieldManager := fs.String("field-manager", "", "apply 归因键")
	jsonOut := fs.Bool("json", false, "JSON 回执")
	healthWait := fs.Duration("health-wait", 30*time.Second, "容器/HTTP 健康等待上限")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *listCatalog {
		m, err := install.LoadConnectorsManifest(*manifestPath)
		if err != nil {
			fmt.Fprintln(stderr, "connector-install:", err)
			return 2
		}
		view := install.BuildCatalogView(m, *artifactsDir, nil, nil)
		if *jsonOut {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(view)
		} else {
			printCatalog(stdout, m)
		}
		return 0
	}

	in := install.New(install.Options{
		Execute: *execute, Offline: *offline, RequireChecksum: *requireChecksum,
		SkipRuntime: *skipRuntime, SkipObjects: *skipObjects,
		CloneRoot: *cloneRoot, BinDir: *binDir, ArtifactsDir: *artifactsDir,
		ManifestPath: *manifestPath, CoredURL: *cored,
		FieldManager: *fieldManager, HealthWait: *healthWait,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	var (
		rep    *install.Report
		runErr error
	)
	if *defaults {
		rep, runErr = in.InstallDefaults(ctx)
	} else {
		rs, err := collect(*from, *require, *repo)
		if err != nil {
			fmt.Fprintln(stderr, "connector-install:", err)
			return 2
		}
		if len(rs) == 0 {
			fmt.Fprintln(stderr, "connector-install: 没有 require 依赖（用 --from/--require/--repo/--defaults/--list-catalog）")
			return 2
		}
		if err := scheme.ValidateRequires(rs); err != nil {
			fmt.Fprintln(stderr, "connector-install:", err)
			return 2
		}
		rep, runErr = in.Run(ctx, rs)
	}
	if rep != nil {
		if *jsonOut {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
		} else {
			printReport(stdout, rep, *execute)
		}
	}
	if runErr != nil {
		fmt.Fprintln(stderr, "connector-install:", runErr)
		return 1
	}
	if rep != nil {
		for _, s := range rep.Steps {
			if s.Status == "failed" {
				return 1
			}
		}
	}
	return 0
}

// collect 合并三个来源的 requires（--from 文件 + --require 内联 + --repo 直达）。
func collect(from, inline, repo string) ([]scheme.RequireDecl, error) {
	var rs []scheme.RequireDecl
	if strings.TrimSpace(from) != "" {
		raw, err := os.ReadFile(from)
		if err != nil {
			return nil, fmt.Errorf("读 --from 失败: %w", err)
		}
		got := install.RequiresFromDoc(raw)
		if len(got) == 0 {
			return nil, fmt.Errorf("%s 里没有 requires（或文档不可解析）", from)
		}
		rs = append(rs, got...)
	}
	if strings.TrimSpace(inline) != "" {
		var list []any
		if err := yaml.Unmarshal([]byte(inline), &list); err != nil {
			return nil, fmt.Errorf("--require 不是 YAML 列表: %w", err)
		}
		got := scheme.RequiresOfSpec(map[string]any{"requires": list})
		if len(got) == 0 {
			return nil, fmt.Errorf("--require 列表为空/词形不可解析")
		}
		rs = append(rs, got...)
	}
	if strings.TrimSpace(repo) != "" {
		rs = append(rs, scheme.RequireDecl{Type: scheme.RequireTypeConnectOps, Name: strings.TrimSpace(repo), Level: scheme.RequireLevelMust})
	}
	return rs, nil
}

func printReport(w *os.File, rep *install.Report, execute bool) {
	mode := "干跑（加 --execute 真装）"
	if execute {
		mode = "执行"
	}
	fmt.Fprintf(w, "connector-install: %s，%d 步\n", mode, len(rep.Steps))
	for _, s := range rep.Steps {
		fmt.Fprintf(w, "  [%-7s] %-16s %s", s.Status, s.Kind, s.Target)
		if s.WhichPath != "" {
			fmt.Fprintf(w, "  [which-path=%s]", s.WhichPath)
		}
		if s.Action != "" {
			fmt.Fprintf(w, "  → %s", s.Action)
		}
		if s.Detail != "" {
			fmt.Fprintf(w, "  （%s）", s.Detail)
		}
		fmt.Fprintln(w)
	}
	for _, tr := range rep.Traces {
		fmt.Fprintf(w, "  [trace  ] %-16s which-path=%s source=%s version=%s",
			tr.Connector, tr.WhichPath, tr.Source, tr.Version)
		if tr.TaskWorkflow != "" {
			fmt.Fprintf(w, " workflow=%s", tr.TaskWorkflow)
		}
		if tr.FallbackReason != "" {
			fmt.Fprintf(w, " fallback=%s", tr.FallbackReason)
		}
		fmt.Fprintln(w)
	}
	for _, warn := range rep.Warnings {
		fmt.Fprintln(w, "  [warn] "+warn)
	}
	if execute {
		fmt.Fprintf(w, "require 满足=%v\n", rep.Satisfied)
	}
}

func printCatalog(w *os.File, m install.ConnectorsManifest) {
	fmt.Fprintf(w, "connectors 清单: %s（official=%d third-party=%d）\n",
		m.Metadata.Name, len(m.Spec.Official), len(m.Spec.ThirdParty))
	for _, e := range m.AllEntries() {
		fmt.Fprintf(w, "  %-22s source=%-11s enabled=%-5v bundled=%-5v channel=%-9s %s\n",
			e.Name, e.Source, e.Enabled, e.BundledInImage, e.Channel, e.Description)
	}
}
