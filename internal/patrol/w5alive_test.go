// w5alive_test.go —— issue #81 可证伪单测：假 mtime 不冒充、seq 停更判死、跨 profile
// 不串、dedup 语义键、事件注册闸门、留痕；并校验 deploy/w5alive_* 写入端/探针契约。
package patrol

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const w5AliveSchemeYAML = `apiVersion: core/v1
kind: Scheme
metadata: {name: w5-alive, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Provider, builtin: true, storage: global/providers/<name>.yaml}
  eventTypes:
    - {type: SessionStalled, source: core, defaultLevel: error, dedup: "session:<id>", route: root-agent+notification/*}
    - {type: ApprovalNeeded, source: "permission|core", defaultLevel: warn, dedup: "<rule>:<obj>", route: notification/*}
`

const w5NoStallSchemeYAML = `apiVersion: core/v1
kind: Scheme
metadata: {name: w5-no-stall, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Provider, builtin: true, storage: global/providers/<name>.yaml}
  eventTypes:
    - {type: ReconcileTick, source: core, defaultLevel: info, dedup: "reconcile:<at>", route: dead-letter}
`

type w5AliveSink struct{ events []*eventbus.Event }

func (s *w5AliveSink) Publish(e *eventbus.Event) error {
	cp := *e
	s.events = append(s.events, &cp)
	return nil
}

func w5AliveSch(t *testing.T, raw string) *scheme.Scheme {
	t.Helper()
	sch, err := scheme.Load([]byte(raw))
	if err != nil {
		t.Fatalf("载入 scheme: %v", err)
	}
	return sch
}

func w5WriteHeartbeat(t *testing.T, root, profile string, hb Heartbeat) string {
	t.Helper()
	path, err := AliveHeartbeatPath(root, profile)
	if err != nil {
		t.Fatalf("心跳路径: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("建目录: %v", err)
	}
	raw, err := json.Marshal(hb)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("写心跳: %v", err)
	}
	return path
}

func w5ReadHeartbeat(t *testing.T, root, profile string) Heartbeat {
	t.Helper()
	path, err := AliveHeartbeatPath(root, profile)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读心跳: %v", err)
	}
	var hb Heartbeat
	if err := json.Unmarshal(raw, &hb); err != nil {
		t.Fatalf("心跳非 JSON: %v (%s)", err, raw)
	}
	return hb
}

func w5AuditLines(t *testing.T, root, profile string) []aliveAudit {
	t.Helper()
	dir, err := AliveProfileDir(root, profile)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, AliveAuditFile))
	if err != nil {
		t.Fatalf("读审计: %v", err)
	}
	var out []aliveAudit
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec aliveAudit
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("审计行非 JSON: %v (%s)", err, line)
		}
		out = append(out, rec)
	}
	return out
}

// TestW5AliveFakeMtimeNeverImpersonates 共享 SESS 新鲜文件 + 被 touch 的陈旧心跳都不得冒充 alive。
func TestW5AliveFakeMtimeNeverImpersonates(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	root := t.TempDir()
	sink := &w5AliveSink{}
	w := NewAliveWatcher(root, "core-headless", w5AliveSch(t, w5AliveSchemeYAML), sink, 0)

	// 共享 SESS 目录里挂死 service 链的新鲜 session 文件（旧判据会误判 alive）。
	shared := filepath.Join(root, "sessions", "--home-friddle--")
	if err := os.MkdirAll(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	decoy := filepath.Join(shared, "session-01874a3f.jsonl.zstd")
	if err := os.WriteFile(decoy, []byte("flush on a closed handle"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(decoy, t0, t0)

	s1, err := w.EvaluateAt(t0)
	if err != nil {
		t.Fatalf("无心跳判定: %v", err)
	}
	if s1.Alive || s1.Reason != "no-heartbeat" {
		t.Fatalf("共享 SESS 新鲜文件不得冒充 alive：%+v", s1)
	}

	// 陈旧内容 + mtime touch 到当前拍：仍按内容 at 判死。
	hbPath := w5WriteHeartbeat(t, root, "core-headless", Heartbeat{Profile: "core-headless", Seq: 7, At: t0.Add(-2 * time.Hour)})
	if err := os.Chtimes(hbPath, t0, t0); err != nil {
		t.Fatal(err)
	}
	s2, err := w.EvaluateAt(t0)
	if err != nil {
		t.Fatalf("假 mtime 判定: %v", err)
	}
	if s2.Alive || s2.Reason != "stale-heartbeat" || s2.Age != 2*time.Hour {
		t.Fatalf("touch mtime 不应冒充推进：%+v", s2)
	}
	// 两段停滞（先无心跳、后假 mtime）：各发一轮，共四条。
	if len(sink.events) != 4 {
		t.Fatalf("两段停滞应各发 SessionStalled+ApprovalNeeded：%+v", sink.events)
	}
	last := sink.events[len(sink.events)-2:]
	if last[0].Type != AliveStalledType || last[1].Type != AliveApprovalType {
		t.Fatalf("事件类型不符：%+v", last)
	}
	for _, e := range sink.events {
		if e.Source != "core" || !strings.Contains(e.Involved, "core-headless") {
			t.Fatalf("事件源/锚不符：%+v", e)
		}
	}
	if last[0].DedupKey != "session:loop-alive:core-headless" ||
		last[1].DedupKey != "loop-alive:stall:core-headless" {
		t.Fatalf("dedup 语义键不符：%q / %q", last[0].DedupKey, last[1].DedupKey)
	}
	if last[0].Level != "error" || last[1].Level != "warn" {
		t.Fatalf("level 须按注册表缺省投影：%q/%q", last[0].Level, last[1].Level)
	}
}

// TestW5AliveSeqStallAndEpisodeDedup seq 停更即死；同段不刷事件；推进后复位；全部留痕。
func TestW5AliveSeqStallAndEpisodeDedup(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	root := t.TempDir()
	sink := &w5AliveSink{}
	w := NewAliveWatcher(root, "core-headless", w5AliveSch(t, w5AliveSchemeYAML), sink, 0)
	hb := Heartbeat{Profile: "core-headless", Seq: 5, At: t0}
	path := w5WriteHeartbeat(t, root, "core-headless", hb)

	s1, err := w.EvaluateAt(t0)
	if err != nil || !s1.Alive || s1.Reason != "heartbeat-advanced" || len(sink.events) != 0 {
		t.Fatalf("首拍新鲜心跳应活且零事件：%+v err=%v events=%d", s1, err, len(sink.events))
	}

	// 内容不变，mtime 再新也不算推进。
	_ = os.Chtimes(path, t0.Add(10*time.Minute), t0.Add(10*time.Minute))
	s2, err := w.EvaluateAt(t0.Add(10 * time.Minute))
	if err != nil || s2.Alive || s2.Reason != "seq-stalled" || len(sink.events) != 2 {
		t.Fatalf("seq 停更应判死并发两事件：%+v err=%v events=%d", s2, err, len(sink.events))
	}

	s3, err := w.EvaluateAt(t0.Add(20 * time.Minute))
	if err != nil || s3.Alive || s3.Reason != "seq-stalled" || len(sink.events) != 2 {
		t.Fatalf("同段重拍不得刷事件：%+v err=%v events=%d", s3, err, len(sink.events))
	}
	if lines := w5AuditLines(t, root, "core-headless"); len(lines) != 3 ||
		lines[0].Reason != "heartbeat-advanced" || lines[1].Reason != "seq-stalled" ||
		len(lines[1].Published) != 2 || len(lines[2].Published) != 0 {
		t.Fatalf("审计未逐拍留痕/去重：%+v", lines)
	}

	// seq 推进+时间前进 → 复活；下一段停滞重新发一轮（同语义键）。
	hb.Seq, hb.At = 6, t0.Add(25*time.Minute)
	w5WriteHeartbeat(t, root, "core-headless", hb)
	s4, err := w.EvaluateAt(t0.Add(26 * time.Minute))
	if err != nil || !s4.Alive || len(sink.events) != 2 {
		t.Fatalf("seq 推进应复活：%+v err=%v", s4, err)
	}
	s5, err := w.EvaluateAt(t0.Add(70 * time.Minute))
	if err != nil || s5.Alive || s5.Reason != "stale-heartbeat" || len(sink.events) != 4 {
		t.Fatalf("新停滞段应再发一轮：%+v err=%v events=%d", s5, err, len(sink.events))
	}
	if sink.events[2].DedupKey != sink.events[0].DedupKey || sink.events[3].DedupKey != sink.events[1].DedupKey {
		t.Fatal("dedup 语义键跨段必须稳定（不含拍点）")
	}
	if lines := w5AuditLines(t, root, "core-headless"); len(lines) != 5 || lines[4].Alive {
		t.Fatalf("复活/再停未留痕：%+v", lines)
	}

	// 状态文件持久化：新评估器复用 seq 基线，不把旧内容当新推进。
	w2 := NewAliveWatcher(root, "core-headless", w5AliveSch(t, w5AliveSchemeYAML), &w5AliveSink{}, 0)
	s6, err := w2.EvaluateAt(t0.Add(71 * time.Minute))
	if err != nil || s6.Alive || s6.LastSeq != 6 {
		t.Fatalf("新进程应继承状态基线：%+v err=%v", s6, err)
	}
}

// TestW5AliveProfileIsolation 别的 profile 的心跳/目录不得冒充本 profile；路径穿越被拒。
func TestW5AliveProfileIsolation(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	root := t.TempDir()
	sch := w5AliveSch(t, w5AliveSchemeYAML)
	sink := &w5AliveSink{}
	core := NewAliveWatcher(root, "core-headless", sch, sink, 0)
	dev := NewAliveWatcher(root, "developer-system", sch, &w5AliveSink{}, 0)

	// 只有 developer-system 有新鲜心跳：core-headless 必须判死。
	w5WriteHeartbeat(t, root, "developer-system", Heartbeat{Profile: "developer-system", Seq: 99, At: t0})
	if s, err := dev.EvaluateAt(t0); err != nil || !s.Alive {
		t.Fatalf("本 profile 心跳应活：%+v err=%v", s, err)
	}
	if s, err := core.EvaluateAt(t0); err != nil || s.Alive || s.Reason != "no-heartbeat" {
		t.Fatalf("跨 profile 不得串活：%+v err=%v", s, err)
	}

	// 路径对了但内容 profile 不符也不算。
	w5WriteHeartbeat(t, root, "core-headless", Heartbeat{Profile: "developer-system", Seq: 100, At: t0})
	if s, err := core.EvaluateAt(t0.Add(time.Minute)); err != nil || s.Alive || s.Reason != "profile-mismatch" {
		t.Fatalf("内容 profile 不符应判死：%+v err=%v", s, err)
	}

	// 路径穿越被拒（不能写进别的 profile 目录冒充）。
	if ValidAliveProfile("../developer-system") || ValidAliveProfile("a/../b") || ValidAliveProfile("") {
		t.Fatal("白名单必须拒绝路径穿越/空 profile")
	}
	if _, err := AliveProfileDir(root, "../developer-system"); err == nil {
		t.Fatal("路径穿越应报错")
	}
	if s, err := NewAliveWatcher(root, "../developer-system", sch, sink, 0).EvaluateAt(t0); err == nil || s.Alive {
		t.Fatalf("非法 profile 应 fail-closed：%+v err=%v", s, err)
	}
	if _, err := os.Stat(filepath.Join(root, "developer-system")); err == nil {
		t.Fatal("非法 profile 不得创建旁路目录")
	}
}

// TestW5AliveUnregisteredGate 未注册事件类型：判死与留痕照常，零发明事件。
func TestW5AliveUnregisteredGate(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	root := t.TempDir()
	sink := &w5AliveSink{}
	w := NewAliveWatcher(root, "core-headless", w5AliveSch(t, w5NoStallSchemeYAML), sink, 0)
	w5WriteHeartbeat(t, root, "core-headless", Heartbeat{Profile: "core-headless", Seq: 3, At: t0.Add(-2 * time.Hour)})
	s, err := w.EvaluateAt(t0)
	if err != nil || s.Alive || s.Reason != "stale-heartbeat" || len(sink.events) != 0 {
		t.Fatalf("未注册须零事件但判死照常：%+v err=%v events=%d", s, err, len(sink.events))
	}
	if lines := w5AuditLines(t, root, "core-headless"); len(lines) != 1 || lines[0].Alive || len(lines[0].Published) != 0 {
		t.Fatalf("未注册缺口未留痕：%+v", lines)
	}
}

// TestW5AliveCorruptStateFailsClosedAndAlerts 基线损坏=判死且告警（状态缺口不静默吞掉）。
func TestW5AliveCorruptStateFailsClosedAndAlerts(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	root := t.TempDir()
	sink := &w5AliveSink{}
	w := NewAliveWatcher(root, "core-headless", w5AliveSch(t, w5AliveSchemeYAML), sink, 0)
	w5WriteHeartbeat(t, root, "core-headless", Heartbeat{Profile: "core-headless", Seq: 9, At: t0})
	dir, err := AliveProfileDir(root, "core-headless")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, AliveStateFile), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := w.EvaluateAt(t0)
	if err == nil || s.Alive || s.Reason != "state-unreadable" || len(sink.events) != 2 {
		t.Fatalf("状态损坏应报错+判死+告警：%+v err=%v events=%d", s, err, len(sink.events))
	}
	if lines := w5AuditLines(t, root, "core-headless"); len(lines) != 1 || lines[0].Reason != "state-unreadable" {
		t.Fatalf("状态缺口未留痕：%+v", lines)
	}
	// 损坏状态被重建：下拍按修好的基线判（同内容 seq=9 不再冒充新推进）。
	s2, err := w.EvaluateAt(t0.Add(time.Minute))
	if err != nil || s2.Alive || s2.Reason != "seq-stalled" || len(sink.events) != 4 {
		t.Fatalf("重建状态后应继续判死：%+v err=%v events=%d", s2, err, len(sink.events))
	}
}

// TestW5AliveDisabledAndRun 关断面：ctx 已取消零评估；Run 周期拍照常留痕。
func TestW5AliveDisabledAndRun(t *testing.T) {
	t0 := time.Now()
	root := t.TempDir()
	w := NewAliveWatcher(root, "core-headless", w5AliveSch(t, w5AliveSchemeYAML), &w5AliveSink{}, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.Run(ctx, time.Millisecond)
	if s := w.LastStatus(); !s.At.IsZero() {
		t.Fatal("已取消 ctx 不得产生判定")
	}
	go w.Run(context.Background(), 5*time.Millisecond)
	deadline := time.After(time.Second)
	for {
		if !w.LastStatus().At.IsZero() {
			break
		}
		select {
		case <-deadline:
			t.Fatal("周期拍未执行")
		case <-time.After(2 * time.Millisecond):
		}
	}
	if s := w.LastStatus(); s.Alive || s.Reason != "no-heartbeat" || s.At.Before(t0) {
		t.Fatalf("周期拍判定异常：%+v", s)
	}
}

// --- deploy/w5alive_* 契约联测 -------------------------------------------------

func w5DeployScript(t *testing.T, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller 失败")
	}
	path := filepath.Join(filepath.Dir(file), "..", "..", "deploy", name)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("脚本缺席 %s: %v", path, err)
	}
	return path
}

func w5RunScript(t *testing.T, script string, args []string, env []string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func w5ProbeFields(t *testing.T, out string) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, tok := range strings.Fields(strings.TrimSpace(out)) {
		kv := strings.SplitN(tok, "=", 2)
		if len(kv) != 2 {
			t.Fatalf("探针输出非 key=value: %q", out)
		}
		m[kv[0]] = kv[1]
	}
	return m
}

// TestW5AliveDeployHeartbeatAtomicAndSeq 写入端：profile 隔离、seq 递增、原子 rename 无残留。
func TestW5AliveDeployHeartbeatAtomicAndSeq(t *testing.T) {
	script := w5DeployScript(t, "w5alive-heartbeat.sh")
	root := t.TempDir()
	for i, want := range []int64{1, 2} {
		out, err := w5RunScript(t, script, []string{"--root", root, "--profile", "core-headless", "--note", "round"}, nil)
		if err != nil {
			t.Fatalf("心跳写入失败 %d: %v (%s)", i, err, out)
		}
		hb := w5ReadHeartbeat(t, root, "core-headless")
		if hb.Seq != want || hb.Profile != "core-headless" || hb.At.IsZero() {
			t.Fatalf("心跳内容不符（seq 须递增）：%+v (%s)", hb, out)
		}
		if !strings.Contains(out, "seq="+fmt.Sprint(want)) {
			t.Fatalf("输出seq不符: %s", out)
		}
		files, err := os.ReadDir(filepath.Join(root, AliveProfilesDir, "core-headless"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.Contains(f.Name(), ".tmp") {
				t.Fatalf("原子 rename 后残留临时文件: %s", f.Name())
			}
		}
	}
	// Go 评估器与 shell 写入端契约一致：首拍读 shell 心跳应判活。
	w := NewAliveWatcher(root, "core-headless", w5AliveSch(t, w5AliveSchemeYAML), &w5AliveSink{}, 0)
	if s, err := w.Evaluate(); err != nil || !s.Alive || s.Seq != 2 {
		t.Fatalf("Go 评估器应认 shell 心跳：%+v err=%v", s, err)
	}

	if _, err := w5RunScript(t, script, []string{"--root", root, "--profile", "developer-system"}, nil); err != nil {
		t.Fatalf("developer-system 心跳写入失败: %v", err)
	}
	if hb := w5ReadHeartbeat(t, root, "developer-system"); hb.Seq != 1 || hb.Profile != "developer-system" {
		t.Fatalf("跨 profile 未隔离：%+v", hb)
	}
	if out, err := w5RunScript(t, script, []string{"--root", root, "--profile", "../developer-system"}, nil); err == nil {
		t.Fatalf("路径穿越 profile 应拒绝: %s", out)
	}
}

// TestW5AliveDeployProbeStallDedupAndIsolation 探针：假 mtime/seq 停更判死、语义键 dedup、
// 跨 profile 不串、复活后新段再发；用桩 corectl 捕获事件参数（零外部副作用）。
func TestW5AliveDeployProbeStallDedupAndIsolation(t *testing.T) {
	probe := w5DeployScript(t, "w5alive-watchdog-probe.sh")
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(bin, "corectl")
	if err := os.WriteFile(stub, []byte("#!/usr/bin/env bash\nprintf '%s\\n' \"$*\" >> \"$CORECTL_LOG\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "ctl.log")
	t0 := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	t0Epoch := t0.Unix()
	hbPath := w5WriteHeartbeat(t, root, "core-headless", Heartbeat{Profile: "core-headless", Seq: 4, At: t0})
	env := []string{"W5ALIVE_CTL=" + stub, "CORECTL_LOG=" + log}

	run := func(now int64) map[string]string {
		t.Helper()
		out, err := w5RunScript(t, probe, []string{"--root", root, "--profile", "core-headless",
			"--ctl", stub, "--now-epoch", fmt.Sprint(now)}, env)
		if err != nil {
			t.Fatalf("探针执行失败: %v (%s)", err, out)
		}
		return w5ProbeFields(t, out)
	}

	// touch 新鲜 mtime 但内容 at 旧 2h → 死（不冒充）。
	_ = os.Chtimes(hbPath, t0.Add(2*time.Hour), t0.Add(2*time.Hour))
	f := run(t0Epoch + 7200)
	if f["alive"] != "0" || f["reason"] != "stale-heartbeat" || f["seq"] != "4" {
		t.Fatalf("假 mtime 不得冒充：%+v", f)
	}
	raw, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(raw), "SessionStalled") || !strings.Contains(string(raw), "ApprovalNeeded") {
		t.Fatalf("停滞须发两事件：%s err=%v", raw, err)
	}
	if !strings.Contains(string(raw), "--dedup session:loop-alive:core-headless") ||
		!strings.Contains(string(raw), "--dedup loop-alive:stall:core-headless") {
		t.Fatalf("dedup 语义键不符：%s", raw)
	}
	run(t0Epoch + 10800)
	raw2, _ := os.ReadFile(log)
	if strings.Count(string(raw2), "\n") != 2 {
		t.Fatalf("同段重拍不得刷事件：%s", raw2)
	}

	// seq 推进 + 时间新鲜 → 活；随后同 seq 再停滞 → 新段事件。
	w5WriteHeartbeat(t, root, "core-headless", Heartbeat{Profile: "core-headless", Seq: 5, At: t0.Add(2 * time.Hour)})
	if f := run(t0Epoch + 7260); f["alive"] != "1" || f["reason"] != "heartbeat-advanced" {
		t.Fatalf("seq 推进应复活：%+v", f)
	}
	if f := run(t0Epoch + 14460); f["alive"] != "0" || f["reason"] != "stale-heartbeat" {
		t.Fatalf("新段停滞：%+v", f)
	}
	raw3, _ := os.ReadFile(log)
	if strings.Count(string(raw3), "\n") != 4 {
		t.Fatalf("新段应再发一轮（共 4 行）：%s", raw3)
	}

	// seq 停更但 at 新鲜 → 死（mtime 无关，纯内容 seq 判据）。
	w5WriteHeartbeat(t, root, "core-headless", Heartbeat{Profile: "core-headless", Seq: 5, At: t0.Add(14460 * time.Second)})
	if f := run(t0Epoch + 14520); f["alive"] != "0" || f["reason"] != "seq-stalled" {
		t.Fatalf("seq 停更应判死：%+v", f)
	}

	// RFC3339Nano 心跳（含小数秒）也须能被 shell 探针正确解析（Go/shell 双实现互认）。
	w5WriteHeartbeat(t, root, "core-headless", Heartbeat{Profile: "core-headless", Seq: 6,
		At: t0.Add(14600*time.Second + 123*time.Millisecond)})
	if f := run(t0Epoch + 14610); f["alive"] != "1" || f["reason"] != "heartbeat-advanced" {
		t.Fatalf("小数秒心跳应判活：%+v", f)
	}

	// 跨 profile：developer-system 有新鲜心跳，core-headless 自己没心跳 → 死。
	otherRoot := t.TempDir()
	w5WriteHeartbeat(t, otherRoot, "developer-system", Heartbeat{Profile: "developer-system", Seq: 42, At: t0})
	out, err := w5RunScript(t, probe, []string{"--root", otherRoot, "--profile", "core-headless",
		"--ctl", stub, "--now-epoch", fmt.Sprint(t0Epoch)}, env)
	if err != nil {
		t.Fatalf("跨 profile 探针: %v (%s)", err, out)
	}
	if f := w5ProbeFields(t, out); f["alive"] != "0" || f["reason"] != "no-heartbeat" {
		t.Fatalf("跨 profile 不得串活：%+v", f)
	}

	// 留痕：每拍一行 JSONL（含未发事件段）。
	audit := filepath.Join(root, AliveProfilesDir, "core-headless", "loop-alive-probe-audit.jsonl")
	lines, err := os.ReadFile(audit)
	if err != nil || strings.Count(string(lines), "\n") != 6 {
		t.Fatalf("探针审计应逐拍留痕 6 行（跨 profile 探针写各自目录）：%s err=%v", lines, err)
	}
}
