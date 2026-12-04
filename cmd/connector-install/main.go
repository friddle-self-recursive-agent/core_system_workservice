// connector-install —— require 依赖安装 CLI（cli / connectOps）。
//
// 用法：
//
//	connector-install --from objects/connectorops-chrome-driverless-ops.yaml --execute
//	connector-install --require '- {type: cli, name: docker.io, version: ">=24"}'
//	connector-install --repo github.com/friddle/chrome-driverless --execute
//
// 缺省干跑（只出计划/命令）；--execute 才 clone/build/docker run/apply。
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
	execute := fs.Bool("execute", false, "真执行（缺省干跑只出计划）")
	skipRuntime := fs.Bool("skip-runtime", false, "不拉起 docker 容器")
	skipObjects := fs.Bool("skip-objects", false, "不 apply 声明对象")
	cloneRoot := fs.String("clone-root", "", "connectOps clone 根目录")
	binDir := fs.String("bin-dir", "", "CLI 二进制安装目录")
	cored := fs.String("cored", "", "cored 基址（缺省 CORED_ADDR）")
	fieldManager := fs.String("field-manager", "", "apply 归因键")
	jsonOut := fs.Bool("json", false, "JSON 回执")
	healthWait := fs.Duration("health-wait", 30*time.Second, "容器/HTTP 健康等待上限")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	rs, err := collect(*from, *require, *repo)
	if err != nil {
		fmt.Fprintln(stderr, "connector-install:", err)
		return 2
	}
	if len(rs) == 0 {
		fmt.Fprintln(stderr, "connector-install: 没有 require 依赖（用 --from/--require/--repo）")
		return 2
	}
	if err := scheme.ValidateRequires(rs); err != nil {
		fmt.Fprintln(stderr, "connector-install:", err)
		return 2
	}
	in := install.New(install.Options{
		Execute: *execute, SkipRuntime: *skipRuntime, SkipObjects: *skipObjects,
		CloneRoot: *cloneRoot, BinDir: *binDir, CoredURL: *cored,
		FieldManager: *fieldManager, HealthWait: *healthWait,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	rep, runErr := in.Run(ctx, rs)
	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	} else {
		printReport(stdout, rep, *execute)
	}
	if runErr != nil {
		fmt.Fprintln(stderr, "connector-install:", runErr)
		return 1
	}
	for _, s := range rep.Steps {
		if s.Status == "failed" {
			return 1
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
		fmt.Fprintf(w, "  [%-7s] %-12s %s", s.Status, s.Kind, s.Target)
		if s.Action != "" {
			fmt.Fprintf(w, "  → %s", s.Action)
		}
		if s.Detail != "" {
			fmt.Fprintf(w, "  （%s）", s.Detail)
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
