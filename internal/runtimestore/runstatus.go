// runstatus.go —— run 终态闭合集单点声明（#398/#400 律三收敛）。落点在 runtimestore
// （依赖最底层——workflow 包 import 本包，单点放这里零环；workflow.IsTerminalRunStatus
// 等签名转接本包同源）。引擎词汇 failed/converged + 恢复面兼容别名 done/ok/success/
// canceled + cancelled 与 error 拼写。此前 Go 侧四份手抄已漂移（routes_workflow:1245
// 缺 cancelled 等）；此后加终态形态只改此处，Go/JS 两端（web run-identity.RUN_TERMINAL
// 同源口径）引用同一闭合集。
package runtimestore

import (
	"sort"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// runTerminalStatuses 终态闭合集（Go 侧唯一词表）。
var runTerminalStatuses = map[string]bool{
	schemelib.RunStatusConverged: true, schemelib.RunStatusFailed: true,
	schemelib.RunStatusDone: true, schemelib.RunStatusOk: true, schemelib.RunStatusSuccess: true,
	schemelib.RunStatusCanceled: true, schemelib.RunStatusCancelled: true, schemelib.RunStatusError: true,
}

// IsTerminalRunStatus 终态判定单点（在途=任何不在册形态）。
func IsTerminalRunStatus(st string) bool { return runTerminalStatuses[st] }

// RunTerminalStatuses 闭合集快照（排序稳定——投影/测试面用；调用方不得改写）。
func RunTerminalStatuses() []string {
	out := make([]string, 0, len(runTerminalStatuses))
	for k := range runTerminalStatuses {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TerminalStatusSQLList SQL IN 形态（'a','b',...——sqlite purge 等内联 SQL 消费）。
func TerminalStatusSQLList() string {
	quoted := make([]string, 0, len(runTerminalStatuses))
	for _, st := range RunTerminalStatuses() {
		quoted = append(quoted, "'"+st+"'")
	}
	return joinComma(quoted)
}

func joinComma(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ","
		}
		out += p
	}
	return out
}
