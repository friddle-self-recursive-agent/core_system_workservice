// agentctx.go —— #198 agent 上下文装配 glue（2026-11-30 用户令「每一次 agent 执行都用 RAG
// 做上下文缓存装配」）：spawn 桥派发前装配 ContextPack（面判别 tagSig→TopK 检索 + docType
// 概念 + 规则文档 + session 记忆召回），产物注入 payload["contextPack"]。
//
// 零翻转口径（同 SetSessionRegistrar 范式）：SetContextAssembler 注入 nil=既有行为面零翻转
// ——payload 不带 contextPack 键。诚实纪律：索引缺席/零命中=Degraded 显式标注，不编造。
package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lessongap"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessiontools"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// agentCtxAssembler 装配器 glue（ix 可 nil=降级；mem 可 nil=无记忆账）。
type agentCtxAssembler struct {
	ix     *contextidx.Index
	mem    func(involved string) []contextidx.MemoryItem
	sch    *scheme.Scheme                                      // 可 nil=阈值用包内缺省（scheme runtime.ctxPackCache 热读缺席）
	wbRows func(involved string) []repository.SessionWriteback // #217 改动账读源（可 nil=无改动账）
	// skills #261 global skill 注入源（只取启用行；nil=未接线/零技能=零注入段）。
	skills func() []skill.Entry
	// ptmpl Provider.promptTemplates 查询面（T-ENG-01 provider.md §1——可 nil=legacy 兜底）：
	// (provider, use-case key) → 模板正文；命中即优先于 legacy skills 注入段。
	ptmpl func(provider, key string) (string, bool)
	// #335 缺口 1 记忆降权对账面（可 nil=零翻转）：rule-gap 提案合入目标文档后，
	// 读目标文档核对已承载条款，自动从记忆注入面降权移除，避免每轮重学。
	lessonDocRepo string
	lessonDocs    lessongap.DocReader
	// memCfg 完全体记忆方案热读面（可 nil=basic 缺省 k=8）——MemoryScheme mode=full 时
	// maxDocs 驱动 Assemble TopK（2026-12-17 用户令「完全体记忆 scheme」）。
	memCfg func() sessionpolicy.Memory
}

// SetLessonDocReader #335 注入 rule-gap 合入对账读面（nil=零翻转）。
func (a *agentCtxAssembler) SetLessonDocReader(repo string, docs lessongap.DocReader) {
	if a == nil {
		return
	}
	a.lessonDocRepo = strings.TrimSpace(repo)
	a.lessonDocs = docs
}

// SetProviderTemplates 注入 Provider.promptTemplates 查询面（T-ENG-01——nil=legacy 兜底）。
func (a *agentCtxAssembler) SetProviderTemplates(f func(provider, key string) (string, bool)) {
	a.ptmpl = f
}

// memoryFetcher 记忆召回源接口（SQLiteRepo 的 session_writeback 读侧；git 后端缺席=无记忆）。
type memoryFetcher interface {
	LastSessionWritebacks(ctx context.Context, n int) ([]repository.SessionWriteback, error)
}

// newAgentCtxAssembler 构建装配 glue（repo 需实现 memoryFetcher 才有记忆召回——git 后端诚实降级）。
// sch 可 nil；在案时每装配热读 scheme runtime.ctxPackCache.relevanceThreshold（定时分析
// workflow 改 scheme/POST /v1/context/cache-tune 即生效——2026-12-01 用户裁决）。
func newAgentCtxAssembler(ix *contextidx.Index, repo repository.Repository, sch *scheme.Scheme) *agentCtxAssembler {
	a := &agentCtxAssembler{ix: ix, sch: sch}
	if mf, ok := repo.(memoryFetcher); ok && mf != nil {
		// #217（2026-12-01 用户令「读取记忆部分」修复）：账尾 20 读 + **按 involved 仓库过滤**
		// ——同仓记忆优先注入，跨仓噪声不占注入位（Resource 形态=<repo>/<path>）。
		// #334：单 run 记忆条数上限 10→5，且 lessons 跨行语义 collapse（同义只留首条+
		// repeat 计数可见）——meta 教训不再反复复读污染任务上下文。
		a.mem = func(involved string) []contextidx.MemoryItem {
			rows, err := mf.LastSessionWritebacks(context.Background(), 20)
			if err != nil || len(rows) == 0 {
				return nil
			}
			repoName := repoKeyOfInvolved(involved)
			if repoName == "" {
				return nil
			}
			out := make([]contextidx.MemoryItem, 0, 5)
			for _, r := range rows {
				if repoName != "" && !strings.HasPrefix(r.Resource, repoName+"/") && r.Resource != repoName {
					continue
				}
				lessons := r.Lessons
				if a.lessonDocs != nil && len(lessons) > 0 {
					lessons = lessongap.DownweightLessons(lessons, lessongap.MergedLessonKeys(lessons, a.lessonDocRepo, a.lessonDocs))
				}
				out = append(out, contextidx.MemoryItem{
					At: r.At, Resource: r.Resource, Subject: r.Subject,
					Tags: r.TagsAdded, Note: r.Note,
					FilesTouched: r.FilesTouched, Verdict: r.Verdict, Lessons: lessons,
				})
				if len(out) >= 5 {
					break
				}
			}
			return dedupMemoryLessons(out)
		}
	}
	// #217 改动账读源（同 memoryFetcher 面——账尾 50 读够 lessons 聚合与近 5 次改动账）。
	if mf, ok := repo.(memoryFetcher); ok && mf != nil {
		a.wbRows = func(involved string) []repository.SessionWriteback {
			rows, err := mf.LastSessionWritebacks(context.Background(), 50)
			if err != nil {
				return nil
			}
			return rows
		}
	}
	return a
}

// repoKeyOfInvolved involved 形态 → repo 键（Repository/<scope>/<repo>[#n] → <repo>；
// scope=global/builtin 两词域都认——与 service 桥 repoNameOfRef 同构取末段；
// #217 改动账聚合键——与 SessionWriteback.RepoOf 同词域）。非 Repository 形态=空。
func repoKeyOfInvolved(involved string) string {
	if involved == "" || !strings.HasPrefix(involved, "Repository/") {
		return ""
	}
	segs := strings.Split(involved, "/")
	if len(segs) < 3 || segs[len(segs)-1] == "" {
		return ""
	}
	tail := segs[len(segs)-1]
	if j := strings.Index(tail, "#"); j >= 0 {
		tail = tail[:j]
	}
	return strings.TrimSpace(tail)
}

// deriveDocTypes ③ docType 判别：文本中出现已知 kind/docType 形态即纳入（词表=scheme kind
// 与运行时文档族并集的子集——机读化留待 scheme docTypes 映射表，#198 验收后接线）。
func deriveDocTypes(text string) []string {
	t := " " + strings.ToLower(text) + " "
	var out []string
	for _, dt := range []string{
		"bugdoc", "plandoc", "impldoc", "verifydoc", "acceptancedoc", "workflowdesign",
		"workflow", "servicedesc", "connectorops", "provider", "concern", "interface",
		"goaldoc", "desc", "rule", "sessionlog", "driftreport",
	} {
		if strings.Contains(t, dt) {
			out = append(out, dt)
		}
	}
	return out
}

// SetMemCfg 完全体记忆方案热读面注入（nil=basic 缺省——零翻转）。
func (a *agentCtxAssembler) SetMemCfg(f func() sessionpolicy.Memory) {
	if a == nil {
		return
	}
	a.memCfg = f
}

// assembleK 装配 TopK：完全体方案 maxDocs（钳 1–50）；其余=既有 8。
func (a *agentCtxAssembler) assembleK() int {
	if a != nil && a.memCfg != nil {
		if m := a.memCfg(); m.Full() && m.MaxDocs > 0 {
			if m.MaxDocs > 50 {
				return 50
			}
			return m.MaxDocs
		}
	}
	return 8
}

// Pack 一次装配 → payload 形态（nil=装配缺席零翻转）。
// 六维（2026-11-30 用户令扩展）：①tagSig 检索 ②缓存 ③docType 概念 ④记忆召回
// ⑤规则文档 ⑥全局工具+Provider/ConnectorOps index+设计文档 ref（执行 agent 知道
// 有什么工具可用、哪些系统在册、设计文档在哪）。
func (a *agentCtxAssembler) Pack(involved, contextText string) map[string]any {
	if a == nil || a.ix == nil {
		return nil
	}
	// 阈值热读（每装配一拍——scheme runtime.ctxPackCache.relevanceThreshold；缺席=包内现值不动）
	if a.sch != nil {
		if rt, ok := a.sch.Spec.Runtime["ctxPackCache"].(map[string]any); ok {
			if v, ok := rt["relevanceThreshold"]; ok {
				if !contextidx.CacheTuned() {
					if f, ok := v.(float64); ok && f >= 0 && f <= 100 {
						contextidx.SetCacheThreshold(int(f))
					} else if i, ok := v.(int); ok && i >= 0 && i <= 100 {
						contextidx.SetCacheThreshold(i)
					}
				}
			}
		}
	}
	text := strings.TrimSpace(involved) + " " + strings.TrimSpace(fmt.Sprint(contextText))
	tags := contextidx.DeriveTags(text)
	docTypes := deriveDocTypes(text)
	var mems []contextidx.MemoryItem
	if a.mem != nil {
		mems = a.mem(involved)
	}
	p := contextidx.Assemble(a.ix, tags, docTypes, mems, a.assembleK())
	if p == nil {
		return nil
	}
	// ⑥ 扩展维度：全局工具目录 / Provider index / ConnectorOps index / 设计文档 ref
	tools := globalToolsIndex()
	providers := a.ix.AnchorsByKind(schemelib.KindProvider, 10)
	connectors := a.ix.AnchorsByKind(schemelib.KindConnectorOps, 10)
	// #334：设计文档 ref 不再全量倾倒（40+ 文件）——按任务词相关度 top-k（≤10），
	// 经 contextidx.Find 同一检索面；零相关=空段（诚实缺席，不编造相关度）。
	design := relevantDesignRefs(a.ix, text, tags, 10)
	// 注入段追加（缓存段=确定性拼装——cacheKey 不含这些维度，但它们随索引 version 变）
	var b strings.Builder
	b.WriteString(p.Prompt)
	if len(tools) > 0 {
		b.WriteString("【全局工具（只读检索面）】")
		for i, t := range tools {
			if i > 0 {
				b.WriteString(" - ")
			}
			b.WriteString(t)
		}
		b.WriteString("\n")
	}
	if len(providers) > 0 {
		b.WriteString("【Provider 在册】")
		for i, c := range providers {
			if i > 0 {
				b.WriteString(" - ")
			}
			b.WriteString(c.Name)
		}
		b.WriteString("\n")
	}
	if len(connectors) > 0 {
		b.WriteString("【ConnectorOps 在册】")
		for i, c := range connectors {
			if i > 0 {
				b.WriteString(" - ")
			}
			b.WriteString(c.Name)
		}
		b.WriteString("\n")
	}
	if len(design) > 0 {
		b.WriteString("【设计文档 ref（按任务词相关度 top-" + strconv.Itoa(len(design)) + "）】")
		for i, c := range design {
			if i > 0 {
				b.WriteString(" - ")
			}
			b.WriteString(c.Kind + "/" + c.Name)
			if c.Score > 0 {
				b.WriteString("（相关度" + fmt.Sprintf("%.0f", c.Score) + "）")
			}
		}
		b.WriteString("\n")
	}
	// #261 global skill 注入段（只含启用技能；disable 后下一次 ContextPack 立刻不可见）。
	// T-ENG-01 Provider.promptTemplates（provider.md §1）：在册 Provider 声明了命中用例键
	// （system）的模板 → 优先注入模板正文，legacy skills 注入段让位（未命中=legacy 兜底）。
	// #334：legacy 段按任务词过滤——相关技能全文（裁剪），不相关技能只留标题+一行适用说明。
	var skillRows []skill.Entry
	if a.skills != nil {
		skillRows = a.skills()
	}
	if a.ptmpl != nil {
		if tmpl, hit := providerTemplateForKeys(a.ptmpl, providers, "system"); hit {
			b.WriteString("【Provider promptTemplates（system）】\n")
			b.WriteString(tmpl)
			b.WriteString("\n")
		} else if skillRows != nil {
			if sec := skillsPromptFiltered(skillRows, 2000, text); sec != "" {
				b.WriteString("【global skills（已启用）】\n")
				b.WriteString(sec)
			}
		}
	} else if skillRows != nil {
		if sec := skillsPromptFiltered(skillRows, 2000, text); sec != "" {
			b.WriteString("【global skills（已启用）】\n")
			b.WriteString(sec)
		}
	}
	// #217 跨任务记忆升级段（改动账——下一任务直接从文件热点入手，跳过冷探索）：
	// 「上次本仓改动账」=同 repo 近 5 次 filesTouched 汇总（新→旧；频次即热点权重）+
	// 「仓级 lessons」=repo 键聚合去重上限 10。零账=零段（不编造不占注入宽）。
	if repoName := repoKeyOfInvolved(involved); repoName != "" && a.wbRows != nil {
		rows := a.wbRows(involved)
		var ledger []string
		seen := map[string]bool{}
		counted := 0
		for _, r := range rows {
			if r.RepoOf() != repoName {
				continue
			}
			if counted < 5 && len(r.FilesTouched) > 0 {
				counted++
				for _, f := range r.FilesTouched {
					if f != "" && !seen[f] {
						seen[f] = true
						ledger = append(ledger, f)
					}
				}
			}
		}
		if len(ledger) > 0 {
			b.WriteString("【上次本仓改动账（" + repoName + " 近 5 次会话 filesTouched——文件热点，冷探索跳过直达）】\n")
			for _, f := range ledger {
				b.WriteString("- " + f + "\n")
			}
		}
		lessonRows := rows
		if a.lessonDocs != nil {
			var all []string
			for _, r := range rows {
				if r.RepoOf() == repoName {
					all = append(all, r.Lessons...)
				}
			}
			if merged := lessongap.MergedLessonKeys(all, a.lessonDocRepo, a.lessonDocs); len(merged) > 0 {
				filtered := make([]repository.SessionWriteback, len(rows))
				for i, r := range rows {
					filtered[i] = r
					if r.RepoOf() == repoName && len(r.Lessons) > 0 {
						filtered[i].Lessons = lessongap.DownweightLessons(r.Lessons, merged)
					}
				}
				lessonRows = filtered
			}
		}
		if stats := repository.AggregateLessonStatsByRepo(lessonRows)[repoName]; len(stats) > 0 {
			var task, meta []string
			for _, s := range stats {
				line := s.Text
				if s.Repeat > 1 {
					line += "（repeat=" + strconv.Itoa(s.Repeat) + "）"
				}
				if s.Meta {
					meta = append(meta, line)
				} else {
					task = append(task, line)
				}
			}
			if len(task) > 0 {
				b.WriteString("【仓级 lessons（跨 issue 复用·语义去重·任务类）】\n")
				for _, l := range task {
					b.WriteString("- " + l + "\n")
				}
			}
			if len(meta) > 0 {
				b.WriteString("【仓级 lessons·meta（系统自身缺陷类，降权限额 3）】\n")
				for _, l := range meta {
					b.WriteString("- " + l + "\n")
				}
			}
		}
	}
	// #217 会话完成回写格式（机读）——执行会话按此在结论末尾逐行输出；cored 完成信号面
	// 从宿主会话日志解析（缺席时 git 分支 diff 兜底）落 session_writeback，下一次 spawn
	// 的 contextPack 即回放「上次本仓改动账」+ 仓级 lessons。
	b.WriteString("【会话完成回写（#217 结构账·机读，结论末尾逐行输出）】\n")
	b.WriteString("filesTouched: <本 issue 改到的仓内相对路径，逗号分隔；无改动留空>\n")
	b.WriteString("verdict: done|blocked\n")
	b.WriteString("lessons: <仓级教训，分号分隔；无则留空>\n")
	return map[string]any{
		"cacheKey":   p.CacheKey,
		"tags":       p.Tags,
		"docTypes":   p.DocTypes,
		"chunks":     p.Chunks,
		"concepts":   p.Concepts,
		"rules":      p.Rules,
		"memories":   p.Memories,
		"tools":      tools,
		"providers":  providers,
		"connectors": connectors,
		"designDocs": design,
		"skills":     activeSkills(a.skills),
		"prompt":     b.String(),
		"degraded":   p.Degraded,
	}
}

// globalToolsIndex ⑥ 全局工具目录形态（sessiontools 单一真相源；"名：描述"行）。
func globalToolsIndex() []string {
	rows := sessiontools.GlobalReadOnlyTools()
	out := make([]string, 0, len(rows))
	for _, t := range rows {
		out = append(out, t.Name+"："+t.Desc)
	}
	return out
}

// skillsPromptSection 技能注入段（只含启用且解析成功的技能；正文裁剪 maxBody 字）。
func skillsPromptSection(rows []skill.Entry, maxBody int) string {
	if maxBody <= 0 {
		maxBody = 2000
	}
	var b strings.Builder
	for _, e := range rows {
		if !e.Enabled || e.ParseError != "" {
			continue
		}
		body := strings.TrimSpace(e.Body)
		if r := []rune(body); len(r) > maxBody {
			body = string(r[:maxBody]) + "\n…（截断）"
		}
		b.WriteString("- " + e.Name)
		if e.Description != "" {
			b.WriteString("：" + e.Description)
		}
		if e.When != "" {
			b.WriteString("（适用：" + e.When + "）")
		}
		b.WriteString("\n" + body + "\n")
	}
	return b.String()
}

// activeSkills payload 投影（只回启用技能名，便于读面验证「停用即不注入」）。
func activeSkills(src func() []skill.Entry) []string {
	if src == nil {
		return nil
	}
	out := make([]string, 0, 8)
	for _, e := range src() {
		if e.Enabled && e.ParseError == "" {
			out = append(out, e.Name)
		}
	}
	return out
}

// —— #334 记忆插入面相关性过滤（三条正交口径：lesson 去重 / skill 标签 / doc ref top-k）——

// dedupMemoryLessons 跨记忆行 lesson 语义 collapse：同义只留首条 + repeat 计数可见，
// 后续重复行移除（同 lesson 重复注入=0）。原行顺序/verdict/filesTouched 不变。
func dedupMemoryLessons(mems []contextidx.MemoryItem) []contextidx.MemoryItem {
	type seenLesson struct {
		text               string
		itemIdx, lessonIdx int
		repeat             int
	}
	var holds []seenLesson
	for i := range mems {
		kept := make([]string, 0, len(mems[i].Lessons))
		for _, raw := range mems[i].Lessons {
			l := strings.TrimSpace(raw)
			if l == "" {
				continue
			}
			idx := -1
			for k := range holds {
				if holds[k].text == l || repository.SimilarLesson(holds[k].text, l) {
					idx = k
					break
				}
			}
			if idx >= 0 {
				holds[idx].repeat++
				continue
			}
			holds = append(holds, seenLesson{text: l, itemIdx: i, lessonIdx: len(kept), repeat: 1})
			kept = append(kept, l)
		}
		mems[i].Lessons = kept
	}
	for _, h := range holds {
		if h.repeat > 1 && h.lessonIdx < len(mems[h.itemIdx].Lessons) {
			mems[h.itemIdx].Lessons[h.lessonIdx] += "（repeat=" + strconv.Itoa(h.repeat) + "）"
		}
	}
	return mems
}

// relevantDesignRefs #334：设计文档 ref 按任务词相关度 top-k（contextidx.Find 同一检索面），
// 取代 AnchorsByKind 的字典序全量倾倒。零相关=空段（诚实缺席）。
func relevantDesignRefs(ix *contextidx.Index, query string, tags []string, k int) []contextidx.ChunkRef {
	if ix == nil || k <= 0 {
		return nil
	}
	qk := k * 3
	if qk > 50 {
		qk = 50
	}
	hits := ix.Find(contextidx.FindQuery{Q: query, Tags: tags, K: qk})
	out := make([]contextidx.ChunkRef, 0, k)
	seen := map[string]bool{}
	for _, h := range hits {
		if h.Doc.Kind != schemelib.KindDoc {
			continue
		}
		key := h.Doc.Key()
		if seen[key] {
			continue
		}
		seen[key] = true
		title := h.Doc.Title
		if title == h.Doc.Name {
			title = ""
		}
		out = append(out, contextidx.ChunkRef{Kind: h.Doc.Kind, Scope: h.Doc.Scope, Name: h.Doc.Name,
			Title: title, Score: h.Score, Why: h.Why})
		if len(out) >= k {
			break
		}
	}
	return out
}

// skillTopicGroups #334 任务/技能主题词表（scheme refTags 形态的最小通用映射：不硬编码技能名；
// 新增主题=加一行，不改装配代码分支）。
var skillTopicGroups = map[string][]string{
	"bugfix":       {"fix", "bug", "修复", "缺陷", "perf", "性能", "panic"},
	"design":       {"design", "设计", "方案", "评审", "scheme", "配置", "宪法", "红线"},
	"workflow":     {"workflow", "工作流", "相位", "迁移", "节点", "fanout"},
	"audit":        {"audit", "审计", "页面", "截图", "视觉", "vlm", "ux"},
	"install":      {"install", "安装", "接入", "凭据", "secret", "provider", "connector"},
	"troubleshoot": {"troubleshoot", "排查", "不通", "失败", "超时", "网络"},
	"feature":      {"feature", "feat", "新增", "实现", "开发"},
	"memory":       {"memory", "记忆", "lesson", "sessionlog"},
}

// topicSig 文本命中的主题组集合。
func topicSig(text string) map[string]bool {
	t := strings.ToLower(text)
	out := map[string]bool{}
	for group, words := range skillTopicGroups {
		for _, w := range words {
			if strings.Contains(t, w) {
				out[group] = true
				break
			}
		}
	}
	return out
}

// skillRelevant #334：规则类技能（名/适用/说明含 rules/规则/红线/违宪）恒全文——全局设计
// 红线不可裁；其余按主题组交集 + 显式 tags 与任务词相交判定。
func skillRelevant(e skill.Entry, sig map[string]bool, taskLower string) bool {
	blob := strings.ToLower(strings.Join([]string{e.Name, e.Description, e.When}, " "))
	if strings.Contains(blob, "rules") || strings.Contains(blob, "规则") ||
		strings.Contains(blob, "红线") || strings.Contains(blob, "违宪") {
		return true
	}
	ss := topicSig(blob)
	for g := range sig {
		if ss[g] {
			return true
		}
	}
	for _, tag := range e.Tags {
		t := strings.ToLower(strings.TrimSpace(tag))
		if t != "" && strings.Contains(taskLower, t) {
			return true
		}
	}
	return false
}

// skillsPromptFiltered #334：相关技能全文（裁剪 maxBody）；不相关技能只留「标题+一行适用
// 说明」——可检索但不占 token（bug 修复会话不再吞 design-a-system 等无关全文）。
func skillsPromptFiltered(rows []skill.Entry, maxBody int, taskText string) string {
	if maxBody <= 0 {
		maxBody = 2000
	}
	sig := topicSig(taskText)
	if len(sig) == 0 {
		// 零任务信号=无法判相关性：不擅自裁正文（诚实缺席，保持 legacy 全量注入）。
		return skillsPromptSection(rows, maxBody)
	}
	taskLower := strings.ToLower(taskText)
	var b strings.Builder
	for _, e := range rows {
		if !e.Enabled || e.ParseError != "" {
			continue
		}
		b.WriteString("- " + e.Name)
		if e.Description != "" {
			b.WriteString("：" + e.Description)
		}
		if e.When != "" {
			b.WriteString("（适用：" + e.When + "）")
		}
		b.WriteString("\n")
		if !skillRelevant(e, sig, taskLower) {
			continue
		}
		body := strings.TrimSpace(e.Body)
		if r := []rune(body); len(r) > maxBody {
			body = string(r[:maxBody]) + "\n…（截断）"
		}
		b.WriteString(body + "\n")
	}
	return b.String()
}
