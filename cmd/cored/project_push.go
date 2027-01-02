package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/feishu"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/onedev"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/chatbridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type pushPolicy = schemelib.FeishuChatBridgeSpecProjectPush
type pushSource = schemelib.ChatBridgeProjectSourceSpec
type projectMessenger interface {
	Directory(context.Context, []string) (map[string]string, error)
	SendProject(context.Context, string, string, string, string, feishu.ProjectCard) error
}
type projectReader interface {
	Verify(context.Context, int, string) error
	Head(context.Context, int) (string, string, error)
	DirectOwners(context.Context, int, int) ([]int, error)
	Login(context.Context, int) (string, error)
}
type projectPush struct {
	cfg     pushPolicy
	console string
	repo    repository.Repository
	bridge  *chatbridge.Bridge
	talk    projectMessenger
	resolve func(string) (string, error)
}

func validateProjectPush(c pushPolicy, console string) error {
	name, ok := strings.CutPrefix(c.ProviderRef, "Provider/global/")
	if !ok || !onedev.ValidPath(name) || strings.Contains(name, "/") || !onedev.ValidPath(c.Connector) || strings.Contains(c.Connector, "/") || c.OwnerRoleId <= 0 || c.OwnerRole != "Project Owner" && c.OwnerRole != "Owner" || c.IntervalSeconds < 60 || c.IntervalSeconds > 86400 || !c.GitCommits && !c.PromptChanges || feishu.ValidateConsoleURL(console) != nil || c.DirectoryConnector == "" && len(c.UserPins) == 0 {
		return errors.New("invalid project push binding")
	}
	if _, e := onedev.NewProjects(c.BaseUrl, "validate"); e != nil {
		return e
	}
	seen := map[string]bool{}
	for _, s := range c.UserPins {
		id, user, ok := strings.Cut(s, "=")
		n, e := strconv.Atoi(id)
		if !ok || e != nil || n <= 0 || strconv.Itoa(n) != id || !onedev.ValidPath(user) || strings.Contains(user, "/") || seen["id:"+id] || seen["user:"+user] {
			return errors.New("invalid project user pin")
		}
		seen["id:"+id] = true
		seen["user:"+user] = true
	}
	return nil
}

func (boot *coredStartup) startProjectPush(ctx context.Context, c talkConfig, talk *feishu.Talk, b *chatbridge.Bridge) error {
	if path := os.Getenv("CORE_SYSTEM_FEISHU_PROJECT_PUSH"); path != "" {
		if c.ProjectPush != nil {
			return errors.New("multiple project push configurations")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return errors.New("missing project push configuration")
		}
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.DisallowUnknownFields()
		if !json.Valid(data) || dec.Decode(&c.ProjectPush) != nil || c.ProjectPush == nil {
			return errors.New("invalid project push JSON")
		}
	}
	if c.ProjectPush == nil {
		return nil
	}
	if err := validateProjectPush(*c.ProjectPush, c.ConsoleUrl); err != nil {
		return err
	}
	if boot.stores.secrets == nil {
		return errors.New("project notifications require the Provider secret store")
	}
	if err := b.EnableProjects(); err != nil {
		return err
	}
	p := &projectPush{cfg: *c.ProjectPush, console: c.ConsoleUrl, repo: boot.stores.repo, bridge: b, talk: talk, resolve: boot.stores.secrets.Resolve}
	go p.run(ctx)
	return nil
}

// Resolve the existing Provider every cycle. A document cannot redirect its secret.
func (p *projectPush) client(ctx context.Context) (*onedev.Projects, error) {
	var prov struct {
		Spec struct {
			Enabled   *bool
			Connector string
			Config    struct {
				Base string `yaml:"webBaseUrl"`
			}
			Auth struct{ Secret struct{ Source string } }
		}
	}
	var ops struct {
		Spec struct {
			Provider string
			Ops      []string
			Enabled  *bool
		}
	}
	name := strings.TrimPrefix(p.cfg.ProviderRef, "Provider/global/")
	provider, err := p.repo.Get(ctx, schemelib.KindProvider, "global", name)
	if err != nil || provider == nil || yaml.Unmarshal(provider.Content, &prov) != nil {
		return nil, errors.New("provider missing")
	}
	v := prov.Spec
	if v.Enabled != nil && !*v.Enabled || v.Config.Base != p.cfg.BaseUrl || v.Connector != p.cfg.Connector || !strings.HasPrefix(v.Auth.Secret.Source, "secret:") {
		return nil, errors.New("provider mismatch")
	}
	obj, err := p.repo.Get(ctx, schemelib.KindConnectorOps, "global", p.cfg.Connector)
	if err != nil || obj == nil || yaml.Unmarshal(obj.Content, &ops) != nil || ops.Spec.Enabled != nil && !*ops.Spec.Enabled || ops.Spec.Provider != name || !slices.Contains(ops.Spec.Ops, "repo-get") || p.cfg.GitCommits && !slices.Contains(ops.Spec.Ops, "repo-branches") {
		return nil, errors.New("connector mismatch")
	}
	secret, err := p.resolve(v.Auth.Secret.Source)
	if err != nil {
		return nil, errors.New("provider unavailable")
	}
	api, err := onedev.NewProjects(p.cfg.BaseUrl, secret)
	if err != nil {
		return nil, err
	}
	if err = api.VerifyRole(ctx, p.cfg.OwnerRoleId, p.cfg.OwnerRole); err != nil {
		return nil, err
	}
	return api, nil
}
func (p *projectPush) source(o *repository.Object) (pushSource, bool) {
	var d struct{ Spec struct{ Source pushSource } }
	if o == nil || o.Kind != schemelib.KindSystemScheme || o.Name != "default" || o.Scope == "global" || o.Scope == "builtin" || !onedev.ValidPath(o.Scope) || strings.Contains(o.Scope, "/") || yaml.Unmarshal(o.Content, &d) != nil {
		return pushSource{}, false
	}
	s := d.Spec.Source
	return s, s.ProviderRef == p.cfg.ProviderRef && s.ProjectId > 0 && onedev.ValidPath(s.Repository)
}

// Only tracked prompt fields affect the fingerprint. Ordering, timestamps and
// edits to unrelated fields don't produce a notification.
func promptVersions(ctx context.Context, repo repository.Repository) (map[string]string, error) {
	type record map[string]string
	grouped := map[string]record{}
	for _, kind := range []string{schemelib.KindWorkScheme, schemelib.KindAgentWorkScheme, schemelib.KindTaskTemplate, schemelib.KindChatMode, schemelib.KindProvider} {
		objs, err := repo.List(ctx, kind, "")
		if errors.Is(err, repository.ErrNotRegistered) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if o == nil || o.Scope == "global" || o.Scope == "builtin" {
				continue
			}
			var doc struct{ Spec map[string]any }
			if yaml.Unmarshal(o.Content, &doc) != nil {
				return nil, errors.New("prompt config unavailable")
			}
			for _, field := range []string{"prompt", "promptTemplate", "promptTemplates"} {
				v, exists := doc.Spec[field]
				if !exists || v == nil || v == "" {
					continue
				}
				data, e := json.Marshal(v)
				if e != nil {
					return nil, e
				}
				if grouped[o.Scope] == nil {
					grouped[o.Scope] = record{}
				}
				grouped[o.Scope][kind+"/"+o.Name+"/"+field] = fmt.Sprintf("%x", sha256.Sum256(data))
			}
		}
	}
	out := map[string]string{}
	for scope, entries := range grouped {
		raw, _ := json.Marshal(entries)
		out[scope] = fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	return out, nil
}

// Only explicitly mapped users and the configured shared directory are trusted.
// There is no username-to-domain inference and no admin catch-all.
func (p *projectPush) recipient(ctx context.Context, id int, login string) (string, string) {
	pinned := false
	for _, s := range p.cfg.UserPins {
		n, name, _ := strings.Cut(s, "=")
		if n == strconv.Itoa(id) || name == login {
			if n != strconv.Itoa(id) || name != login {
				return "", "revoked"
			}
			pinned = true
		}
	}
	users, err := p.repo.List(ctx, schemelib.KindUser, "global")
	if err != nil {
		return "", "user_store"
	}
	type syncDoc struct {
		Spec struct {
			Origin struct {
				Connector string
				Entry     string `yaml:"entryUUID"`
			} `yaml:"syncedFrom"`
		}
	}
	counts := map[string]int{}
	bound := map[string]string{}
	addr, explicit, typ := "", "", ""
	for _, o := range users {
		if o == nil || o.Scope != "global" {
			continue
		}
		var u userDecl
		if yaml.Unmarshal(o.Content, &u) != nil {
			return "", "invalid_user"
		}
		a := strings.ToLower(strings.TrimSpace(u.Spec.Contact.Email))
		counts[a]++
		if oid := strings.TrimSpace(u.Spec.FeishuAccountID); strings.HasPrefix(oid, "ou_") && o.Name != login {
			bound[oid] = o.Name
		}
		if o.Name != login {
			continue
		}
		if u.Spec.FeishuNotify != nil && !*u.Spec.FeishuNotify {
			return "", "disabled"
		}
		var sd syncDoc
		if !pinned && (p.cfg.DirectoryConnector == "" || yaml.Unmarshal(o.Content, &sd) != nil || sd.Spec.Origin.Connector != p.cfg.DirectoryConnector || sd.Spec.Origin.Entry == "") {
			return "", "unbound"
		}
		addr, explicit, typ = a, strings.TrimSpace(u.Spec.FeishuAccountID), u.Spec.FeishuAccountType
	}
	if !strings.Contains(addr, "@") || counts[addr] != 1 {
		return "", "unbound"
	}
	found, err := p.talk.Directory(ctx, []string{addr})
	if err != nil {
		return "", "directory"
	}
	open := found[addr]
	if !strings.HasPrefix(open, "ou_") {
		return "", "not_visible"
	}
	if bound[open] != "" {
		return "", "conflict"
	}
	if explicit != "" && (typ == "email" && !strings.EqualFold(explicit, addr) || typ != "email" && (typ != "" && typ != "open_id" || explicit != open)) {
		return "", "conflict"
	}
	return open, "ready"
}

func (p *projectPush) send(ctx context.Context, api projectReader, d chatbridge.ProjectDelivery) string {
	if d.Commit != "" && !p.cfg.GitCommits || d.Commit == "" && !p.cfg.PromptChanges {
		return "disabled"
	}
	obj, err := p.repo.Get(ctx, schemelib.KindSystemScheme, d.System, "default")
	if err != nil {
		return "project_store"
	}
	s, ok := p.source(obj)
	if !ok || d.System != obj.Scope || d.ProjectID != s.ProjectId || d.Repository != s.Repository || d.Provider != p.cfg.ProviderRef || d.Base != p.cfg.BaseUrl {
		return "revoked"
	}
	if api.Verify(ctx, d.ProjectID, d.Repository) != nil {
		return "project_mismatch"
	}
	owners, err := api.DirectOwners(ctx, d.ProjectID, p.cfg.OwnerRoleId)
	if err != nil {
		return "authorization"
	}
	if !slices.Contains(owners, d.OwnerID) {
		return "revoked"
	}
	login, err := api.Login(ctx, d.OwnerID)
	if err != nil {
		return "account"
	}
	open, status := p.recipient(ctx, d.OwnerID, login)
	if status != "ready" {
		return status
	}
	err = p.talk.SendProject(ctx, open, d.Key, p.console, p.cfg.BaseUrl, feishu.ProjectCard{System: d.System, Repository: d.Repository, Commit: d.Commit, Branch: d.Branch})
	if err != nil {
		return "delivery"
	}
	return "sent"
}
func (p *projectPush) scan(ctx context.Context, api projectReader) error {
	objects, err := p.repo.List(ctx, schemelib.KindSystemScheme, "")
	if err != nil {
		return err
	}
	var prompts map[string]string
	var promptErr error
	if p.cfg.PromptChanges {
		prompts, promptErr = promptVersions(ctx, p.repo)
		if promptErr != nil {
			log.Print("ChatBridge: project prompt snapshot unavailable")
		}
	}
	total, baselines, changes, failures := 0, 0, 0, 0
	for _, obj := range objects {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s, ok := p.source(obj)
		if !ok {
			continue
		}
		total++
		if api.Verify(ctx, s.ProjectId, s.Repository) != nil {
			failures++
			continue
		}
		n := chatbridge.ProjectNotice{System: obj.Scope, Provider: s.ProviderRef, Base: p.cfg.BaseUrl, ProjectID: s.ProjectId, Repository: s.Repository}
		observe := func(kind, version string, n chatbridge.ProjectNotice) {
			src := fmt.Sprintf("%s|%s|%d|%s|%s|%s", n.Base, n.Provider, n.ProjectID, n.Repository, n.System, kind)
			stage, e := p.bridge.ObserveProject(ctx, src, version, n, func() ([]int, error) { return api.DirectOwners(ctx, s.ProjectId, p.cfg.OwnerRoleId) })
			if e != nil {
				failures++
				return
			}
			switch stage {
			case "baseline":
				baselines++
			case "pending", "no_owner":
				changes++
				log.Printf("ChatBridge: project=%d change=%s state=%s", n.ProjectID, kind, stage)
			}
		}
		if p.cfg.PromptChanges && promptErr == nil {
			observe("prompt", "prompt:"+prompts[obj.Scope], n)
		}
		if p.cfg.GitCommits {
			branch, hash, e := api.Head(ctx, s.ProjectId)
			if e != nil {
				failures++
				continue
			}
			n.Branch, n.Commit = branch, hash
			observe("git", branch+"@"+hash, n)
		}
	}
	log.Printf("ChatBridge: project scan projects=%d baselines=%d changes=%d errors=%d", total, baselines, changes, failures)
	return p.bridge.DrainProjects(ctx, func(c context.Context, d chatbridge.ProjectDelivery) string {
		status := p.send(c, api, d)
		log.Printf("ChatBridge: project=%d notification=%s attempt=%d status=%s", d.ProjectID, d.Key, d.Attempts+1, status)
		return status
	})
}
func (p *projectPush) run(ctx context.Context) {
	for ctx.Err() == nil {
		api, err := p.client(ctx)
		if err == nil {
			err = p.scan(ctx, api)
		}
		if err != nil && ctx.Err() == nil {
			log.Print("ChatBridge: project push unavailable, retrying")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(p.cfg.IntervalSeconds) * time.Second):
		}
	}
}
