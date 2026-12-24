// runmetrics.go —— issue #354 workflow metric 体系·四族起步（run 维度投影与侧车）。
//
// 四族：① token（按 LLMSnapshot usage 现采，node×op×model 下钻）② 耗时（history
// 时间戳分层：相位/站位/重试）③ 预制上下文大小（装配包现采：总字节/估算 token/分块/
// 超 budget）④ 相关性（注入块 0–100 分布/低相关占比/产物复用率）。
//
// 单一投影函数 BuildRunMetrics 供三面共用：rt_run_records metrics 侧车（runToRow）、
// runs 列表载荷、run 详情 trace。纯函数零 IO——缺席显式缺口形态，不回填不编造。
package workflow

import (
	"sort"
	"strings"
	"time"
)

// VerifyBudget 慢链告警口径（Verifying 单段 >30m 计入慢链报告；issue #354 验收）。
const VerifyBudget = 30 * time.Minute

// TokenNodeMetric node × op × model/tier 一行的 token 聚合。
type TokenNodeMetric struct {
	Node             string `json:"node"`
	Op               string `json:"op"`
	Model            string `json:"model,omitempty"`
	Tier             string `json:"tier,omitempty"`
	Calls            int    `json:"calls"`
	PromptTokens     int64  `json:"promptTokens"`
	CompletionTokens int64  `json:"completionTokens"`
	TotalTokens      int64  `json:"totalTokens"`
}

// TokenMetrics 族1：总量 + 下钻行 + 显式缺口。
type TokenMetrics struct {
	Calls            int               `json:"calls"`
	PromptTokens     int64             `json:"promptTokens"`
	CompletionTokens int64             `json:"completionTokens"`
	TotalTokens      int64             `json:"totalTokens"`
	Nodes            []TokenNodeMetric `json:"nodes,omitempty"`
	MissingCalls     int               `json:"missingCalls,omitempty"` // 有快照无 usage 的次数（缺口可见）
	RetentionLimited bool              `json:"retentionLimited,omitempty"`
}

// MetricCallRow is the numeric view of one retained model call.
type MetricCallRow struct {
	Node     string    `json:"node"`
	Phase    string    `json:"phase,omitempty"`
	Op       string    `json:"op,omitempty"`
	At       string    `json:"at,omitempty"`
	Model    string    `json:"model,omitempty"`
	Provider string    `json:"provider,omitempty"`
	Ordinal  int       `json:"ordinal"`
	Usage    *LLMUsage `json:"usage"`
}

func MetricCallRows(r RunRecord) []MetricCallRow {
	rows := make([]MetricCallRow, 0, len(r.LLMSnapshots))
	counts := map[[2]string]int{}
	for _, snapshot := range r.LLMSnapshots {
		usage, recorded := usageFromSnapshot(snapshot)
		if !recorded && snapshot.Kind == "service-context" {
			continue // Context assembly has no call receipt.
		}
		key := [2]string{snapshot.Node, snapshot.Op}
		counts[key]++
		row := MetricCallRow{
			Node: snapshot.Node, Phase: snapshot.Phase, Op: snapshot.Op, At: snapshot.At,
			Model: snapshot.Model, Provider: snapshot.Provider, Ordinal: counts[key],
		}
		if recorded {
			row.Usage = &usage
			if usage.Model != "" {
				row.Model = usage.Model
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// PhaseDuration 族2：相位停留（history.from 计退出前停留，同名累计）。
type PhaseDuration struct {
	Phase      string `json:"phase"`
	ElapsedMS  int64  `json:"elapsedMs"`
	OverBudget bool   `json:"overBudget,omitempty"` // Verifying>30m 慢链报告
}

// StationDuration 族2：站位耗时（领单等待/spawn 排队/会话执行/verify/重试间隔/交付尾段）。
type StationDuration struct {
	Station   string `json:"station"` // 领单等待|会话执行|verify|重试间隔|交付尾段|其它
	Count     int    `json:"count"`
	ElapsedMS int64  `json:"elapsedMs"`
}

// DurationMetrics 族2：分层耗时。
type DurationMetrics struct {
	TotalMS     int64             `json:"totalMs,omitempty"`
	ElapsedMS   *int64            `json:"elapsedMs"`
	StartedAt   string            `json:"startedAt,omitempty"`
	StartSource string            `json:"startSource,omitempty"`
	EndedAt     string            `json:"endedAt,omitempty"`
	EndSource   string            `json:"endSource,omitempty"`
	Phases      []PhaseDuration   `json:"phases,omitempty"`
	Stations    []StationDuration `json:"stations,omitempty"`
	Retries     int               `json:"retries,omitempty"`    // service/inner/ops retry 行数
	RetryMS     int64             `json:"retryMs,omitempty"`    // 重试行到下一迁移的间隔合计
	SlowChains  []string          `json:"slowChains,omitempty"` // 超 budget 相位形态
}

// ContextMetrics 族3：预制上下文大小聚合。
type ContextMetrics struct {
	Packs       int                `json:"packs,omitempty"` // 带大小采样的快照数
	TotalBytes  int                `json:"totalBytes,omitempty"`
	EstTokens   int                `json:"estTokens,omitempty"`
	OverBudget  int                `json:"overBudget,omitempty"`  // >sessionBackground.maxChars 次数
	HugePacks   int                `json:"hugePacks,omitempty"`   // >budget 150% 的异常大包数
	Blocks      []ContextBlockSize `json:"blocks,omitempty"`      // 分块汇总（字节/块数）
	MissingPack int                `json:"missingPack,omitempty"` // 无装配包快照数
}

// RelevanceMetrics 族4：相关性分布与复用率。
type RelevanceMetrics struct {
	Injected     int            `json:"injected,omitempty"` // 注入块数（带分值）
	Low          int            `json:"low,omitempty"`      // <50 分块数
	LowShare     float64        `json:"lowShare,omitempty"` // 低相关注入占比 0–1
	Mean         float64        `json:"mean,omitempty"`
	Buckets      map[string]int `json:"buckets,omitempty"`      // 20 分一档分布
	RefsInjected int            `json:"refsInjected,omitempty"` // 注入的文档 ref 数（去重）
	RefsReused   int            `json:"refsReused,omitempty"`   // 被产物实际引用的 ref 数
	ReuseRate    float64        `json:"reuseRate,omitempty"`    // 0–1
	Missing      int            `json:"missing,omitempty"`      // 无相关性采样的快照数
}

// RunMetrics run 维度四族量（一行=一个 run；随 run upsert 写穿透 metrics 侧车）。
type RunMetrics struct {
	Tokens    TokenMetrics     `json:"tokens"`
	Duration  DurationMetrics  `json:"duration"`
	Context   ContextMetrics   `json:"context"`
	Relevance RelevanceMetrics `json:"relevance"`
	Gaps      []string         `json:"gaps,omitempty"`      // 采集失败显式缺口形态
	UpdatedAt string           `json:"updatedAt,omitempty"` // 投影时刻（纯读投影=查询时刻）
}

// usageFromSnapshot 兼容两代形态：优先 #354 usage 结构，退 #282 tokens 映射。
func usageFromSnapshot(s LLMSnapshot) (LLMUsage, bool) {
	if s.Usage != nil && s.Usage.Source != "" {
		return *s.Usage, true
	}
	if len(s.Tokens) == 0 {
		return LLMUsage{}, false
	}
	num := func(keys ...string) int64 {
		for _, k := range keys {
			switch v := s.Tokens[k].(type) {
			case float64:
				return int64(v)
			case int:
				return int64(v)
			case int64:
				return v
			}
		}
		return 0
	}
	u := LLMUsage{
		PromptTokens:     num("promptTokens", "prompt_tokens", "inputTokens"),
		CompletionTokens: num("completionTokens", "completion_tokens", "outputTokens"),
		TotalTokens:      num("totalTokens", "total_tokens"),
		CacheReadTokens:  num("cacheReadTokens", "cache_read_tokens"),
		CacheWriteTokens: num("cacheWriteTokens", "cache_write_tokens"),
		Model:            s.Model, Tier: s.Tier(), Source: "legacy-tokens",
	}
	if u.TotalTokens == 0 {
		u.TotalTokens = u.PromptTokens + u.CompletionTokens
	}
	if u.PromptTokens == 0 && u.CompletionTokens == 0 && u.TotalTokens == 0 && u.CacheReadTokens == 0 && u.CacheWriteTokens == 0 {
		return LLMUsage{}, false
	}
	return u, true
}

// Tier 调用点 tier 形态（装配面可得才写；LLMSnapshot 未带 tier 时从 Usage 取）。
func (s LLMSnapshot) Tier() string {
	if s.Usage != nil {
		return s.Usage.Tier
	}
	return ""
}

// BuildRunMetrics run 四族投影（纯函数；now=查询时刻，终态 run 用末次迁移时刻收敛）。
func BuildRunMetrics(r RunRecord, now time.Time) RunMetrics {
	m := RunMetrics{UpdatedAt: now.UTC().Format(time.RFC3339Nano)}
	m.Tokens.Nodes = []TokenNodeMetric{}
	m.Tokens.RetentionLimited = len(r.LLMSnapshots) >= LLMSnapshotCap
	m.Duration.Phases = []PhaseDuration{}
	m.Duration.Stations = []StationDuration{}
	m.Context.Blocks = []ContextBlockSize{}
	m.Relevance.Buckets = map[string]int{}

	// ── 族1/3/4：逐快照聚合 ──────────────────────────────────
	type nodeKey struct{ node, op, model, tier string }
	byNode := map[nodeKey]*TokenNodeMetric{}
	nodeOrder := []nodeKey{}
	blockBy := map[string]*ContextBlockSize{}
	blockOrder := []string{}
	refSet := map[string]bool{}
	sumRel, nRel := float64(0), 0
	relSnaps := 0
	for _, s := range r.LLMSnapshots {
		if u, ok := usageFromSnapshot(s); ok {
			m.Tokens.Calls++
			m.Tokens.PromptTokens += u.PromptTokens
			m.Tokens.CompletionTokens += u.CompletionTokens
			m.Tokens.TotalTokens += u.TotalTokens
			k := nodeKey{s.Node, s.Op, u.Model, u.Tier}
			row, exists := byNode[k]
			if !exists {
				row = &TokenNodeMetric{Node: s.Node, Op: s.Op, Model: u.Model, Tier: u.Tier}
				byNode[k] = row
				nodeOrder = append(nodeOrder, k)
			}
			row.Calls++
			row.PromptTokens += u.PromptTokens
			row.CompletionTokens += u.CompletionTokens
			row.TotalTokens += u.TotalTokens
		} else if s.Kind != "service-context" && s.Kind != "defer" { // Context and inherited verdicts do not call a model.
			m.Tokens.MissingCalls++
		}
		if cs := s.ContextSize; cs != nil {
			m.Context.Packs++
			m.Context.TotalBytes += cs.TotalBytes
			m.Context.EstTokens += cs.EstTokens
			if cs.OverBudget {
				m.Context.OverBudget++
			}
			if cs.BudgetBytes > 0 && cs.TotalBytes > cs.BudgetBytes*3/2 {
				m.Context.HugePacks++
			}
			for _, b := range cs.Blocks {
				e, ok := blockBy[b.Name]
				if !ok {
					copy := b
					blockBy[b.Name] = &copy
					blockOrder = append(blockOrder, b.Name)
					continue
				}
				e.Items += b.Items
				e.Bytes += b.Bytes
			}
		} else {
			m.Context.MissingPack++
		}
		if rel := s.Relevance; rel != nil && rel.Injected > 0 {
			relSnaps++
			m.Relevance.Injected += rel.Injected
			m.Relevance.Low += rel.Low
			for k, v := range rel.Buckets {
				m.Relevance.Buckets[k] += v
			}
			sumRel += rel.Mean * float64(rel.Injected)
			nRel += rel.Injected
		} else {
			m.Relevance.Missing++
		}
		for _, ref := range s.Refs {
			ref = strings.TrimSpace(ref)
			if ref != "" {
				refSet[ref] = true
			}
		}
	}
	for _, k := range nodeOrder {
		m.Tokens.Nodes = append(m.Tokens.Nodes, *byNode[k])
	}
	for _, name := range blockOrder {
		m.Context.Blocks = append(m.Context.Blocks, *blockBy[name])
	}
	if nRel > 0 {
		m.Relevance.Mean = round1(sumRel / float64(nRel))
		m.Relevance.LowShare = round1(float64(m.Relevance.Low) / float64(m.Relevance.Injected))
	}

	// artifact 复用率：注入文档 ref 中被产物（NodeArtifacts / RawSessions / DocRef）引用占比。
	produced := map[string]bool{}
	for _, a := range r.NodeArtifacts {
		produced[a.Kind+"/"+a.Name] = true
		produced[a.Name] = true
	}
	for _, a := range r.RawSessions {
		produced[a.DocKind+"/"+a.DocName] = true
		produced[a.DocName] = true
	}
	for _, iv := range r.Interventions {
		if iv.DocRef != "" {
			produced[iv.DocRef] = true
		}
	}
	m.Relevance.RefsInjected = len(refSet)
	for ref := range refSet {
		if produced[ref] {
			m.Relevance.RefsReused++
		}
	}
	if m.Relevance.RefsInjected > 0 {
		m.Relevance.ReuseRate = round1(float64(m.Relevance.RefsReused) / float64(m.Relevance.RefsInjected))
	}

	// ── 族2：history 时间戳分层 ───────────────────────────────
	type timedRow struct {
		row HistoryRow
		at  time.Time
	}
	rows := make([]timedRow, 0, len(r.History))
	for _, h := range r.History {
		t, err := time.Parse(time.RFC3339Nano, h.At)
		if err != nil || t.IsZero() {
			continue
		}
		rows = append(rows, timedRow{h, t})
	}
	started, startSource := EffectiveStartedAt(r)
	r.StartedAt = started
	m.Duration.StartedAt, m.Duration.StartSource = stampNano(started), startSource
	asOf := now
	if IsTerminalRunStatus(r.Status) {
		asOf, m.Duration.EndSource = metricEndedAt(r)
		m.Duration.EndedAt = stampNano(asOf)
	}
	if !started.IsZero() && !asOf.IsZero() && !asOf.Before(started) {
		m.Duration.TotalMS = asOf.Sub(started).Milliseconds()
		m.Duration.ElapsedMS = &m.Duration.TotalMS
	}
	if len(rows) > 0 {
		// 领单等待：startedAt → 首迁移（含受理到首步）。
		if !r.StartedAt.IsZero() && rows[0].at.After(r.StartedAt) {
			addStation(&m.Duration, "领单等待", rows[0].at.Sub(r.StartedAt))
		}
		// 逐段停留：记在上一行的站位名下（迁移前的等待即该站位耗时）。
		stationSum := map[string]int64{}
		stationCount := map[string]int{}
		for i := 1; i < len(rows); i++ {
			d := rows[i].at.Sub(rows[i-1].at)
			if d <= 0 {
				continue
			}
			st := stationOf(rows[i-1].row)
			stationSum[st] += d.Milliseconds()
			stationCount[st]++
			if isRetryEdge(rows[i-1].row.On) {
				m.Duration.Retries++
				m.Duration.RetryMS += d.Milliseconds()
			}
		}
		stations := make([]string, 0, len(stationSum))
		for st := range stationSum {
			stations = append(stations, st)
		}
		sort.Strings(stations)
		for _, st := range stations {
			m.Duration.Stations = append(m.Duration.Stations, StationDuration{
				Station: st, Count: stationCount[st], ElapsedMS: stationSum[st],
			})
		}
		// 相位停留（同名累计；末行 to 为终态相位则记 0，不编造）。
		phaseSum := map[string]int64{}
		phaseOrder := []string{}
		prev := r.StartedAt
		for _, tr := range rows {
			if !asOf.IsZero() && tr.at.After(asOf) {
				continue
			}
			if !prev.IsZero() && tr.at.After(prev) {
				ph := tr.row.From
				if ph == "" {
					ph = tr.row.To
				}
				if ph != "" {
					if _, ok := phaseSum[ph]; !ok {
						phaseOrder = append(phaseOrder, ph)
					}
					phaseSum[ph] += tr.at.Sub(prev).Milliseconds()
				}
			}
			prev = tr.at
		}
		sort.Strings(phaseOrder)
		for _, ph := range phaseOrder {
			ms := phaseSum[ph]
			over := strings.EqualFold(ph, "Verifying") && ms > VerifyBudget.Milliseconds()
			if over {
				m.Duration.SlowChains = append(m.Duration.SlowChains, ph+" 停留 "+time.Duration(ms*int64(time.Millisecond)).String())
			}
			m.Duration.Phases = append(m.Duration.Phases, PhaseDuration{Phase: ph, ElapsedMS: ms, OverBudget: over})
		}
	}

	// ── 显式缺口形态：采集失败不编造数值 ───────────────────────
	if len(r.LLMSnapshots) == 0 {
		m.Gaps = append(m.Gaps, "无 LLM 调用快照——token/上下文/相关性均无可采样点（不是 0）")
	} else {
		if m.Tokens.MissingCalls == m.Tokens.Calls+m.Tokens.MissingCalls && m.Tokens.MissingCalls > 0 {
			m.Gaps = append(m.Gaps, "LLM 回执未携带 usage——token 无记录，不按 0 计")
		}
		if m.Context.MissingPack > 0 {
			m.Gaps = append(m.Gaps, "部分调用未装配上下文包——上下文大小缺样")
		}
		if m.Relevance.Missing > 0 {
			m.Gaps = append(m.Gaps, "部分注入块无相关度分值——相关性缺样")
		}
	}
	if m.Tokens.RetentionLimited {
		m.Gaps = append(m.Gaps, "模型调用快照已达保留上限，Token 仅含留存记录")
	}
	if len(r.History) == 0 {
		m.Gaps = append(m.Gaps, "无迁移轨迹——分段耗时无记录")
	}
	return m
}

// metricEndedAt prefers a terminal event over later delivery or notification notes.
// Legacy records can supply a last phase transition without a terminal event.
func metricEndedAt(r RunRecord) (time.Time, string) {
	var lastTransition time.Time
	for i := len(r.History) - 1; i >= 0; i-- {
		h := r.History[i]
		at, err := time.Parse(time.RFC3339Nano, h.At)
		if err != nil || at.IsZero() {
			continue
		}
		edge := strings.ToLower(h.On)
		switch edge {
		case "converged", "failed", "canceled", "cancelled", "run-terminated", "approvalrejected",
			"delivery-gap", "zero-commit-gap", "trigger-timeout", "service-timeout", "approval-timeout",
			"inner-timeout", "ops-timeout", "agent-cli-timeout", "agentcli-timeout", "phase-failed":
			return at, "terminal"
		}
		if h.To == string(Failed) || h.To == "InSync" {
			return at, "terminal"
		}
		if lastTransition.IsZero() && h.From != "" && h.To != "" && h.From != h.To {
			lastTransition = at
		}
	}
	if !lastTransition.IsZero() {
		return lastTransition, "transition"
	}
	return time.Time{}, ""
}

func addStation(m *DurationMetrics, name string, d time.Duration) {
	for i := range m.Stations {
		if m.Stations[i].Station == name {
			m.Stations[i].Count++
			m.Stations[i].ElapsedMS += d.Milliseconds()
			return
		}
	}
	m.Stations = append(m.Stations, StationDuration{Station: name, Count: 1, ElapsedMS: d.Milliseconds()})
}

// stationOf 由迁移行形态归站位（词表随 history.on 已有值，零新造词）。
// #367：交付尾段（Reporting 收束→fanout join→repo-push→关闭对账）单列「交付尾段」站位——
// #364 实证该段占全链 50%+ 耗时（等批次节拍/等合并轮/等关闭轮），混进「其它」则分段
// 曲线永远看不到大头，回归（converged→push P50 ≤10m）不可测。
func stationOf(h HistoryRow) string {
	switch h.On {
	case EdgeServiceSpawn, EdgeInnerSpawn, "agentcli-spawn", "plan-spawn":
		return "spawn 排队"
	case EdgeServiceRetry, EdgeInnerRetry, EdgeOpsRetry, "agentcli-retry":
		return "重试间隔"
	case "approval-granted", "approval-rejected", "escalation-answer", "inner-resume":
		return "人工/审批等待"
	// #367 交付尾段：join 汇聚/repo-push 执行与回执/交付落地留痕/批次 join 注记——
	// 站位耗时=该段的等待与执行合计（回归锚：converged→push P50 ≤10m 的读面）。
	case EdgeFanoutComplete, EdgeOpsRun, EdgeOpsResume, EdgeDeliveryPushed, EdgeBatchJoin:
		return "交付尾段"
	}
	if strings.EqualFold(h.From, "Verifying") || strings.EqualFold(h.To, "Verifying") {
		return "verify"
	}
	if strings.EqualFold(h.From, "Executing") || strings.EqualFold(h.To, "Executing") {
		return "会话执行"
	}
	return "其它"
}

func isRetryEdge(on string) bool {
	switch on {
	case EdgeServiceRetry, EdgeInnerRetry, EdgeOpsRetry, "agentcli-retry":
		return true
	}
	return false
}
