// Command coredbridge connects CLI and stdio MCP clients to a cored MCP endpoint.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/coredbridge"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, in io.Reader, out, log io.Writer) error {
	f := flag.NewFlagSet("coredbridge", flag.ContinueOnError)
	f.SetOutput(log)
	addr := f.String("server", os.Getenv("CORED_ADDR"), "cored base URL (CORED_ADDR)")
	user := f.String("login-user", "", "login account instead of CORED_TOKEN")
	fd := f.Int("password-fd", -1, "read password from this file descriptor once")
	f.Usage = func() {
		fmt.Fprintln(log, "coredbridge [flags] tools | call NAME [JSON | @file | -] | mcp")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	args = f.Args()
	cli := &coredbridge.CLIBridge{Output: out}
	switch {
	case len(args) == 1 && (args[0] == "tools" || args[0] == "mcp"):
	case (len(args) == 2 || len(args) == 3) && args[0] == "call" && args[1] != "":
		cli.Tool = args[1]
		cli.Arguments = json.RawMessage("{}")
		if len(args) == 3 {
			if *fd == 0 && args[2] == "-" {
				return errors.New("cannot share stdin for password and arguments")
			}
			data, err := arguments(args[2], in)
			if err != nil {
				return err
			}
			cli.Arguments = data
		}
	default:
		f.Usage()
		return errors.New("invalid command")
	}
	base := strings.TrimRight(*addr, "/")
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()))) {
		return errors.New("use a cored base URL over loopback HTTP or TLS, without embedded credentials")
	}
	client := &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	if *user != "" {
		if *fd < 0 || *fd == 1 || *fd == 2 || (*fd == 0 && args[0] == "mcp") {
			return errors.New("login requires a dedicated --password-fd")
		}
		source := in
		if *fd != 0 {
			file := os.NewFile(uintptr(*fd), "password")
			if file == nil {
				return errors.New("invalid descriptor")
			}
			defer file.Close()
			source = file
		}
		raw, err := io.ReadAll(io.LimitReader(source, 65537))
		if err != nil || len(raw) > 65536 || len(bytes.TrimSpace(raw)) == 0 {
			return errors.New("invalid password input")
		}
		client.Jar, _ = cookiejar.New(nil)
		payload, _ := json.Marshal(map[string]string{"user": *user, "cred": strings.TrimRight(string(raw), "\r\n")})
		if err := account(ctx, client, base+"/v1/users/login", payload); err != nil {
			return err
		}
		defer func() {
			logout, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			if err := account(logout, client, base+"/v1/users/logout", nil); err != nil {
				fmt.Fprintln(log, "logout:", err)
			}
		}()
	} else if token := os.Getenv("CORED_TOKEN"); token != "" && *fd < 0 {
		client.Transport = bearer(token)
	} else {
		return errors.New("set CORED_TOKEN or supply --login-user and --password-fd")
	}
	m := mcp.NewClient(&mcp.Implementation{Name: "coredbridge", Version: "1"}, nil)
	session, err := m.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + coredbridge.Endpoint, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		return err
	}
	defer session.Close()
	if args[0] == "mcp" {
		return coredbridge.Serve(ctx, &coredbridge.MCPBridge{Session: session, Transport: &mcp.StdioTransport{}})
	}
	cli.Session = session
	return coredbridge.Serve(ctx, cli)
}

type bearer string

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}
func account(ctx context.Context, client *http.Client, endpoint string, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("%s: HTTP %d", req.URL.Path, res.StatusCode)
	}
	return nil
}
func arguments(arg string, in io.Reader) ([]byte, error) {
	var r io.Reader = strings.NewReader(arg)
	if arg == "-" {
		r = in
	} else if name, ok := strings.CutPrefix(arg, "@"); ok {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, (4<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 4<<20 || !json.Valid(data) || bytes.TrimSpace(data)[0] != '{' {
		return nil, errors.New("expected one JSON object up to 4 MiB")
	}
	return data, nil
}
