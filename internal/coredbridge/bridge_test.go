package coredbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestBridgeRoundTrip(t *testing.T) {
	ctx := t.Context()
	calls := make(chan string, 12)
	h := HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("X-Core-Subject") != "" {
			t.Error("wrong auth projection")
		}
		var b map[string]any
		if r.Method == "POST" {
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				t.Error(err)
			}
		}
		calls <- r.Method + " " + r.RequestURI
		w.Header().Set("Set-Cookie", "private=value")
		json.NewEncoder(w).Encode(map[string]any{"request": b})
	}), "1")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer fixture")
		r.Header.Set("X-Core-Subject", "untrusted")
		h.ServeHTTP(w, r)
	}))
	defer ts.Close()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, e := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	var out bytes.Buffer
	cli := &CLIBridge{Session: s, Output: &out}
	if e := Serve(ctx, cli); e != nil || !strings.Contains(out.String(), "design_apply") {
		t.Fatal(e, out.String())
	}
	for _, test := range []struct{ name, args, want string }{
		{"run_trace", `{"run":1}`, "GET /v1/workflows/runs/1/trace"},
		{"chat_list", `{"q":"a&b"}`, "GET /v1/chat/sessions?limit=25&q=a%26b"},
		{"chat_create", `{"scope":"demo"}`, "POST /v1/chat/sessions"},
		{"chat_get", `{"id":"sc-1","since":2}`, "GET /v1/chat/sessions/sc-1?since=2"},
		{"chat_send", `{"id":"sc-1","requestId":"unique","text":"first"}`, "POST /v1/chat/sessions/sc-1/messages?async=1"},
		{"design_get", `{"repo":"demo","path":"a/文.md"}`, "GET /v1/design-docs/demo/a/%E6%96%87.md"},
		{"design_apply", `{"repo":"demo","path":"x.md","content":"hello","reasonRef":"r","baseSha":""}`, "POST /v1/design-docs/apply"},
		{"design_apply", `{"repo":"demo","path":"x.md","content":"hello","reasonRef":"r","baseSha":"abc","commit":true}`, "POST /v1/design-docs/apply"},
	} {
		out.Reset()
		cli.Tool, cli.Arguments = test.name, []byte(test.args)
		if err := Serve(ctx, cli); err != nil {
			t.Fatal(test.name, err)
		}
		if got := <-calls; got != test.want {
			t.Errorf("%s want %s", got, test.want)
		}
		if strings.Contains(out.String(), "private") {
			t.Fatal("response header leaked")
		}
		if test.name == "design_apply" {
			var body struct{ Request map[string]any }
			if err := json.Unmarshal(out.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(body.Request["dryRun"], !strings.Contains(test.args, "commit")) || body.Request["subject"] != nil {
				t.Fatal(body)
			}
		}
	}
	// Same catalog and calls over a second MCP hop, as used by the stdio adapter.
	a, b := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, &MCPBridge{Session: s, Transport: a}) }()
	local, err := c.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := local.CallTool(ctx, &mcp.CallToolParams{Name: "cored_version", Arguments: map[string]any{}})
	if err != nil || reply.IsError {
		t.Fatal(err, reply)
	}
	if got := <-calls; got != "GET /v1/version" {
		t.Error(got)
	}
	local.Close()
	if err = <-done; err != nil {
		t.Error(err)
	}
}
func TestBridgeCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Serve(ctx, cancelled{}); err != nil {
		t.Fatal(err)
	}
}

type cancelled struct{}

func (cancelled) Name() string                  { return "cancelled" }
func (cancelled) Run(ctx context.Context) error { return fmt.Errorf("end: %w", ctx.Err()) }
