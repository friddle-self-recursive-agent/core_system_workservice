package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
)

// The worker endpoint and credentials never fall back to an operator profile.
func (a *app) workerContext(args []string) int {
	fail := func(s string) int { fmt.Fprintln(a.err, s); return 1 }
	if len(args) == 0 {
		return fail("corectl context self | find <term> | search <term> | get <ref> | expand <ref> [selector] [byte-offset] | diff")
	}
	in := workcontext.Request{Op: args[0]}
	switch in.Op {
	case "self", "diff":
		if len(args) != 1 {
			return fail("unexpected argument")
		}
	case "find", "search", "get", "expand":
		if len(args) < 2 || len(args) > 4 || (in.Op == "find" || in.Op == "search") && len(args) != 2 {
			return fail("expected a term or reference")
		}
		in.Ref = args[1]
		if len(args) >= 3 {
			in.Selector = args[2]
		}
		if len(args) == 4 {
			offset, err := strconv.Atoi(args[3])
			if err != nil || offset < 0 {
				return fail("invalid byte offset")
			}
			in.Offset = offset
		}
	default:
		return fail("unknown context operation")
	}
	u, err := url.Parse(os.Getenv("CORED_CONTEXT_ADDR"))
	token := os.Getenv("CORED_CONTEXT_TOKEN")
	if err != nil || u.Host == "" || u.User != nil || token == "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
		return fail("requires CORED_CONTEXT_ADDR (HTTPS) and a worker lease")
	}
	b, _ := json.Marshal(in)
	method, endpoint := http.MethodPost, strings.TrimRight(u.String(), "/")+workcontext.Endpoint
	if in.Op == "get" {
		q := url.Values{"ref": {in.Ref}, "selector": {in.Selector}, "offset": {strconv.Itoa(in.Offset)}}
		method, endpoint, b = http.MethodGet, endpoint+"?"+q.Encode(), nil
	}
	req, err := http.NewRequest(method, endpoint, bytes.NewReader(b))
	if err != nil {
		return fail("invalid context endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := *a.hc
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return fail("context endpoint unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fail(fmt.Sprintf("context request failed (HTTP %d)", resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil || !json.Valid(raw) {
		return fail("invalid context response")
	}
	fmt.Fprintln(a.out, string(bytes.TrimSpace(raw)))
	return 0
}
