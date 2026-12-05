// cleanup_test.go —— R-DOC-11 bounded 清理判据（T-ENG-02 #1）：300 条 DocumentDiff 种子
// → 清理 → 最新 200 条保留、旧 100 条真删；A 类账本行数只增不减；幂等重跑零动作。
package repository

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func cleanupTestScheme(t *testing.T) *scheme.Scheme {
	t.Helper()
	base := strings.Replace(testScheme, "  kinds:\n", "  kinds:\n"+
		"    - {kind: DocumentDiff, builtin: true, storage: global/documentdiffs/<name>.yaml}\n"+
		"    - {kind: WorkflowPlan, builtin: true, storage: global/plans/<name>.yaml}\n"+
		"    - {kind: SessionLog, builtin: true, storage: global/sessionlogs/<name>.yaml}\n"+
		"    - {kind: DriftReport, builtin: true, storage: global/driftreports/<name>.yaml}\n", 1)
	base = strings.Replace(base, "spec:\n", "spec:\n  docTypes:\n"+
		"    - {name: DocumentDiff, category: runtime}\n"+
		"    - {name: WorkflowPlan, category: runtime}\n"+
		"    - {name: SessionLog, category: runtime}\n"+
		"    - {name: DriftReport, category: runtime}\n", 1)
	s, err := scheme.Load([]byte(base))
	if err != nil {
		t.Fatalf("载入测试 scheme: %v", err)
	}
	return s
}

func cleanupDocYAML(kind, name string) string {
	return "apiVersion: core/v1\nkind: " + kind + "\nmetadata:\n  name: " + name +
		"\n  scope: global\n  docType: " + kind + "\nspec:\n  role: r\n"
}

func TestCleanupRuntimeDocsKeepsNewest200(t *testing.T) {
	ctx := context.Background()
	r, err := OpenSQLite(t.TempDir()+"/docs.db", cleanupTestScheme(t), &Options{Ops: &memOps{}}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	for i := 1; i <= 300; i++ {
		if _, _, err := r.Write(ctx, &Object{Kind: "DocumentDiff", Scope: "global",
			Name: fmt.Sprintf("inneragent-approval-run%d", i), Content: []byte(cleanupDocYAML("DocumentDiff", fmt.Sprintf("inneragent-approval-run%d", i)))}, "fm", ""); err != nil {
			t.Fatalf("种子 %d: %v", i, err)
		}
	}
	results, err := r.CleanupRuntimeDocs(CleanupOptions{Logf: func(string, ...any) {}})
	if err != nil {
		t.Fatal(err)
	}
	var got *CleanupResult
	for i := range results {
		if results[i].Kind == "DocumentDiff" {
			got = &results[i]
		}
	}
	if got == nil {
		t.Fatal("DocumentDiff 清理结果缺席")
	}
	if got.Total != 300 || got.Deleted != 100 || got.Kept != 200 {
		t.Fatalf("DocumentDiff 清理投影 total=%d kept=%d deleted=%d，期望 300/200/100", got.Total, got.Kept, got.Deleted)
	}
	// 最新保留：run300 在场；水位边界 run101 保留，最旧 run1..run100 已删。
	if _, err := r.Get(ctx, "DocumentDiff", "global", "inneragent-approval-run300"); err != nil {
		t.Fatalf("最新行应保留（run300）: %v", err)
	}
	if _, err := r.Get(ctx, "DocumentDiff", "global", "inneragent-approval-run101"); err != nil {
		t.Fatalf("水位边界行应保留（run101）: %v", err)
	}
	if _, err := r.Get(ctx, "DocumentDiff", "global", "inneragent-approval-run100"); err == nil {
		t.Fatal("最旧行应已删除（run100 及更早）")
	} else if !strings.Contains(err.Error(), "not found") && !strings.Contains(err.Error(), "不存在") && !strings.Contains(err.Error(), "NotFound") {
		t.Fatalf("缺席错误词形异常: %v", err)
	}
	// 账本面：删除不抹考古——被删版本在 doc_history 终态行保留（issue #23 每版一行口径；
	// A 类账绝不随清理消失，R-DOC-11 规则 6 红线）。
	var hist int64
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM doc_history WHERE kind='DocumentDiff'`).Scan(&hist); err != nil {
		t.Fatalf("doc_history 计数: %v", err)
	}
	if hist < 300 {
		t.Fatalf("doc_history 应保留全部版本行（含被删 100 行），got=%d", hist)
	}
	// 幂等：重跑零动作。
	results2, err := r.CleanupRuntimeDocs(CleanupOptions{Logf: func(string, ...any) {}})
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range results2 {
		if res.Deleted != 0 {
			t.Fatalf("重跑应零动作（P4 幂等），%s deleted=%d", res.Kind, res.Deleted)
		}
	}
}

func TestCleanupRetentionOverrideAndUnderWatermark(t *testing.T) {
	ctx := context.Background()
	r, err := OpenSQLite(t.TempDir()+"/docs.db", cleanupTestScheme(t), &Options{Ops: &memOps{}}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	for i := 1; i <= 5; i++ {
		if _, _, err := r.Write(ctx, &Object{Kind: "SessionLog", Scope: "global",
			Name: fmt.Sprintf("session-%d", i), Content: []byte(cleanupDocYAML("SessionLog", fmt.Sprintf("session-%d", i)))}, "fm", ""); err != nil {
			t.Fatal(err)
		}
	}
	// 未超水位=零动作。
	results, err := r.CleanupRuntimeDocs(CleanupOptions{Logf: func(string, ...any) {}})
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range results {
		if res.Kind == "SessionLog" && (res.Deleted != 0 || res.Kept != 5) {
			t.Fatalf("SessionLog 未超水位应零动作: %+v", res)
		}
	}
	// 显式覆盖水位=2 → 保留最新 2 条（MinAge=-1 关地板——种子行都是新行）。
	if _, err := r.CleanupRuntimeDocs(CleanupOptions{Retention: map[string]int{"SessionLog": 2},
		MinAge: -1, Logf: func(string, ...any) {}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"session-4", "session-5"} {
		if _, err := r.Get(ctx, "SessionLog", "global", name); err != nil {
			t.Fatalf("%s 应保留: %v", name, err)
		}
	}
	if _, err := r.Get(ctx, "SessionLog", "global", "session-3"); err == nil {
		t.Fatal("session-3 应已删除（覆盖水位=2）")
	}
}

func TestCleanupMaxAgeRetentionPrunesStaleSessionLogs(t *testing.T) {
	ctx := context.Background()
	r, err := OpenSQLite(t.TempDir()+"/docs.db", cleanupTestScheme(t), &Options{Ops: &memOps{}}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	for _, name := range []string{"session-raw-run1-dev", "session-raw-run2-dev"} {
		if _, _, err := r.Write(ctx, &Object{Kind: "SessionLog", Scope: "global",
			Name: name, Content: []byte(cleanupDocYAML("SessionLog", name))}, "fm", ""); err != nil {
			t.Fatal(err)
		}
	}
	// 把 run1 拨回到 45 天前，run2 保留为最新。
	oldAt := time.Now().Add(-45 * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
	if _, err := r.db.Exec(`UPDATE doc SET updated_at=? WHERE kind='SessionLog' AND name='session-raw-run1-dev'`, oldAt); err != nil {
		t.Fatal(err)
	}
	results, err := r.CleanupRuntimeDocs(CleanupOptions{
		Kinds:  []string{"SessionLog"},
		MaxAge: 30 * 24 * time.Hour,
		Logf:   func(string, ...any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Deleted != 1 || results[0].Kept != 1 {
		t.Fatalf("MaxAge 30d 应删 1 条过期 SessionLog 留 1 条新行: %+v", results)
	}
	if _, err := r.Get(ctx, "SessionLog", "global", "session-raw-run1-dev"); err == nil {
		t.Fatal("45 天前的 raw SessionLog 应按 MaxAge 被清理")
	}
	if _, err := r.Get(ctx, "SessionLog", "global", "session-raw-run2-dev"); err != nil {
		t.Fatalf("最新 raw SessionLog 应保留: %v", err)
	}
}
