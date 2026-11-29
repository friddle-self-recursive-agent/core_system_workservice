// patrolauto_audit_test.go —— 巡检汇总纯函数测试：三类输入归并计数/签名跨轮稳定/
// [auto-audit] 草稿不编造/门槛过滤。
package patrol

import (
	"strings"
	"testing"
	"time"
)

func autoAuditFixtureSnapshot(at time.Time) AuditSnapshot {
	return AuditSnapshot{
		At: at,
		Runs: []RunSample{
			{Run: 1, Workflow: "gh-issue-trigger", Status: "failed", Phase: "Verifying", Involved: "Task/a"},
			{Run: 2, Workflow: "gh-issue-trigger", Status: "failed", Phase: "Verifying", Involved: "Task/b"},
			{Run: 3, Workflow: "gh-issue-trigger", Status: "suspended", Phase: "AwaitingApproval", SuspendWhy: "approval", Involved: "Task/c"},
			{Run: 4, Workflow: "gh-issue-trigger", Status: "suspended", Phase: "AwaitingApproval", SuspendWhy: "approval", Involved: "Task/d"},
			{Run: 5, Workflow: "other", Status: "suspended", SuspendWhy: "service"}, // 仅 1 条：门槛下不成项
		},
		Inbox: []InboxSample{
			{Class: "ApprovalNeeded", Count: 3, Digest: "draft:Workflow/global/x"},
			{Class: "NeedsHuman", Count: 1}, // 门槛下不成项
		},
		Watchdog: []WatchdogSample{
			{Type: "HeartbeatLost", Involved: "ServiceInstance/systems/agent/gh-watch", Severity: "error", At: at},
			{Type: "HeartbeatLost", Involved: "ServiceInstance/systems/agent/gh-watch", Severity: "error", At: at.Add(time.Minute)},
		},
	}
}

// TestAutoAuditBuildItemsThreeSources 三类输入各自成项、门槛过滤、计数正确。
func TestAutoAuditBuildItemsThreeSources(t *testing.T) {
	at := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	items := BuildOptimizationItems(autoAuditFixtureSnapshot(at), AutoAuditDefaultMinCount)
	if len(items) != 4 {
		t.Fatalf("期望 4 项（failed/suspended-approval/inbox-ApprovalNeeded/watchdog），实际 %d：%+v", len(items), items)
	}
	want := map[AuditKind]int{
		AuditKindRunsFailed:    2,
		AuditKindRunsSuspended: 2,
		AuditKindInboxBacklog:  3,
		AuditKindWatchdog:      2,
	}
	got := map[AuditKind]int{}
	for _, it := range items {
		got[it.Kind] = it.Count // 本用例每类只一项；多键场景见 TestAutoAuditSignatureStable
		if it.Signature == "" {
			t.Fatalf("项 %s 缺签名", it.Kind)
		}
		if it.Title == "" || strings.Contains(it.Title, AutoAuditPrefix) {
			t.Fatalf("项 %s 标题异常（前缀应在草稿渲染阶段加）：%q", it.Kind, it.Title)
		}
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("类别 %s count=%d 期望 %d", k, got[k], v)
		}
	}
}

// TestAutoAuditSignatureStable 签名只由 kind+key 决定，与时刻/证据顺序无关（48h 去重可复现）。
func TestAutoAuditSignatureStable(t *testing.T) {
	at := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	a := BuildOptimizationItems(autoAuditFixtureSnapshot(at), 2)
	b := BuildOptimizationItems(autoAuditFixtureSnapshot(at.Add(72*time.Hour)), 2)
	if len(a) != len(b) {
		t.Fatalf("跨轮项数不同 %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Signature != b[i].Signature {
			t.Errorf("签名跨轮漂移：%s vs %s", a[i].Signature, b[i].Signature)
		}
		if a[i].Signature != auditSignature(a[i].Kind, a[i].Key) {
			t.Errorf("签名与 kind+key 哈希不一致：%s", a[i].Signature)
		}
	}
}

// TestAutoAuditRenderDraft 草稿：[auto-audit] 前缀、needs-triage 标签、签名/证据入 body、
// 不编造额外承诺（显式「不自动合入」）。
func TestAutoAuditRenderDraft(t *testing.T) {
	item := OptimizationItem{
		Kind: AuditKindRunsFailed, Key: "gh-issue-trigger", Signature: "deadbeefdeadbeef",
		Count: 2, Title: "工作流 gh-issue-trigger 近窗失败 2 次",
		Evidence: []string{"run=1 status=failed workflow=gh-issue-trigger", "run=2 status=failed workflow=gh-issue-trigger"},
	}
	d := RenderIssueDraft(item, AuditOptions{}, time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC))
	if !strings.HasPrefix(d.Title, AutoAuditPrefix) {
		t.Fatalf("标题缺前缀：%q", d.Title)
	}
	if d.Repo != "core_system_workservice" || d.Owner != "friddle-self-recursive-agent" {
		t.Errorf("缺省 owner/repo 错：%s/%s", d.Owner, d.Repo)
	}
	hasLabel := false
	for _, l := range d.Labels {
		if l == AutoAuditLabel {
			hasLabel = true
		}
	}
	if !hasLabel {
		t.Errorf("标签缺 needs-triage：%v", d.Labels)
	}
	for _, want := range []string{item.Signature, "不自动合入", "run=1", "样本数：2"} {
		if !strings.Contains(d.Body, want) {
			t.Errorf("body 缺 %q：%s", want, d.Body)
		}
	}
}

// TestAutoAuditMinCountOne 门槛=1 时单次样本也成项（装配层可配；缺省 2 防抖动）。
func TestAutoAuditMinCountOne(t *testing.T) {
	snap := AuditSnapshot{Runs: []RunSample{{Run: 9, Workflow: "x", Status: "failed"}}}
	if got := BuildOptimizationItems(snap, 1); len(got) != 1 {
		t.Fatalf("门槛=1 应成项，实际 %d", len(got))
	}
	if got := BuildOptimizationItems(snap, AutoAuditDefaultMinCount); len(got) != 0 {
		t.Fatalf("缺省门槛=2 单次样本不应成项，实际 %d", len(got))
	}
}
