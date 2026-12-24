// Package repository 文档库存储：v1 git 后端（串行写队列模拟事务）。
// 设计依据：core_system/concepts/core.md 可行性、instance 仓 runtime/ops-log.md 双写。
package repository

import "context"

// Object 文档面对象的最小表示（完整 meta 见 core_system/architecture.md §5）。
type Object struct {
	CreateOnly      bool `json:"-" yaml:"-"` // write precondition, including unversioned factory objects
	Kind            string
	Name            string
	Scope           string
	ResourceVersion int64  // 乐观锁（core_system/concepts/revision.md）
	Content         []byte // yaml/md 原文
}

// Repository 存储接口（后端可换：git 布局 / sqlite docs DB——权威=部署所择后端，
// layout.md §2「路径=scope」的 git 布局降级为导入导出格式）。
// 对象键 = (kind, scope, name)：scope 四层物化为目录前缀（git 后端）或键列（sqlite 后端），
// 同名对象可并存于不同 scope（如 Workflow 的 global 与系统两栖，scheme.yaml storage 交替模板），
// 故 scope 必须入键；scope="" 仅用于 List 的跨 scope 枚举。
type Repository interface {
	Get(ctx context.Context, kind, scope, name string) (*Object, error)
	List(ctx context.Context, kind, scope string) ([]*Object, error)
	// Write 串行队列内执行：乐观锁校验 + 权威入库 + ops DB 双写。
	// 返回 (resourceVersion, action, error)：action ∈ create|update|noop
	// （noop=幂等重入零提交零事件；apply 管线据 action 决定 SystemChannel 是否必发，concepts/apply.md rule 1）。
	Write(ctx context.Context, o *Object, fieldManager, reasonRef string) (int64, string, error)
	// Watch 变更通知（git 后端=轮询 diff 模拟；sqlite 后端=进程内写直通知——单权威在库
	// 无外部进程可改库）。
	Watch(ctx context.Context) (<-chan string, error)
	// Close 关停后端（写队列排空后退出；幂等）。
	Close() error
}

// ObjectDeleter 对象删除能力接口（可选能力——实现方才挂 DELETE /v1/objects 面；
// sqlite docs DB 后端实现：删除=现行行移除 + doc_history 终态行留账 + ops apply_log
// "deleted" 行。git 后端未实现前删除面显式缺席（501）——不静默降级。
// expectRV>0=乐观锁期望（不符=ConflictError）；返回被删的 resourceVersion。
// bug 生命周期（workflow.md §9a）的「修复后删临时 BugDoc」即走此面——删除也是账面动作。）
type ObjectDeleter interface {
	Delete(kind, scope, name string, expectRV int64, fieldManager, reasonRef string) (int64, error)
}
