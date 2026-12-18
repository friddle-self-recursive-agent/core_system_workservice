package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func workflowAgentInputs(run workflow.RunRecord, node workflow.NodeView, memo *workflow.RunMemo) map[string]any {
	inputs := map[string]any{"run": run.Run, "workflow": run.Workflow, "node": node.Name}
	var missing []string
	for _, key := range node.ContextFields {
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
	for _, message := range result.Messages {
		transcript.WriteString("\n\nAssistant\n")
		transcript.WriteString(workflow.RedactSecrets(message))
	}
	reply := ""
	if len(result.Messages) > 0 {
		reply = workflow.RedactSecrets(result.Messages[len(result.Messages)-1])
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
