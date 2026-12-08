package scheme

import (
	"testing"
	"time"
)

// TestRunGovernanceServiceBudget363 #363 预算分档是声明面能力：缺省 60m/120m、阈值与
// P75 推导窗全部可从 spec.runtime.runGovernance.service.budget 热读，env 仅兜底未声明字段。
func TestRunGovernanceServiceBudget363(t *testing.T) {
	d := RunGovernanceDefaults()
	if d.ServiceBudgetDefault != 60*time.Minute || d.ServiceBudgetLarge != 120*time.Minute ||
		d.ServiceBudgetLargeFiles != 8 || d.ServiceBudgetLargeMinutes != 60 || d.ServiceBudgetP75Window != 7*24*time.Hour {
		t.Fatalf("预算档缺省错误: %+v", d)
	}
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    runGovernance:
      service:
        budget: {default: 45m, large: 2h, largeFiles: 5, largeMinutes: 40, p75Window: 48h}
`)
	got := s.RunGovernance()
	if got.ServiceBudgetDefault != 45*time.Minute || got.ServiceBudgetLarge != 2*time.Hour ||
		got.ServiceBudgetLargeFiles != 5 || got.ServiceBudgetLargeMinutes != 40 || got.ServiceBudgetP75Window != 48*time.Hour {
		t.Fatalf("scheme 声明预算档未生效: %+v", got)
	}
	// scheme > env：已声明字段不被 env 覆盖。
	t.Setenv("CORE_SYSTEM_SERVICE_BUDGET_DEFAULT", "10m")
	if got2 := s.RunGovernance().ServiceBudgetDefault; got2 != 45*time.Minute {
		t.Fatalf("scheme 声明应压 env，得 %v", got2)
	}
	// env 兜底只补未声明字段（旧代 scheme 无 budget 段仍可运转）。
	t.Setenv("CORE_SYSTEM_SERVICE_BUDGET_LARGE", "150m")
	empty := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime: {}
`)
	if got3 := empty.RunGovernance().ServiceBudgetLarge; got3 != 150*time.Minute {
		t.Fatalf("env 兜底大件预算应 150m，得 %v", got3)
	}
}
