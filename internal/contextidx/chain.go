// chain.go —— DocChain API 面（R-TYPE-4 / scheme v2.1 P1「链路先行」）：Index 侧的上游链
// 查询——定位声明该 kind 的 Scheme bundle（ChainRefs/BundleKinds 由 parse.go 入索引），
// 判定原语=scheme.DocChain（单一真相，零双实现）。本面零写路径：形态→文件系统映射根由
// 装配层注入（SetChainRoots——core://=core_system 仓根，self://=docsRoot）；根缺席=该形态
// 判不了（诚实降级不断裂不误报）。
package contextidx

import (
	"sort"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// SetChainRoots 装配链形态映射根（幂等覆盖；coreRepoRoot/docsRoot 空=该形态判不了）。
func (ix *Index) SetChainRoots(coreRepoRoot, docsRoot string) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.chainRoots = scheme.ChainRoots{CoreRepoRoot: coreRepoRoot, DocsRoot: docsRoot}
}

// bundleFor 定位声明 kind 的 bundle（声明了五指针的 Scheme 条目且 spec.kinds 含 kind；
// 多 bundle 声明同 kind=按键字典序取首个——确定性投影）。ok=false=无 bundle 声明该 kind。
func (ix *Index) bundleFor(kind string) (*Doc, bool) {
	ix.mu.RLock()
	var hits []*Doc
	for _, d := range ix.docs {
		if d.Kind != schemelib.KindScheme || len(d.ChainRefs) == 0 {
			continue
		}
		for _, k := range d.BundleKinds {
			if k == kind {
				hits = append(hits, d)
				break
			}
		}
	}
	ix.mu.RUnlock()
	if len(hits) == 0 {
		return nil, false
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Key() < hits[j].Key() })
	return hits[0], true
}

// DocChain(kind) ChainReport 上游链查询（R-TYPE-4 判据：任一指针声明了但查无对象=链断裂；
// 指针缺席≠断裂）。bundle 缺席=ok=false（该 kind 无 bundle 声明上游链——诚实缺席，不造空链）。
func (ix *Index) DocChain(kind string) (scheme.ChainReport, bool) {
	b, ok := ix.bundleFor(kind)
	if !ok {
		return scheme.ChainReport{}, false
	}
	ix.mu.RLock()
	roots := ix.chainRoots
	ix.mu.RUnlock()
	return scheme.DocChain(kind, b.Key(), b.ChainRefs, roots, nil), true
}
