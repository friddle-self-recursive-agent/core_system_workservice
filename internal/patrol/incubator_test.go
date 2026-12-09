// incubator_test.go —— issue #128 孵化活性探针：基线/滞停拍数/有界一轮/started 推进复位/
// issue 清零复位/事件键稳定（不含时间戳）/发布失败可见。
package patrol

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
)

// stubAliveSink 可控出站口（实现 AliveSink；记录发布事件，可注入失败）。
type stubAliveSink struct {
	events []eventbus.Event
	err    error
}

func (s *stubAliveSink) Publish(e *eventbus.Event) error {
	if s.err != nil {
		return s.err
	}
	s.events = append(s.events, *e)
	return nil
}

func incubSnapshot(at time.Time, started int64, open int, refs ...int64) IncubationSnapshot {
	return IncubationSnapshot{At: at, Started: started, OpenNeedsTriage: open, IssueRefs: refs}
}

// TestIncubationBaselineNoEvents 首拍只建基线：不因「重启即停滞」误发。
func TestIncubationBaselineNoEvents(t *testing.T) {
	sink := &stubAliveSink{}
	p := NewIncubationProbe("core_system_workservice", 0, sink) // 缺省 2 拍
	at := time.Date(2026, 11, 30, 4, 0, 0, 0, time.UTC)
	res, err := p.Observe(incubSnapshot(at, 355, 9, 108, 112))
	if err != nil || res.Revived || res.Escalated || res.Stalled {
		t.Fatalf("首拍应只建基线：%+v err=%v", res, err)
	}
	if res.Reason != "baseline" {
		t.Errorf("reason=%q 期望 baseline", res.Reason)
	}
	if len(sink.events) != 0 {
		t.Fatalf("首拍零事件，实际 %d", len(sink.events))
	}
	if p.StallRounds != IncubatorDefaultStallRounds {
		t.Errorf("缺省拍数=%d", p.StallRounds)
	}
}

// TestIncubationStallRevivesOnce 2 拍连续不变 → 补发 GhIssueEvent + Escalate，各一次；
// 同段后续拍零新增（有界）。
func TestIncubationStallRevivesOnce(t *testing.T) {
	sink := &stubAliveSink{}
	p := NewIncubationProbe("repo", 2, sink)
	at := time.Date(2026, 11, 30, 4, 0, 0, 0, time.UTC)

	if _, err := p.Observe(incubSnapshot(at, 355, 9, 108)); err != nil {
		t.Fatal(err)
	}
	// 第 2 拍仍未达阈值：停滞但不发。
	res, err := p.Observe(incubSnapshot(at.Add(time.Minute), 355, 9, 108))
	if err != nil || !res.Stalled || res.Revived || res.Escalated {
		t.Fatalf("第 2 拍（rounds=1）不应发：%+v err=%v", res, err)
	}
	// 第 3 拍达阈值：补发一轮。
	res, err = p.Observe(incubSnapshot(at.Add(2*time.Minute), 355, 9, 108))
	if err != nil || !res.Revived || !res.Escalated {
		t.Fatalf("第 3 拍应补发+告警：%+v err=%v", res, err)
	}
	if len(sink.events) != 2 {
		t.Fatalf("应发 2 条事件，实际 %d", len(sink.events))
	}
	revive, esc := sink.events[0], sink.events[1]
	if revive.Type != IncubatorReviveType || revive.Source != IncubatorReviveSource {
		t.Errorf("revive type/source=%s/%s", revive.Type, revive.Source)
	}
	if revive.Involved != "Repository/global/repo#108" {
		t.Errorf("revive involved=%q 期望锚到真实 issue", revive.Involved)
	}
	if revive.DedupKey != "incubator-revive:repo:355" {
		t.Errorf("revive dedup=%q（不得含时间戳）", revive.DedupKey)
	}
	if esc.Type != IncubatorEscalateType || esc.Level != IncubatorEscalateLevel {
		t.Errorf("escalate type/level=%s/%s", esc.Type, esc.Level)
	}
	if esc.Involved != IncubatorEscalateInvolved || esc.DedupKey != "incubator-stall:repo:355" {
		t.Errorf("escalate involved/dedup=%s/%s", esc.Involved, esc.DedupKey)
	}

	// 同段后续拍：零新增（有界、去重）。
	res, err = p.Observe(incubSnapshot(at.Add(3*time.Minute), 355, 9, 108))
	if err != nil || !res.Stalled || res.Revived || res.Escalated || len(sink.events) != 2 {
		t.Fatalf("同段不得重发：%+v err=%v events=%d", res, err, len(sink.events))
	}
}

// TestIncubationResetOnProgress started 推进复位：新停滞段可再发一轮（dedup key 随 started 变）。
func TestIncubationResetOnProgress(t *testing.T) {
	sink := &stubAliveSink{}
	p := NewIncubationProbe("repo", 2, sink)
	at := time.Date(2026, 11, 30, 4, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if _, err := p.Observe(incubSnapshot(at.Add(time.Duration(i)*time.Minute), 355, 9, 108)); err != nil {
			t.Fatal(err)
		}
	}
	if len(sink.events) != 2 {
		t.Fatalf("首段应发 2 条，实际 %d", len(sink.events))
	}
	// started 推进（新 run 起来了）→ 复位，本拍零事件。
	res, err := p.Observe(incubSnapshot(at.Add(4*time.Minute), 356, 9, 108))
	if err != nil || res.Stalled || res.Revived || len(sink.events) != 2 {
		t.Fatalf("推进应复位：%+v err=%v", res, err)
	}
	// 新段连续 2 拍不变 → 再发一轮，键随 started 更新。
	if _, err := p.Observe(incubSnapshot(at.Add(5*time.Minute), 356, 9, 108)); err != nil {
		t.Fatal(err)
	}
	res, err = p.Observe(incubSnapshot(at.Add(6*time.Minute), 356, 9, 108))
	if err != nil || !res.Revived || len(sink.events) != 4 {
		t.Fatalf("新段应再发一轮：%+v err=%v events=%d", res, err, len(sink.events))
	}
	if sink.events[2].DedupKey != "incubator-revive:repo:356" {
		t.Errorf("新段 dedup=%q 应随 started 更新", sink.events[2].DedupKey)
	}
}

// TestIncubationNoWorkAndRebaseline issue 清零零动作；started 回退重基线不误判。
func TestIncubationNoWorkAndRebaseline(t *testing.T) {
	sink := &stubAliveSink{}
	p := NewIncubationProbe("repo", 2, sink)
	at := time.Now()
	if _, err := p.Observe(incubSnapshot(at, 355, 9)); err != nil {
		t.Fatal(err)
	}
	// issue 清零 → 复位（即便 started 不变）。
	if _, err := p.Observe(incubSnapshot(at.Add(time.Minute), 355, 0)); err != nil {
		t.Fatal(err)
	}
	// 再来活但同 started：从零计拍，不因清零前的拍数误发。
	res, err := p.Observe(incubSnapshot(at.Add(2*time.Minute), 355, 1, 108))
	if err != nil || !res.Stalled || res.Revived {
		t.Fatalf("清零后重新计拍：%+v err=%v", res, err)
	}
	// started 回退（乱序/重启）→ 重基线零事件。
	res, err = p.Observe(incubSnapshot(at.Add(3*time.Minute), 100, 9, 108))
	if err != nil || res.Stalled || res.Revived || res.Reason != "started-advanced" {
		t.Fatalf("回退应重基线：%+v err=%v", res, err)
	}
	if len(sink.events) != 0 {
		t.Fatalf("全程零事件，实际 %d", len(sink.events))
	}
}

// TestIncubationPublishFailureVisible 出站失败不冒充已补发；错误可见，段内不重试。
func TestIncubationPublishFailureVisible(t *testing.T) {
	sink := &stubAliveSink{err: errors.New("bus down")}
	p := NewIncubationProbe("repo", 2, sink)
	at := time.Now()
	if _, err := p.Observe(incubSnapshot(at, 355, 9)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Observe(incubSnapshot(at.Add(time.Minute), 355, 9)); err != nil {
		t.Fatal(err)
	}
	res, err := p.Observe(incubSnapshot(at.Add(2*time.Minute), 355, 9))
	if err == nil || !strings.Contains(err.Error(), "补发孵化批次事件失败") || !strings.Contains(err.Error(), "孵化停滞告警失败") {
		t.Fatalf("发布失败应可见，err=%v", err)
	}
	if res.Revived || res.Escalated {
		t.Fatalf("失败不得冒充已补发：%+v", res)
	}
	if st := p.LastStatus(); st.Revived || st.Escalated {
		t.Errorf("lastStatus 也不得冒充：%+v", st)
	}
}

// TestIncubationNilSinkZeroOutbound Sink 缺席：判停滞但零出站（fail-closed，不冒充补发）。
func TestIncubationNilSinkZeroOutbound(t *testing.T) {
	p := NewIncubationProbe("repo", 2, nil)
	at := time.Now()
	for i := 0; i < 5; i++ {
		if _, err := p.Observe(incubSnapshot(at.Add(time.Duration(i)*time.Minute), 355, 9)); err != nil {
			t.Fatal(err)
		}
	}
	st := p.LastStatus()
	if !st.Stalled || st.Revived || st.Escalated {
		t.Errorf("无 sink 应判停滞但零出站：%+v", st)
	}
}
