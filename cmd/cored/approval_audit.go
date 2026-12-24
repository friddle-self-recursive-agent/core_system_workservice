// approval_audit.go —— 自动审批判决的审计留痕钩子（workservice #30 来源语义+审批视图修复）。
//
// judge.go 自身已把机器判决 DocumentDiff（inneragent-approval-run<N>）入库——落失败=判决
// 返回 error=失败收敛回人审（缺入库=判决无效，闸锚不实际判决）。本钩子补齐两处观测面缺口：
//
//	① approval_log 行：agent 判决进审批独立账（JudgedBy=agent:ops_core_inner_agent，
//	   ReasonRef=判决 DocumentDiff 名——run 卡可链，corectl approvals --by agent 可过滤）；
//	② ApprovalGranted/ApprovalRejected 事件 source=agent：经 PublishAs 走同主干归档，
//	   不再与真人 console 审批一起全标 human（来源=服务侧判定，HTTP 载荷不采纳）。
//
// 两项均 best-effort——审计非权威，失败 stderr 可见，不翻转已完成的 run 迁移。
package main

import (
	"fmt"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// AgentJudgeID agent 判决主体词（approval_log.judged_by；--by agent 过滤前缀=agent:）。
const AgentJudgeID = "agent:ops_core_inner_agent"

// approvalVerdictHook 构造 OnApprovalVerdict 钩子（RunLog 锁外调用——不持 run 锁）。
func approvalVerdictHook(bus *eventbus.Bus, sch *scheme.Scheme, store *opslog.SQLiteStore, logf func(string, ...any)) func(workflow.RunRecord, workflow.ApprovalVerdict) {
	return func(run workflow.RunRecord, v workflow.ApprovalVerdict) {
		// 与 ApprovalVerdictDone 同一判定口径（风险超限/不可解析=不批准）——事件形态与真实迁移一致。
		// 2026-12-01：SelfJudged（判据外 medium/low 自判放行）不再被 maxRisk 覆盖——三处闸同源
		// （approval.go 迁移闸 / 本事件形态闸 / judge.go 判决）统一认该标记；high 不置位仍拒。
		granted := v.Granted && (v.SelfJudged || !workflow.RiskExceeds(v.Risk, run.ApprovalPolicy.MaxRiskLevel))
		decision, typ := opslog.DecisionRejected, schemelib.EventTypeApprovalRejected
		if granted {
			decision, typ = opslog.DecisionGranted, schemelib.EventTypeApprovalGranted
		}
		involved := run.Involved
		if involved == "" {
			involved = "Workflow/global/" + run.Workflow
		}

		// ① 审批独立账行（agent 判决视图来源；ReasonRef=判决文档名=run 卡可链锚）。
		if store != nil {
			if err := store.AppendApproval(opslog.ApprovalLog{
				Ts: time.Now(), ApprovalID: fmt.Sprintf("run:%d", run.Run),
				Obj: involved, Decision: decision, JudgedBy: AgentJudgeID,
				FieldManager: "workflow:approve", ReasonRef: v.DocName,
			}); err != nil {
				logf("自动审批判决留痕 approval_log 入库失败（非权威，审计缺口可见）: %v", err)
			}
		}

		// ② 审批事件 source=agent（走 eventpub 同主干：类型注册/level 缺省/scope/归档零旁路）。
		if bus != nil && sch != nil {
			pub := &eventpub.Publisher{Sch: sch, Bus: bus}
			if _, err := pub.PublishAs(eventpub.Request{
				Type: typ, Involved: involved,
				DedupKey: fmt.Sprintf("approval-judge:%d", run.Run),
			}, eventpub.SourceAgent); err != nil {
				logf("自动审批判决 %s 事件发布失败（非权威，审计缺口可见）: %v", typ, err)
			}
		}
	}
}
