// setup_swap.go —— `cored setup-swap`：自升级的一次性助手入口（issue #243）。
//
// 为什么需要它：页面的 API 进程就是待停的 cored 容器。停掉自己之后没有任何进程能再发
// 「启动新容器」请求；所以父进程先建好 next 容器，再起一个同镜像的一次性助手（挂
// docker.sock + ops 卷），由助手在父进程被停后完成 改名/启动/失败恢复 并写结果标记。
// 助手只做固定序列，不接受任意命令，零 shell。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
)

// maybeSetupSwap 命中 `cored setup-swap ...` 即执行切换并退出；非该子命令零翻转。
func maybeSetupSwap(args []string) bool {
	if len(args) == 0 || args[0] != "setup-swap" {
		return false
	}
	fs := flag.NewFlagSet("setup-swap", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	socket := fs.String("socket", "/var/run/docker.sock", "Docker Engine unix socket")
	oldID := fs.String("old", "", "待停的旧容器 ID")
	next := fs.String("next", "", "已创建未启动的新容器名")
	prev := fs.String("prev", "", "旧容器保留名（-prev）")
	canonical := fs.String("canonical", "", "新容器最终名字")
	result := fs.String("result", setup.UpgradeResultPath, "结果标记文件（与 setup.json 同卷）")
	if err := fs.Parse(args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "cored setup-swap:", err)
		os.Exit(2)
	}
	if *oldID == "" || *next == "" || *prev == "" || *canonical == "" {
		fmt.Fprintln(os.Stderr, "cored setup-swap: --old/--next/--prev/--canonical 四项都要填")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := setup.RunSwap(ctx, *socket, *oldID, *next, *prev, *canonical, *result); err != nil {
		fmt.Fprintln(os.Stderr, "cored setup-swap:", err)
		os.Exit(1)
	}
	return true
}
