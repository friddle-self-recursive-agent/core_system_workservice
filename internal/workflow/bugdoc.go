// bugdoc.go —— BugDoc invalidate 收尾执行面（T-ENG-01，workflow.md BugDoc invalidate 节）。
//
// 裁定：报告归档（report-archive）的**缺省路径=标记失效（invalidate），不是删除**——
// 证据留存（修复凭据不消失）；cleanTempBugDoc=false=keep（保留原样不标记）。声明面投影
// 已在 objspec.go 修齐（cleanTempBugDoc=true 旧词形 delete → invalidate；双缺省 → invalidate）。
//
// 执行面：run 收束（converged）且 involved 指向临时 BugDoc、投影策略=invalidate 时，锁内
// 收集 + 出锁回调 OnBugDocInvalidate（装配层落 label core/invalidated=true / spec.status=
// invalidated——引擎零文档写依赖，与 OnEscalate 同款解耦）；同一 run 只回调一次（history
// 行 EdgeBugDocInvalidated 幂等锚）。keep/delete=零动作（delete 语义由既有删除面承担，
// 本面不做——裁定只把缺省路径改为标记失效）。
package workflow

import (
	"strings"
	"time"
)

// EdgeBugDocInvalidated BugDoc 收尾标记失效的轨迹行词（run history on=——幂等锚+可见性锚）。
const EdgeBugDocInvalidated = "bugdoc-invalidated"

// BugDocInvalidatedLabel 装配层落 label 的键值对（cmd/cored 执行侧消费——单点词形零双源）。
const BugDocInvalidatedLabel = "core/invalidated=true"

// bugDocRefOf run.Involved → 临时 BugDoc 引用词形（kind/scope/name 三段锚；kind 段=BugDoc
// 大小写不敏感——命中即临时 bug 文档收尾对象；其余 involved=零作用）。
func bugDocRefOf(involved string) (ref string, ok bool) {
	parts := strings.Split(strings.TrimSpace(involved), "/")
	if len(parts) != 3 || !strings.EqualFold(parts[0], "BugDoc") {
		return "", false
	}
	if parts[1] == "" || parts[2] == "" {
		return "", false
	}
	return involved, true
}

// bugDocInvalidateLocked 收束拍判定（调用方持 r.mu——Advance 收敛落点调用）：involved 指向
// BugDoc ∧ 投影策略=invalidate ∧ 本 run 未标记过 → 落轨迹行 + 返回对象引用（锁外回调用）。
// 策略解析面缺席（nil）/非 object 源=零动作（builtin 源无 bugDocPolicy 投影——零翻转）。
func (r *RunLog) bugDocInvalidateLocked(run *RunRecord) string {
	ref, ok := bugDocRefOf(run.Involved)
	if !ok || r.opts.Specs == nil {
		return ""
	}
	if view := r.opts.Specs.ResolveSpec(run.Workflow); view.BugDocPolicy == "invalidate" {
		for _, h := range run.History {
			if h.On == EdgeBugDocInvalidated {
				return "" // 同 run 幂等（重推进拍不重报）
			}
		}
		run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase,
			On: EdgeBugDocInvalidated, At: stampNano(time.Now()),
			Note: "临时 BugDoc 标记失效（" + BugDocInvalidatedLabel + "）——证据留存不删除"})
		return ref
	}
	return ""
}

// bugDocNote 收尾上报中转（锁内收集、Advance 出锁回调 OnBugDocInvalidate）。
type bugDocNote struct {
	run RunRecord // 收束 run 快照（溯源面）
	ref string    // BugDoc 三段锚（BugDoc/<scope>/<name>）
}
