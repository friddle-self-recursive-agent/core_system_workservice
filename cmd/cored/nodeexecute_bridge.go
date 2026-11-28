// nodeexecute_bridge.go —— nodeExecute 节点执行桥（core_design/concepts/node-execute.md v2）。
//
// 与 ops_bridge.go 同族非阻塞契约（锁外 goroutine 内执行，完成回执直接调 RunLog 同步方法）：
// run 落 unit=nodeExecute 节点 → 引擎挂起 → 本桥 RunNode 按 node.NodeExecute 取三型声明 →
// nodeexecute.Runner.Run（builtin/generated/script）→ 成功=产物 sha 入 run 上下文账
// （nodeExecute:<name>）+ NodeExecuteSignal 续行；失败=显式错误留挂起（缺口可见）。
// 与 ConnectOpsRunner 零复用：不查 connectors 注册表、不走三通道、不验签。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"gopkg.in/yaml.v3"
)

// nodeExecuteInvokeTimeout 单节点执行上限（generated 型含自实现等待——上限给足；超时=显式失败）。
const nodeExecuteInvokeTimeout = 300 * time.Second

// nodeExecuteBridge workflow.NodeExecuteRunner 实现（cored 装配层注入 RunOptions.NodeExecuteRunner）。
type nodeExecuteBridge struct {
	runs   *workflow.RunLog
	memo   *workflow.RunMemo
	runner *nodeexecute.Runner
	logf   func(string, ...any)
}

// RunNode 实现 workflow.NodeExecuteRunner（本函数即 goroutine 体内——advance 已包裹）。
func (b *nodeExecuteBridge) RunNode(run workflow.RunRecord, node workflow.NodeView) {
	logf := b.logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if b.runner == nil {
		b.done(run, "nodeExecute 执行器缺席（装配缺口）", false, "")
		return
	}
	// params=节点静态声明（nodeExecute 不派生 run.Involved 溯源——现场动作按声明值自足）。
	params := map[string]any{}
	for k, v := range node.Params {
		params[k] = v
	}
	raw, err := json.Marshal(params)
	if err != nil {
		b.done(run, "nodeExecute params 编码失败: "+err.Error(), false, "")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), nodeExecuteInvokeTimeout)
	defer cancel()
	res := b.runner.Run(ctx, node.NodeExecute, node.Op, raw)
	if res.SHA != "" && b.memo != nil {
		b.memo.Set(run.Run, "nodeExecute:"+node.NodeExecute, res.SHA)
	}
	if !res.OK {
		logf("nodeExecute %s/%s 失败（workflow=%s run=%d）: %s", node.NodeExecute, node.Op, run.Workflow, run.Run, res.Error)
		b.done(run, truncateNote(res.Error), false, "")
		return
	}
	note := strings.TrimSpace(res.SHA + " " + truncateNote(string(res.Output)))
	logf("nodeExecute %s/%s 完成（workflow=%s run=%d sha=%s reused=%v）", node.NodeExecute, node.Op, run.Workflow, run.Run, res.SHA, res.Reused)
	b.done(run, note, true, res.Decision)
}

// done 回执续行（runs 缺席=装配序缺口——留挂起显式注记，不静默不崩溃）。
func (b *nodeExecuteBridge) done(run workflow.RunRecord, note string, ok bool, decision string) {
	if b.runs == nil {
		fmt.Fprintf(os.Stderr, "cored: nodeExecute 桥回执缺席 runs（装配序缺口——run=%d 留挂起）: %s\n", run.Run, note)
		return
	}
	b.runs.NodeExecuteSignal(run.Run, run.Workflow, note, ok, decision)
}

// loadNodeExecuteOps 从文档库读 NodeExecuteOps 对象→注册进执行器（声明面权威；损坏/未注册
// kind=跳过并 stderr 显式注记，不冒充已注册）。builtin 动作由代码侧 RegisterBuiltin 提供。
func loadNodeExecuteOps(repo repository.Repository, runner *nodeexecute.Runner, logf func(string, ...any)) {
	if repo == nil || runner == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	objs, err := repo.List(ctx, "NodeExecuteOps", "")
	if err != nil {
		logf("NodeExecuteOps 声明枚举失败（执行面缺席——声明跳过）: %v", err)
		return
	}
	for _, o := range objs {
		if o == nil {
			continue
		}
		var wrapped struct {
			Spec nodeexecute.NodeExecuteOps `yaml:"spec"`
		}
		_ = yaml.Unmarshal(o.Content, &wrapped)
		spec := wrapped.Spec
		if spec.Name == "" {
			_ = yaml.Unmarshal(o.Content, &spec) // 顶层形态（name 与字段同层）
		}
		if spec.Name == "" {
			spec.Name = o.Name
		}
		if err := runner.Register(spec); err != nil {
			logf("NodeExecuteOps %s/%s 声明不合规（跳过注册）: %v", o.Scope, o.Name, err)
		}
	}
}

// registerBuiltinNodeExecutes 引擎内置动作（builtin 三型之一——无对外通道/授权协议；
// 随 core 编译，声明对象经 loadNodeExecuteOps 注册后即可命中）。
func registerBuiltinNodeExecutes(runner *nodeexecute.Runner) {
	if runner == nil {
		return
	}
	runner.RegisterBuiltin("echo", "run", func(_ context.Context, _ string, input json.RawMessage) (json.RawMessage, error) {
		if len(input) == 0 {
			return json.RawMessage(`{}`), nil
		}
		return input, nil
	})
}
