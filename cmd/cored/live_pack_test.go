package main

import (
	"context"
	"os"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// TestLiveAssemblerPack 活体装配诊断（env CORE_DIAG_LIVE=1 才跑）：
// 用真实索引+文档库跑 agentctx.Pack 六维（#198 上下文生效直接证据）。
func TestLiveAssemblerPack(t *testing.T) {
	if os.Getenv("CORE_DIAG_LIVE") != "1" {
		t.Skip("非活体诊断模式")
	}
	sch, err := scheme.LoadFile("/home/friddle/Project/self-recursive-agent/core_design/core/scheme.yaml")
	if err != nil {
		t.Fatalf("scheme 载入失败: %v", err)
	}
	repo, err := repository.OpenSQLite("/home/friddle/core-ops/core-system-docs.db", sch, &repository.Options{}, "")
	if err != nil {
		t.Fatalf("文档库打开失败: %v", err)
	}
	defer repo.Close()
	ix := contextidx.New(repo, func() []string {
		kinds := sch.ListKinds()
		out := make([]string, 0, len(kinds))
		for _, k := range kinds {
			out = append(out, k.Name)
		}
		return out
	})
	if err := ix.Build(context.Background()); err != nil {
		t.Fatalf("索引构建失败: %v", err)
	}
	t.Logf("索引对象: %d", ix.Len())
	a := newAgentCtxAssembler(ix, repo, nil)
	if a == nil {
		t.Fatalf("装配器 nil")
	}
	pack := a.Pack("Repository/global/core_system_workservice#191", "gh. #/events 三改：tab 过滤 event_type/scope/level + 排序 + 事件详情展示触发了哪些 workflow——前端 UI 布局修改")
	if pack == nil {
		t.Fatalf("Pack nil")
	}
	if degraded, _ := pack["degraded"].(bool); degraded {
		t.Fatalf("装配降级——上下文未生效: %+v", pack)
	}
	t.Logf("cacheKey=%s tags=%v docTypes=%v", pack["cacheKey"], pack["tags"], pack["docTypes"])
	t.Logf("chunks=%d concepts=%d rules=%d memories=%d tools=%d providers=%d connectors=%d designDocs=%d",
		len(toSlice(pack["chunks"])), len(toSlice(pack["concepts"])), len(toSlice(pack["rules"])),
		len(toSlice(pack["memories"])), len(toSlice(pack["tools"])), len(toSlice(pack["providers"])),
		len(toSlice(pack["connectors"])), len(toSlice(pack["designDocs"])))
	prompt, _ := pack["prompt"].(string)
	if len(prompt) < 100 {
		t.Fatalf("注入段过短: %q", prompt[:min(len(prompt), 100)])
	}
	t.Logf("prompt 前 500 字:\n%s", prompt[:min(len(prompt), 500)])
}

func toSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
