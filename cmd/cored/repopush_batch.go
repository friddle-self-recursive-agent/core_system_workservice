// repopush_batch.go —— repo-push 并发分支合并分诊（issue #48：单分支冲突挂死全批）。
//
// 根因（run 182 活体实证）：ops_bridge 把本批全部 agent/issue-N 一次交给 repo-push，
// 连接器逐支 --no-ff 合并、遇首支内容冲突即整批中止返回 error → connectops-error →
// 父 run 挂起（Releasing）——14 条已修成果被 1 条冲突扣留；且并发分支基线=批次开始时
// 的 main，顺序合并时 main 已被前序分支推进，零 rebase 步骤把基线漂移直接变成内容冲突。
//
// 本文件把 repo-push 的**批次编排**收到桥侧（桥本来就负责收窄本批 only 集）：
//
//	① 逐支：先在该分支 worktree 内 git rebase 基线（漂移在合并前消解；rebase 冲突
//	   才是真内容冲突）→ 再以单支 only 调连接器合并（单支失败只影响自己）；
//	② 冲突分诊：冲突支 defer（回评带冲突文件摘要、issue 保持 open 待下批/重修），
//	   其余照常 merge+push——批次不再因单支冲突挂死；
//	③ 有 defer 且在 maxRetryLoops 内 → 回执带 retry-develop 判断词供 workflow 接 loop
//	   （声明无该边=机械 advance 兜底，不翻转既有行为面）；超限 defer 下批。
//
// 边界：只在 run 锚定了本批子链（SubRuns）且声明了本地检出 dir 时接管；否则交还原
// ops_bridge 的单次 Invoke 路径（零翻转）。零 rebase 捷径：worktree 缺席=诚实降级，
// 不冒充已同步。回执恒 ok=true（分诊优于挂批），defer 事实随 note/memo 如实留痕。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const (
	repoPushDefaultPrefix = "agent/"
	repoPushDefaultBase   = "main"
	// repoPushMaxRetryLoops 冲突 defer 后同批 retry-develop 回退上限（联动 #39
	// maxRetryLoops）：超限不再发回退词，defer 下批由人工/下一批次处理。
	repoPushMaxRetryLoops = 2
	// repoPushGitTimeout 单条 git 子进程上限（rebase/worktree 枚举——不无限挂）。
	repoPushGitTimeout = 60 * time.Second
)

// repoBranchResult 单分支的 rebase+合并合成结果（分诊输入）。
type repoBranchResult struct {
	Branch   string
	Merged   bool
	Deferred bool
	Reason   string // defer 因由（冲突文件摘要/显式错误——入回评与 run note）
	SHA      string // 合并/推送落地的 commit SHA（#129——fix 回评带 SHA：零提交≠已处理，防重判据须看落地）
}

// repoPushBatch repo-push 分诊总入口。handled=true=本桥已自行回执（RunOp 直接返回）。
func (b *opsRunBridge) repoPushBatch(run workflow.RunRecord, node workflow.NodeView, params map[string]any, c connectors.OpsConnector) bool {
	if node.Op != "repo-push" || b.runs == nil || len(run.SubRuns) == 0 {
		return false
	}
	dir, _ := params["dir"].(string)
	if strings.TrimSpace(dir) == "" {
		return false // 缺 dir=显式缺口交连接器原路径报错（不猜测检出位置）
	}
	prefix, _ := params["branchPrefix"].(string)
	if prefix == "" {
		prefix = repoPushDefaultPrefix
	}
	base, _ := params["baseBranch"].(string)
	if base == "" {
		base = repoPushDefaultBase
	}
	branches := make([]string, 0, len(run.SubRuns))
	for _, sr := range run.SubRuns {
		if sr.ItemKey != "" {
			branches = append(branches, prefix+"issue-"+sr.ItemKey)
		}
	}
	if len(branches) == 0 {
		return false
	}

	results := make([]repoBranchResult, 0, len(branches))
	for _, br := range branches {
		results = append(results, b.repoPushOne(dir, base, br, node.Op, params, c))
	}
	merged, deferred := repoPushPartition(results)
	note, decision := repoPushTriage(merged, deferred, repoPushRetryCount(run.History))
	payload, _ := json.Marshal(map[string]any{
		"merged": merged, "deferred": deferred, "pushed": len(merged) > 0,
		"base": base, "note": note,
	})
	b.memoResult(run, node.Op, payload)
	b.done(run, truncateNote(note), true, decision) // 分诊续行——单支冲突不挂批
	return true
}

// repoPushOne 单支执行：worktree 内 rebase 基线 → 单支 only 调连接器合并。
func (b *opsRunBridge) repoPushOne(dir, base, branch, op string, params map[string]any, c connectors.OpsConnector) repoBranchResult {
	res := repoBranchResult{Branch: branch}
	ctx, cancel := context.WithTimeout(context.Background(), opsInvokeTimeout)
	defer cancel()

	// ① 合并前 rebase（各自 worktree 内）：基线漂移在合并前消解；rebase 冲突=真内容冲突。
	if wt, err := repoPushWorktree(ctx, dir, branch); err == nil {
		if before, rerr := repoPushGit(ctx, wt, "diff", "--name-only", "--diff-filter=U"); rerr == nil && strings.TrimSpace(before) != "" {
			// 进入前已有未决冲突（他人在修）=诚实 defer，不冒充可合并。
			res.Deferred = true
			res.Reason = "worktree 已有未决冲突：" + strings.TrimSpace(before)
			return res
		}
		out, rerr := repoPushGit(ctx, wt, "rebase", base)
		if rerr != nil {
			conf, _, _ := repoPushGitBytes(ctx, wt, "diff", "--name-only", "--diff-filter=U")
			_, _ = repoPushGit(ctx, wt, "rebase", "--abort") // 不留半 rebase 态污染 worktree
			res.Deferred = true
			res.Reason = "rebase 冲突（" + strings.TrimSpace(conf) + "）：" + strings.TrimSpace(out)
			return res
		}
	}
	// worktree 缺席=诚实降级（不冒充已 rebase）；连接器自身 is-ancestor 幂等兜底。

	// ② 单支合并（only 收窄到本支——一支冲突不中止其余分支）。
	p := make(map[string]any, len(params)+1)
	for k, v := range params {
		p[k] = v
	}
	p["only"] = []string{branch}
	raw, err := json.Marshal(p)
	if err != nil {
		res.Deferred = true
		res.Reason = "params 编码失败：" + err.Error()
		return res
	}
	out, err := c.Invoke(ctx, op, raw)
	if err != nil {
		res.Deferred = true // 含真合并冲突/网络失败——缺口入 note，不冒充成功
		res.Reason = truncateNote(err.Error())
		return res
	}
	res.Merged = true
	// #129：合并落地后补本支远端 SHA（rev-parse origin/main——零回评冒充）。
	if sha, gerr := repoPushGit(ctx, dir, "rev-parse", "--short", "origin/"+base); gerr == nil {
		res.SHA = strings.TrimSpace(sha)
	}
	res.Reason = truncateNote(string(out))
	return res
}

// repoPushPartition 结果二分（保留声明序——回执可复现）。
func repoPushPartition(results []repoBranchResult) (merged, deferred []string) {
	for _, r := range results {
		if r.Deferred {
			deferred = append(deferred, r.Branch+"（"+r.Reason+"）")
		} else {
			merged = append(merged, r.Branch+"@"+r.SHA) // #129：SHA 随支入账（回评带落地证据）
		}
	}
	return merged, deferred
}

// repoPushRetryCount 本 run 已发过的 retry-develop 次数（History 留痕——不引入新载荷键）。
func repoPushRetryCount(hist []workflow.HistoryRow) int {
	n := 0
	for _, h := range hist {
		if h.On == "retry-develop" {
			n++
		}
	}
	return n
}

// repoPushTriage 分诊回执：note 如实列出合并/defer 明细；有 defer 且未超限→retry-develop
// 判断词（接 loop），超限→note 注明 defer 下批。ok 恒 true（批次不挂死——调用方固定）。
func repoPushTriage(merged, deferred []string, retries int) (note, decision string) {
	parts := []string{fmt.Sprintf("repo-push 分诊：合并 %d 支", len(merged))}
	if len(merged) > 0 {
		parts = append(parts, strings.Join(merged, ","))
	}
	if len(deferred) > 0 {
		parts = append(parts, fmt.Sprintf("冲突 defer %d 支（不挂批，issue 保持 open）：%s", len(deferred), strings.Join(deferred, "；")))
		if retries < repoPushMaxRetryLoops {
			decision = "retry-develop"
		} else {
			parts = append(parts, fmt.Sprintf("retry-develop 已达上限 %d——defer 下批处理", repoPushMaxRetryLoops))
		}
	}
	return strings.Join(parts, "；"), decision
}

// repoPushWorktree 按分支名定位其 worktree 路径（git worktree list --porcelain 纯读投影；
// 缺席=错误=调用方诚实降级）。branch=refs/heads/<name> 精确比对，不做前缀猜测。
func repoPushWorktree(ctx context.Context, dir, branch string) (string, error) {
	out, err := repoPushGit(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	want := "branch refs/heads/" + branch
	var path string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "worktree ") {
			path = strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
		} else if line == want {
			return path, nil
		}
	}
	return "", fmt.Errorf("分支 %s 无 worktree", branch)
}

// repoPushGit 一次 git 子进程（带超时；失败带 stderr 人读面）。
func repoPushGit(ctx context.Context, dir string, args ...string) (string, error) {
	out, _, err := repoPushGitBytes(ctx, dir, args...)
	return out, err
}

// repoPushGitBytes git 子进程（stdout + stderr 分离，供冲突文件清单/错误摘要各取所需）。
func repoPushGitBytes(ctx context.Context, dir string, args ...string) (string, string, error) {
	cctx, cancel := context.WithTimeout(ctx, repoPushGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", args...)
	cmd.Dir = dir
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.String(), errOut.String(), fmt.Errorf("git %s: %w（%s）", strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), errOut.String(), nil
}
