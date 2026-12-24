// deferescalate413.go —— issue #413 第 2(b)：同单 defer≥2 自动升级（换策略重入），不再无限滤重。
//
// 现象（#374/#389 实证）：judge 滤重死闸（#111 在途滤重 / #330 判据③ zero-commit-gap
// 滤重）把 issue 判 fix 机械收敛回 defer，下一轮又判 fix 又被收敛——「反复受理但不推进」
// 的静默循环。#275 的 defer 账已把重复搁置计数落 inneragent-defer-ledger（跨 run 跨重启
// 累积），但计数只呈现不消费——永远滤重，永不升级。
//
// 本闸在 judge 计划定形前消费该账：defer 项理由带 [zero-commit-gap] 滤重形态（滤重死闸
// 形态——在途/已 handled 的 defer 不在此列，升级它们会破坏「同单至多一条在途链」与 handled
// 语义）且账面 deferCount ≥ deferEscalateThreshold（2）时，机械改 fix 换策略重入（理由固化
// [defer-escalate] 升级形态——下一轮 judge 不再机械滤重），并把升级事实追加进账文档
// （escalated: run<N> 行——issue 状态记录双面可见：判定文档/产物摘要 + 账文档）。
//
// 边界：账读缺席/读失败=零升级；已升级过的项理由已带 [defer-escalate]
// 不重复升级形态（幂等——judge LLM 沿用理由重判时不叠加）。升级后走正常 fix 链：链失败
// 终态不被 #330 判据③ 锚定（failed 让位重发），链再 converged 零 commit 则重新滤重→
// 计数继续涨→再次升级——循环从「静默滤重」变「每次都真重入」。
package approvaldiff

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// deferEscalateThreshold 同单重复搁置升级阈值（#413 第 2 项：defer≥2 自动升级）。
const deferEscalateThreshold = 2

// deferEscalateMarker 升级形态锚（判定/账文档共用；幂等判据同源）。
const deferEscalateMarker = "[defer-escalate]"

// zeroCommitGapMarker #330 判据③ judge 滤重形态锚（zerocommit330.go 单点产出——本闸只
// 升级「滤重死闸」类 defer，不碰在途/handled/bind 语义 defer）。
const zeroCommitGapMarker = "[zero-commit-gap]"

// guardDeferEscalation 同单 defer≥2 升级闸（judge 计划定形前、#323 静默告警前执行；调用方
// 持锁外——账读写经 planRepo 独立面）。返回升级改写数。
//   - 只作用 Action=defer 且 Reason 带 [zero-commit-gap] 的项（滤重死闸形态）；
//   - 账计数按 (issue 锚, 计划项) 读 #275 账——judge 父 run 的 involved 是 Workflow 形态，
//     账键必须按子流程 involved 形态（Repository/global/<repo>#<key>）构造，与 apply-doc
//     defer 入库同键（anchorSlug 归一后同串），否则读不到跨轮累积账；
//   - count ≥ 2 → Action=fix 换策略重入 + [defer-escalate] 理由固化 + 账文档留痕。
func (r *Runner) guardDeferEscalation(ctx context.Context, run workflow.RunRecord, items []planItem, repo string) int {
	if r == nil {
		return 0
	}
	n := 0
	for i := range items {
		if items[i].Action != "defer" {
			continue
		}
		if !strings.Contains(items[i].Reason, zeroCommitGapMarker) {
			continue // 只升级滤重死闸类 defer（在途/handled/bind defer 不动）
		}
		if strings.Contains(items[i].Reason, deferEscalateMarker) {
			continue // 已是升级形态——幂等，不叠加
		}
		anchor := escalateAnchor(items[i], repo)
		if anchor == "" {
			continue
		}
		lrun := run
		lrun.Involved = anchor // 账键按子流程 involved 形态——与 apply-doc defer 入库同键
		_, count := r.deferLedgerRead(ctx, lrun, &items[i])
		if count < deferEscalateThreshold {
			continue // 账缺席/不足阈值=零升级
		}
		items[i].Action = "fix"
		items[i].Reason = fmt.Sprintf("%s issue #%s 已连续 ≥%d 轮搁置（inneragent-defer-ledger deferCount=%d）"+
			"——judge 滤重不再无限循环，自动升级换策略重入（#413 第 2 项：同单 defer≥2 升级）；原滤重理由：%s",
			deferEscalateMarker, items[i].Key, deferEscalateThreshold, count, mergeReason(items[i].Reason))
		r.deferLedgerMarkEscalated(ctx, lrun, &items[i])
		n++
	}
	return n
}

// escalateAnchor 计划项的 issue 锚形态（子流程 involved 同款 Repository/global/<repo>#<key>；
// involved 已补全的项直用——repo 缺席且 involved 空=空串零升级，不发明锚）。
func escalateAnchor(item planItem, repo string) string {
	if v := strings.TrimSpace(item.Involved); v != "" {
		return v
	}
	if repo == "" {
		return ""
	}
	return "Repository/global/" + repo + "#" + item.Key
}

// deferLedgerMarkEscalated 升级事实追加进账文档（escalated: run<N> 行——账是 issue 状态
// 记录的持久面，升级动作不只在判定稿词面）。幂等：同 run 已留痕不重复写；读写失败降级
// logf 留痕不阻断（isLedgerBenign 同口径）。
func (r *Runner) deferLedgerMarkEscalated(ctx context.Context, run workflow.RunRecord, item *planItem) {
	obj, err := r.planRepo().Get(ctx, schemelib.KindDocumentDiff, "global", deferLedgerDocName(run, item))
	if err != nil || obj == nil {
		if r.G != nil && r.G.Logf != nil {
			r.G.Logf("defer-escalate: run %d 项 %s 升级留痕读账失败（降级不阻断）: %v", run.Run, item.Key, err)
		}
		return
	}
	line := "  escalated: run" + fmt.Sprint(run.Run)
	if strings.Contains(string(obj.Content), line) {
		return // 幂等——同一 run 重放不重复留痕
	}
	content := strings.TrimRight(string(obj.Content), "\n") + "\n" + line + "\n"
	objWrite := &repository.Object{Kind: schemelib.KindDocumentDiff, Scope: "global",
		Name: deferLedgerDocName(run, item), ResourceVersion: obj.ResourceVersion,
		Content: []byte(content)}
	if _, _, err := r.planRepo().Write(ctx, objWrite, "workflow-engine",
		"defer-escalate:run:"+fmt.Sprint(run.Run)); err != nil && !isLedgerBenign(err) {
		if r.G != nil && r.G.Logf != nil {
			r.G.Logf("defer-escalate: run %d 项 %s 升级留痕写回失败（降级不阻断）: %v", run.Run, item.Key, err)
		}
	}
}
