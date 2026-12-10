// ctx37_pack_test.go —— issue #37 第一段装配器机械判据（真索引 → degraded=false、
// prefix 逐字稳定、差量 Tag 侦察、预算裁剪、第三段 partial 候选可见）。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type ctx37FakeSrc struct{ objs []*repository.Object }

func (s *ctx37FakeSrc) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	for _, o := range s.objs {
		if o.Kind == kind && o.Scope == scope && o.Name == name {
			return o, nil
		}
	}
	return nil, context.Canceled
}
func (s *ctx37FakeSrc) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	out := []*repository.Object{}
	for _, o := range s.objs {
		if (kind == "" || o.Kind == kind) && (scope == "" || o.Scope == scope) {
			out = append(out, o)
		}
	}
	return out, nil
}

func ctx37TestIndex(t *testing.T) *contextidx.Index {
	t.Helper()
	src := &ctx37FakeSrc{objs: []*repository.Object{
		{Kind: "Rule", Scope: "core_system", Name: "ctx-rule", ResourceVersion: 11, Content: []byte(
			"---\ntitle: 上下文装配规则\nimportance: 95\ndigest: 按 Tag 分片缓存与三段式会话装配\ntags:\n  - {tag: cache, tag_type: mech}\n  - {tag: context, tag_type: domain}\n---\n正文")},
		{Kind: "Doc", Scope: "core_system", Name: "session-doc", ResourceVersion: 7, Content: []byte(
			"---\ntitle: 会话三段式\nimportance: 90\ndigest: 背景装配任务执行整理复盘\ntags:\n  - {tag: console, tag_type: domain}\n  - {tag: context, tag_type: domain}\n---\n正文")},
		{Kind: "ServiceDesc", Scope: "core_system", Name: "core", ResourceVersion: 3, Content: []byte(
			"---\ntitle: core 服务货架\nimportance: 80\ndigest: 查询 service 能力接口与运行状态\ntags:\n  - {tag: cache, tag_type: mech}\n---\n正文")},
	}}
	ix := contextidx.New(src, func() []string { return []string{"Rule", "Doc", "ServiceDesc"} })
	if err := ix.Build(context.Background()); err != nil {
		t.Fatalf("索引构建失败: %v", err)
	}
	return ix
}

func TestCtx37AssembleRealPack(t *testing.T) {
	ix := ctx37TestIndex(t)
	pack, err := ctx37Assemble(ix, "s-real", "上下文装配", []string{"mech:cache", "domain:context"}, 30000)
	if err != nil {
		t.Fatalf("真实装配失败: %v", err)
	}
	if pack.Degraded || pack.APIVersion != "context.core/v1" || pack.Kind != "ContextPack" {
		t.Fatalf("装配包词形错误: %+v", pack)
	}
	if pack.Revision != 1 || pack.SessionID != "s-real" {
		t.Fatalf("revision/session 错误: rev=%d sid=%s", pack.Revision, pack.SessionID)
	}
	if len(pack.BaseCommands) == 0 {
		t.Fatal("基础命令三路注入缺席")
	}
	for _, c := range pack.BaseCommands {
		if c.Kind != "read" {
			t.Fatalf("chat 档混入执行 op: %s/%s", c.Name, c.Kind)
		}
	}
	if pack.Index.Count != 3 || len(pack.Index.Docs) == 0 {
		t.Fatalf("global Index 投影缺席: %+v", pack.Index)
	}
	if len(pack.Shards) != 2 || len(pack.DeltaSearched) != 2 {
		t.Fatalf("TagCtxShard 差量装配不符: shards=%d delta=%v hit=%v", len(pack.Shards), pack.DeltaSearched, pack.ShardsHit)
	}
	if len(pack.Chunks) == 0 {
		t.Fatal("chunks 零命中")
	}
	for _, c := range pack.Chunks {
		if c.Ref == "" || c.Hash == "" || c.Score <= 0 {
			t.Fatalf("chunk 溯源字段缺失: %+v", c)
		}
	}
	if pack.Tokens > pack.TakeBudget {
		t.Fatalf("超 takeBudget: %d > %d", pack.Tokens, pack.TakeBudget)
	}
}

func TestCtx37PrefixStableAcrossTurns(t *testing.T) {
	ix := ctx37TestIndex(t)
	// 用唯一 session 避免与其他测试共享全局装配态。
	sid := "s-prefix-stable"
	_ = ctx37StateOf(sid, true)
	p1, err := ctx37Assemble(ix, sid, "缓存", []string{"mech:cache"}, 30000)
	if err != nil {
		t.Fatal(err)
	}
	before := p1.Prefix
	if !strings.Contains(before, "【背景·基础命令") || !strings.Contains(before, "【背景·global Index 顶层") {
		t.Fatalf("prefix 三路注入不完整: %q", before)
	}
	// 行为规则必须随会话 prefix 下发（req-ask-answer-ref-conflict-gate：不能只靠代码硬编码）。
	if !strings.Contains(before, "回答≠直接落库") || !strings.Contains(before, "R-SESSION-1") {
		t.Fatalf("prefix 缺回答 ref 冲突判定提示词: %q", before)
	}
	// bug 处置文档先行必须随会话 prefix 下发（#448，R-DOC-12：chat 各模式同一顺序）。
	if !strings.Contains(before, "R-DOC-12") || !strings.Contains(before, "先文档、后代码") {
		t.Fatalf("prefix 缺 bug 处置文档先行提示词: %q", before)
	}
	// 同参重复 GET 幂等（revision 不被读面推着走）。
	p1Again, err := ctx37Assemble(ix, sid, "缓存", []string{"mech:cache"}, 30000)
	if err != nil || p1Again.Revision != p1.Revision {
		t.Fatalf("同参重复装配应幂等: rev=%d→%d err=%v", p1.Revision, p1Again.Revision, err)
	}
	p2, err := ctx37Assemble(ix, sid, "缓存命中怎样复用", []string{"mech:cache"}, 30000)
	if err != nil {
		t.Fatal(err)
	}
	if p2.Prefix != before || p2.PrefixRevision != p1.PrefixRevision {
		t.Fatalf("prefix 跨轮漂移: rev %d→%d prefix=%q", p1.PrefixRevision, p2.PrefixRevision, p2.Prefix)
	}
	if p2.Revision != p1.Revision+1 || !strings.Contains(p2.Delta, "无新增差量") {
		t.Fatalf("revision/增量段错误: rev=%d delta=%q", p2.Revision, p2.Delta)
	}
	if len(p2.DeltaSearched) != 0 || len(p2.ShardsHit) != 1 {
		t.Fatalf("第二轮应命中缓存分片且零差量: hit=%v delta=%v", p2.ShardsHit, p2.DeltaSearched)
	}
	// 新 Tag 才触发差量侦察（第二段 JIT 增量语义）。
	p3, err := ctx37Assemble(ix, sid, "再看会话上下文", []string{"mech:cache", "domain:context"}, 30000)
	if err != nil {
		t.Fatal(err)
	}
	if p3.Prefix != before || len(p3.DeltaSearched) != 1 || p3.DeltaSearched[0] != "domain:context" {
		t.Fatalf("新 Tag 差量不符: prefixStable=%v delta=%v", p3.Prefix == before, p3.DeltaSearched)
	}
}

func TestCtx37DeriveTagsAndNoIndex(t *testing.T) {
	ix := ctx37TestIndex(t)
	pack, err := ctx37Assemble(ix, "s-derived", "会话 三段式 缓存", nil, 30000)
	if err != nil {
		t.Fatal(err)
	}
	if pack.TagSigSource != "derived" || len(pack.TagSig) == 0 {
		t.Fatalf("tag 派生失败: source=%s tags=%v", pack.TagSigSource, pack.TagSig)
	}
	if _, err := ctx37Assemble(nil, "s-no-index", "x", nil, 30000); err == nil {
		t.Fatal("索引缺席应显式失败，绝不产 degraded 假包")
	}
}

func TestCtx37RecapCandidate(t *testing.T) {
	body := `{"sessionId":"s-recap","summary":"本轮确定 cache 分片复用有效","attrs":[{"path":"context.md","tag":"cache"}],"trigger":"chat-close"}`
	w := httptest.NewRecorder()
	ctx37RecapWriteHandler(w, httptest.NewRequest(http.MethodPost, "/ctx37/recap", bytes.NewBufferString(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("回整候选落账失败: %d %s", w.Code, w.Body.String())
	}
	var row ctx37Recap
	if err := json.Unmarshal(w.Body.Bytes(), &row); err != nil || row.Applied || row.SessionID != "s-recap" {
		t.Fatalf("候选词形错误: %+v err=%v", row, err)
	}
	w2 := httptest.NewRecorder()
	ctx37RecapReadHandler(w2, httptest.NewRequest(http.MethodGet, "/ctx37/recap?session=s-recap", nil))
	if w2.Code != http.StatusOK || !strings.Contains(w2.Body.String(), "cache") {
		t.Fatalf("候选回读失败: %d %s", w2.Code, w2.Body.String())
	}
}

func TestCtx37PackHandler503WithoutIndex(t *testing.T) {
	ctx37IndexForTest = func() *contextidx.Index { return nil }
	t.Cleanup(func() { ctx37IndexForTest = nil })
	w := httptest.NewRecorder()
	ctx37PackHandler(w, httptest.NewRequest(http.MethodGet, "/ctx37/pack?session=s-x", nil))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "degraded") {
		t.Fatalf("索引缺席应 503+degraded: %d %s", w.Code, w.Body.String())
	}
}
