package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// probeProvider supports connectors that opt into the agent echo protocol.
// Construct a minimal runtime; never fetch or forward repository or cluster credentials.
func (r *connectorAgentRuntime) probeProvider(ctx context.Context, ref string, rev int64, agent, connector, op string) string {
	obj, err := r.repo.Get(ctx, schemelib.KindConnectorOps, "global", connector)
	if err != nil || obj == nil || r.ops == nil || r.ops.secrets == nil {
		return "unsupported"
	}
	config, err := parseConnectorAuthConfig(obj)
	if err != nil || config.cli == nil || config.settings.HealthProbeProtocol != "agent-echo-v1" || config.settings.HealthProbeOp != op || config.settings.ChrootImage == "" {
		return "unsupported"
	}
	authScheme := config.settings.AgentAuthScheme
	if authScheme == "" {
		authScheme = "codex-auth-file"
	}
	p, err := r.provider(ctx, workflow.NodeView{AgentRef: agent, Connector: connector, Op: op}, authScheme, modelRoute{probe: ref})
	if err != nil {
		return "missing-binding"
	}
	if p.revision != rev || p.ref != ref {
		return "changed"
	}
	val, err := r.ops.secrets.Resolve(p.Spec.Auth.Secret.Source)
	if err != nil || val == "" {
		return "missing-credential"
	}
	auth, err := agentRuntimeAuth(authScheme, p.Spec.Config.BaseURL, val)
	if err != nil {
		return "missing-credential"
	}
	if p.machine != "" {
		config.Spec.Remote.Provider = p.machine
	}
	runtimeJSON, err := json.Marshal(map[string]any{"image": config.settings.ChrootImage, "auth": auth, "proxy": p.proxy, "sessionTimeout": "120s"})
	if err != nil {
		return "unsupported"
	}
	nonce := "OK_" + rand.Text()
	req := p.sessionRequest("Connection test. Do not call tools or execute commands. Reply with only the following string, exactly as written: "+nonce, "")
	payload, err := json.Marshal(req)
	if err != nil {
		return "unsupported"
	}
	raw, err := invokeConnectorRuntime(ctx, r.repo, r.ops.secrets, config, op, payload, runtimeJSON)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "model-timeout"
	}
	if err != nil {
		return "call-failed"
	}
	return modelProbeReason(raw, nonce)
}

func modelProbeReason(raw []byte, nonce string) string {
	var result struct {
		Status, SessionID, Summary, ErrorCode string
		SuccessfulCommands                    *int
		Messages                              []string
		Steps                                 []struct{ Type string }
	}
	if json.Unmarshal(raw, &result) != nil || nonce == "" {
		return "model-invalid-response"
	}
	if result.Status != "completed" {
		if reason := modelFailureReason(result.ErrorCode, result.Summary); reason != "" {
			return reason
		}
		switch {
		case strings.Contains(result.Summary, "model authorization was rejected"):
			return "authorization-required"
		case strings.Contains(result.Summary, "model proxy HTTP 5"), strings.Contains(result.Summary, "no model proxy upstream response"):
			return "model-gateway"
		case strings.Contains(result.Summary, "timed out"):
			return "model-timeout"
		default:
			return "probe-failed"
		}
	}
	if result.SessionID == "" || result.SuccessfulCommands == nil || *result.SuccessfulCommands != 0 {
		return "model-invalid-response"
	}
	for _, step := range result.Steps {
		if step.Type == "command_execution" || step.Type == "mcp_tool_call" || step.Type == "file_change" {
			return "model-invalid-response"
		}
	}
	reply := result.Summary
	if len(result.Messages) > 0 {
		reply = result.Messages[len(result.Messages)-1]
	}
	if strings.TrimSpace(reply) != nonce {
		return "model-invalid-response"
	}
	return "model-confirmed"
}

// Some headless workers only return the upstream error message. Parse
// concrete error codes or explicit account failures, not arbitrary numbers
// in a generated work summary. This runs on failed receipts only.
var (
	modelQuotaMessage   = regexp.MustCompile(`(?i)\b(insufficient[_ ](?:quota|balance|credits)|quota[_ ]exhausted|usage[_ ]limit[_ ]reached|billing_hard_limit_reached|credit balance is too low|you(?:'ve| have) (?:hit|reached|exceeded) your (?:5.hour|weekly|monthly|usage) limit)\b|(?:账户|模型|用量)?(?:额度|余额|配额)(?:已)?(?:不足|耗尽|用尽)`)
	modelContextMessage = regexp.MustCompile(`(?i)\b(context_length_exceeded|context_window_exceeded|context window exceeded|maximum context length exceeded)\b|上下文超限`)
	modelOutputMessage  = regexp.MustCompile(`(?i)\b(max_output_tokens|max-tokens|output_limit_exceeded|maximum output tokens|output token limit)\b|单次输出超限`)
)

// Never treat a generic 429, a login failure or an output limit as a balance signal.
func modelFailureReason(code, summary string) string {
	switch {
	case strings.Contains(summary, "model proxy HTTP 401"), strings.Contains(summary, "model proxy HTTP 403"):
		return "authorization-required"
	case strings.Contains(summary, "model proxy HTTP 402"):
		return "quota-exhausted"
	}
	if reason := modelprovider.Failure(0, code); reason != "model-invalid-response" {
		return reason
	}
	switch {
	case modelQuotaMessage.MatchString(summary):
		return "quota-exhausted"
	case modelContextMessage.MatchString(summary):
		return "context-limit"
	case modelOutputMessage.MatchString(summary):
		return "output-limit"
	case strings.Contains(summary, "model proxy HTTP 5"), strings.Contains(summary, "no model proxy upstream response"):
		return "model-gateway"
	case strings.Contains(summary, "model authorization was rejected"), strings.EqualFold(code, "invalid_api_key"), strings.EqualFold(code, "authentication_error"):
		return "authorization-required"
	case strings.Contains(summary, "model proxy HTTP 429") || code == "rate_limit_exceeded":
		return "rate-limited"
	}
	return ""
}
