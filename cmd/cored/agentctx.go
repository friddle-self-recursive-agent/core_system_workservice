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
)

// agentCtxAssembler 装配器 glue（ix 可 nil=降级；mem 可 nil=无记忆账）。
type agentCtxAssembler struct {
	ix  *contextidx.Index
	mem func() []contextidx.MemoryItem
}

// memoryFetcher 记忆召回源接口（SQLiteRepo 的 session_writeback 读侧；git 后端缺席=无记忆）。
type memoryFetcher interface {
	LastSessionWritebacks(ctx context.Context, n int) ([]repository.SessionWriteback, error)
}

// newAgentCtxAssembler 构建装配 glue（repo 需实现 memoryFetcher 才有记忆召回——git 后端诚实降级）。
func newAgentCtxAssembler(ix *contextidx.Index, repo repository.Repository) *agentCtxAssembler {
	a := &agentCtxAssembler{ix: ix}
	if mf, ok := repo.(memoryFetcher); ok && mf != nil {
		a.mem = func() []contextidx.MemoryItem {
			rows, err := mf.LastSessionWritebacks(context.Background(), 5)
			if err != nil || len(rows) == 0 {
				return nil
			}
			out := make([]contextidx.MemoryItem, 0, len(rows))
			for _, r := range rows {
				out = append(out, contextidx.MemoryItem{
					At: r.At, Resource: r.Resource, Subject: r.Subject,
					Tags: r.TagsAdded, Note: r.Note,
				})
			}
			return out
		}
	}
	return a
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
func (a *agentCtxAssembler) Pack(involved, contextText string) map[string]any {
	if a == nil || a.ix == nil {
		return nil
	}
	text := strings.TrimSpace(involved) + " " + strings.TrimSpace(fmt.Sprint(contextText))
	tags := contextidx.DeriveTags(text)
	docTypes := deriveDocTypes(text)
	var mems []contextidx.MemoryItem
	if a.mem != nil {
		mems = a.mem()
	}
	p := contextidx.Assemble(a.ix, tags, docTypes, mems, 8)
	if p == nil {
		return nil
	}
	return map[string]any{
		"cacheKey": p.CacheKey,
		"tags":     p.Tags,
		"docTypes": p.DocTypes,
		"chunks":   p.Chunks,
		"concepts": p.Concepts,
		"rules":    p.Rules,
		"memories": p.Memories,
		"prompt":   p.Prompt,
		"degraded": p.Degraded,
	}
}
