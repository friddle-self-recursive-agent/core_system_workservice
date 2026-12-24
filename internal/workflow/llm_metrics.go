// llm_metrics.go —— issue #354 workflow metric 体系·四族起步（采集半边）。
//
// 写侧只在「调用现采现存」的时点落事实，绝不回填编造：
//   ① LLMUsage —— 一次 LLM 回执 usage 里的 token 三元组（+缓存分项）；由传输层
//      emitLLMUsage(ctx, body) 从 OpenAI 兼容响应现采，按 run+node 回填到调用前
//      已落的那条 LLMSnapshot（AttachLLMUsage）；无快照/已写=不动作（缺口可见）。
//   ② ContextSize / Relevance —— LLMSnapshot 入库时由装配包 ContextPack 现算现存
//      （块字节数/估算 token/块数；注入块 0–100 分值分布）——不二次推导入口。
//
// 零翻转：所有新字段 omitempty；旧代 run 读侧显式「无记录」。
// 存储沿用 rt_run_records 的 llmSnapshots 侧车（随 run upsert 覆写），不另立第二账。
package workflow

import (
	"encoding/json"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

// LLMUsage 一次 LLM 调用的 token 用量回执（#354 族 1：node × op × model/tier 下钻源）。
// 字段口径与 OpenAI usage / magpie 网关对齐；缺席字段不填，读侧。
type LLMUsage struct {
	PromptTokens     int64  `json:"promptTokens,omitempty"`
	CompletionTokens int64  `json:"completionTokens,omitempty"`
	TotalTokens      int64  `json:"totalTokens,omitempty"`
	CacheReadTokens  int64  `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64  `json:"cacheWriteTokens,omitempty"`
	Model            string `json:"model,omitempty"` // 调用点真模型名（Provider taskModelMapping）
	Tier             string `json:"tier,omitempty"`  // low|standard|high（装配面可得才写）
	Source           string `json:"source,omitempty"` // 采集来源（openai-usage）；空=未采
}

// ContextBlockSize 预制上下文分块大小（#354 族 3：背景块/skill 块/文档 ref 块/历史会话块）。
// Bytes = 该块装配载荷 JSON 字节数（确定性口径，可复算）；Items=块内条目数。
type ContextBlockSize struct {
	Name  string `json:"name"`
	Items int    `json:"items"`
	Bytes int    `json:"bytes"`
}

// ContextSize 一次装配包的大小投影（总字节 + 估算 token + 分块 + 超 budget 标位）。
type ContextSize struct {
	TotalBytes  int                `json:"totalBytes"`
	EstTokens   int                `json:"estTokens,omitempty"`
	Blocks      []ContextBlockSize `json:"blocks,omitempty"`
	OverBudget  bool               `json:"overBudget,omitempty"`
	BudgetBytes int                `json:"budgetBytes,omitempty"`
}

// Relevance 一次装配包的注入块相关性投影（#354 族 4：0–100 标度沿用 contextidx）。
type Relevance struct {
	Injected int            `json:"injected"`          // 带分值的注入块数
	Low      int            `json:"low"`               // <50 分低相关块数
	Mean     float64        `json:"mean,omitempty"`    // 一位小数的均值
	Buckets  map[string]int `json:"buckets,omitempty"` // 20 分一档：0-19/20-39/40-59/60-79/80-100
}

// EstimatedTokens 与 ctx37TokenEstimate 同式（汉字≈2 token/字，英文≈4 字符/token 折中）。
// 标注为估算：不是网关真实计量，只用于膨胀曲线的相对比较。
func EstimatedTokens(text string) int {
	n := utf8.RuneCountInString(text)
	if n == 0 {
		return 0
	}
	return n/2 + 1
}

// ContextPackBudgetBytes sessionBackground.maxChars 缺省值（scheme runtime 声明面；
// 装配侧超此线标 OverBudget——读侧「异常大包 >budget 150%」另行判定）。
const ContextPackBudgetBytes = 5000

// A worker snapshot stores a manifest and byte counters, not the referenced
// text. Measure the selected text once. A missing historical budget is unknown.
func workerPackSize(total, budget, manifest any) *ContextSize {
	count := func(value any) int {
		switch v := value.(type) {
		case int:
			if v > 0 && v <= 1<<30 {
				return v
			}
		case float64:
			if v > 0 && v <= 1<<30 && v == float64(int(v)) {
				return int(v)
			}
		}
		return 0
	}
	n := count(total)
	if n == 0 {
		return nil
	}
	b := count(budget)
	items := 0
	if m := reflect.ValueOf(manifest); m.Kind() == reflect.Slice {
		items = m.Len()
	}
	return &ContextSize{TotalBytes: n, BudgetBytes: b, OverBudget: b > 0 && n > b,
		Blocks: []ContextBlockSize{{Name: "文档 ref 块", Items: items, Bytes: n}}}
}

// Recover the recorded measurement for snapshots written when the generic
// meter ignored work manifests. Keep any positive measurement intact.
func measuredContext(size *ContextSize, total, budget, manifest any) *ContextSize {
	if size == nil || size.TotalBytes == 0 {
		if measured := workerPackSize(total, budget, manifest); measured != nil {
			return measured
		}
	}
	return size
}

// MetricsFromContextPack 由 ContextPack 现算上下文大小与相关性（纯函数、零 IO）。
// 块映射：背景=chunks+concepts+rules；skill=skills+promptTemplates；
// 文档 ref=designDocs+tools+providers+connectors；历史会话=memories。
func MetricsFromContextPack(cp map[string]any) (ContextSize, Relevance) {
	if measured := workerPackSize(cp["contextBytes"], cp["contextBudgetBytes"], cp["manifest"]); measured != nil {
		return *measured, Relevance{}
	}
	size := ContextSize{BudgetBytes: ContextPackBudgetBytes}
	if len(cp) == 0 {
		return size, Relevance{}
	}
	groups := []struct {
		name string
		keys []string
	}{
		{"背景块", []string{"chunks", "concepts", "rules"}},
		{"skill 块", []string{"skills", "promptTemplates"}},
		{"文档 ref 块", []string{"designDocs", "tools", "providers", "connectors"}},
		{"历史会话块", []string{"memories"}},
	}
	var rel Relevance
	rel.Buckets = map[string]int{}
	sum, n := float64(0), 0
	for _, g := range groups {
		block := ContextBlockSize{Name: g.name}
		for _, key := range g.keys {
			v, ok := cp[key]
			if !ok || v == nil {
				continue
			}
			b, err := json.Marshal(v)
			if err != nil {
				continue
			}
			block.Bytes += len(b)
			size.TotalBytes += len(b)
			block.Items += jsonItemCount(v)
			collectScores(v, &rel, &sum, &n)
		}
		if block.Items > 0 || block.Bytes > 0 {
			size.Blocks = append(size.Blocks, block)
		}
	}
	if p, ok := cp["prompt"].(string); ok && p != "" {
		size.TotalBytes += len(p)
		size.EstTokens = EstimatedTokens(p) // 以注入正文为主的估算口径
	}
	if size.EstTokens == 0 && size.TotalBytes > 0 {
		size.EstTokens = EstimatedTokens(strings.Repeat("x", size.TotalBytes)) // 无正文时按总字节估
	}
	size.OverBudget = size.TotalBytes > ContextPackBudgetBytes
	if n > 0 {
		rel.Injected = n
		rel.Mean = round1(sum / float64(n))
	}
	return size, rel
}

// jsonItemCount 数组取长度；标量非空算 1（装配包字段均为切片/值）。
func jsonItemCount(v any) int {
	switch x := v.(type) {
	case []any:
		return len(x)
	case []string:
		return len(x)
	case map[string]any:
		return len(x)
	case string:
		if x == "" {
			return 0
		}
	}
	return 1
}

// collectScores 递归收集 0–100 相关度分值（ChunkRef.Score / 嵌套 map 的 score）。
func collectScores(v any, rel *Relevance, sum *float64, n *int) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			collectScores(e, rel, sum, n)
		}
	case map[string]any:
		if s, ok := scoreField(x); ok {
			addScore(rel, sum, n, s)
			return
		}
		for _, e := range x {
			collectScores(e, rel, sum, n)
		}
	}
}

func scoreField(m map[string]any) (float64, bool) {
	for _, k := range []string{"score", "Score", "relevance", "Relevance"} {
		switch v := m[k].(type) {
		case float64:
			return v, true
		case int:
			return float64(v), true
		}
	}
	return 0, false
}

func addScore(rel *Relevance, sum *float64, n *int, s float64) {
	if s < 0 || s > 100 {
		return
	}
	if rel.Buckets == nil {
		rel.Buckets = map[string]int{}
	}
	switch {
	case s < 20:
		rel.Buckets["0-19"]++
	case s < 40:
		rel.Buckets["20-39"]++
	case s < 60:
		rel.Buckets["40-59"]++
	case s < 80:
		rel.Buckets["60-79"]++
	default:
		rel.Buckets["80-100"]++
	}
	if s < 50 {
		rel.Low++
	}
	*sum += s
	*n++
}

func round1(f float64) float64 {
	return float64(int(f*10+0.5)) / 10
}

// UsageFromResponseBody 从 OpenAI 兼容响应体解析 usage（#354 采集单点）。
// 返回 ok=false=响应无可用 token 字段（采集失败显式缺口，不编造数值）。
func UsageFromResponseBody(body []byte) (u LLMUsage, ok bool) {
	var out struct {
		Usage map[string]any `json:"usage"`
	}
	if len(body) == 0 || json.Unmarshal(body, &out) != nil || len(out.Usage) == 0 {
		return u, false
	}
	num := func(keys ...string) int64 {
		for _, k := range keys {
			switch v := out.Usage[k].(type) {
			case float64:
				return int64(v)
			case json.Number:
				i, _ := v.Int64()
				return i
			case int:
				return int64(v)
			}
		}
		return 0
	}
	u.PromptTokens = num("prompt_tokens", "promptTokens", "input_tokens", "inputTokens")
	u.CompletionTokens = num("completion_tokens", "completionTokens", "output_tokens", "outputTokens")
	u.TotalTokens = num("total_tokens", "totalTokens")
	u.CacheReadTokens = num("cached_input_tokens", "cachedInputTokens")
	if details, ok2 := out.Usage["prompt_tokens_details"].(map[string]any); ok2 {
		if v, ok3 := details["cached_tokens"].(float64); ok3 {
			u.CacheReadTokens = int64(v)
		}
	}
	if u.TotalTokens == 0 {
		u.TotalTokens = u.PromptTokens + u.CompletionTokens
	}
	if u.PromptTokens == 0 && u.CompletionTokens == 0 && u.TotalTokens == 0 {
		return u, false
	}
	u.Source = "openai-usage"
	return u, true
}

// FinishReasonFromResponseBody 从 OpenAI 兼容响应体取 choices[0].finish_reason（#353
// 结束原因留痕：stop/length/content_filter/tool_calls…；缺席/不可解析=空串不编造）。
func FinishReasonFromResponseBody(body []byte) string {
	var out struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if len(body) == 0 || json.Unmarshal(body, &out) != nil || len(out.Choices) == 0 {
		return ""
	}
	return strings.TrimSpace(out.Choices[0].FinishReason)
}

// ReplyFromResponseBody 从 chat 响应体取正文副本（#353：与 parseChatReply 同锚——content
// 空兜底 reasoning_content；空=空串，缺席由 absentWhy 形态承载不编造）。独立小解析不走
// approvaldiff 包——workflow 侧保持零反向依赖。
func ReplyFromResponseBody(body []byte) string {
	var out struct {
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if len(body) == 0 || json.Unmarshal(body, &out) != nil || len(out.Choices) == 0 {
		return ""
	}
	reply := strings.TrimSpace(out.Choices[0].Message.Content)
	if reply == "" {
		reply = strings.TrimSpace(out.Choices[0].Message.ReasoningContent)
	}
	return reply
}

// LLMUsageSink usage 回填口（可选能力——*RunLog 实现；调用方经接口断言注入，
// nil/typed-nil 缺席=不动作，既有判决链零变化）。
type LLMUsageSink interface {
	AttachLLMUsage(run int64, node, kind string, u LLMUsage) bool
}

// AttachLLMUsage 把一次调用回执的 usage 回填到调用前已落的同节点快照（#354：
// 现采现存不回溯），重算 metrics 侧车随 run upsert 写穿透。未命中/已写=false。
func (r *RunLog) AttachLLMUsage(run int64, node, kind string, u LLMUsage) bool {
	if r == nil || run <= 0 || strings.TrimSpace(node) == "" || u.Source == "" {
		return false
	}
	r.mu.Lock()
	var row runtimestore.RunRow
	hit := false
	for i := len(r.ring) - 1; i >= 0; i-- {
		if r.ring[i].Run != run {
			continue
		}
		for j := len(r.ring[i].LLMSnapshots) - 1; j >= 0; j-- {
			snap := &r.ring[i].LLMSnapshots[j]
			if snap.Node != node || (kind != "" && snap.Kind != kind) || snap.Usage != nil {
				continue
			}
			snap.Usage = &u
			row = runToRow(r.ring[i])
			hit = true
			break
		}
		break // run 命中即停（无待回填快照=诚实缺口，不跨 run 找一个同名节点）
	}
	r.mu.Unlock()
	if !hit {
		return false
	}
	if r.opts.Store != nil {
		persistAppend("run LLM usage 回填", r.opts.Store.AppendRun(row))
	}
	return true
}
