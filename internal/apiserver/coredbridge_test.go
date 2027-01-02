package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/coredbridge"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCoredBridgeGate(t *testing.T) {
	t.Setenv(EnvAuthTokenName, "")
	t.Setenv(EnvAuthRequiredName, "")
	for _, tt := range []struct {
		flag, token, auth, origin, query string
		want                             int
	}{
		{"", "fixture", "fixture", "", "", 405},
		{"1", "", "", "", "", 403},
		{"1", "fixture", "", "", "", 401},
		{"1", "fixture", "fixture", "https://example.invalid", "", 403},
		{"1", "fixture", "", "", "?token=fixture", 403},
	} {
		t.Setenv("CORED_MCP_ENABLED", tt.flag)
		ts := authTestServer(t, tt.token)
		req, _ := http.NewRequest("POST", ts.URL+coredbridge.Endpoint+tt.query, strings.NewReader("{}"))
		if tt.auth != "" {
			req.Header.Set("Authorization", "Bearer "+tt.auth)
		}
		if tt.origin != "" {
			req.Header.Set("Origin", tt.origin)
		}
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		ts.Close()
		if res.StatusCode != tt.want {
			t.Errorf("%+v: %d", tt, res.StatusCode)
		}
	}
}
func TestCoredBridgeMCP(t *testing.T) {
	t.Setenv("CORED_MCP_ENABLED", "1")
	ts := authTestServer(t, "fixture", WithVersion("v1", "abcdef123", ""))
	defer ts.Close()
	c := ts.Client()
	c.Jar, _ = cookiejar.New(nil)
	u, _ := url.Parse(ts.URL)
	c.Jar.SetCookies(u, []*http.Cookie{{Name: CoreTokenCookie, Value: "fixture", Path: "/"}})
	ctx := t.Context()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + coredbridge.Endpoint, HTTPClient: c, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	call := func(name string, args any, fail bool) string {
		t.Helper()
		r, e := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil {
			t.Fatal(e)
		}
		if r.IsError != fail {
			t.Fatalf("%s got %+v", name, r.Content[0])
		}
		return r.Content[0].(*mcp.TextContent).Text
	}
	var v VersionInfo
	if err = json.Unmarshal([]byte(call("cored_version", map[string]any{}, false)), &v); err != nil || v.Commit != "abcdef1" {
		t.Fatal(err, v)
	}
	call("design_get", map[string]string{"repo": "test", "path": "../file.md"}, true)
	call("chat_get", map[string]string{"id": "a/b"}, true)
	if got := call("design_list", map[string]string{"q": "document"}, false); !strings.Contains(got, `"docs":[]`) {
		t.Error(got)
	}
	c.Jar.SetCookies(u, []*http.Cookie{{Name: CoreTokenCookie, Path: "/", MaxAge: -1}})
	if _, err = s.CallTool(ctx, &mcp.CallToolParams{Name: "cored_version"}); err == nil {
		t.Fatal("expected per-request auth")
	}
}
