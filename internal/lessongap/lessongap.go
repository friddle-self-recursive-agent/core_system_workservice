// Package lessongap —— #335 缺口 1：judge 产出的 lessons 分类与 rule-gap 文档补全提案。
//
// 病灶：judge 的 lessons[] 只落 SessionLog 记忆面，同一课每拍重学、规则文档永远滞后。
// 本包把「分类 → rule-gap 生成文档补全 diff 稿 → 走既有 DocApplied apply 通路 → 合入后
// 记忆降权」做成可单测的机械解释面：
//   - Classify/Split：显式词形前缀（rule-gap:/task-lesson:）优先，缺省关键词启发兜底；
//   - ProposalFor：rule-gap → 目标文档（默认 rule_ctx.md）的补充条款 + provenance 三元组；
//   - RenderSupplement：现正文 + 新条款 → 追加稿（已含=幂等 noop）；
//   - Sink：写动作不硬编码在判定面——注入 DraftWriter（草稿→apply 由 assembly 按 designAck
//     策略收口），nil=零翻转；这是「代码只做解释器、写路径仍是 apply.Engine 唯一」的落点。
package lessongap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
)

// Kind lessons 分类闭合集（词形权威；与 scheme/rule_ctx.md 分类段同源）。
type Kind string

const (
	TaskLesson Kind = "task-lesson" // 任务域经验——进记忆面复用
	RuleGap    Kind = "rule-gap"    // 规则/设计文档缺口——触发文档补全提案
)

const (
	prefixRuleGap = "rule-gap:"
	prefixTask    = "task-lesson:"
	// DefaultTargetDoc rule-gap 首批落点（#328 空锚 lessons → core_design rule/rule_ctx.md）。
	DefaultTargetDoc = "rule/rule_ctx.md"
)

// ruleGapHints 显式前缀缺席时的启发词（命中任一即 rule-gap——保守词表，任务陈述不含这些
// 规范性词）。词形单源：判定与提示词规则同源，新增词在此一处维护。
var ruleGapHints = []string{
	"rule-gap", "rule_ctx", "R-CTX", "违宪", "规则", "装配", "锚", "不得", "禁止",
	"必须", "不应", "零提交", "blocked", "缺口", "应触发", "自造验证条件",
}

// Classify 一条 lesson → Kind。显式前缀优先（judge 声明式分类），否则关键词启发兜底。
func Classify(lesson string) Kind {
	s := strings.TrimSpace(lesson)
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, prefixRuleGap) {
		return RuleGap
	}
	if strings.HasPrefix(lower, prefixTask) {
		return TaskLesson
	}
	for _, h := range ruleGapHints {
		if strings.Contains(strings.ToLower(s), strings.ToLower(h)) {
			return RuleGap
		}
	}
	return TaskLesson
}

// Split lessons → (task, ruleGaps)。空行剔除、原序保持。
func Split(lessons []string) (task, gaps []string) {
	for _, l := range lessons {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if Classify(l) == RuleGap {
			gaps = append(gaps, l)
		} else {
			task = append(task, l)
		}
	}
	return task, gaps
}

// StripPrefix 去掉分类前缀（提案条款正文用；无前缀原样返回）。
func StripPrefix(lesson string) string {
	s := strings.TrimSpace(lesson)
	if len(s) >= len(prefixRuleGap) && strings.EqualFold(s[:len(prefixRuleGap)], prefixRuleGap) {
		return strings.TrimSpace(s[len(prefixRuleGap):])
	}
	if len(s) >= len(prefixTask) && strings.EqualFold(s[:len(prefixTask)], prefixTask) {
		return strings.TrimSpace(s[len(prefixTask):])
	}
	return s
}

// Supplement 一条文档补全提案（rule-gap → 目标文档补充条款 + 触发源）。
type Supplement struct {
	TargetDoc  string             // 目标设计文档（仓内路径；默认 rule_ctx.md）
	Clause     string             // 补充条款正文（去前缀的 lesson）
	Lesson     string             // 原 lesson（降权对账主键）
	Provenance docrepo.Provenance // 触发源三元组（自动随 apply 携带）
}

// ProposalFor rule-gap lesson → 文档补全提案。目标文档默认 rule_ctx.md（可通过前缀
// `rule-gap@<doc>:` 声明别的落点，如 `rule-gap@rule_ctx.md:`）。
func ProposalFor(lesson string, prov docrepo.Provenance) Supplement {
	s := strings.TrimSpace(lesson)
	target := DefaultTargetDoc
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, prefixRuleGap) || strings.HasPrefix(lower, "rule-gap@") {
		rest := s[len(prefixRuleGap):] // "rule-gap@doc:" 与 "rule-gap:" 同长前缀段
		if strings.HasPrefix(strings.ToLower(s), "rule-gap@") {
			rest = s[len("rule-gap@"):]
		}
		if at := strings.Index(rest, ":"); at > 0 && (strings.Contains(rest[:at], "/") || strings.HasSuffix(rest[:at], ".md")) {
			target = strings.TrimSpace(rest[:at])
			s = strings.TrimSpace(rest[at+1:])
		} else {
			s = rest
		}
	}
	return Supplement{TargetDoc: target, Clause: StripPrefix(s), Lesson: lesson, Provenance: prov}
}

// RenderSupplement 现正文 + 提案 → 补全稿（条款已含=noop，零重复写）。条款以显式
// provenance 注释头承载「因何而补」，正文是规则文档可直接合入的 markdown 段落。
func RenderSupplement(existing string, sup Supplement) (string, bool) {
	clause := strings.TrimSpace(sup.Clause)
	if clause == "" || strings.Contains(existing, clause) {
		return existing, false
	}
	prov := strings.TrimSpace(sup.Provenance.String())
	header := "<!-- doc-supplement: rule-gap"
	if prov != "" {
		header += " · " + prov
	}
	header += " -->"
	block := "\n\n" + header + "\n\n### 补充条款（rule-gap 自动提案）\n\n- " + clause + "\n"
	return strings.TrimRight(existing, "\n") + block, true
}

// LessonKey lesson → 稳定对账键（降权面去重；内容哈希，非人类可读串）。
func LessonKey(lesson string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(lesson)))
	return hex.EncodeToString(sum[:])[:16]
}

// ProposalSink rule-gap 提案写面（注入；nil=no-op）。applied=true 表示文档补全已合入，
// 调用面据此把该 lesson 从记忆面降权；false=仅产稿待审（不降权，留记忆面复用）。
type ProposalSink interface {
	Propose(ctx context.Context, sup Supplement) (applied bool, err error)
}

// DocReader 目标文档现正文读取（docrepo.Set.Read 满足）。
type DocReader interface {
	Read(repo, path string) (*docrepo.Doc, error)
}

// DraftWriter 草稿落缓存（draft.Store.Put 满足）。
type DraftWriter interface {
	Put(d *draft.Draft) error
}

// DraftProposalSink 具体提案面：读目标文档现正文 → 渲染补全稿 → 落草稿（草稿→apply 由
// assembly 按 designAck 策略收口；本面不自己 apply，零第二写路径）。写失败只返回错误，
// 调用面注记不翻转续行（记忆面附带动作的非闸门语义）。
type DraftProposalSink struct {
	Repo   string
	Docs   DocReader
	Drafts DraftWriter
	Logf   func(string, ...any)
}

func (s *DraftProposalSink) logf(f string, a ...any) {
	if s.Logf != nil {
		s.Logf(f, a...)
	}
}

// Propose 实现 ProposalSink：产出草稿（待 designAck apply）。applied=false——降权留给
// 真正合入事件面（DocApplied provenance 匹配后调用 DownweightLessons）。
func (s *DraftProposalSink) Propose(_ context.Context, sup Supplement) (bool, error) {
	if s == nil || s.Docs == nil || s.Drafts == nil {
		return false, fmt.Errorf("lessongap: 提案面未装配（Docs/Drafts 缺席）——诚实不产稿")
	}
	target := strings.TrimSpace(sup.TargetDoc)
	if target == "" {
		target = DefaultTargetDoc
	}
	existing := ""
	if d, err := s.Docs.Read(s.Repo, target); err == nil {
		existing = d.ContentStr
	}
	clause := strings.TrimSpace(sup.Clause)
	if clause == "" {
		return false, nil
	}
	content, changed := RenderSupplement(existing, sup)
	if !changed {
		// 目标文档已承载该条款（先前提案已合入）——幂等不重复产稿，返回 applied=true
		// 通知调用面直接对该 lesson 做记忆降权（规则已承载，不用每拍重学）。
		s.logf("lessongap: %s 已含该条款（已合入，不重复产稿并降权）", target)
		return true, nil
	}
	prov := sup.Provenance.String()
	d := &draft.Draft{
		Kind: docrepo.DraftKind, Scope: s.Repo, Name: target,
		Content: []byte(content),
		FieldManager: "lessongap:proposal",
		ReasonRef: "rule-gap:" + LessonKey(sup.Lesson),
		Summary: "judge rule-gap 文档补全提案：" + StripPrefix(sup.Lesson) +
			"（触发源 " + prov + "；合入后该 lesson 降权）",
		Anchor: "rule-gap:" + LessonKey(sup.Lesson),
	}
	if err := s.Drafts.Put(d); err != nil {
		return false, fmt.Errorf("lessongap: 草稿落缓存失败（%s）: %w", target, err)
	}
	s.logf("lessongap: %s 补全稿已产（rule-gap %s，待 designAck apply）", target, LessonKey(sup.Lesson))
	return false, nil // 待 apply，不降权
}

// DownweightLessons 记忆面降权：已合入文档的 rule-gap lesson 从 lessons[] 移除（规则已
// 承载，不用每拍重学）。mergedKeys=已合入文档的提案 LessonKey 集；纯函数不改入参。
func DownweightLessons(lessons []string, mergedKeys map[string]bool) []string {
	if len(mergedKeys) == 0 {
		return lessons
	}
	out := make([]string, 0, len(lessons))
	for _, l := range lessons {
		if mergedKeys[LessonKey(l)] {
			continue
		}
		out = append(out, l)
	}
	return out
}

// TagRuleGap 为待合入的 rule-gap 补标前缀（已有 rule-gap: 或 rule-gap@ 前缀则保持原样，
// 避免叠出 "rule-gap:rule-gap:..." 污染记忆面）。
func TagRuleGap(lesson string) string {
	s := strings.TrimSpace(lesson)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, prefixRuleGap) || strings.HasPrefix(lower, "rule-gap@") {
		return s
	}
	return prefixRuleGap + s
}

// MergedLessonKeys 对账记忆中的 lessons[] 与当前目标规则文档：凡 Classify==RuleGap 且其
// 补充条款正文已落入目标文档的，返回 LessonKey→true（供 DownweightLessons 记忆降权——
// 文档即真相，合入后下一次装配立即降权，无需维护第二份状态表）。按目标文档路径缓存读结果。
func MergedLessonKeys(lessons []string, repo string, docs DocReader) map[string]bool {
	if docs == nil || strings.TrimSpace(repo) == "" || len(lessons) == 0 {
		return nil
	}
	cache := map[string]string{}
	var merged map[string]bool
	for _, l := range lessons {
		if Classify(l) != RuleGap {
			continue
		}
		sup := ProposalFor(l, docrepo.Provenance{})
		clause := strings.TrimSpace(sup.Clause)
		if clause == "" {
			continue
		}
		target := strings.TrimSpace(sup.TargetDoc)
		if target == "" {
			target = DefaultTargetDoc
		}
		body, seen := cache[target]
		if !seen {
			if d, err := docs.Read(repo, target); err == nil && d != nil {
				body = d.ContentStr
			}
			cache[target] = body
		}
		if body != "" && strings.Contains(body, clause) {
			if merged == nil {
				merged = map[string]bool{}
			}
			merged[LessonKey(l)] = true
		}
	}
	return merged
}
