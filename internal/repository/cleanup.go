// cleanup.go —— 运行态文档 bounded 清理内核（T-ENG-02 #1 / R-DOC-11 最小可用版）。
//
// 已证实事故：DocumentDiff 无限增长（1.6 万条撑爆库）——runtime 类 docType 的行只增不减，
// 没有任何清理面。本文件给 docs 主库加一条**有界保留**清理通路：
//
//   - 只动 category=runtime 的四类中间产物（DocumentDiff / WorkflowPlan / SessionLog /
//     DriftReport——R 类，R-DOC-10/11 口径）；A 类账本（apply_log / event_log / doc_history
//     终态行）绝不在本域——R-DOC-11 规则 6「A 冷存不删」红线不破。
//   - 每 kind 保留最新 N 行（rv 降序），超出部分真删。N 来源顺序：显式 Retention 注入 >
//     环境变量 CORE_SYSTEM_DOC_RETENTION_<KIND大写> > 保守缺省（DocumentDiff=200，其余=100）。
//     scheme DocType 尚无 retention 字段声明面（R-DOC-11 落地顺序第①步未落地）——字段
//     落地后本面第一个接入，届时 env/缺省形态整体退役（代码内不写死类型语义，只写缺省值）。
//   - 年龄地板（活引用粗闸）：MinAge（缺省 24h）内 updated_at 的行即使超出 N 也不删——
//     DocumentDiff/WorkflowPlan 为 ephemeral 例外同样吃地板（保守优先，宁少删不多删）。
//     精确活 ownerRef/trace 引用闸属 R-DOC-11 第④步 cleanup 节点，本最小版。
//   - 每次清理每 kind 落一行 stderr（kind/kept/deleted——可见不静默，R-DOC-11 规则 5
//     「不静默」最小投影；cleanup_log 账面随第④步 cleanup 节点落地）。
//
// 幂等：保留 N 内行不动、删除行已缺席=ErrNotFound 计为 0——重复跑零动作（P4 不变量）。
package repository

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// CleanupResult 单 kind 清理投影（诊断/日志行消费）。
type CleanupResult struct {
	Kind    string
	Total   int // 清理前该 kind 现行行数
	Kept    int // 保留行数（≤ retention；含年龄地板豁免行）
	Deleted int // 真删行数
}

// CleanupOptions 清理参数（零值=全缺省）。
type CleanupOptions struct {
	// Retention 每 kind 保留行数覆盖（nil=env>缺省）。
	Retention map[string]int
	// Kinds 显式指定参与清理的 kind 集合（空=RuntimeCleanupKinds 缺省四类）。
	Kinds []string
	// MinAge 年龄地板：updated_at 距 now 小于该值的行不删（缺省 24h；负数=关断地板）。
	MinAge time.Duration
	// MaxAge 保留期上限（#276：>0 时即使总量未超 Retention 水位，updated_at 早于 now-MaxAge
	// 的陈旧产物与 raw SessionLog 也会按保留期清理；0=只按 Retention 水位清理，既有行为零翻转）。
	MaxAge time.Duration
	// Now 时间注入口（测试用；nil=time.Now）。
	Now func() time.Time
	// Logf 日志出口（nil=stderr 直写）。
	Logf func(format string, args ...any)
}

// defaultCleanupRetention 保守缺省保留水位（R-DOC-11 最小可用版：DocumentDiff 事故
// kind 取最紧值；其余 runtime 中间产物 100 条足够回溯）。
var defaultCleanupRetention = map[string]int{
	schemelib.KindDocumentDiff: 200,
	schemelib.KindWorkflowPlan: 100,
	schemelib.KindSessionLog:   100,
	"DriftReport":              100,
}

// cleanupEphemeralKinds ephemeral 中间产物（不做年龄地板——产生即中间产物，突发量场景
// 必须能追平水位；活引用闸按 R-DOC-11 口径对这两类显式豁免）。
var cleanupEphemeralKinds = map[string]bool{
	schemelib.KindDocumentDiff: true,
	schemelib.KindWorkflowPlan: true,
}

const cleanupMinAgeDefault = 24 * time.Hour

// RuntimeCleanupKinds 参与清理的 runtime kind 清单（声明序=缺省 map 遍历序排序，机械可复现）。
func RuntimeCleanupKinds() []string {
	out := make([]string, 0, len(defaultCleanupRetention))
	for k := range defaultCleanupRetention {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// cleanupRetentionFor 解析单 kind 保留水位（显式注入 > env > 缺省）。
func cleanupRetentionFor(kind string, override map[string]int) int {
	if v, ok := override[kind]; ok && v > 0 {
		return v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("CORE_SYSTEM_DOC_RETENTION_" + strings.ToUpper(kind)))); err == nil && v > 0 {
		return v
	}
	return defaultCleanupRetention[kind]
}

// CleanupRuntimeDocs 运行态文档有界清理（同步一次；调用方决定节律——cored 启动后一次
// + 周期 6h 钩子）。单 kind 失败不中断其余 kind（每 kind 独立记账，缺口随日志可见）。
func (r *SQLiteRepo) CleanupRuntimeDocs(opts CleanupOptions) ([]CleanupResult, error) {
	logf := opts.Logf
	if logf == nil {
		logf = func(f string, a ...any) { fmt.Fprintf(os.Stderr, "repository: cleanup "+f+"\n", a...) }
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	minAge := cleanupMinAgeDefault
	if opts.MinAge != 0 {
		minAge = opts.MinAge
	}
	var floor time.Time
	if minAge > 0 {
		floor = nowFn().Add(-minAge)
	}
	var maxAgeCutoff time.Time
	if opts.MaxAge > 0 {
		maxAgeCutoff = nowFn().Add(-opts.MaxAge)
	}
	kinds := opts.Kinds
	if len(kinds) == 0 {
		kinds = RuntimeCleanupKinds()
	}
	var out []CleanupResult
	var firstErr error
	for _, kind := range kinds {
		keep := cleanupRetentionFor(kind, opts.Retention)
		kindFloor := floor
		if cleanupEphemeralKinds[kind] || minAge < 0 {
			kindFloor = time.Time{} // ephemeral 显式豁免地板（R-DOC-10/11 中间产物口径）
		}
		res, err := r.cleanupKind(kind, keep, kindFloor, maxAgeCutoff, logf)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		out = append(out, res)
	}
	return out, firstErr
}

// cleanupKind 单 kind 清理：updated_at 降序全列举（rv 为 per-doc 版本号非全局序，不作
// 时序锚；同名平手时 rv/name 降序兜底保证确定性）→ 保留前 keep 行（若指定 maxAgeCutoff，
// 超过保留期的陈旧行同样清理）→ 其余过年龄地板后真删。
func (r *SQLiteRepo) cleanupKind(kind string, keep int, floor, maxAgeCutoff time.Time, logf func(string, ...any)) (CleanupResult, error) {
	res := CleanupResult{Kind: kind}
	all, err := r.cleanupRows(kind)
	if err != nil {
		logf("kind=%s 列举失败: %v", kind, err)
		return res, err
	}
	res.Total = len(all)
	if len(all) <= keep && maxAgeCutoff.IsZero() {
		res.Kept = res.Total
		logf("kind=%s kept=%d deleted=0（未超水位 %d，零动作）", kind, res.Total, keep)
		return res, nil
	}
	for i, it := range all {
		overKeep := keep > 0 && i >= keep
		overAge := false
		if !maxAgeCutoff.IsZero() {
			if at, perr := time.Parse(time.RFC3339Nano, it.updatedAt); perr == nil && at.Before(maxAgeCutoff) {
				overAge = true
			}
		}
		if !overKeep && !overAge {
			continue
		}
		if !overAge && !floor.IsZero() {
			if at, perr := time.Parse(time.RFC3339Nano, it.updatedAt); perr == nil && at.After(floor) {
				continue // 年龄地板豁免——太新不删（活引用粗闸）
			}
		}
		if _, derr := r.Delete(kind, it.scope, it.name, it.rv, "doc-cleanup", "cleanup:R-DOC-11:bounded"); derr != nil {
			if !strings.Contains(derr.Error(), "not found") && !strings.Contains(derr.Error(), "NotFound") {
				logf("kind=%s 删除 %s/%s 失败: %v", kind, it.scope, it.name, derr)
			}
			continue // 单行失败不中断本 kind 清理（缺口随日志可见）
		}
		res.Deleted++
	}
	res.Kept = res.Total - res.Deleted
	logf("kind=%s kept=%d deleted=%d（水位=%d）", kind, res.Kept, res.Deleted, keep)
	return res, nil
}

type cleanupRow struct {
	scope, name string
	rv          int64
	updatedAt   string
}

func (r *SQLiteRepo) cleanupRows(kind string) ([]cleanupRow, error) {
	if r.mongo != nil {
		return r.mongo.cleanupRows(kind)
	}
	rows, err := r.db.Query(`SELECT scope, name, resource_version, updated_at FROM doc WHERE kind=? ORDER BY updated_at DESC, resource_version DESC, name DESC`, kind)
	if err != nil {
		return nil, err
	}
	var all []cleanupRow
	for rows.Next() {
		var it cleanupRow
		if err := rows.Scan(&it.scope, &it.name, &it.rv, &it.updatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, it)
	}
	rows.Close()
	return all, rows.Err()
}
