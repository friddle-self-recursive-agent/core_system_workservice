// w6resume_scan.go —— issue #90 重启后 lazy 全局恢复扫描（自动装配：启动后一次 + 周期增量）。
//
// 与 #82（w5drain_*）的关系：#82 提供「替换部署前排空闸 + 手动 /w5drain/recover 扫描面」，
// 本文件补 #90 缺的那一半——**不需要人工 corectl 操作**：读同一运行态投影（runtimestore），
// 用同一幂等账（w5drain ledger / W5DrainNoticeKey）、同一回执缺失事件（Escalate），
// 启动后自动扫一次、之后按周期增量重扫；重扫因账本键恒同而零重复上报。
//
// 判定纪律（红线，逐条对齐 issue #90 用户裁决）：
//  1. 全局枚举 status=suspended ∧ suspendWhy=service 的 run（读 DB 全量投影，不限本进程/profile）；
//  2. 反查 service 会话活性：pid:<n> 锚走 #82 的 W5DrainAnchorAlive；dsh sessionId 锚走
//     scheduler 会话心跳账本观测面（w6resume_observe.go）；两源任一可证活=活锚→跳过；
//  3. 会话已死/disposed/宿主通知 completed=false → 只发**回执缺失 Escalate**
//     留账标记恢复候选，收口交 #79 的 service 超时闸 / 父 join 自然收敛——本面绝不写 run 状态、
//     绝不发 ServiceSessionCompleted；
//  4. 启动时间比对：spawn 晚于本进程启动=本进程正常在管会话，lazy 面跳过（不重复处置）；
//     spawn 早于启动/投影缺席/时间不可解析=重启孤儿候选（宁报缺口不静默漏扫）；
//  5. 完成信号幂等：复用 #82 账本键 (kind,workflow,run,node,session)，重复扫描/重启不重复上报；
//  6. 与 watchdog 解耦：活性用会话实体账本/锚，不用共享目录 mtime（#81）。
//
// 零副作用纪律：init 仅在 CORE_SYSTEM_W6RESUME_ENABLE=1（部署装配注入）时起后台 goroutine；
// go test / cored version 探针一律零 listener、零 goroutine、零 stdout 行。
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheduler"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 部署装配 env 契约（公开仓不含真实路径；缺省值=诚实降级不猜）。
const (
	W6ResumeEnvEnable   = "CORE_SYSTEM_W6RESUME_ENABLE"    // "1"=起自动 lazy 扫描（缺省关闭，go test 零副作用）
	W6ResumeEnvDB       = "CORE_SYSTEM_W6RESUME_DB"        // 运行态 DB 显式路径（缺省复用 CORE_SYSTEM_RUNTIME_DB / OPS_DB）
	W6ResumeEnvOpsDB    = "CORE_SYSTEM_OPS_DB"             // 会话心跳账本 DB（session 锚活性观测源）
	W6ResumeEnvEvent    = "CORE_SYSTEM_W6RESUME_EVENT_URL" // 回执缺失事件注入面（缺省复用 W5Drain event URL）
	W6ResumeEnvInterval = "CORE_SYSTEM_W6RESUME_INTERVAL"  // 周期增量间隔（缺省 5min，下限 30s）
	W6ResumeEnvBootID   = "CORE_SYSTEM_W6RESUME_BOOT_ID"   // boot 幂等 id（缺省复用 W5Drain boot id）

	W6ResumeDefaultInterval = 5 * time.Minute
	W6ResumeFreshWindow     = 10 * time.Minute // 会话心跳租约窗口（与 scheduler 观测面缺省同窗）
	W6ResumeBootKind        = "w6resume-boot"  // 账本 kind：启动扫描标记（与 #82 的 boot 键区分）
)

// W6ResumeCandidate 一条恢复候选（未终态 service 挂起 run + 最新在途启动投影 + 启动时间比对）。
type W6ResumeCandidate struct {
	Run        int64
	Workflow   string
	Phase      string
	Node       string
	Session    string
	Involved   string
	SpawnSeq   int64
	SpawnAt    time.Time // 最新在途 spawn 行时刻（零值=投影缺席/不可解析）
	BeforeBoot bool      // spawn 早于本进程启动（或无时刻=不可证新）→重启孤儿候选
}

// CollectW6ResumeCandidates 从运行态投影收集候选（纯函数，零写）。
// 与 #82 CollectW5DrainCandidates 同过滤词（RunSuspended/SuspendService/SpawnSpawned），
// 追加启动时间比对字段。父 run fanout/suspended 等其它挂起态不在本面职责内。
func CollectW6ResumeCandidates(runs []runtimestore.RunRow, spawns []runtimestore.ServiceSpawnRow, bootAt time.Time) []W6ResumeCandidate {
	latest := map[int64]runtimestore.ServiceSpawnRow{}
	for _, s := range spawns {
		status := strings.ToLower(strings.TrimSpace(s.Status))
		if status != strings.ToLower(workflow.SpawnSpawned) && status != "" {
			continue // completed|failed=终态投影——不算在途启动
		}
		if cur, ok := latest[s.Run]; !ok || s.Seq > cur.Seq {
			latest[s.Run] = s
		}
	}
	out := []W6ResumeCandidate{}
	for _, r := range runs {
		if !strings.EqualFold(strings.TrimSpace(r.Status), workflow.RunSuspended) {
			continue
		}
		var spec schemelib.RunRecordSpec
		_ = json.Unmarshal([]byte(r.SpecJSON), &spec)
		if !strings.EqualFold(spec.SuspendWhy, workflow.SuspendService) {
			continue
		}
		c := W6ResumeCandidate{
			Run: r.Run, Workflow: r.Workflow, Phase: r.Phase,
			Involved: r.Involved, Session: strings.TrimSpace(r.SessionID),
		}
		if s, ok := latest[r.Run]; ok {
			c.Node = strings.TrimSpace(s.Node)
			if c.Node == "" {
				c.Node = c.Phase
			}
			if sess := strings.TrimSpace(s.Session); sess != "" {
				c.Session = sess // spawn 回执的会话锚优先（run 行可能尚未回填）
			}
			c.SpawnSeq = s.Seq
			c.SpawnAt, _ = time.Parse(time.RFC3339Nano, strings.TrimSpace(s.At))
			if c.SpawnAt.IsZero() {
				c.SpawnAt, _ = time.Parse(time.RFC3339, strings.TrimSpace(s.At))
			}
		} else {
			c.Node = c.Phase // 投影被挤出=诚实降级到相位锚，不编造节点名
		}
		// 启动时间比对：晚于本进程启动=当前在管（跳过）；早于/无时刻=重启孤儿候选。
		c.BeforeBoot = c.SpawnAt.IsZero() || bootAt.IsZero() || c.SpawnAt.Before(bootAt)
		out = append(out, c)
	}
	return out
}

// W6ResumeAction 一次恢复决策。Kind 取值：
//   - skip-current-boot / skip-completed：仅观测，零留痕零出站；
//   - reattach：活锚仅记重新挂接意图，零出站（等自然退出走真实完成回执）；
//   - receipt-missing：死会话/未完成通知——出站 Escalate 缺口事件，交 #79 闸收口。
type W6ResumeAction struct {
	Kind     string `json:"kind"`
	Reason   string `json:"reason"`
	Run      int64  `json:"run"`
	Workflow string `json:"workflow"`
	Node     string `json:"node"`
	Session  string `json:"session,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Signal   string `json:"signal,omitempty"`
	Type     string `json:"type,omitempty"` // receipt-missing=Escalate（非 ServiceSessionCompleted）
	Level    string `json:"level,omitempty"`
	DedupKey string `json:"dedupKey,omitempty"`
	Involved string `json:"involved,omitempty"`
}

// DecideW6Resume 恢复扫描主判定（纯判定 + #82 幂等账；anchorAlive 可注入）。
//
// 优先级：本启动会话→跳过；真实完成已回执→跳过；未完成通知→receipt-missing；
// 锚可证活→reattach；其余（死锚/disposed/不可证活）→receipt-missing（disposed≠done）。
// 留痕复用 W5DrainNoticeKey(kind,workflow,run,node,session) —— #82 已处理的同键动作本轮不再产出，
// 重扫/重启天然幂等（同 kind 同锚同会话恒同键）。
func DecideW6Resume(cands []W6ResumeCandidate, ledger *W5DrainLedger, anchorAlive func(string) bool, now time.Time) ([]W6ResumeAction, error) {
	actions := []W6ResumeAction{}
	for _, c := range cands {
		wf, node, sess := strings.TrimSpace(c.Workflow), strings.TrimSpace(c.Node), strings.TrimSpace(c.Session)
		if wf == "" || node == "" {
			continue // 锚不全=不发明恢复动作
		}
		if !c.BeforeBoot {
			actions = append(actions, W6ResumeAction{
				Kind: "skip-current-boot", Reason: "spawn-after-boot",
				Run: c.Run, Workflow: wf, Node: node, Session: sess,
			})
			continue
		}
		if n, ok := ledger.Find(W5DrainKindShutdown, wf, c.Run, node, sess); ok && n.Completed {
			actions = append(actions, W6ResumeAction{
				Kind: "skip-completed", Reason: "real-completion-receipted",
				Run: c.Run, Workflow: wf, Node: node, Session: sess,
			})
			continue
		}
		var a W6ResumeAction
		if n, ok := ledger.Find(W5DrainKindShutdown, wf, c.Run, node, sess); ok && !n.Completed {
			// 宿主通知过优雅退出但 completed=false（SIGTERM/disposed/exitCode≠0）=缺口。
			a = W6ResumeAction{
				Kind: W5DrainKindReceiptMissing, Reason: "shutdown-no-completion",
				ExitCode: n.ExitCode, Signal: n.Signal,
			}
		} else if anchorAlive != nil && anchorAlive(sess) {
			a = W6ResumeAction{Kind: W5DrainKindReattach, Reason: "session-anchor-alive"}
		} else {
			a = W6ResumeAction{Kind: W5DrainKindReceiptMissing, Reason: "restart-orphan-session-dead"}
		}
		a.Run, a.Workflow, a.Node, a.Session = c.Run, wf, node, sess
		if a.Kind == W5DrainKindReceiptMissing {
			a.Type = schemelib.EventTypeEscalate // Scheme 注册类型——attention 路由；绝不发 ServiceSessionCompleted
			a.Level = "error"
			a.DedupKey = W5DrainNoticeKey(W5DrainKindReceiptMissing, wf, c.Run, node, "")
			a.Involved = c.Involved
			if a.Involved == "" {
				a.Involved = W5DrainInvolved(wf)
			}
		}
		rec := W5DrainNotice{
			Kind: a.Kind, Workflow: wf, Run: c.Run, Node: node, Session: sess,
			ExitCode: a.ExitCode, Signal: a.Signal, Reason: a.Reason,
			Type: a.Type, Level: a.Level, DedupKey: a.DedupKey, Involved: a.Involved,
			At: now.UTC().Format(time.RFC3339Nano),
		}
		rec.Key = W5DrainNoticeKey(a.Kind, wf, c.Run, node, sess)
		if ledger != nil {
			added, err := ledger.Add(rec)
			if err != nil {
				return nil, fmt.Errorf("w6resume 恢复留痕 %s: %w", rec.Key, err)
			}
			if !added {
				continue // #82 或上轮已按同键处理——重复扫描幂等零动作
			}
		}
		actions = append(actions, a)
	}
	return actions, nil
}

// w6resumePublish 仅把 receipt-missing 折算成 #82 的出站载荷，复用 PublishW5DrainActions
// （同一 Escalate payload/唯一 dedupKey/HTTP 幂等口径）；reattach 与 skip 零出站。
func w6resumePublish(actions []W6ResumeAction, eventURL string, hc *http.Client) []W5DrainPublishResult {
	src := make([]W5DrainRecoveryAction, 0, len(actions))
	for _, a := range actions {
		if a.Kind != W5DrainKindReceiptMissing {
			continue
		}
		src = append(src, W5DrainRecoveryAction{
			Kind: a.Kind, Reason: a.Reason, Run: a.Run, Workflow: a.Workflow,
			Node: a.Node, Session: a.Session, ExitCode: a.ExitCode, Signal: a.Signal,
			Type: a.Type, Level: a.Level, DedupKey: a.DedupKey, Involved: a.Involved,
		})
	}
	return PublishW5DrainActions(src, eventURL, hc)
}

// W6ResumeReport 一次扫描的只读观测报告（自动 loop 打点 / 诊断面可 JSON 化）。
type W6ResumeReport struct {
	BootAt     string                 `json:"bootAt"`
	Note       string                 `json:"note,omitempty"`
	Candidates int                    `json:"candidates"`
	Actions    []W6ResumeAction       `json:"actions"`
	Published  []W5DrainPublishResult `json:"published"`
	RedLine    string                 `json:"redLine"`
}

func (r W6ResumeReport) count(kind string) int {
	n := 0
	for _, a := range r.Actions {
		if a.Kind == kind {
			n++
		}
	}
	return n
}

// ReattachCount 活锚跳过数；ReceiptMissingCount 回执缺失缺口数；SentCount 成功出站数。
func (r W6ResumeReport) ReattachCount() int       { return r.count(W5DrainKindReattach) }
func (r W6ResumeReport) ReceiptMissingCount() int { return r.count(W5DrainKindReceiptMissing) }
func (r W6ResumeReport) SentCount() int {
	n := 0
	for _, p := range r.Published {
		if p.Status == "sent" {
			n++
		}
	}
	return n
}

// W6ResumeTick 一次完整扫描：读全量投影→收集候选→判定留痕→出站 Escalate。
// store=nil=状态源不可知（诚实降级：零候选零动作，note 写明，绝不把查不到谎称已恢复）。
func W6ResumeTick(store runtimestore.Store, ledger *W5DrainLedger, anchorAlive func(string) bool,
	eventURL string, hc *http.Client, bootAt, now time.Time) (W6ResumeReport, error) {
	rep := W6ResumeReport{
		BootAt:  bootAt.UTC().Format(time.RFC3339Nano),
		Actions: []W6ResumeAction{}, Published: []W5DrainPublishResult{},
		RedLine: "disposed≠done：未发 ServiceSessionCompleted，未改 run 状态；缺口交 #79 超时闸收口",
	}
	if store == nil {
		rep.Note = "运行态 DB 未装配——状态不可知，本轮零动作（不把查不到谎称已恢复）"
		return rep, nil
	}
	runs, err := listW5DrainRuns(store)
	if err != nil {
		return rep, fmt.Errorf("w6resume 读 runs: %w", err)
	}
	spawns, err := listW5DrainSpawns(store)
	if err != nil {
		return rep, fmt.Errorf("w6resume 读 service spawns: %w", err)
	}
	cands := CollectW6ResumeCandidates(runs, spawns, bootAt)
	rep.Candidates = len(cands)
	actions, err := DecideW6Resume(cands, ledger, anchorAlive, now)
	if err != nil {
		return rep, err
	}
	rep.Actions = actions
	rep.Published = w6resumePublish(actions, eventURL, hc)
	return rep, nil
}

// ---- 自动装配（init 仅 enable=1 起后台；零 listener，不动 main.go）----

func init() {
	if strings.TrimSpace(os.Getenv(W6ResumeEnvEnable)) != "1" {
		return
	}
	// version 子命令是 watchdog/自更新高频探针——不因探针误起 lazy 扫描。
	for _, a := range os.Args[1:] {
		if a == "version" {
			return
		}
	}
	db := w6resumeDBPath()
	if db == "" {
		fmt.Fprintln(os.Stderr, "cored: w6resume 未装配运行态 DB（lazy 恢复扫描缺席）")
		return
	}
	go w6resumeLoop(db)
}

func w6resumeDBPath() string {
	for _, k := range []string{W6ResumeEnvDB, "CORE_SYSTEM_RUNTIME_DB", "CORE_SYSTEM_OPS_DB"} {
		if p := strings.TrimSpace(os.Getenv(k)); p != "" {
			return p
		}
	}
	return ""
}

func w6resumeEventURL() string {
	if u := strings.TrimSpace(os.Getenv(W6ResumeEnvEvent)); u != "" {
		return u
	}
	return strings.TrimSpace(os.Getenv(W5DrainEnvEvent)) // 与 #82 出站面共用缺省
}

func w6resumeInterval() time.Duration {
	raw := strings.TrimSpace(os.Getenv(W6ResumeEnvInterval))
	if raw == "" {
		return W6ResumeDefaultInterval
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return W6ResumeDefaultInterval
	}
	if d < 30*time.Second {
		d = 30 * time.Second // 防误配热循环
	}
	return d
}

func w6resumeBootID() string {
	if id := strings.TrimSpace(os.Getenv(W6ResumeEnvBootID)); id != "" {
		return id
	}
	return strings.TrimSpace(os.Getenv(W5DrainEnvBootID))
}

// w6resumeLoop 启动后先扫一次（按 boot id 幂等），之后按周期增量重扫；
// 复用 #82 的 w5drain 账本路径——跨扫描/跨重启幂等键恒同。
func w6resumeLoop(db string) {
	bootAt := time.Now()
	store, err := runtimestore.Open(runtimestore.DriverName, db)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cored: w6resume 运行态 DB 打开失败（lazy 恢复扫描缺席）: %v\n", err)
		return
	}
	defer func() { _ = store.Close() }()
	ledger, err := OpenW5DrainLedger(w5drainLedgerPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "cored: w6resume 幂等账本打开失败（lazy 恢复扫描缺席）: %v\n", err)
		return
	}
	var sessions scheduler.SessionSource
	if opsPath := strings.TrimSpace(os.Getenv(W6ResumeEnvOpsDB)); opsPath != "" {
		if st, oerr := opslog.OpenSQLite(opsPath); oerr == nil {
			defer func() { _ = st.Close() }()
			sessions = st
		} else {
			fmt.Fprintf(os.Stderr, "cored: w6resume 会话账本打开失败（仅 pid 锚可用）: %v\n", oerr)
		}
	}
	eventURL := w6resumeEventURL()
	bootID := w6resumeBootID()
	// 启动后一次 lazy 全局扫（重启/接管完成后触发，不需人工开关）。
	if bootID == "" || !ledger.Has(W6ResumeBootKind, bootID, 0, "", "") {
		w6resumeTickLogged(store, ledger, sessions, eventURL, bootAt)
		if bootID != "" {
			_, _ = ledger.Add(W5DrainNotice{
				Kind: W6ResumeBootKind, Workflow: bootID,
				Reason: "lazy-recovery-boot-scan", At: time.Now().UTC().Format(time.RFC3339Nano),
			})
		}
	}
	ticker := time.NewTicker(w6resumeInterval())
	defer ticker.Stop()
	for range ticker.C {
		w6resumeTickLogged(store, ledger, sessions, eventURL, bootAt)
	}
}

func w6resumeTickLogged(store runtimestore.Store, ledger *W5DrainLedger, sessions scheduler.SessionSource, eventURL string, bootAt time.Time) {
	now := time.Now() // 本轮统一时钟（扫描判定与心跳新鲜度同源）
	rep, err := W6ResumeTick(store, ledger, w6resumeLoadAlive(sessions, now), eventURL, nil, bootAt, now)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cored: w6resume 扫描失败（下轮续扫）: %v\n", err)
		return
	}
	fmt.Printf("CORED_W6RESUME_TICK candidates=%d reattach=%d receiptMissing=%d sent=%d\n",
		rep.Candidates, rep.ReattachCount(), rep.ReceiptMissingCount(), rep.SentCount())
}

// w6resumeLoadAlive 每轮装载一次会话心跳账本，合成可注入 alive 判定：
// pid 锚（#82 kill(pid,0)）或 session 锚（scheduler 观测面）任一可证活=true。
// 查询失败=空行集（诚实降级：不可证活，宁报缺口）——绝不把「查不到」谎称存活。
// now=本轮统一时钟（与 W6ResumeTick 同源——不各自 time.Now()，避免测试固定时钟/生产轮点
// 两份时间导致心跳新鲜度误判）。
func w6resumeLoadAlive(sessions scheduler.SessionSource, now time.Time) func(string) bool {
	rows := []opslog.SessionHeartbeat{}
	if sessions != nil {
		if got, err := sessions.AllSessionHeartbeats(opslog.MaxEventLimit); err == nil {
			rows = got
		}
	}
	ledgerAlive := scheduler.W6ResumeAliveFromLedger(rows, now, W6ResumeFreshWindow)
	return func(anchor string) bool {
		return W5DrainAnchorAlive(anchor) || ledgerAlive(anchor)
	}
}
