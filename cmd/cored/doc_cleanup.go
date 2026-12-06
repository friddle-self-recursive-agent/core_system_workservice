// doc_cleanup.go —— #276 / R-DOC-11 运行态文档与 raw transcript 清理 cored 装配钩。
//
// 原则（2026-12-05 用户令「资源占用是清理问题不是留痕问题」）：
//   - 留痕默认全量保存；
//   - scheme 开关 `spec.runtime.artifactCleanup.enabled` 默认为 false（关闭）——未显式开启时
//     cored 启动拍与周期 ticker 均不自动删除任何 DocumentDiff / WorkflowPlan / SessionLog / DriftReport；
//   - 开启后按 scheme 声明的 retentionDays / interval / keepPerKind 清理陈旧产物与 raw transcript
//     （A 类账本 apply_log / event_log / doc_history 永不删）。
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// docCleanupInterval 清理周期（#270 B1 收拢 R-DOC-11 既有声明面——scheme
// runtime.artifactCleanup.interval 声明在册 > env 兜底 > 24h。env 词形
// CORE_SYSTEM_DOC_CLEANUP_INTERVAL 兼容窗口内继续生效（仅限 scheme 未声明 interval 时），
// 下下批删除 env 分支）。
func docCleanupInterval(sch *scheme.Scheme) time.Duration {
	// interval 声明在册判据用原始声明段（ArtifactCleanup() 的 Interval 恒 ≥24h 缺省，
	// 区分不出「未声明」——env 兜底闸必须看声明段本身）。
	if art, _ := sch.Spec.Runtime["artifactCleanup"].(map[string]any); art != nil {
		if _, declared := art["interval"]; declared {
			if cfg := sch.ArtifactCleanup(); cfg.Interval > 0 {
				return cfg.Interval
			}
		}
	}
	if v := os.Getenv("CORE_SYSTEM_DOC_CLEANUP_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 24 * time.Hour
}

// startDocCleanup 启动清理钩：先判 scheme 开关（artifactCleanup.enabled，默认 false）。
// 关闭=默认全量留痕，不启动任何定时删档；开启=按保留期与水位定期清理。
func startDocCleanup(repo repository.Repository, sch *scheme.Scheme) string {
	r, ok := repo.(*repository.SQLiteRepo)
	if !ok || r == nil {
		fmt.Fprintln(os.Stderr, "cored: 文档清理=off（非 sqlite docs 库）")
		return "off"
	}
	cfg := sch.ArtifactCleanup()
	if !cfg.Enabled {
		fmt.Fprintf(os.Stderr, "cored: 文档清理=off（scheme runtime.artifactCleanup.enabled=false，默认全量留痕——#276；清理 workflow=%s 默认关闭，retentionDays=%d）\n",
			cfg.Workflow, cfg.RetentionDays)
		return fmt.Sprintf("off(workflow=%s retentionDays=%d)", cfg.Workflow, cfg.RetentionDays)
	}
	logf := func(f string, a ...any) { fmt.Fprintf(os.Stderr, "cored: "+f+"\n", a...) }
	opts := repository.CleanupOptions{
		Retention: cfg.KeepPerKind,
		Kinds:     cfg.Kinds,
		MaxAge:    time.Duration(cfg.RetentionDays) * 24 * time.Hour,
		Logf:      logf,
	}
	run := func(when string) {
		results, err := r.CleanupRuntimeDocs(opts)
		if err != nil {
			logf("文档清理%s失败（部分 kind 可能已清——错误随行可见）: %v", when, err)
			return
		}
		del := 0
		for _, res := range results {
			del += res.Deleted
		}
		logf("文档清理%s完成 workflow=%s kinds=%d deleted=%d retentionDays=%d", when, cfg.Workflow, len(results), del, cfg.RetentionDays)
	}
	go run("启动拍")
	interval := docCleanupInterval(sch)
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
	_ = cancel
	fmt.Fprintf(os.Stderr, "cored: 文档清理=on（scheme runtime.artifactCleanup.enabled=true workflow=%s interval=%s retentionDays=%d）\n",
		cfg.Workflow, interval, cfg.RetentionDays)
	return fmt.Sprintf("on(workflow=%s interval=%s retentionDays=%d)", cfg.Workflow, interval, cfg.RetentionDays)
}
