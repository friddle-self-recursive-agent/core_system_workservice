// scheme_mirror_464_test.go —— issue #464 scheme 镜像漂移收口闸：
// default_scheme.yaml（部署侧）声明面段 vs core_system/core/scheme.yaml（声明面权威）逐段语义对账。
// 字节比对已被 #464 裁定废弃（声明面=类型与契约，运行值=部署侧 overlay，T-PUB-01），
// 改为逐段语义对账：权威声明面 kind/docType 形态必须在部署侧注册表全覆盖；
// 部署侧 [runtime-only] 段（MirrorSource/RenderAdapter/Skill、machine Provider、permission 四态等）
// 允许超集存在，标注即可。
// TODO(#464 遗留)：跨仓字节/AST 级逐段对账需 CI 挂载 core_system 仓后升级为真双仓 diff。
package setup

import (
	"os"
	"strings"
	"testing"
)

// authoritativeKinds core/scheme.yaml（声明面权威）全量 kind 形态（#464 收口快照，2026-12-11）。
// 部署侧新增 kind 时：先回 core_system 补声明面，再同步本清单——防再漂移。
var authoritativeKinds = []string{
	"Scheme", "Scope", "DocType", "ServiceDesc", "ServiceInstance", "Agent",
	"WorkService", "Interface", "ConnectorOps", "Workflow", "Task", "ChatMode", "Proposal",
	"Provider", "Pool", "Selector", "Notification", "User", "UserBinding", "NotificationPreference",
	"Group", "Role", "Ref", "TaskScheme", "Template", "DocumentDiff",
	"WorkflowPlan", "VerifyReport", "AcceptanceDoc", "SessionLog",
	"NodeExecuteOps", "RenderAdapter",
}

func TestSchemeMirrorAuthoritativeKindCoverage(t *testing.T) {
	sch := loadDefaultScheme350(t)
	for _, k := range authoritativeKinds {
		if _, err := sch.Lookup(k); err != nil {
			t.Errorf("声明面权威 kind %q 未在部署侧注册表（镜像漂移复发，#464）: %v", k, err)
		}
	}
}

func TestSchemeMirrorAuthoritativeDocTypeCoverage(t *testing.T) {
	sch := loadDefaultScheme350(t)
	for _, d := range []string{"OpsProtocol", "AcceptanceDoc", "SkillDoc", "EnvironmentDoc", "NotesDoc", "DevDetailsDoc", "InternalAcceptance", "ExternalAcceptance", "UIAcceptance"} {
		if !sch.ReadAdmitted(d) {
			t.Errorf("声明面权威 docType %q 未在部署侧注册表（镜像漂移复发，#464）", d)
		}
	}
}

func TestSchemeMirrorRuntimeOnlyKindAnnotations(t *testing.T) {
	// [runtime-only] 段必须在文件头注记口径（T-PUB-01 overlay 纪律），防静默混入声明面权威。
	raw, err := os.ReadFile("default_scheme.yaml")
	if err != nil {
		t.Fatalf("读取 default_scheme.yaml: %v", err)
	}
	if cnt := strings.Count(string(raw), "[runtime-only]"); cnt < 10 {
		t.Errorf("[runtime-only] 标注数 %d < 10——部署侧 overlay 口径未显式标注（T-PUB-01）", cnt)
	}
}

func TestSchemeMirrorProductBoundary(t *testing.T) {
	sch := loadDefaultScheme350(t)
	for _, k := range sch.Spec.Kinds {
		if !k.Builtin {
			t.Errorf("application kind %s in default Scheme", k.Name)
		}
	}
}
