package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

var agentResumeKey = regexp.MustCompile(`^[a-f0-9]{24}$`)

func agentResumeReference(node workflow.NodeView, provider string, config connectorAuthConfig, result connectorAgentReceipt) *workflow.AgentResumeRef {
	op := config.settings.TerminalOp
	if result.Status != "completed" || !agentResumeKey.MatchString(result.ResumeKey) || op == "" ||
		config.Spec.Remote.Provider == "" {
		return nil
	}
	return &workflow.AgentResumeRef{
		Key: result.ResumeKey, Connector: node.Connector, Agent: node.AgentRef, Provider: provider,
		Machine: config.Spec.Remote.Provider, Op: op,
	}
}

func (r *connectorAgentRuntime) openTerminal(ctx context.Context, ref workflow.RawSessionRef, cols, rows int, stream io.ReadWriter) error {
	if ref.Resume == nil || !agentResumeKey.MatchString(ref.Resume.Key) {
		return fmt.Errorf("没有可续接的原生会话")
	}
	resume := ref.Resume
	node := workflow.NodeView{Connector: resume.Connector, AgentRef: resume.Agent}
	provider, config, private, _, err := r.prepareRuntime(ctx, node, modelRoute{resume: resume.Provider})
	if err != nil {
		return err
	}
	if provider.ref != resume.Provider || config.Spec.Remote.Provider != resume.Machine ||
		config.settings.TerminalOp != resume.Op {
		return fmt.Errorf("会话的 Agent、Provider 或执行机配置已变更")
	}
	binary := config.cli.Binary
	if override := config.settings.TerminalBinary; override != "" {
		binary = override
	}
	if image := config.settings.TerminalImage; image != "" {
		var runtime map[string]json.RawMessage
		if err := json.Unmarshal(private, &runtime); err != nil {
			return err
		}
		runtime["image"], _ = json.Marshal(image)
		private, err = json.Marshal(runtime)
		if err != nil {
			return err
		}
	}
	channel, err := machineRuntimeChannel(ctx, r.repo, r.ops.secrets, resume.Machine, binary)
	if err != nil {
		return err
	}
	params, err := json.Marshal(map[string]any{
		"resumeKey": resume.Key, "sessionId": ref.SessionID, "columns": cols, "rows": rows,
	})
	if err != nil {
		return err
	}
	return channel.Terminal(ctx, resume.Op, params, private, stream)
}
