// llmsnapshot.go —— issue #201 run 节点透明面板（写侧落账）。
//
// 每一次 LLM 调用前快照落投影：{node, prompt(截断+hash), user(截断+hash),
// contextPack(cacheKey/tags/chunks 锚/degraded), refs(globalRuleRefs/ruleRefs+检索命中锚),
// model/provider, token 用量(可得才写)}——写进 run history 行的侧车 JSON（SpecJSON.llmSnapshots，
// 随 run upsert 覆写，恢复取最新词形）。透明红线：
//   - 缺席=旧代 run 无快照，读侧显式注记，不冒充已记录；
//   - prompt/user 全文先过 RedactSecrets 脱敏再落账，secrets 不漏；
//   - 截断只影响展示面，hash=脱敏后全文的 sha256（可核对是否被改过）。
//
// 零翻转：快照是可选能力（AttachLLMSnapshot 由 RunLog 实现），写侧调用方经接口断言注入，
// nil/typed-nil 一律不动作——既有 run 投影/判决链零变化。
package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"time"
)

const (
	// LLMSnapshotPromptRunes 单段 prompt/user 展示上限（超出截断+hash，全文不落盘）。
	LLMSnapshotPromptRunes = 12000
	// LLMSnapshotCap 单 run 保留的快照条数上限（尾向保留最近 N 条）。
	LLMSnapshotCap = 32
)

// LLMSnapshot 一次 LLM 调用前的透明快照（run 节点弹窗三 tab 的数据源）。
type LLMSnapshot struct {
	Node        string         `json:"node"`                      // 节点名（与前端 node.key 同词域）
	Phase       string         `json:"phase,omitempty"`           // 相位锚
	Op          string         `json:"op,omitempty"`              // 执行 op
	Kind          string         `json:"kind,omitempty"`              // judge|inner|service-context|service-session（展示徽标）
	At            string         `json:"at"`                          // 落账时刻 RFC3339Nano
	Prompt        string         `json:"prompt,omitempty"`            // system prompt（脱敏后，可截断）
	PromptHash    string         `json:"promptHash,omitempty"`        // 脱敏后全文 sha256
	PromptTrunc   bool           `json:"promptTruncated,omitempty"`   // true=展示段已截断
	User          string         `json:"user,omitempty"`              // user 段（脱敏后，可截断）
	UserHash      string         `json:"userHash,omitempty"`          // 脱敏后全文 sha256
	UserTrunc     bool           `json:"userTruncated,omitempty"`     // true=展示段已截断
	Response      string         `json:"response,omitempty"`          // #331 回复/对话正文（脱敏后，可截断）
	ResponseHash  string         `json:"responseHash,omitempty"`      // 脱敏后全文 sha256
	ResponseTrunc bool           `json:"responseTruncated,omitempty"` // true=展示段已截断
	ContextPack   map[string]any `json:"contextPack,omitempty"`       // #198 装配摘要（cacheKey/tags/chunks/degraded…）
	Refs        []string       `json:"refs,omitempty"`            // 本次引用锚（规则 ref + 检索命中锚）
	Model       string         `json:"model,omitempty"`           // 调用模型
	Provider    string         `json:"provider,omitempty"`        // Provider 账号锚
	Tokens      map[string]any `json:"tokens,omitempty"`          // token 用量（可得才写，缺席=不编造）
	// #354 metric 体系四族（随调用现采现存，旧代 run 字段缺席=读侧显式无记录）：
	Usage       *LLMUsage     `json:"usage,omitempty"`       // 族1：回执 token 三元组（node×op×model 下钻）
	ContextSize *ContextSize  `json:"contextSize,omitempty"` // 族3：预制上下文字节/估算 token/分块
	Relevance   *Relevance    `json:"relevance,omitempty"`   // 族4：注入块 0–100 分值分布
}

// secretBearerRe 无记名 token 词形（Bearer <token> / sk- / gh* 系列）——整串抹除。
var secretBearerRe = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{12,}`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`),
}

// secretKVRe 键值型凭据（key=value / key: value）——只抹值，保留键名供审计定位。
var secretKVRe = regexp.MustCompile(`(?i)((?:api[_-]?key|apikey|access[_-]?token|auth[_-]?token|secret|password|passwd|token)\s*[:=]\s*["']?)([A-Za-z0-9._~+/=-]{6,})`)

// RedactSecrets prompt 落账前脱敏（幂等：已抹词形再过一遍零翻转）。确定性零 LLM。
func RedactSecrets(s string) string {
	if s == "" {
		return s
	}
	for _, re := range secretBearerRe {
		s = re.ReplaceAllStringFunc(s, func(m string) string {
			if strings.HasPrefix(strings.ToLower(m), "bearer") {
				i := strings.IndexAny(m, " \t")
				if i >= 0 {
					return m[:i+1] + "[REDACTED]"
				}
			}
			return "[REDACTED]"
		})
	}
	return secretKVRe.ReplaceAllString(s, "${1}[REDACTED]")
}

// snapshotText 脱敏 → 全文 hash → 截断展示段（诚实展示：截断位标注，hash 对脱敏后全文）。
func snapshotText(raw string) (text, hash string, truncated bool) {
	clean := RedactSecrets(raw)
	sum := sha256.Sum256([]byte(clean))
	hash = hex.EncodeToString(sum[:])
	r := []rune(clean)
	if len(r) > LLMSnapshotPromptRunes {
		return string(r[:LLMSnapshotPromptRunes]), hash, true
	}
	return clean, hash, false
}

// NewLLMSnapshot 构造脱敏+截断后的快照（调用方只传原文，脱敏单点在本函数内）。
func NewLLMSnapshot(node, phase, op, kind, prompt, user, model, provider string, contextPack map[string]any, refs []string) LLMSnapshot {
	p, ph, pt := snapshotText(prompt)
	u, uh, ut := snapshotText(user)
	cleanRefs := make([]string, 0, len(refs))
	seen := map[string]bool{}
	for _, r := range refs {
		r = strings.TrimSpace(r)
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		cleanRefs = append(cleanRefs, r)
	}
	// #354 族3/4：装配包现算现存（nil=无装配包，读侧不编造大小与分值）。
	var csize *ContextSize
	var rel *Relevance
	if len(contextPack) > 0 {
		cs, rl := MetricsFromContextPack(contextPack)
		csize, rel = &cs, &rl
	}
	return LLMSnapshot{
		Node: node, Phase: phase, Op: op, Kind: kind,
		At:     time.Now().UTC().Format(time.RFC3339Nano),
		Prompt: p, PromptHash: ph, PromptTrunc: pt,
		User: u, UserHash: uh, UserTrunc: ut,
		ContextPack: contextPack, Refs: cleanRefs,
		Model: model, Provider: provider,
		ContextSize: csize, Relevance: rel,
	}
}

// WithResponse 为快照附加回复/会话正文（#331：与 prompt/user 同单点脱敏+sha256+截断；
// 空串=零翻转不填 hash，避免空回复冒充已记录）。
func (s LLMSnapshot) WithResponse(raw string) LLMSnapshot {
	if strings.TrimSpace(raw) == "" {
		return s
	}
	r, rh, rt := snapshotText(raw)
	s.Response, s.ResponseHash, s.ResponseTrunc = r, rh, rt
	return s
}

// LLMSnapshotSink run 投影的 LLM 快照落账口（可选能力——*RunLog 实现；
// 写侧经接口断言注入，nil/typed-nil 缺席=零翻转）。
type LLMSnapshotSink interface {
	AttachLLMSnapshot(run int64, snap LLMSnapshot) bool
}

// AttachLLMSnapshot 把一次 LLM 快照落到 run（按 run 序号命中环内行，就地 append 并写穿透；
// 尾向保留最近 LLMSnapshotCap 条。未命中/环已挤出=false——缺口可见，不冒充已记录）。
func (r *RunLog) AttachLLMSnapshot(run int64, snap LLMSnapshot) bool {
	if r == nil || snap.Node == "" {
		return false
	}
	r.mu.Lock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		if r.ring[i].Run != run {
			continue
		}
		rows := append(append([]LLMSnapshot{}, r.ring[i].LLMSnapshots...), snap)
		if len(rows) > LLMSnapshotCap {
			rows = rows[len(rows)-LLMSnapshotCap:]
		}
		r.ring[i].LLMSnapshots = rows
		row := runToRow(r.ring[i])
		r.mu.Unlock()
		if r.opts.Store != nil {
			persistAppend("run LLM 快照回填", r.opts.Store.AppendRun(row))
		}
		return true
	}
	r.mu.Unlock()
	return false
}
