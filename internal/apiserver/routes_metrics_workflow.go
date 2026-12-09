// routes_metrics_workflow.go —— issue #354 读面：per-workflow 聚合查询
// `GET /v1/metrics/workflows?wf=&from=&to=`（日曲线 + 四族聚合；run 维度一行可下钻）。
//
// 数据源=mergedRunState（内存环 ∪ rt_run_records 全量账），wf 精确过滤、from/to
// 按 run 起始时刻（RFC3339 或 YYYY-MM-DD）收窄；聚合全走 workflow.BuildRunMetrics
// 同源投影——缺席显式缺口词形，不把「没读到」说成 0。零 run=空清单 + 注记（诚实空态）。
package apiserver

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usageplugin"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// workflowMetricsDay 单 workflow 单日聚合行（welcome 日汇总卡的读面源）。
type workflowMetricsDay struct {
	Day              string  `json:"day"`
	Runs             int     `json:"runs"`
	PromptTokens     int64   `json:"promptTokens"`
	CompletionTokens int64   `json:"completionTokens"`
	TotalTokens      int64   `json:"totalTokens"`
	AvgTokens        float64 `json:"avgTokens,omitempty"`
	DurationMS       int64   `json:"durationMs,omitempty"`
	AvgDurationMS    float64 `json:"avgDurationMs,omitempty"`
	ContextBytes     int     `json:"contextBytes,omitempty"`
	LowShare         float64 `json:"lowShare,omitempty"`  // 低相关注入占比（日均）
	ReuseRate        float64 `json:"reuseRate,omitempty"` // artifact 复用率（日均）
	Missing          int     `json:"missing,omitempty"`   // 无可采样 run 数
}

// workflowMetricsRow 单 workflow 聚合（总量 + 日曲线 + P50/P95）。
type workflowMetricsRow struct {
	Workflow         string                `json:"workflow"`
	Runs             int                   `json:"runs"`
	PromptTokens     int64                 `json:"promptTokens"`
	CompletionTokens int64                 `json:"completionTokens"`
	TotalTokens      int64                 `json:"totalTokens"`
	P50Tokens        int64                 `json:"p50Tokens,omitempty"`
	P95Tokens        int64                 `json:"p95Tokens,omitempty"`
	AvgTokens        float64               `json:"avgTokens,omitempty"`
	DurationMS       int64                 `json:"durationMs,omitempty"`
	AvgDurationMS    float64               `json:"avgDurationMs,omitempty"`
	ContextBytes     int                   `json:"contextBytes,omitempty"`
	LowShare         float64               `json:"lowShare,omitempty"`
	ReuseRate        float64               `json:"reuseRate,omitempty"`
	Days             []workflowMetricsDay  `json:"days,omitempty"`
	Gaps             []string              `json:"gaps,omitempty"`
	// Business 业务维度聚合（issue #410 四件+失败聚类；全维度零样本=nil 缺席，不冒充）。
	Business *workflowBusinessMetrics `json:"business,omitempty"`
}

// registerWorkflowMetricsRoute 注册 per-workflow 聚合读面（恒注册；face 缺席=空投影）。
func registerWorkflowMetricsRoute(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/metrics/workflows", func(w http.ResponseWriter, r *http.Request) {
		wf := strings.TrimSpace(r.URL.Query().Get("wf"))
		from, fromOK := parseMetricTime(r.URL.Query().Get("from"))
		to, toOK := parseMetricTime(r.URL.Query().Get("to"))
		if r.URL.Query().Get("from") != "" && !fromOK || r.URL.Query().Get("to") != "" && !toOK {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "from/to 需 RFC3339 或 YYYY-MM-DD 日期"})
			return
		}
		if toOK && r.URL.Query().Get("to") != "" && len(strings.TrimSpace(r.URL.Query().Get("to"))) == len("2006-01-02") {
			to = to.Add(24*time.Hour - time.Nanosecond) // 日期词形的 to=当日 23:59:59.999999999（含整日）
		}
		now := time.Now().UTC()
		st := workflow.RunState{}
		if d.runs != nil {
			st = mergedRunState(d.runs, d.o.runStore)
		}
		rows, scanned := aggregateWorkflowMetrics(st, wf, from, to, now)
		writeJSON(w, http.StatusOK, map[string]any{
			"workflows": rows, "total": len(rows), "scanned": scanned,
			"wf": wf, "from": metricTimeWord(from), "to": metricTimeWord(to),
			// #410 usage 追踪开启路径可见：token 入账依赖 LLMSnapshot usage 现采，开关态
			// 在 metric 读面同屏（off→on 经既有 POST /v1/usage/toggle）。
			"usageTracking": map[string]any{
				"page":    usageplugin.PageID,
				"enabled": usagePluginOf(d).Enabled(),
				"toggle":  "POST /v1/usage/toggle",
			},
			"generatedAt": now.Format(time.RFC3339Nano),
		})
	})
}

// parseMetricTime 日期词形双收：YYYY-MM-DD（当日 00:00Z）与 RFC3339Nano。
func parseMetricTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, true // 缺席=不过滤
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func metricTimeWord(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// aggregateWorkflowMetrics 单遍扫描投影（确定性排序：workflow 名升序、日期升序）。
func aggregateWorkflowMetrics(st workflow.RunState, wf string, from, to time.Time, now time.Time) ([]workflowMetricsRow, int) {
	type bucket struct {
		row        workflowMetricsRow
		perDay     map[string]*workflowMetricsDay
		tokens     []int64
		lowSum     float64
		lowN       int
		reuseSum   float64
		reuseN     int
		business   *businessAccum // #410 业务维度累加（误报率/一次通过/每 issue 成本/站位分布/失败聚类）
	}
	byWF := map[string]*bucket{}
	order := []string{}
	scanned := 0
	for _, r := range st.Runs {
		if wf != "" && r.Workflow != wf {
			continue
		}
		started := r.StartedAt
		if started.IsZero() {
			if s, _ := workflow.EffectiveStartedAt(r); !s.IsZero() {
				started = s
			}
		}
		if started.IsZero() {
			continue // 起始时刻无记录=不入时间窗（不冒充当前时刻）
		}
		if !from.IsZero() && started.Before(from) || !to.IsZero() && started.After(to) {
			continue
		}
		scanned++
		m := workflow.BuildRunMetrics(r, now)
		b, ok := byWF[r.Workflow]
		if !ok {
			b = &bucket{row: workflowMetricsRow{Workflow: r.Workflow}, perDay: map[string]*workflowMetricsDay{}, business: newBusinessAccum()}
			byWF[r.Workflow] = b
			order = append(order, r.Workflow)
		}
		b.business.observeRun(r, m) // #410 业务维度逐 run 入账（聚合端整体缺席判零样本）
		b.row.Runs++
		b.row.PromptTokens += m.Tokens.PromptTokens
		b.row.CompletionTokens += m.Tokens.CompletionTokens
		b.row.TotalTokens += m.Tokens.TotalTokens
		b.row.DurationMS += m.Duration.TotalMS
		b.row.ContextBytes += m.Context.TotalBytes
		b.tokens = append(b.tokens, m.Tokens.TotalTokens)
		b.row.Gaps = append(b.row.Gaps, m.Gaps...)
		day := started.UTC().Format("2006-01-02")
		d, ok := b.perDay[day]
		if !ok {
			d = &workflowMetricsDay{Day: day}
			b.perDay[day] = d
		}
		d.Runs++
		d.PromptTokens += m.Tokens.PromptTokens
		d.CompletionTokens += m.Tokens.CompletionTokens
		d.TotalTokens += m.Tokens.TotalTokens
		d.DurationMS += m.Duration.TotalMS
		d.ContextBytes += m.Context.TotalBytes
		if m.Tokens.MissingCalls > 0 && m.Tokens.Calls == 0 {
			d.Missing++
		}
		if m.Relevance.Injected > 0 {
			b.lowSum += m.Relevance.LowShare
			b.lowN++
		}
		if m.Relevance.RefsInjected > 0 {
			b.reuseSum += m.Relevance.ReuseRate
			b.reuseN++
		}
	}
	sort.Strings(order)
	rows := make([]workflowMetricsRow, 0, len(order))
	for _, name := range order {
		b := byWF[name]
		if b.row.Runs > 0 {
			b.row.AvgTokens = roundFloat(float64(b.row.TotalTokens) / float64(b.row.Runs))
			b.row.AvgDurationMS = 0
		}
		sort.Slice(b.tokens, func(i, j int) bool { return b.tokens[i] < b.tokens[j] })
		if n := len(b.tokens); n > 0 {
			b.row.P50Tokens = b.tokens[(n-1)/2]
			b.row.P95Tokens = b.tokens[(n*95/100)]
		}
		if b.lowN > 0 {
			b.row.LowShare = roundFloat(b.lowSum / float64(b.lowN))
		}
		if b.reuseN > 0 {
			b.row.ReuseRate = roundFloat(b.reuseSum / float64(b.reuseN))
		}
		days := make([]string, 0, len(b.perDay))
		for day := range b.perDay {
			days = append(days, day)
		}
		sort.Strings(days)
		for _, day := range days {
			d := b.perDay[day]
			if d.Runs > 0 {
				d.AvgTokens = roundFloat(float64(d.TotalTokens) / float64(d.Runs))
				d.AvgDurationMS = roundFloat(float64(d.DurationMS) / float64(d.Runs))
			}
			if b.lowN > 0 {
				d.LowShare = b.row.LowShare
			}
			if b.reuseN > 0 {
				d.ReuseRate = b.row.ReuseRate
			}
			b.row.Days = append(b.row.Days, *d)
		}
		// 缺口词形去重+限量（聚合面摘要，不重复铺陈每条 run）。
		seen := map[string]bool{}
		gaps := []string{}
		for _, g := range b.row.Gaps {
			if seen[g] {
				continue
			}
			seen[g] = true
			gaps = append(gaps, g)
			if len(gaps) >= 4 {
				break
			}
		}
		b.row.Gaps = gaps
		b.row.Business = buildBusinessMetrics(b.business) // #410 业务聚合投影（零样本=nil 缺席）
		rows = append(rows, b.row)
	}
	return rows, scanned
}

func roundFloat(f float64) float64 {
	return float64(int(f*100+0.5)) / 100
}
