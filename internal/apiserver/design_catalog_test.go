package apiserver

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestDesignCatalogueMetadataFiltersAndCursor(t *testing.T) {
	const scopedPath = "systems/example/instances/stage/docs/canary release.md"
	const workflowPath = "workflow-design/systems/example/instances/stage/canary.md"
	root := designDocRepo(t, map[string]string{
		"concepts/untagged.md": "# General protocol\n\nDefault for every scope.\n",
		scopedPath: "---\nmetadata:\n  title: Canary release\n  docType: Runbook\n  tags: [domain:release]\n  tagRelevance: {domain:release: 0}\n---\n" +
			"# Long heading with internal protocol details\n\nRoll out a [small batch](./batch.md) first.\n",
		scopedPath + ".metadatainfo":                     "tags:\n  - {tag: canary, tag_type: stage, relevance: 50}\n  - {tag: release, tag_type: domain, relevance: 85}\nimportance: 60\n",
		"systems/example/instances/stage/docs/actual.md": "---\nmetadata: {docType: BugDoc}\n---\n# Report\n",
		workflowPath: "# Canary Workflow\n\nCheck risk before rollout.\n",
	})
	// The catalogue is a view of Git HEAD, including each document's metadata sidecar.
	if err := os.WriteFile(filepath.Join(root, scopedPath+".metadatainfo"), []byte("tags:\n  - stage:draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	docs, err := docrepo.NewSet("test-design=" + root)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	sch := &scheme.Scheme{}
	sch.Spec.Conventions = map[string]any{"context": map[string]any{"tagRelevanceDefault": 25}}
	sch.Spec.DocTypes = []scheme.DocType{{Name: "BugDoc", Category: "runtime"}}
	registerDesignDocRoutes(mux, docs, nil, nil, nil, sch, nil)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	const list = "/v1/design-docs?view=catalog&limit=1"
	const criteria = "&scope=systems%2Fexample%2Finstances%2Fstage&system=example"
	status, typed := get(t, server, list+criteria+"&docType=Runbook")
	if status != http.StatusOK || typed["count"] != float64(1) || typed["docTypeCounts"].(map[string]any)["Runbook"] != float64(1) || typed["items"].([]any)[0].(map[string]any)["docType"] != "Runbook" {
		t.Fatalf("document type before pagination: %v", typed)
	}
	status, first := get(t, server, list+criteria)
	if status != http.StatusOK {
		t.Fatalf("catalogue status %d: %v", status, first)
	}
	if first["count"] != float64(2) || first["hasMore"] != true {
		t.Fatalf("filtered page: %v", first)
	}
	row := first["items"].([]any)[0].(map[string]any)
	if row["path"] != scopedPath || row["title"] != "Canary release" || row["summary"] != "Roll out a small batch first." {
		t.Fatalf("metadata and lead paragraph: %v", row)
	}
	if !reflect.DeepEqual(row["tags"], []any{"domain:release", "stage:canary"}) {
		t.Fatalf("deduplicated committed tags: %v", row["tags"])
	}
	if first["tagRelevanceDefault"] != float64(25) || !reflect.DeepEqual(row["tagRelevance"], map[string]any{"domain:release": float64(0), "stage:canary": float64(50)}) {
		t.Fatalf("document overrides the sidecar, including zero: %v", row)
	}
	if first["scopeCounts"].(map[string]any)["core"] != float64(3) ||
		first["systemCounts"].(map[string]any)["example"] != float64(2) ||
		!reflect.DeepEqual(first["tagCounts"], map[string]any{"domain:release": float64(1), "stage:canary": float64(1)}) {
		t.Fatalf("facet counts: %v", first)
	}
	token := url.QueryEscape(first["nextCursor"].(string))
	status, next := get(t, server, list+criteria+"&cursor="+token)
	if status != http.StatusOK || next["hasMore"] != false ||
		next["items"].([]any)[0].(map[string]any)["path"] != workflowPath {
		t.Fatalf("continuation: %d %v", status, next)
	}
	if status, _ := get(t, server, list+"&system=example&cursor="+token); status != http.StatusBadRequest {
		t.Fatalf("incompatible filter cursor status: %d", status)
	}
	status, search := get(t, server, list+"&q=small%20batch&tag=stage%3Acanary")
	if status != http.StatusOK || search["count"] != float64(1) {
		t.Fatalf("summary search and tag filter: %d %v", status, search)
	}
	status, detail := get(t, server, "/v1/design-docs/test-design/"+url.PathEscape(scopedPath))
	if status != http.StatusOK || detail["title"] != "Canary release" {
		t.Fatalf("detail and list use the same title: %d %v", status, detail)
	}
}
