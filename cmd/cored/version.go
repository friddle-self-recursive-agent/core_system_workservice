package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// buildCommit / buildTime 是部署侧经 -ldflags 注入的换装判据数据源：
//
//	go build -ldflags "-X main.buildCommit=<git-sha> -X main.buildTime=<rfc3339>" ./cmd/cored
//
// 缺省 unknown=诚实缺口（绝不伪造版本）。deploy/core-watchdog.sh 每拍以
// `cored version` 读本行 commit=<sha> 与 core_system_workservice main HEAD 比对，
// 落后即带戳重建+换装+平滑重启——把「修完→上线」从仅服务 DOWN 触发变为常态自收敛
// （workservice #29：push 后旧 bin 常驻、deploy 断环）。
var (
	buildCommit = "unknown"
	buildTime   = "unknown"
)

// maybeVersion 是 `cored version` 子命令入口：命中即向 stdout 写版本行并返回 true，
// 调用方直接 return（不进入常驻服务装配）。非 version 参数零翻转交回 flag 解析。
func maybeVersion(args []string) bool {
	return writeVersion(os.Stdout, args)
}

func writeVersion(w io.Writer, args []string) bool {
	if len(args) == 0 || args[0] != "version" {
		return false
	}
	fmt.Fprintf(w, "cored commit=%s built=%s\n", buildCommit, buildTime)
	return true
}

// parseBuildCommit 从 version 行提取 commit= 后的令牌；缺席/空一律归为 unknown，
// 与 watchdog 侧判据同口径：unknown=视为落后，触发换装，不把缺口当已对齐。
func parseBuildCommit(line string) string {
	for _, field := range strings.Fields(line) {
		if v, ok := strings.CutPrefix(field, "commit="); ok && v != "" {
			return v
		}
	}
	return "unknown"
}
