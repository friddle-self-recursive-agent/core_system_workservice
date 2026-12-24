package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type fakeWakeSink struct{ n int }

func (f *fakeWakeSink) Wake(workflow.TriggerRecord, workflow.ExecutorBinding, string) { f.n++ }

func TestWakeNotifierForwardsOnlyWhitelistedRoot(t *testing.T) {
	got := make(chan map[string]any, 4)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/wake/spawn" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		got <- body
		w.WriteHeader(http.StatusAccepted)
	}))
	defer ts.Close()

	inner := &fakeWakeSink{}
	n := newWakeNotifier(inner, workflow.NewRunLog(nil), workflow.NewWakeLog(nil), ts.URL, nil, nil)
	rec := workflow.TriggerRecord{Type: "LoopRequested", EventID: "evt-1", DedupKey: "d1", Level: "info"}
	n.Wake(rec, workflow.ExecutorBinding{Executor: workflow.ExecAgent, Target: "root-agent"}, "route")

	select {
	case body := <-got:
		if body["type"] != "LoopRequested" || body["eventId"] != "evt-1" || body["agent"] != "root-agent" {
			t.Fatalf("payload=%+v", body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wake bridge 未转发")
	}

	// 非白名单类型 / 非 root 锚：只落投影，不出站。
	n.Wake(workflow.TriggerRecord{Type: "ReconcileTick", EventID: "evt-2"}, workflow.ExecutorBinding{Target: "root-agent"}, "route")
	n.Wake(workflow.TriggerRecord{Type: "LoopRequested", EventID: "evt-3"}, workflow.ExecutorBinding{Target: "parent-agent"}, "route")
	select {
	case body := <-got:
		t.Fatalf("不应转发：%+v", body)
	case <-time.After(150 * time.Millisecond):
	}
	if inner.n != 3 {
		t.Fatalf("投影落点=%d（期望 3）", inner.n)
	}
}

// TestWakeNotifierAttachesSpawnReceipt issue #49：宿主 ack 回执落到唤醒投影（accepted≠spawned）。
func TestWakeNotifierAttachesSpawnReceipt(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"spawned","sessionId":"sess-9"}`))
	}))
	defer ts.Close()

	wakes := workflow.NewWakeLog(nil)
	n := newWakeNotifier(wakes, workflow.NewRunLog(nil), wakes, ts.URL, nil, nil)
	rec := workflow.TriggerRecord{Type: "LoopRequested", EventID: "evt-receipt", Level: "info"}
	binding := workflow.ExecutorBinding{Executor: workflow.ExecAgent, Target: "root-agent"}
	// inner=wakes：桥先同步落受理投影，再异步回填回执（同一 eventID 命中）。
	n.Wake(rec, binding, "route")

	deadline := time.Now().Add(2 * time.Second)
	for {
		st := wakes.State()
		if len(st.Wakes) == 1 && st.Wakes[0].Receipt != "" {
			wk := st.Wakes[0]
			if wk.Receipt != "spawned" || wk.SessionID != "sess-9" || wk.Status != workflow.WakeAccepted {
				t.Fatalf("回执/会话锚/status 投影错：%+v", wk)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("唤醒桥回执未回填唤醒投影")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestWakeNotifierEscalateSpawnsRoot issue #166：Escalate 到 root-agent 不再只留 accepted
// 投影——默认白名单含 Escalate，过 level 闸后真走 /wake/spawn 并回填 status/sessionId。
func TestWakeNotifierEscalateSpawnsRoot(t *testing.T) {
	t.Setenv("CORE_SYSTEM_WAKE_TYPES", "") // 强制缺省白名单（LoopRequested + Escalate）
	got := make(chan map[string]any, 4)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		got <- body
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"spawned","sessionId":"sess-esc"}`))
	}))
	defer ts.Close()

	wakes := workflow.NewWakeLog(nil)
	n := newWakeNotifier(wakes, workflow.NewRunLog(nil), wakes, ts.URL, nil, nil)
	binding := workflow.ExecutorBinding{Executor: workflow.ExecAgent, Target: "root-agent"}
	n.Wake(workflow.TriggerRecord{Type: "Escalate", EventID: "evt-esc-ok", Level: "error"}, binding, "route")

	select {
	case body := <-got:
		if body["type"] != "Escalate" || body["eventId"] != "evt-esc-ok" || body["agent"] != "root-agent" {
			t.Fatalf("Escalate 出站载荷错：%+v", body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Escalate→root-agent 应走 wake 桥启动（issue #166）")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		wk := wakes.State().Wakes
		if len(wk) == 1 && wk[0].Receipt != "" {
			if wk[0].Receipt != "spawned" || wk[0].SessionID != "sess-esc" {
				t.Fatalf("Escalate 回执回填错：%+v", wk[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Escalate 唤醒回执未回填")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// level 闸（info 不启动）+ root 锚闸（parent 不启动）：只落投影，零出站。
	n.Wake(workflow.TriggerRecord{Type: "Escalate", EventID: "evt-esc-info", Level: "info"}, binding, "route")
	n.Wake(workflow.TriggerRecord{Type: "Escalate", EventID: "evt-esc-parent", Level: "error"},
		workflow.ExecutorBinding{Executor: workflow.ExecAgent, Target: "parent-agent"}, "route")
	select {
	case body := <-got:
		t.Fatalf("info 级/非 root 锚不应出站：%+v", body)
	case <-time.After(150 * time.Millisecond):
	}
}

const wakeFailScheme = `
apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - kind: Scheme
      builtin: true
      storage: core/scheme.yaml
      spec: {version: string}
  eventTypes:
    - {type: HeartbeatLost, source: core, defaultLevel: error, dedup: "<agent>", route: parent-agent}
`

// TestWakeNotifierChannelFailureSurfacesHeartbeatLost issue #49：宿主投递失败不再静默挂死——
// 合成 HeartbeatLost 展示（default-visible attention 族），同源 dedup 键防风暴。
func TestWakeNotifierChannelFailureSurfacesHeartbeatLost(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ts.Close()

	sch, err := scheme.Load([]byte(wakeFailScheme))
	if err != nil {
		t.Fatal(err)
	}
	bus := eventbus.NewBus(nil)
	ch, cancel := bus.Subscribe("HeartbeatLost")
	defer cancel()

	n := newWakeNotifier(workflow.NewWakeLog(nil), workflow.NewRunLog(nil), workflow.NewWakeLog(nil), ts.URL, bus, sch)
	n.Wake(workflow.TriggerRecord{Type: "LoopRequested", EventID: "evt-fail"},
		workflow.ExecutorBinding{Executor: workflow.ExecAgent, Target: "root-agent"}, "route")

	select {
	case evt := <-ch:
		if evt.Type != "HeartbeatLost" || evt.Level != "error" || evt.Source != "core" {
			t.Fatalf("展示事件错：%+v", evt)
		}
		if evt.DedupKey != "wake-bridge:channel-failure:LoopRequested" {
			t.Fatalf("同源 dedup 键错：%q", evt.DedupKey)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wake 桥投递失败应合成 HeartbeatLost 展示（不静默挂死）")
	}
}

// TestWakeDeclaredFromScheme #170 C4：启动白名单声明化——scheme.eventTypes[].wake 驱动，
// 确认环境变量不会额外唤醒 Agent，显式清单只读 Scheme。
func TestWakeDeclaredFromScheme(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: t}
spec:
  version: t
  kinds: [{kind: Scheme, builtin: true, storage: core/scheme.yaml}]
  eventTypes:
    - {type: LoopRequested, source: human, route: root-agent, wake: true}
    - {type: Escalate, source: engine, route: root-agent, wake: true}
    - {type: ReconcileTick, source: core, route: dead-letter}
    - {type: CustomWake, source: core, route: root-agent, wake: true}
`))
	if err != nil {
		t.Fatalf("scheme: %v", err)
	}
	t.Setenv("CORE_SYSTEM_WAKE_TYPES", "")
	n := newWakeNotifier(&fakeWakeSink{}, workflow.NewRunLog(nil), workflow.NewWakeLog(nil), "127.0.0.1:1", nil, sch)
	for _, typ := range []string{"LoopRequested", "Escalate", "CustomWake"} {
		if !n.wakeDeclared(typ) {
			t.Fatalf("%s 应声明驱动启动", typ)
		}
	}
	if n.wakeDeclared("ReconcileTick") || n.wakeDeclared("NoSuch") {
		t.Fatal("未声明 wake 的类型不应启动")
	}
	t.Setenv("CORE_SYSTEM_WAKE_TYPES", "ReconcileTick")
	fromEvents := newWakeNotifier(&fakeWakeSink{}, workflow.NewRunLog(nil), workflow.NewWakeLog(nil), "127.0.0.1:1", nil, sch)
	if fromEvents.wakeDeclared("ReconcileTick") || !fromEvents.wakeDeclared("LoopRequested") {
		t.Fatal("旧环境变量不能覆盖事件声明")
	}
	sch.Spec.Runtime = map[string]any{"notify": map[string]any{"wake": map[string]any{"types": "ReconcileTick"}}}
	t.Setenv("CORE_SYSTEM_WAKE_TYPES", "LoopRequested")
	over := newWakeNotifier(&fakeWakeSink{}, workflow.NewRunLog(nil), workflow.NewWakeLog(nil), "127.0.0.1:1", nil, sch)
	if !over.wakeDeclared("ReconcileTick") || over.wakeDeclared("LoopRequested") {
		t.Fatal("Scheme 显式清单应覆盖事件声明")
	}
}
