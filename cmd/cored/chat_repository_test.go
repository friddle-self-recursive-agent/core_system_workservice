package main

import (
	"context"
	"fmt"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestChatRepositoryIdentityAndAlias(t *testing.T) {
	policy := &historyPolicy{ProviderRef: "Provider/global/git", BaseUrl: "https://git.example.org", Connector: "connector-git", Readers: []string{"user/global/member"}}
	if !validHistoryPolicy(*policy) {
		t.Fatal("invalid policy")
	}
	repo := &w7OwnerFakeRepo{}
	for i, name := range []string{"shop-api", "shop-ui", "shop-archive"} {
		source := fmt.Sprintf("spec: {source: {repository: division/%s, providerRef: Provider/global/git, projectId: %d}}", name, i+1)
		repo.objs = append(repo.objs, &repository.Object{Kind: schemelib.KindSystemScheme, Scope: name, Name: "default", Content: []byte(source)})
	}
	tools := &coredChatTools{objects: repo, gitHistory: policy}
	access := func(name string) context.Context {
		return repository.WithDocumentAccess(t.Context(), name, func(s, a string) bool { return s != "shop-archive" && a == "read" })
	}
	ctx := access("user/global/member")
	if v, e := tools.findRepository(ctx, "shop"); e != nil || len(v) != 2 {
		t.Fatal(v, e)
	}
	if _, e := tools.findRepository(access("user/global/outsider"), "shop"); e == nil {
		t.Fatal("reader grant ignored")
	}
	for _, raw := range []string{`{"repository":"shop","limit":0}`, `{"repository":"shop","limit":11}`, `{"repository":"shop","url":"https://invalid.example"}`, `{"repository":"../shop"}`} {
		if _, err := tools.repositoryHistory(ctx, raw); err == nil {
			t.Error(raw)
		}
	}
	policy.Aliases = []schemelib.ChatRepositoryPolicySpecAliasesItem{{Name: "shop", System: "shop-api"}}
	for _, q := range []string{"SHOP", "division/shop-api", "shop-api"} {
		v, e := tools.findRepository(ctx, q)
		if e != nil || len(v) != 1 || v[0].System != "shop-api" || v[0].Source.ProjectId != 1 {
			t.Fatal(q, v, e)
		}
	}
	narrowed := sessionchat.References{Allowed: []string{"SystemScheme/shop-ui/default"}}.WithSearchGrants(ctx)
	if v, _ := tools.findRepository(narrowed, "shop"); len(v) != 0 {
		t.Fatal("out of scope alias", v)
	}
	policy.Aliases[0].System = "shop-archive"
	if v, _ := tools.findRepository(ctx, "shop"); len(v) != 0 {
		t.Fatal("inaccessible target", v)
	}
	policy.Aliases = append(policy.Aliases, policy.Aliases[0])
	if validHistoryPolicy(*policy) {
		t.Fatal("duplicate alias")
	}
}
