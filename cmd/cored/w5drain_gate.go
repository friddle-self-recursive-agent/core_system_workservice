// w5drain_gate.go —— issue #82 restart 前排空闸（纯新增文件 + init 独立 listener，零既有文件改动）。
//
// 为什么独立 listener：cmd/cored 主 mux 属既有契约面（本波禁止改 main.go），沿用 ctx37_serve.go
// 的 init 装配范式——env CORE_SYSTEM_W5DRAIN_ADDR 缺席=零 listener 零 stdout 行（go test /
// 既有 cored 行为面完全不变）；`cored version` 子命令亦跳过（部署探针不误起闸面）。
//
// 接口（仅回环，部署侧自更新/watchdog 在 systemctl restart 前调用）：
//
//	GET  /w5drain/healthz                        装配锚
//	GET  /w5drain/status?db=&lockDir=            现势在途 service 会话数 + 放行判定（只读，200 带 decision）
//	POST /w5drain/gate?wait=30s&db=&lockDir=     排空闸：在途>0 或状态不可知=409 拒绝换装；静止点=200 放行
//	POST /w5drain/notify                         宿主/会话优雅退出前通知（exitCode+signal+completed，幂等留痕）
//	GET  /w5drain/recover                        重启后 lazy 全局恢复扫描预览（dry-run，零写账零出站）
//	POST /w5drain/recover                        真扫+幂等留痕+回执缺失事件出站（绝不发完成回执）
//
// 判定纪律：宁拒不降级——状态源不可知（无 DB 且无锁目录/读失败）时 decision.allow=false，
// 不把「查不到」冒充「已静止」；在途快照含所有未终态 service 拉起投影（pid 死但投影未翻终态
// 也算 unresolved，须先经 /w5drain/recover 收口，不得静默换装）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// env 契约（部署侧注入；公开仓不含真实路径）。
const (
	W5DrainEnvAddr    = "CORE_SYSTEM_W5DRAIN_ADDR"           // 独立 listener 地址（缺席=面缺席）
	W5DrainEnvDB      = "CORE_SYSTEM_W5DRAIN_DB"             // 运行态 DB 显式路径（优先）
	W5DrainEnvLockDir = "CORE_SYSTEM_SERVICE_SPAWN_LOCK_DIR" // service spawn 单飞锁目录（plugin 同 env）
	W5DrainEnvLedger  = "CORE_SYSTEM_W5DRAIN_LEDGER"         // 幂等留痕账路径
	W5DrainEnvEvent   = "CORE_SYSTEM_W5DRAIN_EVENT_URL"      // 回执缺失事件注入面 URL（/v1/events；缺席=只留账不出站）
	W5DrainEnvBootID  = "CORE_SYSTEM_W5DRAIN_BOOT_ID"        // 重启幂等 boot id（缺省=进程启动时刻）
	W5DrainPath       = "/w5drain"
)

// W5DrainSession 一条在途 service 会话（运行态投影 + plugin 锁目录两源合并，按 key 去重）。
type W5DrainSession struct {
	Key      string `json:"key"`
	Workflow string `json:"workflow,omitempty"`
	Run      int64  `json:"run,omitempty"`
	Node     string `json:"node,omitempty"`
	Session  string `json:"session,omitempty"`
	Source   string `json:"source"` // rt_service_spawns | spawn-lock
	Alive    bool   `json:"alive"`  // 锚活性（pid:<n> 可证；opaque session id 不可证=false）
	At       string `json:"at,omitempty"`
}

// W5DrainAnchorAlive 会话锚活性探针（pid:<n> 走 kill(pid,0)，EPERM=他属主进程仍在；
// opaque session id 无可证活性=false——诚实"不可证"而非默认存活）。
func W5DrainAnchorAlive(anchor string) bool {
	anchor = strings.TrimSpace(anchor)
	if !strings.HasPrefix(anchor, "pid:") {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(anchor, "pid:")))
	if err != nil || pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return err == syscall.EPERM // 进程在（他属主）
	}
	return true
}

// ListW5DrainSessions 两源合并查在途 service 会话：
//
//	① rt_service_spawns 未终态行（status=spawned/空——run 挂 service 的权威投影）；
//	② plugin service-spawn 单飞锁（活 pid=宿主子进程确在；陈旧锁=死 pid 不计数）。
//
// store=nil 且 lockDir="" 返回空集，调用方须据「状态源不可知」走 fail-closed。
func ListW5DrainSessions(store runtimestore.Store, lockDir string, now time.Time) ([]W5DrainSession, error) {
	out := []W5DrainSession{}
	seen := map[string]bool{}
	add := func(s W5DrainSession) {
		if seen[s.Key] {
			return
		}
		seen[s.Key] = true
		out = append(out, s)
	}
	if store != nil {
		var since int64
		for {
			rows, err := store.ListServiceSpawns(500, since)
			if err != nil {
				return nil, fmt.Errorf("w5drain 读 rt_service_spawns: %w", err)
			}
			for _, row := range rows {
				status := strings.ToLower(strings.TrimSpace(row.Status))
				if status != strings.ToLower(workflow.SpawnSpawned) && status != "" {
					continue // completed|failed=终态——不算在途
				}
				sess := strings.TrimSpace(row.Session)
				add(W5DrainSession{
					Key:      W5DrainNoticeKey("session", row.Workflow, row.Run, row.Node, sess),
					Workflow: row.Workflow, Run: row.Run, Node: row.Node, Session: sess,
					Source: "rt_service_spawns", Alive: W5DrainAnchorAlive(sess), At: row.At,
				})
			}
			if len(rows) < 500 {
				break
			}
			since = rows[len(rows)-1].Cursor
			if since <= 0 {
				break // 读数不前进=防御性停（不热循环）
			}
		}
	}
	dir := strings.TrimSpace(lockDir)
	if dir != "" {
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("w5drain 读 service spawn 锁目录 %s: %w", dir, err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".lock") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue // 锁文件瞬时消失=无锁（不阻断排空判定）
			}
			var lk struct {
				Key      string `json:"key"`
				PID      int    `json:"pid"`
				At       int64  `json:"at"`
				Workflow string `json:"workflow"`
				Run      int64  `json:"run"`
				Node     string `json:"node"`
			}
			if json.Unmarshal(raw, &lk) != nil || lk.PID <= 0 {
				continue // 坏锁=不计数（明确不冒充在途）
			}
			if err := syscall.Kill(lk.PID, 0); err != nil && err != syscall.EPERM {
				continue // 死 pid 陈旧锁=plugin 下次会自动清，不阻塞换装
			}
			key := strings.TrimSpace(lk.Key)
			if key == "" {
				key = strings.TrimSuffix(e.Name(), ".lock")
			}
			wf, run, node := strings.TrimSpace(lk.Workflow), lk.Run, strings.TrimSpace(lk.Node)
			if wf == "" || run == 0 || node == "" {
				segs := strings.Split(key, ":")
				if len(segs) >= 3 {
					wf, node = segs[0], strings.Join(segs[2:], ":")
					run, _ = strconv.ParseInt(segs[1], 10, 64)
				}
			}
			sess := fmt.Sprintf("pid:%d", lk.PID)
			at := ""
			if lk.At > 0 {
				at = time.UnixMilli(lk.At).UTC().Format(time.RFC3339Nano)
			}
			add(W5DrainSession{
				Key:      W5DrainNoticeKey("session", wf, run, node, sess),
				Workflow: wf, Run: run, Node: node, Session: sess,
				Source: "spawn-lock", Alive: true, At: at,
			})
		}
	}
	_ = now // 会话行自身携 at；now 留给调用方决策时间戳，保持纯函数签名可测
	return out, nil
}

// W5DrainDecision 排空判定（allow=false 一律拒绝换装；reason 显式留痕，不静默）。
type W5DrainDecision struct {
	Allow    bool             `json:"allow"`
	Reason   string           `json:"reason"`
	Active   int              `json:"active"`
	Degraded bool             `json:"degraded,omitempty"`
	Sessions []W5DrainSession `json:"sessions"`
	QuietAt  string           `json:"quietAt,omitempty"` // 放行时的静止点时间戳
	At       string           `json:"at"`
	Note     string           `json:"note,omitempty"` // 状态源错误等观测注记
}

// DecideW5Drain 判定器（纯函数）：状态不可知=拒绝；在途>0=拒绝；零在途且源可信=放行。
func DecideW5Drain(sessions []W5DrainSession, degraded bool, now time.Time) W5DrainDecision {
	d := W5DrainDecision{
		Allow: false, Active: len(sessions), Degraded: degraded,
		Sessions: sessions, At: now.UTC().Format(time.RFC3339Nano),
	}
	switch {
	case degraded:
		d.Reason = "state-unknown（状态源不可知——fail-closed 拒绝换装，不把查不到冒充静止）"
	case len(sessions) > 0:
		d.Reason = "active-service-sessions（在途 service 会话未排空——拒绝换装，先等静止点/显式收口）"
	default:
		d.Allow = true
		d.Reason = "quiet-point（无在途 service 会话——允许换装/重启）"
		d.QuietAt = d.At
	}
	return d
}

// W5DrainWaitOptions 等待静止点（部署侧 `?wait=30s` 的纯函数内核，测试可注入伪时钟/伪查询）。
type W5DrainWaitOptions struct {
	Query   func() ([]W5DrainSession, bool, error) // 每次返回 (在途, 状态不可知, 错误)
	Poll    time.Duration
	Timeout time.Duration
	Sleep   func(time.Duration)
}

// WaitForW5DrainQuiet 轮询到静止点：期间任一拍源不可知=立即拒绝（不拿旧快照冒充新快照）；
// 超时=返回最后一拍拒绝判定（正文带 reason，调用方 409）；ctx 取消=返回 ctx.Err。
func WaitForW5DrainQuiet(ctx context.Context, opts W5DrainWaitOptions) (W5DrainDecision, error) {
	if opts.Query == nil {
		return W5DrainDecision{}, fmt.Errorf("w5drain wait: 缺 Query")
	}
	poll := opts.Poll
	if poll <= 0 {
		poll = time.Second
	}
	sleep := opts.Sleep
	if sleep == nil {
		sleep = func(d time.Duration) { time.Sleep(d) }
	}
	deadline := time.Now().Add(opts.Timeout)
	last := W5DrainDecision{Allow: false, Reason: "not-polled"}
	for {
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		default:
		}
		sessions, degraded, err := opts.Query()
		if err != nil {
			return last, err
		}
		last = DecideW5Drain(sessions, degraded, time.Now())
		if last.Allow {
			return last, nil
		}
		if degraded {
			return last, nil // fail-closed 立即拒绝（不再等）
		}
		if !time.Now().Before(deadline) {
			last.Reason += "（等待静止点超时）"
			return last, nil
		}
		wait := minW5DrainDuration(poll, time.Until(deadline))
		if opts.Sleep != nil {
			sleep(wait) // 注入口：测试零真实等待（伪时钟自行推进 FakeNow）
			continue
		}
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func minW5DrainDuration(a, b time.Duration) time.Duration {
	if b > 0 && a > b {
		return b
	}
	return a
}

// init 装配（env 缺席零副作用；沿用 ctx37 独立 listener 范式，不动 main.go）。
func init() {
	addr := strings.TrimSpace(os.Getenv(W5DrainEnvAddr))
	if addr == "" {
		return
	}
	// version 子命令是 watchdog/自更新高频探针——不因探针误起排空 listener。
	for _, a := range os.Args[1:] {
		if a == "version" {
			return
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cored: w5drain 排空面监听失败 %s（部署侧排空闸缺席）: %v\n", addr, err)
		return
	}
	fmt.Printf("CORED_W5DRAIN_READY addr=%s\n", ln.Addr().String())
	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("GET "+W5DrainPath+"/healthz", func(w http.ResponseWriter, _ *http.Request) {
			writeW5DrainJSON(w, http.StatusOK, map[string]any{"ok": true, "face": "w5drain", "version": "v1"})
		})
		mux.HandleFunc("GET "+W5DrainPath+"/status", w5drainStatusHandler)
		mux.HandleFunc("POST "+W5DrainPath+"/gate", w5drainGateHandler)
		mux.HandleFunc("POST "+W5DrainPath+"/notify", w5drainNotifyHandler)
		mux.HandleFunc("GET "+W5DrainPath+"/recover", w5drainRecoverHandler(false))
		mux.HandleFunc("POST "+W5DrainPath+"/recover", w5drainRecoverHandler(true))
		srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "cored: w5drain 排空面退场: %v\n", err)
		}
	}()
}

func writeW5DrainJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.Header().Set("cache-control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// w5drainRuntime 延迟装配（init 期 store/账本尚未可知；首次 HTTP 调用才开，进程内复用）。
type w5drainRuntime struct {
	mu       sync.Mutex
	stores   map[string]runtimestore.Store
	ledger   *W5DrainLedger
	ledgerAt string
}

var w5drainRT = &w5drainRuntime{stores: map[string]runtimestore.Store{}}

func (rt *w5drainRuntime) store(path string) (runtimestore.Store, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, nil
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if s, ok := rt.stores[path]; ok {
		return s, nil
	}
	s, err := runtimestore.Open(runtimestore.DriverName, path)
	if err != nil {
		return nil, fmt.Errorf("w5drain 运行态 DB 打开 %s: %w", path, err)
	}
	rt.stores[path] = s
	return s, nil
}

func (rt *w5drainRuntime) ledgerOf(path string) (*W5DrainLedger, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	path = strings.TrimSpace(path)
	if path != "" && path == rt.ledgerAt && rt.ledger != nil {
		return rt.ledger, nil
	}
	l, err := OpenW5DrainLedger(path)
	if err != nil {
		return nil, err
	}
	if path != "" {
		rt.ledger, rt.ledgerAt = l, path
	}
	return l, nil
}

// w5drainLedgerPath env 显式路径优先；缺省落用户 state 目录（绝不落公开仓）；
// 用户目录不可得=空串（进程内账，诚实降级）。
func w5drainLedgerPath() string {
	if p := strings.TrimSpace(os.Getenv(W5DrainEnvLedger)); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "state", "cored-w5drain-notices.jsonl")
}

// w5drainSources HTTP 请求 → (store, lockDir, 源注记)；db/lockDir query 可覆盖 env（诊断用）。
func (rt *w5drainRuntime) sources(r *http.Request) (runtimestore.Store, string, string, bool) {
	q := r.URL.Query()
	db := strings.TrimSpace(q.Get("db"))
	if db == "" {
		db = strings.TrimSpace(os.Getenv(W5DrainEnvDB))
	}
	if db == "" {
		db = strings.TrimSpace(os.Getenv("CORE_SYSTEM_RUNTIME_DB"))
	}
	if db == "" {
		db = strings.TrimSpace(os.Getenv("CORE_SYSTEM_OPS_DB"))
	}
	lockDir := strings.TrimSpace(q.Get("lockDir"))
	if lockDir == "" {
		lockDir = strings.TrimSpace(os.Getenv(W5DrainEnvLockDir))
	}
	store, err := rt.store(db)
	note := ""
	degraded := false
	if err != nil {
		note = err.Error()
		degraded = true
	}
	if store == nil && lockDir == "" {
		degraded = true
		note = "未配置运行态 DB 与 service spawn 锁目录——状态不可知，fail-closed 拒绝换装"
	}
	return store, lockDir, note, degraded
}

func (rt *w5drainRuntime) current(r *http.Request, now time.Time) (W5DrainDecision, error) {
	store, lockDir, note, degraded := rt.sources(r)
	sessions, err := ListW5DrainSessions(store, lockDir, now)
	if err != nil {
		degraded = true
		if note == "" {
			note = err.Error()
		} else {
			note += "；" + err.Error()
		}
		sessions = nil
	}
	d := DecideW5Drain(sessions, degraded, now)
	d.Note = note
	return d, err
}

func w5drainStatusHandler(w http.ResponseWriter, r *http.Request) {
	d, err := w5drainRT.current(r, time.Now())
	if err != nil {
		d.Note = strings.TrimSpace(d.Note + " " + err.Error())
	}
	writeW5DrainJSON(w, http.StatusOK, d) // 只读观察面恒 200，allow 字段即判定
}

func w5drainGateHandler(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	d, err := w5drainRT.current(r, now)
	if err != nil {
		writeW5DrainJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok": false, "reason": "state-read-error", "error": err.Error(),
		})
		return
	}
	if !d.Allow {
		waitRaw := strings.TrimSpace(r.URL.Query().Get("wait"))
		if waitRaw != "" {
			if timeout, perr := time.ParseDuration(waitRaw); perr == nil && timeout > 0 {
				if timeout > 5*time.Minute {
					timeout = 5 * time.Minute
				}
				query := func() ([]W5DrainSession, bool, error) {
					nd, qerr := w5drainRT.current(r, time.Now())
					return nd.Sessions, nd.Degraded, qerr
				}
				if waited, werr := WaitForW5DrainQuiet(r.Context(), W5DrainWaitOptions{
					Query: query, Poll: time.Second, Timeout: timeout,
				}); werr == nil {
					d = waited
					d.Note = "等待静止点后重判：" + d.Reason
				}
			}
		}
	}
	if !d.Allow {
		writeW5DrainJSON(w, http.StatusConflict, map[string]any{
			"ok": false, "decision": d,
			"hint": "禁止换装/重启；等静止点后重试或先 POST /w5drain/recover 收口孤儿会话",
		})
		return
	}
	writeW5DrainJSON(w, http.StatusOK, map[string]any{"ok": true, "decision": d})
}

func w5drainNotifyHandler(w http.ResponseWriter, r *http.Request) {
	var raw W5DrainNotice
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeW5DrainJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "载荷不可解析: " + err.Error()})
		return
	}
	n, err := NormalizeW5DrainNotice(raw, time.Now())
	if err != nil {
		writeW5DrainJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	l, err := w5drainRT.ledgerOf(w5drainLedgerPath())
	if err != nil {
		writeW5DrainJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	added, err := l.Add(n)
	if err != nil {
		writeW5DrainJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	code := http.StatusCreated
	if !added {
		code = http.StatusOK // 重复通知幂等 noop
	}
	writeW5DrainJSON(w, code, map[string]any{
		"ok": true, "duplicate": !added, "key": n.Key,
		"completed": n.Completed, // 原样回显事实——disposed/SIGTERM 恒 false
	})
}
