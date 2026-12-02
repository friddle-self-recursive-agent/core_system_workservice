// service_bridge_247_test.go —— issue #247：spawn 桥投递前 1s 活性探测。addr 指向已关闭
// 端口时不再伪装 spawned 空壳/空转 3 次退避，而是落 spawn-error + failureEdge 并立即
// Escalate；同 run+node 连续 2 次即满足失败终态判据。
package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// waitSpawnStatus 轮询拉起投影直到最新记录命中 status（goroutine 异步落账）。
func waitSpawnStatus(t *testing.T, spawns *workflow.ServiceSpawnLog, status string, n int) workflow.ServiceSpawnState {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := spawns.State()
		if len(st.Records) >= n && st.Records[n-1].Status == status {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := spawns.State()
	t.Fatalf("等待第 %d 条拉起记录 status=%s 超时，got=%+v", n, status, st.Records)
	return st
}

// TestServiceSpawnBridgeUnreachable247 端口对不上（addr 无人监听）→ spawn-error +
// failureEdge=spawn-unreachable + 立即升级；重试仍不可达 → 连续计数=2。
func TestServiceSpawnBridgeUnreachable247(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("临时监听: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // 关闭=端口无人监听（复现 addr 陈旧端口）
	t.Setenv("CORE_SYSTEM_SERVICE_SPAWN_ADDR_FILE", filepath.Join(t.TempDir(), "absent.addr"))

	spawns := workflow.NewServiceSpawnLog(nil)
	b := newServiceSpawnBridge(spawns, addr, nil, nil, nil, func(string, ...any) {})
	var escalated atomic.Int32
	var edgeSeen atomic.Value
	b.SetEscalator(func(_ workflow.ServiceSpawnRecord, failureEdge, _ string) {
		escalated.Add(1)
		edgeSeen.Store(failureEdge)
	})

	run := workflow.RunRecord{Run: 42, Workflow: "gh-issue-trigger", Phase: "Executing"}
	node := workflow.NodeView{Name: "developer-system", Phase: "Executing", Service: "developer-system", Op: "develop"}
	b.SpawnFromRun(run, node)
	st := waitSpawnStatus(t, spawns, workflow.SpawnError, 1)
	rec := st.Records[0]
	if rec.FailureEdge != "spawn-unreachable" {
		t.Fatalf("#247 failureEdge 应为 spawn-unreachable，got=%q", rec.FailureEdge)
	}
	if rec.Session != "" {
		t.Fatalf("#247 不可达记录不应带会话锚（不伪装已拉起），got=%q", rec.Session)
	}
	if !strings.Contains(rec.Error, addr) || !strings.Contains(rec.Error, "不可达") {
		t.Fatalf("#247 Error 应带 addr 与不可达因由，got=%q", rec.Error)
	}
	if escalated.Load() != 1 {
		t.Fatalf("#247 首次不可达应立即 Escalate 一次，got=%d", escalated.Load())
	}
	if got, _ := edgeSeen.Load().(string); got != "spawn-unreachable" {
		t.Fatalf("#247 Escalate failureEdge 词形不符，got=%q", got)
	}

	// 重试再派发：单飞不吞（spawn-error 非在途态），连续计数=2。
	b.SpawnFromRun(run, node)
	st = waitSpawnStatus(t, spawns, workflow.SpawnError, 2)
	if got := spawns.SpawnErrorStreak(42, "developer-system"); got != 2 {
		t.Fatalf("#247 连续 2 次 spawn-error 计数=2，got=%d", got)
	}
	if st.Records[1].Seq <= st.Records[0].Seq {
		t.Fatalf("#247 重试应落新 seq，got=%+v", st.Records)
	}
}

// TestServiceSpawnBridgeHealth247 读面暴露 addr/env/file 一致性与可达性——巡检/控制台
// 一眼可见端口漂移（文件存在且与 env 不同 + 两端口皆无人监听）。
func TestServiceSpawnBridgeHealth247(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("临时监听: %v", err)
	}
	dead := ln.Addr().String()
	_ = ln.Close()

	dir := t.TempDir()
	addrFile := filepath.Join(dir, "service-spawn.addr")
	if err := osWriteFile(addrFile, dead+"\n"); err != nil {
		t.Fatalf("写 addr 文件: %v", err)
	}
	t.Setenv("CORE_SYSTEM_SERVICE_SPAWN_ADDR_FILE", addrFile)
	spawns := workflow.NewServiceSpawnLog(nil)
	b := newServiceSpawnBridge(spawns, "127.0.0.1:1", nil, nil, nil, nil)
	h := b.BridgeHealth()
	if reachable, _ := h["reachable"].(bool); reachable {
		t.Fatalf("#247 双候选都不可达时 reachable 应为 false，got=%v", h)
	}
	if consistent, _ := h["consistent"].(bool); consistent {
		t.Fatalf("#247 env/file addr 不同应报 inconsistent，got=%v", h)
	}
	if got, _ := h["failureEdge"].(string); got != "spawn-unreachable" {
		t.Fatalf("#247 health failureEdge 应为 spawn-unreachable，got=%v", h)
	}
	if got, _ := h["fileAddr"].(string); got != dead {
		t.Fatalf("#247 health fileAddr=%q，期望 %q", got, dead)
	}
}

// TestServiceSpawnBridgeHealthMissingFile247 addr 文件缺席时不能报「一致」：env 仍可达
// 但文件缺失本身就是端口回写链缺口，巡检必须一眼可见。
func TestServiceSpawnBridgeHealthMissingFile247(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"spawned"}`))
	}))
	defer srv.Close()
	envAddr := strings.TrimPrefix(srv.URL, "http://")

	t.Setenv("CORE_SYSTEM_SERVICE_SPAWN_ADDR_FILE", filepath.Join(t.TempDir(), "absent.addr"))
	spawns := workflow.NewServiceSpawnLog(nil)
	b := newServiceSpawnBridge(spawns, envAddr, nil, nil, nil, nil)
	h := b.BridgeHealth()
	if reachable, _ := h["reachable"].(bool); !reachable {
		t.Fatalf("#247 env 地址可达时 reachable 应为 true，got=%v", h)
	}
	if present, _ := h["addrFilePresent"].(bool); present {
		t.Fatalf("#247 addr 文件缺席应报 addrFilePresent=false，got=%v", h)
	}
	if consistent, _ := h["consistent"].(bool); consistent {
		t.Fatalf("#247 addr 文件缺席不能报 consistent=true，got=%v", h)
	}
}

// osWriteFile 测试小工具（避免为一行写文件引入额外依赖）。
func osWriteFile(path, data string) error {
	return os.WriteFile(path, []byte(data), 0o600)
}

// TestServiceSpawnBridgeAddrFileRefresh247 addr 文件即真相：env 停在旧端口、文件已写新
// 端口（dsh rebind 后的正确文件）→ 投递按文件地址成功，不再死守启动时 env。
func TestServiceSpawnBridgeAddrFileRefresh247(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"spawned","pid":247,"sessionId":"session-test-247"}`))
	}))
	defer srv.Close()
	fileAddr := strings.TrimPrefix(srv.URL, "http://")

	dir := t.TempDir()
	addrFile := filepath.Join(dir, "service-spawn.addr")
	if err := osWriteFile(addrFile, fileAddr+"\n"); err != nil {
		t.Fatalf("写 addr 文件: %v", err)
	}
	t.Setenv("CORE_SYSTEM_SERVICE_SPAWN_ADDR_FILE", addrFile)

	spawns := workflow.NewServiceSpawnLog(nil)
	// env=已关闭端口（复现启动时读到的旧 addr），文件=新实例真实监听端口。
	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("临时监听: %v", err)
	}
	dead := deadLn.Addr().String()
	_ = deadLn.Close()
	b := newServiceSpawnBridge(spawns, dead, nil, nil, nil, nil)

	run := workflow.RunRecord{Run: 43, Workflow: "gh-issue-trigger", Phase: "Executing"}
	node := workflow.NodeView{Name: "developer-system", Phase: "Executing", Service: "developer-system", Op: "develop"}
	b.SpawnFromRun(run, node)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := spawns.State()
		if len(st.Records) == 1 && st.Records[0].Session == "session-test-247" {
			if st.Records[0].Status != workflow.SpawnSpawned {
				t.Fatalf("#247 文件地址投递成功应保持 spawned，got=%q", st.Records[0].Status)
			}
			h := b.BridgeHealth()
			if ok, _ := h["reachable"].(bool); !ok {
				t.Fatalf("#247 新 addr 应可达，health=%v", h)
			}
			if got, _ := h["addr"].(string); got != fileAddr {
				t.Fatalf("#247 应采用文件 addr=%q，got=%q", fileAddr, got)
			}
			if consistent, _ := h["consistent"].(bool); consistent {
				t.Fatalf("#247 env/file 不同应报 inconsistent，got=%v", h)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("#247 文件地址刷新后应投递成功，got=%+v", spawns.State().Records)
}

// TestServiceSpawnBridgeAddrFileSelfHeal247 探测通过而 addr 文件停在旧端口时原子回写：
// 本拍读数仍展示回写前文件值（repaired=true 留痕），下一拍才回到 consistent=true；
// 文件权限 0600、内容=活性 addr（端口漂移在发现当拍自愈，cored 重启读得到活端口）。
func TestServiceSpawnBridgeAddrFileSelfHeal247(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"spawned"}`))
	}))
	defer srv.Close()
	live := strings.TrimPrefix(srv.URL, "http://")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("临时监听: %v", err)
	}
	dead := ln.Addr().String()
	_ = ln.Close()

	dir := t.TempDir()
	addrFile := filepath.Join(dir, "service-spawn.addr")
	if err := osWriteFile(addrFile, dead+"\n"); err != nil {
		t.Fatalf("写 addr 文件: %v", err)
	}
	t.Setenv("CORE_SYSTEM_SERVICE_SPAWN_ADDR_FILE", addrFile)
	spawns := workflow.NewServiceSpawnLog(nil)
	b := newServiceSpawnBridge(spawns, live, nil, nil, nil, func(string, ...any) {})

	h := b.BridgeHealth()
	if repaired, _ := h["repaired"].(bool); !repaired {
		t.Fatalf("#247 探测到活端口而文件陈旧应回写并报 repaired=true，got=%v", h)
	}
	if got, _ := h["fileAddr"].(string); got != dead {
		t.Fatalf("#247 自愈拍仍应展示回写前 fileAddr=%q，got=%q", dead, got)
	}
	if consistent, _ := h["consistent"].(bool); consistent {
		t.Fatalf("#247 自愈拍的一致性应基于回写前观测（false），got=%v", h)
	}
	raw, err := os.ReadFile(addrFile)
	if err != nil {
		t.Fatalf("读回写后 addr 文件: %v", err)
	}
	if got := strings.TrimSpace(string(raw)); got != live {
		t.Fatalf("#247 addr 文件应回写为活端口 %q，got=%q", live, got)
	}
	info, err := os.Stat(addrFile)
	if err != nil {
		t.Fatalf("stat addr 文件: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("#247 addr 文件权限应 0600，got=%o", perm)
	}
	h2 := b.BridgeHealth()
	if consistent, _ := h2["consistent"].(bool); !consistent {
		t.Fatalf("#247 回写后下一拍应 consistent=true，got=%v", h2)
	}
	if repaired, _ := h2["repaired"].(bool); repaired {
		t.Fatalf("#247 文件已一致时不应再报 repaired，got=%v", h2)
	}
}

// TestServiceSpawnBridgeNoShellSpawn247 投递前探测失败不写 spawned 空壳：records 首条即
// spawn-error（无会话锚），spawned 受理计数不涨；两次不可达满足连续 2 次失败终态判据。
func TestServiceSpawnBridgeNoShellSpawn247(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("临时监听: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	t.Setenv("CORE_SYSTEM_SERVICE_SPAWN_ADDR_FILE", filepath.Join(t.TempDir(), "absent.addr"))

	spawns := workflow.NewServiceSpawnLog(nil)
	b := newServiceSpawnBridge(spawns, addr, nil, nil, nil, func(string, ...any) {})
	var escalated atomic.Int32
	b.SetEscalator(func(workflow.ServiceSpawnRecord, string, string) { escalated.Add(1) })

	run := workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger", Phase: "Executing"}
	node := workflow.NodeView{Name: "developer-system", Phase: "Executing", Service: "developer-system", Op: "develop"}
	b.SpawnFromRun(run, node)
	b.SpawnFromRun(run, node)
	st := waitSpawnStatus(t, spawns, workflow.SpawnError, 2)
	for i, rec := range st.Records {
		if rec.Status != workflow.SpawnError {
			t.Fatalf("#247 第 %d 条记录应为 spawn-error（不得出现 spawned 空壳），got=%+v", i+1, rec)
		}
		if rec.Session != "" {
			t.Fatalf("#247 spawn-error 不应带会话锚，got=%q", rec.Session)
		}
		if rec.FailureEdge != "spawn-unreachable" {
			t.Fatalf("#247 failureEdge 应为 spawn-unreachable，got=%q", rec.FailureEdge)
		}
	}
	if st.Spawned != 0 {
		t.Fatalf("#247 探测失败的尝试不应计入 spawned 受理数，got=%d", st.Spawned)
	}
	if got := spawns.SpawnErrorStreak(77, "developer-system"); got != 2 {
		t.Fatalf("#247 连续 2 次 spawn-error 计数=2，got=%d", got)
	}
	if escalated.Load() != 2 {
		t.Fatalf("#247 每次不可达都应立即 Escalate，got=%d", escalated.Load())
	}
}
