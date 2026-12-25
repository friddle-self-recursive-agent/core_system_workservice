package main

import (
	"context"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"strings"
	"testing"
)

type providerCatalogFixture struct{}

func (providerCatalogFixture) List(context.Context, string, string) ([]*repository.Object, error) {
	return []*repository.Object{
		{Scope: "global", Name: "source", Content: []byte("spec:\n  connector: repo-reader\n  auth:\n    secret:\n      source: secret:private-identity\n  config:\n    baseUrl: https://hidden-endpoint\n    webBaseUrl: https://git.example.test/hidden?key=private\n")},
		{Scope: "global", Name: "other"},
		{Scope: "another", Name: "source-private"},
	}, nil
}
func TestProviderCatalogSearchDoesNotExposeSecrets(t *testing.T) {
	tools := &coredChatTools{objects: providerCatalogFixture{}}
	for _, query := range []string{`{"q":"git.example.test"}`, `{"q":"https://GIT.example.test/team/project.git"}`, `{"q":"SOURCE"}`, `{"q":"repo-reader"}`} {
		got, err := tools.Run(context.Background(), "provider.read", query)
		if err != nil || !strings.Contains(got, `"host":"git.example.test"`) || !strings.Contains(got, `"credentialDeclared":true`) || !strings.Contains(got, `"catalogOnly":true`) || strings.Contains(got, "private") || strings.Contains(got, "hidden") || strings.Contains(got, "other") {
			t.Fatalf("unsafe or missing catalog entry: %s %v", got, err)
		}
	}
	if v, err := tools.Run(context.Background(), "provider.read", `{"q":"other"}`); err != nil || !strings.Contains(v, `"credentialDeclared":false`) {
		t.Fatalf("provider without auth: %v %s", err, v)
	}
	got, err := tools.Run(context.Background(), "provider.read", "{}")
	if err != nil || !strings.Contains(got, "global/other") || strings.Contains(got, "bindings") {
		t.Fatal("unfiltered catalog changed")
	}
}

func TestCatalogMatchesWholeHosts(t *testing.T) {
	for _, query := range []string{"badgit.example.test", "git.example.test.extra", "git.example.test@untrusted.test", "https://git.example.test@untrusted.test/team"} {
		got, err := (&coredChatTools{objects: providerCatalogFixture{}}).Run(context.Background(), "provider.read", `{"q":"`+query+`"}`)
		if err != nil || !strings.Contains(got, `"count":0`) {
			t.Errorf("unexpected match for %s", query)
		}
	}
}
