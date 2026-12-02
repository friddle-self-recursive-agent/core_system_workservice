// metric.go —— magpie 指标面（issue #255）：按时间窗/维度聚合 token 与耗时。
//
// 数据源口径（不编造）：
//   - 指标源 = config.metricsUrl（绝对 URL）或 baseUrl + config.metricsPath（缺省 /metrics）；
//   - 回执支持两种词形：① 逐条样本数组（samples/data/records/items），本包本地聚合；
//     ② 上游已聚合的 {totals, groups, ...}，本包规范化后透传（补齐 window/groupBy/units）；
//   - 字段/单位在响应 `units` 里显式给出（tokens=token 数，elapsedMs=毫秒，requests=次数）。
package magpie

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MetricResult metric-query 回执（字段与单位显式；空样本=零值 + empty:true，不伪造数据）。
type MetricResult struct {
	OK         bool              `json:"ok"`
	State      string            `json:"state"` // ok | empty | error
	Window     string            `json:"window"`
	GroupBy    string            `json:"groupBy"`
	Since      string            `json:"since"`
	Until      string            `json:"until"`
	Samples    int64             `json:"samples"`
	Totals     MetricAgg         `json:"totals"`
	Groups     []MetricGroup     `json:"groups"`
	ByProvider []MetricGroup     `json:"byProvider"`
	ByModel    []MetricGroup     `json:"byModel"`
	ByStatus   []MetricGroup     `json:"byStatus"`
	Units      map[string]string `json:"units"`
	Source     string            `json:"source"`
	Empty      bool              `json:"empty,omitempty"`
}

// MetricAgg 聚合值（零值=缺席，不是编造的零；上游有数才累加）。
type MetricAgg struct {
	Requests         int64 `json:"requests"`
	PromptTokens     int64 `json:"promptTokens"`
	CompletionTokens int64 `json:"completionTokens"`
	TotalTokens      int64 `json:"totalTokens"`
	ElapsedMs        int64 `json:"elapsedMs"`
	AvgElapsedMs     int64 `json:"avgElapsedMs"`
}

// MetricGroup 维度分组（key=provider/model/status 值；未知值归 "unknown"）。
type MetricGroup struct {
	Key string `json:"key"`
	MetricAgg
}

// MetricUnits 响应单位表（字段→单位；前端/消费方按此渲染，不猜）。
func MetricUnits() map[string]string {
	return map[string]string{
		"requests":         "count",
		"promptTokens":     "tokens",
		"completionTokens": "tokens",
		"totalTokens":      "tokens",
		"elapsedMs":        "milliseconds",
		"avgElapsedMs":     "milliseconds",
	}
}

// MetricExample metric-query 响应示例（接口读面展示用；数值是示例，不冒充实测）。
func MetricExample() map[string]any {
	return map[string]any{
		"ok":      true,
		"state":   "ok",
		"window":  "1h",
		"groupBy": "model",
		"since":   "2026-12-02T10:00:00Z",
		"until":   "2026-12-02T11:00:00Z",
		"samples": 2,
		"totals": map[string]any{
			"requests": 2, "promptTokens": 1200, "completionTokens": 800,
			"totalTokens": 2000, "elapsedMs": 4500, "avgElapsedMs": 2250,
		},
		"groups": []map[string]any{
			{"key": "gpt-4.1", "requests": 2, "promptTokens": 1200, "completionTokens": 800,
				"totalTokens": 2000, "elapsedMs": 4500, "avgElapsedMs": 2250},
		},
		"units":  MetricUnits(),
		"source": TypeName,
	}
}

// MetricSample 一条指标样本（解析后的规范化形态）。
type MetricSample struct {
	Provider         string
	Model            string
	Status           string
	Requests         int64
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	ElapsedMs        int64
	At               time.Time
}

// parseWindow 窗口词形（1h|24h|7d|30d；缺省 1h；其它显式拒绝，不静默当成 1h）。
func parseWindow(w string) (time.Duration, error) {
	switch strings.TrimSpace(w) {
	case "", "1h":
		return time.Hour, nil
	case "24h":
		return 24 * time.Hour, nil
	case "7d":
		return 7 * 24 * time.Hour, nil
	case "30d":
		return 30 * 24 * time.Hour, nil
	default:
		return 0, fmt.Errorf("window=%q 不在词表（1h|24h|7d|30d）", w)
	}
}

func normalizeGroupBy(g string) (string, error) {
	switch strings.TrimSpace(g) {
	case "", "model":
		return "model", nil
	case "provider", "status":
		return strings.TrimSpace(g), nil
	default:
		return "", fmt.Errorf("groupBy=%q 不在词表（provider|model|status）", g)
	}
}

// metricQuery 读指标面并按 window/groupBy 聚合。
func (c *Connector) metricQuery(ctx context.Context, params map[string]string) (*MetricResult, error) {
	return c.metricQueryAt(ctx, params, "")
}

// metricQueryAt overrideURL 非空=安装自检打新容器（本地 127.0.0.1:hostPort），否则走声明源。
func (c *Connector) metricQueryAt(ctx context.Context, params map[string]string, overrideURL string) (*MetricResult, error) {
	cfg := c.snapshot()
	window := strings.TrimSpace(params["window"])
	dur, err := parseWindow(window)
	if err != nil {
		return nil, err
	}
	if window == "" {
		window = "1h"
	}
	groupBy, err := normalizeGroupBy(params["groupBy"])
	if err != nil {
		// 兼容 snake_case 查询参数。
		groupBy, err = normalizeGroupBy(params["group_by"])
		if err != nil {
			return nil, err
		}
	}
	until := time.Now().UTC()
	since := until.Add(-dur)

	target := strings.TrimSpace(overrideURL)
	if target == "" {
		target = strings.TrimSpace(cfg.MetricsURL)
	}
	if target == "" {
		target = cfg.BaseURL + cfg.MetricsPath
	}
	u, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("指标源 URL 不可解析: %w", err)
	}
	q := u.Query()
	q.Set("window", window)
	q.Set("group_by", groupBy)
	q.Set("since", since.Format(time.RFC3339))
	q.Set("until", until.Format(time.RFC3339))
	if scope := strings.TrimSpace(params["scope"]); scope != "" {
		q.Set("scope", scope)
	}
	u.RawQuery = q.Encode()

	body, status, err := c.transportDo(ctx, http.MethodGet, u.String(), c.metricsToken())
	if err != nil {
		return nil, fmt.Errorf("metric-query 读取 %s 失败（HTTP %d）: %w", u.Redacted(), status, err)
	}
	res, err := aggregateMetrics(body, window, groupBy, since, until)
	if err != nil {
		return nil, err
	}
	res.Source = TypeName
	return res, nil
}

// aggregateMetrics 解析指标回执并聚合（数组=逐条样本；对象=样本容器或已聚合回执）。
func aggregateMetrics(raw []byte, window, groupBy string, since, until time.Time) (*MetricResult, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, fmt.Errorf("指标回执为空（指标源自述缺席，不伪造零值）")
	}
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("指标回执不是 JSON: %w", err)
	}

	// ① 上游已聚合回执：{totals, groups, byProvider...}——规范化透传。
	if obj, ok := root.(map[string]any); ok {
		if _, hasTotals := obj["totals"]; hasTotals {
			return passthroughMetrics(obj, window, groupBy, since, until)
		}
	}

	// ② 逐条样本：顶层数组或 samples/data/records/items 数组。
	samplesRaw, err := sampleArray(root)
	if err != nil {
		return nil, err
	}
	samples := make([]MetricSample, 0, len(samplesRaw))
	for _, row := range samplesRaw {
		smp, ok := parseSample(row)
		if !ok {
			continue // 不可识别的行跳过（上游可能混入元数据行），samples 计数如实反映可解析行数
		}
		if !smp.At.IsZero() && smp.At.Before(since) {
			continue
		}
		if smp.TotalTokens == 0 {
			smp.TotalTokens = smp.PromptTokens + smp.CompletionTokens
		}
		samples = append(samples, smp)
	}

	res := &MetricResult{
		OK:      true,
		State:   "ok",
		Window:  window,
		GroupBy: groupBy,
		Since:   since.Format(time.RFC3339),
		Until:   until.Format(time.RFC3339),
		Samples: int64(len(samples)),
		Units:   MetricUnits(),
		Source:  TypeName,
	}
	byProvider := map[string]*MetricAgg{}
	byModel := map[string]*MetricAgg{}
	byStatus := map[string]*MetricAgg{}
	groups := map[string]*MetricAgg{}
	for _, smp := range samples {
		addAgg(&res.Totals, smp)
		addGroup(byProvider, keyOrUnknown(smp.Provider), smp)
		addGroup(byModel, keyOrUnknown(smp.Model), smp)
		addGroup(byStatus, keyOrUnknown(smp.Status), smp)
		switch groupBy {
		case "provider":
			addGroup(groups, keyOrUnknown(smp.Provider), smp)
		case "status":
			addGroup(groups, keyOrUnknown(smp.Status), smp)
		default:
			addGroup(groups, keyOrUnknown(smp.Model), smp)
		}
	}
	finalizeAvg(&res.Totals)
	res.Groups = flattenGroups(groups)
	res.ByProvider = flattenGroups(byProvider)
	res.ByModel = flattenGroups(byModel)
	res.ByStatus = flattenGroups(byStatus)
	if len(samples) == 0 {
		res.State = "empty"
		res.Empty = true
	}
	return res, nil
}

func keyOrUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "unknown"
	}
	return strings.TrimSpace(s)
}

func addAgg(dst *MetricAgg, smp MetricSample) {
	dst.Requests += smp.Requests
	dst.PromptTokens += smp.PromptTokens
	dst.CompletionTokens += smp.CompletionTokens
	dst.TotalTokens += smp.TotalTokens
	dst.ElapsedMs += smp.ElapsedMs
}

func addGroup(m map[string]*MetricAgg, key string, smp MetricSample) {
	g, ok := m[key]
	if !ok {
		g = &MetricAgg{}
		m[key] = g
	}
	addAgg(g, smp)
}

func finalizeAvg(a *MetricAgg) {
	if a.Requests > 0 {
		a.AvgElapsedMs = a.ElapsedMs / a.Requests
	}
}

func flattenGroups(m map[string]*MetricAgg) []MetricGroup {
	out := make([]MetricGroup, 0, len(m))
	for _, k := range sortedKeys(m) {
		a := *m[k]
		finalizeAvg(&a)
		out = append(out, MetricGroup{Key: k, MetricAgg: a})
	}
	return out
}

// passthroughMetrics 上游已聚合回执的规范化（补齐 window/groupBy/since/until/units/source/state）。
func passthroughMetrics(obj map[string]any, window, groupBy string, since, until time.Time) (*MetricResult, error) {
	raw, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	var res MetricResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("上游聚合回执不可解析: %w", err)
	}
	if res.Window == "" {
		res.Window = window
	}
	if res.GroupBy == "" {
		res.GroupBy = groupBy
	}
	if res.Since == "" {
		res.Since = since.Format(time.RFC3339)
	}
	if res.Until == "" {
		res.Until = until.Format(time.RFC3339)
	}
	if res.Units == nil {
		res.Units = MetricUnits()
	}
	if res.Samples == 0 {
		for _, g := range res.Groups {
			res.Samples += g.Requests
		}
	}
	if res.Totals.Requests == 0 {
		for _, g := range res.Groups {
			res.Totals.Requests += g.Requests
			res.Totals.PromptTokens += g.PromptTokens
			res.Totals.CompletionTokens += g.CompletionTokens
			res.Totals.TotalTokens += g.TotalTokens
			res.Totals.ElapsedMs += g.ElapsedMs
		}
	}
	finalizeAvg(&res.Totals)
	res.OK = true
	res.Source = TypeName
	if res.Samples == 0 && res.Totals.Requests == 0 {
		res.State = "empty"
		res.Empty = true
	} else {
		res.State = "ok"
	}
	return &res, nil
}

// sampleArray 从回执根节点取样本数组（顶层数组或 samples/data/records/items）。
func sampleArray(root any) ([]any, error) {
	switch v := root.(type) {
	case []any:
		return v, nil
	case map[string]any:
		for _, key := range []string{"samples", "data", "records", "items"} {
			if rows, ok := v[key].([]any); ok {
				return rows, nil
			}
			// 兼容 {data:{samples:[...]}} 一层嵌套。
			if nested, ok := v[key].(map[string]any); ok {
				for _, inner := range []string{"samples", "records", "items"} {
					if rows, ok := nested[inner].([]any); ok {
						return rows, nil
					}
				}
			}
		}
	}
	return nil, fmt.Errorf("指标回执不含样本数组（支持顶层数组或 samples/data/records/items）")
}

// parseSample 逐条样本解析（多词形兼容；只取可核对的字段）。
func parseSample(row any) (MetricSample, bool) {
	m, ok := row.(map[string]any)
	if !ok {
		return MetricSample{}, false
	}
	s := MetricSample{
		Provider: stringField(m, "provider", "providerId", "provider_id"),
		Model:    stringField(m, "model", "modelId", "model_id"),
		Status:   statusField(m),
		Requests: intField(m, "requests", "count", "calls"),
	}
	if s.Requests <= 0 {
		s.Requests = 1
	}
	s.PromptTokens = intField(m, "promptTokens", "prompt_tokens", "inputTokens", "input_tokens", "tokensIn", "tokens_in")
	s.CompletionTokens = intField(m, "completionTokens", "completion_tokens", "outputTokens", "output_tokens", "tokensOut", "tokens_out")
	s.TotalTokens = intField(m, "totalTokens", "total_tokens", "tokens")
	if tokens, ok := m["tokens"].(map[string]any); ok {
		if s.PromptTokens == 0 {
			s.PromptTokens = intField(tokens, "in", "input", "prompt")
		}
		if s.CompletionTokens == 0 {
			s.CompletionTokens = intField(tokens, "out", "output", "completion")
		}
		if s.TotalTokens == 0 {
			s.TotalTokens = intField(tokens, "total")
		}
	}
	s.ElapsedMs = intField(m, "elapsedMs", "elapsed_ms", "durationMs", "duration_ms", "latencyMs", "latency_ms")
	if s.ElapsedMs == 0 {
		if sec := floatField(m, "durationSeconds", "duration_seconds", "elapsedSeconds", "elapsed_seconds"); sec > 0 {
			s.ElapsedMs = int64(sec * 1000)
		}
	}
	s.At = timeField(m, "at", "timestamp", "ts", "time", "createdAt", "created_at")
	return s, true
}

func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func statusField(m map[string]any) string {
	for _, k := range []string{"status", "statusCode", "status_code", "outcome", "code"} {
		switch v := m[k].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		case float64:
			return strconv.FormatInt(int64(v), 10)
		case json.Number:
			return v.String()
		}
	}
	return ""
}

func intField(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			switch n := v.(type) {
			case float64:
				return int64(n)
			case json.Number:
				i, _ := n.Int64()
				return i
			case string:
				i, _ := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
				return i
			}
		}
	}
	return 0
}

func floatField(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			switch n := v.(type) {
			case float64:
				return n
			case json.Number:
				f, _ := n.Float64()
				return f
			case string:
				f, _ := strconv.ParseFloat(strings.TrimSpace(n), 64)
				return f
			}
		}
	}
	return 0
}

func timeField(m map[string]any, keys ...string) time.Time {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			switch t := v.(type) {
			case string:
				s := strings.TrimSpace(t)
				if ts, err := time.Parse(time.RFC3339, s); err == nil {
					return ts
				}
				if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
					return ts
				}
			case float64:
				// 10 位=秒，13 位=毫秒。
				if t > 1e12 {
					return time.UnixMilli(int64(t)).UTC()
				}
				return time.Unix(int64(t), 0).UTC()
			}
		}
	}
	return time.Time{}
}
