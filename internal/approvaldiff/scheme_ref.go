// scheme_ref.go —— approvaldiff 的 scheme 声明面单点（issue #270 B4）。
// cored 装配 SetScheme(sch) 注入一次；innerJudgeTimeout/refsAgentName 现读声明段
// （scheme 声明 > env > 缺省既有解析——env 词形兼容窗口内继续生效，读点仍在包内既有位置）。
package approvaldiff

import (
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// schRef scheme 声明面（装配期注入一次；nil=env 兜底口径零翻转——纯投影/测试装配不受影响）。
var schRef *scheme.Scheme

// SetScheme 注入 scheme 声明面（#270 B4——cored 装配层在 scheme 载入后调用一次）。
func SetScheme(s *scheme.Scheme) { schRef = s }

// innerJudgeTimeoutDeclared scheme 声明在册的内判超时（缺席=false 走既有解析链）。
func innerJudgeTimeoutDeclared() (time.Duration, bool) {
	return schRef.InnerJudgeTimeout()
}

// innerJudgeAgentDeclared scheme 声明在册的判 agent 名（缺席=false 走既有解析链）。
func innerJudgeAgentDeclared() (string, bool) {
	return schRef.InnerJudgeAgent()
}
