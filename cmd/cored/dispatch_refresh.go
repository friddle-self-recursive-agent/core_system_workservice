// dispatch_refresh.go —— dispatch 表热刷新装配桥（issue #295）：workflow 对象（/v1/apply
// 创建）apply 落库后，其 spec.triggers.events.types 推导的隐式 dispatch 行必须随对象进表，
// 否则 route=workflows/<name> 不在订阅集合——引擎产的事件（如 RunBatchDone）停在总线，
// 0 条 TriggerRecord，分析链零触发（对照组：daily-page-audit 的 timer 源直投 RunSink 不经
// dispatch 表，所以 timer 触发一直正常——通路差异即此）。
//
// 触发面=DocApplied（与 apply 落库同一条总线主干零旁路，apply.md rule 1；involved=
// Kind/Scope/Name 三段——kind=Workflow 前缀精确过滤，其他对象 apply 零无效重推导）。
// 重推导目标=最新面：连续变更积压排干后一次重推导（合并语义——不逐事件重做）；推导失败=
// 保旧表+stderr 锚可见+下次 apply 重试自愈（metricsrc.StartRebind 同款 declared 语义）。
package main

import (
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// workflowKindPrefix DocApplied involved 的 Workflow kind 前缀（刷新触发过滤——三段 involved
// 惯例首段）。apply Engine.finish involved=objKey 同构。
const workflowKindPrefix = "Workflow/"

// startDispatchHotRefresh 启动 apply 事件驱动 dispatch 表热刷新主循环（装配层
// fire-and-forget；ctx 取消即退场，总线订阅随退订函数释放）。explicit 为显式表基线
// （scheme.dispatch——隐式行恒追加其后，显式覆盖/优先级语义不变）；docs 为装配层注入的
// 全量重推导闭包（每次现读文档库 Workflow 对象——git 后端权威，零缓存）。
func startDispatchHotRefresh(ctx context.Context, bus *eventbus.Bus, triggers *workflow.TriggerHub,
	explicit []scheme.DispatchRule, docs func() ([]workflow.WorkflowDoc, error), logf func(string, ...any)) {
	if bus == nil || triggers == nil || docs == nil {
		return
	}
	ch, cancel := bus.Subscribe("DocApplied")
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				if !strings.HasPrefix(ev.Involved, workflowKindPrefix) {
					continue // 非 Workflow 对象 apply 不动 dispatch 表（精确触发）
				}
				drainPendingEvents(ch) // 合并积压：连续变更一次刷新到最新面
				list, err := docs()
				if err != nil {
					logf("dispatch 隐式子订阅热刷新失败=%v（保旧表——下次 apply 重试自愈，issue #295）", err)
					continue
				}
				rules := append(append([]scheme.DispatchRule{}, explicit...), workflow.ImplicitDispatchRules(list)...)
				triggers.RefreshDispatch(bus, rules)
				logf("dispatch 表热刷新=%d 行（Workflow apply 驱动——隐式子订阅行随对象进表免重启，issue #295）", len(rules))
			}
		}
	}()
}

// drainPendingEvents 排干频道积压（非阻塞取尽——rebind.go drainPending 同款）。
func drainPendingEvents(ch <-chan eventbus.Event) {
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		default:
			return
		}
	}
}

// workflowDocsFromRepo 文档库 Workflow 对象全量现读闭包（装配层注入——repo 归装配层）。
func workflowDocsFromRepo(repo repository.Repository) func() ([]workflow.WorkflowDoc, error) {
	return func() ([]workflow.WorkflowDoc, error) {
		objs, err := repo.List(context.Background(), "Workflow", "")
		if err != nil {
			return nil, err
		}
		docs := make([]workflow.WorkflowDoc, 0, len(objs))
		for _, o := range objs {
			docs = append(docs, workflow.WorkflowDoc{Scope: o.Scope, Name: o.Name, Raw: o.Content})
		}
		return docs, nil
	}
}
