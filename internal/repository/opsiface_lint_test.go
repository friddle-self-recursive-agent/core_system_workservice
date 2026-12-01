// opsiface_lint_test.go —— OpsInterface 类型完整性校验单测（#212；与 h5_lint_test.go 同族：
// 每个坏声明 fixture 必检出，合规对象零发现；R1/R2/R4 + 三方对账审计逐项覆盖）。
package repository

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const opsIfaceScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: opsiface-lint, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Interface, builtin: true, storage: "systems/builtin/<s>/interfaces/<name>.yaml"}
    - {kind: ConnectorOps, builtin: true, storage: "global/connector-ops/<name>.yaml | systems/<s>/connector-ops/<name>.yaml"}
    - {kind: ServiceDesc, builtin: true, storage: "systems/<name>/system.yaml"}
    - {kind: WorkService, builtin: true, storage: global/workservices/<name>/workservice.yaml}
`

func opsIfaceLint(t *testing.T, files map[string]string) ([]Finding, *OpsIfaceAudit) {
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
	sch, err := scheme.Load([]byte(opsIfaceScheme))
	if err != nil {
		t.Fatalf("载入 opsiface scheme: %v", err)
	}
	findings, audit, _, err := LintDocsReport(root, sch)
	if err != nil {
		t.Fatalf("LintDocsReport: %v", err)
	}
	return findings, audit
}

func ifaceGapHas(gs []IfaceGap, code, part string) bool {
	for _, g := range gs {
		if g.Code == code && strings.Contains(g.Detail, part) {
			return true
		}
	}
	return false
}

func opsIfaceHas(fs []Finding, code, part string) bool {
	for _, f := range fs {
		if f.Code == code && strings.Contains(f.Detail, part) {
			return true
		}
	}
	return false
}

// fixture 词形（对齐在册契约：systems/builtin/connector/interfaces/gh-issue.yaml 同构）。
func ifaceDoc(name, protoDoc, ops string) string {
	return "apiVersion: core/v1\nkind: Interface\nmetadata: {name: " + name + ", scope: builtin}\nspec:\n  version: v1\n  invocation: api\n  protocolDoc: \"" + protoDoc + "\"\n  ops:\n" + ops + "status: {}\n"
}

func opsDoc(name, implements, ops string) string {
	return "apiVersion: core/v1\nkind: ConnectorOps\nmetadata: {name: " + name + ", scope: global}\nspec:\n  workservice: ws-good\n  implements: " + implements + "\n  ops:\n" + ops
}

func wsDoc() string {
	return `apiVersion: core/v1
kind: WorkService
metadata: {name: ws-good, scope: global}
spec:
  tools:
    - {op: issue-list, idempotent: true, rollback: {policy: never, type: code, description: "只读"}}
    - {op: issue-get, idempotent: true, rollback: {policy: never, type: code, description: "只读"}}
    - {op: issue-comment, idempotent: false, rollback: {policy: ask, type: human, description: "外发"}}
    - {op: issue-display, idempotent: true, rollback: {policy: never, type: code, description: "只读投影"}}
    - {op: session-summary, idempotent: true, rollback: {policy: never, type: code, description: "只读"}}
    - {op: session-usage, idempotent: true, rollback: {policy: never, type: code, description: "只读"}}
`
}

func svcDoc(name, spec string) string {
	return "---\nname: " + name + "\ndocType: ServiceDesc\nscope: " + name + "\n---\n# " + name + "\n\n" + spec
}

func protoDocFile(name, iface string) string {
	return "---\ntitle: " + name + " 代码协议（OpsProtocol）\ndocType: OpsProtocol\nmetadata:\n  interface: \"Interface/builtin/connector/" + iface + "\"\n---\n# " + name + " 代码协议\n\n## channels\n\n| 通道 | invocation |\n|---|---|\n| api | api |\n\n## protocol\n\n- 回执词形见契约。\n"
}

func ifaceGHOps() string {
	return "    - {op: issue-list, idempotent: true}\n    - {op: issue-get, idempotent: true}\n    - {op: issue-comment, idempotent: false}\n    - {op: issue-display, idempotent: true}\n"
}

func ifaceStatOps() string {
	return "    - {op: session-summary, idempotent: true}\n    - {op: session-usage, idempotent: true}\n"
}

func opsGHOps() string {
	return "    - issue-list\n    - issue-get\n    - issue-comment\n    - issue-display\n"
}
func opsStatOps() string {
	return "    - session-summary\n    - session-usage\n"
}

// TestOpsIfaceZeroFindings 合规三方（gh-issue 全链 + session-stats provides 面）零发现 + 审计可见。
func TestOpsIfaceZeroFindings(t *testing.T) {
	fs, audit := opsIfaceLint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml":      wsDoc(),
		"systems/builtin/gh/interfaces/gh-issue.yaml":       ifaceDoc("gh-issue", "OpsProtocol/builtin/connector/gh-issue-protocol", ifaceGHOps()),
		"systems/builtin/gh/docs/gh-issue-protocol.md":      protoDocFile("gh-issue-protocol", "gh-issue"),
		"global/connector-ops/connectops-gh.yaml":           opsDoc("connectops-gh", "[Interface/builtin/connector/gh-issue]", opsGHOps()),
		"systems/builtin-gh/system.yaml":                    svcDoc("builtin-gh", "spec:\n  provides:\n    - {interface: gh-issue, version: v1, impl: ops}\n"),
		"systems/builtin-stat/system.yaml":                  svcDoc("builtin-stat", "spec:\n  requires:\n    - {interface: session-stats, level: disable}\n"),
		"systems/builtin/gh2/interfaces/session-stats.yaml": ifaceDoc("session-stats", "OpsProtocol/builtin/connector/session-stats-protocol", ifaceStatOps()),
		"systems/builtin/gh/docs/session-stats-protocol.md": protoDocFile("session-stats-protocol", "session-stats"),
		"global/connector-ops/connectops-magpie.yaml":       opsDoc("connectops-magpie", "[Interface/builtin/connector/session-stats]", opsStatOps()),
	})
	for _, f := range fs {
		t.Fatalf("合规对象零发现，得 %v", f)
	}
	if audit == nil || audit.Interfaces != 2 || audit.Implementers != 2 || audit.Consumers != 1 || audit.DisabledDeps != 1 {
		t.Fatalf("审计计数不符: %+v", audit)
	}
	if len(audit.SatisfiedBy) != 2 {
		t.Fatalf("满足链行数不符: %+v", audit.SatisfiedBy)
	}
}

// TestOpsIfaceR1Implements R1：implements 指向不在册 Interface + ops 覆盖缺口（可多不可少）。
func TestOpsIfaceR1Implements(t *testing.T) {
	fs, _ := opsIfaceLint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": wsDoc(),
		"systems/builtin/gh/interfaces/gh-issue.yaml":  ifaceDoc("gh-issue", "OpsProtocol/builtin/connector/gh-issue-protocol", ifaceGHOps()),
		"systems/builtin/gh/docs/gh-issue-protocol.md": protoDocFile("gh-issue-protocol", "gh-issue"),
		// 只实现 3/4 op（缺 issue-display）+ 指向不在册 no-such-iface。
		"global/connector-ops/connectops-gh.yaml": opsDoc("connectops-gh", "[Interface/builtin/connector/gh-issue, Interface/builtin/connector/no-such-iface]", "    - issue-list\n    - issue-get\n    - issue-comment\n"),
	})
	if !opsIfaceHas(fs, "iface-missing", "no-such-iface") {
		t.Fatalf("R1 不在册引用未检出: %+v", fs)
	}
	if !opsIfaceHas(fs, "iface-ops", "issue-display") {
		t.Fatalf("R1 ops 覆盖缺口未检出: %+v", fs)
	}
}

// TestOpsIfaceR4Protocol R4：implements 的 interface 无在册 OpsProtocol 文档=拒绝。
func TestOpsIfaceR4Protocol(t *testing.T) {
	fs, _ := opsIfaceLint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": wsDoc(),
		"systems/builtin/gh/interfaces/gh-issue.yaml":  ifaceDoc("gh-issue", "OpsProtocol/builtin/connector/gh-issue-protocol", ifaceGHOps()),
		// 协议文档缺席（R4）。
		"global/connector-ops/connectops-gh.yaml": opsDoc("connectops-gh", "[Interface/builtin/connector/gh-issue]", opsGHOps()),
	})
	if !opsIfaceHas(fs, "protocol-missing", "gh-issue-protocol") {
		t.Fatalf("R4 协议在册缺口未检出: %+v", fs)
	}
}

// TestConnectorOpsShapeGaps 写路径准入核心单点：implements 缺 op / 不在册 / 无 protocolDoc
// 同口径检出；Lint 对 protocolDoc 缺席不双报（接口形状闸已按接口路径报一次）。
func TestConnectorOpsShapeGaps(t *testing.T) {
	ifaces := map[string]InterfaceDecl{
		"gh-issue": {Name: "gh-issue", ProtocolDoc: "OpsProtocol/x", Ops: []string{"issue-list", "issue-get"}},
		"noproto":  {Name: "noproto", Ops: []string{"issue-list"}},
	}
	od := ConnectorOpsDecl{Path: "global/connector-ops/c.yaml", Name: "c", Implements: []string{"Interface/builtin/connector/gh-issue"}, Ops: []string{"issue-list"}}
	gaps := ConnectorOpsShapeGaps(od, ifaces)
	if !ifaceGapHas(gaps, "iface-ops", "issue-get") {
		t.Fatalf("准入核心应检出缺 op: %+v", gaps)
	}
	od.Implements = []string{"Interface/builtin/connector/noproto"}
	od.Ops = []string{"issue-list"}
	gaps = ConnectorOpsShapeGaps(od, ifaces)
	if !ifaceGapHas(gaps, "protocol-missing", "noproto") {
		t.Fatalf("准入核心应检出无 protocolDoc: %+v", gaps)
	}
	od.Implements = []string{"Interface/builtin/connector/no-such"}
	gaps = ConnectorOpsShapeGaps(od, ifaces)
	if !ifaceGapHas(gaps, "iface-missing", "no-such") {
		t.Fatalf("准入核心应检出不在册: %+v", gaps)
	}
}

// TestOpsIfaceR2Requires R2：must 无满足者=拒绝；provides/implements 满足=过；optional/disable 跳过。
func TestOpsIfaceR2Requires(t *testing.T) {
	base := func() map[string]string {
		return map[string]string{
			"global/workservices/ws-good/workservice.yaml":      wsDoc(),
			"systems/builtin/gh2/interfaces/session-stats.yaml": ifaceDoc("session-stats", "OpsProtocol/builtin/connector/session-stats-protocol", ifaceStatOps()),
			"systems/builtin/gh/docs/session-stats-protocol.md": protoDocFile("session-stats-protocol", "session-stats"),
			"global/connector-ops/connectops-magpie.yaml":       opsDoc("connectops-magpie", "[Interface/builtin/connector/session-stats]", opsStatOps()),
		}
	}
	files := base()
	files["systems/builtin-stat/system.yaml"] = svcDoc("builtin-stat", "spec:\n  requires:\n    - {interface: session-stats, level: must}\n    - {interface: no-provide, level: optional}\n")
	fs, audit := opsIfaceLint(t, files)
	if len(fs) != 0 {
		t.Fatalf("implements 满足者可达时零发现，得 %+v", fs)
	}
	if audit.MustDeps != 1 || audit.MustUnsat != 0 || audit.OptionalDeps != 1 {
		t.Fatalf("审计计数不符: %+v", audit)
	}
	// 实现者缺席 → must 未满足。
	files = base()
	files["global/connector-ops/connectops-magpie.yaml"] = opsDoc("connectops-magpie", "[]", opsStatOps())
	files["systems/builtin-stat/system.yaml"] = svcDoc("builtin-stat", "spec:\n  requires:\n    - {interface: session-stats, level: must}\n")
	fs, audit = opsIfaceLint(t, files)
	if !opsIfaceHas(fs, "requires-unsatisfied", "session-stats") {
		t.Fatalf("R2 must 未满足未检出: %+v", fs)
	}
	if audit.MustUnsat != 1 {
		t.Fatalf("MustUnsat 计数不符: %+v", audit)
	}
	// provides 面（impl=builtin）同样满足。
	files = base()
	files["global/connector-ops/connectops-magpie.yaml"] = opsDoc("connectops-magpie", "[]", opsStatOps())
	files["systems/builtin-stat/system.yaml"] = svcDoc("builtin-stat", "spec:\n  provides:\n    - {interface: session-stats, impl: builtin}\n  requires:\n    - {interface: session-stats, level: must}\n")
	fs, _ = opsIfaceLint(t, files)
	if len(fs) != 0 {
		t.Fatalf("provides 满足者可达时零发现，得 %+v", fs)
	}
	// requires 引用词形态（Interface/... 全 ref）与 provides/implements 裸名同源归一。
	files = base()
	files["systems/builtin-stat/system.yaml"] = svcDoc("builtin-stat", "spec:\n  requires:\n    - {interface: Interface/builtin/connector/session-stats, level: must}\n")
	fs, _ = opsIfaceLint(t, files)
	if len(fs) != 0 {
		t.Fatalf("requires ref 词形应按归一命中满足者，得 %+v", fs)
	}
}

// TestOpsIfaceR2InvalidProvideNotSatisfier provides impl 词形非法=不冒充满足者（R2
// 「provides ∧ impl 合法」——与写路径 ListIfaceSatisfiers 过滤同口径）。
func TestOpsIfaceR2InvalidProvideNotSatisfier(t *testing.T) {
	fs, _ := opsIfaceLint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": wsDoc(),
		"systems/builtin-gh/system.yaml":               svcDoc("builtin-gh", "spec:\n  provides:\n    - {interface: gh-issue, impl: carrier}\n  requires:\n    - {interface: gh-issue, level: must}\n"),
	})
	if !opsIfaceHas(fs, "provides-lexeme", "carrier") {
		t.Fatalf("provides impl 词形闸未检出: %+v", fs)
	}
	if !opsIfaceHas(fs, "requires-unsatisfied", "gh-issue") {
		t.Fatalf("非法 impl 不应满足 must 依赖: %+v", fs)
	}
}

// TestOpsIfaceShape 形状闸：invocation 词形 / provides impl 词形 / requires level 词形。
func TestOpsIfaceShape(t *testing.T) {
	badIface := strings.Replace(ifaceDoc("gh-issue", "x", ifaceGHOps()), "invocation: api", "invocation: carrier-pigeon", 1)
	fs, _ := opsIfaceLint(t, map[string]string{
		"global/workservices/ws-good/workservice.yaml": wsDoc(),
		"systems/builtin/gh/interfaces/gh-issue.yaml":  badIface,
		"systems/builtin-gh/system.yaml":               svcDoc("builtin-gh", "spec:\n  provides:\n    - {interface: gh-issue, impl: carrier}\n  requires:\n    - {interface: gh-issue, level: sometimes}\n"),
	})
	if !opsIfaceHas(fs, "iface-invocation", "carrier-pigeon") {
		t.Fatalf("invocation 词形闸未检出: %+v", fs)
	}
	if !opsIfaceHas(fs, "provides-lexeme", "carrier") {
		t.Fatalf("provides impl 词形闸未检出: %+v", fs)
	}
	if !opsIfaceHas(fs, "requires-level", "sometimes") {
		t.Fatalf("requires level 词形闸未检出: %+v", fs)
	}
}

// TestParseServiceIfaceBodySpec md 体 spec 块解析（frontmatter 无 spec 的存量词形）。
func TestParseServiceIfaceBodySpec(t *testing.T) {
	sd, err := ParseServiceIfaceDecl([]byte(svcDoc("builtin-x", "spec:\n  requires:\n    - {interface: gh-issue, level: must}\n  provides:\n    - {ops: gitfs, provider: gitfs}\n")))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(sd.Requires) != 1 || sd.Requires[0].Interface != "gh-issue" || sd.Requires[0].Level != "must" {
		t.Fatalf("requires 投影不符: %+v", sd)
	}
	if len(sd.Provides) != 0 { // ops 型 provides 非接口词形——不在投影内
		t.Fatalf("ops 型 provides 不应入接口投影: %+v", sd)
	}
}
