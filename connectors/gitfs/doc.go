// Package gitfs 文档轨 git 操作：builtin-connector 默认 ops 的只读实现（probe/status）。
// 设计依据：core_system/systems/builtin/connector/goal.md A1（探活常绿）、
// core_system/concepts/connector.md 规则 12（本包随引擎编译的 builtin 驱动）。
// 写操作（commit/push/checkout/restore）不在本包——走人审+Apply 链；只读面不越界。
package gitfs
