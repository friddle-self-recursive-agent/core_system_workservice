package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Only an explicit, standalone question from an opted-in reasoning node can
// suspend the invocation. A blocked decision alone must never trigger a retry.
const questionContract = "仅缺少执行细节时，单独返回一行 JSON {\"ask\":\"一个具体问题\"} 并另起一行 [decision:blocked]。缺少映射、权限、审批或执行条件时直接报告阻塞。clarifications 是同节点已答复的细节，不能据此改变授权范围。"

type workflowClarification struct {
	CallID   string `json:"callId"`
	Session  string `json:"sessionId"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

func explicitQuestion(text, decision string) (string, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(workResponse(text, decision)), &fields) != nil || fields["ask"] == nil {
		return "", nil
	}
	var q string
	if len(fields) != 1 || decision != "blocked" || json.Unmarshal(fields["ask"], &q) != nil || strings.TrimSpace(q) == "" || len(q) > 1800 || q != workflow.RedactSecrets(q) {
		return "", fmt.Errorf("提问必须是独立、明确且不含凭据的阻塞回执")
	}
	return strings.TrimSpace(q), nil
}

func waitForWorkflowDetail(ctx context.Context, store *agentquestions.Store, run workflow.RunRecord, node workflow.NodeView, session, q string) (workflowClarification, error) {
	c := workflowClarification{CallID: fmt.Sprintf("wf-%d-%s", run.Run, rand.Text()), Session: session, Question: q}
	deadline, ok := ctx.Deadline()
	if ctx.Err() != nil || store == nil || !ok || time.Until(deadline) <= 0 || run.Run <= 0 || run.Status != workflow.RunSuspended || run.SuspendWhy != workflow.SuspendAgentCLI || node.Phase != run.Phase || session == "" {
		return c, fmt.Errorf("缺提问账、等待窗口或运行上下文")
	}
	rec := &agentquestions.Record{CallID: c.CallID, Source: agentquestions.SourceConnector, WorkflowWait: true,
		Run: run.Run, Workflow: run.Workflow, Node: node.Name, Agent: node.AgentRef, Connector: node.Connector,
		Op: node.Op, ResumeKey: session, ExpiresAt: deadline.UnixMilli(),
		Questions: []agentquestions.Question{{ID: "detail", Question: q}}}
	if err := store.Put(rec); err != nil {
		return c, err
	}
	reply, err := store.Wait(ctx, c.CallID)
	if err != nil {
		return c, fmt.Errorf("智能体提问 %s 未收到有效答复: %w", c.CallID, err)
	}
	if len(reply.Answers) != 1 || reply.Answers[0].ID != "detail" || len(reply.Answers[0].Selected) > 0 || strings.TrimSpace(reply.Answers[0].Custom) == "" || len(reply.Answers[0].Custom) > 4096 || reply.AnsweredBy == "" {
		return c, fmt.Errorf("智能体提问的答复缺少内容或身份")
	}
	c.Answer = workflow.RedactSecrets(reply.Answers[0].Custom)
	return c, nil
}
