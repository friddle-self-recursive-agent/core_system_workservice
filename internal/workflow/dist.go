package workflow

import "sort"

// 发行面级别词（单点声明——投影/安装器判据同源）。
const (
	DistBuiltinDefault  = "builtin-default"  // 标准版核心工作流
	DistBuiltinOptional = "builtin-optional" // 标准版模板，默认关闭（出 schema enabled=false）
	DistProject         = "project"          // 项目专用，标准输出剔除（经 fio_market 分发）
)

// distTiers 发行面分级表（#405 单点——新增模板/专用 workflow 只改本表）。
// 2026-12-17 用户裁定：内置=核心三件（simple-task 反馈/单次任务、builtin-devops-core 文档状态
// 监视触发开发、core-system-developer-loop 研发主干）+ 三件默认关模板（cored-bug-report 提交
var distTiers = map[string]string{
	"simple-task":                DistBuiltinDefault,
	"builtin-devops-core":        DistBuiltinDefault,
	"core-system-developer-loop": DistBuiltinDefault,
	"cored-self-update":          DistBuiltinOptional,
	"workflow-design-loop":       DistBuiltinOptional,
	"workflow-bug-autofix":       DistBuiltinOptional,
	"cored-bug-report":           DistBuiltinOptional,
}

// DistTier 名的发行面级别（未在册名=project 兜底——标准输出剔除判据的缺省安全侧）。
func DistTier(name string) string {
	if t, ok := distTiers[name]; ok {
		return t
	}
	return DistProject
}

// StandardDistEnabled 标准版启用判据（安装器启动位）：default=true，其余 false
// （optional 出 schema 但 enabled=false；project 不输出）。
func StandardDistEnabled(name string) bool { return name == "simple-task" }

// InStandardDist 标准版输出判据（构建/安装输出在册位）：project=false（剔除），其余 true。
func InStandardDist(name string) bool { return DistTier(name) != DistProject }

// StandardDistWorkflows returns the core workflows shipped with cored.
func StandardDistWorkflows() []string {
	out := make([]string, 0, len(distTiers))
	for n, t := range distTiers {
		if t == DistBuiltinDefault {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// OptionalDistWorkflows 标准版默认关闭模板清单（排序稳定）。
func OptionalDistWorkflows() []string {
	out := make([]string, 0, len(distTiers))
	for n, t := range distTiers {
		if t == DistBuiltinOptional {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}
