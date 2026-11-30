// selfloop_autostart_test.go —— issue #165：自循环启动自检的「已有活会话」判据——
// service session 不算自循环（验收 3）、跨重启陈旧心跳不算活、瞬时回执算已拉起。
package main

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionliveness"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type selfLoopFakeReg struct{ rows []opslog.SessionHeartbeat }

func (f selfLoopFakeReg) UpsertSessionHeartbeat(opslog.SessionHeartbeat) error { return nil }
func (f selfLoopFakeReg) StaleSessionHeartbeats(time.Time, int) ([]opslog.SessionHeartbeat, error) {
	return nil, nil
}
func (f selfLoopFakeReg) AllSessionHeartbeats(int) ([]opslog.SessionHeartbeat, error) {
	return f.rows, nil
}

func quietLogf(string, ...any) {}

func TestSelfLoopActiveDistinguishesServiceAndStale(t *testing.T) {
	boot := time.Now()
	live := func(id string, at time.Time) opslog.SessionHeartbeat {
		return opslog.SessionHeartbeat{SessionID: id, State: opslog.SessionStateLive, UpdatedAt: at}
	}
	cases := []struct {
		name  string
		rows  []opslog.SessionHeartbeat
		wakes bool
		want  bool
	}{
		{name: "无账无唤醒=未拉起"},
		{
			name: "service session（长任务+taskName）不算自循环",
			rows: []opslog.SessionHeartbeat{{
				SessionID: "session-dev-1", State: opslog.SessionStateLongTask, LongTask: true,
				TaskName: "develop", Phase: "service-spawn", UpdatedAt: boot.Add(time.Second),
			}},
			want: false,
		},
		{
			name: "跨重启陈旧心跳（早于本次启动）不算活",
			rows: []opslog.SessionHeartbeat{live("session-loop-old", boot.Add(-time.Hour))},
			want: false,
		},
		{
			name: "本次启动后的活 root-agent 会话=已拉起",
			rows: []opslog.SessionHeartbeat{live("session-loop-live", boot.Add(time.Second))},
			want: true,
		},
		{
			name:  "唤醒投影瞬时回执=已拉起",
			wakes: true,
			want:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wlk *sessionliveness.Watchdog
			var wakeLog *workflow.WakeLog
			if tc.rows != nil {
				wlk = &sessionliveness.Watchdog{Registry: selfLoopFakeReg{rows: tc.rows}}
			}
			if tc.wakes {
				wakeLog = workflow.NewWakeLog(nil)
				wakeLog.Wake(workflow.TriggerRecord{Type: workflow.LoopType, EventID: "ev-loop"},
					workflow.ExecutorBinding{Target: "root-agent"}, "route")
				if !wakeLog.AttachReceipt("ev-loop", "spawned") {
					t.Fatal("AttachReceipt 应命中")
				}
			}
			got, _ := selfLoopActive(wlk, wakeLog, boot, quietLogf)
			if got != tc.want {
				t.Fatalf("selfLoopActive=%v，欲 %v", got, tc.want)
			}
		})
	}
}

func TestSelfLoopAutoStartConfigDefaults(t *testing.T) {
	c := selfLoopAutoStartConfigOf(scheme.SelfLoopAdapterView{})
	if c.holdFile != defaultSelfLoopHoldFile || c.delay != defaultSelfLoopDelay ||
		c.dedupKey != defaultSelfLoopDedupKey || c.involved != defaultSelfLoopInvolved {
		t.Fatalf("缺省配置不符: %+v", c)
	}
}
