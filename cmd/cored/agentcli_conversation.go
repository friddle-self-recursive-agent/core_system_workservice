package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// directEntryFields 直入入口结构性缺席的上下文字段（#544）：run 经 entry:sub:dev-execute/
// 按声明匹配 等引用入口直接切入中后段节点时，plan-design/approval-gate 节点未在本
// run 执行——plan/diff/approval 三键结构性不存在；把缺席报成 missing=把声明面缺陷伪装成
// 会话侧问题（run 2075 missingContextFields=[judge planItem plan diff approval result]
// 全缺实为其中三键不可达）。判据=run 未到达过产出该键的相位。
func directEntrySkipped(run workflow.RunRecord, key string) bool {
	switch key {
	case "plan":
		return !phaseVisited(run, "Designing")
	case "diff":
		return !phaseVisited(run, "Designing") && !phaseVisited(run, "Planning")
	case "approval":
		return !phaseVisited(run, "AwaitingApproval")
	}
	return false
}

// phaseVisited run 轨迹是否到达过指定相位（history from/to 任一命中）。
func phaseVisited(run workflow.RunRecord, phase string) bool {
	for _, h := range run.History {
		if h.From == phase || h.To == phase {
			return true
		}
	}
	return false
}

func workflowAgentInputs(run workflow.RunRecord, node workflow.NodeView, memo *workflow.RunMemo) map[string]any {
	inputs := map[string]any{"run": run.Run, "workflow": run.Workflow, "node": node.Name}
	if run.Delivery != nil {
		inputs["delivery"] = run.Delivery
	}
	var missing []string
	for _, key := range node.ContextFields {
		if raw, bound := run.BoundInput(key); bound {
			var value any
			if json.Unmarshal(raw, &value) == nil && value != nil {
				inputs[key] = value
			} else {
				missing = append(missing, key)
			}
			continue
		}
		// #544 直入路径结构性缺席键不进 missing（声明面与入口拓扑的矛盾如实收口——
		// 会话不再为不可达字段背 missingContextFields 全缺词形）。
		if directEntrySkipped(run, key) {
			continue
		}
		switch key {
		case "trigger":
			trigger := map[string]string{"id": run.EventID, "type": run.Type, "involved": run.Involved}
			var evidence struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			}
			if json.Unmarshal(nodeExecutionOutput(run, "event"), &evidence) == nil &&
				evidence.ID != "" && evidence.ID == run.EventID && evidence.Type != "" {
				trigger["type"] = evidence.Type
			}
			for _, h := range run.History {
				if (h.On == "chat-request" || h.On == "manual-replay") && h.Note != "" {
					trigger["request"] = workflow.RedactSecrets(h.Note)
				}
			}
			inputs[key] = trigger
		case "planItem":
			if item := nodeExecutePlanItem(run, memo); len(item) > 0 {
				inputs[key] = item
			}
		case "judge":
			if memo != nil {
				for _, id := range []int64{run.Run, run.ParentRun} {
					if value := memo.GetString(id, "planSummary"); value != "" {
						inputs[key] = value
						break
					}
				}
			}
		default:
			var value any
			if json.Unmarshal(nodeExecutionOutput(run, key), &value) == nil && value != nil {
				inputs[key] = value
			}
		}
		if _, exists := inputs[key]; !exists {
			missing = append(missing, key)
		}
	}
	if node.ContextPreviousRound {
		for i := len(run.LLMSnapshots) - 1; i >= 0; i-- {
			last := run.LLMSnapshots[i]
			if node.AgentWorkRef != "" && last.Node != node.Name {
				continue
			}
			reply, truncated := last.AgentReply, last.AgentReplyTrunc
			if reply == "" && last.Kind == "connector-agent" {
				reply, truncated = last.Response, last.ResponseTrunc
			}
			if reply != "" {
				inputs["previousRound"] = map[string]any{"node": last.Node, "reply": reply, "truncated": truncated}
				break
			}
		}
	}
	if len(missing) != 0 {
		inputs["missingContextFields"] = missing
	}
	return inputs
}

type codexAgentSession struct {
	prompt  string
	receipt connectorAgentReceipt
	resume  *workflow.AgentResumeRef
}

var _ workflow.AgentSession = codexAgentSession{}

func (s codexAgentSession) Conversation() (workflow.AgentConversation, error) {
	result := s.receipt
	if !codexRuntimeModelLabel.MatchString(result.SessionID) || strings.ContainsAny(result.SessionID, ":/") {
		return workflow.AgentConversation{}, fmt.Errorf("Codex session ID is not an archive key")
	}
	prompt := workflow.RedactSecrets(s.prompt)
	var transcript strings.Builder
	transcript.WriteString("User\n")
	transcript.WriteString(prompt)
	note := ""
	if result.MessagesOmitted > 0 {
		note = "较早或过长的会话消息超出归档上限"
		transcript.WriteString("\n\n[" + note + "]")
	}
	if len(result.Messages) == 0 && result.Summary != "" {
		result.Messages = []string{result.Summary}
	}
	for _, message := range result.Messages {
		transcript.WriteString("\n\nAssistant\n")
		transcript.WriteString(workflow.RedactSecrets(message))
	}
	reply := ""
	if len(result.Messages) > 0 {
		reply = workflow.RedactSecrets(result.Messages[len(result.Messages)-1])
	}
	if len(result.Report) > 0 && string(result.Report) != "null" {
		report := string(result.Report)
		var text string
		if json.Unmarshal(result.Report, &text) == nil {
			report = text
		}
		report = workflow.RedactSecrets(report)
		transcript.WriteString("\n\nReport\n" + report)
		if reply == "" {
			reply = report
		}
	}
	return workflow.AgentConversation{SessionID: result.SessionID, Prompt: prompt, Reply: reply,
		Transcript: transcript.String(), TranscriptNote: note, Resume: s.resume}, nil
}

func (r *connectorAgentRuntime) archiveConnectorConversation(ctx context.Context, run workflow.RunRecord,
	node workflow.NodeView, prompt string, result connectorAgentReceipt, resume *workflow.AgentResumeRef) (workflow.RawSessionRef, error) {
	name := sessionRawDocName(run.Run, node.Name) + "-" + strings.ToLower(result.SessionID)
	spawn := workflow.ServiceSpawnRecord{Node: node.Name, Phase: node.Phase, Status: workflow.SpawnCompleted}
	if result.Status != "completed" {
		spawn.Status = workflow.SpawnFailed
	}
	ref, _, err := archiveAgentSession(ctx, r.repo, r.ops.runs, run, spawn, name, "",
		codexAgentSession{prompt: prompt, receipt: result, resume: resume})
	return ref, err
}
