// rungovernance_test.go —— spec.runtime.runGovernance 解析面（issue #270 B1；2026-12-17
// 用户令「没有 env 不读 env」——env 兜底兼容窗口关闭，全表 scheme 声明 > 缺省单源）。
package scheme

import (
	"testing"
	"time"
)

func govScheme(t *testing.T, yamlSrc string) *Scheme {
	t.Helper()
	s, err := Load([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("装载 scheme 失败: %v", err)
	}
	return s
}

func TestRunGovernanceDefaultsZeroFlip(t *testing.T) {
	// 无声明无 env（测试进程不带 CORE_* 治理 env）=全缺省，与迁移前行为面同值。
	got := govScheme(t, "apiVersion: v1\nkind: Scheme\nmetadata: {name: t, version: \"1\"}\nspec: {version: \"1\", kinds: [{kind: Scheme, storage: git}]}\n").RunGovernance()
	want := RunGovernanceDefaults()
	if got != want {
		t.Fatalf("缺省=%+v，期望 %+v", got, want)
	}
	if got.SweepArchiveDays != 0 {
		t.Fatalf("默认应保留 Run，实际 %d 天", got.SweepArchiveDays)
	}
	if got.SweepApply || got.IngestSemanticDedup {
		t.Errorf("安全形态缺省应为 false：apply=%v dedup=%v", got.SweepApply, got.IngestSemanticDedup)
	}
	if got.SweepStuckTTL != 6*time.Hour || got.NodeExecuteTimeout != 5*time.Minute {
		t.Errorf("缺省 TTL/预算不符：%v/%v", got.SweepStuckTTL, got.NodeExecuteTimeout)
	}
}

func TestRunGovernanceSchemeDeclaration(t *testing.T) {
	// 2026-12-17 用户令：env 形态作废——声明生效、未声明字段落缺省（不读 env）。
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      sweep: {stuckTTL: 12h, archiveDays: 3}
      nodeExecute: {timeout: 10m}
`)
	got := s.RunGovernance()
	if got.SweepStuckTTL != 12*time.Hour {
		t.Errorf("scheme 声明被 env 覆盖：%v，期望 12h", got.SweepStuckTTL)
	}
	if got.NodeExecuteTimeout != 10*time.Minute {
		t.Errorf("scheme 声明被 env 覆盖：%v，期望 10m", got.NodeExecuteTimeout)
	}
	if got.SweepArchiveDays != 3 {
		t.Errorf("archiveDays=%d，期望 3", got.SweepArchiveDays)
	}
	// 未声明字段=缺省（不读 env——env 形态作废）。
	if got.SweepApply {
		t.Errorf("apply 应落安全缺省 false（env 形态已作废）")
	}
	if got.NodeExecuteTimeout != 10*time.Minute {
		t.Errorf("nodeExecute.timeout=%v，期望 10m", got.NodeExecuteTimeout)
	}
}

func TestRunGovernanceNilSchemePureDefaults(t *testing.T) {
	// 2026-12-17 用户令：nil scheme=纯缺省（零 env 读点——env 形态作废）。
	var s *Scheme
	got := s.RunGovernance()
	want := RunGovernanceDefaults()
	if got != want {
		t.Errorf("nil scheme 应落纯缺省：%+v，期望 %+v", got, want)
	}
}

func TestRunGovernanceMalformedFallsBack(t *testing.T) {
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      sweep: {stuckTTL: "not-a-duration", archiveDays: 0}
      runRate: {max: 0}
`)
	got := s.RunGovernance()
	if got.SweepStuckTTL != 6*time.Hour {
		t.Errorf("形态残缺应回落缺省：%v", got.SweepStuckTTL)
	}
	if got.SweepArchiveDays != 0 {
		t.Errorf("archiveDays=0 是合法声明（关归档），得到 %d", got.SweepArchiveDays)
	}
	if got.RunRateMax != 0 {
		t.Errorf("runRate.max=0 是合法声明（关断限速），得到 %d", got.RunRateMax)
	}
}

func TestRunGovernanceFullDeclaration(t *testing.T) {
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      manualControls: {pause: false, resumeFailed: true, fork: false}
      sweep: {apply: true, archiveDays: 14, stuckTTL: 8h}
      runRate: {max: 100, window: 30s}
      nodeExecute: {timeout: 15m}
      agentCli: {sessionTimeout: 4h, suspendTimeout: 4h30m}
      stall: {timeout: 90m}
      ingest: {semanticDedup: true}
`)
	got := s.RunGovernance()
	want := RunGovernanceConfig{
		ResumeFailed: true,
		SweepApply:   true, SweepArchiveDays: 14, SweepStuckTTL: 8 * time.Hour,
		RunRateMax: 100, RunRateWindow: 30 * time.Second,
		NodeExecuteTimeout: 15 * time.Minute, ServiceSuspendTimeout: 30 * time.Minute,
		ServiceProbeInterval: 5 * time.Minute, // #337：缺省 5m 零翻转（未声明=缺省不发明）
		// #363：预算档缺省（未声明=声明面缺省，不发明零值）。
		ServiceBudgetDefault: 60 * time.Minute, ServiceBudgetLarge: 120 * time.Minute,
		ServiceBudgetLargeFiles: 8, ServiceBudgetLargeMinutes: 60, ServiceBudgetP75Window: 7 * 24 * time.Hour,
		// #544：agent-cli 会话预算（声明覆盖缺省 6h；suspendTimeout 须 > sessionTimeout）。
		AgentCLISessionTimeout: 4 * time.Hour, AgentCLISuspendTimeout: 4*time.Hour + 30*time.Minute,
		// #545：复核计划进度超时（本段未声明=缺省 3h 不发明零值）。
		AgentCLIReviewTimeout: 3 * time.Hour,
		IngestSemanticDedup: true,
		// #413 第 7 项：冲刺段缺省（enabled=false 零翻转；间隔/并发是缺省值非零值）。
		SprintEnabled: false, SprintTickInterval: 5 * time.Minute, SprintFanoutMaxConcurrent: 6,
		// #544：停滞兜底闸（声明覆盖缺省 30m）。
		SuspendedStallTimeout: 90 * time.Minute,
	}
	if got != want {
		t.Fatalf("全段声明解析=%+v，期望 %+v", got, want)
	}
}

// TestAgentCLISessionTimeoutDefaults #544：agentCli 段缺席=缺省 6h/20m 零翻转；只声明
// sessionTimeout 时 suspendTimeout 仍走缺省 20m（叶子独立）。
func TestAgentCLISessionTimeoutDefaults(t *testing.T) {
	empty := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
`)
	got := empty.RunGovernance()
	if got.AgentCLISessionTimeout != 6*time.Hour || got.AgentCLISuspendTimeout != 20*time.Minute {
		t.Fatalf("缺省应为 6h/20m，得到 %v/%v", got.AgentCLISessionTimeout, got.AgentCLISuspendTimeout)
	}
	// #545：复核计划进度超时缺省 3h（叶子独立——agentCli 段缺席同样成立）。
	if got.AgentCLIReviewTimeout != 3*time.Hour {
		t.Fatalf("reviewTimeout 缺省应为 3h，得到 %v", got.AgentCLIReviewTimeout)
	}
	onlySession := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t2, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      agentCli: {sessionTimeout: 2h, reviewTimeout: 45m}
`)
	if d := onlySession.RunGovernance().AgentCLIReviewTimeout; d != 45*time.Minute {
		t.Fatalf("reviewTimeout 声明应生效，得到 %v", d)
	}
	if d := onlySession.RunGovernance().AgentCLISuspendTimeout; d != 20*time.Minute {
		t.Fatalf("suspendTimeout 未声明应走缺省 20m，得到 %v", d)
	}
	if d := onlySession.RunGovernance().AgentCLISessionTimeout; d != 2*time.Hour {
		t.Fatalf("sessionTimeout 声明应生效，得到 %v", d)
	}
}

func TestRunGovernanceServiceSuspendTimeout(t *testing.T) {
	// 缺省=30m（issue #413 第 3 项：spawn 无回执超时缺省 30min；原 #79 缺省 20m——
	// 2026-12-07 诊断 run 28540/28541 长 developer 会话被 20m 挂起闸误收尸）。
	if got := RunGovernanceDefaults().ServiceSuspendTimeout; got != 30*time.Minute {
		t.Fatalf("缺省 ServiceSuspendTimeout=%v，期望 30m（#413）", got)
	}
	// scheme 声明生效。
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      service: {suspendTimeout: 60m}
`)
	if got := s.RunGovernance().ServiceSuspendTimeout; got != 60*time.Minute {
		t.Fatalf("scheme 声明 ServiceSuspendTimeout=%v，期望 60m", got)
	}
	// 形态残缺回落缺省。
	s2 := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      service: {suspendTimeout: "not-a-duration"}
`)
	if got := s2.RunGovernance().ServiceSuspendTimeout; got != 30*time.Minute {
		t.Fatalf("残缺形态回落=%v，期望 30m（#413 缺省）", got)
	}
}

// TestRunGovernanceServiceProbeInterval #337：service.probeInterval 声明解析——缺省 5m 零翻转、
// 声明生效、残缺回落、env 兜底只补未声明字段（scheme > env 同纪律）。
func TestRunGovernanceServiceProbeInterval(t *testing.T) {
	if got := RunGovernanceDefaults().ServiceProbeInterval; got != 5*time.Minute {
		t.Fatalf("ServiceProbeInterval 缺省应 5m，得 %s", got)
	}
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      service: {probeInterval: 90s}
`)
	if got := s.RunGovernance().ServiceProbeInterval; got != 90*time.Second {
		t.Fatalf("scheme 声明 probeInterval=%v，期望 90s", got)
	}
	s2 := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      service: {probeInterval: "not-a-duration"}
`)
	if got := s2.RunGovernance().ServiceProbeInterval; got != 5*time.Minute {
		t.Fatalf("残缺形态回落=%v，期望 5m", got)
	}
	// 同段 suspendTimeout 与 probeInterval 互不干扰（声明独立性）。
	s3 := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      service: {suspendTimeout: 60m, probeInterval: 2m}
`)
	g := s3.RunGovernance()
	if g.ServiceSuspendTimeout != 60*time.Minute || g.ServiceProbeInterval != 2*time.Minute {
		t.Fatalf("同段声明应各自生效: suspend=%v probe=%v", g.ServiceSuspendTimeout, g.ServiceProbeInterval)
	}
}
