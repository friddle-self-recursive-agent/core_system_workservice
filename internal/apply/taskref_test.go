// taskref_test.go —— #144 Task 写面关联锚非阻断警告（sourceRef/ownerRefs/touches 全空）：
// 警告只随回执携带、不拦落库；任一锚在册即零警告；非 Task 对象零警告。
package apply

import (
	"strings"
	"testing"
)

const taskNoRefDoc = `---
kind: Task
scope: global
name: bare
spec:
  title: 无锚任务
---
# 正文
`

func TestTaskRefWarningNonBlocking(t *testing.T) {
	w := taskRefWarning("Task", []byte(taskNoRefDoc))
	if !strings.Contains(w, "sourceRef") || !strings.Contains(w, "不阻断") {
		t.Fatalf("关联锚全空应携带非阻断警告，得 %q", w)
	}
	withSourceRef := strings.Replace(taskNoRefDoc, "  title: 无锚任务", "  title: 有锚任务\n  sourceRef: issue/16", 1)
	if got := taskRefWarning("Task", []byte(withSourceRef)); got != "" {
		t.Fatalf("sourceRef 在册应零警告，得 %q", got)
	}
	withOwner := strings.Replace(taskNoRefDoc, "  title: 无锚任务", "  title: 有锚任务\n  ownerRefs: [Agent/global/core-headless]", 1)
	if got := taskRefWarning("Task", []byte(withOwner)); got != "" {
		t.Fatalf("ownerRefs 在册应零警告，得 %q", got)
	}
	withTouches := strings.Replace(taskNoRefDoc, "  title: 无锚任务", "  title: 有锚任务\n  touches: {objects: [Doc/global/plan]}", 1)
	if got := taskRefWarning("Task", []byte(withTouches)); got != "" {
		t.Fatalf("touches 在册应零警告，得 %q", got)
	}
	if got := taskRefWarning("Agent", []byte(taskNoRefDoc)); got != "" {
		t.Fatalf("非 Task 对象零警告，得 %q", got)
	}
}
