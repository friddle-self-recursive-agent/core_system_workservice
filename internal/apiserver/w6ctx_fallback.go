// w6ctx_fallback.go —— 上下文读面「装配缺口」兜底（issue #86，批次6/A）：
//
// cored 装配层在部分后端路径下会把带类型的 nil (*contextidx.Index) 注入读面
// （stores.go 上下文索引块判的是局部变量 store2，而 git 后端路径只赋 repo/st.store2；
// main.go 判的是回填后的 store2 → 注入 nil 索引）。修复前的表现是 nil 解引用 panic
// → 连接零响应 → #/tags 假空态。
//
// 本兜底不改变正常装配路径：注入面可用时直接沿用；只有注入面缺席/带类型 nil、
// 但已挂文档库（objects）与 scheme 时，才在注册期从权威对象源现场 Build 一次
// 只读索引（与 cored 启动构建同算法、零落库），让 #/tags 拿到真实标签而非空清单。
// 文档库也未装配时维持既有 503 防御面（不冒充空数据）。
package apiserver

import (
	"context"
	"log"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
)

// w6ctxFallbackBuildTimeout 兜底构建超时（读侧全量枚举上限；超时=放弃兜底维持 503，
// 不让首屏被慢装配拖死）。
const w6ctxFallbackBuildTimeout = 20 * time.Second

// w6ctxBuildFallback 从已装配的权威对象源 + scheme kind 清单构建一次只读索引。
// objects 或 scheme 缺席=返回 nil（上层维持 503 诚实降级）。
func w6ctxBuildFallback(d *deps) contextIdxFace {
	if d == nil || d.objects == nil || d.sch == nil {
		return nil
	}
	registered := d.sch.ListKinds()
	names := make([]string, 0, len(registered))
	for _, k := range registered {
		names = append(names, k.Name)
	}
	if len(names) == 0 {
		return nil
	}
	ix := contextidx.New(d.objects, func() []string { return names })
	ctx, cancel := context.WithTimeout(context.Background(), w6ctxFallbackBuildTimeout)
	defer cancel()
	if err := ix.Build(ctx); err != nil {
		log.Printf("apiserver: 上下文读面兜底索引构建失败（维持 503 防御面）: %v", err)
		return nil
	}
	return ix
}

// w6ctxResolveFace 选定实际服务的读面：注入可用→原样沿用；缺席/带类型 nil→
// 尝试权威对象源兜底（文档库未装配则 nil=503）。
func w6ctxResolveFace(d *deps) contextIdxFace {
	if d != nil && w6ctxFaceUsable(d.o.contextIdx) {
		return d.o.contextIdx
	}
	return w6ctxBuildFallback(d)
}
