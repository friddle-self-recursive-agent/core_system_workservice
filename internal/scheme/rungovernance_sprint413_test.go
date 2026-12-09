// rungovernance_sprint413_test.go —— issue #413 第 7 项回归：冲刺模式运行参数（scheme 声明 > env 兜底 > 缺省）。
//   - 缺省 enabled=false 零翻转（间隔 5m / fanout 6 为缺省值非生效）；
//   - scheme runGovernance.sprint 三词声明生效；
//   - env 兜底只补未声明字段（scheme > env 同纪律）。
package scheme

import (
	"testing"
	"time"
)

func TestSprintDefaultsZeroFlip(t *testing.T) {
	g := RunGovernanceDefaults()
	if g.SprintEnabled {
		t.Fatal("冲刺缺省应关断（零翻转）")
	}
	if g.SprintTickInterval != 5*time.Minute || g.SprintFanoutMaxConcurrent != 6 {
		t.Fatalf("冲刺缺省参数应 5m/6，得 %s/%d", g.SprintTickInterval, g.SprintFanoutMaxConcurrent)
	}
}

func TestSprintDeclared(t *testing.T) {
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      sprint: {enabled: true, tickInterval: 3m, fanoutMaxConcurrent: 8}
`)
	g := s.RunGovernance()
	if !g.SprintEnabled || g.SprintTickInterval != 3*time.Minute || g.SprintFanoutMaxConcurrent != 8 {
		t.Fatalf("冲刺声明未生效: %+v", g)
	}
	// 残缺词形回落缺省。
	s2 := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      sprint: {enabled: "junk", tickInterval: "nope"}
`)
	g2 := s2.RunGovernance()
	if g2.SprintEnabled || g2.SprintTickInterval != 5*time.Minute || g2.SprintFanoutMaxConcurrent != 6 {
		t.Fatalf("残缺词形应回落缺省: %+v", g2)
	}
}

func TestSprintEnvFallback(t *testing.T) {
	t.Setenv("CORE_SYSTEM_SPRINT", "1")
	t.Setenv("CORE_SYSTEM_SPRINT_TICK_INTERVAL", "2m")
	t.Setenv("CORE_SYSTEM_SPRINT_FANOUT", "4")
	var nilScheme *Scheme
	if g := nilScheme.RunGovernance(); !g.SprintEnabled || g.SprintTickInterval != 2*time.Minute || g.SprintFanoutMaxConcurrent != 4 {
		t.Fatalf("env 兜底未生效: %+v", g)
	}
	// scheme 声明在册=env 不覆盖（scheme > env）。
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      sprint: {enabled: true, tickInterval: 3m}
`)
	if g := s.RunGovernance(); g.SprintTickInterval != 3*time.Minute || g.SprintFanoutMaxConcurrent != 4 {
		t.Fatalf("scheme 声明应压过 env: %+v", g)
	}
}
