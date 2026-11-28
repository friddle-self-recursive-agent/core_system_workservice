// brand.go —— Fio 品牌条款（#60 用户裁决 2026-11-29：Fio = friddle-self-recursive-agent
// 体系品牌名 + agent 对象标准名）。本包是 Go 侧品牌词唯一源——书面语首次全称
// 「Fio（friddle-self-recursive-agent）」，后文 Fio；品牌词不翻译。
//
// 对象命名规范：系统级 agent 对象可用 Fio 或 Fio-<role>（Fio-dev / Fio-loop）。
// 边界：技术标识（global/agents/core-headless 对象名、CoreConsoleWeb 全局、
// data-core-console 容器约定）不是品牌词——保留旧名兼容 run 留痕 / involved 引用与插件
// 契约，投影面双读，不在本包扩散改名。
package brand

const (
	// Name 品牌名（不翻译，UI/词典/文档同形）。
	Name = "Fio"
	// Full 书面语首次出现全称形。
	Full = "Fio（friddle-self-recursive-agent）"
	// Self 自我认知基座：内置 agent 被问及自身身份时按品牌名+全称回答（预插 system prompt 首行）。
	Self = "你是 Fio——friddle-self-recursive-agent 的系统 agent。被问及自身身份时，按品牌名+全称回答。"
)

// Role 命名族：role 空=标准名 Fio；非空=Fio-<role>（如 Fio-dev / Fio-loop）。
func Role(role string) string {
	if role == "" {
		return Name
	}
	return Name + "-" + role
}

// WithSelf 系统提示词预插品牌自我认知（首行），其余判据原文不动。
func WithSelf(sys string) string {
	return Self + "\n" + sys
}
