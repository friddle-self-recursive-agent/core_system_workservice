package main

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type providerTestObjects struct{ rows []*repository.Object }

func (p providerTestObjects) List(context.Context, string, string) ([]*repository.Object, error) {
	return p.rows, nil
}

func TestProviderReadFindsProvidersByTypeSummaryAndTags(t *testing.T) {
	tools := &coredChatTools{objects: providerTestObjects{rows: []*repository.Object{
		{Kind: "Provider", Scope: "global", Name: "http_proxy", Content: []byte(`apiVersion: core/v1
kind: Provider
metadata: {name: http_proxy, scope: global}
spec:
  kind: network
  config:
    proxy: {http: "http://mihomo.example:7890"}
`)},
		{Kind: "Provider", Scope: "global", Name: "short-drama-onedev", Content: []byte(`apiVersion: core/v1
kind: Provider
metadata: {name: short-drama-onedev, scope: global}
spec:
  connector: ConnectorOps/global/connectops-drama-release
  config:
    baseUrl: https://git.tools.yicoson.cn
    owner: short-drama
    repositories: [drama-framework-lib]
    system_group: short-drama
`)},
	}}}
	for q, want := range map[string]string{"网络代理": "Provider/global/http_proxy", "代理": "Provider/global/http_proxy", "drama-framework-lib": "Provider/global/short-drama-onedev", "git pull": "Provider/global/short-drama-onedev"} {
		out, err := tools.providerRead(context.Background(), strings.ToLower(q))
		if err != nil || !strings.Contains(out, want) || !strings.Contains(out, `"summary"`) {
			t.Errorf("query %q missing %s: %s %v", q, want, out, err)
		}
	}
	out, _ := tools.providerRead(context.Background(), "reelshort")
	if strings.Contains(out, `"Provider/global/http_proxy"`) && strings.Contains(out, `"bindings":[{`) {
		t.Fatalf("unexpected unrelated provider match: %s", out)
	}
}
