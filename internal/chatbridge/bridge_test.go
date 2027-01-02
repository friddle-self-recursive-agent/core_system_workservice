package chatbridge

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fixture struct {
	b             *ChatBridge
	now           time.Time
	plans, starts int
	decision      Decision
	result        Result
	sent          []Delivery
	history       []string
	revoked       bool
	owner         string
	call          bool
	path          string
	t             *testing.T
}

func setup(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, now: time.Unix(1000, 0), decision: Decision{Action: "task", Risk: "low"}, owner: "boss", call: true, path: filepath.Join(t.TempDir(), "queue.db")}
	f.open()
	t.Cleanup(func() { f.b.Close() })
	return f
}
func (f *fixture) open() {
	b, err := Open(f.path, Config{"test", "Agent/global/help", "global", "boss@example.test", true, time.Minute}, Hooks{
		Identity: func(_ context.Context, id, email, action string) (Identity, error) {
			if email != "" {
				id = f.owner
			}
			if id == "unknown" {
				return Identity{}, nil
			}
			return Identity{ID: id, User: "u-" + id, Read: !f.revoked, Call: f.call || id == "boss", Approve: id == "boss"}, nil
		},
		Turn: func(_ context.Context, r Request) (Decision, error) { f.plans++; return f.decision, nil },
		Dispatch: func(_ context.Context, r Request) (Result, error) {
			f.starts++
			return Result{Event: "ev", Run: 11}, nil
		},
		Lookup: func(r Request) Result { return f.result },
		Send:   func(_ context.Context, d Delivery) error { f.sent = append(f.sent, d); return nil },
		Record: func(r Request, p, s string) error { f.history = append(f.history, p+" "+s); return nil },
	})
	if err != nil {
		f.t.Fatal(err)
	}
	b.now = func() time.Time { return f.now }
	f.b = b
}
func (f *fixture) drain() {
	for i := 0; i < 50; i++ {
		a, e := f.b.step(f.t.Context())
		if e != nil {
			f.t.Fatal(e)
		}
		b, e := f.b.deliver(f.t.Context())
		if e != nil {
			f.t.Fatal(e)
		}
		if !a && !b {
			return
		}
	}
	f.t.Fatal("queue did not quiesce")
}
func (f *fixture) message(id, user, text string, group bool) Request {
	if err := f.b.Accept(Message{ID: id, Sender: user, Chat: "chat", Text: text, Group: group}); err != nil {
		f.t.Fatal(err)
	}
	f.drain()
	r, _, err := f.b.fetch("cb-" + key("test", id))
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}
func TestChatBridgeApprovalBoundToSenderAndRequest(t *testing.T) {
	f := setup(t)
	f.call = false
	r := f.message("1", "a", "sensitive text", true)
	if f.starts != 0 || r.OwnerID != "boss" || len(f.sent) != 3 || f.sent[2].OpenID != "boss" || !strings.Contains(f.sent[2].Text, r.Key) {
		t.Fatalf("wrong approval flow %+v", f.sent)
	}
	if f.sent[0].Request != r.Key || f.sent[0].Approval || f.sent[1].Session != "" || f.sent[1].Request != "" || !f.sent[2].Approval || f.sent[2].Session != r.Session {
		t.Fatal("unsafe card routing")
	}
	f.message("2", "x", "/approve "+r.Key, false)
	f.message("3", "boss", "/approve "+r.Key, true)
	if f.starts != 0 {
		t.Fatal("wrong approver accepted")
	}
	f.b.Close()
	f.open()
	f.message("4", "boss", "/approve "+r.Key, false)
	f.message("5", "boss", "/approve "+r.Key, false)
	if f.starts != 1 || f.plans != 1 {
		t.Fatal(f.starts, f.plans)
	}
	f.result = Result{Event: "other", Run: 11, Final: true, Text: "foreign report"}
	f.now = f.now.Add(10 * time.Second)
	f.drain()
	f.result = Result{Event: "ev", Run: 11, Final: true, Text: "private result"}
	f.now = f.now.Add(10 * time.Second)
	f.drain()
	got := false
	for _, d := range f.sent {
		if strings.Contains(d.Text, "foreign report") {
			t.Fatal("wrong result")
		}
		if d.ReplyTo != "" && strings.Contains(d.Text, "sensitive text") {
			t.Fatal("group disclosure")
		}
		if strings.Contains(d.Text, "private result") {
			if d.OpenID != "a" || d.ReplyTo != "" {
				t.Fatal("private result disclosed")
			}
			got = true
		}
	}
	if !got || !strings.Contains(f.history[len(f.history)-1], "private result") {
		t.Fatal(f.history)
	}
}
func TestChatBridgeFailClosed(t *testing.T) {
	for _, what := range []string{"reject", "timeout", "permission revoked", "owner changed", "unbound", "self", "agent denied", "bad output"} {
		t.Run(what, func(t *testing.T) {
			f := setup(t)
			f.decision = Decision{Action: "bug", Risk: "low"}
			sender := "a"
			switch what {
			case "self":
				sender = "boss"
			case "unbound":
				sender = "unknown"
			case "agent denied":
				f.decision = Decision{Action: "deny", Reason: "outside scope"}
			case "bad output":
				f.decision = Decision{Action: "run-shell"}
			}
			r := f.message("1", sender, "/bug example", false)
			switch what {
			case "reject":
				f.message("2", "boss", "/reject "+r.Key+" already resolved", false)
			case "timeout":
				f.now = f.now.Add(time.Minute)
				f.drain()
			case "permission revoked":
				f.revoked = true
			case "owner changed":
				f.owner = "replacement"
			}
			f.message("3", "boss", "/approve "+r.Key, false)
			if f.starts != 0 {
				t.Fatal("unauthorized dispatch")
			}
			x, p, _ := f.b.fetch(r.Key)
			if what == "reject" && !strings.Contains(x.Reason, "already resolved") {
				t.Fatal(x.Reason)
			}
			if what == "timeout" && p != "stopped" {
				t.Fatal(p)
			}
			if what == "unbound" && f.plans > 0 {
				t.Fatal("unbound caller reached model")
			}
		})
	}
}
func TestChatBridgeIdempotenceAndRecovery(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if err := f.b.Accept(Message{ID: "same", Chat: "chat", Sender: "a", Text: "/task check"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	f.drain()
	f.b.Close()
	f.open()
	f.message("same", "a", "/task check", false)
	if f.plans != 1 || f.starts != 1 {
		t.Fatal(f.plans, f.starts)
	}
	r := f.message("second", "a", "/task check", false)
	if f.starts != 2 {
		t.Fatal("different messages erroneously merged")
	}
	r.Event = ""
	r.Run = 0
	if err := f.b.save(r, "dispatching", f.now.Unix(), nil, false); err != nil {
		t.Fatal(err)
	}
	f.b.Close()
	f.open()
	f.drain()
	if f.starts != 2 {
		t.Fatal("uncertain task replayed")
	}
}
func TestChatBridgeConsultAndRetry(t *testing.T) {
	f := setup(t)
	f.decision = Decision{Action: "answer", Answer: "explanation"}
	var key string
	send := f.b.h.Send
	f.b.h.Send = func(_ context.Context, d Delivery) error { key = d.Key; return errors.New("offline") }
	if err := f.b.Accept(Message{ID: "q", Chat: "chat", Sender: "a", Text: "how?"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.deliver(t.Context()); err == nil {
		t.Fatal("offline not reported")
	}
	f.b.h.Send = send
	f.now = f.now.Add(3 * time.Second)
	f.drain()
	if len(f.sent) != 1 || f.sent[0].Key != key || f.sent[0].Text != "explanation" || f.starts != 0 || f.plans != 1 {
		t.Fatal(f.sent)
	}
}

func TestRehearsalRequiresRealApprovalAndIsPrivate(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	for i := 0; i < 2; i++ {
		if err := f.b.Rehearse(ctx, "first", "member@example.test", "查看项目提交"); err != nil {
			t.Fatal(err)
		}
		f.drain()
	}
	if f.starts != 0 || f.plans != 0 || len(f.sent) != 1 || f.sent[0].OpenID != "boss" || !strings.Contains(f.sent[0].Text, "演练") {
		t.Fatal(f.starts, f.plans, f.sent)
	}
	if err := f.b.Accept(Message{ID: "x", Sender: "rehearsal:member@example.test", Chat: "c", Text: "hi"}); err == nil {
		t.Fatal("accepted forged rehearsal")
	}
	k := "cb-" + key("test", "rehearsal", "first")
	f.b.Close()
	f.open()
	f.message("approval", "boss", "/approve "+k, false)
	f.result = Result{Event: "ev", Run: 11, Text: "ok", Final: true}
	f.now = f.now.Add(10 * time.Second)
	f.drain()
	if f.starts != 1 || len(f.sent) != 4 {
		t.Fatal(f.starts, f.sent)
	}
	for _, d := range f.sent {
		if d.OpenID != "boss" || d.ReplyTo != "" {
			t.Fatal("rehearsal leaked")
		}
	}
}

func TestRetryPrivate(t *testing.T) {
	f := setup(t)
	f.decision = Decision{Action: "answer", Answer: "resolved"}
	r := f.message("1", "a", "keep the  original text", false)
	for range 2 {
		if err := f.b.RetryPrivate(r.Key, "try"); err != nil {
			t.Fatal(err)
		}
		f.drain()
	}
	if len(f.sent) != 2 || f.sent[1].OpenID != "a" || f.sent[1].Session != r.Session || !strings.Contains(f.sent[1].Text, "只读复测") {
		t.Fatal(f.sent)
	}
	retry, _, err := f.b.fetch(f.sent[1].Request)
	if err != nil || !retry.ReadRetry || retry.Message != r.Message || retry.User != r.User || f.b.RetryPrivate(retry.Key, "again") == nil {
		t.Fatal(err)
	}
	f.decision = Decision{Action: "task", Risk: "low"}
	if err = f.b.RetryPrivate(r.Key, "new"); err != nil {
		t.Fatal(err)
	}
	f.drain()
	if f.starts != 0 || f.sent[2].Phase != "stopped" {
		t.Fatal(f.sent)
	}
}
