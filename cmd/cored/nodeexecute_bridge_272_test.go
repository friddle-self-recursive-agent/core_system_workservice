package main

// #272：page-audit 执行面响应调用上限 ctx 取消——预算到点后 nodeexecute 失败回执
//（Result.Error）带「预算到点 + progress={done,total}」词形，run 在预算内自报失败
// 收敛（nodeExecute-error），不等 sweep 兜底粗杀。需要可起的 chrome（没有=跳过）。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pageaudit"
)

func TestNodeExecutePageAuditBudgetCancelReceipt(t *testing.T) {
	if _, err := pageaudit.FindChrome(); err != nil {
		t.Skip("本机无 chrome（FindChrome 未命中）:", err)
	}
	runner := nodeexecute.NewRunner(t.TempDir())
	if err := runner.Register(nodeexecute.NodeExecuteOps{
		Name:           "page-audit",
		Implementation: nodeexecute.Implementation{Type: nodeexecute.ImplBuiltin},
	}); err != nil {
		t.Fatalf("声明注册失败: %v", err)
	}
	cancel := func() {}
	registerBuiltinNodeExecutes(runner, builtinDeps{
		Logf: func(format string, args ...any) {
			// 第 1 页导航失败收官即取消——回执词形断言要求 done≥1 的部分进度。
			if strings.Contains(fmt.Sprintf(format, args...), "第 1 页导航失败") {
				cancel()
			}
		},
	})
	input, err := json.Marshal(map[string]any{
		"baseURL": "http://127.0.0.1:1", // 不可达：每页导航即时判失败
		"routes":  []string{"#/a", "#/b"},
		"noVLM":   true,
		"run":     272,
	})
	if err != nil {
		t.Fatalf("params 编码失败: %v", err)
	}
	ctx, c := context.WithCancel(context.Background())
	defer c()
	cancel = c
	start := time.Now()
	res := runner.Run(ctx, "page-audit", "run", input)
	elapsed := time.Since(start)
	if res.OK {
		t.Fatal("取消后应失败回执，实得 OK")
	}
	if !strings.Contains(res.Error, "预算到点") || !strings.Contains(res.Error, "progress={done:1,total:2}") {
		t.Fatalf("nodeExecute-error 回执缺预算到点/progress 词形: %s", res.Error)
	}
	// 2 页各 ~45s（不可达 baseURL 就绪轮询上限）=取消前合法耗时；8 页不响应 ctx 要 ~360s，
	// 上限卡 2 页预算——取消后循环顶即中断，多一页都不该跑。
	if elapsed > 3*50*time.Second {
		t.Fatalf("取消后未及时中断（耗时 %s > 2 页预算）", elapsed)
	}
}
