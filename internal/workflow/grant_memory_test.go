// grant_memory_test.go —— approval-gate 授权记忆机读锚（T-SEC-01b）：
// grant→remembered 放行；rv 变更→重新询问；revoke→重新询问；firstGrantMemory=false→每次询问。
package workflow

import (
	"testing"
	"time"
)

// stubGrants 内存授权记忆桩（键=(wf,action) 值=记账 rv；rvDrift 模拟对象改版）。
// RecordOutcome 结局账语义镜像 GrantStore（连败 GrantOutcomeFailureLimit=2 失效）。
type stubGrants struct {
	grants    map[string]int64
	rvDrift   map[string]bool // wf → rv 已漂移（stale）
	by        []string        // Grant 调用账（wf|action）
	conFails  map[string]int  // 键 → 连败计数
	seenRun   map[int64]bool  // run 幂等去重（跨键简化：同 run 只记一败/一成）
	escalated []string        // RecordOutcome invalidated=true 时的失效键账（wf|action）
}

func newStubGrants() *stubGrants {
	return &stubGrants{
		grants:   map[string]int64{},
		rvDrift:  map[string]bool{},
		conFails: map[string]int{},
		seenRun:  map[int64]bool{},
	}
}

func (s *stubGrants) Check(wf, action string, _ int64) (bool, bool, error) {
	_, ok := s.grants[wf+"|"+action]
	if !ok {
		return false, false, nil
	}
	if s.rvDrift[wf] {
		return false, true, nil // 命中但 rv 漂移=stale（重新询问）
	}
	return true, false, nil
}

func (s *stubGrants) Grant(wf, action string, _ int64, _ string) {
	s.grants[wf+"|"+action] = 1
	s.by = append(s.by, wf+"|"+action)
}

func (s *stubGrants) RecordOutcome(wf, action string, runID int64, ok bool) bool {
	key := wf + "|" + action
	if s.seenRun[runID] {
		return false // 幂等：同 run 重复回写零计数
	}
	s.seenRun[runID] = true
	if ok {
		delete(s.conFails, key)
		return false
	}
	s.conFails[key]++
	if s.conFails[key] < 2 {
		return false
	}
	_, had := s.grants[key]
	delete(s.grants, key)
	delete(s.conFails, key)
	if had {
		s.escalated = append(s.escalated, key)
	}
	return had
}

func grantRun(t *testing.T, r *RunLog, seq int64) StartOutcome {
	t.Helper()
	return r.StartRunOutcome(TriggerRecord{
		Seq: seq, Route: "workflows/grant-wf", Source: "connector", Type: "GhIssueEvent",
		ReceivedAt: time.Now(),
	}, ExecutorBinding{})
}

func grantOpts(check AuthorizationChecker, policy *ApprovalPolicy) *RunOptions {
	return &RunOptions{
		RingSize:       64,
		Authorizations: check,
		Specs: DocsSpecs{Lookup: func(name string) ([]byte, bool) {
			if name != "grant-wf" {
				return nil, false
			}
			decl := ""
			if policy != nil {
				decl = "  approval:\n    firstGrantMemory: false\n"
			}
			return []byte("kind: Workflow\nmetadata: {name: grant-wf, scope: global}\nspec:\n  phases:\n    - {name: prep, phase: Analyzing, title: 分析}\n    - {name: gate, phase: AwaitingApproval, title: 闸}\n  transitions:\n    - {from: Analyzing, on: advance, to: AwaitingApproval}\n    - {from: AwaitingApproval, on: ApprovalGranted, to: Reporting}\n    - {from: AwaitingApproval, on: ApprovalRejected, to: Failed}\n" + decl), true
		}},
	}
}

func grantHistHas(r *RunLog, runID int64, on string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.ring {
		if r.ring[i].Run != runID {
			continue
		}
		for _, h := range r.ring[i].History {
			if h.On == on {
				return true
			}
		}
	}
	return false
}

func grantSuspended(t *testing.T, r *RunLog, out StartOutcome) bool {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.ring {
		if r.ring[i].Run == out.RunID {
			return r.ring[i].Status == RunSuspended && Phase(r.ring[i].Phase) == AwaitingApproval
		}
	}
	return false
}

// TestGrantMemoryRememberedPasses grant→同键再触发放行（grant-remembered 轨迹行，不挂起）。
func TestGrantMemoryRememberedPasses(t *testing.T) {
	g := newStubGrants()
	r := NewRunLog(grantOpts(g, nil))
	r.opts.Authorizations = g // DocsSpecs 快照策略（FirstGrantMemory nil=缺省 true）

	// 首触：未记住 → 挂起询问。
	first := grantRun(t, r, 1)
	if !grantSuspended(t, r, first) {
		t.Fatal("首触未记住应挂起询问")
	}
	// 人工批准：ResumeSignal resume 路径出锁 Grant 记账（引擎接线全链验证）。
	r.ResumeSignal(TriggerRecord{Seq: 11, Type: SignalResume, TargetRun: first.RunID, ReceivedAt: time.Now()})
	if len(g.by) != 1 || g.by[0] != "grant-wf|workflow.trigger:ghissueevent" {
		t.Fatalf("人批应落授权记账：by=%v", g.by)
	}

	// 同键再触发：remembered → 放行不挂起 + grant-remembered 行。
	second := grantRun(t, r, 2)
	if grantSuspended(t, r, second) {
		t.Fatal("remembered 后再触发应放行不挂起")
	}
	if !grantHistHas(r, second.RunID, EdgeGrantRemembered) {
		t.Fatal("放行应落 grant-remembered 轨迹行（放行必有痕）")
	}
}

// TestGrantMemoryRvDriftReasks rv 变更（stale）→ 重新询问。
func TestGrantMemoryRvDriftReasks(t *testing.T) {
	g := newStubGrants()
	g.Grant("grant-wf", "workflow.trigger:ghissueevent", 0, "human")
	r := NewRunLog(grantOpts(g, nil))
	r.opts.Authorizations = g

	out := grantRun(t, r, 1)
	g.rvDrift["grant-wf"] = true // 对象改版：rv 漂移
	out2 := grantRun(t, r, 2)
	if !grantSuspended(t, r, out2) {
		t.Fatal("rv 漂移（stale）后应重新询问（挂起）")
	}
	if grantHistHas(r, out.RunID, EdgeGrantRemembered) && grantSuspended(t, r, out) {
		t.Fatal("漂移前命中行不应既放行又挂起")
	}
}

// TestGrantMemoryRevokeReasks revoke（未命中）→ 重新询问。
func TestGrantMemoryRevokeReasks(t *testing.T) {
	g := newStubGrants()
	g.Grant("grant-wf", "workflow.trigger:ghissueevent", 0, "human")
	r := NewRunLog(grantOpts(g, nil))
	r.opts.Authorizations = g

	if out := grantRun(t, r, 1); grantSuspended(t, r, out) {
		t.Fatal("remembered 应放行")
	}
	delete(g.grants, "grant-wf|workflow.trigger:ghissueevent") // 人工 revoke
	out2 := grantRun(t, r, 2)
	if !grantSuspended(t, r, out2) {
		t.Fatal("revoke 后应重新询问（挂起）")
	}
}

// TestGrantMemoryDisabledReasks spec.approval.firstGrantMemory=false → 每次询问。
func TestGrantMemoryDisabledReasks(t *testing.T) {
	g := newStubGrants()
	g.Grant("grant-wf", "workflow.trigger:ghissueevent", 0, "human")
	r := NewRunLog(grantOpts(g, &ApprovalPolicy{FirstGrantMemory: boolPtr(false)}))
	r.opts.Authorizations = g

	for i := int64(1); i <= 2; i++ {
		if out := grantRun(t, r, i); !grantSuspended(t, r, out) {
			t.Fatalf("firstGrantMemory=false 第 %d 次触发仍应询问", i)
		}
	}
	if len(g.by) != 1 {
		t.Fatalf("声明关闭不应再记账（首笔装配外记账=1），实得 %d", len(g.by))
	}
}

func boolPtr(b bool) *bool { return &b }
