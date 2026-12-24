package apiserver

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
)

func TestDesignBatchApproval(t *testing.T) {
	ts, store, _ := designDocsServer(t)
	const route = "/v1/design-docs/apply-batch"
	const repo = "core_design"
	f := func(path, content string) map[string]any {
		return map[string]any{"path": path, "baseSha": "", "content": content}
	}
	a, b := f("a.md", "# A"), f("b.md", "# B")
	req := map[string]any{"repo": repo, "fieldManager": "console:doc-chat", "reasonRef": "alignment", "files": []any{a, b}}
	send := func(want int) map[string]any {
		t.Helper()
		status, out := postDesignDoc(t, ts, route, req)
		if status != want {
			t.Fatalf("want %d got %d: %v", want, status, out)
		}
		return out
	}
	send(409)
	req["dryRun"] = true
	req["files"] = []any{a, a}
	send(400)
	req["files"] = []any{a, b}
	b["baseSha"] = "stale"
	send(409)
	b["baseSha"] = ""
	preview := send(200)
	req["dryRun"] = false
	req["review"] = preview["review"]
	send(409)
	req["decision"] = "allow"
	b["content"] = "# changed"
	send(409)
	b["content"] = "# B"
	if _, err := store.Read(repo, "a.md"); err == nil {
		t.Fatal("wrote before approval")
	}
	res := send(200)
	if len(res["results"].([]any)) != 2 || res["decision"] != "allow" {
		t.Fatal(res)
	}
	for _, file := range []map[string]any{a, b} {
		d, err := store.Read(repo, file["path"].(string))
		if err != nil || d.ContentStr != file["content"] {
			t.Fatalf("bad receipt %v %v", d, err)
		}
	}
	req["files"] = []any{f("c.md", "# C")}
	send(409)
	if _, err := store.Read(repo, "c.md"); !errors.Is(err, docrepo.ErrNotFound) {
		t.Fatalf("reused approval: %v", err)
	}
	status, ledger := get(t, ts, "/v1/approvals")
	if status != 200 || len(ledger["approvals"].([]any)) != 1 {
		t.Fatalf("expected one decision: %d %v", status, ledger)
	}
	decision := ledger["approvals"].([]any)[0].(map[string]any)
	var note struct{ Files []string }
	if decision["decision"] != "granted" || decision["approvalId"] != "changeset/"+res["review"].(string) ||
		json.Unmarshal([]byte(decision["reasonRef"].(string)), &note) != nil || len(note.Files) != 2 {
		t.Fatal(decision)
	}
}

func TestDesignBatchStaleDraft(t *testing.T) {
	ts, store, _ := designDocsServer(t)
	const route = "/v1/design-docs/apply-batch"
	const repo = "core_design"
	stage := func(name, text string) any {
		t.Helper()
		code, out := postDesignDoc(t, ts, "/v1/design-docs/draft", map[string]any{"repo": repo, "path": name, "content": text, "fieldManager": "console:editor", "reasonRef": "changeset/set1"})
		if code != 200 {
			t.Fatal(code, out)
		}
		return out["updatedAt"]
	}
	files := []map[string]any{}
	for _, p := range []string{"a.md", "b.md"} {
		files = append(files, map[string]any{"path": p, "baseSha": "", "content": "# text", "expectedDraftAt": stage(p, "# text")})
	}
	req := map[string]any{"repo": repo, "files": files, "fieldManager": "console:approve", "dryRun": true}
	code, preview := postDesignDoc(t, ts, route, req)
	if code != 200 {
		t.Fatal(code, preview)
	}
	stage("b.md", "# later")
	req["review"], req["dryRun"], req["decision"] = preview["review"], false, "allow"
	code, out := postDesignDoc(t, ts, route, req)
	if code != 409 || out["path"] != "b.md" {
		t.Fatal(code, out)
	}
	if _, err := store.Read(repo, "a.md"); err == nil {
		t.Fatal("partial write after stale preflight")
	}
}
