package main

import (
	"encoding/json"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestOptionalModelGitBlobs(t *testing.T) {
	for _, id := range []string{"codex", "opencode", "cursor", "glm"} {
		p, _ := modelprovider.Find(id)
		file := "../../connectors/agentcli/objects/" + p.Connector + ".yaml"
		if id == "glm" {
			file = "../../connectors/providers/glm.yaml"
		}
		b, err := exec.Command("git", "hash-object", file).Output()
		if err != nil || strings.TrimSpace(string(b)) != modelBlobs[id] {
			t.Fatalf("stale GitHub blob pin for %s", id)
		}
		raw, err := os.ReadFile(file)
		if err != nil || (&app{out: io.Discard, err: io.Discard}).installModels(p, raw, false) != 0 {
			t.Fatal(id, err)
		}
	}
}
func TestModelBootstrapIsExplicitAndIdempotent(t *testing.T) {
	t.Setenv("CORED_ADDR", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	code, out, _ := runCLI(t, "model-bootstrap", "dsh")
	if code != 0 || !strings.Contains(out, "plan ConnectorOps/global/connectops-dsh") {
		t.Fatal(out)
	}
	if code, _, _ := runCLI(t, "model-bootstrap", "other/invalid"); code == 0 {
		t.Fatal("arbitrary repo accepted")
	}
	if code, _, _ := runCLI(t, "model-bootstrap", "magpie"); code == 0 {
		t.Fatal("optional manifest available without gh")
	}
	applied := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/v1/objects/ConnectorOps" {
			if applied == 0 {
				io.WriteString(w, `{"objects":[]}`)
			} else {
				io.WriteString(w, `{"objects":[{"scope":"global","name":"connectops-deepseek"}]}`)
			}
			return
		}
		var doc applyBody
		if r.Method != "POST" || r.URL.Path != "/v1/apply" || json.NewDecoder(r.Body).Decode(&doc) != nil || doc.Scope != "global" || doc.Kind != "ConnectorOps" || doc.Name != "connectops-deepseek" || doc.ResourceVersion != 0 {
			t.Error("unexpected write")
		}
		applied++
		io.WriteString(w, `{"rv":1}`)
	}))
	defer ts.Close()
	for i := 0; i < 2; i++ {
		if code, _, err := runCLI(t, "--server", ts.URL, "model-bootstrap", "deepseek", "--execute"); code != 0 {
			t.Fatal(err)
		}
	}
	if applied != 1 {
		t.Fatal(applied)
	}
}
