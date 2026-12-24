// gitlanded.go —— 回帖声明 commit 的落地校验（#224 族：分支自嗨也当 handled 会把 issue 锁死）。
//
// 现象（2026-12-01 实测）：#185 的回帖写「修复链已落地（converged，commit=7f0c1cf048e6）」，但
// origin/main 上并没有这个提交（分支停在 agent/issue-185）。judge 侧 handled 判据只认回帖形态
// → 该 issue 被判「已处理」→ 每波 defer → 既不真修也不关闭，open 数卡住不动。
//
// 口径：回帖里的 commit 必须能在本机检出的 origin/main 上查到（branch -r --contains）；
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

// commitShaRe 回帖形态里的 commit=<sha>（7-40 位十六进制）。
var commitShaRe = regexp.MustCompile(`commit=([0-9a-f]{7,40})`)

// commitShaOf 从回帖正文取 commit sha（无=空串）。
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

// repoDir 本机检出目录（CORE_DEV_ROOT 优先，缺省 ~/Project/self-recursive-agent/<repo>）。
// ok=false=仓名空/本机无该仓检出（诚实降级，调用方不得据此判「未落地」）。
func repoDir(repo string) (string, bool) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return "", false
	}
	root := strings.TrimSpace(os.Getenv("CORE_DEV_ROOT"))
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", false
		}
		root = filepath.Join(home, "Project", "self-recursive-agent")
	}
	dir := filepath.Join(root, repo)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", false
	}
	return dir, true
}

// repoDirResolver 仓名→本机检出目录的解析口径（装配期由 cored 注入 --code-repo
// name=path 声明映射；缺省=repoDir 的 CORE_DEV_ROOT/home 约定）。与 SetScheme 同款
// 单点注入：装配期写一次、运行期只读；nil 一律回落缺省，零静默吞声明。
var repoDirResolver func(string) (string, bool)

// SetRepoDirResolver 注入仓名→检出目录解析口径（nil=回落缺省约定）。
func SetRepoDirResolver(fn func(string) (string, bool)) { repoDirResolver = fn }

// ResolveRepoDir 统一解析入口（#349 跨仓口径收口：回帖落地校验与外部修复 commit
// 实证共用同一解析——声明 commit 必须在**声明所属仓**的对象库查，不以 cored 自身仓
// 或裸名拼路径谎称；仓名与本地目录不同名时由装配层 --code-repo 映射给出真值）。
func ResolveRepoDir(repo string) (string, bool) {
	if repoDirResolver != nil {
		return repoDirResolver(repo)
	}
	return repoDir(repo)
}

// gitBounded 带 deadline 的本机 git 调用（禁交互提示/可选锁；WaitDelay 防子进程继承管道）。
// ctx 的 deadline 优先于 gitLandTimeout；git 报错=ok=false。
func gitBounded(ctx context.Context, dir string, args ...string) ([]byte, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, gitLandTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_PAGER=cat",
	)
	cmd.WaitDelay = gitLandWaitDelay
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	return out, true
}

// CheckedOriginBranch returns a resolved remote HEAD or an unambiguous
// single-branch checkout. A stale symbolic ref is not evidence of a branch.
func CheckedOriginBranch(ctx context.Context, dir string) (string, bool) {
	out, ok := gitBounded(ctx, dir, "for-each-ref", "--format=%(refname:strip=3) %(symref)", "refs/remotes/origin/")
	if !ok {
		return "", false
	}
	branches := map[string]bool{}
	var head, only string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "HEAD" && strings.HasPrefix(f[1], "refs/remotes/origin/") {
			head = strings.TrimPrefix(f[1], "refs/remotes/origin/")
		}
		if len(f) == 1 && f[0] != "HEAD" {
			only = f[0]
			branches[only] = true
		}
	}
	if branches[head] {
		return head, true
	}
	if len(branches) == 1 && head == "" {
		return only, true
	}
	return "", false
}

// OriginBase reads the remote default without contacting the network. Some
// single-branch and test checkouts lack origin/HEAD. Keep the legacy fallback
// for those, and handle repositories which publish only master.
func OriginBase(ctx context.Context, dir string) string {
	refs, ok := gitBounded(ctx, dir, "for-each-ref", "--format=%(refname) %(symref)", "refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master")
	if ok {
		const prefix = "refs/remotes/"
		var main, master bool
		for _, line := range strings.Split(string(refs), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			switch fields[0] {
			case prefix + "origin/HEAD":
				if len(fields) == 2 && strings.HasPrefix(fields[1], prefix+"origin/") {
					return strings.TrimPrefix(fields[1], prefix)
				}
			case prefix + "origin/main":
				main = true
			case prefix + "origin/master":
				master = true
			}
		}
		if master && !main {
			return "origin/master"
		}
	}
	return "origin/main"
}

// ContainsBase compares complete branch names so that a maintenance branch
// cannot be mistaken for the default branch.
func ContainsBase(branches, base string) bool {
	for _, line := range strings.Split(branches, "\n") {
		if strings.TrimSpace(line) == base {
			return true
		}
	}
	return false
}

// commitLandState 判定 commit 是否已并入远端默认分支：
// landed=true 已落地；checked=false 本机无法判定（无检出/git 错/超时）——调用方不得据此降级。
// ctx 的 deadline 优先于 gitLandTimeout（调用方可给更短预算）。
func commitLandState(ctx context.Context, repo, sha string) (landed, checked bool) {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return false, false
	}
	dir, ok := ResolveRepoDir(repo)
	if !ok {
		return false, false
	}
	out, ok := gitBounded(ctx, dir, "branch", "-r", "--contains", sha)
	if !ok {
		return false, false
	}
	return ContainsBase(string(out), OriginBase(ctx, dir)), true
}

// MainIssueFixCommit 在 origin/main 上查锚定 issue 的修复提交（#259：judge 拣选前自查
// 「是否已合入」——跨批已修但未关闭的 issue 不再派发空 worktree 子流程）。
//
// 判据与 cmd/cored 的 issueFixCommitOnMain 同源：subject 含精确 "#<n>"（数字边界，防
// #25 命中 #259）且以 fix/feat/docs 起头；merge 提交不算。返回 (sha, checked)：
// checked=true 表示 git 查询成功（sha 空=确实没有已合入修复）；checked=false=无法判定
// （无检出/git 错/超时——调用方不得据此判「未修」而放行，也不得判「已修」而关闭）。
func MainIssueFixCommit(ctx context.Context, repo, key string) (string, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", false
	}
	// #367：解析口径收口 ResolveRepoDir（#349 单点——--code-repo name=path 装配映射优先）。
	// 原 repoDir 直调绕过装配映射：cored --code-repo 把仓映射到非缺省约定目录时
	// checked=false 诚实降级，#259 合并事实闸整段静默失灵（重派空运行实证）。
	dir, ok := ResolveRepoDir(repo)
	if !ok {
		return "", false
	}
	out, ok := gitBounded(ctx, dir, "log", OriginBase(ctx, dir), "--format=%h%x09%s", "--grep", "#"+key)
	if !ok {
		return "", false
	}
	// 精确 issue 号边界：'#259' 命中 '#2590' 不算。
	exact := regexp.MustCompile(`#` + regexp.QuoteMeta(key) + `([^0-9]|$)`)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		subj := parts[1]
		if !exact.MatchString(subj) {
			continue
		}
		if strings.HasPrefix(subj, "merge ") || strings.Contains(subj, "(auto batch push)") {
			continue
		}
		if strings.HasPrefix(subj, "fix") || strings.HasPrefix(subj, "feat") || strings.HasPrefix(subj, "docs") {
			return parts[0], true
		}
	}
	return "", true
}
