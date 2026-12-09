// delivery.go —— 交付证据闸（issue #222：repo-push 回归——子链 commit 停 Local 未 push、
// 父链仍 converged，#117 复发）。
//
// 根因三层：①父链 Releasing 相位 repo-push 节点在 ConnectOpsRunner 缺席/节点静默 no-op 时
// 被纯查表跳过，run 直落 converged；②会话按作业定义只 commit 不 push，父链又未执行 push，
// 责任真空；③converged 判据只看相位序列尾，不含「分支已落地 origin」证据。
//
// 本节给引擎侧补确定性闸：run 停在 repo-push 节点相位而 History 无成功 connectops-resume
// 行 → 不落 converged，显式失败 [delivery-gap]（交付责任缺口不静默，run 卡可见）；run 投影
// 增 deliveryStatus（none/local-only/pushed）供 UI/judge 对账（#222 建议③）。
//
// 边界：只作用「父 run ∧ 有子链 ∧ 声明了 repo-push 节点 ∧ 现势相位=该节点相位」——
// 默认跳过发版（Reporting 收束）的批次零翻转；repo-push 失败保持挂起由 ops 超时闸回收，
// 本闸只兜「未执行却收束」的静默成功面。
package workflow

// 交付状态词形（RunRecord.DeliveryStatus——新载荷键=代际判别器）。
const (
	DeliveryNone      = "none"       // 无子链/无 commit 证据（无交付面）
	DeliveryLocalOnly = "local-only" // 有 commit 未落地 origin（责任真空缺口）
	DeliveryPushed    = "pushed"     // 分支/合并提交已落地 origin
)

// deliveryGapLocked 交付证据闸判定（调用方持 r.mu；纯内存查投影）。
// 两个判据任一命中即 gap=true：
//
//	① run 投影 deliveryStatus=local-only（桥侧逐支核对 origin 后有 commit 未落地——最权威
//	   的现场事实，即使 connectops-resume 行在册也不放行）；
//	② 本 run 已推进到 repo-push 节点相位，但 History 没有该相位的成功 connectops-resume
//	   行——repo-push 从未执行/执行未回执（ConnectOpsRunner 缺席/节点静默 no-op）。
//
// 此时子链 commit 只可能在本地（local-only），不得冒充交付完成。
func deliveryGapLocked(run *RunRecord) (bool, string) {
	if run == nil || run.ParentRun != 0 || len(run.SubRuns) == 0 {
		return false, ""
	}
	// 桥侧逐支核对 origin 落地后的投影是最终事实：local-only=有 commit 未落地——即使
	// History 有 connectops-resume 行（节点执行过但回执成功≠落地：push 静默 no-op/推送
	// 失败）也不得收束冒充成功（#222 复查：只查回执行会漏掉「执行了但没推」的现场）。
	if run.DeliveryStatus == DeliveryLocalOnly {
		return true, "[delivery-gap] run 投影 deliveryStatus=local-only：" +
			"子链 commit 未落地 origin（push 责任真空），不冒充 converged（#222）"
	}
	var node NodeView
	found := false
	for _, n := range run.Nodes {
		if n.Op == "repo-push" {
			node, found = n, true
			break
		}
	}
	if !found || run.Phase != node.Phase {
		return false, "" // 未声明交付节点/未到达该相位（默认跳过发版）——零翻转
	}
	for _, h := range run.History {
		if h.On == EdgeOpsResume && h.To == run.Phase {
			return false, "" // repo-push 成功回执在册=交付证据已落（落地核对在桥侧）
		}
	}
	return true, "[delivery-gap] " + run.Phase +
		" 相位 repo-push 无成功回执：子链 commit 未落地 origin（push 责任真空），不冒充 converged（#222）"
}

// SetDeliveryStatus 交付状态写穿透（repo-push 桥回执后调用——run 投影对账面）。
// status 越轨=拒绝（不引入乱码词形）；run 不在环内=false（已挤出——诚实缺席）。
// #367：写入 DeliveryPushed 时同拍扫描交付落地面（deliveryhook.go——父链 run 收集
// OnDeliveryPushed 上报词形 + 幂等留痕行；锁外回调，写穿透既有语义零翻转）。
func (r *RunLog) SetDeliveryStatus(runID int64, status string) bool {
	switch status {
	case DeliveryNone, DeliveryLocalOnly, DeliveryPushed:
	default:
		return false
	}
	var pushedQ []RunRecord // #367 交付落地上报（锁内收集锁外回调——OnRunBatch 同范式）
	r.mu.Lock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if run.Run != runID {
			continue
		}
		if run.DeliveryStatus == status {
			r.mu.Unlock()
			return true
		}
		run.DeliveryStatus = status
		if r.opts.Store != nil {
			persistAppend("run 交付状态", r.opts.Store.AppendRun(runToRow(*run)))
		}
		break
	}
	r.deliveryPushedSweepLocked(&pushedQ)
	r.mu.Unlock()
	// #367 锁外回调（装配层消费：子链 FanoutSignal 上行 + RunBatchDone 事件——不持 run 锁）。
	if r.opts.OnDeliveryPushed != nil {
		for _, run := range pushedQ {
			r.opts.OnDeliveryPushed(run)
		}
	}
	// 诚实回执：挤出=空串（缺席），在册=现势状态词。
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		if r.ring[i].Run == runID {
			return r.ring[i].DeliveryStatus == status
		}
	}
	return false
}
