package timersched

import "testing"

// TestRecommendedRescanInterval332 issue #332 用户裁决钉面：trigger 全量重扫推荐节律
// =30min（hourly→30min）+ cron 词形同锚。常量是部署侧 diff/巡检的单一回锚——实例仓
// gh-issue-trigger.yaml 四词（logSource.timer.interval/cron、triggers.timer.interval/
// resync）改 30m 后经巡检轮 /v1/apply 落库生效。
func TestRecommendedRescanInterval332(t *testing.T) {
	if RecommendedRescanInterval != 30*60*1e9 { // 30 * time.Minute 字面量对账（防手滑改常量）
		t.Fatalf("RecommendedRescanInterval = %v, want 30m（issue #332）", RecommendedRescanInterval)
	}
	if RecommendedRescanCron != "*/30 * * * *" {
		t.Fatalf("RecommendedRescanCron = %q, want */30 * * * *（与 30m 同锚，防两词打架）", RecommendedRescanCron)
	}
}

// TestParseTimerDeclAccepts30m 引擎侧接受度闸：30m 词形（#332 目标声明）被 ParseTimerDecl
// 接受且 interval 投影精确 30m——实例仓声明改完后零引擎改动即生效（调度器按 interval 生效）。
func TestParseTimerDeclAccepts30m(t *testing.T) {
	raw := []byte(`spec:
  triggers:
    timer:
      enabled: true
      interval: 30m
      cron: "*/30 * * * *"
      resync: 30m
`)
	decl, ok := ParseTimerDecl(raw)
	if !ok {
		t.Fatalf("ParseTimerDecl(30m) 未接受——#332 目标声明会被静默降级（缺口不可见）")
	}
	if decl.Interval != RecommendedRescanInterval {
		t.Fatalf("decl.Interval = %v, want %v", decl.Interval, RecommendedRescanInterval)
	}
	if decl.Resync != RecommendedRescanInterval {
		t.Fatalf("decl.Resync = %v, want %v", decl.Resync, RecommendedRescanInterval)
	}
	if decl.Cron != RecommendedRescanCron {
		t.Fatalf("decl.Cron = %q, want %q", decl.Cron, RecommendedRescanCron)
	}
}
