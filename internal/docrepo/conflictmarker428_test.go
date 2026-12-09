// conflictmarker428_test.go —— issue #428 回归：Apply 冲突标记闸。
//   - 含 `<<<<<<< `/`======= `/`>>>>>>> ` 冲突原文词形的落稿内容 → 拒绝（词形可见：行号+词形）；
//   - 干净正文 / 仅 setext `=======` 标题线（无强信号）→ 放行（不误伤既有文档词形）；
//   - ApplySidecar 同闸（零第二写路径）；哨兵可 errors.Is 映射。
package docrepo

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
)

func TestDetectConflictMarkers428(t *testing.T) {
	hit := DetectConflictMarkers([]byte("line1\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> feature/x\nline7\n"))
	if len(hit) != 3 {
		t.Fatalf("三词形应全命中: %+v", hit)
	}
	if hit[0].Line != 2 || hit[0].Word != "<<<<<<<" || hit[1].Line != 4 || hit[1].Word != "=======" || hit[2].Line != 6 || hit[2].Word != ">>>>>>>" {
		t.Fatalf("词形/行号不符: %+v", hit)
	}
	if DetectConflictMarkers([]byte("# Title\n=======\n正文\n")) != nil {
		t.Fatal("仅 setext ======= 标题线（无强信号）不应命中")
	}
	if DetectConflictMarkers([]byte("干净正文\n")) != nil {
		t.Fatal("干净正文不应命中")
	}
	// 孤立 >>>>>>> 残骸（开始标记已被消费的半冲突）也算冲突原文。
	if got := DetectConflictMarkers([]byte("a\n>>>>>>> other\n")); len(got) != 1 {
		t.Fatalf("孤立 >>>>>>> 应命中: %+v", got)
	}
	// 8 个 = 不是 7 字符冲突词形（长分隔线不误伤）。
	if DetectConflictMarkers([]byte("========\n")) != nil {
		t.Fatal("8 个 = 非冲突词形不应命中")
	}
}

func Test428ApplyRejectsConflictContent(t *testing.T) {
	root := fixture(t, map[string]string{"concepts/workflow.md": "# workflow\n现存正文\n"})
	s, _ := NewSet("core_design=" + root)
	s.BindEngine(engine(true, &fakeBus{}, &fakeOps{}))
	ctx := context.Background()

	content := []byte("# workflow\n<<<<<<< HEAD\n正确侧\n=======\n错误侧\n>>>>>>> agent\n")
	_, err := s.Apply(ctx, ApplyRequest{
		Repo: "core_design", Path: "concepts/workflow.md", BaseSha: "",
		Content: content, FieldManager: "friddle", ReasonRef: "console:apply",
		Subject: &permission.Subject{User: "probe"},
	})
	if err == nil {
		t.Fatal("含冲突标记的落稿应被拒绝")
	}
	if !errors.Is(err, ErrConflictMarker) {
		t.Fatalf("应挂 ErrConflictMarker 哨兵: %v", err)
	}
	var cm *ConflictMarkerError
	if !errors.As(err, &cm) || len(cm.Markers) == 0 || cm.Markers[0].Line != 2 {
		t.Fatalf("拒绝应携词形可见 markers: %+v", err)
	}
	if !strings.Contains(err.Error(), "<<<<<<<") || !strings.Contains(err.Error(), "L2") {
		t.Fatalf("拒绝词面应含词形与行号: %v", err)
	}
	// 干净正文同路径放行（create 落盘成功=闸只拦冲突词形，不拦正常写）。
	res, err := s.Apply(ctx, ApplyRequest{
		Repo: "core_design", Path: "concepts/workflow-fix.md", BaseSha: "",
		Content: []byte("# workflow\n干净正文\n"), FieldManager: "friddle", ReasonRef: "console:apply",
		Subject: &permission.Subject{User: "probe"},
	})
	if err != nil || res.Action != "create" {
		t.Fatalf("干净正文应放行: res=%+v err=%v", res, err)
	}
}

func Test428ApplySidecarSameGate(t *testing.T) {
	root := fixture(t, map[string]string{"concepts/workflow.md": "# workflow\n现存正文\n"})
	s, _ := NewSet("core_design=" + root)
	s.BindEngine(engine(true, &fakeBus{}, &fakeOps{}))
	_, err := s.ApplySidecar(context.Background(), ApplyRequest{
		Repo: "core_design", Path: "concepts/workflow.md.metadatainfo", BaseSha: "",
		Content: []byte(">>>>>>> stray\n"), FieldManager: "friddle", ReasonRef: "console:apply",
		Subject: &permission.Subject{User: "probe"},
	})
	if !errors.Is(err, ErrConflictMarker) {
		t.Fatalf("侧车写路径应同闸拒绝: %v", err)
	}
}
