// parentbatch227.go —— gh-issue-trigger 父 run 级去重与批次指纹（issue #227）。
//
// 活体（2026-12-01 13:21:45Z）：GhIssueEvent 即时入口与 timer resync 同时到点，各自起
// 一个父 run（945/946），再各自扇出同一批 issue 的子链（#221 同时有 966/967 两条子 run）。
// 事件级 dedup（scheme ingest.dedup window=10m）只按单 issue 键去重，不覆盖父 run；
// 父 run 的 DedupKey 仍是单 issue 词形，观测面也看不出两父是否同批。
//
// 本节补两个确定性面：
//   - 父 run 级去重：同 workflow（gh-issue-trigger）+ 同仓库 + 窗口内在途父 run 已存在时，
//     第二入口只在该父 run history 落一条 join 注释，不再新起 run（timer 入口 involved 无
//     仓库锚时按窗口内唯一在途父 run join）；
//   - 批次指纹：judge 产出 issue 批后回填 BatchFingerprint（issue 集合排序去重后 sha256），
//     父 run 投影可一眼看出双父是否同批（空=批尚未判定，诚实缺席不编造）。
package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"
)

const (
	// ghIssueTriggerWorkflow 本去重面唯一作用的 workflow 锚（事件即时入口与 timer resync
	// 共用的 workflow 名；其余 workflow 零作用，既有行为面不翻转）。
	ghIssueTriggerWorkflow = "gh-issue-trigger"
	// ghIssueParentDedupWindow 缺省父 run 去重窗口（与 scheme GhIssueEvent dedup.window
	// 10m 同窗：双入口在同一事件去重窗内到点=同批）。
	ghIssueParentDedupWindow = 10 * time.Minute
	// EdgeBatchJoin 第二入口命中在途父 run 的 history 行（join 注释，不新起 run）。
	EdgeBatchJoin = "batch-join"
)

// parentDedupWindow 生效窗口（零值=缺省 10m；负值=关断）。
func (r *RunLog) parentDedupWindow() time.Duration {
	w := r.opts.ParentDedupWindow
	if w == 0 {
		return ghIssueParentDedupWindow
	}
	return w
}

// repoAnchorOfInvolved involved → Repository/<scope>/<repo> 仓库锚（去掉 #<issue> 尾段）。
// 非 Repository 词形（timer run 的 Workflow/global/...）返回空串=仓库未知。
func repoAnchorOfInvolved(involved string) string {
	if !strings.HasPrefix(involved, "Repository/") {
		return ""
	}
	if i := strings.Index(involved, "#"); i >= 0 {
		return strings.TrimSpace(involved[:i])
	}
	return strings.TrimSpace(involved)
}

// runInFlight 父 run 是否在途（非终态；triggered/running/suspended 都算在途）。
func runInFlight(status string) bool {
	switch status {
	case RunTriggered, RunRunning, RunSuspended:
		return true
	}
	return false
}

// joinGhIssueBatchLocked 判定第二入口是否应 join 在途父 run（调用方持 r.mu）。
// 返回 parentID>0=命中；note=写入父 run history 的 join 注释。判定顺序=新→旧（最新父 run
// 优先），只认同 workflow、无 ParentRun、窗口内、仓库锚相容的在途 run。
func (r *RunLog) joinGhIssueBatchLocked(wf string, rec TriggerRecord) (int64, string) {
	if wf != ghIssueTriggerWorkflow || rec.ParentRun != 0 {
		return 0, ""
	}
	// issue #230：无 issue 尾段的 Repository 批事件不参与父 run join——它的分组键是自身
	// dedupKey（不同键=不同批次）；先由 dedupBatchEventLocked 分桶，再到这里放行/吞掉。
	// timer 入口（involved=Workflow/...，非 Repository 词形）仍按 #227 join 在途父 run。
	if batchRepoInvolved(rec.Involved) {
		return 0, ""
	}
	window := r.parentDedupWindow()
	if window < 0 {
		return 0, ""
	}
	at := rec.ReceivedAt
	if at.IsZero() {
		at = time.Now()
	}
	repo := repoAnchorOfInvolved(rec.Involved)
	for i := len(r.ring) - 1; i >= 0; i-- {
		cand := &r.ring[i]
		if cand.Workflow != wf || cand.ParentRun != 0 || !runInFlight(cand.Status) {
			continue
		}
		if cand.StartedAt.IsZero() {
			continue // 起始时刻不可考——不判（避免把历史/恢复行误当同批）
		}
		delta := at.Sub(cand.StartedAt)
		if delta < -window || delta > window {
			continue // 窗口外=新批（timer 下一轮可正常起父 run）
		}
		candRepo := repoAnchorOfInvolved(cand.Involved)
		// 两侧都有仓库锚时须同仓；timer 入口（rec 无仓库）或 timer 起的父 run（cand 无仓库）
		// 按窗口内唯一在途父 run join——双入口叠加正是这个场景。
		if repo != "" && candRepo != "" && repo != candRepo {
			continue
		}
		note := "第二入口命中在途父 run（join，不新起）：event=" + strings.TrimSpace(rec.EventID) +
			" dedup=" + strings.TrimSpace(rec.DedupKey) + " involved=" + strings.TrimSpace(rec.Involved)
		return cand.Run, note
	}
	return 0, ""
}

// IssueSetFingerprint issue 集合指纹（排序去重后 sha256；供父 run 投影与双父对账）。
// 空集=空串（诚实缺席，不冒充一批）。
func IssueSetFingerprint(keys []string) string {
	uniq := make([]string, 0, len(keys))
	seen := map[string]struct{}{}
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		uniq = append(uniq, k)
	}
	if len(uniq) == 0 {
		return ""
	}
	sort.Strings(uniq)
	h := sha256.Sum256([]byte(strings.Join(uniq, "\x00")))
	return "sha256:" + hex.EncodeToString(h[:])[:24]
}

// SetBatchFingerprint 批次指纹回填（judge 产出 issue 批后调用；run 投影可对账）。
// 空指纹=拒绝（不冒充同批）；run 不在环内=false（已挤出——诚实缺席）。
func (r *RunLog) SetBatchFingerprint(runID int64, fingerprint string) bool {
	if r == nil {
		return false // typed-nil 读面（测试替身/未装配）——诚实缺席，不 panic
	}
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if run.Run != runID {
			continue
		}
		if run.BatchFingerprint == fingerprint {
			return true
		}
		run.BatchFingerprint = fingerprint
		if r.opts.Store != nil {
			persistAppend("run 批次指纹", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return true
	}
	return false
}
