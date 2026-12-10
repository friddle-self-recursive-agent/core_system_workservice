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
		if at := strings.Index(rest, ":"); at > 0 {
			// #462：只有词形合法的仓内相对 .md 路径才能当目标文档（进草稿 name）。
			// 课题标题常含 "/"（如「go 不在 PATH（/usr/local/go/bin/go）」）却非 .md——
			// 旧判据仅看 "/" 或 ".md" 后缀放它进 name，apply 必被 docrepo 白名单拒绝。
			if candidate := strings.TrimSpace(rest[:at]); docrepo.ValidateDocPath(candidate) == nil {
				target = candidate
				s = strings.TrimSpace(rest[at+1:])
			} else {
				s = rest // 词形不合=整段退为条款正文（标题进 H1/summary，绝不进 name）
			}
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

// RenderProposalSummary 提案 → 五段人读审批文案（#351）：①结论一句话 ②改什么
// ③为什么（触发源用人类词形，不出现 core/trigger-* 裸键）④证据（主证据≤3 句，
// 机器细节收进技术附注并明示可忽略）⑤待你操作（批准/驳回/改后批准）。结构化
// metadata（core/trigger-run/event/issue）仍随 apply 落侧车 labels，正文与 metadata 分离。
// #364：每段【标签】独立成行、段间 \n\n（空行）——消费面 pre-line 渲染即一眼分段。
func RenderProposalSummary(sup Supplement) string {
	target := strings.TrimSpace(sup.TargetDoc)
	if target == "" {
		target = DefaultTargetDoc
	}
	// 段集统一收进切片再 Join("\n\n")：不靠逐行 WriteString 拼 \n，杜绝「段间无空行/
	// 直接连排成一行」回归（#364 审批中心实拍一坨的根因面之一）。
	segs := []string{
		"【结论】提议批准一份规则文档补全：把 judge 归纳出的规则缺口补进 " + target +
			"；合入后该 lesson 从记忆面降权，不再每拍重学。",
		"【改什么】" + target + "：追加一条补充条款（仅文档，无代码改动）。",
	}
	if why := humanWhy(sup.Provenance); why != "" {
		segs = append(segs, "【为什么】"+why)
	}
	main, rest := splitEvidence(strings.TrimSpace(sup.Clause))
	segs = append(segs, "【证据】"+main)
	var note []string
	if p := sup.Provenance.String(); p != "" {
		note = append(note, "触发源 metadata："+p)
	}
	if rest != "" {
		note = append(note, "条款原文全文："+rest)
	}
	if len(note) > 0 {
		segs = append(segs, "【技术附注】（可忽略，机器留痕）"+strings.Join(note, "；"))
	}
	segs = append(segs, "【待你操作】请在审批中心选择：批准 / 驳回 / 改后批准。")
	return strings.Join(segs, "\n\n")
}

// humanWhy 触发源 → 人类词形一句话（#351：不出现裸 label 键/event id——event 属机器
// 细节留附注）。issue 词形 Repository/<repo>#N →「因修复 issue #N 的复盘暴露规则缺口」；
// run 序号 →（run N）尾注。两者全空=诚实缺席零段（不编造触发源）。
func humanWhy(p docrepo.Provenance) string {
	issue := strings.TrimSpace(p.TriggerIssue)
	run := strings.TrimSpace(p.TriggerRun)
	if issue == "" && run == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("因修复 ")
	if at := strings.LastIndex(issue, "#"); issue != "" && at >= 0 && at < len(issue)-1 {
		b.WriteString("issue " + issue[at:])
	} else if issue != "" {
		b.WriteString("issue " + issue)
	} else {
		b.WriteString("本轮改动")
	}
	b.WriteString(" 的复盘暴露出规则缺口")
	if run != "" {
		b.WriteString("（run " + run + "）")
	}
	b.WriteString("。")
	return b.String()
}

// splitEvidence 条款正文 →（主证据一句话，余文）。「；/;/。」分段取首段；首段再按
// 「+」链分段、主证据只取前 3 段（≤3 句口径），溢出与余文进技术附注——不在人读正文
// 堆机器 kv（#351）。
func splitEvidence(clause string) (string, string) {
	clause = strings.TrimSpace(strings.ReplaceAll(clause, "验收证据=", "验证证据："))
	if clause == "" {
		return "judge 归纳的规则缺口条款（全文见技术附注）。", ""
	}
	first, rest := clause, ""
	if i := strings.IndexAny(clause, "；;。"); i >= 0 {
		first, rest = clause[:i], strings.TrimSpace(clause[i+1:])
	}
	segs := strings.Split(first, "+")
	if len(segs) <= 3 {
		return strings.TrimRight(first, "；;。") + "。", rest
	}
	main := strings.TrimRight(strings.Join(segs[:3], "+"), "；;。") + "（其余证据见技术附注）。"
	overflow := strings.Join(segs[3:], "+")
	if rest != "" {
		overflow = overflow + "；" + rest
	}
	return main, overflow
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
	// #462 提案前预检 docrepo 白名单（生成端自检——坏提案不进审批流）：
	// 路径词形不合（标题误落 name / 越权路径 / 非 .md）直接 defer——不产草稿，
	// lesson 留记忆面待正确声明，审批中心不再收必败草稿（apply 400/403 而非 500 脱敏）。
	if err := docrepo.ValidateDocPath(target); err != nil {
		s.logf("lessongap: %q 路径词形不合（%v）——不产提案（defer，标题留在记忆面）", target, err)
		return false, nil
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
	d := &draft.Draft{
		Kind: docrepo.DraftKind, Scope: s.Repo, Name: target,
		Content: []byte(content),
		FieldManager: "lessongap:proposal",
		ReasonRef: "rule-gap:" + LessonKey(sup.Lesson),
		// #351：五段人读审批文案（结论/改什么/为什么/证据/待你操作）；触发源
		// metadata 留机器可读字段（附注段+apply labels），不挤进人读正文。
		Summary: RenderProposalSummary(sup),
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
