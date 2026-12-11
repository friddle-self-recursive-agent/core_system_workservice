// dist.go —— 标准版发行分包分级单点声明（#405 用户裁决 2026-12-09：发行版 cored 与
// core-agent 运行项目专用 cored 分包）。
//
// 三级发行面（builtin 清单按「发行面」分级——与 #397 清单单源化同一案）：
//   - builtin-default：标准版内置且默认开启（default 拉起）——仅三：
//     default-task / builtin-devops-core / core-system-developer-loop；
//   - builtin-optional：标准版模板出 schema 但 enabled=false（默认关，安装者显式开启）——
//     cored-bug-report（gh issue 自动提单，需配 gh token secret）/
//     cored-self-update（自动更新，高风险默认关）/ doc-insync-loop（#476 文档消化环，
//     builtin 本体出厂关断）；设计文档已上架 fio_market
//     （system-templates/cored-bug-report.md / cored-self-update.md，origin=official）；
//   - project：core-agent 运行项目专用（daily-page-audit / gh-issue-trigger /
//     agent-release / workflow-session-analysis / batch-incubator 等）——标准版构建/
//     安装输出一律剔除，经 fio_market 市场按需分发（origin=official 条目）。
//
// 安装器判据（install.sh / /v1/setup 同一消费面）：default 拉起、optional 出 schema 但
// enabled=false、project 不输出。
package workflow

import "sort"

// 发行面级别词（单点声明——投影/安装器判据同源）。
const (
	DistBuiltinDefault  = "builtin-default"  // 标准版内置，默认开启（拉起）
	DistBuiltinOptional = "builtin-optional" // 标准版模板，默认关闭（出 schema enabled=false）
	DistProject         = "project"          // 项目专用，标准输出剔除（经 fio_market 分发）
)

// distTiers 发行面分级表（#405 单点——新增模板/专用 workflow 只改本表）。
var distTiers = map[string]string{
	// builtin-default（标准版仅三，默认开启）
	"default-task":               DistBuiltinDefault,
	"builtin-devops-core":        DistBuiltinDefault,
	"core-system-developer-loop": DistBuiltinDefault,
	// builtin-optional（标准版两模板，默认关闭）
	"cored-bug-report":  DistBuiltinOptional,
	"cored-self-update": DistBuiltinOptional,
	// #476 文档消化独立环（builtin 本体非文档模板——出厂 enabled=false 同级判据：
	// BuiltinDefaultDisabled=true 门拦事件入口、manual 放行带词形；与 issue 环开关互不牵连）
	"doc-insync-loop": DistBuiltinOptional,
	// project（core-agent 运行项目专用——标准输出剔除，市场分发）
	"daily-page-audit":         DistProject,
	"gh-issue-trigger":         DistProject,
	"agent-release":            DistProject,
	"workflow-session-analysis": DistProject,
	"batch-incubator":          DistProject,
}

// DistTier 名的发行面级别（未在册名=project 兜底——标准输出剔除判据的缺省安全侧）。
func DistTier(name string) string {
	if t, ok := distTiers[name]; ok {
		return t
	}
	return DistProject
}

// StandardDistEnabled 标准版启用判据（安装器拉起位）：default=true，其余 false
// （optional 出 schema 但 enabled=false；project 不输出）。
func StandardDistEnabled(name string) bool { return DistTier(name) == DistBuiltinDefault }

// InStandardDist 标准版输出判据（构建/安装输出在册位）：project=false（剔除），其余 true。
func InStandardDist(name string) bool { return DistTier(name) != DistProject }

// StandardDistWorkflows 标准版默认开启清单（排序稳定——安装器/投影消费）。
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
