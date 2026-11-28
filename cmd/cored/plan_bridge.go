// plan_bridge.go —— plan session 拉起桥（2026-11-29 用户裁决 workflow.md §9c：apply 后第一个
// 环节=plan session，unit=agent/op=plan-design/executor=dsh）。
//
// 链路（service 桥同族——固定载荷零 shell 拼接、loopback、超时 5s）：
//
//	① run 落 plan-design 节点 → RunLog 挂起（suspendWhy=plan-session）+ 拉起请求 → 本桥
//	   SpawnPlanSession：拉起投影落账（PlanSessionLog.Dispatch）→ 异步 POST 宿主桥
//	   （CORE_SYSTEM_PLAN_SPAWN_ADDR，缺席回退 CORE_SYSTEM_SERVICE_SPAWN_ADDR）拉起重型 dsh
//	   session：输入=本次 apply 的文档变更（involved 锚），输出=PlanDoc/ImplDoc（outputs 词形，
//	   文档面以 fieldManager=plan-session 落库）；
//	② 宿主回执 {status, pid, sessionId} → 会话锚回填（AttachSession——sessionId 优先）。
//	③ 完成面：session 退出后发布 PlanSessionCompleted（携带产物深链）→ hub 转发本桥
//	   PlanSignal：翻拉起投影终态 → 转交 RunLog.PlanSignal 续行（携带 sessionId + 产物深链，
//	   history 行回填真实会话锚——可见性红线）。
//
// 边界：仅当 Scheme 声明 planSession.enabled=true 且宿主 spawn 地址在场时挂接（runOpts.PlanSessions
// 非零才有挂起面——缺席=零翻转，plan-design 节点照旧纯查表推进）。出站不执行任何命令，
// 命令由宿主侧配置（service 桥同红线）。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// planSpawnBridge plan session 拉起桥（workflow.PlanSessionSpawner + workflow.PlanSignalSink
// 双能力实现——cored 装配层注入 RunOptions.PlanSessions / TriggerHub.BindPlanSignals）。
type planSpawnBridge struct {
	plans *workflow.PlanSessionLog
	runs  *workflow.RunLog
	url   string
	hc    *http.Client
	agent string
	logf  func(string, ...any)
}

// newPlanSpawnBridge 构建拉起桥（addr 为空=noop；agent 取 scheme adapter.planSession.agent）。
func newPlanSpawnBridge(plans *workflow.PlanSessionLog, addr, agent string, logf func(string, ...any)) *planSpawnBridge {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		addr = strings.TrimSpace(os.Getenv("CORE_SYSTEM_SERVICE_SPAWN_ADDR"))
	}
	if addr != "" && !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		addr = "http://" + addr
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &planSpawnBridge{
		plans: plans, agent: agent, logf: logf,
		url: strings.TrimRight(addr, "/") + "/service/spawn",
		hc:  &http.Client{Timeout: 5 * time.Second},
	}
}

// SpawnPlanSession 实现 workflow.PlanSessionSpawner（非阻塞：投影同步落账，桥异步发）。
func (b *planSpawnBridge) SpawnPlanSession(run workflow.RunRecord, node workflow.NodeView) {
	rec := b.plans.Dispatch(workflow.PlanSessionRecord{
		Run: run.Run, Workflow: run.Workflow, Node: node.Name, Phase: node.Phase,
		Agent: b.agent, Outputs: node.Outputs, Status: workflow.SpawnPlanSpawned, At: time.Now(),
	})
	if rec.Seq == 0 {
		return // 单飞命中（在途拉起已在账）
	}
	payload := map[string]any{
		"spawnSeq": rec.Seq, "workflow": rec.Workflow, "run": rec.Run,
		"node": rec.Node, "phase": rec.Phase, "op": "plan-design", "executor": "dsh",
		"agent": rec.Agent, "outputs": rec.Outputs,
		"involved": run.Involved, // 本次 apply 的文档变更锚（plan session 输入）
		"plan":     true,         // 宿主判别器：plan session 走 plan-design 作业（非 develop）
	}
	go func() {
		body, err := json.Marshal(payload)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url, bytes.NewReader(body))
		if err != nil {
			b.logf("plan 桥请求构建失败: %v", err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := b.hc.Do(req)
		if err != nil {
			b.logf("plan 桥调用失败（workflow=%s run=%d node=%s）: %v", rec.Workflow, rec.Run, rec.Node, err)
			return
		}
		defer resp.Body.Close()
		var ack struct {
			Status    string `json:"status"`
			PID       int64  `json:"pid"`
			SessionID string `json:"sessionId"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&ack)
		sess := strings.TrimSpace(ack.SessionID)
		if sess == "" && ack.PID > 0 {
			sess = fmt.Sprintf("pid:%d", ack.PID)
		}
		if sess != "" {
			b.plans.AttachSession(rec.Seq, sess)
			if b.runs != nil {
				b.runs.AttachPlanSessionID(rec.Run, sess) // run 投影/轨迹行同步回填——可见性红线
			}
		}
		b.logf("plan 桥已受理（workflow=%s run=%d node=%s agent=%s outputs=%v session=%s）",
			rec.Workflow, rec.Run, rec.Node, rec.Agent, rec.Outputs, sess)
	}()
}

// PlanSignal 实现 workflow.PlanSignalSink（完成信号面——翻投影终态后转交 RunLog.PlanSignal）。
func (b *planSpawnBridge) PlanSignal(rec workflow.TriggerRecord) {
	if b.runs == nil {
		return // 装配序防御
	}
	name, ok := workflow.InvolvedWorkflowRef(rec.Involved)
	if !ok {
		return
	}
	st := b.runs.State()
	runN, node := int64(0), ""
	for i := len(st.Runs) - 1; i >= 0; i-- {
		r := st.Runs[i]
		if rec.TargetRun > 0 && r.Run != rec.TargetRun {
			continue
		}
		if r.Workflow != name || r.Status != workflow.RunSuspended || r.SuspendWhy != workflow.SuspendPlan {
			continue
		}
		runN = r.Run
		for _, nv := range r.Nodes {
			if nv.Phase == r.Phase && nv.Op == "plan-design" {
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
		b.logf("plan 桥完成信号无匹配 run（workflow=%s involved=%s——非 plan 挂起态或已续行，noop）", name, rec.Involved)
		return
	}
	status := workflow.SpawnPlanCompleted
	if rec.Level == "error" || rec.Level == "fatal" {
		status = workflow.SpawnPlanFailed // 失败退出：run 保持挂起（缺口可见）
	}
	_, sess, ok := b.plans.MarkCompleted(runN, node, status)
	if !ok {
		b.logf("plan 桥完成信号无在途拉起（workflow=%s run=%d node=%s——重复信号或投影已挤出，noop）", name, runN, node)
		return
	}
	if status == workflow.SpawnPlanFailed {
		b.logf("plan 桥 session 失败退出（workflow=%s run=%d node=%s session=%s——run 保持挂起）", name, runN, node, sess)
		return
	}
	b.runs.PlanSignal(rec, sess, rec.PlanArtifacts) // 续行（携带会话锚+产物深链）
}
