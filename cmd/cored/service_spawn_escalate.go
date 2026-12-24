// service_spawn_escalate.go —— service spawn 桥不可达的可见升级面（#247）。
//
// 背景（2026-12-02 实际）：addr 文件停在旧端口，cored 对已关闭端口投递 service spawn，
// 3 次退避后只留 stderr 一行；run 侧唯一信号是 20min 后的 service-timeout，08:18–09:29
// 共 71 分钟无人可见。本文件把「桥不可达」从日志行升级为已注册 Escalate 事件（复用恒注册
// 类型，跨仓 scheme 声明面不在本 issue 最小改动面内）——与 connectops_selfcheck.go 同口径。
//
// 边界：事件发布 best-effort——失败只 stderr 注记，不翻转失败入库链（spawn-error 投影与
// run 失败终态已在 workflow/bridge 侧保证；可见性靠事件，不靠人读日志）。
package main

import (
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// serviceSpawnEscalateEventType 承载桥不可达回执的已注册事件类型（Escalate 恒注册，
// connectops_selfcheck.go/signal_miss.go 同口径；显式 level=error）。
const serviceSpawnEscalateEventType = schemelib.EventTypeEscalate

// serviceSpawnEscalator 构建桥不可达升级面（bus/sch 缺席=nil 零翻转——只留 spawn-error
// 投影与 stderr 注记）。同 run+node+edge 用稳定 dedup 键：重试/多轮只留一条可见事件。
func serviceSpawnEscalator(bus *eventbus.Bus, sch *scheme.Scheme, logf func(string, ...any)) func(rec workflow.ServiceSpawnRecord, failureEdge, errText string) {
	if bus == nil || sch == nil {
		return nil
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	pub := &eventpub.Publisher{Sch: sch, Bus: bus}
	return func(rec workflow.ServiceSpawnRecord, failureEdge, errText string) {
		involved := "Workflow/global/" + rec.Workflow
		if rec.Workflow == "" {
			involved = "Workflow/global/service-spawn"
		}
		req := eventpub.Request{
			Type:     serviceSpawnEscalateEventType,
			Involved: involved,
			Level:    "error",
			Run:      rec.Run,
			// 稳定键：同 run+node+失败边跨重试/多轮只回执一次（#88 语义 dedup 同因合并）。
			DedupKey: fmt.Sprintf("service-spawn-error:%d:%s:%s", rec.Run, rec.Node, failureEdge),
		}
		if _, err := pub.PublishAs(req, eventpub.SourceSystem); err != nil {
			logf("service 桥不可达 Escalate 发布失败（run=%d node=%s edge=%s err=%s）: %v",
				rec.Run, rec.Node, failureEdge, errText, err)
		}
	}
}
