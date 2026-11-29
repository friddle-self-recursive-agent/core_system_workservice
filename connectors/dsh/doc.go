// Package dsh dsh 通用驱动：exec（命令白名单模板，默认人审）。
// 设计依据：core_system/concepts/connector.md 可行性（通用驱动太危险）。
// 契约归属（2026-11-27 用户裁定）：本包=builtin-connector 的 default-dsh-agent/v1 契约的 builtin 实现
// （systems/builtin/connector/interfaces/default-dsh-agent.yaml）——spawn-agent/exec 的
// permissionMode 是契约显式参数（缺省 danger-full-access、可覆写降档），不做隐式全权。
// 安全闸（2026-11-29 H6/A3）：精确 argv 白名单内才直 exec；白名单外=ApprovalNeeded
// 人审，不执行；每次调用（含被拒）先写 ops DB 审计，审计面缺席即 fail-closed。
package dsh
