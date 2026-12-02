package metricsystem

import (
	"strings"
	"testing"
)

func TestValidateDeclarationsGreen(t *testing.T) {
	d, in, err := Validate()
	if err != nil {
		t.Fatalf("声明准入失败: %v", err)
	}
	if d.Name != DescName || d.Scope != Scope || in.Name != InstanceName || in.Scope != Scope {
		t.Fatalf("身份不符: desc=%+v instance=%+v", d, in)
	}
	ds, err := DockerOf(d)
	if err != nil {
		t.Fatal(err)
	}
	if ds.Image == "" || ds.HostPort != 3425 || ds.ContainerPort != 3425 {
		t.Fatalf("docker 形态不符: %+v", ds)
	}
	if len(ds.Volumes) == 0 || ds.Volumes[0] != "magpie-data:/data" {
		t.Fatalf("卷声明不符: %+v", ds.Volumes)
	}
	if len(ds.SecretRefs) != 2 || !strings.HasPrefix(ds.SecretRefs[0], "secret:magpie-") {
		t.Fatalf("凭据引用不符: %+v", ds.SecretRefs)
	}
}

func TestDeclarationsCarryNoPlaintextSecrets(t *testing.T) {
	raw := string(DescYAML()) + string(InstanceYAML())
	for _, word := range []string{"sk-", "MAGPIE_GATEWAY_KEY=Bearer", "apiKey:"} {
		if strings.Contains(raw, word) {
			t.Fatalf("声明面出现明文凭据词形 %q", word)
		}
	}
	if !strings.Contains(raw, "secret:magpie-gateway-key") || !strings.Contains(raw, "secret:magpie-web-key") {
		t.Fatal("凭据引用式声明缺席")
	}
}

func TestValidateDescRejectsMissingModeAndSecret(t *testing.T) {
	d, err := ParseDesc(DescYAML())
	if err != nil {
		t.Fatal(err)
	}
	d.Spec.Ops[0].Params["mode"] = "http"
	if err := ValidateDesc(d); err == nil || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("非 docker 模式须拒绝: %v", err)
	}

	d2, _ := ParseDesc(DescYAML())
	d2.Spec.Ops[0].Params["secretRefs"] = []any{"env:PLAIN"}
	if err := ValidateDesc(d2); err == nil || !strings.Contains(err.Error(), "secret:magpie-") {
		t.Fatalf("非 secret 引用须拒绝: %v", err)
	}
}

func TestValidateInstanceRejectsBadScopeAndQuery(t *testing.T) {
	d, _ := ParseDesc(DescYAML())
	in, _ := ParseInstance(InstanceYAML())
	in.Scope = "other"
	if err := ValidateInstance(in, d); err == nil {
		t.Fatal("scope 不一致须拒绝")
	}

	in2, _ := ParseInstance(InstanceYAML())
	in2.Scope = d.Scope
	in2.Spec.MetricsInfo.Queries["metric-query"] = "window=1h"
	if err := ValidateInstance(in2, d); err == nil || !strings.Contains(err.Error(), "groupBy") {
		t.Fatalf("缺 groupBy 须拒绝: %v", err)
	}
}

func TestViewHasPlanAndMetricExample(t *testing.T) {
	view, err := View()
	if err != nil {
		t.Fatal(err)
	}
	plan, ok := view["installPlan"].([]PlanStep)
	if !ok || len(plan) != 4 || plan[0].ID != "pull" || plan[3].ID != "metric" {
		t.Fatalf("安装步骤不符: %+v", view["installPlan"])
	}
	ex, ok := view["metricExample"].(map[string]any)
	if !ok || ex["window"] != "1h" {
		t.Fatalf("指标示例不符: %+v", view["metricExample"])
	}
	if view["metricEndpoint"] != MetricEndpoint || !strings.Contains(MetricEndpoint, "metric-query") {
		t.Fatalf("endpoint=%v", view["metricEndpoint"])
	}
}
