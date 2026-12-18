// Package connectopsmihomo provisions an HTTP proxy from a subscription-backed Provider.
package connectopsmihomo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const Connector = "ConnectorOps/global/connectops-mihomo"
const Release = "v1.19.35"
const limit = 4 << 20

var Name = regexp.MustCompile("^[a-z][a-z0-9-]{0,38}[a-z0-9]$")
var secret = regexp.MustCompile("^secret:[A-Za-z0-9_.-]{1,100}$")

type Source struct {
	Name      string
	Mode      string
	SecretRef string
	Port      int
	Bind      string
	Clients   []string
}

func (s Source) Validate() error {
	if !Name.MatchString(s.Name) || (s.Mode != "docker" && s.Mode != "cli") || !secret.MatchString(s.SecretRef) || s.Port < 1024 || s.Port > 65535 {
		return errors.New("需要有效名称、docker 或 cli、Secret 引用及非特权端口")
	}
	ip, e := netip.ParseAddr(s.Bind)
	if e != nil || !ip.Is4() || !(ip.IsLoopback() || ip.IsPrivate()) {
		return errors.New("只允许本机回环或私有 IPv4 地址")
	}
	if !ip.IsLoopback() && len(s.Clients) == 0 {
		return errors.New("内网监听必须指定允许的客户端")
	}
	for _, raw := range s.Clients {
		a, e := netip.ParseAddr(raw)
		if e != nil || !a.Is4() || !a.IsPrivate() {
			return errors.New("仅接受明确的内网客户端 IP")
		}
	}
	return nil
}

func (s Source) Endpoint() string { return fmt.Sprintf("http://%s:%d", s.Bind, s.Port) }

// Pin each dial to a checked address. Neither a redirect nor DNS rebinding may
// turn a subscription into a request to the control plane.
func safeDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, errors.New("无法解析订阅主机")
	}
	dial := net.Dialer{Timeout: 8 * time.Second}
	for _, a := range ips {
		a = a.Unmap()
		if !a.IsGlobalUnicast() || a.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(a) {
			continue
		}
		c, e := dial.DialContext(ctx, network, net.JoinHostPort(a.String(), port))
		if e == nil {
			return c, nil
		}
	}
	return nil, errors.New("订阅主机不可达")
}

func download(ctx context.Context, raw string) ([]byte, error) {
	u, e := url.Parse(strings.TrimSpace(raw))
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("订阅 Secret 需要 HTTPS 地址")
	}
	client := http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{DialContext: safeDial, DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if e != nil {
		return nil, errors.New("订阅请求无效")
	}
	req.Header.Set("User-Agent", "mihomo/"+strings.TrimPrefix(Release, "v"))
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("订阅下载失败，请检查线路或 Secret")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("订阅服务返回 HTTP %d", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil || len(b) > limit {
		return nil, errors.New("订阅读取失败或超过 4 MiB")
	}
	return b, nil
}

// Never run a subscription as a full config. In particular it cannot specify a
// controller, script, DNS override, external UI, listener or routing policy.
func nodesOnly(raw []byte) ([]byte, int, error) {
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if len(raw) > limit || yaml.Unmarshal(raw, &doc) != nil || len(doc.Proxies) == 0 || len(doc.Proxies) > 4096 {
		return nil, 0, errors.New("需要包含 1–4096 个代理节点的 Clash/Mihomo YAML")
	}
	var clean []map[string]any
	seen := map[string]bool{}
	for _, n := range doc.Proxies {
		name, _ := n["name"].(string)
		typ, _ := n["type"].(string)
		host, _ := n["server"].(string)
		if name == "" || typ == "" || host == "" || seen[name] || typ == "direct" || typ == "reject" || typ == "dns" {
			continue
		}
		if a, e := netip.ParseAddr(host); e == nil && (!a.IsGlobalUnicast() || a.IsPrivate()) {
			continue
		}
		if strings.ContainsAny(host, "/\\@") || strings.EqualFold(host, "localhost") {
			continue
		}
		for _, k := range []string{"interface-name", "routing-mark", "dialer-proxy", "ip-version", "private-key-path", "certificate", "private-key-file"} {
			delete(n, k)
		}
		seen[name] = true
		clean = append(clean, n)
	}
	if len(clean) == 0 {
		return nil, 0, errors.New("订阅没有可使用的代理节点")
	}
	out, err := yaml.Marshal(map[string]any{"proxies": clean})
	if err != nil {
		return nil, 0, errors.New("无法编码订阅节点")
	}
	return out, len(clean), nil
}

func config(s Source, filename string) ([]byte, error) {
	ips := []string{"127.0.0.1/32", s.Bind + "/32"}
	for _, ip := range s.Clients {
		ips = append(ips, ip+"/32")
	}
	conf := map[string]any{
		"port": s.Port, "mode": "rule", "log-level": "silent", "ipv6": false,
		"allow-lan": s.Bind != "127.0.0.1", "bind-address": s.Bind, "lan-allowed-ips": ips,
		"proxy-providers": map[string]any{"nodes": map[string]any{"type": "file", "path": "./" + filename}},
		"proxy-groups":    []any{map[string]any{"name": "upstream", "type": "url-test", "use": []string{"nodes"}, "url": "https://www.gstatic.com/generate_204", "interval": 600, "lazy": false, "tolerance": 80}},
		"rules":           []string{"MATCH,upstream"},
	}
	if s.Mode == "docker" && s.Bind == "127.0.0.1" {
		conf["allow-lan"] = true
		conf["bind-address"] = "*"
		delete(conf, "lan-allowed-ips")
	}
	return yaml.Marshal(conf)
}
func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
