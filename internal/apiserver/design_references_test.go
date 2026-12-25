package apiserver

import (
	"context"
	"net/http"
	"testing"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestDesignDocReferencesAndDeleteGuard(t *testing.T) {
	ts, _, _ := designDocsServer(t)
	code, body := postDesignDoc(t, ts, "/v1/design-docs/apply", map[string]any{
		"repo": "core_design", "path": "concepts/child.md", "baseSha": "",
		"content":      "---\nparentRef: DesignDoc/core_design/concepts/proposal.md\n---\n# 子文档\n\n见 [提案](proposal.md)。\n",
		"fieldManager": "console:editor",
	})
	if code != http.StatusOK || body["action"] != "create" {
		t.Fatalf("apply referring doc: %d %v", code, body)
	}
	code, body = get(t, ts, "/v1/design-docs/impact?repo=core_design&path=concepts/proposal.md")
	if code != http.StatusOK {
		t.Fatalf("impact: %d %v", code, body)
	}
	docs := body["documents"].([]any)
	if len(docs) != 1 {
		t.Fatalf("impact documents: %v", docs)
	}
	ref := docs[0].(map[string]any)
	if ref["path"] != "concepts/child.md" || ref["field"] != "parentRef" || ref["kind"] != "ref" {
		t.Fatalf("impact row: %v", ref)
	}
	if code, _ := get(t, ts, "/v1/design-docs/impact?repo=core_design&path=../x.md"); code != http.StatusBadRequest {
		t.Fatalf("invalid path: %d", code)
	}
	if code, _ := get(t, ts, "/v1/design-docs/impact?repo=core_design&path=concepts/absent.md"); code != http.StatusNotFound {
		t.Fatalf("absent doc: %d", code)
	}
	sha := designShaOf(t, ts, "core_design/concepts/proposal.md")
	del := func(payload map[string]any) (int, map[string]any) {
		payload["action"], payload["repo"], payload["path"], payload["baseSha"], payload["fieldManager"] = "delete", "core_design", "concepts/proposal.md", sha, "console:design-doc"
		return designCall(t, ts, http.MethodPost, "/v1/design-docs/lifecycle", payload, designEditorSubject)
	}
	code, body = del(map[string]any{"confirm": true})
	if code != http.StatusConflict || body["needsForce"] != true || len(body["references"].([]any)) != 1 {
		t.Fatalf("delete with referrers: %d %v", code, body)
	}
	code, body = del(map[string]any{"dryRun": true})
	if code != http.StatusOK || len(body["references"].([]any)) != 1 || body["action"] != "delete" {
		t.Fatalf("dry-run references: %d %v", code, body)
	}
	if code, _ := get(t, ts, "/v1/design-docs/core_design/concepts/proposal.md"); code != http.StatusOK {
		t.Fatal("blocked delete changed the document")
	}
	code, body = del(map[string]any{"confirm": true, "force": true})
	if code != http.StatusOK || body["action"] != "delete" || body["forced"] != true {
		t.Fatalf("forced delete: %d %v", code, body)
	}
	// The referencing document remains as a dangling link; the impact view says nothing now.
	code, body = get(t, ts, "/v1/design-docs/core_design/concepts/child.md")
	if code != http.StatusOK {
		t.Fatalf("referring document changed: %d %v", code, body)
	}
}

type refObjectSource struct{ objs []*repository.Object }

func (f refObjectSource) Get(context.Context, string, string, string) (*repository.Object, error) {
	return nil, repository.ErrNotFound
}
func (f refObjectSource) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	var out []*repository.Object
	for _, o := range f.objs {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out, nil
}

func TestDesignDocObjectReferences(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: t, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: ServiceDesc, builtin: true, storage: systems/<name>/system.yaml}
    - {kind: Workflow, storage: global/workflows/<name>.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	src := refObjectSource{objs: []*repository.Object{
		lc.Body("ServiceDesc", "drama-x", "drama-x", lc.Map{"descRef": "drama-x/docs/design.md", "goalRef": "drama-x/docs/goal.md"}, nil, 1),
		lc.Body("Workflow", "global", "wf", lc.Map{"designRef": "DesignDoc/friddle/systems/drama-x/docs/design.md"}, nil, 1),
		lc.Body("Workflow", "global", "other", lc.Map{"designRef": "DesignDoc/friddle/systems/other/docs/design.md"}, nil, 1),
	}}
	refs := designDocObjectReferences(context.Background(), src, sch, "friddle", "systems/drama-x/docs/design.md")
	if len(refs) != 2 {
		t.Fatalf("want 2 object referrers, got %+v", refs)
	}
	found := map[string]string{}
	for _, r := range refs {
		found[r.Object] = r.Ref
	}
	if found["ServiceDesc/drama-x/drama-x"] != "drama-x/docs/design.md" || found["Workflow/global/wf"] != "DesignDoc/friddle/systems/drama-x/docs/design.md" {
		t.Fatalf("%+v", refs)
	}
	if refs := designDocObjectReferences(context.Background(), refObjectSource{}, sch, "friddle", "systems/drama-x/docs/design.md"); len(refs) != 0 {
		t.Fatal("empty source")
	}
}
