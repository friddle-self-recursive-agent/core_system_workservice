package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *FileStore {
	t.Helper()
	s := NewFileStore(t.TempDir())
	s.now = func() time.Time { return time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC) }
	return s
}

func TestFileStore_SaveGetListRoundTrip(t *testing.T) {
	s := newTestStore(t)
	e, err := s.Save(Entry{Name: "patrol-drift", When: "巡检", Body: "1. 读运行记录\n2. 出建议"})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !e.Enabled {
		t.Fatal("缺省 enabled 必须为 true（新技能默认启用）")
	}
	if e.Description != "读运行记录" {
		t.Fatalf("description 缺省应取正文首行，got %q", e.Description)
	}
	if e.UpdatedAt != "2026-12-02T16:00:00Z" {
		t.Fatalf("updatedAt=%q", e.UpdatedAt)
	}
	got, err := s.Get("patrol-drift")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Name != "patrol-drift" || !got.Enabled || !strings.Contains(got.Body, "2. 出建议") {
		t.Fatalf("Get 回读不完整: %+v", got)
	}
	rows, err := s.List()
	if err != nil || len(rows) != 1 || rows[0].Name != "patrol-drift" {
		t.Fatalf("List=%v err=%v", rows, err)
	}
}

func TestFileStore_SetEnabledAndPromptSection(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Save(Entry{Name: "on-skill", Body: "1. 做 A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(Entry{Name: "off-skill", Enabled: true, Body: "1. 做 B"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetEnabled("off-skill", false); err != nil {
		t.Fatal(err)
	}
	sec := s.PromptSection(0)
	if !strings.Contains(sec, "on-skill") {
		t.Fatalf("启用技能应进注入段: %q", sec)
	}
	if strings.Contains(sec, "off-skill") {
		t.Fatalf("停用技能不得进注入段: %q", sec)
	}
	got, _ := s.Get("off-skill")
	if got.Enabled {
		t.Fatal("SetEnabled(false) 未落盘")
	}
	if _, err := s.SetEnabled("off-skill", true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.PromptSection(0), "off-skill") {
		t.Fatal("重新启用后应立刻回到注入段")
	}
}

func TestFileStore_DryRunDoesNotExecute(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Save(Entry{Name: "runbook", Body: "# 步骤\n1. 读状态\n2. 生成报告\n\n## 验收\n- 人看"}); err != nil {
		t.Fatal(err)
	}
	d, err := s.DryRun("runbook")
	if err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	if len(d.Steps) == 0 || d.Steps[0] != "读状态" {
		t.Fatalf("步骤投影=%v", d.Steps)
	}
	if !strings.Contains(d.Note, "dry-run") {
		t.Fatalf("试跑必须显式说明不执行: %q", d.Note)
	}
}

func TestFileStore_InvalidAndMissing(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Save(Entry{Name: "Bad Name", Body: "x"}); err == nil {
		t.Fatal("非法名称应拒绝")
	}
	if _, err := s.Save(Entry{Name: "empty", Body: "  "}); err == nil {
		t.Fatal("空正文应拒绝")
	}
	if _, err := s.Get("nope"); err != ErrNotFound {
		t.Fatalf("缺失技能 err=%v", err)
	}
	if _, err := s.DryRun("nope"); err != ErrNotFound {
		t.Fatalf("试跑缺失技能 err=%v", err)
	}
}

func TestFileStore_BrokenFileVisibleNotFaked(t *testing.T) {
	s := newTestStore(t)
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "broken.md"), []byte("---\nname: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, err := s.List()
	if err != nil || len(rows) != 1 {
		t.Fatalf("坏文件仍应出现在清单（带 parseError）: rows=%v err=%v", rows, err)
	}
	if rows[0].ParseError == "" {
		t.Fatal("坏文件必须带 parseError，不伪装成空技能")
	}
	if strings.Contains(s.PromptSection(0), "broken") {
		t.Fatal("坏文件不得进注入段")
	}
}

func TestDraft_FromRequirement(t *testing.T) {
	e := Draft("patrol-drift", "每天检查运行失败；出修复建议")
	if e.Name != "patrol-drift" || !e.Enabled || e.Source != "global" {
		t.Fatalf("草稿头=%+v", e)
	}
	for _, want := range []string{"## 适用场景", "## 触发条件", "## 步骤", "每天检查运行失败"} {
		if !strings.Contains(e.Body, want) {
			t.Fatalf("草稿缺 %q:\n%s", want, e.Body)
		}
	}
	if !ValidName("a1-b2") || ValidName("-bad") || ValidName("中文") {
		t.Fatal("名称规则不符")
	}
}
