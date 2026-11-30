// design_index.go —— #200 索引扩源装配桥：docrepo.Set（设计文档读面）→ contextidx.DesignSource。
//
// --design-repo 此前只喂 /v1/design-docs 读面，RAG 索引只枚举文档库运行时对象——
// rule_eng.md R-ENG-7「≤800 行」因此检索不到。本桥把注册仓的 rule/**、concepts/**、
// systems/**/docs/** markdown 作为 kind=Doc、scope=design/<repo> 并入 contextidx.Index，
// 装配器 Rules 段与关键词检索即可命中（全量在 main.go 装配期，增量走 DocApplied 事件）。
package main

import (
	"fmt"
	"os"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
)

// designIndexSource docrepo.Set 的 contextidx.DesignSource 适配（窄口、零反向依赖）。
type designIndexSource struct{ set *docrepo.Set }

// List 清单投影（白名单路径过滤在 contextidx.BuildDesignDocs 侧同口径执行）。
func (a designIndexSource) List() ([]contextidx.DesignFile, error) {
	files, err := a.set.List()
	if err != nil {
		return nil, err
	}
	out := make([]contextidx.DesignFile, 0, len(files))
	for _, f := range files {
		out = append(out, contextidx.DesignFile{Repo: f.Repo, Path: f.Path})
	}
	return out, nil
}

// Read HEAD 权威正文（与 /v1/design-docs 同一读面，零缓存零第二副本）。
func (a designIndexSource) Read(repo, path string) ([]byte, error) {
	d, err := a.set.Read(repo, path)
	if err != nil {
		return nil, err
	}
	return d.Content, nil
}

// attachDesignIndex 装配期把 design-repo markdown 并入上下文索引（#200 索引扩源）。
// 全量构建失败=读面降级不崩（不编造条目）；DocApplied 增量由 contextidx.Start 事件跟随路承担。
func attachDesignIndex(ix *contextidx.Index, set *docrepo.Set) {
	if ix == nil || set == nil {
		return
	}
	src := designIndexSource{set: set}
	ix.BindDesignSource(src)
	if err := ix.BuildDesignDocs(src); err != nil {
		fmt.Fprintf(os.Stderr, "cored: 设计文档索引扩源构建失败（读面降级不崩）: %v\n", err)
		return
	}
	fmt.Fprintf(os.Stderr, "cored: 设计文档索引扩源=on(%d 份 design/<repo> Doc——rule/**|concepts/**|systems/**/docs/** 进 RAG 索引；装配器 Rules 段/关键词检索可见；DocApplied 增量同步）\n",
		ix.DesignLen())
}
