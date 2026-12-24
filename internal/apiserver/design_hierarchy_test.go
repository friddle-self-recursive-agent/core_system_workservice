package apiserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestDesignHierarchyFacetsSearchAndVisibility(t *testing.T) {
	const parent = "systems/shop/docs/design.md"
	const child = "system_groups/retail/docs/scan.md"
	const leaf = "skills/guide.md"
	root := designDocRepo(t, map[string]string{
		parent:     "---\ndocType: Desc\ntitle: Shop feature\n---\n# Feature",
		child:      "---\ndocType: ReferenceDoc\nparentRef: " + parent + "\ntags: [skill]\n---\n# Scan\n\n" + strings.Repeat("text ", 14000) + "livestockcount",
		leaf:       "---\nmetadata: {docType: ReferenceDoc, system: shop, parentRef: DesignDoc/team/" + child + "}\n---\n# Guide",
		"other.md": "---\ndocType: ReferenceDoc\nsystem_group: other\n---\n# Other",
	})
	docs, err := docrepo.NewSet("team=" + root)
	if err != nil {
		t.Fatal(err)
	}
	files, err := docs.List()
	if err != nil {
		t.Fatal(err)
	}
	facets := systemFacets{Systems: map[string]systemFacet{"shop": {Group: "retail", Scopes: []string{"core"}}}}
	query := func(params string, restricted bool) map[string]any {
		r := httptest.NewRequest("GET", "/v1/design-docs?view=catalog&"+params, nil)
		if restricted {
			v := &consoleVisibility{read: func(string) bool { return false }, scopes: map[string]bool{"core": true}}
			r = r.WithContext(context.WithValue(r.Context(), visibilityKey{}, v))
		}
		w := httptest.NewRecorder()
		serveDesignCatalogue(w, r, docs, files, &scheme.Scheme{}, facets)
		var out map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return out
	}
	tree := query("system_group=retail&tree=1&limit=1", false)
	if len(tree["items"].([]any)) != 3 || tree["hasMore"] != false {
		t.Fatal("split tree", tree)
	}
	first := query("tree=1&limit=1", false)
	last := query("tree=1&limit=1&cursor="+url.QueryEscape(first["nextCursor"].(string)), false)
	if len(first["items"].([]any))+len(last["items"].([]any)) != 4 || last["hasMore"] != false {
		t.Fatal("lost tree", first, last)
	}
	list := query("system_group=retail&limit=1", false)
	if list["count"] != float64(3) || list["items"].([]any)[0].(map[string]any)["path"] != parent {
		t.Fatal(list)
	}
	next := query("system_group=retail&limit=1&cursor="+url.QueryEscape(list["nextCursor"].(string)), false)
	got := next["items"].([]any)[0].(map[string]any)
	if got["path"] != child || got["parent"].(map[string]any)["title"] != "Shop feature" || got["referenceOnly"] != true || got["childCount"] != float64(1) {
		t.Fatal(got)
	}
	family := query("familyOf="+url.QueryEscape("DesignDoc/team/"+child), false)
	if family["children"].([]any)[0].(map[string]any)["path"] != leaf {
		t.Fatal(family)
	}
	restricted := query("familyOf="+url.QueryEscape("DesignDoc/team/"+child), true)
	if restricted["parent"] != nil || restricted["children"] != nil {
		t.Fatal("restricted relationship exposed", restricted)
	}
	for criteria, want := range map[string]int{"system=shop": 2, "docType=ReferenceDoc&system=shop": 1, "q=livestockcount": 1, "q=retail": 3, "q=ReferenceDoc": 3, "tag=skill&system_group=retail": 1, "scope=core&system=shop": 2} {
		if got := query(criteria, false)["count"]; got != float64(want) {
			t.Errorf("%s: %v", criteria, got)
		}
	}
}

func TestDesignHierarchyHandlesExistingCycles(t *testing.T) {
	rows := []designCatalogRow{}
	for path, parent := range map[string]string{"a.md": "b.md", "b.md": "a.md", "c.md": "a.md", "solo.md": "missing.md"} {
		rows = append(rows, designCatalogRow{File: docrepo.File{Repo: "base", Path: path}, parentKey: docrepo.ObjectKey("base", parent)})
	}
	got := designHierarchy(rows)
	if len(got) != 4 {
		t.Fatal(got)
	}
	for _, r := range got {
		if (r.Parent != nil) != (r.Path == "c.md") {
			t.Fatal(r)
		}
	}
}

func TestGroupMountCatalogueAndOriginalVisibility(t *testing.T) {
	t.Setenv("CORED_DESIGN_GROUP_MOUNTS", "team/systems/old/docs/shared=retail")
	row := designCatalogueRow(docrepo.File{Repo: "team", Path: "systems/old/docs/shared/flow.md"}, docrepo.CatalogContent{Body: []byte("---\nsystem: old\n---\n# Guide")})
	if row.System != "" || row.Group != "retail" || row.storageSystem != "old" {
		t.Fatal(row)
	}
	for _, grants := range []map[string]bool{{"systems/old": true}, {"system_groups/retail": true}, {"systems/old": true, "system_groups/retail": true}} {
		v := &consoleVisibility{read: func(key string) bool { return grants[key] }}
		if v.designAccess(row.System, row.Group, row.storageSystem) != (len(grants) == 2) {
			t.Fatal(grants)
		}
	}
}
