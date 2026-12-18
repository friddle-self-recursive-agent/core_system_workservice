package main

import (
	"context"
	"strings"
	"testing"
)

func TestInnerDevOpsRepositoryRef(t *testing.T) {
	repo := workFixture{
		"Ref/global/src":      "{resolve: {type: code, system: stand-developer-system, params: {providerRef: Provider/global/git, project: org/team/source}}}",
		"Provider/global/git": "{connector: connectops-onedev, config: {baseUrl: 'http://api.invalid', webBaseUrl: 'https://code.example.test'}}",
	}
	for _, bad := range []string{"", "../escape", "//outside", "org/rep?token=x", "org/repo#frag", "https://evil", "org/%2e%2e"} {
		f := workFixture{"Ref/global/src": repo["Ref/global/src"], "Provider/global/git": repo["Provider/global/git"]}
		if bad != "" {
			f["Ref/global/src"] = strings.Replace(f["Ref/global/src"], "org/team/source", bad, 1)
		}
		ref := map[string]any{"urlRef": "Ref/global/src", "ref": "main"}
		raw := map[string]any{"monitor": map[string]any{"repositoryRefs": map[string]any{"Deployment/site": ref}}}
		got := innerDevOpsWorkerRuntime(context.Background(), raw, nil, f)["monitor"].(map[string]any)["repositoryRefs"].(map[string]any)["Deployment/site"].(map[string]any)
		if bad == "" && (got["url"] != "https://code.example.test/org/team/source" || got["urlRef"] != nil || got["ref"] != "main") {
			t.Fatal(got)
		}
		if bad != "" && got["url"] != nil {
			t.Fatal(bad)
		}
		if ref["url"] != nil || ref["urlRef"] == nil {
			t.Fatal("mutated scheme")
		}
	}
}
