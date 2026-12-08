// nodeverdict353.go —— #353 节点终态判词结构化入稿（判据：产物应能还原流程）。
//
// 节点进入/退出判词（verify-blocked、rollback-ask、escalate-pause、无稿收敛因由…）此前只
// 散落在 history note 与宿主日志——复盘要走日志考古。本件给引擎一个单点落账口：
//   - RecordNodeVerdict：调用方传 node/word/note，时刻与会话锚引擎侧补齐；
//   - 同 node×word 重复判定=覆写留最新词形（verify-blocked 每拍重判同款语义——终态真相
//     优先，轨迹行仍保留历史每一次）；
//   - 写穿透随 run upsert（SpecJSON 侧车 nodeVerdicts），恢复取最新词形；
//   - run 不在环=nil/false——诚实缺席不编造。
//
// 零翻转：全部 omitempty 词形；旧代 run 零键=读侧显式注记「无节点级判词」。
package workflow

import (
	"strings"
	"time"
)

// nodeVerdictCap 单 run 判词条数上限（尾向保留最近 N 条——与 LLMSnapshotCap 同防膨胀口径）。
const nodeVerdictCap = 64

// RecordNodeVerdict 记录一条节点终态判词（同 node×word 覆写、随 run upsert 写穿透）。
// runID 不在环=false（诚实缺席）；node/word 全空=false（无锚判词不落账）。
func (r *RunLog) RecordNodeVerdict(runID int64, v NodeVerdict) bool {
	if r == nil || runID <= 0 {
		return false
	}
	v.Node = strings.TrimSpace(v.Node)
	v.Word = strings.TrimSpace(v.Word)
	if v.Node == "" || v.Word == "" {
		return false
	}
	v.Note = strings.TrimSpace(v.Note)
	v.Session = strings.TrimSpace(v.Session)
	if v.At == "" {
		v.At = stampNano(time.Now())
	}
	r.mu.Lock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		r.mu.Unlock()
		return false
	}
	run := &r.ring[idx]
	if v.Phase == "" {
		v.Phase = run.Phase
	}
	if v.Session == "" {
		v.Session = run.SessionID
	}
	updated := false
	for i := range run.NodeVerdicts {
		if run.NodeVerdicts[i].Node == v.Node && run.NodeVerdicts[i].Word == v.Word {
			run.NodeVerdicts[i] = v
			updated = true
			break
		}
	}
	if !updated {
		run.NodeVerdicts = append(run.NodeVerdicts, v)
		if len(run.NodeVerdicts) > nodeVerdictCap {
			run.NodeVerdicts = run.NodeVerdicts[len(run.NodeVerdicts)-nodeVerdictCap:]
		}
	}
	if r.opts.Store != nil {
		persistAppend("run 节点判词入稿", r.opts.Store.AppendRun(runToRow(*run)))
	}
	r.mu.Unlock()
	return true
}

// landNodeVerdict 判词落账辅助（判定词形就地落一条——调用方持不持锁均经本函数）。
// word 词域与 history 边词同源（verify-blocked/rollback-*/escalate-*/retry-develop/…）。
func landNodeVerdict(run *RunRecord, node, word, note string) {
	if run == nil || strings.TrimSpace(node) == "" || strings.TrimSpace(word) == "" {
		return
	}
	nv := NodeVerdict{Node: strings.TrimSpace(node), Phase: run.Phase, Word: strings.TrimSpace(word),
		Note: strings.TrimSpace(note), Session: run.SessionID, At: stampNano(time.Now())}
	for i := range run.NodeVerdicts {
		if run.NodeVerdicts[i].Node == nv.Node && run.NodeVerdicts[i].Word == nv.Word {
			run.NodeVerdicts[i] = nv
			return
		}
	}
	run.NodeVerdicts = append(run.NodeVerdicts, nv)
	if len(run.NodeVerdicts) > nodeVerdictCap {
		run.NodeVerdicts = run.NodeVerdicts[len(run.NodeVerdicts)-nodeVerdictCap:]
	}
}

// verifyVerdictNode Verify 相位判词的节点锚（#353）：节点投影在案取 Verifying 相位节点名，
// 缺席=相位词（词域与 llmSnapshots.node 兼容——节点卡按 node/name 双词形匹配）。
func verifyVerdictNode(run *RunRecord) string {
	if run != nil {
		for _, nv := range run.Nodes {
			if nv.Phase == run.Phase && nv.Name != "" {
				return nv.Name
			}
		}
	}
	if run != nil && run.Phase != "" {
		return run.Phase
	}
	return ""
}

// PhaseNodeOf 相位→节点名锚（#353 判词落点用）：节点投影在案取该相位节点名，缺席=相位词
// （与 llmSnapshots.node 词域兼容——节点卡按 node/name 双词形匹配）。空相位=空串（不落账）。
func (r *RunRecord) PhaseNodeOf(phase string) string {
	if r == nil {
		return ""
	}
	if strings.TrimSpace(phase) == "" {
		phase = r.Phase
	}
	if strings.TrimSpace(phase) == "" {
		return ""
	}
	for _, nv := range r.Nodes {
		if nv.Phase == phase && nv.Name != "" {
			return nv.Name
		}
	}
	return phase
}
