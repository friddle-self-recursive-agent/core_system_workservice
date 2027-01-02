package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/feishu"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/chatbridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/coredbridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type talkConfig = schemelib.FeishuChatBridgeSpec

func readTalkConfig(path string) (talkConfig, error) {
	var c talkConfig
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if !json.Valid(data) || dec.Decode(&c) != nil {
		return c, errors.New("invalid ChatBridge JSON")
	}
	if c.ConsoleUrl != "" {
		if err := feishu.ValidateConsoleURL(c.ConsoleUrl); err != nil {
			return c, err
		}
	}
	if c.ApprovalMinutes == 0 {
		c.ApprovalMinutes = 30
	}
	kind, scope, _, err := sessionpolicy.Split(c.AgentRef)
	if err != nil || kind != schemelib.KindAgent || scope != "global" && scope != c.Scope || c.Scope == "" || c.TenantKey == "" || !strings.Contains(c.OwnerEmail, "@") || c.ApprovalMinutes < 1 || c.ApprovalMinutes > 1440 || len(c.GroupChats) > 0 && c.BotOpenId == "" {
		return c, errors.New("check the ChatBridge agent, scope, tenant, group bot, owner and TTL")
	}
	seen := map[string]bool{}
	for i, addr := range c.DirectoryEmails {
		addr = strings.ToLower(strings.TrimSpace(addr))
		if !strings.Contains(addr, "@") || seen[addr] || len(c.DirectoryEmails) > 50 {
			return c, errors.New("invalid ChatBridge directory list")
		}
		c.DirectoryEmails[i] = addr
		seen[addr] = true
	}
	if c.RehearsalId != "" || c.RehearsalEmail != "" || c.RehearsalTask != "" {
		if c.RehearsalId == "" || !seen[c.RehearsalEmail] || strings.EqualFold(c.OwnerEmail, c.RehearsalEmail) || strings.TrimSpace(c.RehearsalTask) == "" || len(c.RehearsalTask) > 8000 {
			return c, errors.New("incomplete ChatBridge rehearsal")
		}
	}
	return c, nil
}

func talkIdentity(users sessionchat.ObjectLister, perm *permission.System, scope string, directory ...func(context.Context) (map[string]string, error)) func(context.Context, string, string, string) (chatbridge.Identity, error) {
	return func(ctx context.Context, id, email, action string) (chatbridge.Identity, error) {
		var none, match chatbridge.Identity
		if (id == "") == (email == "") || perm == nil || users == nil {
			return none, errors.New("invalid identity lookup")
		}
		all, err := users.List(ctx, schemelib.KindUser, "global")
		if err != nil {
			return none, err
		}
		bindings := map[string]string{}
		if len(directory) > 0 {
			bindings, err = directory[0](ctx)
			if err != nil {
				return none, err
			}
		}
		seen := map[string]int{}
		matches := 0
		for _, obj := range all {
			if obj == nil || obj.Scope != "global" {
				continue
			}
			var doc userDecl
			if err := yaml.Unmarshal(obj.Content, &doc); err != nil {
				return none, errors.New("invalid user binding")
			}
			u := doc.Spec
			open := strings.TrimSpace(u.FeishuAccountID)
			if u.FeishuAccountType != "" && u.FeishuAccountType != "open_id" {
				open = ""
			}
			addr := strings.ToLower(strings.TrimSpace(u.Contact.Email))
			if addr != "" && id == "rehearsal:"+addr {
				// A rehearsal uses the actual roles of an existing user, never a synthetic grant.
				open = id
			} else if mapped := bindings[addr]; mapped != "" {
				if u.FeishuAccountType != "" && u.FeishuAccountType != "open_id" || open != "" && open != mapped {
					return none, errors.New("conflicting ChatBridge binding")
				}
				open = mapped
			}
			if open != "" {
				seen[open]++
			}
			if id != "" && open != id || email != "" && !strings.EqualFold(strings.TrimSpace(u.Contact.Email), email) {
				continue
			}
			matches++
			if open == "" || u.FeishuNotify != nil && !*u.FeishuNotify {
				continue
			}
			sub := permission.Subject{User: obj.Name, Roles: u.Roles, Groups: u.Groups, Source: "feishu"}
			allows := func(domain, verb string) bool { return perm.Check(sub, domain, verb, permission.ByRole) == nil }
			match = chatbridge.Identity{ID: open, User: obj.Name, Read: allows(scope, "read"),
				Bind: func(ctx context.Context) context.Context {
					return repository.WithDocumentAccess(apiserver.WithChatSubject(ctx, sub), "user/global/"+sub.User, allows)
				}}
			target := map[string]string{"task": sessionchat.SimpleTaskWorkflow, "bug": sessionchat.BugReportWorkflow}[action]
			match.Call = match.Read && target != "" && allows(target, "call")
			match.Approve = match.Call && allows(target, "approve")
		}
		if matches != 1 || seen[match.ID] != 1 {
			return none, nil
		}
		return match, nil
	}
}

func talkTaskText(r chatbridge.Request) string {
	prefix := ""
	if r.Rehearsal {
		prefix = "【已审批演练 · " + r.User + "】"
	}
	return prefix + strings.TrimSpace(r.Text) + "\n\n[ChatBridge " + r.Key + "]"
}

// A BugReport event can have multiple subscribers, including a developer
// workflow. Use one explicit, installed destination for this narrow approval.
func (b *chatTaskBridge) talkDispatch(ctx context.Context, r chatbridge.Request) (chatbridge.Result, error) {
	var out chatbridge.Result
	if b == nil || b.sch == nil || b.runs == nil || b.repo == nil {
		return out, errors.New("task services unavailable")
	}
	if r.Action == "task" {
		if !b.sch.WorkflowInstalled("simple-task", false) {
			return out, chatbridge.ErrWorkflowDisabled
		}
		rec, err := b.SubmitChatTask(ctx, r.Session, talkTaskText(r))
		if err != nil {
			return out, err
		}
		return chatbridge.Result{Event: rec.EventID, Run: rec.Run}, nil
	}
	const name = "cored-bug-report"
	if !b.sch.WorkflowInstalled(name, false) {
		return out, chatbridge.ErrWorkflowDisabled
	}
	if r.Action != "bug" || r.DecisionID == "" || b.sch.WorkflowAliases()[name] != "" {
		return out, errors.New("bug route is unavailable")
	}
	if _, err := b.repo.Get(ctx, schemelib.KindNodeExecuteOps, "global", name); err != nil {
		return out, chatbridge.ErrWorkflowDisabled
	}
	if _, err := b.sch.LookupEventType(schemelib.EventTypeBugReport); err != nil {
		return out, err
	}
	allowed := false
	for _, rule := range b.sch.DispatchRules() {
		if rule.On == schemelib.EventTypeBugReport && rule.For == "any" && rule.Dispatch == "workflows/"+name {
			allowed = true
		}
	}
	if !allowed {
		return out, errors.New("missing explicit bug route")
	}
	now := time.Now().UTC()
	rec := workflow.TriggerRecord{Type: schemelib.EventTypeBugReport, Source: "agent", EventID: r.Key, DedupKey: "bug:" + r.Key,
		Scope: "global", Involved: sessionchat.ChatTaskInvolved(r.Session), Level: "error", At: now, ReceivedAt: now,
		Route: "workflows/" + name, For: "any", Note: workflow.RedactSecrets(r.Text)}
	result := b.runs.StartRunOutcome(rec, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: name})
	if !result.Accepted && (result.Reason == workflow.StartReasonDisabled || result.Reason == "workflow-not-installed") {
		return out, chatbridge.ErrWorkflowDisabled
	}
	if !result.Accepted {
		return out, fmt.Errorf("bug workflow declined: %s", result.Reason)
	}
	return chatbridge.Result{Event: r.Key, Run: result.RunID}, nil
}

func (b *chatTaskBridge) talkResult(r chatbridge.Request) chatbridge.Result {
	involved := sessionchat.ChatTaskInvolved(r.Session)
	kind, name, key := sessionchat.ChatTaskEventType, "simple-task", sessionchat.ChatTaskDedupKey(r.Session, talkTaskText(r))
	if r.Action == "bug" {
		kind, name, key = schemelib.EventTypeBugReport, "cored-bug-report", "bug:"+r.Key
	}
	run, ok := b.runs.BridgeReceipt(involved, kind, name, key, r.Event, r.Run)
	if !ok {
		return chatbridge.Result{}
	}
	out := chatbridge.Result{Run: run.Run, Event: run.EventID}
	status := map[string]string{"converged": "已完成", "done": "已完成", "success": "已完成", "ok": "已完成", "failed": "执行失败", "error": "执行失败", "canceled": "已取消", "cancelled": "已取消"}[run.Status]
	if status == "" {
		return out
	}
	out.Final = true
	out.Text = fmt.Sprintf("运行 #%d · %s · %s", run.Run, name, status)
	if run.Summary != "" && !chatReportSensitive.MatchString(run.Summary) {
		out.Text += "\n" + workflow.RedactSecrets(run.Summary)
	} else {
		out.Text += "\n没有可安全转发的报告摘要，请在 cored 查看该运行的详情。"
	}
	return out
}

func (boot *coredStartup) startFeishuTalk(ctx context.Context) error {
	path := strings.TrimSpace(os.Getenv("CORE_SYSTEM_FEISHU_CHATBRIDGE"))
	if path == "" {
		return nil
	}
	cfg, err := readTalkConfig(path)
	if err != nil {
		return err
	}
	chat := boot.http.chatSvc
	if chat == nil || chat.Dir == "" || boot.apply.permSys == nil || boot.stores.repo == nil {
		return errors.New("ChatBridge requires persistent Chat, RBAC and object storage")
	}
	tasks, ok := chat.ChatTasks.(*chatTaskBridge)
	if !ok || tasks == nil || tasks.runs == nil || tasks.pub == nil {
		return errors.New("ChatBridge requires ChatTaskSubmitted and workflow runtime")
	}
	var stream *feishu.Talk
	if dir := os.Getenv("CORE_SYSTEM_FEISHU_CHATBRIDGE_CREDENTIALS"); dir != "" {
		stream, err = feishu.OpenTalkFiles(dir, cfg.TenantKey, cfg.BotOpenId)
	} else {
		driver, _ := connectors.LookupOpsConnector(feishu.TypeName)
		conn, ok := driver.(*feishu.Connector)
		if !ok {
			return errors.New("Feishu connector unavailable")
		}
		stream, err = conn.OpenTalk(cfg.TenantKey, cfg.BotOpenId)
	}
	if err != nil {
		return err
	}
	ns := "feishu/" + stream.AppID() + "/" + cfg.TenantKey
	dir := filepath.Join(chat.Dir, "chatbridge")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	database := filepath.Join(dir, fmt.Sprintf("%x.sqlite", sha256.Sum256([]byte(ns))))
	hooks := chatbridge.Hooks{Identity: talkIdentity(boot.stores.repo, boot.apply.permSys, cfg.Scope, func(ctx context.Context) (map[string]string, error) {
		return stream.Directory(ctx, cfg.DirectoryEmails)
	}), Turn: chat.AgentTurn,
		Record: chat.BridgeRecord, Dispatch: tasks.talkDispatch, Lookup: tasks.talkResult,
		Send: func(ctx context.Context, d chatbridge.Delivery) error {
			if cfg.ConsoleUrl != "" && d.OpenID != "" && d.ReplyTo == "" && d.Request != "" {
				return stream.SendCard(ctx, d.OpenID, d.Key, cfg.ConsoleUrl, feishu.StatusCard{
					Phase: d.Phase, Request: d.Request, Session: d.Session, Action: d.Action, Applicant: d.Applicant, Reason: d.Reason, Task: d.Task, Text: d.Text,
					Run: d.Run, Expires: d.Expires, Approval: d.Approval, Rehearsal: d.Rehearsal,
				})
			}
			return stream.Send(ctx, d.OpenID, d.ReplyTo, d.Text, d.Key)
		}}
	bridge, err := chatbridge.Open(database, chatbridge.Config{Namespace: ns, Scope: cfg.Scope, Agent: cfg.AgentRef, Owner: cfg.OwnerEmail,
		AutoTasks: cfg.AutoTasks, TTL: time.Duration(cfg.ApprovalMinutes) * time.Minute}, hooks)
	if err != nil {
		return err
	}
	if file := os.Getenv("CORE_SYSTEM_CHAT_RETRY"); file != "" {
		data, e := os.ReadFile(file)
		var retry schemelib.ChatDeliveryRetrySpec
		if !errors.Is(e, os.ErrNotExist) && (e != nil || json.Unmarshal(data, &retry) != nil || bridge.RetryPrivate(retry.Request, retry.Attempt) != nil) {
			log.Print("ChatBridge: private retry unavailable")
		}
	}
	if err = boot.startProjectPush(ctx, cfg, stream, bridge); err != nil {
		bridge.Close()
		return err
	}
	groups := map[string]bool{}
	for _, id := range cfg.GroupChats {
		groups[id] = true
	}
	if cfg.RehearsalId != "" {
		go func() {
			for ctx.Err() == nil {
				if err := bridge.Rehearse(ctx, cfg.RehearsalId, cfg.RehearsalEmail, workflow.RedactSecrets(cfg.RehearsalTask)); err == nil {
					log.Print("ChatBridge: rehearsal registered")
					return
				}
				log.Print("ChatBridge: rehearsal waiting for verified identities and approval permissions")
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Minute):
				}
			}
		}()
	}
	go func() {
		if err := coredbridge.Serve(ctx, bridge); err != nil {
			log.Print(err)
		}
	}()
	go stream.Listen(ctx, func(m feishu.Incoming) error {
		if m.Group && !groups[m.ChatID] {
			return nil
		}
		if !strings.HasPrefix(m.OpenID, "ou_") {
			return nil
		}
		log.Print("ChatBridge: incoming Feishu text")
		return bridge.Accept(chatbridge.Message{ID: m.MessageID, Sender: m.OpenID, Chat: m.ChatID, Thread: m.Thread, Group: m.Group, Text: workflow.RedactSecrets(m.Text)})
	})
	log.Print("ChatBridge: Feishu listener started")
	return nil
}
