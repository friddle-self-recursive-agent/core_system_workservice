package coredbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const Endpoint = "/v1/mcp"

// HTTP returns a stateless MCP transport. The caller MUST protect the transport
// with the same authentication gate as api. The fixed, typed tools below enter
// api again so the target method's authorization, visibility and audit all run.
func HTTP(api http.Handler, version string) http.Handler {
	if version == "" {
		version = "dev"
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "CoredBridge", Version: version}, nil)
	register(s, api)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 4 << 20, PropagateRequestCancellation: true,
	})
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			http.Error(w, "unexpected query", 400)
			return
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, r)))
	}))
}

type callerKey struct{}
type target struct {
	uri  string
	body any
}

func read(uri string) (target, error)            { return target{uri: uri}, nil }
func write(uri string, body any) (target, error) { return target{uri, body}, nil }

type page struct {
	Query  string `json:"q,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 100 (default 25)"`
}

func (p page) values() url.Values {
	if p.Limit == 0 {
		p.Limit = 25
	}
	v := url.Values{"limit": {strconv.Itoa(p.Limit)}}
	if p.Cursor != "" {
		v.Set("cursor", p.Cursor)
	}
	if p.Query != "" {
		v.Set("q", p.Query)
	}
	return v
}

type docRef struct {
	Repo string `json:"repo"`
	Path string `json:"path" jsonschema:"Repository-relative Markdown path"`
}

func segment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\%?#\x00\r\n")
}
func (d docRef) valid() bool {
	if !segment(d.Repo) || d.Repo == "draft" || d.Repo == "history" || path.Clean(d.Path) != d.Path || !strings.HasSuffix(d.Path, ".md") {
		return false
	}
	for _, part := range strings.Split(d.Path, "/") {
		if !segment(part) {
			return false
		}
	}
	return true
}

func register(s *mcp.Server, api http.Handler) {
	const sessions = "/v1/chat/sessions"
	const docs = "/v1/design-docs"
	tool(s, api, "cored_version", "Read the running cored build.", true, func(struct{}) (target, error) { return read("/v1/version") })
	tool(s, api, "cored_me", "Read the authenticated account.", true, func(struct{}) (target, error) { return read("/v1/users/me") })
	tool(s, api, "run_trace", "Read the trace and outcome of one workflow run.", true, func(a struct {
		Run int64 `json:"run"`
	}) (target, error) {
		if a.Run <= 0 {
			return target{}, errors.New("positive run number required")
		}
		return read("/v1/workflows/runs/" + strconv.FormatInt(a.Run, 10) + "/trace")
	})
	tool(s, api, "chat_list", "List visible chat sessions by search text.", true, func(a page) (target, error) {
		return read(sessions + "?" + a.values().Encode())
	})
	tool(s, api, "chat_get", "Read one chat transcript, optionally since an event sequence.", true, func(a struct {
		ID    string `json:"id"`
		Since int    `json:"since,omitempty"`
	}) (target, error) {
		if !segment(a.ID) || a.Since < 0 {
			return target{}, errors.New("invalid session or sequence")
		}
		return read(sessions + "/" + url.PathEscape(a.ID) + "?since=" + strconv.Itoa(a.Since))
	})
	tool(s, api, "chat_create", "Create a chat in a system scope. Does not send a message.", false, func(a struct {
		Scope    string `json:"scope"`
		AgentRef string `json:"agentRef,omitempty"`
	}) (target, error) {
		if !segment(a.Scope) {
			return target{}, errors.New("scope required")
		}
		return write(sessions, a)
	})
	tool(s, api, "chat_send", "Send asynchronously. Reuse requestId for retries and check chat_get for a reply.", false, func(a struct {
		ID        string `json:"id"`
		Text      string `json:"text"`
		RequestID string `json:"requestId"`
	}) (target, error) {
		if !segment(a.ID) || strings.TrimSpace(a.Text) == "" || strings.TrimSpace(a.RequestID) == "" {
			return target{}, errors.New("session, text and requestId required")
		}
		return write(sessions+"/"+url.PathEscape(a.ID)+"/messages?async=1", map[string]string{"text": a.Text, "requestId": a.RequestID})
	})
	tool(s, api, "design_list", "Search visible design documents by repository and path.", true, func(a struct {
		page
		Repo string `json:"repo,omitempty"`
	}) (target, error) {
		v := a.values()
		if a.Repo != "" {
			v.Set("repo", a.Repo)
		}
		return read(docs + "?" + v.Encode())
	})
	tool(s, api, "design_get", "Read a design document and its base SHA.", true, func(a docRef) (target, error) {
		if !a.valid() {
			return target{}, errors.New("invalid repository or document path")
		}
		u := url.URL{Path: docs + "/" + a.Repo + "/" + a.Path}
		return read(u.RequestURI())
	})
	tool(s, api, "design_apply", "Preview a design change. Set commit=true only to submit an authorized change. Use empty baseSha only for creation.", false, func(a struct {
		docRef
		BaseSHA   string `json:"baseSha"`
		Content   string `json:"content"`
		ReasonRef string `json:"reasonRef"`
		Commit    bool   `json:"commit,omitempty"`
	}) (target, error) {
		if !a.valid() || strings.TrimSpace(a.Content) == "" || strings.TrimSpace(a.ReasonRef) == "" {
			return target{}, errors.New("invalid document, content or reasonRef")
		}
		return write(docs+"/apply", map[string]any{"repo": a.Repo, "path": a.Path, "content": a.Content, "baseSha": a.BaseSHA, "reasonRef": a.ReasonRef, "dryRun": !a.Commit, "fieldManager": "coredbridge"})
	})
}

func tool[T any](s *mcp.Server, api http.Handler, name, desc string, ro bool, build func(T) (target, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: desc, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: ro}},
		func(ctx context.Context, _ *mcp.CallToolRequest, input T) (*mcp.CallToolResult, any, error) {
			t, err := build(input)
			if err != nil {
				return nil, nil, err
			}
			r, ok := ctx.Value(callerKey{}).(*http.Request)
			if !ok {
				return nil, nil, errors.New("no authenticated request")
			}
			result, err := t.run(ctx, api, r)
			return result, nil, err
		})
}

// Buffer only the API's JSON body, never relay headers or cookies to a tool.
type response struct {
	header http.Header
	status int
	body   bytes.Buffer
	large  bool
}

func (w *response) Header() http.Header { return w.header }
func (w *response) WriteHeader(n int) {
	if w.status == 0 {
		w.status = n
	}
}
func (w *response) Write(b []byte) (int, error) {
	w.WriteHeader(200)
	if w.large || len(b) > (8<<20)-w.body.Len() {
		w.large = true
		return 0, errors.New("response too large")
	}
	return w.body.Write(b)
}

func (t target) run(ctx context.Context, api http.Handler, caller *http.Request) (*mcp.CallToolResult, error) {
	method := http.MethodGet
	var buf bytes.Buffer
	if t.body != nil {
		method = http.MethodPost
		if err := json.NewEncoder(&buf).Encode(t.body); err != nil {
			return nil, err
		}
	}
	r, err := http.NewRequestWithContext(ctx, method, t.uri, &buf)
	if err != nil {
		return nil, err
	}
	r.Host, r.RemoteAddr, r.TLS = caller.Host, caller.RemoteAddr, caller.TLS
	r.RequestURI = r.URL.RequestURI()
	for _, h := range []string{"Authorization", "Cookie"} {
		r.Header[h] = caller.Header.Values(h)
	}
	r.Header.Set("Content-Type", "application/json")
	w := &response{header: make(http.Header)}
	api.ServeHTTP(w, r)
	if w.large {
		return nil, errors.New("response too large, use a cursor or since")
	}
	if w.status < 200 || w.status >= 300 {
		return nil, fmt.Errorf("cored HTTP %d: %s", w.status, http.StatusText(w.status))
	}
	if !json.Valid(w.body.Bytes()) {
		return nil, errors.New("expected a JSON response from cored")
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: w.body.String()}}}, nil
}
