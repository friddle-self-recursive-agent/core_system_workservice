package codeaudit

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestDocOnlyDiff332 issue #332 提速第三招钉面：纯文档 diff 判定（空集=false——判不出
// 不差异化，绝不借「判不出」跳检查）。
func TestDocOnlyDiff332(t *testing.T) {
	cases := []struct {
		files []string
		want  bool
	}{
		{[]string{"README.md", "docs/architecture.md"}, true},
		{[]string{"core/scheme.yaml", "lint/metadatainfo.sh"}, false}, // .sh=代码
		{[]string{"a.go"}, false},
		{[]string{"b.ts", "c.js", "d.py"}, false},
		{[]string{"x.MD", "y.txt", "z/.metadatainfo"}, true},
		{nil, false},
		{[]string{" "}, false}, // 全空串=无有效文件词形，判不出不差异化
	}
	for _, c := range cases {
		if got := DocOnlyDiff(c.files); got != c.want {
			t.Fatalf("DocOnlyDiff(%v) = %v, want %v", c.files, got, c.want)
		}
	}
}

// TestFilterBuildChecksForDocOnly332 纯文档 diff 的差异化剔除：build 类检查整行出列并
// 落 Skipped 留痕（可见≠冒充审过）；非 build 类照常保留。
func TestFilterBuildChecksForDocOnly332(t *testing.T) {
	entries := []checkEntry{
		{rule: "R-BUILD-1", checker: "lint/build-gate.sh", severity: "error"},
		{rule: "R-PUB-1", checker: "lint/personal-info.sh", severity: "error"},
		{rule: "R-TS-1", checker: "tsc-typecheck", severity: "error"},
	}
	kept, skipped := filterBuildChecksForDocOnly(entries)
	if len(kept) != 1 || kept[0].rule != "R-PUB-1" {
		t.Fatalf("保留集错: %+v", kept)
	}
	if len(skipped) != 2 {
		t.Fatalf("跳过集应为 build/tsc 两行: %+v", skipped)
	}
	for _, s := range skipped {
		if s.Mode != modeCode || s.Reason == "" {
			t.Fatalf("跳过行留痕不完整: %+v", s)
		}
	}
}

// TestInvokeAuditDocOnlySkip332 端到端词面：changedFiles 纯文档 → build 类检查不进
// runChecks（skipped 可见）；changedFiles 缺席 → 零翻转全量照旧。
func TestInvokeAuditDocOnlySkip332(t *testing.T) {
	c := New()
	dir := t.TempDir()
	mkReq := func(files []string) []byte {
		b, _ := json.Marshal(map[string]any{
			"target": dir, "schemePath": "",
			"checks": []map[string]any{
				{"rule": "R-BUILD-1", "checker": "lint/build-gate.sh", "severity": "error"},
				{"rule": "R-PUB-1", "checker": "lint/personal-info.sh", "severity": "error"},
			},
			"changedFiles": files,
		})
		return b
	}
	// 注册一个非 build 类真模板（秒级空脚本——stdout 空=零发现契约），使差异化后待审集
	// 非空、判定走通；build 类保持未注册（若未被差异化跳过会落 unbound 显式失败）。
	script := filepath.Join(t.TempDir(), "personal-info.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf ''\n"), 0o755); err != nil {
		t.Fatalf("脚本写失败: %v", err)
	}
	c = New(WithTemplate("lint/personal-info.sh", "sh "+script+" {target}"))
	// 纯文档 diff：build 类检查被差异化跳过（不再 exec 不存在的脚本→不落「checker 执行
	// 失败」error findings）；lint/personal-info.sh 照常执行=零发现通过。
	out, err := c.Invoke(context.Background(), OpAudit, mkReq([]string{"docs/a.md"}))
	if err != nil {
		t.Fatalf("audit 纯文档 diff 失败: %v", err)
	}
	var res Result
	json.Unmarshal(out, &res)
	if !res.OK {
		t.Fatalf("纯文档 diff 应只剩非 build 检查并放行: %+v", res)
	}
	buildSkipped := false
	for _, s := range res.Skipped {
		if s.Rule == "R-BUILD-1" {
			buildSkipped = true
		}
	}
	if !buildSkipped {
		t.Fatalf("纯文档 diff 未差异化跳过 build 类检查: skipped=%+v", res.Skipped)
	}
	// changedFiles 缺席：零翻转——build 行照常进待审（模板未注册=unbound，而非 skipped）。
	out, err = c.Invoke(context.Background(), OpAudit, mkReq(nil))
	if err != nil {
		t.Fatalf("audit 零翻转路径失败: %v", err)
	}
	json.Unmarshal(out, &res)
	for _, u := range res.Unbound {
		if u.Rule == "R-BUILD-1" {
			return // build 行仍在待审集（unbound=未注册显式失败口径）——零翻转成立
		}
	}
	t.Fatalf("changedFiles 缺席时 build 行被跳过（零翻转被破）: unbound=%+v skipped=%+v", res.Unbound, res.Skipped)
}
