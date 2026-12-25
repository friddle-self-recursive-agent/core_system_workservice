package main

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
)

func TestChatModelPoolOptIn(t *testing.T) {
	ctx := t.Context()
	f, _ := accountFixture()
	p := chatModelPicker{src: f, health: &providerhealth.Registry{}}
	get := func() string {
		doc, err := f.Get(ctx, "Provider", "global", "model-one")
		if err != nil {
			t.Fatal(err)
		}
		obj, err := p.selectModel(ctx, doc)
		if err != nil {
			return ""
		}
		return obj.Name
	}
	if get() != "model-one" {
		t.Fatal("unconfigured chat binding changed")
	}
	f[poolAliasRef] = "{target: " + poolRef + "}"
	f[accountOne] = strings.Replace(f[accountOne], "config: {", "config: {modelRouting: {providers: ["+accountTwo+"], selections: [{purpose: model, pool: "+poolAliasRef+", selector: "+ruleRef+"}]}, ", 1)
	if get() != "" {
		t.Fatal("unchecked member allowed")
	}
	if err := p.health.Record(accountTwo, 1, "model-confirmed"); err != nil {
		t.Fatal(err)
	}
	if get() != "model-two" {
		t.Fatal("healthy member not chosen")
	}
	f[poolAliasRef] = "{target: Alias/global/other}"
	if get() != "" {
		t.Fatal("nested alias allowed")
	}
	f[poolAliasRef] = "{target: " + poolRef + "}"
	f[accountTwo] = strings.Replace(f[accountTwo], "model.example", "other.example", 1)
	if get() != "" {
		t.Fatal("unrelated endpoint allowed")
	}
}

func TestChatSharedPoolUsesLocalCredentials(t *testing.T) {
	ctx := t.Context()
	f, _ := accountFixture()
	f[poolAliasRef] = "{target: " + poolRef + "}"
	f[poolRef] = "{type: provider, fallback: empty, members: [{ref: " + accountOne + "}]}"
	f["Provider/global/chat"] = strings.Replace(strings.Replace(f[accountOne], "global/dsh", "global/chat", 1), "config: {", "config: {modelRouting: {selections: [{purpose: model, pool: "+poolAliasRef+"}]}, ", 1)
	p := chatModelPicker{src: f, health: &providerhealth.Registry{}}
	if err := p.health.Record(accountOne, 1, "model-confirmed"); err != nil {
		t.Fatal(err)
	}
	doc, err := f.Get(ctx, "Provider", "global", "chat")
	if err != nil {
		t.Fatal(err)
	}
	chosen, err := p.selectModel(ctx, doc)
	if err != nil || chosen != doc {
		t.Fatalf("chat used remote binding: %v", err)
	}
	doc.ResourceVersion++
	if _, err = p.selectModel(ctx, doc); err == nil {
		t.Fatal("stale chat account selected")
	}
	doc.ResourceVersion--
	f[accountOne] = strings.Replace(f[accountOne], "secret:one", "secret:unexpected", 1)
	if _, err = p.selectModel(ctx, doc); err == nil {
		t.Fatal("shared pool granted an unbound secret")
	}
}
