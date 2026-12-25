// tasktemplate_admit_test.go —— TaskTemplate apply 准入：合法契约入库、缺字段/坏占位拒绝。
package apply

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const taskTemplateScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: TaskTemplate, builtin: true, storage: global/task-templates/<name>.yaml}
  eventTypes:
    - {type: SystemChannel, source: core, defaultLevel: info, route: owner-workflow}
`

func newTaskTemplateWorld(t *testing.T) *world {
	t.Helper()
	sch, err := scheme.Load([]byte(taskTemplateScheme))
	if err != nil {
		t.Fatalf("载入 scheme: %v", err)
	}
	dir := t.TempDir()
	ops, err := opslog.OpenSQLite(dir + "/ops.db")
	if err != nil {
		t.Fatalf("ops DB: %v", err)
	}
	t.Cleanup(func() { _ = ops.Close() })
	repo, err := repository.NewGit(dir, sch, &repository.Options{Ops: ops, WatchInterval: 10 * time.Millisecond})
	if err != nil {
		t.Fatalf("git 后端: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	bus := eventbus.NewBus(&eventbus.Options{Ops: ops, DedupWindow: 50 * time.Millisecond})
	return &world{repo: repo, ops: ops, bus: bus, engine: &Engine{
		Sch: sch, Repo: repo, Bus: bus, Ops: ops,
		Perm:    permission.NewLoadedSystem(),
		Subject: permission.Subject{User: "agent:test", Roles: []string{permission.DefaultAdmin}},
	}}
}

func taskTemplateContent(spec string) []byte {
	return []byte("apiVersion: core/v1\nkind: TaskTemplate\nmetadata: {name: pilot-task, scope: global}\nspec:\n" + spec + "\n")
}

func TestTaskTemplateAdmit_Accepted(t *testing.T) {
	w := newTaskTemplateWorld(t)
	spec := "  fields:\n      - {key: repo, required: true, type: string}\n  outputs:\n      - {key: verdict, required: true, type: enum, values: [done, blocked]}\n  promptTemplate: \"仓库 {repo}\""
	obj := &repository.Object{Kind: "TaskTemplate", Scope: "global", Name: "pilot-task", Content: taskTemplateContent(spec)}
	if _, err := w.engine.Apply(context.Background(), obj, Options{FieldManager: "test:tt"}); err != nil {
		t.Fatalf("合法契约应入库: %v", err)
	}
}

func TestTaskTemplateAdmit_BadPlaceholderRejected(t *testing.T) {
	w := newTaskTemplateWorld(t)
	spec := "  fields:\n      - {key: repo, required: true, type: string}\n  promptTemplate: \"仓库 {ghost}\""
	obj := &repository.Object{Kind: "TaskTemplate", Scope: "global", Name: "pilot-task", Content: taskTemplateContent(spec)}
	_, err := w.engine.Apply(context.Background(), obj, Options{FieldManager: "test:tt"})
	if err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("未声明占位符应拒绝: %v", err)
	}
}

func TestTaskTemplateAdmit_BadEnumRejected(t *testing.T) {
	w := newTaskTemplateWorld(t)
	spec := "  fields:\n      - {key: level, type: enum}\n  outputs:\n      - {key: verdict, required: true, type: enum, values: [done]}"
	obj := &repository.Object{Kind: "TaskTemplate", Scope: "global", Name: "pilot-task", Content: taskTemplateContent(spec)}
	_, err := w.engine.Apply(context.Background(), obj, Options{FieldManager: "test:tt"})
	if err == nil || !strings.Contains(err.Error(), "values") {
		t.Fatalf("枚举缺取值应拒绝: %v", err)
	}
}
