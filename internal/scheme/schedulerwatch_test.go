// schedulerwatch_test.go —— runtime.scheduler / runtime.sessionWatch 覆盖面（#270 B2）。
package scheme

import (
	"testing"
	"time"
)

func b2Scheme(t *testing.T) *Scheme {
	return govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    scheduler:
      reconcileInterval: 5m
      advanceInterval: 0s
      autoAudit: {interval: 1h, max: 9, minCount: 3, dedup: 24h, repo: r1, owner: o1, publish: true, dryRun: false, state: /tmp/seen.json}
    sessionWatch:
      interval: 2m
      heartbeat: 1m
      stallThreshold: 15m
      healRetryLimit: 4
      healWord: "go on"
`)
}

func TestSchedulerOverSchemeWins(t *testing.T) {
	s := b2Scheme(t)
	base := SchedulerConfig{
		ReconcileInterval: 0, AdvanceInterval: 30 * time.Second,
		AutoAudit: AutoAuditConfig{Interval: 0, Max: 3, MinCount: 2, Dedup: 48 * time.Hour,
			Repo: "base-repo", Owner: "base-owner", Publish: false, DryRun: true, State: ""},
	}
	got := s.SchedulerOver(base)
	if got.ReconcileInterval != 5*time.Minute {
		t.Errorf("reconcileInterval=%v，期望 scheme 5m", got.ReconcileInterval)
	}
	if got.AdvanceInterval != 0 {
		t.Errorf("advanceInterval=%v，期望 scheme 0（关断）", got.AdvanceInterval)
	}
	aa := got.AutoAudit
	if aa.Interval != time.Hour || aa.Max != 9 || aa.MinCount != 3 || aa.Dedup != 24*time.Hour ||
		aa.Repo != "r1" || aa.Owner != "o1" || !aa.Publish || aa.DryRun || aa.State != "/tmp/seen.json" {
		t.Errorf("autoAudit 投影不符：%+v", aa)
	}
}

func TestSchedulerOverNilSchemePassthrough(t *testing.T) {
	var s *Scheme
	base := SchedulerConfig{ReconcileInterval: 7 * time.Minute, AdvanceInterval: 30 * time.Second}
	if got := s.SchedulerOver(base); got != base {
		t.Errorf("nil scheme 应原值透传：%+v", got)
	}
}

func TestSessionWatchOverSchemeWins(t *testing.T) {
	s := b2Scheme(t)
	base := SessionWatchConfig{Interval: 0, Heartbeat: 0, StallThreshold: 10 * time.Minute, HealRetryLimit: 2, HealWord: "继续"}
	got := s.SessionWatchOver(base)
	want := SessionWatchConfig{Interval: 2 * time.Minute, Heartbeat: time.Minute, StallThreshold: 15 * time.Minute, HealRetryLimit: 4, HealWord: "go on"}
	if got != want {
		t.Errorf("sessionWatch 投影=%+v，期望 %+v", got, want)
	}
}

func TestSessionWatchOverPartialDeclares(t *testing.T) {
	// 只声明部分叶子：未声明叶子回落 flag 基线（兼容窗口语义）。
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    sessionWatch: {stallThreshold: 20m}
`)
	got := s.SessionWatchOver(SessionWatchConfig{Interval: 3 * time.Minute, Heartbeat: 0, StallThreshold: 10 * time.Minute, HealRetryLimit: 2, HealWord: "继续"})
	if got.StallThreshold != 20*time.Minute {
		t.Errorf("声明叶子未生效：%v", got.StallThreshold)
	}
	if got.Interval != 3*time.Minute || got.HealRetryLimit != 2 || got.HealWord != "继续" {
		t.Errorf("未声明叶子被错误覆盖：%+v", got)
	}
}
