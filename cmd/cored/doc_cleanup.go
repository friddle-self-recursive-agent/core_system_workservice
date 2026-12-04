// doc_cleanup.go —— R-DOC-11 运行态文档 bounded 清理 cored 装配钩（T-ENG-02 #1）。
//
// 节律：cored 启动（运行态投影恢复完成后）一次 + 每 6h 周期（timer states 表同款装配
// 范式——goroutine ticker，ctx 取消即收口）。每次清理每 kind 一行 stderr
// （repository.CleanupRuntimeDocs 内落：kind/kept/deleted——可见不静默）。
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// docCleanupInterval 清理周期（R-DOC-11 最小可用版固定 6h；env
// CORE_SYSTEM_DOC_CLEANUP_INTERVAL 可覆盖——测试/部署侧收紧入口）。
func docCleanupInterval() time.Duration {
	if v := os.Getenv("CORE_SYSTEM_DOC_CLEANUP_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 6 * time.Hour
}

// startDocCleanup 启动清理钩（启动一次 + 周期 ticker）。repo 非 sqlite docs 库=关断
// （stderr 锚可见，不静默缺位）。返回装配状态词形（诊断行消费）。
func startDocCleanup(repo repository.Repository) string {
	r, ok := repo.(*repository.SQLiteRepo)
	if !ok || r == nil {
		fmt.Fprintln(os.Stderr, "cored: 文档清理=off（非 sqlite docs 库——R-DOC-11 清理面缺位，DocumentDiff 无界增长风险在案）")
		return "off"
	}
	logf := func(f string, a ...any) { fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...) }
	run := func(when string) {
		results, err := r.CleanupRuntimeDocs(repository.CleanupOptions{Logf: logf})
		if err != nil {
			logf("文档清理%s失败（部分 kind 可能已清——错误随行可见）: %v", when, err)
			return
		}
		del := 0
		for _, res := range results {
			del += res.Deleted
		}
		logf("文档清理%s完成 kinds=%d deleted=%d", when, len(results), del)
	}
	// 启动拍：恢复完成后异步一次（不阻塞装配——清理慢不拖启动）。
	go run("启动拍")
	interval := docCleanupInterval()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				run("周期拍")
			}
		}
	}()
	// 收口挂在主 ctx 取消（main defer cancel 语义由调用方管理——本钩独立 ctx 常驻进程生命期）。
	_ = cancel // 进程退出即收口；显式 cancel 词形保留给未来装配层优雅停机接入
	fmt.Fprintf(os.Stderr, "cored: 文档清理=on（R-DOC-11 bounded：启动拍+每 %s；DocumentDiff≤200 SessionLog/DriftReport/WorkflowPlan≤100；A 类账本不删；env CORE_SYSTEM_DOC_RETENTION_<KIND>/CORE_SYSTEM_DOC_CLEANUP_INTERVAL 可覆盖）\n", interval)
	return fmt.Sprintf("on(interval=%s)", interval)
}
