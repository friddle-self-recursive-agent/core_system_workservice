// deferledger275.go —— issue #275：defer 判定产物补全（判决快照 + 重复搁置累积账）。
//
// 现象（生产 run 26118/301 实证）：决策类节点走 defer/搁置时 run 视图只见一条
// `on defer` 转移行——判决理由是否落 docs、是否挂 run、llmSnapshots 是否留痕全凭
// 后续节点自觉，界面无从回答「为什么不处理」。本账补齐两半：
//   - 机械判决快照：defer 判定（apply-doc defer 项 / judge 无批可判）不调 LLM 也要留
//     判决快照（kind=defer——判决由上游 batch-judge LLM 产出、本节点继承转发，快照词面
//     明示继承形态）
//   - 专用 defer 账：按 (involved 锚, 计划项) 键的累积搁置账（DocumentDiff 形态——
//     scheme 已注册 kind，不扩散注册面）。同一 issue 连续多轮 defer 时 count 递增，
//     判定文档/产物摘要/history 附「重复搁置第 N 轮」——「反复受理但不推进」的静默
//     循环在 run 视图与 docs DB 双面可见（issue 期望 3）。
//
// 账读写失败一律降级为 logf 留痕、不阻断 defer 主链（收束优先，账是增强面）。
package approvaldiff

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// deferLedgerMaxRuns 账内 run 留痕条数上限（尾向保留——账文档不随反复 defer 无界膨胀）。
const deferLedgerMaxRuns = 20

// deferCountRe 账文档 deferCount 形态（deferLedgerBump 回读解析）。
var deferCountRe = regexp.MustCompile(`(?m)^\s*deferCount:\s*(\d+)\s*$`)

// deferLedgerDocName 专用 defer 账文档名（DocumentDiff 形态、与判定稿同锚同项键——
// 同一 (锚, 项) 恒映射同一份账，跨 run 跨重启累积）。
func deferLedgerDocName(run workflow.RunRecord, item *planItem) string {
	return "inneragent-defer-ledger-" + anchorSlug(run.Involved, run.Run) + "-" + slugKey(item.Key)
}

// deferLedgerRead 读账（缺席/读失败=零账零错误——账缺席按首次搁置起算）。
func (r *Runner) deferLedgerRead(ctx context.Context, run workflow.RunRecord, item *planItem) (*repository.Object, int) {
	obj, err := r.planRepo().Get(ctx, schemelib.KindDocumentDiff, "global", deferLedgerDocName(run, item))
	if err != nil || obj == nil {
		return nil, 0
	}
	m := deferCountRe.FindSubmatch(obj.Content)
	if m == nil {
		return obj, 0
	}
	n, _ := strconv.Atoi(string(m[1]))
	return obj, n
}

// deferLedgerBump 账 +1 并写回（返回新计数；0=账读写失败已降级——调用方不追加形态）。
// 幂等：当前 run 已在账留痕=同一 run 的重放，回读现计数不重复 +1。
func (r *Runner) deferLedgerBump(ctx context.Context, run workflow.RunRecord, item *planItem) int {
	obj, prev := r.deferLedgerRead(ctx, run, item)
	prior := map[string]bool{}
	var runs []string
	if obj != nil {
		for _, line := range strings.Split(string(obj.Content), "\n") {
			s := strings.TrimSpace(line)
			if !strings.HasPrefix(s, "- run") {
				continue
			}
			rn := strings.TrimPrefix(s, "- run")
			prior[rn] = true
			runs = append(runs, rn)
		}
	}
	cur := fmt.Sprint(run.Run)
	if prior[cur] {
		return prev // 重放——账已在，不重复 +1
	}
	runs = append(runs, cur)
	count := prev + 1
	if len(runs) > deferLedgerMaxRuns {
		runs = runs[len(runs)-deferLedgerMaxRuns:]
	}
	rv := int64(0)
	name := deferLedgerDocName(run, item)
	if obj != nil {
		rv = obj.ResourceVersion
	}
	var b strings.Builder
	b.WriteString("apiVersion: core/v1\nkind: DocumentDiff\nmetadata:\n  name: " + name +
		"\n  scope: global\n  labels: {core/origin: workflow-engine}\nspec:\n  target: " + quoteYAML(run.Involved) +
		"\n  item: " + quoteYAML(item.Key) + "\n  op: defer-ledger\n  deferCount: " + strconv.Itoa(count) + "\n  runs:\n")
	for _, rn := range runs {
		b.WriteString("    - run" + rn + "\n")
	}
	if _, _, err := r.planRepo().Write(ctx, &repository.Object{Kind: schemelib.KindDocumentDiff, Scope: "global",
		Name: name, ResourceVersion: rv, Content: []byte(b.String())}, "workflow-engine",
		"defer-ledger:run:"+fmt.Sprint(run.Run)); err != nil && !isLedgerBenign(err) {
		r.G.Logf("defer-ledger: run %d 项 %s 账 +1 写回失败（降级留痕不阻断）: %v", run.Run, item.Key, err)
		return 0
	}
	return count
}

// isLedgerBenign 账写回的可忽略形态（已存在=并发首写竞态赢了别家、乐观锁冲突=并发
// +1 竞态——账在即可，下一次 defer 会再 +1）。
func isLedgerBenign(err error) bool {
	if err == nil || errors.Is(err, repository.ErrAlreadyExists) {
		return true
	}
	var ce *repository.ConflictError
	return errors.As(err, &ce)
}

// deferRepeatSuffix 重复搁置形态（count≤1=首次，空串——判定文档/产物摘要共用单点）。
func deferRepeatSuffix(count int) string {
	if count <= 1 {
		return ""
	}
	return fmt.Sprintf("（重复搁置第 %d 轮——累计账 inneragent-defer-ledger）", count)
}

// landDeferVerdictSnapshot 机械判决快照入库（#275：defer 不调 LLM 也留判决快照——
// 直落包级 landLLMSnapshot，provider/model 显式继承形态）。
func landDeferVerdictSnapshot(r *Runner, run workflow.RunRecord, node workflow.NodeView, verdict, reason string) {
	if r == nil {
		return
	}
	sys := "defer 判定快照（机械继承转发）：判决由 batch-judge 产出，本节点按计划项 action=defer 收束，不发起本次 LLM 调用。"
	user := fmt.Sprintf("run=%d involved=%s\nverdict: %s\nreason: %s", run.Run, run.Involved, verdict, reason)
	landLLMSnapshot(r.Runs, run, node, "defer", sys, user, "batch-judge(继承转发)", "", nil)
}
