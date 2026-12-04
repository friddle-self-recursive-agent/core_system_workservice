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
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessiontools"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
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
		// ——同仓记忆优先注入（上限 10），跨仓噪声不占注入位（Resource 词形=<repo>/<path>）。
		a.mem = func(involved string) []contextidx.MemoryItem {
			rows, err := mf.LastSessionWritebacks(context.Background(), 20)
			if err != nil || len(rows) == 0 {
				return nil
			}
			repoName := repoKeyOfInvolved(involved)
			out := make([]contextidx.MemoryItem, 0, 10)
			for _, r := range rows {
				if repoName != "" && !strings.HasPrefix(r.Resource, repoName+"/") && r.Resource != repoName {
					continue
				}
				out = append(out, contextidx.MemoryItem{
					At: r.At, Resource: r.Resource, Subject: r.Subject,
					Tags: r.TagsAdded, Note: r.Note,
					FilesTouched: r.FilesTouched, Verdict: r.Verdict, Lessons: r.Lessons,
				})
				if len(out) >= 10 {
					break
				}
			}
			return out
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

// repoKeyOfInvolved involved 词形 → repo 键（Repository/<scope>/<repo>[#n] → <repo>；
// scope=global/builtin 两词域都认——与 service 桥 repoNameOfRef 同构取末段；
// #217 改动账聚合键——与 SessionWriteback.RepoOf 同词域）。非 Repository 词形=空。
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

// deriveDocTypes ③ docType 判别：文本中出现已知 kind/docType 词形即纳入（词表=scheme kind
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

// Pack 一次装配 → payload 词形（nil=装配缺席零翻转）。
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
	p := contextidx.Assemble(a.ix, tags, docTypes, mems, 8)
	if p == nil {
		return nil
	}
	// ⑥ 扩展维度：全局工具目录 / Provider index / ConnectorOps index / 设计文档 ref
	tools := globalToolsIndex()
	providers := a.ix.AnchorsByKind("Provider", 10)
	connectors := a.ix.AnchorsByKind("ConnectorOps", 10)
	design := a.ix.AnchorsByKind("Doc", 10)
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
		b.WriteString("【设计文档 ref】")
		for i, c := range design {
			if i > 0 {
				b.WriteString(" - ")
			}
			b.WriteString(c.Kind + "/" + c.Name)
		}
		b.WriteString("\n")
	}
	// #261 global skill 注入段（只含启用技能；disable 后下一次 ContextPack 立刻不可见）。
	// T-ENG-01 Provider.promptTemplates（provider.md §1）：在册 Provider 声明了命中用例键
	// （system）的模板 → 优先注入模板正文，legacy skills 注入段让位（未命中=legacy 兜底）。
	if a.ptmpl != nil {
		if tmpl, hit := providerTemplateForKeys(a.ptmpl, providers, "system"); hit {
			b.WriteString("【Provider promptTemplates（system）】\n")
			b.WriteString(tmpl)
			b.WriteString("\n")
		} else if a.skills != nil {
			if sec := skillsPromptSection(a.skills(), 2000); sec != "" {
				b.WriteString("【global skills（已启用）】\n")
				b.WriteString(sec)
			}
		}
	} else if a.skills != nil {
		if sec := skillsPromptSection(a.skills(), 2000); sec != "" {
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
		if lessons := repository.AggregateLessonsByRepo(rows)[repoName]; len(lessons) > 0 {
			b.WriteString("【仓级 lessons（跨 issue 复用·去重上限 10）】\n")
			for _, l := range lessons {
				b.WriteString("- " + l + "\n")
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

// globalToolsIndex ⑥ 全局工具目录词形（sessiontools 单一真相源；"名：描述"行）。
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
