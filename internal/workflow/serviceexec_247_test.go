// serviceexec_247_test.go —— issue #247：service 桥不可达的 spawn-error 投影、连续失败
// 计数值与失败终态落点（端口漂移不再以 20min service-timeout 作唯一可见信号）。
package workflow

import (
	"strings"
	"testing"
)

// TestServiceSpawnErrorStreak247 spawn-error 带 failureEdge/因由；连续计数在非错误行
// （completed/stale）处重置；同 run+node 连续 2 次即满足失败终态判据。
func TestServiceSpawnErrorStreak247(t *testing.T) {
	spawns := NewServiceSpawnLog(nil)
	rec1 := spawns.Dispatch(ServiceSpawnRecord{
		Run: 7, Workflow: "gh-issue-trigger", Node: "developer-system", Phase: "Executing",
		Service: "developer-system", Op: "develop", Status: SpawnSpawned,
	})
	if rec1.Seq == 0 {
		t.Fatal("#247 首次受理应落账")
	}
	if !spawns.MarkSpawnError(rec1.Seq, "spawn-unreachable", "127.0.0.1:40417 connection refused") {
		t.Fatal("#247 在途拉起应可翻 spawn-error")
	}
	if got := spawns.SpawnErrorStreak(7, "developer-system"); got != 1 {
		t.Fatalf("#247 首次 spawn-error 连续计数=1，got=%d", got)
	}
	st := spawns.State()
	if st.Records[0].Status != SpawnError {
		t.Fatalf("#247 状态应为 spawn-error，got=%q", st.Records[0].Status)
	}
	if st.Records[0].FailureEdge != "spawn-unreachable" || st.Records[0].Error == "" {
		t.Fatalf("#247 应落 failureEdge/因由，got=%+v", st.Records[0])
	}
	// spawn-error 不占单飞锁：重试必须能落新投影（否则「重派只留痕不重拉」）。
	rec2 := spawns.Dispatch(ServiceSpawnRecord{
		Run: 7, Workflow: "gh-issue-trigger", Node: "developer-system", Phase: "Executing",
		Service: "developer-system", Op: "develop", Status: SpawnSpawned,
	})
	if rec2.Seq == 0 {
		t.Fatal("#247 spawn-error 后重试应能落新投影")
	}
	spawns.MarkSpawnError(rec2.Seq, "spawn-unreachable", "127.0.0.1:40417 connection refused")
	if got := spawns.SpawnErrorStreak(7, "developer-system"); got != 2 {
		t.Fatalf("#247 连续 2 次 spawn-error 计数=2，got=%d", got)
	}
	// 非错误行重置连续计数（成功续行后旧错误不再累计）。
	rec3 := spawns.Dispatch(ServiceSpawnRecord{
		Run: 7, Workflow: "gh-issue-trigger", Node: "developer-system", Phase: "Executing",
		Service: "developer-system", Op: "develop", Status: SpawnSpawned,
	})
	spawns.MarkCompleted(7, "developer-system", SpawnCompleted)
	_ = rec3
	rec4 := spawns.Dispatch(ServiceSpawnRecord{
		Run: 7, Workflow: "gh-issue-trigger", Node: "developer-system", Phase: "Executing",
		Service: "developer-system", Op: "develop", Status: SpawnSpawned,
	})
	spawns.MarkSpawnError(rec4.Seq, "spawn-unreachable", "refused")
	if got := spawns.SpawnErrorStreak(7, "developer-system"); got != 1 {
		t.Fatalf("#247 completed 行应重置连续计数，got=%d", got)
	}
}

// TestFailServiceSpawn247 连续 2 次 spawn-error 后 run 直接失败终态：history 落
// spawn-error 行（Note 含 addr/失败词，Evidence 带端口证据），父 join 不空等超时。
func TestFailServiceSpawn247(t *testing.T) {
	runs := NewRunLog(nil)
	runs.ring = []RunRecord{{
		Run: 7, Workflow: "gh-issue-trigger", Phase: "Executing",
		Status: RunSuspended, SuspendWhy: SuspendService,
	}}
	ev := ServiceSpawnEvidenceText("127.0.0.1:40417", "127.0.0.1:42903", "127.0.0.1:40417",
		"spawn-unreachable", "dial tcp 127.0.0.1:40417: connect: connection refused")
	reason := "service 桥不可达（spawn-unreachable）——连续 2 次 spawn-error，失败终态（addr=127.0.0.1:40417）"
	if !runs.FailServiceSpawn(7, "Executing", "developer-system", reason, ev) {
		t.Fatal("#247 service 挂起 run 应可翻失败终态")
	}
	r := runs.ring[0]
	if r.Status != RunFailed || r.SuspendWhy != "" {
		t.Fatalf("#247 run 应 failed 且清空 suspendWhy，got status=%q why=%q", r.Status, r.SuspendWhy)
	}
	last := r.History[len(r.History)-1]
	if last.On != EdgeServiceSpawnError {
		t.Fatalf("#247 末条 history on 应为 %s，got=%q", EdgeServiceSpawnError, last.On)
	}
	if !strings.Contains(last.Note, "失败") || !strings.Contains(last.Note, "40417") {
		t.Fatalf("#247 Note 应带失败词与端口，got=%q", last.Note)
	}
	if !strings.Contains(last.Evidence, "spawn-unreachable") || !strings.Contains(last.Evidence, "42903") {
		t.Fatalf("#247 Evidence 应带 failureEdge/env 端口，got=%q", last.Evidence)
	}
	// 已终态不重复翻转/重复通知父 run。
	if runs.FailServiceSpawn(7, "Executing", "developer-system", reason, ev) {
		t.Fatal("#247 已失败 run 不应被重复翻转")
	}
	// 非 service 挂起态不作用。
	runs.ring = append(runs.ring, RunRecord{Run: 8, Phase: "Executing", Status: RunSuspended, SuspendWhy: SuspendOps})
	if runs.FailServiceSpawn(8, "Executing", "developer-system", reason, ev) {
		t.Fatal("#247 非 service 挂起态不应被本入口翻转")
	}
}
