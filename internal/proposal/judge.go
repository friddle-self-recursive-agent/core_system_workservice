// judge.go —— BUG-006/R-CTX-7 内容类 Proposal 的独立审核闸与查重合并（2026-11-29 批次4 #44）。
//
// 病灶：第三段执行会话自总结直接 Apply（无制衡）。本文件把「查重（Relevance≥85 合并）→
// 另一独立审核 Agent 判决 → 判决文档留痕 → 才允许 Apply」做成可单测的机械闸：
//   - Dedup：复用 contextidx.Relevance 全局 0–100 基元（不新造公式）；
//   - JudgeVerdict：判决文档（DocumentDiff 形态，与 approvaldiff 自动审批判决同构），
//     强制 judge≠executor（自总结驳回）、内容哈希一致（防旧判决套新稿）、证据 ref+hash 必带；
//   - JudgeGate：判决文档从 VerdictStore 读取（装配层注入，nil=拒绝一切——fail closed）；
//     通过行落 approval_log（JudgedBy=agent:<id> / FieldManager=proposal:judge）。
//
// 写路径红线：本包不自己入库改 Proposal——只产/验判决与合并结果，写动作仍走 apply.Engine
// 的三步闸门（Watcher.handleLanding 的闸位在 Apply 之前， Executor 自总结通不过）。
package proposal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// DefaultDedupThreshold 查重合并门槛（context.md ContextPolicy.proposalGate.dedupRelevanceThreshold=85）。
const DefaultDedupThreshold = 85.0

// FieldManagerJudge / ReasonPrefixJudge 判决留痕形态（approval_log 独立账）。
const (
	FieldManagerJudge      = "proposal:judge"
	ReasonPrefixJudge      = "proposal-judge:"
	VerdictDecisionApprove = "approve"
	VerdictDecisionReject  = "reject"
	DefaultVerdictMaxAge   = 24 * time.Hour
)

// GateError 闸拒绝原因（Code 稳定，调用面按码审计/展示，不靠匹配人话）。
type GateError struct {
	Code    string
	Message string
}

func (e *GateError) Error() string { return e.Code + ": " + e.Message }

func gateErr(code, msg string) error { return &GateError{Code: code, Message: msg} }

// —— 查重（Relevance ≥ 85 合并，不重复建单）——

// DedupCandidate 查重输入（Proposal 摘要的虚文档形态——与 context.find 同口径）。
type DedupCandidate struct {
	Key     string
	Title   string
	Summary string
	Impact  string
	Tags    []string // "tagType:tag" / "tag"
	Scope   string
}

// Doc 复用全局相关性基元（零新公式；关键词切分同 contextidx.Tokenize 口径）。
func (c DedupCandidate) Doc() *contextidx.Doc {
	tags := make([]contextidx.Tag, 0, len(c.Tags))
	for _, raw := range c.Tags {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if typ, tag, ok := strings.Cut(raw, ":"); ok && typ != "" && tag != "" {
			tags = append(tags, contextidx.Tag{TagType: typ, Tag: tag})
		} else {
			tags = append(tags, contextidx.Tag{Tag: raw})
		}
	}
	text := c.Title + " " + c.Summary + " " + c.Impact
	return &contextidx.Doc{
		Title: c.Title, Scope: c.Scope, Tags: tags,
		Keywords: contextidx.Tokenize(text),
	}
}

// DedupMatch 查重命中结果（命中=合并补充到 ExistingKey，不重复提单）。
type DedupMatch struct {
	ExistingKey string  `json:"existingKey"`
	Relevance   float64 `json:"relevance"` // 一位小数（0–100）
	Merge       bool    `json:"merge"`
}

// CheckDedup 草稿 × 在册 Proposal 查重（同 Key 跳过；最高分命中 ≥85 才合并）。
// threshold<=0=缺省 85；越界值夹取 [0,100]（不静默接受 101=全合并）。
func CheckDedup(draft DedupCandidate, existing []DedupCandidate, threshold float64) (DedupMatch, bool) {
	if threshold <= 0 {
		threshold = DefaultDedupThreshold
	}
	if threshold > 100 {
		threshold = 100
	}
	best := DedupMatch{}
	for _, e := range existing {
		if e.Key == draft.Key || e.Key == "" {
			continue
		}
		score, _ := contextidx.Relevance(draft.Doc(), e.Doc())
		if score >= threshold && score > best.Relevance {
			best = DedupMatch{ExistingKey: e.Key, Relevance: contextidx.Round1(score), Merge: true}
		}
	}
	return best, best.Merge
}

// nodeMap yaml 映射取键（DocumentNode 拆包；缺席/非映射= nil）。
func nodeMap(n *yaml.Node, key string) *yaml.Node {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// MergeDedupProposal 查重命中后的机械合并：把 incoming.spec.acceptance 的新条目补进
// existing（yaml.Node 级操作——保留未识别字段/注释，不重排、不改 status）。
// 无可补条目=ok=false（幂等，不制造噪声写）。合并结果仍需过独立审核闸才 Apply。
func MergeDedupProposal(existing, incoming []byte) ([]byte, bool) {
	var ex, in yaml.Node
	errEx, errIn := yaml.Unmarshal(existing, &ex), yaml.Unmarshal(incoming, &in)
	if errEx != nil || errIn != nil {
		return nil, false
	}
	exAcc, inAcc := nodeMap(nodeMap(&ex, "spec"), "acceptance"), nodeMap(nodeMap(&in, "spec"), "acceptance")
	if exAcc == nil || exAcc.Kind != yaml.SequenceNode || inAcc == nil || inAcc.Kind != yaml.SequenceNode {
		return nil, false
	}
	seen := map[string]struct{}{}
	for _, it := range exAcc.Content {
		if it.Kind == yaml.ScalarNode {
			seen[strings.TrimSpace(it.Value)] = struct{}{}
		}
	}
	added := false
	for _, it := range inAcc.Content {
		if it.Kind != yaml.ScalarNode {
			continue
		}
		v := strings.TrimSpace(it.Value)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		exAcc.Content = append(exAcc.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: v})
		added = true
	}
	if !added {
		return nil, false
	}
	out, err := yaml.Marshal(&ex)
	if err != nil {
		return nil, false
	}
	return out, true
}

// —— 独立审核 Agent 判决文档 ——

// JudgeEvidence 判决证据（ref+hash 强制对——context.md §6 规则 10）。
type JudgeEvidence struct {
	Ref  string `yaml:"ref" json:"ref"`
	Hash string `yaml:"hash" json:"hash"`
}

// JudgeDedup 判决携带的查重/合并信息（命中时必填目标键与 Relevance）。
type JudgeDedup struct {
	MergedInto string  `yaml:"mergedInto,omitempty" json:"mergedInto,omitempty"`
	Relevance  float64 `yaml:"relevance,omitempty" json:"relevance,omitempty"`
}

// JudgeVerdict 独立审核判决（判决文档的语义投影；字段全必填才过闸）。
type JudgeVerdict struct {
	Target      string          `json:"target"`      // Proposal/kind/scope/name
	Executor    string          `json:"executor"`    // 起草/执行会话身份（被审方）
	Judge       string          `json:"judge"`       // 独立审核 Agent / 人审身份（必须 ≠ Executor）
	Decision    string          `json:"decision"`    // approve|reject
	ContentHash string          `json:"contentHash"` // 被审 Proposal 正文 sha256（防旧判决套新稿）
	Reason      string          `json:"reason"`
	Evidence    []JudgeEvidence `json:"evidence"`
	Dedup       JudgeDedup      `json:"dedup,omitempty"`
	At          time.Time       `json:"at"`
}

// verdictSpec / verdictDoc 判决文档形态（kind=DocumentDiff——与 approvaldiff 自动审批判决同构）。
type verdictSpec struct {
	Target      string          `yaml:"target"`
	Executor    string          `yaml:"executor"`
	Judge       string          `yaml:"judge"`
	Decision    string          `yaml:"decision"`
	ContentHash string          `yaml:"contentHash"`
	Reason      string          `yaml:"reason"`
	Evidence    []JudgeEvidence `yaml:"evidence"`
	Dedup       JudgeDedup      `yaml:"dedup,omitempty"`
	At          string          `yaml:"at"`
	Verdict     string          `yaml:"verdict"`
}

type verdictDoc struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name   string            `yaml:"name"`
		Scope  string            `yaml:"scope"`
		Labels map[string]string `yaml:"labels,omitempty"`
	} `yaml:"metadata"`
	Spec verdictSpec `yaml:"spec"`
}

// ContentHashOf 被审正文哈希（sha256:<hex>——判决与 Proposal 内容强绑定）。
func ContentHashOf(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// VerdictDocName 判决文档名（同名幂等：同一 Proposal 的判决文档唯一）。
func VerdictDocName(target string) string {
	safe := strings.NewReplacer("/", "-", " ", "-", ":", "-").Replace(target)
	if len(safe) > 80 {
		safe = safe[:80]
	}
	return "proposal-judge-" + safe
}

// RenderVerdictDoc 判决文档留痕（DocumentDiff 形态，可持久化为对象/审计附件）。
func RenderVerdictDoc(v JudgeVerdict) ([]byte, error) {
	if strings.TrimSpace(v.Target) == "" {
		return nil, errors.New("judge: 判决缺 target")
	}
	var d verdictDoc
	d.APIVersion, d.Kind = "core/v1", schemelib.KindDocumentDiff
	d.Metadata.Name = VerdictDocName(v.Target)
	d.Metadata.Scope = "global"
	d.Metadata.Labels = map[string]string{"core/origin": "proposal-judge"}
	d.Spec = verdictSpec{
		Target: v.Target, Executor: v.Executor, Judge: v.Judge, Decision: v.Decision,
		ContentHash: v.ContentHash, Reason: v.Reason, Evidence: v.Evidence, Dedup: v.Dedup,
		At: v.At.UTC().Format(time.RFC3339),
		Verdict: strings.TrimSpace("判决=" + v.Decision + " 审核方=" + v.Judge + " 被审方=" + v.Executor +
			"\n依据=" + v.Reason),
	}
	return yaml.Marshal(&d)
}

// ParseVerdictDoc 判决文档解析（严格：kind/target/decision/judge/contentHash/at 必填；
// 畸形=ok=false，闸按「无判决」fail closed，不猜测）。
func ParseVerdictDoc(content []byte) (JudgeVerdict, bool) {
	var d verdictDoc
	if err := yaml.Unmarshal(content, &d); err != nil || d.Kind != schemelib.KindDocumentDiff {
		return JudgeVerdict{}, false
	}
	s := d.Spec
	if strings.TrimSpace(s.Target) == "" || strings.TrimSpace(s.Judge) == "" ||
		strings.TrimSpace(s.ContentHash) == "" || strings.TrimSpace(s.Reason) == "" ||
		(s.Decision != VerdictDecisionApprove && s.Decision != VerdictDecisionReject) {
		return JudgeVerdict{}, false
	}
	at, err := time.Parse(time.RFC3339, s.At)
	if err != nil {
		return JudgeVerdict{}, false
	}
	return JudgeVerdict{
		Target: s.Target, Executor: s.Executor, Judge: s.Judge, Decision: s.Decision,
		ContentHash: s.ContentHash, Reason: s.Reason, Evidence: s.Evidence, Dedup: s.Dedup, At: at,
	}, true
}

// CheckJudgeGate 判决闸核心机械判定（err=nil 才允许 Apply）：
//  1. 目标/被审会话一致；2. decision=approve；3. judge 独立身份（agent:/human: 前缀，≠ executor）；
//  4. 正文哈希一致（防判决套错稿）；5. 证据 ref+hash 齐全；6. 判决时效（缺省 24h，maxAge<=0=不查时效）。
//
// executor 为空=fail closed（无法证明「另一会话」——自总结正是从这条缝溜进来的）。
func CheckJudgeGate(v JudgeVerdict, proposalKey string, content []byte, executor string, now time.Time, maxAge time.Duration) error {
	if v.Target != proposalKey {
		return gateErr("target-mismatch", "判决对象与被审 Proposal 不一致")
	}
	if v.Decision != VerdictDecisionApprove {
		return gateErr("not-approved", "判决未通过（decision="+v.Decision+"）")
	}
	j, ex := strings.TrimSpace(v.Judge), strings.TrimSpace(executor)
	if ex == "" || strings.TrimSpace(v.Executor) != ex {
		return gateErr("executor-mismatch", "被审会话身份缺失或与判决不一致（执行会话自总结不得直通 Apply）")
	}
	if j == "" || (!strings.HasPrefix(j, opslog.AgentJudgePrefix) && !strings.HasPrefix(j, "human:")) {
		return gateErr("judge-not-independent", "审核方必须是独立 agent:/human: 身份")
	}
	if j == ex {
		return gateErr("self-judged", "审核方=执行会话（自总结驳回）")
	}
	if v.ContentHash != ContentHashOf(content) {
		return gateErr("hash-mismatch", "判决绑定的正文哈希与当前 Proposal 不一致（旧判决不得套新稿）")
	}
	if len(v.Evidence) == 0 {
		return gateErr("no-evidence", "判决缺 ref+hash 证据（context.md §6 规则 10）")
	}
	for _, e := range v.Evidence {
		if strings.TrimSpace(e.Ref) == "" || strings.TrimSpace(e.Hash) == "" {
			return gateErr("no-evidence", "判决证据缺 ref 或 hash")
		}
	}
	if maxAge > 0 {
		age := now.Sub(v.At)
		if age > maxAge || age < -5*time.Minute {
			return gateErr("stale-verdict", "判决过期或时间倒挂（age="+age.String()+"）")
		}
	}
	return nil
}

// VerdictStore 判决文档读取口面（装配层注入：仓库对象/审计附件均可；nil=闸不配置）。
type VerdictStore interface {
	Verdict(ctx context.Context, proposalKey string) ([]byte, bool)
}

// MemoryVerdictStore 进程内判决文档仓（headless/单测载体；可丢弃——判决权威在入库文档）。
type MemoryVerdictStore struct {
	mu   sync.RWMutex
	docs map[string][]byte
}

func NewMemoryVerdictStore() *MemoryVerdictStore {
	return &MemoryVerdictStore{docs: map[string][]byte{}}
}

func (s *MemoryVerdictStore) Put(proposalKey string, doc []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.docs[proposalKey] = append([]byte(nil), doc...)
}

func (s *MemoryVerdictStore) Verdict(_ context.Context, proposalKey string) ([]byte, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	doc, ok := s.docs[proposalKey]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), doc...), true
}

// JudgeGate 独立审核闸（Watcher 注入；Store 缺席=fail closed）。
type JudgeGate struct {
	Store     VerdictStore
	Approvals ApprovalLogger
	MaxAge    time.Duration // <=0=DefaultVerdictMaxAge；负数=不查时效（仅测试/离线工具）
	Now       func() time.Time
	Logf      func(string, ...any)
}

// Authorize 一次 Apply 前的判决校验：取判决文档→验独立身份/正文哈希/证据→落判定账。
// 任何失败都返回 error（调用方必须拒绝 Apply——绝不「告警后放行」）。
func (g *JudgeGate) Authorize(ctx context.Context, proposalKey string, content []byte, executor string) error {
	if g == nil || g.Store == nil {
		return gateErr("gate-unconfigured", "独立审核闸未配置（拒绝内容类 Proposal 直通 Apply）")
	}
	doc, ok := g.Store.Verdict(ctx, proposalKey)
	if !ok {
		return gateErr("missing-verdict", "无独立审核判决文档")
	}
	v, ok := ParseVerdictDoc(doc)
	if !ok {
		return gateErr("malformed-verdict", "判决文档不可解析")
	}
	now := time.Now
	if g.Now != nil {
		now = g.Now
	}
	maxAge := g.MaxAge
	if maxAge == 0 {
		maxAge = DefaultVerdictMaxAge
	} else if maxAge < 0 {
		maxAge = 0
	}
	if err := CheckJudgeGate(v, proposalKey, content, executor, now(), maxAge); err != nil {
		return err
	}
	// 判决留痕（approval_log 独立账；入库失败不改判定——账面非权威，与 auto-approve 同口径）。
	if g.Approvals != nil {
		row := opslog.ApprovalLog{
			Ts: now(), ApprovalID: ReasonPrefixJudge + proposalKey, Obj: proposalKey,
			Decision: opslog.DecisionGranted, JudgedBy: v.Judge, FieldManager: FieldManagerJudge,
			ReasonRef: v.ContentHash + " evidence=" + fmt.Sprint(len(v.Evidence)),
		}
		if err := g.Approvals.AppendApproval(row); err != nil && g.Logf != nil {
			g.Logf("proposal judge: approval_log 入库失败（非权威，判定不受影响）: %v", err)
		}
	}
	return nil
}

// IsGateError 判定是否闸拒绝（调用面据此区分业务失败与闸拒绝）。
func IsGateError(err error) bool {
	var ge *GateError
	return errors.As(err, &ge)
}
