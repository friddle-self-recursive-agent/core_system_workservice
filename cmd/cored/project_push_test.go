package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/feishu"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/chatbridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"strings"
	"testing"
	"time"
)

type projectFixture struct {
	owners    []int
	head      string
	cards     []feishu.ProjectCard
	invisible bool
}

func (f *projectFixture) Verify(_ context.Context, id int, path string) error {
	if id != 4 || path != "test/demo" {
		return errors.New("unknown")
	}
	return nil
}
func (f *projectFixture) Head(context.Context, int) (string, string, error) {
	return "main", f.head, nil
}
func (f *projectFixture) DirectOwners(context.Context, int, int) ([]int, error) { return f.owners, nil }
func (f *projectFixture) Login(context.Context, int) (string, error)            { return "user", nil }
func (f *projectFixture) Directory(_ context.Context, emails []string) (map[string]string, error) {
	if f.invisible {
		return map[string]string{}, nil
	}
	return map[string]string{"member@example.test": "ou_member"}, nil
}
func (f *projectFixture) SendProject(_ context.Context, id, key, console, git string, c feishu.ProjectCard) error {
	if id != "ou_member" || !strings.HasPrefix(key, "pn-") {
		return errors.New("unexpected destination")
	}
	_, e := c.Render(console, git)
	if e == nil {
		f.cards = append(f.cards, c)
	}
	return e
}
func TestProjectPushPromptAndGit(t *testing.T) {
	ctx := t.Context()
	b, e := chatbridge.Open(":memory:", chatbridge.Config{Namespace: "fixture", Agent: "a", Scope: "global", Owner: "boss", TTL: time.Hour}, chatbridge.Hooks{
		Identity: func(context.Context, string, string, string) (chatbridge.Identity, error) { panic("no chat") },
		Turn:     func(context.Context, chatbridge.Request) (chatbridge.Decision, error) { panic("no plan") },
		Dispatch: func(context.Context, chatbridge.Request) (chatbridge.Result, error) { panic("no task") },
		Record:   func(chatbridge.Request, string, string) error { panic("no recording") },
		Lookup:   func(chatbridge.Request) chatbridge.Result { panic("no run") },
		Send:     func(context.Context, chatbridge.Delivery) error { panic("no reply") },
	})
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	if e = b.EnableProjects(); e != nil {
		t.Fatal(e)
	}
	repo := &w7OwnerFakeRepo{objs: []*repository.Object{
		{Kind: "SystemScheme", Scope: "demo", Name: "default", Content: []byte("spec: {source: {providerRef: Provider/global/git, projectId: 4, repository: test/demo}}")},
		{Kind: "User", Scope: "global", Name: "user", Content: []byte("spec: {syncedFrom: {connector: directory, entryUUID: unique}, contact: {email: member@example.test}}")},
		{Kind: "WorkScheme", Scope: "demo", Name: "build", Content: []byte("spec: {prompt: before}")},
		{Kind: "AgentWorkScheme", Scope: "global", Name: "default", Content: []byte("spec: {prompt: ignore}")},
	}}
	cfg := pushPolicy{ProviderRef: "Provider/global/git", Connector: "git", BaseUrl: "https://git.example.test", OwnerRoleId: 9, OwnerRole: "Project Owner", DirectoryConnector: "directory", IntervalSeconds: 60, GitCommits: true, PromptChanges: true}
	f := &projectFixture{owners: []int{21, 21}, head: strings.Repeat("1", 40)}
	p := projectPush{cfg: cfg, console: "https://console.example.test", repo: repo, bridge: b, talk: f}
	if e = validateProjectPush(cfg, p.console); e != nil {
		t.Fatal(e)
	}
	scan := func(n int) {
		t.Helper()
		if e := p.scan(ctx, f); e != nil || len(f.cards) != n {
			t.Fatal(f.cards, e)
		}
	}
	scan(0)
	repo.objs[3].Content = []byte("spec: {prompt: global-change}")
	scan(0)
	repo.objs[2].Content = []byte("spec: {prompt: private-instructions}")
	scan(1)
	scan(1)
	f.head = strings.Repeat("2", 40)
	scan(2)
	scan(2)
	raw, _ := json.Marshal(f.cards)
	if strings.Contains(string(raw), "private-instructions") || f.cards[0].Commit != "" || f.cards[1].Commit != f.head {
		t.Fatal(string(raw))
	}
	d := chatbridge.ProjectDelivery{OwnerID: 21, Key: "pn-test", ProjectNotice: chatbridge.ProjectNotice{System: "demo", Provider: cfg.ProviderRef, Base: cfg.BaseUrl, ProjectID: 4, Repository: "test/demo"}}
	f.owners = nil
	if p.send(ctx, f, d) != "revoked" {
		t.Fatal("removed owner")
	}
	f.head = strings.Repeat("3", 40)
	scan(2)
	f.owners = []int{21}
	f.invisible = true
	if p.send(ctx, f, d) != "not_visible" {
		t.Fatal("invisible user")
	}
	f.invisible = false
	p.cfg.UserPins = []string{"20=user"}
	if p.send(ctx, f, d) != "revoked" {
		t.Fatal("misbound pin")
	}
	p.cfg.UserPins = []string{"21=user"}
	repo.objs[1].Content = []byte("spec: {contact: {email: member@example.test}, feishuNotify: false}")
	if p.send(ctx, f, d) != "disabled" {
		t.Fatal("muted")
	}
	repo.objs[1].Content = []byte("spec: {contact: {email: member@example.test}, feishuAccountId: ou_wrong}")
	if p.send(ctx, f, d) != "conflict" {
		t.Fatal("conflict")
	}
	cfg.UserPins = []string{"10=staff", "11=staff"}
	if validateProjectPush(cfg, p.console) == nil {
		t.Fatal("duplicate pin")
	}
}
