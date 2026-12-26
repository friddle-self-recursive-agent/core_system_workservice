package apiserver

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfacebridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

func surfaceTicketCookieName(id string) string { return "cored_surf_ticket_" + id }
func surfaceForwardCookiePrefix(id string) string {
	return "cored_surface_" + id + "_"
}

func surfaceProxyHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		ticket := strings.TrimSpace(r.URL.Query().Get("ticket"))
		if ticket != "" {
			http.SetCookie(w, &http.Cookie{
				Name: surfaceTicketCookieName(id), Value: ticket,
				Path: "/v1/surfaces/" + id + "/proxy/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
				MaxAge: 3600,
			})
		} else if c, err := r.Cookie(surfaceTicketCookieName(id)); err == nil {
			ticket = strings.TrimSpace(c.Value)
		}
		if ticket == "" {
			writeSurfaceError(w, surfaces.Errorf("permission_denied", "缺少界面票据"))
			return
		}
		prefix := "/v1/surfaces/" + id + "/proxy"
		rest := strings.TrimPrefix(r.URL.Path, prefix)
		if rest == "" {
			rest = "/"
		}
		q := r.URL.Query()
		q.Del("ticket")
		path := rest
		if enc := q.Encode(); enc != "" {
			path += "?" + enc
		}
		upgrade := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
		headers := map[string][]string{}
		for k, vs := range r.Header {
			if strings.EqualFold(k, "Host") || strings.EqualFold(k, "Accept-Encoding") || strings.EqualFold(k, "Cookie") {
				continue
			}
			if !upgrade && surfacebridge.IsHopHeader(k) {
				continue
			}
			headers[k] = append([]string(nil), vs...)
		}
		cookiePrefix := surfaceForwardCookiePrefix(id)
		var cookies []string
		for _, c := range r.Cookies() {
			if strings.HasPrefix(c.Name, cookiePrefix) {
				cookies = append(cookies, (&http.Cookie{Name: strings.TrimPrefix(c.Name, cookiePrefix), Value: c.Value}).String())
			}
		}
		if len(cookies) > 0 {
			headers["Cookie"] = []string{strings.Join(cookies, "; ")}
		}
		if upgrade {
			serveSurfaceWSProxy(d, w, r, id, ticket, path, headers)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		resp, err := d.o.surfaceBridge.Proxy(ctx, id, ticket, surfacebridge.ProxyRequest{
			Method: r.Method, Path: path, Headers: headers, Body: r.Body,
		})
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		defer resp.Body.Close()
		dst := w.Header()
		for k, vs := range resp.Headers {
			if surfacebridge.IsHopHeader(k) || strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "X-Frame-Options") || strings.EqualFold(k, "Set-Cookie") {
				continue
			}
			for _, v := range vs {
				dst.Add(k, v)
			}
		}
		for _, line := range resp.Headers.Values("Set-Cookie") {
			c, cerr := http.ParseSetCookie(line)
			if cerr != nil {
				continue
			}
			c.Name = cookiePrefix + c.Name
			c.Domain = ""
			c.Path = "/v1/surfaces/" + id + "/proxy/"
			c.SameSite = http.SameSiteLaxMode
			if r.TLS == nil {
				c.Secure = false
			}
			dst.Add("Set-Cookie", c.String())
		}
		w.WriteHeader(resp.Status)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		buf := make([]byte, 32*1024)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					return
				}
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
			}
			if rerr != nil {
				if rerr != io.EOF {
					log.Printf("surface proxy %s stream ended: %v", id, rerr)
				}
				return
			}
		}
	}
}

func writeRawResponse(conn net.Conn, status int, headers http.Header) error {
	text := http.StatusText(status)
	if text == "" {
		text = "Status"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "HTTP/1.1 %d %s\r\n", status, text)
	for k, vs := range headers {
		if strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Transfer-Encoding") {
			continue
		}
		for _, v := range vs {
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
	}
	b.WriteString("\r\n")
	_, err := io.WriteString(conn, b.String())
	return err
}

// serveSurfaceWSProxy relays a raw WebSocket connection through the web
// surface's local target using an SBP ws stream.
func serveSurfaceWSProxy(d *deps, w http.ResponseWriter, r *http.Request, id, ticket, path string, headers map[string][]string) {
	ctx, cancel := context.WithTimeout(r.Context(), 31*time.Minute)
	defer cancel()
	resp, err := d.o.surfaceBridge.ProxyWS(ctx, id, ticket, surfacebridge.ProxyRequest{Method: "GET", Path: path, Headers: headers})
	if err != nil {
		writeSurfaceError(w, err)
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		_ = resp.Conn.Close()
		writeSurfaceError(w, surfaces.Errorf("internal", "当前连接不支持 WebSocket 代理"))
		return
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		_ = resp.Conn.Close()
		return
	}
	if err := writeRawResponse(conn, resp.Status, resp.Headers); err != nil {
		_ = conn.Close()
		_ = resp.Conn.Close()
		return
	}
	if resp.Status != http.StatusSwitchingProtocols {
		_ = conn.Close()
		_ = resp.Conn.Close()
		return
	}
	go func() {
		_, _ = io.Copy(resp.Conn, rw.Reader)
		_ = resp.Conn.Close()
	}()
	_, _ = io.Copy(conn, resp.Conn)
	_ = conn.Close()
	_ = resp.Conn.Close()
}

func surfaceArtifactHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		ticket := strings.TrimSpace(r.URL.Query().Get("ticket"))
		if ticket != "" {
			http.SetCookie(w, &http.Cookie{
				Name: surfaceTicketCookieName(id), Value: ticket,
				Path: "/v1/surfaces/" + id + "/artifact/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
				MaxAge: 3600,
			})
		} else if c, err := r.Cookie(surfaceTicketCookieName(id)); err == nil {
			ticket = strings.TrimSpace(c.Value)
		}
		if ticket == "" {
			writeSurfaceError(w, surfaces.Errorf("permission_denied", "缺少界面票据"))
			return
		}
		prefix := "/v1/surfaces/" + id + "/artifact"
		rest := strings.TrimPrefix(r.URL.Path, prefix)
		if rest == "" {
			rest = "/"
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		resp, err := d.o.surfaceBridge.Artifact(ctx, id, ticket, rest)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		defer resp.Body.Close()
		dst := w.Header()
		for k, vs := range resp.Headers {
			if surfacebridge.IsHopHeader(k) || strings.EqualFold(k, "Content-Length") {
				continue
			}
			for _, v := range vs {
				dst.Add(k, v)
			}
		}
		w.WriteHeader(resp.Status)
		_, _ = io.Copy(w, resp.Body)
	}
}
