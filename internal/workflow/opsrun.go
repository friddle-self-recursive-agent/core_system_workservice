// opsrun.go —— connectops 节点实际执行面（2026-11-28 用户裁定「git提交这个不是功能。删掉功能。
// 做成workflow的一个节点。即gh-release包括git push/release[scheme调用]」——workflow.md §1.3）。
//
// 语义：run 推进落到 unit=connectops 节点（gh-release / verify / issue-comment …）时，run
// **挂起在该节点**（status=suspended，suspendWhy=connectops，history 行 on=connectops-run），
// 同轮把节点投影交给装配层 ConnectOpsRunner（锁内收集锁外派发——ServiceSpawner 同款非阻塞
// 契约）：实现侧按 node.Connector 解析 ops 连接器（connectors 注册表）→ Invoke(node.Op,
// node.Params+run 溯源派生参数) → 完成回执直接续行（进程内调用 RunLog.OpsSignal——完成源在
// 同进程，不走事件注入面；service 完成源在宿主进程故走事件，两路径各自的诚实边界）。
//
// 这是 connectops 执行单元从 declared-deferred（纯查表机械推进——runs 41-43 九相位 converged
// 零真实执行，#5 空运行实证）变真实通路的落点：op 调用即效果（connector.md 规则 11 工具调用域），
// 失败=显式失败留挂起（connectops-error 行+note，缺口可见不静默——service 失败同口径），续行后
// 机械推进沿声明表走 advance 边。
//
// 零翻转口径（与 ServiceSpawns/VerifyGate 同范式）：RunOptions.ConnectOpsRunner 缺席（nil）=
// 非交付类 connectops 节点（查表/审计类——issue-list/audit…）照旧纯查表推进，不挂起不调用
// （装配层显式挂接才生效）。交付类 op（issue-comment/issue-close/repo-push/release-publish）
// 例外：#228 起 fail-closed——外部世界零变化不得谎称 converged（见 IsDeliveryOp）。
package workflow

import (
	"encoding/json"
	"strings"
	"time"
)

// connectops 信号/挂起词族（与 serviceexec.go 同构——新载荷键=代际判别器）。
const (
	// SignalOpsDone ops 完成回执形态（进程内直接续行用——非总线事件类型，不经 scheme 注册；
	// 留痕在 run history 行 on=connectops-resume / connectops-error）。
	SignalOpsDone = "ConnectOpsCompleted"
	// SuspendOps 挂起原因词（RunRecord.SuspendWhy——connectops=op 执行中）。
	SuspendOps = "connectops"
	// EdgeOpsRun ops 落点迁移行形态（history on——迁移+挂起一体留痕）。
	EdgeOpsRun = "connectops-run"
	// EdgeOpsResume op 完成续行行形态（history on——Note=结果摘要）。
	EdgeOpsResume = "connectops-resume"
	// EdgeOpsError op 失败行形态（history on——Note=显式错误；run 保持挂起，缺口可见）。
	EdgeOpsError = "connectops-error"
	// EdgeOpsRetry 挂起超时自动重试行形态（history on——Note=重试原因；run 保持挂起，
	// 同相位再派发一次 RunOp；兼作下一次超时判定的计时锚）。
	EdgeOpsRetry = "connectops-retry"
	// EdgeOpsTimeout 重试后仍挂死的失败终态行形态（history on——Note=缺口可见，父 join
	// 按失败如实计）。
	EdgeOpsTimeout = "connectops-timeout"
	// EdgeOpsFatal 确定性失败终态行形态（#259：无 worktree/零 diff 等错误重试无意义——
	// 不进入 connectops-retry 梯子，error 行后立即终态，父 join 按失败如实计）。
	EdgeOpsFatal = "connectops-fatal"
)

// opsEvidenceMax 单条派发证据上限（history Evidence 词面——异常大响应体截断留账头，
// 证据可展开但不占爆运行投影；失败证据与成功锚共用同一上限）。
const opsEvidenceMax = 8 << 10

// opsEvidenceSecretKey 参数键是否敏感（证据脱敏——token/key/secret 等只留占位，
// 公开运行面不回显凭据；键名匹配宁宽勿窄）。
func opsEvidenceSecretKey(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	if lk == "key" {
		return true
	}
	for _, needle := range []string{"token", "secret", "password", "passwd", "authorization", "api_key", "apikey", "privatekey", "keyenv"} {
		if strings.Contains(lk, needle) {
			return true
		}
	}
	return false
}

// opsEvidenceParams 参数摘录（浅拷贝+敏感键占位；nil=空对象——JSON 稳定可读）。
func opsEvidenceParams(params map[string]any) map[string]any {
	out := make(map[string]any, len(params))
	for k, v := range params {
		if opsEvidenceSecretKey(k) {
			out[k] = "***"
			continue
		}
		out[k] = v
	}
	return out
}

// opsEvidenceJSON 证据对象 → 稳定 JSON 文本（失败只降级空串，不炸运行环）。
func opsEvidenceJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	s := string(b)
	if len(s) > opsEvidenceMax {
		s = s[:opsEvidenceMax] + "…（截断）"
	}
	return s
}

// opsEvidenceMap 派发证据骨架（connector/op/phase/dispatch/params——派发即留锚：
// 即使 op 失败，运行面也能回指这次到底调了哪个连接器/哪个 op/什么参数）。
func opsEvidenceMap(connector, op, phase, dispatch string, params map[string]any) map[string]any {
	if dispatch == "" {
		dispatch = "interface"
	}
	return map[string]any{
		"connector": connector,
		"op":        op,
		"phase":     phase,
		"dispatch":  dispatch,
		"params":    opsEvidenceParams(params),
	}
}

// OpsEvidenceText 生成一条 ops 派发证据（失败即证据：connector/op/phase/dispatch/params +
// 原始错误——HTTP 状态码/响应体由连接器错误文本携带，这里不再二次裁剪语义）。
// 供装配层桥（cmd/cored/ops_bridge.go）与引擎超时终态共用；敏感参数单点脱敏。
func OpsEvidenceText(connector, op, phase, dispatch string, params map[string]any, errText string) string {
	m := opsEvidenceMap(connector, op, phase, dispatch, params)
	if strings.TrimSpace(errText) != "" {
		m["error"] = strings.TrimSpace(errText)
	}
	return opsEvidenceJSON(m)
}

// opsAnchorEvidence 落点派发锚（connectops-run 行即留参数摘要——不等到失败才可回指）。
func opsAnchorEvidence(node NodeView) string {
	return opsEvidenceJSON(opsEvidenceMap(node.Connector, node.Op, node.Phase, node.Dispatch, node.Params))
}

// opsTimeoutEvidence 超时终态证据（节点锚 + 最近一次派发失败证据 + 重试次数）。
// 超时不是结论而是缺口：保留最近回执/错误，页面展开即可核对「已派发/未派发」。
func opsTimeoutEvidence(node NodeView, hist []HistoryRow, retries int) string {
	m := opsEvidenceMap(node.Connector, node.Op, node.Phase, node.Dispatch, node.Params)
	m["outcome"] = "timeout"
	m["retries"] = retries
	for i := len(hist) - 1; i >= 0; i-- {
		h := hist[i]
		if h.Evidence == "" || (h.On != EdgeOpsError && h.On != EdgeOpsRun) {
			continue
		}
		var prev any
		if json.Unmarshal([]byte(h.Evidence), &prev) == nil {
			m["lastDispatch"] = prev
		} else {
			m["lastDispatch"] = h.Evidence
		}
		break
	}
	return opsEvidenceJSON(m)
}

// opsSuspendTimeout connectops 挂起超时阈值（Advance 超时闸——同 innerSuspendTimeout 口径：
// 2026-11-28 run138 connectops-error 后 2h+ 无人 resume、父 run join 永久等待实证）。
// 宽于 op 合法执行/重试耗时；无闸=网关黑洞时 run 永久挂死。
const opsSuspendTimeout = 15 * time.Minute

// opsMaxRetries connectops 挂起超时自动重试次数（超阈值重试一次→再挂=失败终态）。
const opsMaxRetries = 1

// opsDeliveryOps 交付类 op 集合（#228 2026-12-01 实际：129 个 Feedback-converged run 零回帖、
// GitHub 零评论——cored 启动缺 CORE_SYSTEM_CONNECTOPS_RUN 时旧「零翻转」口径让交付节点不做
// 任何事也照样 converged，run 显示成功而外部世界零变化）。集合内 op 有外部世界副作用：
// 回帖/关闭 issue、推分支、发版——执行面缺席必须显式失败，不得静默收敛。
var opsDeliveryOps = map[string]bool{
	"issue-comment":   true, // GitHub issue 回帖（Feedback 闭环）
	"issue-close":     true, // GitHub issue 关闭
	"repo-push":       true, // git push 修复分支并入基线
	"release-publish": true, // docs git push + github release 复合发布
}

// IsDeliveryOp 是否交付类 op（外部世界副作用；connectops 执行面缺席时 fail-closed 判据）。
func IsDeliveryOp(op string) bool { return opsDeliveryOps[strings.TrimSpace(op)] }

// opsNoPathNote 交付类 op 无作业通路的缺口注记（StartRun 首步落点与 Advance 落点同源形态）。
func opsNoPathNote(op string) string {
	return "交付类 op " + op + " 无作业通路：ConnectOpsRunner 未挂接（CORE_SYSTEM_CONNECTOPS_RUN 缺席）——外部世界零变化，显式失败（#228）"
}

// opsNodeOf 相位 → connectops 执行单元节点（纯查投影；unit=connectops 才命中——gate/agent/
// service/workflow 节点不落本面）。同相位多节点时首者胜（确定性）。
func opsNodeOf(nodes []NodeView, phase string) (NodeView, bool) {
	for _, n := range nodes {
		if n.Phase == phase && n.Unit == "connectops" {
			return n, true
		}
	}
	return NodeView{}, false
}

// opsSuspendedTooLong connectops 挂起时长判定（History 末个起跑锚起算——connectops-run /
// connectops-retry 皆锚，重试后重新计时；纯查投影；无锚=不判超时防御，同 inner 口径）。
// 行 At=RFC3339Nano。
func opsSuspendedTooLong(hist []HistoryRow, limit time.Duration) bool {
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].On == EdgeOpsRun || hist[i].On == EdgeOpsRetry || hist[i].On == EdgePrerequisiteReady {
			at, err := time.Parse(time.RFC3339Nano, hist[i].At)
			if err != nil {
				return false
			}
			return time.Since(at) > limit
		}
	}
	return false
}

// opsRetryCount 已自动重试次数（History 内 connectops-retry 行数——重试计数随轨迹留痕，
// 不引入新载荷键；恢复面从 run history 自然还原，零双源漂移）。
func opsRetryCount(hist []HistoryRow) int {
	n := 0
	for _, h := range hist {
		if h.On == EdgeOpsRetry {
			n++
		}
	}
	return n
}

// ConnectOpsRunner run 域 connectops 节点 op 执行面（可选能力——RunOptions.ConnectOpsRunner
// 挂接；nil=零翻转口径）。实现须**非阻塞**（Advance 在订阅路径锁内收集、锁外派发）且
// **不得回调 RunLog 同步方法持锁**（完成续行走 OpsSignal——实现侧 goroutine 内调用）。
type ConnectOpsRunner interface {
	// RunOp 一次 op 执行受理：run 快照 + 落点节点投影（Connector/Op/Params 随节点声明面；
	// run 溯源派生（involved 仓/issue 号）随实现侧声明面解析——引擎不感知对象库）。
	RunOp(run RunRecord, node NodeView)
}

// Only the exact dispatch loaded from storage can be an interrupted inspection.
// In particular, a later execution in the same phase must wait for its worker.
func (r *RunLog) canResumeInspect(run *RunRecord) bool {
	if run.Status != RunSuspended || run.SuspendWhy != SuspendOps || run.restoredInspectAt == "" ||
		r.opts.ResumeInterruptedInspect == nil || len(run.History) == 0 || opsRetryCount(run.History) >= opsMaxRetries ||
		len(run.NodeParams) != 0 || len(run.Interventions) != 0 {
		return false
	}
	h := run.History[len(run.History)-1]
	if h.On != EdgeOpsRun || h.At != run.restoredInspectAt || h.To != run.Phase {
		return false
	}
	n, ok := opsNodeOf(run.Nodes, run.Phase)
	if !ok || n.Op != "inspect" || len(n.Params) != 0 || h.Evidence != opsAnchorEvidence(n) {
		return false
	}
	for _, a := range run.NodeArtifacts {
		if a.Node == n.Name && a.Kind == "NodeResult" && a.Role == "result" {
			return false
		}
	}
	return r.opts.ResumeInterruptedInspect(*run, n)
}
