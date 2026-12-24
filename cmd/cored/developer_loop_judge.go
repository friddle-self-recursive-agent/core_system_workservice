package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/aliyunsystemone"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const developerLoopJudge = "core-development-judge"

func judgeDeveloperLoop(repo repository.Repository, judge connectors.OpsConnector, _ builtinDeps) func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	return func(ctx context.Context, op string, raw json.RawMessage) (json.RawMessage, error) {
		var req struct {
			Run, ReplayOf int64
			Repository    string
			Kind          string `json:"kind"` // 节点声明 params 摊平后的顶层词形（bridge 同款）
			Trigger       struct{ Type, Source, Involved string }
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if req.Run <= 0 {
			return nil, fmt.Errorf("工作流判断缺少运行编号")
		}
		// Only the deployment configuration may select a local executable.
		if req.Kind == selfUpdateKind {
			return judgeSelfUpdateBody(nil), nil
		}
		candidate := ""
		evidence := ""
		actionBasis := ""
		result := map[string]any{}
		if req.Trigger.Type == schemelib.TriggerTypeDevOpsIncidentRequested {
			output, err := judgeInnerDevOps(ctx, op, raw)
			if err != nil {
				return nil, err
			}
			var verdict struct {
				Decision string
				Result   struct{ Reason string }
			}
			if err := json.Unmarshal(output, &verdict); err != nil {
				return nil, err
			}
			if verdict.Decision == "operations" {
				candidate, evidence = "operations", verdict.Result.Reason
				actionBasis = "已核验的影响信号命中运维处置规则"
				result["reason"] = evidence
			}
		}
		var selectedPlan *fanItem
		if candidate == "" && repo != nil && req.Repository != "" && req.Trigger.Involved != "" {
			bridge := fanoutBridge{repo: repo}
			for _, plan := range bridge.planItems(workflow.RunRecord{Run: req.Run, ReplayOf: req.ReplayOf}) {
				if plan.Action != "fix" || plan.Repo != req.Repository ||
					plan.Involved != req.Trigger.Involved || strings.TrimSpace(plan.Reason) == "" {
					continue
				}
				candidate, evidence = "development", strings.TrimSpace(plan.Reason)
				actionBasis = "代码修复计划与触发事件和目标仓库匹配"
				selectedPlan = &plan
				break
			}
		}
		decision, basis := "close", "事件没有已登记的代码修复计划或可执行的运维动作"
		if candidate != "" {
			if judge == nil {
				return nil, fmt.Errorf("工作流判定未注册 %s", aliyunsystemone.TypeName)
			}
			if runes := []rune(evidence); len(runes) > 800 {
				evidence = string(runes[:800])
			}
			facts, err := json.Marshal(map[string]string{"eventType": req.Trigger.Type, "verifiedRoute": candidate, "reason": evidence})
			if err != nil {
				return nil, err
			}
			params, err := json.Marshal(aliyunsystemone.Request{
				State:        facts,
				Instructions: "根据已核验的证据选择下一步。仍需执行时选对应处理分支，只需观察或已经解决时关闭。",
				Choices:      map[string]string{candidate: actionBasis, "close": "已经解决、只需观察或目前无须执行"},
			})
			if err != nil {
				return nil, err
			}
			out, err := judge.Invoke(ctx, "judge", params)
			if err != nil {
				return nil, err
			}
			var verdict aliyunsystemone.Verdict
			if err := json.Unmarshal(out, &verdict); err != nil || (verdict.Decision != candidate && verdict.Decision != "close") {
				return nil, fmt.Errorf("工作流收到无效的 百炼 判定")
			}
			decision = verdict.Decision
			basis = actionBasis
			if decision == "close" {
				basis = "百炼决策模型选择关闭本次运行"
			}
			result["judgeModel"] = verdict.Model
			result["judgeConfidence"] = verdict.Confidence
			result["judgeProbabilities"] = verdict.Probabilities
		}
		if decision == "development" && selectedPlan != nil {
			result["planItem"] = selectedPlan
		}
		result["route"], result["basis"] = decision, basis
		return json.Marshal(map[string]any{"decision": decision, "reason": basis, "result": result})
	}
}
