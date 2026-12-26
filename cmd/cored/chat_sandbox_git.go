package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// gitSandboxProvider is a read-only code repository Provider exposed to the
// sandbox through a loopback smart-HTTP gateway. The token never leaves cored.
type gitSandboxProvider struct {
	host         string
	owner        string
	repos        map[string]bool
	secretSource string
}

func (t *coredChatTools) loadGitProviders(ctx context.Context) []gitSandboxProvider {
	if t.objects == nil {
		return nil
	}
	objs, err := t.objects.List(ctx, schemelib.KindProvider, "global")
	if err != nil {
		return nil
	}
	var out []gitSandboxProvider
	for _, obj := range objs {
		if obj == nil || obj.Scope != "global" {
			continue
		}
		var doc struct {
			Spec struct {
				Enabled *bool `yaml:"enabled"`
				Auth    struct {
					Secret struct {
						Source string `yaml:"source"`
					} `yaml:"secret"`
				} `yaml:"auth"`
				Config struct {
					BaseURL      string   `yaml:"baseUrl"`
					Owner        string   `yaml:"owner"`
					Repositories []string `yaml:"repositories"`
				} `yaml:"config"`
			} `yaml:"spec"`
		}
		if yaml.Unmarshal(obj.Content, &doc) != nil || doc.Spec.Enabled != nil && !*doc.Spec.Enabled {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(doc.Spec.Config.BaseURL))
		if err != nil || u.Hostname() == "" || u.User != nil {
			continue
		}
		owner := strings.ToLower(strings.TrimSpace(doc.Spec.Config.Owner))
		secretSource := strings.TrimSpace(doc.Spec.Auth.Secret.Source)
		repos := map[string]bool{}
		for _, repo := range doc.Spec.Config.Repositories {
			if name := strings.ToLower(strings.TrimSpace(repo)); name != "" {
				repos[name] = true
			}
		}
		if owner == "" || len(repos) == 0 || !strings.HasPrefix(secretSource, "secret:") {
			continue
		}
		out = append(out, gitSandboxProvider{host: strings.ToLower(u.Hostname()), owner: owner, repos: repos, secretSource: secretSource})
	}
	return out
}

func (t *coredChatTools) ensureSandboxGitProxy(ctx context.Context) (string, []string) {
	if t.objects == nil || t.secrets == nil || t.workspaceRoot == "" {
		return "", nil
	}
	t.gitMu.Lock()
	defer t.gitMu.Unlock()
	if t.gitProxy != "" {
		return t.gitProxy, append([]string(nil), t.gitHosts...)
	}
	providers := t.loadGitProviders(ctx)
	if len(providers) == 0 {
		return "", nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil
	}
	hosts := map[string]bool{}
	for _, p := range providers {
		hosts[p.host] = true
	}
	t.gitProxy = "http://" + ln.Addr().String() + "/git/"
	for host := range hosts {
		t.gitHosts = append(t.gitHosts, host)
	}
	sort.Strings(t.gitHosts)
	srv := &http.Server{Handler: http.HandlerFunc(t.handleSandboxGit)}
	go func() { _ = srv.Serve(ln) }()
	return t.gitProxy, append([]string(nil), t.gitHosts...)
}

func (t *coredChatTools) prepareSandboxGit(ctx context.Context, ws string) {
	proxy, hosts := t.ensureSandboxGitProxy(ctx)
	if proxy == "" || len(hosts) == 0 {
		return
	}
	var b strings.Builder
	for _, host := range hosts {
		b.WriteString("[url \"" + proxy + host + "/\"]\n")
		b.WriteString("\tinsteadOf = https://" + host + "/\n")
		b.WriteString("\tinsteadOf = http://" + host + "/\n")
	}
	_ = os.WriteFile(filepath.Join(ws, ".home", ".gitconfig"), []byte(b.String()), 0o600)
}

func (t *coredChatTools) handleSandboxGit(w http.ResponseWriter, r *http.Request) {
	const prefix = "/git/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	host, upstream, ok := strings.Cut(rest, "/")
	if !ok || host == "" || upstream == "" || strings.Contains(upstream, "..") || strings.Contains(upstream, "//") {
		http.Error(w, "invalid repository", http.StatusForbidden)
		return
	}
	host = strings.ToLower(host)
	query := r.URL.Query()
	if strings.EqualFold(query.Get("service"), "git-receive-pack") || strings.Contains(upstream, "git-receive-pack") {
		http.Error(w, "read-only repository access", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	segments := strings.Split(upstream, "/")
	if len(segments) < 2 {
		http.Error(w, "invalid repository", http.StatusForbidden)
		return
	}
	owner := strings.ToLower(segments[0])
	repo := strings.ToLower(strings.TrimSuffix(segments[1], ".git"))
	var provider *gitSandboxProvider
	for _, p := range t.loadGitProviders(context.Background()) {
		if p.host != host || p.owner != owner || !p.repos[repo] {
			continue
		}
		copy := p
		provider = &copy
		break
	}
	if provider == nil {
		http.Error(w, "repository not allowed", http.StatusForbidden)
		return
	}
	token, err := t.secrets.Secret(strings.TrimPrefix(provider.secretSource, "secret:"))
	if err != nil || strings.TrimSpace(token) == "" {
		http.Error(w, "repository credential unavailable", http.StatusBadGateway)
		return
	}
	target := "https://" + host + "/" + upstream
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
	if err != nil {
		http.Error(w, "invalid upstream request", http.StatusBadGateway)
		return
	}
	for key, values := range r.Header {
		switch strings.ToLower(key) {
		case "connection", "proxy-connection", "authorization", "proxy-authorization", "cookie", "host", "content-length":
			continue
		}
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "upstream git unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for key, values := range resp.Header {
		switch strings.ToLower(key) {
		case "connection", "transfer-encoding", "content-length":
			continue
		}
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
