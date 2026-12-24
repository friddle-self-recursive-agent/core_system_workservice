// verifystorm429.go —— issue #429：verify 风暴熔断闸（judge 计划定形前消费）。
//
// 现象（#429 实证 12:47-13:01Z 产线）：大型架构单（#426）整单下发 → 修复链写到 Verifying
// 被 connectops-code-audit 硬闸拒（verify 闸诚实拒绝半成品——闸本身工作正常）→ failed 零
// 提交 → retry-develop 重入 → 再失败：15+ 条 failed 残骸（30647-30698）烧资源。#330 defer
// 滤重已开始生效，但滤重 defer 经 #413 升级闸 ≥2 轮又机械改 fix 重入——「verify 必败」的
// issue 在 fix↔defer↔fix 里无限烧。
//
// 本闸=第三态熔断：同 issue 修复链 failed 且零提交且判定结论带 verify 拒绝形态
// （verify-blocked/retry-develop）的**不同 run** 计数 ≥3 → 熔断：fix 机械改 defer 直接回帖
// （理由固化 [verify-storm-breaker] 形态 + needs-friddle + 建议人工拆分为可消化小单——
// 大单拆分是病根，#426 P1/P2/P3 即范例），并经 connectops-gh issue-label 给 issue 打
// needs-friddle 标签（通路缺席=缺口日志不阻断——「若通路可用」口径，与 #360 同）。
// 理由携「已实证」证据形态（失败链 run 清单）——不被 #323 静默告警转回 fix。
//
// 计数持久化（#413 defer 账同款留痕）：inneragent-verify-breaker-ledger-<锚>-<项>
// DocumentDiff 文档，verifyFailCount 累积 + runs 留痕（幂等按 run 序号去重）；**成功落码
// 清零**：该 issue 任一 run 携关联 commit（Relations.Commits）即把账重置（resetAfterRun=
// 清零轮 run 号——此后只计比它新的失败 run，成功历史不再拖累新失败计数）。
// 账读写失败降级 logf 不阻断（deferledger275 同口径）。
package approvaldiff

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// verifyStormBreakerThreshold verify 三败熔断阈值（#429 缺口 1 建议值 3）。
const verifyStormBreakerThreshold = 3

// verifyStormBreakerMarker 熔断形态锚（判定理由单点产出，judge/回帖/测试同源）。
const verifyStormBreakerMarker = "[verify-storm-breaker]"

// NeedsFriddleLabel needs-friddle 标签形态（人工拆分待办标——与 #345 bind 词域同源）。
const NeedsFriddleLabel = "needs-friddle"

// verifyBreakerCountRe 账文档 verifyFailCount 形态（账回读解析）。
var verifyBreakerCountRe = regexp.MustCompile(`(?m)^\s*verifyFailCount:\s*(\d+)\s*$`)

// verifyBreakerResetRe 账文档 resetAfterRun 形态（成功落码清零水位——只计比它新的失败）。
var verifyBreakerResetRe = regexp.MustCompile(`(?m)^\s*resetAfterRun:\s*(\d+)\s*$`)

// verifyBlockWords verify 硬闸拒绝判定结论词域（retry42_advance histAppend/landNodeVerdict
// 落的历史边词/节点判定结论——routes_metrics_business verifyBlockWords 同域同源）。
var verifyBlockWords = map[string]bool{"verify-blocked": true, "retry-develop": true}

// runVerifyBlocked run 是否带 verify 硬闸拒绝判定结论（history 边词或 #353 节点判定结论任一命中）。
func runVerifyBlocked(c workflow.RunRecord) bool {
	for _, h := range c.History {
		if verifyBlockWords[h.On] {
			return true
		}
	}
	for _, v := range c.NodeVerdicts {
		if verifyBlockWords[v.Word] {
			return true
		}
	}
	return false
}

// verifyStormResidue verify 风暴残骸扫描（runs 投影即时查询，零外呼）：
//   - failed[key]：failed ∧ 零关联 commit ∧ verify 拒绝判定结论 ∧ 锚到该 issue 的 run 词清单
//     （run 形态 "run<N>"——账留痕幂等键）；
//   - landedRun[key]：该 issue 携关联 commit（成功落码证据）的最大 run 号——计数清零水位。
//
// runs 缺席=零残骸；锚解析复用 failedRunIssueAnchor
// （involved 优先、合法 fanout 尾段兜底——#129/#219 同口径）。
func verifyStormResidue(runs ChildRunReader) (failed map[string][]string, landedRun map[string]int) {
	failed, landedRun = map[string][]string{}, map[string]int{}
	if !runsReadable(runs) {
		return failed, landedRun
	}
	for _, c := range runsBoundedOrEmpty(runs).Runs {
		k, _, _ := failedRunIssueAnchor(c)
		if k == "" {
			continue
		}
		if len(c.Relations.Commits) > 0 {
			if c.Run > int64(landedRun[k]) {
				landedRun[k] = int(c.Run)
			}
			continue
		}
		if c.Status == workflow.RunFailed && runVerifyBlocked(c) {
			rn := "run" + strconv.FormatInt(c.Run, 10)
			if !containsString(failed[k], rn) {
				failed[k] = append(failed[k], rn)
			}
		}
	}
	return failed, landedRun
}

// verifyBreakerLedgerName 熔断账文档名（DocumentDiff 形态——#413 defer 账同款留痕；
// 同一 (锚, 项) 恒映射同一份账，跨 run 跨重启累积）。
func verifyBreakerLedgerName(run workflow.RunRecord, key string) string {
	return "inneragent-verify-breaker-ledger-" + anchorSlug(run.Involved, run.Run) + "-" + slugKey(key)
}

// verifyBreakerLedgerRead 读账：计数、清零水位、已计 run 词清单（缺席/读失败=零账零错误）。
func (r *Runner) verifyBreakerLedgerRead(ctx context.Context, run workflow.RunRecord, key string) (count, resetAfter int, runs []string) {
	obj, err := r.planRepo().Get(ctx, schemelib.KindDocumentDiff, "global", verifyBreakerLedgerName(run, key))
	if err != nil || obj == nil {
		return 0, 0, nil
	}
	if m := verifyBreakerCountRe.FindSubmatch(obj.Content); m != nil {
		count, _ = strconv.Atoi(string(m[1]))
	}
	if m := verifyBreakerResetRe.FindSubmatch(obj.Content); m != nil {
		resetAfter, _ = strconv.Atoi(string(m[1]))
	}
	for _, line := range strings.Split(string(obj.Content), "\n") {
		if s := strings.TrimSpace(line); strings.HasPrefix(s, "- run") {
			runs = append(runs, strings.TrimPrefix(s, "- run"))
		}
	}
	return count, resetAfter, runs
}

// verifyBreakerLedgerWrite 账写回（#413 同款：读写失败降级 logf 不阻断）。
func (r *Runner) verifyBreakerLedgerWrite(ctx context.Context, run workflow.RunRecord, key string, count, resetAfter int, runs []string, why string) {
	var b strings.Builder
	b.WriteString("apiVersion: core/v1\nkind: DocumentDiff\nmetadata:\n  name: " + verifyBreakerLedgerName(run, key) +
		"\n  scope: global\n  labels: {core/origin: workflow-engine}\nspec:\n  target: " + quoteYAML(run.Involved) +
		"\n  item: " + quoteYAML(key) + "\n  op: verify-breaker-ledger\n  verifyFailCount: " + strconv.Itoa(count) +
		"\n  resetAfterRun: " + strconv.Itoa(resetAfter) + "\n")
	if why != "" {
		b.WriteString("  lastNote: " + quoteYAML(why) + "\n")
	}
	if len(runs) > 0 {
		b.WriteString("  runs:\n")
		for _, rn := range runs {
			b.WriteString("    - " + rn + "\n")
		}
	}
	if _, _, err := r.planRepo().Write(ctx, &repository.Object{Kind: schemelib.KindDocumentDiff, Scope: "global",
		Name: verifyBreakerLedgerName(run, key), Content: []byte(b.String())}, "workflow-engine",
		"verify-breaker:run:"+fmt.Sprint(run.Run)); err != nil && !isLedgerBenign(err) {
		if r.G != nil && r.G.Logf != nil {
			r.G.Logf("verify-breaker: run %d issue #%s 账写回失败（降级留痕不阻断）: %v", run.Run, key, err)
		}
	}
}

// verifyBreakerBump 账 +N（只计账上未见过的失败 run 且序号 > 清零水位）；返回现计数
// （0=账写回失败已降级——调用方不据零计数熔断，诚实缺席）。
func (r *Runner) verifyBreakerBump(ctx context.Context, run workflow.RunRecord, key string, newRuns []string) int {
	count, resetAfter, seen := r.verifyBreakerLedgerRead(ctx, run, key)
	added := []string{}
	for _, rn := range newRuns {
		if containsString(seen, rn) {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(rn, "run")); err == nil && n <= resetAfter {
			continue // 清零水位前的失败不再计数（成功落码已清零——旧残骸不拖累新失败）
		}
		seen = append(seen, rn)
		added = append(added, rn)
	}
	if len(added) == 0 {
		return count
	}
	count += len(added)
	r.verifyBreakerLedgerWrite(ctx, run, key, count, resetAfter, seen,
		fmt.Sprintf("verify 拒绝残骸 +%d：+%s", len(added), strings.Join(added, ",")))
	return count
}

// verifyBreakerReset 成功落码清零（#429：计数随成功落码清零）。resetAfterRun=落码 run 号
// （清零水位——此后只计比它新的失败 run；成功历史不拖累新失败计数）。账文档保留
// （留痕不删——清零事实双面可见）。幂等：已在水位后且账空=不重写。
func (r *Runner) verifyBreakerReset(ctx context.Context, run workflow.RunRecord, key string, landedRun int, failedRuns []string) {
	count, resetAfter, _ := r.verifyBreakerLedgerRead(ctx, run, key)
	if count == 0 && resetAfter >= landedRun {
		return
	}
	r.verifyBreakerLedgerWrite(ctx, run, key, 0, landedRun, nil,
		fmt.Sprintf("issue #%s 修复链成功落码（run%d 关联 commit 在案）——verify 失败计数清零（#429）", key, landedRun))
}

// guardVerifyStormBreaker verify 三败熔断闸（judge 计划定形前、#323 静默告警前执行——熔断
// defer 理由自带「已实证」证据形态，不会被静默告警转回 fix）。返回熔断改写数。
//   - 账维护对本批全部带 issue 锚的项做（fix/defer 均记账——计数不依赖 judge 本轮判法）；
//   - 成功落码在案 → 先清零再计新失败；
//   - Action=fix 且账计数 ≥3 → 机械改 defer（形态固化 + needs-friddle 建议人工拆分）+
//     issue 打 needs-friddle 标签（通路缺席=缺口日志，不阻断计划入库）。
func (r *Runner) guardVerifyStormBreaker(ctx context.Context, run workflow.RunRecord, items []planItem, repo string) int {
	if r == nil {
		return 0
	}
	failed, landedRun := verifyStormResidue(r.Runs)
	if len(failed) == 0 && len(landedRun) == 0 {
		return 0
	}
	n := 0
	for i := range items {
		anchor := escalateAnchor(items[i], repo)
		if anchor == "" {
			continue
		}
		lrun := run
		lrun.Involved = anchor // 账键按子流程 involved 形态（#413 同款）
		key := items[i].Key
		if lr := landedRun[key]; lr > 0 {
			r.verifyBreakerReset(ctx, lrun, key, lr, failed[key])
		}
		count := r.verifyBreakerBump(ctx, lrun, key, failed[key])
		if items[i].Action != "fix" || count < verifyStormBreakerThreshold {
			continue
		}
		items[i].Action = "defer"
		items[i].Reason = fmt.Sprintf("%s issue #%s 修复链 verify 硬闸拒绝三败熔断：连续 ≥%d 条 failed 零提交"+
			"（已实证失败链：%s）——不再下发 fix，defer 回帖；单张整量下发超出链容量，建议人工拆分为可消化的"+
			"小单分期落码（needs-friddle；参考 #426 P1/P2/P3 拆分范例）——issue 打 needs-friddle 标签待人工裁决（#429 verify 风暴熔断）",
			verifyStormBreakerMarker, key, verifyStormBreakerThreshold, strings.Join(failed[key], ", ")) +
			mergeReason(items[i].Reason)
		if repo != "" {
			if err := LabelIssueViaOps(ctx, repo, key, NeedsFriddleLabel); err != nil {
				if r.G != nil && r.G.Logf != nil {
					r.G.Logf("judge: issue #%s needs-friddle 标签未打（issue-label 通路缺席——缺口留痕不阻断）: %v", key, err)
				}
			}
		}
		n++
	}
	return n
}
