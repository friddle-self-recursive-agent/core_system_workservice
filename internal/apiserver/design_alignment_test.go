package apiserver

import (
	"net/http"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
)

func TestSystemDocAlignmentHTTP(t *testing.T) {
	ts, _, drafts := designDocsServer(t)
	const base = "/v1/design-docs/alignment"
	const url = base + "?system=sample&repo=core_design"
	code, info := get(t, ts, base)
	if code != 200 || len(info["repos"].([]any)) != 1 {
		t.Fatal(code, info)
	}
	for _, q := range []string{"?repo=core_design&system=other%2Fdemo", "?repo=core_design&system=global", "?repo=cored-builtin&system=sample", "?repo=bad&system=sample"} {
		if code, _ := get(t, ts, base+q); code != 400 && code != 404 {
			t.Fatal(q, code)
		}
	}
	code, plan := get(t, ts, url)
	if code != 200 || plan["writable"] != true || len(plan["documents"].([]any)) != 7 {
		t.Fatal(code, plan)
	}
	if code, _ := get(t, ts, url+"&digest="+plan["digest"].(string)); code != 200 {
		t.Fatal(code)
	}
	doc := plan["documents"].([]any)[0].(map[string]any)
	req := map[string]any{"repo": "core_design", "path": doc["path"], "content": doc["next"], "fieldManager": "console:doc-chat", "designConfirmed": true, "reasonRef": "RuleScheme/global/system_doc_scheme"}
	if code, body := postDesignDoc(t, ts, "/v1/design-docs/apply", req); code != http.StatusOK {
		t.Fatal(code, body)
	}
	if code, _ := get(t, ts, url+"&digest="+plan["digest"].(string)); code != 409 {
		t.Fatal("accepted stale preview", code)
	}
	code, after := get(t, ts, url)
	if code != 200 {
		t.Fatal(code, after)
	}
	found := after["documents"].([]any)[0].(map[string]any)
	if found["content"] != doc["next"] || found["content"] != found["next"] {
		t.Fatal("not idempotent", found)
	}
	if err := drafts.Put(&draft.Draft{Kind: "DesignDoc", Scope: "core_design", Name: doc["path"].(string), Content: []byte("pending"), FieldManager: "author"}); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, ts, url+"&digest="+after["digest"].(string)); code != 409 {
		t.Fatal("accepted new draft", code)
	}
	code, cat := get(t, ts, "/v1/design-docs?view=catalog&system=sample&tag=system:sample&docType=Goal")
	if code != 200 || cat["count"] != float64(1) {
		t.Fatal(code, cat)
	}
	ro := designDocsServerNoEngine(t)
	if code, body := get(t, ro, url); code != 200 || body["writable"] != false || !strings.Contains(body["policy"].(map[string]any)["ref"].(string), "system_doc_scheme") {
		t.Fatal(code, body)
	}
}
