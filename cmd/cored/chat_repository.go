package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/onedev"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type historyPolicy = schemelib.ChatRepositoryPolicySpec
type chatRepo struct {
	System string
	Source schemelib.ChatBridgeProjectSourceSpec
}

func loadHistoryPolicy() *historyPolicy {
	file := os.Getenv("CORE_SYSTEM_CHAT_REPOSITORIES")
	if file == "" {
		return nil
	}
	raw, e := os.ReadFile(file)
	var p historyPolicy
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if e != nil || !json.Valid(raw) || dec.Decode(&p) != nil || !validHistoryPolicy(p) {
		log.Print("Chat: repository.history disabled due to invalid policy")
		return nil
	}
	log.Printf("Chat: repository.history enabled aliases=%d", len(p.Aliases))
	return &p
}
func validHistoryPolicy(p historyPolicy) bool {
	name, ok := strings.CutPrefix(p.ProviderRef, "Provider/global/")
	if !ok || !chatSystemName.MatchString(name) || !chatSystemName.MatchString(p.Connector) {
		return false
	}
	if _, err := onedev.NewProjects(p.BaseUrl, "check"); err != nil {
		return false
	}
	seen := map[string]bool{}
	for _, alias := range p.Aliases {
		key := strings.ToLower(alias.Name)
		if !chatSystemName.MatchString(key) || !chatSystemName.MatchString(alias.System) || seen[key] {
			return false
		}
		seen[key] = true
	}
	for _, user := range p.Readers {
		if !strings.HasPrefix(user, "user/global/") || !chatSystemName.MatchString(strings.TrimPrefix(user, "user/global/")) {
			return false
		}
	}
	return true
}

func (t *coredChatTools) findRepository(ctx context.Context, q string) ([]chatRepo, error) {
	p := t.gitHistory
	actor := strings.TrimPrefix(repository.DocumentActor(ctx), "user/global/")
	if p == nil || actor == "" || len(p.Readers) > 0 && !slices.Contains(p.Readers, "user/global/"+actor) {
		return nil, errors.New("当前用户无仓库查询授权")
	}
	all, e := t.objects.List(ctx, schemelib.KindSystemScheme, "")
	if e != nil {
		return nil, errors.New("系统目录不可用")
	}
	grants := sessionchat.SearchGrants(ctx)
	var exact, alias, prefix []chatRepo
	q = strings.ToLower(strings.TrimSpace(q))
	if !onedev.ValidPath(q) {
		return nil, errors.New("请选择系统名、简称或仓库路径")
	}
	for _, obj := range all {
		if obj == nil || obj.Name != "default" || obj.Kind != schemelib.KindSystemScheme || !chatSystemName.MatchString(obj.Scope) || !repository.DocumentAllowed(ctx, obj.Scope, "read") {
			continue
		}
		if grants != nil && !grants[obj.Kind+"/"+obj.Scope+"/"+obj.Name] {
			continue
		}
		var doc struct {
			Spec struct {
				Source schemelib.ChatBridgeProjectSourceSpec
			}
		}
		if yaml.Unmarshal(obj.Content, &doc) != nil {
			continue
		}
		src := doc.Spec.Source
		if src.ProviderRef != p.ProviderRef || src.ProjectId <= 0 || !onedev.ValidPath(src.Repository) {
			continue
		}
		candidate := chatRepo{obj.Scope, src}
		name, repo := strings.ToLower(obj.Scope), strings.ToLower(src.Repository)
		if q == name || q == repo || q == path.Base(repo) {
			exact = append(exact, candidate)
		}
		for _, a := range p.Aliases {
			if strings.EqualFold(q, a.Name) && obj.Scope == a.System {
				alias = append(alias, candidate)
			}
		}
		if strings.HasPrefix(name, q+"-") || strings.HasPrefix(repo, q+"/") || strings.HasPrefix(path.Base(repo), q+"-") {
			prefix = append(prefix, candidate)
		}
	}
	if len(exact) > 0 {
		return exact, nil
	}
	for _, a := range p.Aliases {
		if strings.EqualFold(a.Name, q) {
			return alias, nil
		}
	}
	return prefix, nil
}

// Resolve the ConnectorOps grant and pinned HTTPS authority again on every
// invocation. Model arguments can never choose a URL or a secret reference.
func (t *coredChatTools) historyClient(ctx context.Context) (*onedev.Projects, error) {
	cfg := t.gitHistory
	provider := strings.TrimPrefix(cfg.ProviderRef, "Provider/global/")
	lookup := func(kind, name string, out any) bool {
		rows, e := t.objects.List(ctx, kind, "global")
		if e != nil {
			return false
		}
		for _, o := range rows {
			if o != nil && o.Kind == kind && o.Scope == "global" && o.Name == name {
				return yaml.Unmarshal(o.Content, out) == nil
			}
		}
		return false
	}
	var p struct {
		Spec struct {
			Connector string
			Enabled   *bool
			Config    struct {
				URL string `yaml:"webBaseUrl"`
			}
			Auth struct{ Secret struct{ Source string } }
		}
	}
	var c struct {
		Spec struct {
			Provider string
			Enabled  *bool
			Ops      []string
		}
	}
	if !lookup(schemelib.KindProvider, provider, &p) || !lookup(schemelib.KindConnectorOps, cfg.Connector, &c) ||
		p.Spec.Enabled != nil && !*p.Spec.Enabled || c.Spec.Enabled != nil && !*c.Spec.Enabled || p.Spec.Connector != cfg.Connector || p.Spec.Config.URL != cfg.BaseUrl || !strings.HasPrefix(p.Spec.Auth.Secret.Source, "secret:") || c.Spec.Provider != provider ||
		!slices.Contains(c.Spec.Ops, "repo-commits") || !slices.Contains(c.Spec.Ops, "repo-branches") || !slices.Contains(c.Spec.Ops, "repo-get") {
		return nil, errors.New("仓库来源未授权")
	}
	secret, e := t.secrets.Resolve(p.Spec.Auth.Secret.Source)
	if e != nil {
		return nil, errors.New("仓库凭据不可用")
	}
	return onedev.NewProjects(cfg.BaseUrl, secret)
}
func (t *coredChatTools) repositoryHistory(ctx context.Context, raw string) (string, error) {
	var q schemelib.ChatRepositoryHistorySpec
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if !json.Valid([]byte(raw)) || dec.Decode(&q) != nil || q.Limit != nil && (*q.Limit < 1 || *q.Limit > 10) {
		return "", errors.New("仓库查询参数无效")
	}
	limit := 5
	if q.Limit != nil {
		limit = *q.Limit
	}
	repos, e := t.findRepository(ctx, q.Repository)
	if e != nil {
		return "", e
	}
	if len(repos) == 0 {
		return "", errors.New("没有可读取的匹配仓库")
	}
	if len(repos) > 1 {
		var names []string
		for _, r := range repos[:min(12, len(repos))] {
			names = append(names, r.System)
		}
		return fmt.Sprintf("仓库不唯一，请用户选择：%s", strings.Join(names, "、")), nil
	}
	repo := repos[0]
	api, e := t.historyClient(ctx)
	if e != nil {
		return "", e
	}
	branch, rows, e := api.History(ctx, repo.Source.ProjectId, repo.Source.Repository, limit)
	if e != nil {
		return "", fmt.Errorf("读取提交失败：%w", e)
	}
	for i := range rows {
		rows[i].Subject = workflow.RedactSecrets(rows[i].Subject)
		rows[i].Body = workflow.RedactSecrets(rows[i].Body)
		for j, f := range rows[i].Files {
			rows[i].Files[j] = workflow.RedactSecrets(f)
		}
	}
	payload := map[string]any{"system": repo.System, "repository": repo.Source.Repository, "branch": branch, "commits": rows, "head": rows[0].Hash}
	data, _ := json.Marshal(payload)
	if len([]rune(string(data))) > sessionchat.ChatToolResultClip {
		for i := range rows {
			rows[i].Files = nil
			if len([]rune(rows[i].Body)) > 200 {
				rows[i].Body = string([]rune(rows[i].Body)[:200])
			}
		}
		payload["abridged"] = true
		data, _ = json.Marshal(payload)
	}
	return string(data), nil
}
