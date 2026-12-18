package connectopsmihomo

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sample() Source {
	return Source{Name: "test-mihomo", Mode: "cli", Port: 17890, Bind: "127.0.0.1", SecretRef: "secret:sample"}
}

const example = `external-controller: 0.0.0.0:9090
proxies:
 - {name: test, type: socks5, server: 192.0.2.1, port: 1080, interface-name: bad}
 - {name: test, type: socks5, server: 192.0.2.2, port: 1081}
 - {name: bad, type: http, server: 127.0.0.1, port: 8080}
`

func TestMihomoSubscription(t *testing.T) {
	nodes, count, e := nodesOnly([]byte(example))
	if count != 1 || e != nil || strings.Contains(string(nodes), "bad") || strings.Contains(string(nodes), "controller") {
		t.Fatal(count, e)
	}
	s := sample()
	if s.Validate() != nil {
		t.Fatal("valid settings rejected")
	}
	for _, url := range []string{"http://example.org/private", "https://localhost/private", "https://127.0.0.1/private", "https://[::1]/private", "https://u:private@example.org"} {
		if _, err := download(context.Background(), url); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("unsafe request")
		}
	}
	s.Bind = "10.0.0.10"
	if s.Validate() == nil {
		t.Fatal("LAN requires explicit allowlist")
	}
	s.Clients = []string{"10.0.0.11"}
	b, _ := config(s, "test.yaml")
	if s.Validate() != nil || !strings.Contains(string(b), "10.0.0.11/32") || strings.Contains(string(b), "secret:") {
		t.Fatal("bad config")
	}
	s.SecretRef = "https://example.org/private"
	if s.Validate() == nil {
		t.Fatal("accepted URL")
	}
}
func TestMihomoDocker(t *testing.T) {
	if os.Getenv("TEST_MIHOMO_DOCKER") != "1" {
		t.Skip("opt-in Docker integration")
	}
	s := sample()
	s.Mode = "docker"
	s.Name = fmt.Sprintf("test-%d", os.Getpid())
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	s.Port = l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	m, e := manager(ctx, s, dir, dir)
	if e != nil {
		t.Fatal(e)
	}
	nodes, _, _ := nodesOnly([]byte(example))
	cfg, _ := config(s, "nodes.yaml")
	for p, b := range map[string][]byte{"nodes.yaml": nodes, "config.yaml": cfg} {
		if e := atomicFile(filepath.Join(dir, p), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = m.validate(); e != nil {
		t.Fatal("check", e)
	}
	defer m.stop()
	if e = m.start(); e != nil {
		t.Fatal("start", e)
	}
	time.Sleep(2 * time.Second)
	if !m.alive() {
		t.Fatal("not running")
	}
	c, e := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", s.Port), 3*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	c.Close()
	if e = m.validate(); e != nil {
		t.Fatal("refresh check", e)
	}
}
