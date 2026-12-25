// agentcli_bridge.go —— openai CLI agent 会话启动桥（issue #324 feat(agent)——agent 执行
// 单元支持 openai CLI（codex 类）作为 LLM provider；service 桥同族范式）。
//
// 链路（固定载荷零 shell 拼接、loopback、超时 5s——service/plan 桥同红线）：
//
//	① run 落 provider=openai-cli 的 unit=agent 节点 → RunLog 挂起（suspendWhy=agent-cli）
//	   + 启动请求 → 本桥 SpawnAgentCLI：启动投影入库（AgentCLISpawnLog.Dispatch）→ 异步
//	   POST 宿主桥（CORE_SYSTEM_AGENTCLI_SPAWN_ADDR，缺席回退 CORE_SYSTEM_SERVICE_SPAWN_ADDR）
//	   启动 openai CLI 子进程会话；
//	② 宿主回执 {status, pid, sessionId, loginUrl} → 会话锚/登录 URL 回填（AttachSession
//	   ——CLI sessionId 优先，缺席=pid:<n> 降级锚 G-08 同形态）；loginUrl 非空=宿主侧检测到
//	   未登录已触发登录流程——run 事件流 OpenAILoginRequired 已由宿主发布（本桥只落投影
//	   透出锚）
//	③ 完成面：CLI 会话退出后宿主经注入面发布 OpenAICLISessionCompleted（[decision:词] 随
//	   Decision 携带）→ hub 转发本桥 AgentCLISignal：翻启动投影终态 → 转交
//	   RunLog.AgentCLISignal 续行（携带会话锚，history 行回填真实会话锚——G-08 口径）。
//
// 登录超时闸（#299 不空等——issue 需求 1④）：登录等待超阈值（缺省 20min=agent-cli 挂起
// 闸同窗；CORE_SYSTEM_AGENTCLI_LOGIN_TIMEOUT 可配）本桥直接调 RunLog.AgentCLILoginTimeout
// 落失败终态（Note=「等待 openai 登录超时」显式原因）——宿主轮询无回执不永久挂起。
// CLI 缺席/启动不可达：投影显式 failed（failureEdge=cli-absent|spawn-error），随后的挂起
// 超时闸兜底落终态（缺口可见不静默，R-ENG-15）。
//
// 边界：仅当 CORE_SYSTEM_AGENTCLI_SPAWN_ADDR 显式配置时挂接（runOpts.OpenAICLISpawns 非零
// 才有挂起面——缺席=零翻转，openai-cli 形态节点照旧纯查表推进）。出站不执行任何命令，
// 命令由宿主侧配置（service 桥同红线）；token/凭据零明文——宿主侧按 secret 引用解析。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// agentCLILoginTimeoutDefault 登录等待超时缺省（OAuth device 流人工完成窗口——与引擎
// agent-cli 挂起闸同窗；轮询期也在本窗内计）。
const agentCLILoginTimeoutDefault = 20 * time.Minute

// agentCLIBridge openai CLI 启动桥（workflow.AgentCLISpawner + workflow.AgentCLISignalSink
// 双能力实现——cored 装配层注入 RunOptions.OpenAICLISpawns / TriggerHub.BindAgentCLISignals）。
type agentCLIBridge struct {
	spawns *workflow.AgentCLISpawnLog
	runs   *workflow.RunLog
	local  *connectorAgentRuntime
	mu     sync.Mutex
	url    string
	hc     *http.Client
	logf   func(string, ...any)
	// loginTimeout 登录等待超时（<=0=缺省 20min）；loginWaits 按 run:node 记宿主
	// loginRequired 回执时刻——LoginWaitOverdue 扫描消费（#299 不空等的显式化前置）。
	loginTimeout time.Duration
	loginWaits   map[string]time.Time
	logins       map[string]*cliLogin
	calls        map[*agentInvocation]struct{}
}

func (b *agentCLIBridge) RetireStaleAgentCLISpawn(run int64, node string) bool {
	b.endLogin(run, node)
	return b.spawns.RetireStaleAgentCLISpawn(run, node)
}

// newAgentCLIBridge 构建启动桥（addr 为空=零翻转不挂接——main.go 闸面判）。
func newAgentCLIBridge(spawns *workflow.AgentCLISpawnLog, runs *workflow.RunLog, addr string, logf func(string, ...any)) *agentCLIBridge {
	addr = strings.TrimSpace(addr)
	if addr != "" && !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		addr = "http://" + addr
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	lt := agentCLILoginTimeoutDefault
	if raw := strings.TrimSpace(os.Getenv("CORE_SYSTEM_AGENTCLI_LOGIN_TIMEOUT")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			lt = d
		} else {
			logf("agent-cli 桥 CORE_SYSTEM_AGENTCLI_LOGIN_TIMEOUT=%q 不可解析（走缺省 %s）", raw, lt)
		}
	}
	return &agentCLIBridge{
		spawns: spawns, runs: runs, logf: logf,
		url:          strings.TrimRight(addr, "/") + "/agent-cli/spawn",
		hc:           &http.Client{Timeout: 5 * time.Second},
		loginTimeout: lt,
	}
}

// probeBridge 宿主桥活性探测（1s TCP dial——#247 service 桥同口径；不可达=不落 started
// 空壳，直接 spawn-error 投影）。返回探测到的 host:port 与错误。
func (b *agentCLIBridge) probeBridge() (string, error) {
	u, err := url.Parse(b.url)
	if err != nil {
		return "", fmt.Errorf("agent-cli 桥 URL 不可解析 %q: %w", b.url, err)
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("agent-cli 宿主桥未配置")
	}
	addr := u.Host
	if u.Port() == "" {
		if u.Scheme == "https" {
			addr = net.JoinHostPort(u.Hostname(), "443")
		} else {
			addr = net.JoinHostPort(u.Hostname(), "80")
		}
	}
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return addr, fmt.Errorf("agent-cli 桥不可达（addr=%s）: %w", addr, err)
	}
	_ = conn.Close()
	return addr, nil
}

// SpawnAgentCLI 实现 workflow.AgentCLISpawner（非阻塞：启动投影与桥投递均在 goroutine 内
// 入库——探测先行，不可达时不落 started 空壳直接 spawn-error，#247 service 桥同范式）。
func (b *agentCLIBridge) SpawnAgentCLI(run workflow.RunRecord, node workflow.NodeView) {
	req := workflow.AgentCLISpawnRecord{
		Run: run.Run, Workflow: run.Workflow, Node: node.Name, Phase: node.Phase,
		Provider: node.Provider, Role: node.Role, Context: node.ContextFields,
		Status: workflow.SpawnAgentCLIStarted, At: time.Now(),
	}
	go func() {
		defer func() { _ = recover() }() // panic 不崩引擎（缺陷可见由超时闸兜底）
		parent, finish := b.trackInvocation(run.Run)
		defer finish()
		// Register first, then recheck. A removal racing the goroutine
		// either cancels this context or has already removed the run.
		if b.runs != nil {
			current, ok := b.runs.RunOf(run.Run)
			if !ok || workflow.IsTerminalRunStatus(current.Status) {
				return
			}
		}
		if node.Connector != "" {
			b.spawnConnectorAgent(parent, run, node, req)
			return
		}
		// #247 范式：投递前先探测宿主桥可达——不可达时**不落 started 空壳**，直接落
		// spawn-error 投影（failureEdge=spawn-error）——缺口可见，挂起超时闸
		// 兜底落终态。探测通过才 Dispatch 并 POST（单飞判据在 Dispatch 内，探测期并发
		// 重复受理仍由 Dispatch 吞掉）。
		if _, perr := b.probeBridge(); perr != nil {
			if parent.Err() != nil {
				return
			}
			b.spawns.RecordSpawnError(req, "spawn-error", perr.Error())
			b.logf("agent-cli 桥探测不可达（workflow=%s run=%d node=%s）——不落 started 空壳，显式 failed: %v", req.Workflow, req.Run, req.Node, perr)
			return
		}
		rec := b.spawns.Dispatch(req)
		if rec.Seq == 0 {
			return // 单飞命中（在途启动已在账）
		}
		payload := map[string]any{
			"spawnSeq": rec.Seq, "workflow": rec.Workflow, "run": rec.Run,
			"node": rec.Node, "phase": rec.Phase, "provider": rec.Provider,
			"role": rec.Role, "context": rec.Context,
			"involved": run.Involved, // 溯源锚随载荷（会话知道「什么到了货」——service 桥同款）
			"op":       node.Op,
			// issue #324 需求 2：scheme 既有字段全部随载荷注入 CLI 会话（system 附件/文件挂载/
			// 工具授权，语义与 DSH agent 同）——refDocs/refRules/refTags/tagRules/tools + model/
			// modelTier；permissionRole/contextPassing 已在上方。空切片=诚实缺席不编造。
			"model": node.Model, "modelTier": node.ModelTier,
			"refDocs": node.RefDocs, "refRules": node.RefRules, "refTags": node.RefTags,
			"tagRules": node.TagRules, "tools": node.Tools,
		}
		profile := b.newProfile()
		kept := false
		defer func() {
			if !kept {
				profile.close()
			}
		}()
		if profile.home != "" {
			payload["codexHome"] = profile.home
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url, bytes.NewReader(body))
		if err != nil {
			b.logf("agent-cli 桥请求构建失败: %v", err)
			return
		}
		httpReq.Header.Set("Content-Type", "application/json")
		resp, err := b.hc.Do(httpReq)
		if err != nil {
			if parent.Err() != nil {
				return
			}
			// 桥不可达：投影显式 failed（failureEdge=spawn-error）——缺口可见不静默，
			// 挂起超时闸兜底落终态。
			b.spawns.RecordSpawnError(req, "spawn-error", err.Error())
			b.logf("agent-cli 桥调用失败（workflow=%s run=%d node=%s）: %v——启动投影显式 failed，挂起超时闸兜底", rec.Workflow, rec.Run, rec.Node, err)
			return
		}
		defer resp.Body.Close()
		var ack struct {
			Status        string `json:"status"`
			PID           int64  `json:"pid"`
			SessionID     string `json:"sessionId"`
			LoginURL      string `json:"loginUrl"` // 未登录触发登录时宿主回传（issue 需求 1②）
			LoginRequired bool   `json:"loginRequired"`
			CodexHome     string `json:"codexHome"`
			Error         string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&ack)
		sess := strings.TrimSpace(ack.SessionID)
		if sess == "" && ack.PID > 0 {
			sess = fmt.Sprintf("pid:%d", ack.PID)
		}
		loginURL := strings.TrimSpace(ack.LoginURL)
		if resp.StatusCode >= 200 && resp.StatusCode < 300 && (loginURL != "" || ack.LoginRequired || ack.Status == "login-required") {
			if ack.CodexHome != profile.home && profile.home != "" {
				profile.close()
				profile = &cliLogin{}
			}
			profile.run, profile.node, profile.session, profile.loginURL = rec.Run, rec.Node, sess, loginURL
			b.mu.Lock()
			if parent.Err() != nil {
				b.mu.Unlock()
				return
			}
			if b.logins == nil {
				b.logins = map[string]*cliLogin{}
			}
			b.logins[loginWaitKey(rec.Run, rec.Node)] = profile
			kept = true
			b.noteLoginWait(rec.Run, rec.Node)
			b.mu.Unlock()
		}
		if kept && profile.home != "" {
			go b.watchLogin(profile)
		}
		b.spawns.AttachSession(rec.Seq, sess, loginURL)
		if b.runs != nil && sess != "" {
			b.runs.AttachAgentCLISessionID(rec.Run, sess) // run 投影/轨迹行同步回填——可见性红线
		}
		b.logf("agent-cli 桥已受理（workflow=%s run=%d node=%s status=%s session=%s loginUrl=%t）",
			rec.Workflow, rec.Run, rec.Node, ack.Status, sess, loginURL != "")
	}()
}

// noteLoginWait 登录等待簿记（受理时刻随 map 在案——LoginWaitOverdue 扫描面消费；调用方持 b.mu）。
func (b *agentCLIBridge) noteLoginWait(run int64, node string) {
	if b.loginWaits == nil {
		b.loginWaits = map[string]time.Time{}
	}
	b.loginWaits[loginWaitKey(run, node)] = time.Now()
}

// loginWaitKey run+node 簿记键（与投影定位同形态）。
func loginWaitKey(run int64, node string) string { return fmt.Sprintf("%d:%s", run, node) }

// LoginWaitOverdue 登录等待超时扫描（宿主挂起闸兜底的显式化前置——宿主回执
// loginRequired/loginUrl 后超阈值仍未收到完成信号 → 显式失败终态「等待 openai 登录超时」，
// 不空等 20min 挂起超时的笼统形态）。返回本轮收口的 (run,node) 清单；返回后簿记清除。
// runs 缺席=零扫描（装配序防御）。
func (b *agentCLIBridge) LoginWaitOverdue() [][2]any {
	b.mu.Lock()
	if len(b.loginWaits) == 0 {
		b.mu.Unlock()
		return nil
	}
	overdue := [][2]any{}
	for key, at := range b.loginWaits {
		if time.Since(at) <= b.loginTimeout {
			continue
		}
		var run int64
		var node string
		if _, err := fmt.Sscanf(key, "%d:%s", &run, &node); err != nil {
			delete(b.loginWaits, key)
			continue
		}
		overdue = append(overdue, [2]any{run, node})
		delete(b.loginWaits, key)
	}
	b.mu.Unlock()
	if b.runs == nil || len(overdue) == 0 {
		return nil
	}
	for _, pair := range overdue {
		run, _ := pair[0].(int64)
		node, _ := pair[1].(string)
		b.endLogin(run, node)
		reason := fmt.Sprintf("等待 openai 登录超时（loginRequired 回执后 %s 无完成信号——显式失败不空等，issue #324 需求 1④/#299 不空等）", b.loginTimeout)
		if b.runs.AgentCLILoginTimeout(run, node, reason) {
			b.logf("agent-cli 登录超时→run 失败终态（run=%d node=%s）——父 join 按失败计，不空等（#299）", run, node)
		}
	}
	return overdue
}

// AgentCLISignal 实现 workflow.AgentCLISignalSink（完成信号面——翻投影终态后转交
// RunLog.AgentCLISignal 续行；重复信号/无匹配 run=noop 幂等）。
func (b *agentCLIBridge) AgentCLISignal(rec workflow.TriggerRecord, session string) {
	if b.runs == nil {
		return // 装配序防御
	}
	name, ok := workflow.InvolvedWorkflowRef(rec.Involved)
	if !ok && rec.TargetRun <= 0 {
		return
	}
	st := b.runs.State()
	runN, node := int64(0), ""
	for i := len(st.Runs) - 1; i >= 0; i-- {
		r := st.Runs[i]
		if rec.TargetRun > 0 && r.Run != rec.TargetRun {
			continue
		}
		if r.Workflow != name || r.Status != workflow.RunSuspended || r.SuspendWhy != workflow.SuspendAgentCLI {
			continue
		}
		if r.Consumed(rec) {
			return
		}
		runN = r.Run
		for _, nv := range r.Nodes {
			if nv.Phase == r.Phase && nv.Unit == schemelib.NodeUnitAgent {
				node = nv.Name
				break
			}
		}
		if node == "" {
			node = r.Phase // 节点投影缺席=相位词降级锚
		}
		break
	}
	if runN == 0 {
		b.logf("agent-cli 桥完成信号无匹配 run（workflow=%s involved=%s——非 agent-cli 挂起态或已续行，noop）", name, rec.Involved)
		return
	}
	status := workflow.SpawnAgentCLICompleted
	if rec.Level == "error" || rec.Level == "fatal" {
		status = workflow.SpawnAgentCLIFailed // 失败退出：run 保持挂起（缺口可见）
	}
	// 会话锚（CLI sessionId 优先，缺席=pid:<n> 降级锚——G-08 同形态）随续行行回填。
	// hub 转发入口无锚（进程内 handoff 面不落 TriggerRecord），锚权威=启动投影回执。
	_, sess, ok := b.spawns.CompleteReceipt(runN, node, status, rec.DedupKey)
	if !ok {
		b.logf("agent-cli 桥完成信号无在途启动（workflow=%s run=%d node=%s——重复信号或投影已挤出，noop）", name, runN, node)
		return
	}
	if sess == "" && session != "" {
		sess = session // hub 侧附带锚兜底（进程内 handoff 面——异常路径防御）
	}
	// 登录等待簿记清除（会话已终结——无论成败，超时扫描不再作用本 run+node）。
	b.endLogin(runN, node)
	if status == workflow.SpawnAgentCLIFailed {
		b.runs.AgentCLISignal(rec, sess)
		b.logf("agent-cli 桥 CLI 会话失败退出（workflow=%s run=%d node=%s session=%s——run 保持挂起缺口可见）", name, runN, node, session)
		return
	}
	b.runs.AgentCLISignal(rec, sess) // 续行（携带会话锚——续行 history 行回填真实会话锚 G-08）
}
