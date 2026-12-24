package apiserver

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestFacetsDoNotChangeStorageOwnership(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  scopes:
    - {name: sales, system: base, workbench: true}
    - {name: private, system: secure, isolation: hard}
  kinds:
    - {kind: ServiceDesc, storage: systems/<name>/system.yaml}
    - {kind: Ref, storage: global/refs/<name>.yaml}
    - {kind: User, storage: global/users/<name>.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	objects := &fakeObjSrc{objs: []*repository.Object{
		{Kind: "ServiceDesc", Scope: "reports", Name: "reports", Content: []byte(`---
name: reports
scope: reports
---
spec:
  domains: [develop, sales, sales]
  pages:
    - {name: manual, scope: develop, ref: https://example.com/docs}
    - {name: iframe, scope: sales, ref: https://example.com/dashboard, fio_embed: true}
    - {name: forbidden, scope: user, ref: https://example.com/account}
    - {name: credentials, ref: "https://u:p@example.com"}
    - {name: unsafe, ref: "javascript:void(0)"}
`)},
		{Kind: "ServiceDesc", Scope: "base", Name: "base", Content: []byte("metadata: {serviceGroup: accounts}\nspec: {domains: [devops], workflowScope: old-base}\n")},
		{Kind: "Ref", Scope: "global", Name: "reports-code", Content: []byte("metadata: {ownerRefs: [ServiceDesc/reports/reports]}\n")},
		{Kind: "User", Scope: "global", Name: "operator"},
	}}
	if row := objectsByKind(objects, sch)["Ref"][0]; row["service"] != "reports" || row["scope"] != "global" || len(row) != 5 {
		t.Fatalf("tree lost the ref owner or exposed more than metadata: %v", row)
	}
	facets := readSystemFacets(context.Background(), objects, sch)
	if !slices.Equal(facets.names(), []string{"devops", "dev", "user", "core", "sales"}) || sch.Isolation("private") != "hard" {
		t.Fatalf("navigation and isolation: %+v", facets)
	}
	if len(facets.Systems) != 2 || facets.owner("old-base") != "base" || facets.forObject("Workflow", "", "old-base").Group != "accounts" || facets.forObject("Workflow", "", "accounts").Group != "accounts" || facets.owner("accounts") != "" {
		t.Fatal("an alias or shared group became a system", facets)
	}
	v := facets.Systems["reports"]
	if !slices.Equal(v.Scopes, []string{"dev", "sales"}) || len(v.Pages) != 2 || v.Pages[0].Embed || !v.Pages[1].Embed || v.Pages[0].Scope != "dev" {
		t.Fatalf("pages: %+v", v)
	}
	ts := httptest.NewServer(New(sch, objects, nil, nil, nil, nil, nil, nil, nil))
	defer ts.Close()
	for query, want := range map[string]int{"scope=sales": 3, "scope=sales&system_group=accounts": 1, "scope=dev": 2, "scope=devops": 1, "scope=user": 1, "scope=reports": 1, "scope=core": 0} {
		status, r := get(t, ts, "/v1/object-refs?view=browse&"+query)
		if status != 200 || r["count"] != float64(want) {
			t.Errorf("%s: want %d, got %v", query, want, r)
		}
	}
	_, r := get(t, ts, "/v1/object-refs?view=browse&scope=sales&kind=Ref")
	if r["count"] != float64(1) {
		t.Fatalf("global ref missing: %v", r)
	}
	item := r["items"].([]any)[0].(map[string]any)
	if item["scope"] != "global" || item["service"] != "reports" {
		t.Fatalf("owner/storage mismatch: %v", item)
	}
}

func TestPageScopesRequireExplicitFacets(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  scopes: [{name: bussinses, workbench: true, system: base}]
  kinds: [{kind: ServiceDesc, storage: systems/<name>/system.yaml}]
`))
	if err != nil {
		t.Fatal(err)
	}
	objects := &fakeObjSrc{objs: []*repository.Object{
		{Kind: "ServiceDesc", Scope: "r", Name: "r", Content: []byte(`spec:
  domains: [core, bussiness]
  pages:
    - {name: shared, scopes: [core, bussiness, core, dev], ref: https://example.com/both, fio_embed: true}
    - {name: unscoped, ref: https://example.com/unspecified, fio_embed: true}
    - {name: denied, scope: user, ref: https://example.com/user, fio_embed: true}
    - {name: implicit, scope: global, ref: https://example.com/global, fio_embed: true}
    - {name: external, scope: core, ref: https://example.com/docs}
    - {name: wrong, scope: core, ref: https://example.com/other, adapter: sample-app, fio_embed: true}
`)},
	}}
	pages := readSystemFacets(context.Background(), objects, sch).Systems["r"].Pages
	if len(pages) != 3 || !slices.Equal(pages[0].Scopes, []string{"core", "bussinses"}) || !pages[0].Embed ||
		pages[1].Embed || pages[2].Embed || pages[2].Scope != "core" {
		t.Fatalf("unexpected pages %+v", pages)
	}
}

func TestAdapterPageUsesDeclaredSite(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  scopes: [{name: bussinses, workbench: true, system: base}]
  kinds: [{kind: ServiceDesc, storage: systems/<name>/system.yaml}]
`))
	if err != nil {
		t.Fatal(err)
	}
	source := &fakeObjSrc{objs: []*repository.Object{{Kind: "ServiceDesc", Scope: "sample-app", Name: "sample-app", Content: []byte(`spec:
  domains: [dev, bussinses]
  pages:
    - {name: workspace, scope: bussiness, fio_embed: true, ref: "SITE", adapter: sample-app}
`)}}}
	for _, site := range []string{"", "javascript:bad", "https://user:password@example.org", "https://example.org/"} {
		item := *source.objs[0]
		item.Content = []byte(strings.ReplaceAll(string(item.Content), "SITE", site))
		view := &fakeObjSrc{objs: []*repository.Object{&item}}
		pages := readSystemFacets(context.Background(), view, sch).Systems["sample-app"].Pages
		if site == "https://example.org/" {
			if len(pages) != 1 || pages[0].Ref != site || pages[0].Scope != "bussinses" || !pages[0].Embed {
				t.Fatal(pages)
			}
		} else if len(pages) != 0 {
			t.Fatal("invalid site was accepted")
		}
	}
}
