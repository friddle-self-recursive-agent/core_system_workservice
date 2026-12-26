package contextidx

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestProviderObjectsCarryTypeTagsAndSearchableSummary(t *testing.T) {
	netDoc := ParseDoc(&repository.Object{Kind: schemelib.KindProvider, Scope: "global", Name: "http_proxy", Content: []byte(`{"apiVersion":"core/v1","kind":"Provider","metadata":{"name":"http_proxy","scope":"global"},"spec":{"kind":"network","config":{"proxy":{"http":"http://mihomo.example:7890"}}}}`)})
	if netDoc == nil {
		t.Fatal("provider was not indexed")
	}
	if !strings.Contains(netDoc.Digest, "网络代理") || !strings.Contains(strings.Join(tagNames(netDoc.Tags), ","), "network") {
		t.Fatalf("network provider summary/tags missing: digest=%q tags=%v", netDoc.Digest, netDoc.Tags)
	}
	ix := New(nil, nil)
	ix.PutDoc(netDoc)
	hits := ix.Find(FindQuery{Q: "网络代理", K: 1, RequireContentMatch: true})
	if len(hits) != 1 || hits[0].Doc.Name != "http_proxy" {
		t.Fatalf("provider not found by descriptive query: %+v", hits)
	}
	codeDoc := ParseDoc(&repository.Object{Kind: schemelib.KindProvider, Scope: "global", Name: "short-drama-onedev", Content: []byte("apiVersion: core/v1\nkind: Provider\nmetadata: {name: short-drama-onedev, scope: global}\nspec:\n  config:\n    owner: short-drama\n    repositories: [drama-framework-lib]\n    system_group: short-drama\n")})
	if codeDoc == nil || !strings.Contains(codeDoc.Digest, "drama-framework-lib") || !strings.Contains(codeDoc.Digest, "git pull") {
		t.Fatalf("code provider summary missing repository/git terms: %+v", codeDoc)
	}
}
