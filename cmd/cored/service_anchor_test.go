package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestServiceSpawnRegistersAnchor #148 根因回归：spawn 回执到手即登记会话锚
// （执行期 corectl sessions 可见），宿主日志路径随投影落账（锚缺席兜底词形），
// pid 降级锚不冒充真实会话不登记。
func TestServiceSpawnRegistersAnchor(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ack      string
		wantSess string
		wantReg  bool
	}{
		{"真实会话锚登记", `{"status":"accepted","sessionId":"session-abc","logPath":"/tmp/host.log"}`, "session-abc", true},
		{"pid 降级锚降级词形登记", `{"status":"accepted","pid":4321,"logPath":"/tmp/host.log"}`, "pid:4321", true},
		{"锚缺席但日志路径落账", `{"status":"accepted","logPath":"/tmp/host.log"}`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, tc.ack)
			}))
			defer srv.Close()

			// #247 探测候选含桥 addr 文件：测试隔离到临时路径，避免命中宿主真实
			// ~/.dsh/service-spawn.addr（活端口会先于测试 srv 被选中/被回写）。
			t.Setenv("CORE_SYSTEM_SERVICE_SPAWN_ADDR_FILE", filepath.Join(t.TempDir(), "absent.addr"))
			spawns := workflow.NewServiceSpawnLog(nil)
			b := newServiceSpawnBridge(spawns, srv.URL, nil, nil, nil, func(string, ...any) {})
			got := make(chan sessionAnchor, 1)
			b.SetSessionRegistrar(func(a sessionAnchor) error {
				got <- a
				return nil
			})

			run := workflow.RunRecord{Run: 412, Workflow: "gh-issue-trigger", Involved: "Repository/global/core_system_workservice#148"}
			node := workflow.NodeView{Name: "developer-system", Phase: "Executing", Service: "developer-system", Op: "develop", Unit: "service"}
			b.SpawnFromRun(run, node)

			deadline := time.Now().Add(2 * time.Second)
			var rec workflow.ServiceSpawnRecord
			for time.Now().Before(deadline) {
				recs := spawns.State().Records
				if len(recs) == 1 && recs[0].Session == tc.wantSess && recs[0].LogPath != "" {
					rec = recs[0]
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			if rec.Session != tc.wantSess {
				t.Fatalf("会话锚回填=%q（期望 %q）", rec.Session, tc.wantSess)
			}
			if rec.LogPath != "/tmp/host.log" {
				t.Fatalf("宿主日志路径回填=%q（期望 /tmp/host.log）", rec.LogPath)
			}
			if tc.wantReg {
				select {
				case a := <-got:
					if a.SessionID != tc.wantSess {
						t.Fatalf("登记锚=%q（期望 %q）", a.SessionID, tc.wantSess)
					}
					if !strings.Contains(a.LastAction, "run=412") || !strings.Contains(a.LastAction, "node=developer-system") {
						t.Fatalf("登记载荷缺 run/node 字段: %q", a.LastAction)
					}
					if a.Phase == "" || a.TaskName != "developer-system" {
						// #148 pid 降级锚词形 service-spawn(pid 锚降级) 同样算在册——相位词随锚形态。
						t.Fatalf("登记载荷相位/任务锚错: %+v", a)
					}
				case <-time.After(100 * time.Millisecond):
					t.Fatal("真实会话锚未向活性账登记")
				}
			} else {
				select {
				case a := <-got:
					t.Fatalf("降级/缺席锚不应登记，实际登记: %+v", a)
				default:
				}
			}
		})
	}
}

// TestServiceLogPathFallback 宿主回执未带 logPath 时按 service-<wf>_<run>_<node>.log 词形兜底。
func TestServiceLogPathFallback(t *testing.T) {
	got := serviceLogPath(workflow.ServiceSpawnRecord{Workflow: "gh-issue-trigger", Run: 429, Node: "developer-system"}, "")
	if !strings.HasSuffix(got, "/logs/service-gh-issue-trigger_429_developer-system.log") {
		t.Fatalf("兜底日志路径词形错: %q", got)
	}
	if p := serviceLogPath(workflow.ServiceSpawnRecord{}, "/explicit/path.log"); p != "/explicit/path.log" {
		t.Fatalf("显式路径应优先: %q", p)
	}
}
