package modelprovider

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestPinnedDefaults(t *testing.T) {
	var built []string
	for _, p := range Catalog() {
		b, ok := Builtin(p.ID)
		if ok != p.Builtin || ok != p.Installed {
			t.Fatal(p)
		}
		if !ok {
			continue
		}
		built = append(built, p.ID)
		path := "../../connectors/providers/" + p.ID + "/connector.yaml"
		src, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		} // source archives only carry the compiled snapshot
		if err != nil || !bytes.Equal(b, src) {
			t.Fatalf("refresh %s with go generate ./internal/modelprovider", p.ID)
		}
	}
	if !slices.Equal(built, []string{"dsh", "deepseek"}) {
		t.Fatal(built)
	}
	for _, id := range []string{"dsh", "deepseek", "opencode", "codex", "glm", "cursor", "magpie"} {
		p, ok := Find(id)
		if !ok || p.ID != id {
			t.Fatal(id)
		}
		if v, ok := Find("ConnectorOps/global/" + p.Connector); !ok || v.ID != id {
			t.Fatal(p)
		}
	}
}

func TestDiscoverIsBoundedReadOnly(t *testing.T) {
	var status int
	var reply string
	var calls int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("wrong binding")
		}
		if status == 302 {
			w.Header().Set("Location", "/somewhere")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	defer srv.Close()
	for _, c := range []struct {
		status       int
		body, reason string
	}{
		{200, `{"data":[{"id":"ok/a"},{"id":"ok/a"},{"id":"<invalid>"},{"id":"sk-123456789abcdefghi"},{"id":"fixture-key"},{"id":"glm-1"}]}`, "catalogue-ready"},
		{200, `{"data":[]}`, "no-models"},
		{200, `{"data":[{"id":"ok"}]} trailing`, "model-invalid-response"},
		{200, strings.Repeat("x", 1<<20+1), "model-invalid-response"},
		{401, "fixture-key", "authorization-required"}, {403, "", "authorization-required"},
		{402, "", "quota-exhausted"}, {429, `{"error":{"code":"insufficient_quota"}}`, "quota-exhausted"},
		{429, `{"error":{"code":"rate_limit_exceeded"}}`, "rate-limited"},
		{400, `{"error":{"type":"max_output_tokens"}}`, "output-limit"},
		{302, "", "model-invalid-response"}, {503, "", "model-gateway"},
	} {
		status, reply = c.status, c.body
		before := calls
		d := Discover(t.Context(), srv.Client(), srv.URL+"/v1/", "fixture-key")
		if calls != before+1 || d.Reason != c.reason || (d.Quota == "exhausted") != (d.Reason == "quota-exhausted") {
			t.Fatalf("%d %+v", c.status, d)
		}
		b, _ := json.Marshal(d)
		if bytes.Contains(b, []byte("fixture-key")) || d.Reason == "catalogue-ready" && !slices.Equal(d.Models, []string{"ok/a", "glm-1"}) {
			t.Fatal(d)
		}
	}
	for _, url := range []string{"http://bad.invalid", "https://user@bad.invalid", "https://bad.invalid/?q=key", "https://bad.invalid/#other"} {
		if out := Discover(t.Context(), srv.Client(), url, "fixture-key"); out.Reason != "invalid-endpoint" {
			t.Fatal(out)
		}
	}
}
