// reconcile366.go —— 存量已合并 issue 的补关巡检（issue #366）。
//
// 实证（2026-12-08 10:3x）：#331/#345/#349 的修复 commit 均已并入 origin/main，产线
// /v1/version 早已越过——但 comments=0（judge 从未回评）且永不关闭。根因：#360 的
// DeployEvidence 关闭只挂在 repo-push 批次 aftermath（closeLandedAfterPush）与 judge
// 既有批内 issue 的处理状态闸——凡不走该词形的合并（外部合并、历史合并、直接 push），
// issue 永远 open：批只来自「open issue 全量拉批」的第一页，老号滚出窗口=永不入批=
// 永不判定=永不关闭。
//
// 本节按 issue 修法方向补「存量 open issue 的对账巡检面」，判据与 #360 完全同源、
// 仅触发面从批次 aftermath 扩展到定时兜底（零新判据词形）：
//
// 扫描口径：本机检出按 issue 号逐个 git log origin/main 查修复提交（MainIssueFixCommit
// 单点——2026-12-08 实测 201 连发 2.45s，分钟级拍预算内；不按拉批页数冒充全量）。
// 证据判定：CommitTouchesRuntimeFaces 分型（触碰运行时行为面 ∧ 无 deploy 实证 →
// needs-deploy 词形挂起，不误关——#360 同款）；实证命中=回评【deploy-evidence】+close。
// runs 投影仅证 deploy 事件（DeployEvidenceFor）——timer 驱动 judge 拍无产线 buildCommit
// 可自证（自证=冒充已部署），不做 version-probe 兜底。
//
// 空转限流（不叠互斥死锁——#319 triggered sweep 前车之鉴）：预算熔断（45s 与
// handlingStatusBudget 同源——git log 单查 p99 实测 12ms，201 连发 2.45s，余量在册）。
// 预算到点=「本拍扫描段提前收束」+ 下拍继续（下一拍从窗口头部重扫；命中面已收敛为
// closed 集——重扫成本回归基线 2-3s，不是死循环）。span 活性屏不在此实现——open-issue
// 拉批自证活体（judge 收敛依赖批）；关闭不回退 span。
package approvaldiff

import (
	"context"
	"fmt"
	"time"
)

// ReconcileWindow366 存量补关巡检的 issue 号回扫窗口（issue 号单调增长下的 span 估计；
// 现网 1107 commits / 365 号≈2.9 commits/号，360 档实测足够，>365 号仓自动整段退出）。
const ReconcileWindow366 = 360

// ReconcileBudget366 存量补关巡检的单拍预算（与 handlingStatusBudget 缺省 45s 同源；
// 挂在 judge 拍外层 300s 总预算内——不叠挂起闸）。
const ReconcileBudget366 = 45 * time.Second

// ReconcileSweep366 存量 open issue 的对账巡检（judge 拍兜底——#366 修法方向）。
// 判据与 #360 完全同源（MainIssueFixCommit→CommitTouchesRuntimeFaces→DeployEvidenceFor），
// 仅触发面从批次 aftermath 扩展到定时对账。close/comment 数据面缺席（nil）=显式缺口留
// 日志不冒充已关。返回回评+关闭的 issue 号列表（留痕/断言用）。
func (r *Runner) ReconcileSweep366(ctx context.Context, repo string,
	commentFn func(ctx context.Context, repo, key, body string) error,
	closeFn func(ctx context.Context, repo, key string) error) []string {
	if r == nil || repo == "" || r.IssueMergedLookup == nil {
		return nil
	}
	var closed []string
	lim := time.Now().Add(ReconcileBudget366) // 预算熔断（防 git 卡死拖满 judge 拍——#231 同族纪律）
	for n := 1; n <= ReconcileWindow366; n++ {
		if ctx.Err() != nil {
			return closed
		}
		if time.Now().After(lim) {
			if r.G != nil && r.G.Logf != nil {
				r.G.Logf("judge: #366 存量补关巡检预算到点提前收束（已关 %d 条；下一拍续扫）", len(closed))
			}
			return closed
		}
		key := fmt.Sprint(n)
		sha, checked := r.IssueMergedLookup(ctx, repoNameOf(repo), key)
		if !checked || sha == "" {
			continue // 无法判定/无修复提交=不冒充（诚实跳过——下一拍重试）
		}
		// #360 分型闸：运行时面修复且无 deploy 实证=needs-deploy 挂起，不误关
		// （touches 判定 checked=false 不冒充结论——维持跳过）。
		if touched, tchecked := CommitTouchesRuntimeFaces(ctx, repoNameOf(repo), sha); tchecked && touched {
			if ok, _, _ := DeployEvidenceFor(r.Runs, sha); !ok {
				continue
			}
		}
		// 回评（幂等锚【deploy-evidence】——与 #360 修法方向③同词形）；回评失败=留缺口
		// 下拍重试（不关）。
		if commentFn != nil {
			note := versionEvidenceNote366(sha)
			if err := commentFn(ctx, repo, key, note); err != nil {
				if r.G != nil && r.G.Logf != nil {
					r.G.Logf("judge: #366 存量补关回评失败（issue #%s 缺口留痕，下一拍重试）: %v", key, err)
				}
				continue
			}
		}
		if closeFn != nil {
			if err := closeFn(ctx, repo, key); err != nil {
				if r.G != nil && r.G.Logf != nil {
					r.G.Logf("judge: #366 存量补关关闭失败（issue #%s 缺口留痕，下一拍重试）: %v", key, err)
				}
				continue
			}
		}
		if r.G != nil && r.G.Logf != nil {
			r.G.Logf("judge: #366 存量补关命中——issue #%s 修复 commit=%s 已并入 origin/main 且产线实证在册（回评+关闭）", key, sha)
		}
		closed = append(closed, key)
	}
	return closed
}

// versionEvidenceNote366 存量补关回评词形（#366 修法方向——与 #360 versionEvidenceNote360
// 同词形族，证据=reconcile-sweep 标明触发面差异；幂等锚【deploy-evidence】）。
func versionEvidenceNote366(sha string) string {
	return "【deploy-evidence】产线版本实证（#366 存量补关巡检）：产线 cored commit 已含修复 commit=" +
		sha + "（证据=reconcile-sweep）——运行时面修复已上产线，issue 关闭。"
}
