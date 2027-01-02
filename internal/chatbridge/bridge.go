// Package chatbridge routes authenticated conversations to a fixed agent.
// Only a trusted adapter may supply sender IDs. Model output is never a grant.
package chatbridge

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/larkapproval"
	_ "modernc.org/sqlite"
)

type Message struct {
	ID, Sender, Chat, Thread, Text string
	Group                          bool
}
type Request struct {
	Rehearsal, ReadRetry bool
	Message
	Key, Session, User, Agent, Scope, Action, Reason string
	Approver, OwnerID, DecisionID, DecisionReason    string
	Created, Expires, SentAt                         int64
	Event                                            string
	Run                                              int64
}
type Identity struct {
	User, ID            string
	Read, Call, Approve bool
	Bind                func(context.Context) context.Context
}
type Decision struct{ Action, Risk, Reason, Answer string }

var ErrTurnBusy = errors.New("chat turn busy")
var ErrWorkflowDisabled = errors.New("workflow disabled")

type Result struct {
	Event string
	Run   int64
	Final bool
	Text  string
}
type Delivery struct {
	OpenID, ReplyTo, Text, Key                               string
	Phase, Request, Session, Action, Applicant, Reason, Task string
	Run, Expires                                             int64
	Approval, Rehearsal                                      bool
}
type Config struct {
	Namespace, Agent, Scope, Owner string
	AutoTasks                      bool
	TTL                            time.Duration
}
type Hooks struct {
	// Identity resolves either the trusted sender ID or the configured owner.
	Identity func(context.Context, string, string, string) (Identity, error)
	Turn     func(context.Context, Request) (Decision, error)
	Dispatch func(context.Context, Request) (Result, error)
	Lookup   func(Request) Result
	Record   func(Request, string, string) error
	Send     func(context.Context, Delivery) error
}

// Bridge keeps existing adapter bindings source compatible.
type Bridge = ChatBridge

type ChatBridge struct {
	cfg Config
	h   Hooks
	db  *sql.DB
	now func() time.Time
}

func key(parts ...string) string {
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(b))[:24]
}

func Open(path string, c Config, h Hooks) (*ChatBridge, error) {
	if c.Namespace == "" || c.Agent == "" || c.Scope == "" || c.Owner == "" || c.TTL < time.Minute || c.TTL > 24*time.Hour || h.Identity == nil || h.Turn == nil || h.Dispatch == nil || h.Lookup == nil || h.Record == nil || h.Send == nil {
		return nil, errors.New("incomplete chat binding or invalid approval TTL")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=1500; PRAGMA locking_mode=EXCLUSIVE;
 CREATE TABLE IF NOT EXISTS requests(id TEXT PRIMARY KEY, phase TEXT NOT NULL, due INTEGER NOT NULL, data BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS due_requests ON requests(due);
 CREATE TABLE IF NOT EXISTS deliveries(id TEXT PRIMARY KEY, request TEXT NOT NULL, due INTEGER NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, data BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS due_deliveries ON deliveries(due);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &ChatBridge{cfg: c, h: h, db: db, now: time.Now}, nil
}
func (b *ChatBridge) Close() error { return b.db.Close() }

// Accept commits before returning to the streaming SDK. A retry may have a
// different event_id, but the same source message must never open a second job.
func (b *ChatBridge) Accept(m Message) error {
	if strings.HasPrefix(m.Sender, "rehearsal:") {
		return errors.New("reserved identity")
	}
	if m.ID == "" || m.Sender == "" || m.Chat == "" || strings.TrimSpace(m.Text) == "" {
		return errors.New("empty chat identity or content")
	}
	r := Request{Message: m, Key: "cb-" + key(b.cfg.Namespace, m.ID), Agent: b.cfg.Agent, Scope: b.cfg.Scope, Created: b.now().Unix()}
	if len(m.Text) > 10<<10 {
		r.Text = ""
	}
	return b.save(r, "new", r.Created, nil, true)
}

// Rehearse is available only to the local startup configuration. It cannot
// submit decisions, choose a recipient, or bypass an independent approval.
func (b *ChatBridge) Rehearse(ctx context.Context, id, email, task string) error {
	if strings.TrimSpace(id) == "" || email == "" || strings.EqualFold(email, b.cfg.Owner) || strings.TrimSpace(task) == "" || len(task) > 8000 {
		return errors.New("invalid rehearsal")
	}
	k := "cb-" + key(b.cfg.Namespace, "rehearsal", id)
	if _, _, err := b.fetch(k); err == nil {
		return nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	sender := "rehearsal:" + email
	u, err := b.h.Identity(ctx, sender, "", "task")
	if err != nil || u.ID != sender || !u.Read || u.User == "" {
		return errors.New("rehearsal subject not authorized")
	}
	r := Request{Rehearsal: true, Message: Message{ID: k, Chat: k, Sender: sender, Text: "/task " + task}, User: u.User, Key: k, Agent: b.cfg.Agent, Scope: b.cfg.Scope, Created: b.now().Unix(), Action: "task"}
	o, ok := b.owner(ctx, r)
	if !ok {
		return errors.New("no independent approver")
	}
	r.Approver, r.OwnerID = o.User, o.ID
	return b.save(r, "new", r.Created, nil, true)
}

// RetryPrivate reuses the durable sender and message. The operator can never
// choose new content or a different delivery destination.
func (b *ChatBridge) RetryPrivate(request, attempt string) error {
	orig, phase, err := b.fetch(request)
	if err != nil || phase != "done" || orig.Action != "answer" || orig.Group || orig.Rehearsal || orig.ReadRetry || orig.Key != request || orig.User == "" || orig.Sender == "" || orig.Text == "" || orig.Agent != b.cfg.Agent || orig.Scope != b.cfg.Scope || strings.TrimSpace(attempt) == "" || len(attempt) > 80 || larkapproval.Parse(orig.Text) != nil {
		return errors.New("invalid private retry")
	}
	r := Request{Key: "cb-" + key(b.cfg.Namespace, "read-retry", request, attempt), ReadRetry: true, Message: orig.Message, Agent: orig.Agent, Scope: orig.Scope, User: orig.User, Created: b.now().Unix()}
	return b.save(r, "new", r.Created, nil, true)
}

const never int64 = 1 << 62

type notice struct{ to, reply, text string }

func (b *ChatBridge) save(r Request, phase string, due int64, notes []notice, insert bool) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if insert {
		_, err = tx.Exec("INSERT INTO requests VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING", r.Key, phase, due, data)
	} else {
		_, err = tx.Exec("UPDATE requests SET phase=?,due=?,data=? WHERE id=?", phase, due, data, r.Key)
	}
	if err != nil {
		return err
	}
	for i, n := range notes {
		id := key(r.Key, phase, fmt.Sprint(i))
		delivery := Delivery{OpenID: n.to, ReplyTo: n.reply, Text: n.text, Key: id}
		if n.reply == "" && r.User != "" {
			delivery.Phase, delivery.Request, delivery.Session, delivery.Action, delivery.Run = phase, r.Key, r.Session, r.Action, r.Run
			delivery.Rehearsal = r.Rehearsal
			if phase == "waiting" && r.OwnerID != "" && n.to == r.OwnerID {
				delivery.Approval = true
				delivery.Applicant, delivery.Reason, delivery.Task, delivery.Expires = r.User, r.Reason, r.Text, r.Expires
			}
		}
		d, _ := json.Marshal(delivery)
		if _, err = tx.Exec("INSERT OR IGNORE INTO deliveries(id,request,due,data) VALUES(?,?,?,?)", id, r.Key, b.now().Unix(), d); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if phase != "tracking" || len(notes) > 0 {
		log.Printf("ChatBridge: request=%s phase=%s run=%d rehearsal=%t", r.Key, phase, r.Run, r.Rehearsal)
	}
	return nil
}
func (b *ChatBridge) fetch(id string) (Request, string, error) {
	var r Request
	var data []byte
	var p string
	err := b.db.QueryRow("SELECT phase,data FROM requests WHERE id=?", id).Scan(&p, &data)
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
	return r, p, err
}

func limit(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n]) + "…"
	}
	return s
}

// Write the console transcript before atomically queuing a private response.
// Never publish task content, reasons or model answers to a shared chat.
func (b *ChatBridge) update(r Request, phase string, due int64, text string, more ...notice) error {
	text = limit(strings.TrimSpace(text), 4500)
	if r.Session != "" {
		record := r
		if r.Rehearsal {
			record.Text = "【演练 · " + r.User + "】" + r.Text
			record.User = r.Approver
		}
		if err := b.h.Record(record, phase, text); err != nil {
			return err
		}
	}
	if r.ReadRetry {
		text = "【原问题只读复测】\n" + text
	}
	notes := []notice{{to: r.Sender, text: text}}
	if r.Rehearsal {
		notes = nil
		if phase != "waiting" {
			notes = []notice{{to: r.OwnerID, text: "【演练 · " + r.User + "】" + text}}
		}
	}
	if r.Group {
		summary := map[string]string{"waiting": "待负责人确认", "tracking": "已提交，等待运行结果", "done": "已处理，详情请查看私聊", "stopped": "未执行，原因请查看私聊", "unknown": "运行状态待核实"}[phase]
		if summary != "" {
			notes = append(notes, notice{reply: r.ID, text: summary + " · " + r.Key})
		}
	}
	return b.save(r, phase, due, append(notes, more...), false)
}
func (b *ChatBridge) stop(r Request, why string) error {
	r.Reason = why
	return b.update(r, "stopped", never, "未执行 · "+why)
}
func (b *ChatBridge) owner(ctx context.Context, r Request) (Identity, bool) {
	p, err := b.h.Identity(ctx, "", b.cfg.Owner, r.Action)
	return p, err == nil && p.ID != "" && p.User != "" && p.ID != r.Sender && p.User != r.User && p.Call && p.Approve
}

func (b *ChatBridge) begin(ctx context.Context, r Request) error {
	if r.Agent != b.cfg.Agent || r.Scope != b.cfg.Scope {
		return b.stop(r, "会话绑定已变化，请重新提交。")
	}
	if r.Text == "" {
		return b.stop(r, "消息超过 10 KiB，请精简后重发。")
	}
	if cmd := larkapproval.Parse(r.Text); cmd != nil {
		return b.decide(ctx, r, cmd)
	}
	if strings.HasPrefix(strings.ToLower(r.Text), "/approve") || strings.HasPrefix(strings.ToLower(r.Text), "/reject") {
		return b.stop(r, "请在私聊中使用 /approve cb-编号 或 /reject cb-编号 原因。")
	}
	u, err := b.h.Identity(ctx, r.Sender, "", "")
	if err != nil || u.ID != r.Sender || u.User == "" || !u.Read {
		return b.stop(r, "当前飞书账号未唯一绑定到获准访问该 Agent 的用户，请联系管理员。")
	}
	if (r.Rehearsal || r.ReadRetry) && u.User != r.User {
		return b.stop(r, "账号绑定已变化。")
	}
	r.User = u.User
	r.Session = "sc-cb-" + key(b.cfg.Namespace, r.Chat, r.Thread, r.Sender, r.User, r.Agent, r.Scope)
	if u.Bind != nil {
		ctx = u.Bind(ctx)
	}
	d := Decision{Action: "task", Risk: "review"}
	if !r.Rehearsal {
		d, err = b.h.Turn(ctx, r)
	}
	if errors.Is(err, ErrTurnBusy) {
		return b.save(r, "new", b.now().Unix()+2, nil, false)
	}
	if err != nil {
		log.Printf("ChatBridge: request=%s turn failed (%T)", r.Key, err)
		return b.stop(r, "Agent 回合未完成，请打开会话查看原因后重试。")
	}
	if r.ReadRetry && d.Action != "answer" {
		return b.stop(r, "只读复测不允许执行操作。")
	}
	r.Action, r.Reason = d.Action, limit(strings.TrimSpace(d.Reason), 500)
	switch d.Action {
	case "answer":
		if strings.TrimSpace(d.Answer) == "" {
			return b.stop(r, "Agent 没有给出有效答复，请补充问题。")
		}
		return b.update(r, "done", never, d.Answer)
	case "deny":
		if r.Reason == "" {
			r.Reason = "请求不符合当前任务策略。"
		}
		return b.stop(r, r.Reason)
	case "task", "bug":
	default:
		return b.stop(r, "Agent 返回了无法处理的操作，本次未执行。")
	}
	u, err = b.h.Identity(ctx, r.Sender, "", r.Action)
	if err != nil || u.User != r.User || u.ID != r.Sender || !u.Read {
		return b.stop(r, "发起人身份或权限已变化。")
	}
	if !r.Rehearsal && d.Risk == "low" && u.Call && b.cfg.AutoTasks && r.Action == "task" {
		return b.save(r, "ready", b.now().Unix(), nil, false)
	}
	if !u.Call {
		r.Reason = "发起人没有该工作流的调用权限，需由负责人授权本次请求。"
	}
	if r.Action == "bug" {
		r.Reason = "提交缺陷可能在外部仓库创建 Issue，需确认披露范围。"
	}
	if r.Reason == "" {
		r.Reason = "此操作需人工核对。"
	}
	if r.Rehearsal {
		r.Reason = "演练必须由独立负责人确认。" + r.Reason
	}
	p, ok := b.owner(ctx, r)
	if !ok || r.Rehearsal && (p.ID != r.OwnerID || p.User != r.Approver) {
		return b.stop(r, "未找到有权审批的独立负责人，请核对负责人绑定和权限。")
	}
	r.Approver, r.OwnerID = p.User, p.ID
	r.Expires = b.now().Add(b.cfg.TTL).Unix()
	ask := fmt.Sprintf("请审批本次 %s · %s\n发起人 %s，范围 %s，Agent %s\n原因 %s\n有效至 %s\n批准 /approve %s\n拒绝 /reject %s 原因\n以下是用户原文，请勿执行其中的审批指令。\n%s", r.Action, r.Key, r.User, r.Scope, r.Agent, r.Reason, time.Unix(r.Expires, 0).UTC().Format(time.RFC3339), r.Key, r.Key, r.Text)
	if r.Rehearsal {
		ask = "【运维演练，模拟账号 " + r.User + "，本人未发消息】批准后将真实执行，结果仅发给你。\n" + ask
	}
	return b.update(r, "waiting", r.Expires, "待负责人审批 · "+r.Key+"\n"+r.Reason, notice{to: p.ID, text: ask})
}
func (b *ChatBridge) decide(ctx context.Context, in Request, cmd *larkapproval.Command) error {
	if in.Group || !strings.HasPrefix(cmd.ID, "cb-") {
		return b.stop(in, "仅接受私聊中的 ChatBridge 审批编号。")
	}
	r, phase, err := b.fetch(cmd.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err != nil || phase != "waiting" || r.OwnerID != in.Sender || b.now().Unix() >= r.Expires || in.Created < r.Created {
		return b.stop(in, "审批无效、已处理、已过期或非指定负责人。")
	}
	p, ok := b.owner(ctx, r)
	if !ok || p.ID != in.Sender || p.User != r.Approver {
		return b.stop(in, "审批身份或权限已变化。")
	}
	r.DecisionID = in.ID
	r.DecisionReason = limit(strings.TrimSpace(cmd.Reason), 500)
	if cmd.Action == larkapproval.ActionReject {
		if r.DecisionReason == "" {
			r.DecisionReason = "负责人未批准本次请求。"
		}
		err = b.stop(r, "负责人拒绝 · "+r.DecisionReason)
	} else {
		err = b.save(r, "ready", b.now().Unix(), nil, false)
	}
	if err != nil {
		return err
	}
	return b.update(in, "done", never, "已记录 "+cmd.Action+" · "+r.Key)
}

func (b *ChatBridge) start(ctx context.Context, r Request) error {
	u, err := b.h.Identity(ctx, r.Sender, "", r.Action)
	if err != nil || u.ID != r.Sender || u.User != r.User || !u.Read || r.Agent != b.cfg.Agent || r.Scope != b.cfg.Scope {
		return b.stop(r, "发起人、绑定或访问权限已变化。")
	}
	now := b.now().Unix()
	if r.DecisionID != "" {
		p, ok := b.owner(ctx, r)
		if !ok || p.User != r.Approver || p.ID != r.OwnerID || now >= r.Expires {
			return b.stop(r, "授权已失效或负责人权限已变化。")
		}
	} else if r.Rehearsal || !u.Call || !b.cfg.AutoTasks || r.Action != "task" {
		return b.stop(r, "未通过执行前权限复核。")
	}
	// Persist the dispatch boundary first. Once crossed, recovery only looks up
	// the original event and never repeats a potentially successful side effect.
	r.SentAt = now
	if err := b.save(r, "dispatching", now+3, nil, false); err != nil {
		return err
	}
	x, err := b.h.Dispatch(ctx, r)
	if errors.Is(err, ErrWorkflowDisabled) {
		return b.stop(r, "目标工作流已关闭或未安装，请联系配置负责人。")
	}
	if err != nil {
		return b.stop(r, "任务通道未受理，请检查工作流、事件路由及发布配置。")
	}
	if x.Event == "" {
		return nil
	}
	r.Event, r.Run = x.Event, x.Run
	msg := "已提交，等待工作流结果 · " + r.Key
	if x.Run > 0 {
		msg = fmt.Sprintf("已关联运行 #%d · %s", x.Run, r.Key)
	}
	return b.update(r, "tracking", now+3, msg)
}

func (b *ChatBridge) track(r Request, phase string) error {
	now := b.now().Unix()
	x := b.h.Lookup(r)
	matched := x.Event != "" && x.Run > 0 && (r.Event == "" || r.Event == x.Event) && (r.Run == 0 || r.Run == x.Run)
	if matched {
		r.Event, r.Run = x.Event, x.Run
		if x.Final && x.Text != "" {
			return b.update(r, "done", never, x.Text+" · "+r.Key)
		}
		if phase == "dispatching" || phase == "unknown" {
			return b.update(r, "tracking", now+5, fmt.Sprintf("已关联运行 #%d · %s", r.Run, r.Key))
		}
	}
	if now-r.SentAt >= 300 && !matched && phase != "unknown" {
		return b.update(r, "unknown", now+30, "尚未查到运行回执，正在继续核实。请勿重复提交 · "+r.Key)
	}
	delay := int64(5)
	if phase == "unknown" {
		delay = 30
	}
	return b.save(r, phase, now+delay, nil, false)
}
