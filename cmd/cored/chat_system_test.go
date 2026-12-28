package main

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
)

func TestChatSystemRead(t *testing.T) {
	svc := "ServiceDesc/orders/orders"
	tools := &coredChatTools{objects: providerTestObjects{rows: []*repository.Object{
		{Kind: "ServiceDesc", Scope: "orders", Name: "orders", Content: []byte("spec: {parent: shop, domains: [dev], docs: [Doc/orders/guide], instances: [{name: main}]}")},
		{Kind: "SystemScheme", Scope: "orders", Name: "default", Content: []byte("spec: {source: {repository: shop/orders, projectId: 42, providerRef: Provider/global/git, password: sentinel}, approval: {mode: human}, workflows: {development: Workflow/global/build}, environments: [{name: qa}]}")},
		{Kind: "SystemScheme", Scope: "unrelated", Name: "private", Content: []byte("spec: {source: {repository: sentinel}}")},
	}}}
	ctx := repository.WithDocumentAccess(t.Context(), "member", func(s, a string) bool { return s == "orders" && a == "read" })
	read := func(c context.Context) (string, error) { return tools.Run(c, "system.read", `{"system":"orders"}`) }
	out, err := read(ctx)
	for _, want := range []string{svc, "shop/orders", "42", "Provider/global/git", "human", "Workflow/global/build", "qa", "Doc/orders/guide"} {
		if err != nil || !strings.Contains(out, want) || strings.Contains(out, "sentinel") {
			t.Fatalf("want %s: %s %v", want, out, err)
		}
	}
	if _, err := read(t.Context()); err == nil {
		t.Fatal("unscoped read")
	}
	if _, err := read(sessionchat.References{Allowed: []string{}}.WithSearchGrants(ctx)); err == nil {
		t.Fatal("empty grant")
	}
	out, err = read(sessionchat.References{Allowed: []string{svc}}.WithSearchGrants(ctx))
	if err != nil || strings.Contains(out, "shop/orders") || strings.Contains(out, "guide") {
		t.Fatal(out, err)
	}
}
