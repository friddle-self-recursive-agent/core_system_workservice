// h5_lint_test.go —— H5 rollback 声明闸 + M13 ConnectorOps 声明闸的检出/零误报单测
// （与 lint_test.go 五闸同族：每个坏声明 fixture 必检出，合规对象零发现）。
package repository

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const h5LintScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: h5-lint, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: WorkService, builtin: true, storage: global/workservices/<name>/workservice.yaml}
    - {kind: ConnectorOps, builtin: true, storage: "global/connector-ops/<name>.yaml | systems/<s>/connector-ops/<name>.yaml"}
`

func h5Lint(t *testing.T, files map[string]string) []Finding {
	t.Helper()
	root := t.TempDir()
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("建目录 %q: %v", p, err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatalf("写 %q: %v", p, err)
		}
	}
	sch, err := scheme.Load([]byte(h5LintScheme))
	if err != nil {
		t.Fatalf("载入 h5 scheme: %v", err)
	}
	findings, _, err := LintDocs(root, sch)
	if err != nil {
		t.Fatalf("LintDocs: %v", err)
	}
	return findings
}

func h5WS(tools string) string {
	return `apiVersion: core/v1
kind: WorkService
metadata: {name: ws-good, scope: global}
spec:
  tools:
` + tools
}

func h5Ops(name, ws, ops string) string {
	return `apiVersion: core/v1
kind: ConnectorOps
metadata: {name: ` + name + `, scope: global}
spec:
  workservice: ` + ws + `
  ops: ` + ops + "\n"
}

func h5HasCode(fs []Finding, code, part string) bool {
	for _, f := range fs {
		if f.Code == code && strings.Contains(f.Detail, part) {
			return true
		}
	}
	return false
}

func TestH5RollbackDeclaredZeroFindings(t *testing.T) {
	f := h5Lint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": h5WS(`    - {op: checkout, idempotent: true, rollback: {policy: never, type: code, description: "只读检出，无需回滚"}}
    - {op: send-mail, idempotent: false, undo: none, rollback: {policy: never, type: irreversible, description: "外发不可撤回，失败按通知补救"}}
    - {op: release, idempotent: false, rollback: {policy: ask, type: agent, docRef: "docs/rollback.md#prod", description: "按 Runbook 回退"}}`),
	})
	if len(f) != 0 {
		t.Fatalf("合规 rollback 声明应零发现，得 %v", f)
	}
}

func TestH5IrreversibleMissingDescription(t *testing.T) {
	f := h5Lint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": h5WS(`    - {op: send-mail, idempotent: false, rollback: {policy: never, type: irreversible}}`),
	})
	if !h5HasCode(f, "rollback-doc", "必填 description") {
		t.Fatalf("irreversible 无 description 未被检出：%v", f)
	}
}

func TestH5UndoNoneWithoutRollback(t *testing.T) {
	f := h5Lint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": h5WS(`    - {op: destroy, idempotent: false, undo: none}`),
	})
	if !h5HasCode(f, "rollback-doc", "rollback 声明缺席") {
		t.Fatalf("undo:none 无 rollback 未被检出：%v", f)
	}
}

func TestH5NonIdempotentWithoutRollback(t *testing.T) {
	f := h5Lint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": h5WS(`    - {op: deploy, idempotent: false}`),
	})
	if !h5HasCode(f, "rollback-missing", "未声明 rollback") {
		t.Fatalf("非幂等写 op 无 rollback 未被检出：%v", f)
	}
}

func TestH5RollbackEnumDrift(t *testing.T) {
	f := h5Lint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": h5WS(`    - {op: deploy, idempotent: false, rollback: {policy: sometimes, type: magic, description: "x"}}`),
	})
	if !h5HasCode(f, "rollback-value", "policy") || !h5HasCode(f, "rollback-value", "type") {
		t.Fatalf("枚举漂移未被检出：%v", f)
	}
}

func TestH5RollbackDocOrRefRequired(t *testing.T) {
	f := h5Lint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": h5WS(`    - {op: release, idempotent: false, rollback: {policy: auto, type: code}}`),
	})
	if !h5HasCode(f, "rollback-doc", "必填 description 或 docRef") {
		t.Fatalf("policy!=never+type!=irreversible 无文档未被检出：%v", f)
	}
}

func TestM13ConnectorOpsZeroFindings(t *testing.T) {
	f := h5Lint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": h5WS(`    - {op: checkout, idempotent: true, rollback: {policy: never, type: code, description: "只读检出"}}
    - {op: build-status, idempotent: true, rollback: {policy: optional, type: code, description: "覆盖回写"}}`),
		"global/connector-ops/ops-good.yaml": h5Ops("ops-good", "ws-good", "[checkout, build-status]"),
	})
	if len(f) != 0 {
		t.Fatalf("合规 ConnectorOps 应零发现，得 %v", f)
	}
}

func TestM13ConnectorOpsNotRegisteredWorkservice(t *testing.T) {
	f := h5Lint(t, map[string]string{
		"global/connector-ops/ops-bad.yaml": h5Ops("ops-bad", "ws-ghost", "[checkout]"),
	})
	if !h5HasCode(f, "connector-ref", "未对上在册 WorkService") {
		t.Fatalf("workserviceRef 不在册未被检出：%v", f)
	}
}

func TestM13ConnectorOpsBeyondTools(t *testing.T) {
	f := h5Lint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": h5WS(`    - {op: checkout, idempotent: true, rollback: {policy: never, type: code, description: "只读检出"}}`),
		"global/connector-ops/ops-bad.yaml":            h5Ops("ops-bad", "ws-good", "[checkout, ghost]"),
	})
	if !h5HasCode(f, "connector-ops", "ghost") {
		t.Fatalf("ops 越出 tools 未被检出：%v", f)
	}
}

func TestM13RefPrefixNormalized(t *testing.T) {
	f := h5Lint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": h5WS(`    - {op: checkout, idempotent: true, rollback: {policy: never, type: code, description: "只读检出"}}`),
		"global/connector-ops/ops-ok.yaml":             h5Ops("ops-ok", "ref/ws-good", "[checkout]"),
	})
	if len(f) != 0 {
		t.Fatalf("ref/ 前缀应归一后命中在册 WorkService：%v", f)
	}
}
