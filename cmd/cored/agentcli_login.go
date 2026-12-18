package main

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// A local spawn host may opt into a disposable CODEX_HOME by echoing the
// exact path it was offered. Never run login against a user's default profile
// or a path supplied by a remote worker.
type cliLogin struct {
	mu                                    sync.Mutex
	home, binary, session, loginURL, node string
	run                                   int64
	ready, closed                         bool
}

func (b *agentCLIBridge) newProfile() *cliLogin {
	p := &cliLogin{}
	u, err := url.Parse(b.url)
	if err != nil || u.User != nil || !net.ParseIP(u.Hostname()).IsLoopback() {
		return p
	}
	bin, err := exec.LookPath("codex")
	if err != nil || !filepath.IsAbs(bin) {
		return p
	}
	dir, err := os.MkdirTemp("", "cored-login-")
	if err != nil {
		return p
	}
	if os.WriteFile(filepath.Join(dir, "config.toml"), []byte("cli_auth_credentials_store = \"file\"\n"), 0600) != nil {
		_ = os.RemoveAll(dir)
		return p
	}
	p.home, p.binary = dir, bin
	return p
}

func (p *cliLogin) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.home != "" {
		_ = os.RemoveAll(p.home)
	}
}

func (p *cliLogin) command(ctx context.Context, key string, args ...string) bool {
	child, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(child, p.binary, args...)
	cmd.Dir = p.home
	// File-only storage; no parent tokens, console environment, keychain or
	// subprocess output enter the login protocol.
	cmd.Env = []string{"HOME=" + p.home, "CODEX_HOME=" + p.home, "PATH=" + os.Getenv("PATH")}
	if key != "" {
		cmd.Stdin = strings.NewReader(key + "\n")
	}
	return cmd.Run() == nil
}

func (p *cliLogin) probe(ctx context.Context) bool {
	if p.closed || p.home == "" {
		return false
	}
	info, err := os.Lstat(filepath.Join(p.home, "auth.json"))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0 &&
		p.command(ctx, "", "login", "status")
}

func (b *agentCLIBridge) endLogin(run int64, node string) {
	key := loginWaitKey(run, node)
	b.mu.Lock()
	p := b.logins[key]
	delete(b.logins, key)
	delete(b.loginWaits, key)
	b.mu.Unlock()
	if p != nil {
		p.close()
	}
}

func (b *agentCLIBridge) watchLogin(p *cliLogin) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for range t.C {
		if b.runs == nil {
			return
		}
		run, ok := b.runs.RunOf(p.run)
		if !ok || run.Status != workflow.RunSuspended || run.SuspendWhy != workflow.SuspendAgentCLI {
			b.endLogin(p.run, p.node)
			return
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		if !p.ready && p.probe(context.Background()) {
			p.ready = true
		}
		ready := p.ready
		p.mu.Unlock()
		if ready {
			// The spawn host watches the same profile and continues the same
			// session. Authentication is not evidence of task completion.
			b.mu.Lock()
			if b.logins[loginWaitKey(p.run, p.node)] == p {
				delete(b.loginWaits, loginWaitKey(p.run, p.node))
			}
			b.mu.Unlock()
			// Keep watching for a terminal run so an external termination also clears credentials.
			t.Reset(15 * time.Second)
		}
	}
}

func (b *agentCLIBridge) loginFor(run workflow.RunRecord) *cliLogin {
	if run.Status != workflow.RunSuspended || run.SuspendWhy != workflow.SuspendAgentCLI || run.SessionID == "" {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for key, p := range b.logins {
		if p.run == run.Run && p.session == run.SessionID && !b.loginWaits[key].IsZero() {
			return p
		}
	}
	return nil
}

func (b *agentCLIBridge) LoginChallenge(run workflow.RunRecord) (string, bool) {
	p := b.loginFor(run)
	if p == nil {
		return "", false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.ready {
		return "", false
	}
	return p.loginURL, p.home != ""
}

func (b *agentCLIBridge) LoginWithKey(ctx context.Context, run workflow.RunRecord, value string) error {
	failed := fmt.Errorf("Codex login unavailable")
	if b.runs == nil || strings.ContainsAny(value, "\r\n\x00") || strings.TrimSpace(value) == "" {
		return failed
	}
	current, ok := b.runs.RunOf(run.Run)
	if !ok || current.SessionID != run.SessionID {
		return failed
	}
	p := b.loginFor(current)
	if p == nil {
		return failed
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.ready || p.home == "" || p.probe(ctx) {
		return failed
	}
	if !p.command(ctx, value, "login", "--with-api-key") || !p.probe(ctx) {
		return failed
	}
	p.ready = true
	return nil
}
