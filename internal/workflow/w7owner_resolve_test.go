// w7owner_resolve_test.go —— issue #102 四层兜底解析单测：逐层命中、逐层缺席、
// 绑定用户缺失诚实降级、兜底失败 dead-letter+warn、DispatchRequested/审批/决策投影。
package workflow

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// ownerDepsFixture 逐层可控的 deps（默认全层在位：spec.owner=空、holders 一人、通道一封）。
func ownerDepsFixture() OwnerDeps {
	return OwnerDeps{
		SpecOwner: SpecOwnerFunc(func(wf string) string {
			if wf == "wf-with-owner" {
				return "Agent/systems/devops/lead"
			}
			return ""
		}),
		RoleHolders: func(role string) []string {
			if role == OwnerAdminRole {
				return []string{"user-alice"}
			}
			return nil
		},
		UserChannels: func(user string) []string {
			if user == "user-alice" {
				return []string{"notification/mail-alice"}
			}
			return nil
		},
		Wired: func(executor string) bool {
			return executor == ExecAgent || executor == ExecWorkflow
		},
	}
}

// TestW7OwnerLayer1Explicit 第一层显式 owner 命中=primary、不兜底、wired 随主执行面。
func TestW7OwnerLayer1Explicit(t *testing.T) {
	req := OwnerRequest{Involved: "Doc/devops/design", ExplicitOwner: "Agent/systems/devops/lead",
		EventType: "DocApplied", Executor: ExecWorkflow}
	res := ResolveOwner(req, ownerDepsFixture())
	if res.Owner != "Agent/systems/devops/lead" || res.Basis != OwnerBasisExplicit {
		t.Fatalf("显式 owner 应命中第一层: %+v", res)
	}
	if res.FallbackUsed || res.DispatchPath != DispatchPathPrimary || res.Target != "Agent/systems/devops/lead" {
		t.Fatalf("primary 不应兜底: %+v", res)
	}
	if !res.Wired {
		t.Fatal("主执行面=workflow 且已接线，wired 应 true")
	}
	if len(res.Layers) != 1 || res.Layers[0].Status != OwnerLayerHit {
		t.Fatalf("首层命中即停，轨迹应 1 行 hit: %+v", res.Layers)
	}
}

// TestW7OwnerLayer2SpecOwner 第二层 spec.owner 命中=primary（有 owner 的 DocApplied 不误兜底）。
func TestW7OwnerLayer2SpecOwner(t *testing.T) {
	req := OwnerRequest{Involved: "Doc/devops/design", Workflow: "wf-with-owner",
		EventType: "DocApplied", Executor: ExecWorkflow}
	res := ResolveOwner(req, ownerDepsFixture())
	if res.Owner != "Agent/systems/devops/lead" || res.Basis != OwnerBasisSpecOwner {
		t.Fatalf("spec.owner 应命中第二层: %+v", res)
	}
	if res.FallbackUsed || res.DispatchPath != DispatchPathPrimary {
		t.Fatalf("spec.owner 命中不应兜底: %+v", res)
	}
	if len(res.Layers) != 2 || res.Layers[0].Status != OwnerLayerAbsent || res.Layers[1].Status != OwnerLayerHit {
		t.Fatalf("轨迹应=显式缺席+spec.owner 命中: %+v", res.Layers)
	}
}

// TestW7OwnerLayer3RootAgentFallback 前两层全缺=第三层 root-agent 兜底（对齐验收 1/2）。
func TestW7OwnerLayer3RootAgentFallback(t *testing.T) {
	req := OwnerRequest{Involved: "Doc/devops/devops-service-design", Workflow: "core-workflow",
		EventType: "DocApplied", Executor: ExecWorkflow}
	res := ResolveOwner(req, ownerDepsFixture())
	if res.Owner != OwnerRootAgent || res.Basis != OwnerBasisRootAgent || res.Target != OwnerRootAgent {
		t.Fatalf("无 owner 应兜底到 root-agent: %+v", res)
	}
	if !res.FallbackUsed || res.DispatchPath != DispatchPathFallback {
		t.Fatalf("兜底路径/标记不符: %+v", res)
	}
	if !res.Wired {
		t.Fatal("root-agent 执行面=agent 且已接线，wired 应 true（验收 2）")
	}
	if res.HonestEmpty {
		t.Fatal("绑定用户在位时不应诚实空态")
	}
	// 第四层 cc：holder + 通道（对齐回评「能查到 holder 列表」）。
	if len(res.CC) != 1 || res.CC[0] != "user-alice" {
		t.Fatalf("cc 应含绑定用户: %+v", res.CC)
	}
	if len(res.Channels) != 1 || res.Channels[0] != "notification/mail-alice" {
		t.Fatalf("通道应解析到通知通道: %+v", res.Channels)
	}
	if len(res.Layers) != 4 || res.Layers[2].Status != OwnerLayerHit || res.Layers[3].Status != OwnerLayerHit {
		t.Fatalf("四层轨迹应=两缺席+root 命中+绑定用户命中: %+v", res.Layers)
	}
}

// TestW7OwnerLayer4NoHolders 绑定用户缺失（holders 空）=诚实零外发仅页面可见，不静默不外发。
func TestW7OwnerLayer4NoHolders(t *testing.T) {
	deps := ownerDepsFixture()
	deps.RoleHolders = func(role string) []string { return nil } // role/global.admin 未绑定
	req := OwnerRequest{Involved: "Doc/devops/design", EventType: "DocApplied", Executor: ExecWorkflow}
	res := ResolveOwner(req, deps)
	if res.DispatchPath != DispatchPathFallback || res.Owner != OwnerRootAgent {
		t.Fatalf("绑定用户缺失仍应走 root-agent 兜底: %+v", res)
	}
	if !res.HonestEmpty || res.Warn == "" {
		t.Fatalf("绑定用户缺失应诚实空态+warn: %+v", res)
	}
	if len(res.CC) != 0 || len(res.Channels) != 0 {
		t.Fatalf("未绑定用户应零外发（空 cc/通道）: cc=%v ch=%v", res.CC, res.Channels)
	}
	if !strings.Contains(res.Warn, "零外发") {
		t.Fatalf("warn 应显式声明零外发: %q", res.Warn)
	}
	if len(res.Layers) != 4 || res.Layers[3].Status != OwnerLayerAbsent {
		t.Fatalf("第四层轨迹应 absent: %+v", res.Layers)
	}
}

// TestW7OwnerLayer4NoChannels holders 在位但通道未配置=诚实零外发（notification.md 规则 6）。
func TestW7OwnerLayer4NoChannels(t *testing.T) {
	deps := ownerDepsFixture()
	deps.UserChannels = func(user string) []string { return nil }
	req := OwnerRequest{Involved: "Doc/devops/design", EventType: "DocApplied"}
	res := ResolveOwner(req, deps)
	if !res.HonestEmpty || len(res.Channels) != 0 {
		t.Fatalf("通道未配置应诚实空态: %+v", res)
	}
	if len(res.CC) != 1 || res.CC[0] != "user-alice" {
		t.Fatalf("holder 列表仍应可查（回评验收）: %+v", res.CC)
	}
	if !strings.Contains(res.Warn, "通道") {
		t.Fatalf("warn 应说明通道未配置: %q", res.Warn)
	}
}

// TestW7OwnerNilDeps 全 nil deps=前两层缺席 + root 缺省可用 + 绑定用户诚实空（不 panic、不静默）。
func TestW7OwnerNilDeps(t *testing.T) {
	res := ResolveOwner(OwnerRequest{Involved: "Doc/devops/design", EventType: "DocApplied"}, OwnerDeps{})
	if res.DispatchPath != DispatchPathFallback || res.Owner != OwnerRootAgent {
		t.Fatalf("零 deps 仍应 root 兜底: %+v", res)
	}
	if !res.HonestEmpty || res.Warn == "" || res.Wired {
		t.Fatalf("零 deps 应诚实空态+wired=false: %+v", res)
	}
}

// TestW7OwnerFallbackFailDeadLetter root-agent 不可用=dead-letter + 显式 warn（兜底失败才死信，不静默）。
func TestW7OwnerFallbackFailDeadLetter(t *testing.T) {
	deps := ownerDepsFixture()
	deps.RootAvailable = func() bool { return false }
	res := ResolveOwner(OwnerRequest{Involved: "Doc/devops/design", EventType: "DocApplied"}, deps)
	if res.DispatchPath != DispatchPathDeadLetter || res.Target != DeadLetterRoute {
		t.Fatalf("兜底失败应 dead-letter: %+v", res)
	}
	if !res.FallbackUsed || res.Basis != OwnerBasisNone {
		t.Fatalf("兜底失败标记/依据不符: %+v", res)
	}
	if res.Warn == "" || !strings.Contains(res.Warn, "dead-letter") {
		t.Fatalf("dead-letter 必须显式 warn: %q", res.Warn)
	}
	if len(res.Layers) != 4 || res.Layers[3].Status != OwnerLayerSkipped {
		t.Fatalf("绑定用户应 skipped: %+v", res.Layers)
	}
}

// TestW7OwnerBuildDispatchRequested DispatchRequested 投影携带最终 owner 与依据（验收 2/3）。
func TestW7OwnerBuildDispatchRequested(t *testing.T) {
	req := OwnerRequest{Involved: "Doc/devops/design", EventType: "DocApplied", Executor: ExecWorkflow}
	res := ResolveOwner(req, ownerDepsFixture())
	v := BuildDispatchRequested(req, res, "evt-42", "owner-workflow")
	if v.Owner != OwnerRootAgent || v.OwnerBasis != OwnerBasisRootAgent || !v.FallbackUsed {
		t.Fatalf("DispatchRequested owner/依据不符: %+v", v)
	}
	if v.DispatchPath != DispatchPathFallback || v.Target != OwnerRootAgent {
		t.Fatalf("DispatchRequested 路径/目标不符: %+v", v)
	}
	if v.Exec.Executor != ExecAgent || v.Exec.Target != "root" || !v.Exec.Wired {
		t.Fatalf("兜底执行绑定应为 root-agent/agent/wired=true: %+v", v.Exec)
	}
	if v.Route != "owner-workflow" || v.EventID != "evt-42" {
		t.Fatalf("回执锚点不符: %+v", v)
	}
	if len(v.CC) != 1 || v.CC[0] != "user-alice" {
		t.Fatalf("DispatchRequested 应携带 holder: %+v", v.CC)
	}
}

// TestW7OwnerApprovalOwnerOf 审批投影与派发共用同一 owner 口径（不出现两套）。
func TestW7OwnerApprovalOwnerOf(t *testing.T) {
	req := OwnerRequest{Involved: "Doc/devops/design", Workflow: "wf-with-owner", EventType: "DocApplied"}
	res := ResolveOwner(req, ownerDepsFixture())
	v := ApprovalOwnerOf(res)
	if v.Owner != "Agent/systems/devops/lead" || v.OwnerBasis != OwnerBasisSpecOwner || v.FallbackUsed {
		t.Fatalf("审批 owner 应与派发一致: %+v", v)
	}
}

// TestW7OwnerEnrichResolve 决策投影追加 owner 兜底（验收 2：dispatchPath=fallback ∧ target=root-agent ∧ wired=true）。
func TestW7OwnerEnrichResolve(t *testing.T) {
	d := DispatchDecision{Matched: true, Route: "owner-workflow", Row: 0,
		Exec: ExecutorBinding{Executor: ExecWorkflow, Target: "owner", Wired: true}}
	req := OwnerRequest{Involved: "Doc/devops/design", EventType: "DocApplied"}
	p := EnrichResolveWithOwner(d, req, ownerDepsFixture())
	if p.DispatchPath != DispatchPathFallback || !p.FallbackUsed || p.Owner != OwnerRootAgent {
		t.Fatalf("兜底投影不符: %+v", p)
	}
	if p.Execution.Executor != ExecAgent || p.Execution.Target != OwnerRootAgent || !p.Execution.Wired {
		t.Fatalf("兜底执行投影应覆盖为 root-agent/agent/wired=true: %+v", p.Execution)
	}
	// primary 命中不覆盖主路执行绑定。
	req2 := OwnerRequest{Involved: "Doc/devops/design", ExplicitOwner: "Agent/global/lead", EventType: "DocApplied"}
	p2 := EnrichResolveWithOwner(d, req2, ownerDepsFixture())
	if p2.DispatchPath != DispatchPathPrimary || p2.Execution.Executor != ExecWorkflow || p2.Execution.Target != "owner" {
		t.Fatalf("primary 不应覆盖主路执行绑定: %+v", p2)
	}
}

// TestW7OwnerResolveWithOwner Hub 决策追加 owner 兜底投影（主 agent 集成入口）。
func TestW7OwnerResolveWithOwner(t *testing.T) {
	h := NewTriggerHub(nil)
	b := eventbus.NewBus(nil)
	stop := h.AttachDispatch(b, []scheme.DispatchRule{{On: "DocApplied", For: "owner:*", Dispatch: "owner-workflow"}})
	defer stop()
	h.WireExecutor(ExecWorkflow, ExecAgent)
	d, p := h.ResolveWithOwner("DocApplied", "Doc/devops/design", "core-workflow", "", ownerDepsFixture())
	if !d.Matched || d.Route != "owner-workflow" {
		t.Fatalf("原决策应不变: %+v", d)
	}
	if p.DispatchPath != DispatchPathFallback || p.Owner != OwnerRootAgent || !p.Execution.Wired {
		t.Fatalf("追加兜底投影不符: %+v", p)
	}
}

// TestW7OwnerSpecOwnerFuncNil nil 适配器=缺席（能力缺席不 panic）。
func TestW7OwnerSpecOwnerFuncNil(t *testing.T) {
	var f SpecOwnerFunc
	if got := f.OwnerOf("any"); got != "" {
		t.Fatalf("nil SpecOwnerFunc 应空串，得 %q", got)
	}
}

// TestW7OwnerDedupe 保序去重（holder/通道折叠）。
func TestW7OwnerDedupe(t *testing.T) {
	got := dedupeOwnerStrings([]string{" a ", "b", "a", "", "  ", "c"})
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("保序去重不符: %v", got)
	}
}
