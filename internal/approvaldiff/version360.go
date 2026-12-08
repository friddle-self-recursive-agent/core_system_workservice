// version360.go —— issue #360 修法方向②③：close 前置产线版本校验 + 实证回评。
//
// 修法方向①（needs-deploy 分型挂起）与 deploy 事件证据面在 needsdeploy360.go；本文件补
// ②：close 动作前置校验产线构建 commit（GET /v1/version 的 buildCommit——build 必带
// -ldflags main.buildCommit 注入，缺席=诚实 unknown）已含修复 commit；③：满足则回评
// 产线版本实证再关闭。零新机制：merge-base 祖先判定 + sameCommit360 既有词形。
package approvaldiff

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
)

// VersionCoversFix close 前置校验（#360 修法方向②）：产线构建 commit 是否已含修复
// commit——同 commit（sameCommit360 词形）或修复 commit 是产线 commit 的祖先
// （git merge-base --is-ancestor，本机检出单点 ResolveRepoDir）。返回 (covered, checked)：
// checked=false 无法判定（产线 commit unknown/缺席 / 本机 git 异常）——调用方不得据此
// 关闭（不冒充实证，R-ENG-15 同族）；checked=true 且 covered=false=产线落后=保持 open。
func VersionCoversFix(ctx context.Context, repo, prodCommit, fixCommit string) (covered, checked bool) {
	prodCommit, fixCommit = strings.ToLower(strings.TrimSpace(prodCommit)), strings.ToLower(strings.TrimSpace(fixCommit))
	if prodCommit == "" || prodCommit == "unknown" || fixCommit == "" {
		return false, false
	}
	if sameCommit360(prodCommit, fixCommit) {
		return true, true
	}
	dir, ok := ResolveRepoDir(repo)
	if !ok {
		return false, false
	}
	runCtx, cancel := context.WithTimeout(ctx, gitLandTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "git", "-C", dir, "merge-base", "--is-ancestor", fixCommit, prodCommit)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_PAGER=cat")
	if err := cmd.Run(); err == nil {
		return true, true
	} else {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			// merge-base 明确负判据：修复 commit 不是产线 commit 祖先——已判定未覆盖。
			return false, true
		}
	}
	return false, false
}

// versionEvidenceNote360 产线版本实证回评词形（#360 修法方向③——close 前回评实证，
// 幂等锚【deploy-evidence】；产线 commit 口径与 /v1/version 同源）。
func versionEvidenceNote360(via, prodCommit, fixCommit string) string {
	return "【deploy-evidence】产线版本实证（#360 close-on-merge 分型）：产线 cored commit=" +
		prodCommit + " 已含修复 commit=" + fixCommit + "（证据=" + via + "）——运行时面修复已上产线，issue 关闭。"
}

// DeployEvidence360 #360 关闭实证单点（judge 侧与 repo-push 对账闸共用——双路径零分叉）：
// 先查 runs 投影 deploy 事件（DeployEvidenceFor），再查产线版本（VersionCoversFix，
// prodCommit=运行进程自身 buildCommit）。任一命中=ok=true，note=实证回评词形；全缺席=
// ok=false（needs-deploy 挂起，不冒充实证）。
func DeployEvidence360(ctx context.Context, repo, sha, prodCommit string, runs ChildRunReader) (ok bool, note string) {
	if dok, dkind, dcommit := DeployEvidenceFor(runs, sha); dok {
		return true, versionEvidenceNote360("deploy-event:"+dkind+":"+dcommit, dcommit, sha)
	}
	if covered, checked := VersionCoversFix(ctx, repo, prodCommit, sha); checked && covered {
		return true, versionEvidenceNote360("version-probe", prodCommit, sha)
	}
	return false, ""
}
