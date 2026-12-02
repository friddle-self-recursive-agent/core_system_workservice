// gitlanded.go —— 回评声明 commit 的落地校验（#224 族：分支自嗨也当 handled 会把 issue 锁死）。
//
// 现象（2026-12-01 实测）：#185 的回评写「修复链已落地（converged，commit=7f0c1cf048e6）」，但
// origin/main 上并没有这个提交（分支停在 agent/issue-185）。judge 侧 handled 判据只认回评词形
// → 该 issue 被判「已处理」→ 每波 defer → 既不真修也不关闭，open 数卡住不动。
//
// 口径：回评里的 commit 必须能在本机检出的 origin/main 上查到（branch -r --contains）；
// 查得到但不在 main=没落地（按失败链处理，允许重新下发）；本机无该仓检出/git 报错=不判
// （诚实降级，测试与异构环境零翻转）。
//
// #231：本检查在 batch-judge 的逐 issue 状态查询里执行，原实现 exec.Command 无超时——
// dsh 重启后本机 git 一旦卡住（锁/网络文件系统/子进程），judge 会在进入 LLM 之前挂满
// 15min 外层闸，现场只看到 enter/inner-retry。现改为带 deadline 的 CommandContext +
// WaitDelay，并禁交互/可选锁，单次检查最多占用 gitLandTimeout。
package approvaldiff

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// gitLandTimeout 单次 commit 落地检查上限（本地 refs 查询，正常毫秒级；卡住即放弃）。
const gitLandTimeout = 3 * time.Second

// gitLandWaitDelay CommandContext 杀掉 git 后，等待其子进程关闭 stdout/stderr 的上限
// （防 gh/git 派生的子进程继承管道导致 Wait 永不返回）。
const gitLandWaitDelay = 500 * time.Millisecond

// commitShaRe 回评词形里的 commit=<sha>（7-40 位十六进制）。
var commitShaRe = regexp.MustCompile(`commit=([0-9a-f]{7,40})`)

// commitShaOf 从回评正文取 commit sha（无=空串）。
func commitShaOf(body string) string {
	m := commitShaRe.FindStringSubmatch(body)
	if len(m) != 2 {
		return ""
	}
	return m[1]
}

// repoNameOf owner/name → name（本机检出目录按仓名）。
func repoNameOf(repo string) string {
	if i := strings.LastIndex(repo, "/"); i >= 0 && i+1 < len(repo) {
		return repo[i+1:]
	}
	return repo
}

// commitLandState 判定 commit 是否已并入 origin/main：
// landed=true 已落地；checked=false 本机无法判定（无检出/git 错/超时）——调用方不得据此降级。
// ctx 的 deadline 优先于 gitLandTimeout（调用方可给更短预算）。
func commitLandState(ctx context.Context, repo, sha string) (landed, checked bool) {
	repo = strings.TrimSpace(repo)
	sha = strings.TrimSpace(sha)
	if repo == "" || sha == "" {
		return false, false
	}
	root := strings.TrimSpace(os.Getenv("CORE_DEV_ROOT"))
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return false, false
		}
		root = filepath.Join(home, "Project", "self-recursive-agent")
	}
	dir := filepath.Join(root, repo)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return false, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, gitLandTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "git", "-C", dir, "branch", "-r", "--contains", sha)
	// 禁交互提示/可选锁，避免本地校验被凭据输入或后台 gc 拖住。
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_PAGER=cat",
	)
	cmd.WaitDelay = gitLandWaitDelay
	out, err := cmd.Output()
	if err != nil {
		return false, false
	}
	return strings.Contains(string(out), "origin/main"), true
}
