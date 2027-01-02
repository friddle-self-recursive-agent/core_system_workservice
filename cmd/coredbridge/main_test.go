package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/coredbridge"
)

func TestBridgeCLI(t *testing.T) {
	var login, logout atomic.Int32
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/version" {
			t.Error(r.URL.Path)
		}
		io.WriteString(w, `{"ok":true}`)
	})
	h := coredbridge.HTTP(api, "test")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/users/login" {
			var a struct{ User, Cred string }
			if json.NewDecoder(r.Body).Decode(&a) != nil || a.User != "demo" || a.Cred != "test-data" {
				t.Error("login body")
			}
			login.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "test", Value: "ok", Path: "/"})
			return
		}
		c, err := r.Cookie("test")
		if r.Header.Get("Authorization") != "Bearer fictional" && (err != nil || c.Value != "ok") {
			t.Error("missing identity")
		}
		if r.URL.Path == "/v1/users/logout" {
			logout.Add(1)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer ts.Close()
	t.Setenv("CORED_TOKEN", "fictional")
	t.Setenv("CORED_ADDR", ts.URL)
	for _, a := range [][]string{{"tools"}, {"--login-user", "demo", "--password-fd", "0", "call", "cored_version"}, {"call", "cored_version", "-"}} {
		var out, log bytes.Buffer
		input := "{}"
		if a[0] == "--login-user" {
			input = "test-data\n"
		}
		if err := run(t.Context(), a, strings.NewReader(input), &out, &log); err != nil {
			t.Fatal(err)
		}
		if !json.Valid(out.Bytes()) || log.Len() != 0 || strings.Contains(out.String(), "test-data") {
			t.Fatal("bad CLI output", log.String())
		}
		if a[0] != "tools" && strings.TrimSpace(out.String()) != `{"ok":true}` {
			t.Error(out.String())
		}
	}
	if login.Load() != 1 || logout.Load() != 1 {
		t.Error("expected one ephemeral session")
	}
}
func TestBridgeCLIValidation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "args.json")
	if err := os.WriteFile(p, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if arg, err := arguments("@"+p, nil); err != nil || string(arg) != "{}" {
		t.Fatal(err)
	}
	for _, arg := range []string{"[]", "{", "null", "{}{}"} {
		if _, err := arguments(arg, nil); err == nil {
			t.Error(arg)
		}
	}
	for _, addr := range []string{"http://example.invalid", "https://example.invalid/?secret=1", "https://u:p@example.invalid"} {
		if err := run(t.Context(), []string{"--server", addr, "tools"}, nil, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "base URL") {
			t.Error(addr, err)
		}
	}
}
