// routes_metrics_business.go —— issue #410 业务 metric 四件 + 失败聚类（/v1/metrics/workflows
// 读面的业务维度补齐）。
//
// 四件口径（读 issue body 字段口径，全部从既有 run 留痕投影，零新采集机制）：
//  1. 审计误报率：verify 硬闸卡下的 run 被人工复核推翻放行（误报）比例——
//     分母=verify 卡过（VerifyVerdict 未放行或 verify-blocked/retry-develop 判定结论）的 run 数，
//     分子=其中被人工放行（approval-granted/manual-resume/grant-remembered/escalation-answer
//     介入点）的 run 数。人工复核标记回灌：介入点即复核标记，随 run 留痕天然在账。
//  2. 修复一次通过率：进入 verify 的 run（VerifyVerdict 在案或 history 有 Verifying 退出边）
//     首过比例——首过=退出 Verifying 后无 retry-develop/verify-blocked 判定结论、不重入 Verifying。
//  3. 每 issue 平均成本：run.Relations.Issues 锚（gh-issue-trigger 链天然带 issue 号）分摊
//     token 与时长——按 issue 聚合 runs/tokens/duration，再出均值。
//  4. 站位耗时跨 run 聚合：BuildRunMetrics.Duration.Stations（单 run 分账）升为跨 run
//     分布（count/合计/P50/P95，毫秒）。
//
// 失败聚类：终态 failed run 按 failureReason 形态聚类（verify 拒/spawn 失败/合并冲突/
// 预算超时/其它），词表=既有判定结论/迁移边词，零新造词；每 run 一因（优先级取首命中）。
// 缺样诚实空态：任一维度零样本则该字段缺席（omitempty）。
package apiserver

import (
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// workflowBusinessMetrics 单 workflow 业务 metric 聚合（#410）。
type workflowBusinessMetrics struct {
	// 误报率（人工复核推翻 verify 卡）
	VerifyBlocks      int     `json:"verifyBlocks,omitempty"`      // verify 卡过的 run 数（分母）
	FalsePositives    int     `json:"falsePositives,omitempty"`    // 其中被人工放行的（分子）
	FalsePositiveRate float64 `json:"falsePositiveRate,omitempty"` // 0–1
	// 一次通过率（fix 链 verify 首过）
	VerifySamples int     `json:"verifySamples,omitempty"` // 进入 verify 的 run 数
	FirstPassRuns int     `json:"firstPassRuns,omitempty"` // 首过 run 数
	FirstPassRate float64 `json:"firstPassRate,omitempty"` // 0–1
	// 每 issue 成本
	IssueCount            int            `json:"issueCount,omitempty"`
	Issues                []issueCostRow `json:"issues,omitempty"`
	AvgTokensPerIssue     float64        `json:"avgTokensPerIssue,omitempty"`
	AvgDurationPerIssueMs int64          `json:"avgDurationPerIssueMs,omitempty"`
	// 站位耗时跨 run 分布
	Stations []stationAggRow `json:"stations,omitempty"`
	// 失败聚类（failureReason 形态计数）
	Failures        int          `json:"failures,omitempty"` // 终态 failed run 数
	FailureClusters []clusterRow `json:"failureClusters,omitempty"`
}

// issueCostRow 单 issue 成本行（锚=repo#number；token/时长摊到 issue 号）。
type issueCostRow struct {
	Key             string  `json:"key"`
	Runs            int     `json:"runs"`
	TotalTokens     int64   `json:"totalTokens"`
	DurationMS      int64   `json:"durationMs"`
	AvgTokensPerRun float64 `json:"avgTokensPerRun,omitempty"`
}

// stationAggRow 站位耗时跨 run 聚合行（单 run stations 升为跨 run 分布）。
type stationAggRow struct {
	Station   string `json:"station"`
	Count     int    `json:"count"`
	ElapsedMS int64  `json:"elapsedMs"`
	P50MS     int64  `json:"p50Ms,omitempty"`
	P95MS     int64  `json:"p95Ms,omitempty"`
}

// clusterRow 失败聚类行（failureReason 形态 → 计数）。
type clusterRow struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// 人工放行介入形态（误报率分子——复核标记回灌的词域，全为既有 Intervention* 词）。
var humanPassWords = map[string]bool{
	workflow.InterventionApprovalGranted: true,
	workflow.InterventionGrantRemembered: true,
	workflow.InterventionEscalateAnswer:  true,
	"manual-resume":                      true,
}

// verify 卡形态（verify 拒判定结论——既有 NodeVerdict.Word 词域）。
var verifyBlockWords = map[string]bool{"verify-blocked": true, "retry-develop": true}

// businessAccum 单 workflow 业务维度累加器（aggregateWorkflowMetrics 每桶一个）。
type businessAccum struct {
	verifyBlocks, falsePositives int
	verifySamples, firstPass     int
	issues                       map[string]*issueCostRow
	issueOrder                   []string
	stations                     map[string][]int64 // station → 每 run 该站毫秒（跨 run 分布）
	failures                     int
	clusters                     map[string]int
}

// newBusinessAccum 空累加器。
func newBusinessAccum() *businessAccum {
	return &businessAccum{issues: map[string]*issueCostRow{}, stations: map[string][]int64{}, clusters: map[string]int{}}
}

// observeRun 吃一个 run（含其 BuildRunMetrics 投影）入业务维度累加。全维度零样本时
// 累加器保持零值——聚合端据此整体缺席（诚实空态）。
func (b *businessAccum) observeRun(r workflow.RunRecord, m workflow.RunMetrics) {
	// 判定结论集合（一次遍历收集，聚类与 verify 口径共用）。
	words := map[string]bool{}
	blocked := r.Verify != nil && !r.Verify.OK
	for _, nv := range r.NodeVerdicts {
		words[nv.Word] = true
		if verifyBlockWords[nv.Word] {
			blocked = true
		}
	}
	verifyingExits, reentered := 0, false
	for _, h := range r.History {
		if strings.EqualFold(h.From, "Verifying") {
			verifyingExits++
			if strings.EqualFold(h.To, "Verifying") {
				reentered = true // 重入=verify 后又回 verify（非首过）
			}
		}
	}
	// ② 一次通过率：进入 verify 的 run（判据在案或有 Verifying 退出边）。
	if r.Verify != nil || verifyingExits > 0 {
		b.verifySamples++
		if !blocked && !reentered && verifyingExits <= 1 {
			b.firstPass++
		}
	}
	// ① 误报率：verify 卡过的 run 被人工放行。
	if blocked {
		b.verifyBlocks++
		for _, iv := range r.Interventions {
			if humanPassWords[iv.Kind] {
				b.falsePositives++
				break // 每 run 至多计一次（run 维度口径，不按介入点数翻倍）
			}
		}
	}
	// ③ 每 issue 成本：Relations.Issues 锚分摊（gh-issue-trigger 链天然带锚）。
	for _, iss := range r.Relations.Issues {
		key := iss.Key
		if key == "" {
			if iss.Repo == "" && iss.Number == 0 {
				continue // 无锚
			}
			key = iss.Repo + "#" + itoa64(iss.Number)
		}
		row, ok := b.issues[key]
		if !ok {
			row = &issueCostRow{Key: key}
			b.issues[key] = row
			b.issueOrder = append(b.issueOrder, key)
		}
		row.Runs++
		row.TotalTokens += m.Tokens.TotalTokens
		row.DurationMS += m.Duration.TotalMS
	}
	// ④ 站位跨 run 分布：单 run stations 逐站毫秒入列。
	for _, st := range m.Duration.Stations {
		if st.ElapsedMS > 0 {
			b.stations[st.Station] = append(b.stations[st.Station], st.ElapsedMS)
		}
	}
	// 失败聚类：终态 failed run 一 run 一因（优先级：verify 拒 > 合并冲突 > 预算超时 > spawn 失败 > 其它）。
	if r.Status == workflow.RunFailed || r.Status == schemelib.RunStatusFailed {
		b.failures++
		b.clusters[failureClusterOf(r, words)]++
	}
}

// failureClusterOf 失败原因形态聚类（词表=既有判定结论/迁移边词，零新造词）。
func failureClusterOf(r workflow.RunRecord, words map[string]bool) string {
	if workflow.QueueRejection(r) {
		return workflow.EdgeQueueRejected
	}
	if words["verify-blocked"] || words["retry-develop"] || (r.Verify != nil && !r.Verify.OK) {
		return "verify 拒"
	}
	for _, h := range r.History {
		note := strings.ToLower(h.Note + " " + h.Evidence)
		if strings.Contains(note, "conflict") || strings.Contains(note, "合并冲突") {
			return "合并冲突"
		}
	}
	if words["verify-budget"] {
		return "预算超时"
	}
	for _, h := range r.History {
		switch h.On {
		case "service-timeout", "approval-timeout":
			return "预算超时"
		case workflow.EdgeServiceRetry, workflow.EdgeInnerRetry, workflow.EdgeOpsRetry,
			workflow.EdgeServiceSpawn, workflow.EdgeInnerSpawn, "agentcli-spawn", "agentcli-retry":
			return "spawn 失败"
		}
	}
	return "其它"
}

// buildBusinessMetrics 聚合投影。
func buildBusinessMetrics(b *businessAccum) *workflowBusinessMetrics {
	if b == nil || (b.verifyBlocks == 0 && b.verifySamples == 0 && len(b.issues) == 0 &&
		len(b.stations) == 0 && b.failures == 0) {
		return nil
	}
	out := &workflowBusinessMetrics{}
	if b.verifyBlocks > 0 {
		out.VerifyBlocks = b.verifyBlocks
		out.FalsePositives = b.falsePositives
		out.FalsePositiveRate = roundFloat(float64(b.falsePositives) / float64(b.verifyBlocks))
	}
	if b.verifySamples > 0 {
		out.VerifySamples = b.verifySamples
		out.FirstPassRuns = b.firstPass
		out.FirstPassRate = roundFloat(float64(b.firstPass) / float64(b.verifySamples))
	}
	if len(b.issues) > 0 {
		out.IssueCount = len(b.issues)
		sort.Slice(b.issueOrder, func(i, j int) bool { return b.issueOrder[i] < b.issueOrder[j] })
		var tokSum int64
		var durSum int64
		for _, key := range b.issueOrder {
			row := b.issues[key]
			if row.Runs > 0 {
				row.AvgTokensPerRun = roundFloat(float64(row.TotalTokens) / float64(row.Runs))
			}
			tokSum += row.TotalTokens
			durSum += row.DurationMS
			out.Issues = append(out.Issues, *row)
		}
		out.AvgTokensPerIssue = roundFloat(float64(tokSum) / float64(len(b.issues)))
		out.AvgDurationPerIssueMs = int64(roundFloat(float64(durSum) / float64(len(b.issues))))
	}
	if len(b.stations) > 0 {
		names := make([]string, 0, len(b.stations))
		for name := range b.stations {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			vals := b.stations[name]
			sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
			var sum int64
			for _, v := range vals {
				sum += v
			}
			n := len(vals)
			out.Stations = append(out.Stations, stationAggRow{
				Station: name, Count: n, ElapsedMS: sum,
				P50MS: vals[(n-1)/2], P95MS: vals[n*95/100],
			})
		}
	}
	if b.failures > 0 {
		out.Failures = b.failures
		reasons := make([]string, 0, len(b.clusters))
		for reason := range b.clusters {
			reasons = append(reasons, reason)
		}
		sort.Slice(reasons, func(i, j int) bool {
			if b.clusters[reasons[i]] != b.clusters[reasons[j]] {
				return b.clusters[reasons[i]] > b.clusters[reasons[j]]
			}
			return reasons[i] < reasons[j]
		})
		for _, reason := range reasons {
			out.FailureClusters = append(out.FailureClusters, clusterRow{Reason: reason, Count: b.clusters[reason]})
		}
	}
	return out
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
