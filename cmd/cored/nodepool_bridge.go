// nodepool_bridge.go —— R17 节点池选桥（workflow.PoolAgentResolver 装配实现）。
//
// 形态：phases 富节点 {unit: agent, pool: pool/<name>, selector: selector/<name>}。
// Pool/Selector 都是文档对象（concepts/pool.md / concepts/selector.md）：
//   - Pool：global/pools/<name>（spec.members ref 清单 + status.members 健康观测位）；
//   - Selector：global/selectors/<name>（spec.filter/strategy——缺省 selector/default，
//     builtin 出厂形态不入库=零对象即默认规则，按 selector.md 规则 2 缺省链执行）。
//
// 解析：现读文档库（零缓存——apply 入库即生效），选型走 workflow.SelectPoolMember 纯函数
// （filter→strategy→fallback；round 游标=进程内计数，同候选同请求同序可离线重放）。
// 成员 ref 归一为 agent 名（agent/<name>、Agent/global/<name>、裸名——agentRefName 同族形态）。
// 池/选择器对象缺席或候选空=ok=false（引擎侧诚实空锚+轨迹缺口注记，不谎称已派单）。
package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// poolAgentBridge workflow.PoolAgentResolver 文档库实现（装配层注入 runOpts.PoolAgent）。
type poolAgentBridge struct {
	repo   repository.Repository
	rounds atomic.Int64 // roundRobin 游标（进程内；重启归零=游标语义诚实起点）
	logf   func(format string, args ...any)
}

// newPoolAgentBridge 构建池选桥（repo nil=返回 nil——能力缺席零翻转）。
func newPoolAgentBridge(repo repository.Repository, logf func(string, ...any)) workflow.PoolAgentResolver {
	if repo == nil {
		return nil
	}
	return &poolAgentBridge{repo: repo, logf: logf}
}

// Select 实现 workflow.PoolAgentResolver：读 Pool+Selector 文档→纯函数选型→归一 agent 名。
func (b *poolAgentBridge) Select(pool, selector string) (string, string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	poolName, poolScope, ok := objectRefName(pool)
	if !ok {
		return "", "pool 形态非法：" + pool, false
	}
	poolObj, err := b.repo.Get(ctx, "Pool", poolScope, poolName)
	if err != nil {
		if err == repository.ErrNotFound {
			return "", "Pool 对象不存在：" + pool, false
		}
		return "", "读 Pool 失败：" + err.Error(), false
	}
	cands := workflow.DecodePoolCandidates(poolObj.Content)
	if len(cands) == 0 {
		return "", "Pool 成员为空：" + pool, false
	}
	// 选择器：缺省 selector/default；对象缺席=空规则（缺省链：healthyOnly+roundRobin）。
	var selYAML []byte
	if selName, selScope, ok := objectRefName(selector); ok {
		selObj, err := b.repo.Get(ctx, "Selector", selScope, selName)
		if err == nil && selObj != nil {
			selYAML = selObj.Content
		} else if err != nil && err != repository.ErrNotFound && b.logf != nil {
			b.logf("cored: 池选读 Selector 失败 pool=%s selector=%s: %v（按缺省规则执行）", pool, selector, err)
		}
	}
	ref, reason, ok := workflow.SelectPoolMember(cands, selYAML, int(b.rounds.Add(1)))
	if !ok {
		return "", reason, false
	}
	agent := agentRefWord(ref)
	if agent == "" {
		return "", "成员 ref 非 agent 形态：" + ref, false
	}
	return agent, reason, true
}

// objectRefName 对象引用形态 → (name, scope)：pool/<name>、Pool/global/<name>、global/<name>、
// 裸名（scope=global）。kind 前缀大小写不敏感（pool/Pool 同词）。非法=ok=false。
func objectRefName(v string) (string, string, bool) {
	s := strings.TrimSpace(v)
	if s == "" {
		return "", "", false
	}
	parts := strings.Split(s, "/")
	switch len(parts) {
	case 1:
		return parts[0], "global", true
	case 2:
		if strings.EqualFold(parts[0], "global") {
			return parts[1], "global", true
		}
		return parts[1], "global", true // pool/<name> 形态——v1 只认 global scope 池
	case 3:
		// Pool/global/<name> 全形态：中段=scope
		return parts[2], parts[1], true
	}
	return "", "", false
}

// agentRefWord 成员 ref → agent 名：agent/<name>、Agent/global/<name>、agent:global/<name>、
// 裸名；取末段（workflow.agentRefName 同族形态）。空/无名形态=空串。
func agentRefWord(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	s = strings.TrimPrefix(s, "agent:")
	parts := strings.Split(s, "/")
	name := strings.TrimSpace(parts[len(parts)-1])
	if name == "" || name == "global" || name == "builtin" {
		return ""
	}
	return name
}

// 编译期断言：桥满足 workflow.PoolAgentResolver。
var _ workflow.PoolAgentResolver = (*poolAgentBridge)(nil)

// chatWorkflowBridge sessionchat.ChatWorkflowRunner 实现（chat 点名跑 workflow——manual 同源
// 先按文档库校验 Workflow/global/<name> 存在性（或内置名），再直投 RunLog.StartRunOutcome：
// Route=workflows/<name>，来源=manual；不存在或被闸拒绝=原因如实透传）。
type chatWorkflowBridge struct {
	runs interface {
		StartRunOutcome(rec workflow.TriggerRecord, b workflow.ExecutorBinding) workflow.StartOutcome
	}
	repo repository.Repository
	now  func() time.Time
}

// RunWorkflow 实现 sessionchat.ChatWorkflowRunner。
func (b *chatWorkflowBridge) RunWorkflow(name, reason string) (int64, string, bool) {
	if b == nil || b.runs == nil {
		return 0, "workflow 引擎未装配", false
	}
	n := strings.TrimSpace(name)
	if n == "" || strings.ContainsAny(n, "/\\") {
		return 0, "workflow 名非法（单段名）", false
	}
	if b.repo != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		obj, err := b.repo.Get(ctx, "Workflow", "global", n)
		cancel()
		if err == nil && obj != nil {
			// The bare manual trigger has no task body or checked event. It
			// cannot satisfy a workflow that requires a bound preflight.
			spec := (workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return obj.Content, true }}).ResolveSpec(n)
			for _, node := range spec.Nodes {
				if op, _ := node.Params["preflightOp"].(string); strings.TrimSpace(op) != "" {
					return 0, "该工作流要求绑定任务预检。请用「预检任务」附上完整需求，再用「提交任务」进入审批。", false
				}
			}
		}
		if err != nil {
			if err == repository.ErrNotFound && workflow.IsBuiltin(n) {
				// 内置 workflow 未覆写文档时也允许直触发
			} else if err == repository.ErrNotFound {
				return 0, "Workflow/global/" + n + " 不存在", false
			} else {
				return 0, "读 Workflow 失败：" + err.Error(), false
			}
		}
	}
	t := time.Now().UTC()
	if b.now != nil {
		t = b.now()
	}
	out := b.runs.StartRunOutcome(workflow.TriggerRecord{
		Type: "ManualRun", DedupKey: "chat-manual:" + n + ":" + fmt.Sprintf("%d", t.UnixNano()), Source: "manual",
		Involved: "Workflow/global/" + n, Level: "info",
		At: t, ReceivedAt: t,
		Route: "workflows/" + n, For: "manual",
		Note: reason,
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: n})
	if !out.Accepted {
		return 0, out.Reason, false
	}
	return out.RunID, out.Reason, true
}

// 编译期断言：桥满足 sessionchat.ChatWorkflowRunner。
var _ sessionchat.ChatWorkflowRunner = (*chatWorkflowBridge)(nil)
