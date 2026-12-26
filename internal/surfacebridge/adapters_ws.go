package surfacebridge

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// WS upgrades a WebSocket connection to the web surface's local target and
// returns the raw tunnel after the target's HTTP upgrade response.
func (s *webSurface) WS(ctx context.Context, req HTTPRequest) (WSUpgrade, error) {
	ref, err := url.Parse(req.Path)
	if err != nil {
		return WSUpgrade{}, fmt.Errorf("ws path 不可解析: %w", err)
	}
	u := *s.base
	u.Path = joinURLPath(s.base.Path, ref.Path)
	u.RawQuery = ref.RawQuery
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	addr := net.JoinHostPort(u.Hostname(), port)
	if err := enforceLoopbackAddr(addr); err != nil {
		return WSUpgrade{}, err
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	if u.Scheme == "https" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return WSUpgrade{}, fmt.Errorf("连接 %s 失败: %w", addr, err)
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	headers := HeaderFromList(req.Headers)
	var b strings.Builder
	fmt.Fprintf(&b, "GET %s HTTP/1.1\r\n", path)
	hasHost := false
	rewroteOrigin := false
	targetOrigin := u.Scheme + "://" + u.Host
	for k, vs := range headers {
		if strings.EqualFold(k, "Host") {
			hasHost = true
		}
		if strings.EqualFold(k, "Accept-Encoding") || strings.EqualFold(k, "Proxy-Connection") ||
			strings.EqualFold(k, "Proxy-Authorization") || strings.EqualFold(k, "Content-Length") {
			continue
		}
		if strings.EqualFold(k, "Origin") {
			if !rewroteOrigin {
				fmt.Fprintf(&b, "Origin: %s\r\n", targetOrigin)
				rewroteOrigin = true
			}
			continue
		}
		for _, v := range vs {
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
	}
	if !hasHost {
		fmt.Fprintf(&b, "Host: %s\r\n", u.Host)
	}
	b.WriteString("\r\n")
	if _, err := conn.Write([]byte(b.String())); err != nil {
		_ = conn.Close()
		return WSUpgrade{}, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet, URL: &u})
	if err != nil {
		_ = conn.Close()
		return WSUpgrade{}, fmt.Errorf("读取升级响应失败: %w", err)
	}
	return WSUpgrade{Status: resp.StatusCode, Headers: resp.Header.Clone(), Conn: &bufferedConn{Conn: conn, r: br}}, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
