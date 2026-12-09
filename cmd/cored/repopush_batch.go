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
	"sort"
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
	Branch    string
	Merged    bool
	Deferred  bool
	Gap       bool   // #222：connector 回执成功但 commit 未落地 origin（local-only 交付缺口）
	Skipped   bool   // #222：子链零提交（分支缺席/tip 已在基线）——无交付面，不冒充合并
	Reason    string // defer 因由（冲突文件摘要/显式错误——入回评与 run note）
	SHA       string // 合并/推送落地的 commit SHA（#129——fix 回评带 SHA：零提交≠已处理，防重判据须看落地）
	Commit    string // #222：本支 tip commit（合并前取——connector 并后删本地支，事后不可再取）
	Delivered bool   // #222：tip 已落地 origin（origin/<base> 可达或 origin/<branch> 指向同 SHA）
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
		// 兜底：装配层拿到的 RunRecord 可能还没带 subRuns（投影滞后）——按本地检出里
		// prefix 前缀的在制分支补全，否则父链 Releasing 会"空跑"一次 repo-push，
		// 分支留在本地而 issue 永远关不掉（run 1079 实证：#137/#156 的 fix 提交都在
		// agent/issue-137|156，父 run converged@Releasing 却什么都没并）。
		branches = listIssueBranches(dir, prefix)
		if len(branches) == 0 {
			return false
		}
	}

	results := make([]repoBranchResult, 0, len(branches))
	for _, br := range branches {
		results = append(results, b.repoPushOne(dir, base, br, node.Op, params, c))
	}
	merged, deferred := repoPushPartition(results)
	note, decision := repoPushTriage(merged, deferred, repoPushRetryCount(run.History))
	if skipped := repoPushSkipped(results); len(skipped) > 0 {
		note += "；零提交跳过 " + fmt.Sprint(len(skipped)) + " 支（无 commit 可交付）：" + strings.Join(skipped, ",")
	}
	if gaps := repoPushGaps(results); len(gaps) > 0 {
		note += "；[delivery-gap] 交付缺口 " + fmt.Sprint(len(gaps)) + " 支（commit 未落地 origin）：" + strings.Join(gaps, "；")
	}
	delivery := repoPushDeliveryStatus(results)
	if b.runs != nil {
		b.runs.SetDeliveryStatus(run.Run, delivery) // #222：run 投影增 deliveryStatus（写穿透）
		// #276：把本批已合并/交付的 commit SHA 结构化挂入父 run 及对应子 run 的 relations.commits。
		repoName := ""
		if r0, _, ok := involvedRepoIssue(run.Involved); ok {
			repoName = r0
		} else if s := strings.TrimSpace(run.Involved); strings.HasPrefix(s, "Repository/") {
			parts := strings.Split(strings.TrimPrefix(s, "Repository/"), "/")
			if len(parts) > 0 {
				repoName = strings.SplitN(parts[len(parts)-1], "#", 2)[0]
			}
		}
		var parentCommits []workflow.RunCommitRef
		for _, r := range results {
			sha := strings.TrimSpace(r.SHA)
			if sha == "" {
				sha = strings.TrimSpace(r.Commit)
			}
			if sha == "" || r.Skipped {
				continue
			}
			short := sha
			if len(short) > 7 {
				short = short[:7]
			}
			cref := workflow.RunCommitRef{SHA: sha, Short: short, Repo: repoName, Branch: r.Branch}
			parentCommits = append(parentCommits, cref)
			for _, sr := range run.SubRuns {
				if sr.Run > 0 && sr.ItemKey != "" && r.Branch == prefix+"issue-"+sr.ItemKey {
					b.runs.RecordCommits(sr.Run, []workflow.RunCommitRef{cref})
				}
			}
		}
		if len(parentCommits) > 0 {
			b.runs.RecordCommits(run.Run, parentCommits)
		}
	}
	gap := repoPushHasGap(results)
	if gap {
		note += "；[delivery-gap] 交付缺口不自动 retry-develop（commit 在本地，需修复 push 通路后重推）"
		decision = ""
	}
	payload, _ := json.Marshal(map[string]any{
		"merged": merged, "deferred": deferred, "pushed": len(merged) > 0,
		"deliveryStatus": delivery, "deliveryGap": gap,
		"base": base, "note": note,
	})
	b.memoResult(run, node.Op, payload)
	// #360 deploy 事实产源半边：本批合并 commit 触碰运行时面 → GhDeployEvent 自产
	// （needs-deploy 挂起项的解除证据；judge 读 runs 投影消费）。RecordCommits 之后——
	// 判据读 run.Relations.Commits。
	b.reportDeployEvent(run, params)
	b.closeLandedAfterPush(context.Background(), connectors.DispatchInterface, node, run)
	// #222：回执续行（ok=true）——交付缺口不再靠挂起态拖延，而由引擎 converged 闸按
	// deliveryStatus=local-only 显式落 failed+[delivery-gap]（责任缺口可见，父链 join 可计）。
	b.done(run, truncateNote(note), true, decision)
	return true
}

// repoPushOne 单支执行：worktree 内 rebase 基线 → 单支 only 调连接器合并 → 交付核对。
func (b *opsRunBridge) repoPushOne(dir, base, branch, op string, params map[string]any, c connectors.OpsConnector) repoBranchResult {
	res := repoBranchResult{Branch: branch}
	ctx, cancel := context.WithTimeout(context.Background(), opsInvokeTimeout)
	defer cancel()

	// #222：合并前取本支 tip（connector 并后会 -d 本地支/remove worktree——事后不可再取）。
	// 分支缺席=子链零提交（失败链）——无交付面，跳过 connector（不触 retry-develop）。
	if tip, err := repoPushGit(ctx, dir, "rev-parse", "--verify", branch); err == nil {
		res.Commit = strings.TrimSpace(tip)
	} else {
		res.Skipped = true
		res.Reason = "子链零提交（分支缺席，无 commit 可交付）"
		return res
	}

	// ① 合并前 rebase（各自 worktree 内）：基线漂移在合并前消解；rebase 冲突=真内容冲突。
	if wt, err := repoPushWorktree(ctx, dir, branch); err == nil {
		if before, rerr := repoPushGit(ctx, wt, "diff", "--name-only", "--diff-filter=U"); rerr == nil && strings.TrimSpace(before) != "" {
			// 进入前已有未决冲突（他人在修）=诚实 defer，不冒充可合并。
			res.Deferred = true
			res.Reason = "worktree 已有未决冲突：" + strings.TrimSpace(before)
			return repoPushKeepEvidence(ctx, dir, base, branch, res)
		}
		out, rerr := repoPushGit(ctx, wt, "rebase", base)
		if rerr != nil {
			conf, _, _ := repoPushGitBytes(ctx, wt, "diff", "--name-only", "--diff-filter=U")
			_, _ = repoPushGit(ctx, wt, "rebase", "--abort") // 不留半 rebase 态污染 worktree
			res.Deferred = true
			res.Reason = "rebase 冲突（" + strings.TrimSpace(conf) + "）：" + strings.TrimSpace(out)
			return repoPushKeepEvidence(ctx, dir, base, branch, res)
		}
		// rebase 可能改写 tip——交付核对应以 rebase 后为准（失败=保留 rebase 前 tip）。
		if tip, err := repoPushGit(ctx, wt, "rev-parse", "HEAD"); err == nil {
			res.Commit = strings.TrimSpace(tip)
		}
	}
	// worktree 缺席=诚实降级（不冒充已 rebase）；连接器自身 is-ancestor 幂等兜底。

	// #222 零净提交判定（rebase 后口径）：分支存在但 tip 已在基线=会话未产出改动。
	// 但「已在本地基线」≠「已交付」——若 tip 未落地 origin（上一拍合并后 push 失败/静默
	// no-op），先桥侧补推一次再核对：推得动=本轮无新增合并但历史提交已落地（skipped，
	// 不算缺口）；推不动=local-only 缺口显式暴露（重试不静默冒充成功）。
	if cnt, err := repoPushGit(ctx, dir, "rev-list", "--count", base+".."+branch); err == nil && strings.TrimSpace(cnt) == "0" {
		if repoPushDelivered(ctx, dir, base, branch, res.Commit) {
			// 本支无净提交（tip 已在 origin）——无交付面；基线补推归有提交的支/connector。
			res.Skipped = true
			res.Commit = ""
			res.Reason = "子链零提交（tip 已在 origin/" + base + "，无净改动可交付）"
			return res
		}
		// 上一拍已并入本地 base、push 未落地/静默失败：桥侧补推（分支证据 + 基线）。
		repoPushPublishBranch(ctx, dir, branch, res.Commit)
		if repoPushBaseAhead(ctx, dir, base) {
			repoPushPublishBase(ctx, dir, base)
		}
		if repoPushDelivered(ctx, dir, base, branch, res.Commit) {
			res.Skipped = true
			res.Delivered = true // 桥侧补推成功=历史提交已落地，不算缺口
			res.Reason = "子链零净提交（上一拍合并已补推 origin/" + base + "）"
			return res
		}
		res.Gap = true
		res.Deferred = true
		res.Reason = "[delivery-gap] 分支 " + branch + " commit " + repoPushShortSHA(res.Commit) +
			" 已在本地 " + base + " 但未落地 origin（local-only：桥侧补推失败，需修复 push 通路）"
		return res
	}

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
		return repoPushKeepEvidence(ctx, dir, base, branch, res)
	}
	out, err := c.Invoke(ctx, op, raw)
	if err != nil {
		res.Deferred = true // 含真合并冲突/网络失败——缺口入 note，不冒充成功
		res.Reason = truncateNote(err.Error())
		// #222：connector 可能已本地合并、push 阶段才失败——先桥侧补推基线，再按
		// origin 落地事实判缺口（推得动=已交付；推不动=local-only 显式暴露）。
		return repoPushKeepEvidence(ctx, dir, base, branch, res)
	}
	// ③ #222 交付核对分两步：connector 回执成功 ≠ 真并入基线 ≠ 真落地 origin。
	// (a) 真并入：tip 必须是本地 base 的祖先（静默 no-op 的 connector 会回执成功却没合并）；
	// (b) 真落地：tip 被 origin/<base> 包含或 origin/<branch> 指向同 SHA。
	// 先核对 (a)：回执成功却未并入=静默 no-op，判缺口（不靠推支掩盖未合并且不冒充 merged）。
	if _, merr := repoPushGit(ctx, dir, "merge-base", "--is-ancestor", res.Commit, base); merr != nil {
		res.Gap = true
		res.Deferred = true
		res.Reason = "[delivery-gap] connector 回执成功但 commit " + repoPushShortSHA(res.Commit) +
			" 未并入 " + base + "（local-only：静默 no-op）：" + truncateNote(string(out))
		return res
	}
	// (b) 合并成功：push 失败/静默 no-op 的现场由桥侧补推一次（责任真空自愈），再核对落地。
	if repoPushBaseAhead(ctx, dir, base) {
		repoPushPublishBase(ctx, dir, base)
	}
	repoPushPublishBranch(ctx, dir, branch, res.Commit) // 分支证据面：子链 commit 有对应 origin 分支
	res.Delivered = repoPushDelivered(ctx, dir, base, branch, res.Commit)
	if !res.Delivered {
		res.Gap = true
		res.Deferred = true
		res.Reason = "[delivery-gap] 分支 " + branch + " commit " + repoPushShortSHA(res.Commit) +
			" 未落地 origin（local-only；connector 回执=" + truncateNote(string(out)) + "）"
		return res
	}
	res.Merged = true
	res.SHA = repoPushShortSHA(res.Commit)
	res.Reason = truncateNote(string(out))
	return res
}

// repoPushKeepEvidence 合并不了（冲突/失败）时的证据保全（#222）：子链 commit 必须有对应
// origin 分支——即使本轮不能合并，也先把本支 tip 推到 origin（不悬在 worktree）；本地 base
// 若已压着上一拍「已并未推」的提交，顺带补推。推不动且 origin 无该 commit 才是真交付缺口。
func repoPushKeepEvidence(ctx context.Context, dir, base, branch string, res repoBranchResult) repoBranchResult {
	if strings.TrimSpace(res.Commit) == "" {
		return res
	}
	repoPushPublishBranch(ctx, dir, branch, res.Commit)
	if repoPushLocalMergedOnly(ctx, dir, base, res.Commit) {
		repoPushPublishBase(ctx, dir, base)
	}
	res.Delivered = repoPushDelivered(ctx, dir, base, branch, res.Commit)
	if !res.Delivered {
		res.Reason = "[delivery-gap] 分支 " + branch + " commit " + repoPushShortSHA(res.Commit) +
			" 未落地 origin（local-only）：" + res.Reason
		res.Gap = true
		res.Deferred = true
	}
	return res
}

// repoPushPublishBranch 把本支 tip 推到 origin/<branch>（#222 证据面：子链 commit 必须有
// 对应 origin 分支——即使合并冲突也先在 origin 留支，不悬在 worktree）。幂等：远端已是
// 该 tip=零动作；返回是否已同 SHA。
func repoPushPublishBranch(ctx context.Context, dir, branch, commit string) bool {
	commit = strings.TrimSpace(commit)
	if commit == "" || strings.TrimSpace(branch) == "" {
		return false
	}
	if out, err := repoPushGit(ctx, dir, "rev-parse", "origin/"+branch); err == nil && strings.TrimSpace(out) == commit {
		return true
	}
	if _, err := repoPushGit(ctx, dir, "push", "--force-with-lease", "origin", commit+":refs/heads/"+branch); err != nil {
		return false
	}
	out, err := repoPushGit(ctx, dir, "rev-parse", "origin/"+branch)
	return err == nil && strings.TrimSpace(out) == commit
}

// repoPushPublishBase 补推基线（connector 合并成功但 push 失败/静默 no-op 的桥侧自愈）。
func repoPushPublishBase(ctx context.Context, dir, base string) bool {
	_, err := repoPushGit(ctx, dir, "push", "origin", base)
	return err == nil
}

// repoPushBaseAhead 本地 base 领先 origin/base（有未推提交）。
func repoPushBaseAhead(ctx context.Context, dir, base string) bool {
	local, err1 := repoPushGit(ctx, dir, "rev-parse", base)
	remote, err2 := repoPushGit(ctx, dir, "rev-parse", "origin/"+base)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.TrimSpace(local) != strings.TrimSpace(remote)
}

// repoPushDelivered 单支落地核对（只读 git 面；commit 空=不可证=未落地）。
// ① origin/<base> 已包含该 commit（repo-push 合并推基线语义）；
// ② origin/<branch> 指向同 commit（分支自推/人工补推语义）。
func repoPushDelivered(ctx context.Context, dir, base, branch, commit string) bool {
	commit = strings.TrimSpace(commit)
	if commit == "" {
		return false
	}
	if _, err := repoPushGit(ctx, dir, "merge-base", "--is-ancestor", commit, "origin/"+base); err == nil {
		return true
	}
	if out, err := repoPushGit(ctx, dir, "rev-parse", "origin/"+branch); err == nil && strings.TrimSpace(out) == commit {
		return true
	}
	return false
}

// repoPushLocalMergedOnly 本支 commit 已进本地 base、但 origin/base 尚无——local-only
// 判定（push 失败/静默 no-op 的合并后现场）。commit 空/未并本地= false。
func repoPushLocalMergedOnly(ctx context.Context, dir, base, commit string) bool {
	commit = strings.TrimSpace(commit)
	if commit == "" {
		return false
	}
	if _, err := repoPushGit(ctx, dir, "merge-base", "--is-ancestor", commit, base); err != nil {
		return false
	}
	_, err := repoPushGit(ctx, dir, "merge-base", "--is-ancestor", commit, "origin/"+base)
	return err != nil
}

// repoPushShortSHA 短 SHA 词形（回执可读；短于 7 位原样，不编造）。
func repoPushShortSHA(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

// repoPushDeliveryStatus 本批交付状态（#222 建议③）：全部有 commit 的支都落地=pushed；
// 有 commit 未落地=local-only；无 commit= none。
func repoPushDeliveryStatus(results []repoBranchResult) string {
	hasCommit, allDelivered := false, true
	for _, r := range results {
		if strings.TrimSpace(r.Commit) == "" {
			continue
		}
		hasCommit = true
		if !r.Delivered {
			allDelivered = false
		}
	}
	switch {
	case !hasCommit:
		return workflow.DeliveryNone
	case allDelivered:
		return workflow.DeliveryPushed
	default:
		return workflow.DeliveryLocalOnly
	}
}

// repoPushHasGap 本批是否含交付缺口（push 通路失败/回执成功但未落地）。
func repoPushHasGap(results []repoBranchResult) bool {
	for _, r := range results {
		if r.Gap {
			return true
		}
	}
	return false
}

// repoPushPartition 结果二分（保留声明序——回执可复现）。
func repoPushPartition(results []repoBranchResult) (merged, deferred []string) {
	for _, r := range results {
		if r.Skipped {
			continue // #222：零提交子链无交付面——不计合并/defer（不触 retry-develop）
		}
		if r.Gap {
			continue // #222：交付缺口单独入 note（不混入内容冲突 defer 词形）
		}
		if r.Deferred {
			deferred = append(deferred, r.Branch+"（"+r.Reason+"）")
		} else {
			merged = append(merged, r.Branch+"@"+r.SHA) // #129：SHA 随支入账（回评带落地证据）
		}
	}
	return merged, deferred
}

// repoPushGaps 交付缺口支明细（branch（[delivery-gap] reason）——note 单列，不混入内容冲突）。
func repoPushGaps(results []repoBranchResult) []string {
	var out []string
	for _, r := range results {
		if r.Gap {
			out = append(out, r.Branch+"（"+r.Reason+"）")
		}
	}
	return out
}

// repoPushSkipped 零提交子链（分支缺席/无净改动）——note 如实列数，不冒充交付。
func repoPushSkipped(results []repoBranchResult) []string {
	var out []string
	for _, r := range results {
		if r.Skipped {
			out = append(out, r.Branch)
		}
	}
	return out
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

// listIssueBranches 本地检出里按前缀列在制修复分支（sorted；无 git=空）。
func listIssueBranches(dir, prefix string) []string {
	out := gitOut(dir, "for-each-ref", "--format=%(refname:short)", "refs/heads/"+prefix+"issue-*")
	var bs []string
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			bs = append(bs, ln)
		}
	}
	sort.Strings(bs)
	return bs
}

// resolvePushParams repo-push 参数缺口上卷（#341 后续：release 判定已通、push 调用缺
// dir/number——两键都不在节点声明里，也不该由 LLM 发明）：
//
//   - dir：--code-repo name=path 本地检出映射按 repo 名（声明值 → involved 词形，批触发
//     批词形 Repository/<scope>/<repo> 无 #n 尾段也认）解析；映射缺席=保持缺席——连接器
//     「缺 dir（本地检出位置未声明——显式缺口不猜测）」词形原样保留，不猜路径。
//   - number：链锚 issue 号（优先级 Relations/issues → involved #n 词形 → SubRuns 数值
//     itemKey 首个）；全缺席=保持缺席（不编造 issue 号）。
func (b *opsRunBridge) resolvePushParams(run workflow.RunRecord, params map[string]any) {
	if _, has := params["dir"]; !has && len(b.codeRepos) > 0 {
		repo, _ := params["repo"].(string)
		if repo == "" {
			repo = pushRepoName(run.Involved)
		}
		if dir, ok := b.codeRepos[repo]; ok && dir != "" {
			params["dir"] = dir
		}
	}
	if _, has := params["number"]; !has {
		if num := pushChainIssueNumber(run); num > 0 {
			params["number"] = num
		}
	}
}

// pushRepoName run.Involved → 仓库名（带 #n 词形走 involvedRepoIssue；批触发词形
// Repository/<scope>/<repo> 无 #n 尾段=取末段仓库名——repo-push 是批域 op，仓库名即解析目标）。
func pushRepoName(involved string) string {
	if repo, _, ok := involvedRepoIssue(involved); ok {
		return repo
	}
	name := involved
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimSpace(name)
}

// pushChainIssueNumber 链锚 issue 号解析（首命中即返回；全缺席=0 不编造）：
// ① run.Relations.issues 在册号；② involved #<n> 词形；③ SubRuns 数值 itemKey（扇出
// 子链键=issue 号既有词形）首个。
func pushChainIssueNumber(run workflow.RunRecord) int64 {
	for _, is := range run.Relations.Issues {
		if is.Number > 0 {
			return is.Number
		}
	}
	if _, num, ok := involvedRepoIssue(run.Involved); ok {
		return num
	}
	for _, sr := range run.SubRuns {
		if n := issueNumberOf(sr.ItemKey); n > 0 {
			return n
		}
	}
	return 0
}
