package sessionchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/chatbridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// AgentTurn enters the same composer, scheme, memory, model, tool loop and
// transcript as an interactive chat. Only the delivery and action sinks vary.
func (s *Service) AgentTurn(ctx context.Context, r chatbridge.Request) (chatbridge.Decision, error) {
	var empty chatbridge.Decision
	if !strings.HasPrefix(r.Session, "sc-cb-") || strings.ContainsAny(r.Session, "./\\") || r.Key == "" || r.User == "" || r.Agent == "" || r.Scope == "" || repository.DocumentActor(ctx) != bridgeActor(r.User) || !repository.DocumentAllowed(ctx, r.Scope, "read") {
		return empty, errors.New("invalid chat actor")
	}
	bound := &Session{Scope: r.Scope}
	if err := s.bindChatAgent(ctx, bound, r.Agent, ""); err != nil {
		return empty, err
	}
	s.mu.Lock()
	x := s.sessions()[r.Session]
	if x == nil {
		x = bound
		x.ID, x.Title, x.CreatedAt, x.Creator = r.Session, clip(r.Text, 40), s.now().UnixMilli(), bridgeActor(r.User)
		s.sessions()[x.ID] = x
	}
	if (x.Creator != r.User && x.Creator != bridgeActor(r.User)) || x.AgentRef != r.Agent || x.Scope != r.Scope {
		s.mu.Unlock()
		return empty, errors.New("inconsistent chat ownership")
	}
	if x.turning {
		s.mu.Unlock()
		return empty, chatbridge.ErrTurnBusy
	}
	delivery := &deliveryTurn{key: r.Key, readOnly: r.ReadRetry}
	for _, e := range x.Events {
		if e.Data["bridgeRequest"] != r.Key {
			continue
		}
		switch e.Data["bridgePhase"] {
		case "input":
			delivery.resuming = true
		case "done", "proposal":
			d := chatbridge.Decision{Action: "answer", Answer: strings.TrimSpace(chatEventText(e.Data["content"]))}
			if e.Data["bridgePhase"] == "proposal" {
				d.Action = StringOf(e.Data["bridgeAction"])
				d.Risk = "review"
				d.Reason = StringOf(e.Data["bridgeReason"])
			}
			s.mu.Unlock()
			return d, nil
		}
	}
	if waitingForAnswer(x) {
		s.mu.Unlock()
		return empty, errors.New("pending console question")
	}
	x.Creator, x.Agent, x.Knowledge, x.AgentProvider = bridgeActor(r.User), bound.Agent, bound.Knowledge, bound.AgentProvider
	ctx, cancel := context.WithCancel(ctx)
	x.turning, x.turnCancel = true, &turnCanceler{cancel: cancel}
	s.mu.Unlock()
	defer cancel()
	defer s.endTurn(x)

	// The composer accepts a request for context and caller visibility only.
	// No network call, authentication headers or synthetic privileged session.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/sessions/"+x.ID+"/messages", nil)
	if err != nil {
		return empty, err
	}
	w := &queuedResponse{header: make(http.Header)}
	t := &messageTurn{sess: x, text: r.Text, requestID: r.Key, delivery: delivery}
	if !s.prepareComposer(w, req, t, TurnOptions{}) {
		return empty, errors.New("chat references unavailable")
	}
	mode, policy, err := s.resolveChat(ctx, x.Scope, t.scheme)
	if err != nil {
		return empty, err
	}
	t.policy = policy
	t.mode, t.decision = s.routeMessage(ctx, mode, t.text)
	s.replyTurn(w, req, t)
	if w.code != http.StatusOK || delivery.result.Action == "" {
		return empty, fmt.Errorf("chat turn failed (%d)", w.code)
	}
	return delivery.result, nil
}

type deliveryTurn struct {
	key                string
	resuming, readOnly bool
	result             chatbridge.Decision
}

type toolPolicyKey struct{}
type turnToolPolicy struct {
	denied   []string
	delivery *deliveryTurn
}

func (p turnToolPolicy) filter(tools []string) []string {
	return slices.DeleteFunc(slices.Clone(tools), func(name string) bool {
		if slices.Contains(p.denied, name) {
			return true
		}
		if p.delivery == nil {
			return false
		}
		// An unattended delivery must never run a host command, issue an
		// arbitrary HTTP request or write a file before approval.
		switch name {
		case ToolContextFind, "system.read", "repository.history", "run.read", "event.read", "log.read", "provider.read", "secret.status", "ops.read", ToolFileRead, ToolPresentCard:
			return false
		case ToolTaskSubmit, ToolWorkflowRun, ToolWebSearch:
			return p.delivery.readOnly
		}
		return true
	})
}

// The reviewed request is always the original message. Model-supplied text
// and parameters do not replace it or choose the approving user.
func (d *deliveryTurn) propose(call chatToolCallRequest, intent *turnIntent) (string, error) {
	if d.readOnly {
		return "", errUnexecutedCall
	}
	var args struct{ Workflow, Text string }
	if json.Unmarshal([]byte(call.Arguments), &args) != nil {
		return "", errUnexecutedCall
	}
	action := "task"
	if call.Name == ToolWorkflowRun {
		switch "Workflow/global/" + args.Workflow {
		case BugReportWorkflow:
			action = "bug"
		case SimpleTaskWorkflow:
		default:
			if intent == nil || !workflowToken.MatchString(args.Workflow) {
				return "", errUnexecutedCall
			}
			intent.workflow = args.Workflow
			return "请打开会话核对工作流 " + args.Workflow + " 并确认运行。当前尚未执行。", nil
		}
	} else if strings.TrimSpace(args.Text) == "" || len(args.Text) > 12<<10 {
		return "", errUnexecutedCall
	}
	d.result = chatbridge.Decision{Action: action, Risk: "review", Reason: "工作流可以产生外部变更，需核对本次请求。"}
	return "已生成待审核的申请，尚未执行。", nil
}

func (d *deliveryTurn) answer(reply string, ask *chatAsk) string {
	if len(ask.Questions) > 0 {
		var lines []string
		for _, q := range ask.Questions {
			lines = append(lines, q.Question)
			if q.Detail != "" {
				lines = append(lines, q.Detail)
			}
			for _, opt := range q.Options {
				lines = append(lines, "• "+opt.Label)
			}
		}
		reply = strings.Join(lines, "\n")
		*ask = chatAsk{}
	}
	reply = workflow.RedactSecrets(strings.TrimSpace(reply))
	if d.result.Action == "" {
		d.result = chatbridge.Decision{Action: "answer", Answer: reply}
	}
	return reply
}

func bridgeActor(user string) string {
	return "user/global/" + strings.TrimPrefix(user, "user/global/")
}

// BridgeRecord is idempotent across a crash between saving the transcript
// and committing the outbound notification. Creator limits console visibility.
func (s *Service) BridgeRecord(r chatbridge.Request, phase, text string) error {
	if !strings.HasPrefix(r.Session, "sc-cb-") || strings.ContainsAny(r.Session, "./\\") || r.User == "" {
		return errors.New("invalid chat session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.sessions()[r.Session]
	if x == nil {
		x = &Session{ID: r.Session, Title: clip(r.Text, 40), Creator: bridgeActor(r.User), AgentRef: r.Agent, Agent: r.Agent[strings.LastIndex(r.Agent, "/")+1:], Scope: r.Scope, CreatedAt: s.now().UnixMilli()}
	}
	if (x.Creator != r.User && x.Creator != bridgeActor(r.User)) || x.AgentRef != r.Agent || x.Scope != r.Scope {
		return errors.New("inconsistent chat ownership")
	}
	x.Creator = bridgeActor(r.User)
	hasUser := false
	for _, e := range x.Events {
		if e.Data["bridgeRequest"] == r.Key {
			if e.Data["bridgePhase"] == phase {
				return nil
			}
			if e.Type == schemelib.ChatEventTypeUserMessage {
				hasUser = true
			}
		}
	}
	old, seq, updated := x.Events, x.Seq, x.UpdatedAt
	appendText := func(typ, stage, body string) {
		data := map[string]any{"bridgeRequest": r.Key, "bridgePhase": stage, "content": []map[string]string{{"type": "text", "text": body}}}
		if stage == "input" {
			data["source"] = map[string]string{"kind": "user"}
		} else {
			if r.Event != "" {
				data["eventId"] = r.Event
			}
			if r.Run > 0 {
				data["run"] = r.Run
			}
			if r.DecisionID != "" {
				data["approver"] = r.Approver
			}
		}
		s.appendEvent(x, typ, data)
	}
	if !hasUser {
		appendText(schemelib.ChatEventTypeUserMessage, "input", r.Text)
	}
	typ := schemelib.ChatEventTypeAssistantMessage
	if r.Action == "task" || r.Action == "bug" {
		typ = schemelib.ChatEventTypeAssistantTask
	}
	appendText(typ, phase, text)
	if err := s.persist(x); err != nil {
		x.Events, x.Seq, x.UpdatedAt = old, seq, updated
		return fmt.Errorf("save chat transcript: %w", err)
	}
	s.sessions()[x.ID] = x
	return nil
}
