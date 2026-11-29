// w7rv_apply.go —— issue #104 的 apiserver 装配侧接线助手（不改既有写路径函数）。
//
// cored 装配层构造 apply.Engine 时直接把 repo 交给引擎，出厂 rv=0 对象因此落进
// 「rv=0 盲写拒绝 / rv=1 冲突」的空隙。本助手在引擎构造后挂上 repository 层的
// rv 准入包装，使 POST /v1/apply（及所有程序化 Apply）共用同一条准入修正：
// rv=0 + 库内 rv=0（出厂未版本化对象）放行一次 0→1；rv>0 与已版本化盲写语义不变。
//
// 本 agent 的文件互斥表不含 cmd/cored/main.go，故只提供接线入口，不擅自改装配文件。
// 主 agent 在 engine := &apply.Engine{...} 之后加一行即可：
//
//	apiserver.RVAdmitApplyEngine(engine)
package apiserver

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// RVAdmitApplyEngine 幂等挂接 rv 准入包装；engine 或 Repo 缺席时零操作（防御面）。
// 重复调用不会叠加包装（NewRVAdmissionRepo 自身幂等）。
func RVAdmitApplyEngine(engine *apply.Engine) {
	if engine == nil || engine.Repo == nil {
		return
	}
	engine.Repo = repository.NewRVAdmissionRepo(engine.Repo)
}
