package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const (
	sandboxDefaultTimeout = 120 * time.Second
	sandboxMaxTimeout     = 600 * time.Second
	sandboxOutputLimit    = 64 << 10
	sandboxReadLimit      = 256 << 10
	sandboxFetchLimit     = 2 << 20
)

type networkProxy struct {
	HTTP    string
	HTTPS   string
	NoProxy []string
}

// networkProxyFromProviders reads the first enabled global network Provider
// declaring an HTTP proxy. Credentials in proxy URLs are not accepted.
func (t *coredChatTools) networkProxy(ctx context.Context) networkProxy {
	if t.objects == nil {
		return networkProxy{}
	}
	objects, err := t.objects.List(ctx, schemelib.KindProvider, "global")
	if err != nil {
		return networkProxy{}
	}
	for _, obj := range objects {
		if obj == nil || obj.Scope != "global" {
			continue
		}
		var doc struct {
			Spec struct {
				Kind   string `yaml:"kind"`
				Type   string `yaml:"type"`
				Config struct {
					Proxy struct {
						HTTP    string `yaml:"http"`
						HTTPS   string `yaml:"https"`
						NoProxy any    `yaml:"noProxy"`
					} `yaml:"proxy"`
				} `yaml:"config"`
			} `yaml:"spec"`
		}
		if yaml.Unmarshal(obj.Content, &doc) != nil {
			continue
		}
		if strings.TrimSpace(doc.Spec.Kind) != "network" && strings.TrimSpace(doc.Spec.Type) != "network" {
			continue
		}
		clean := func(raw string) string {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				return ""
			}
			u, err := url.Parse(raw)
			if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil {
				return ""
			}
			return u.String()
		}
		p := networkProxy{HTTP: clean(doc.Spec.Config.Proxy.HTTP), HTTPS: clean(doc.Spec.Config.Proxy.HTTPS)}
		if p.HTTP == "" && p.HTTPS == "" {
			continue
		}
		switch list := doc.Spec.Config.Proxy.NoProxy.(type) {
		case string:
			p.NoProxy = splitList(list)
		case []any:
			for _, item := range list {
				if s, ok := item.(string); ok {
					p.NoProxy = append(p.NoProxy, strings.TrimSpace(s))
				}
			}
		case []string:
			p.NoProxy = append(p.NoProxy, list...)
		}
		return p
	}
	return networkProxy{}
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (t *coredChatTools) workspace(sessionID string) (string, error) {
	if t.workspaceRoot == "" || sessionID == "" || strings.ContainsAny(sessionID, "/\\") || sessionID == "." || sessionID == ".." {
		return "", errors.New("会话沙箱未配置或会话编号无效")
	}
	dir := filepath.Join(t.workspaceRoot, sessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("无法创建会话沙箱: %w", err)
	}
	return dir, nil
}

func (t *coredChatTools) sandboxEnv(ctx context.Context, ws string) []string {
	bin := filepath.Join(ws, ".bin")
	env := []string{
		"HOME=" + filepath.Join(ws, ".home"),
		"USER=sandbox",
		"PATH=" + bin + ":/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=C.UTF-8", "LC_ALL=C.UTF-8", "TERM=dumb",
		"TMPDIR=" + filepath.Join(ws, ".tmp"),
	}
	for _, d := range []string{filepath.Join(ws, ".home"), filepath.Join(ws, ".tmp"), bin} {
		_ = os.MkdirAll(d, 0o700)
	}
	ensureSandboxDownloaders(bin)
	t.prepareSandboxGit(ctx, ws)
	if p := t.networkProxy(ctx); p.HTTP != "" || p.HTTPS != "" {
		proxy := p.HTTPS
		if proxy == "" {
			proxy = p.HTTP
		}
		env = append(env, "HTTP_PROXY="+proxy, "HTTPS_PROXY="+proxy, "http_proxy="+proxy, "https_proxy="+proxy)
		if len(p.NoProxy) > 0 {
			no := strings.Join(p.NoProxy, ",")
			env = append(env, "NO_PROXY="+no, "no_proxy="+no)
		}
	}
	return env
}

func (t *coredChatTools) sandboxExec(ctx context.Context, sessionID string, args map[string]any) (string, error) {
	command := strings.TrimSpace(stringOf(args["command"]))
	if command == "" {
		return jsonErrorText("缺少 command"), nil
	}
	ws, err := t.workspace(sessionID)
	if err != nil {
		return "", err
	}
	timeout := time.Duration(chatArgInt(args, "timeout_seconds", int(sandboxDefaultTimeout/time.Second))) * time.Second
	if timeout <= 0 {
		timeout = sandboxDefaultTimeout
	}
	if timeout > sandboxMaxTimeout {
		timeout = sandboxMaxTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	shell := "/bin/sh"
	if _, statErr := os.Stat("/usr/bin/bash"); statErr == nil {
		shell = "/usr/bin/bash"
	}
	cmd := exec.CommandContext(runCtx, shell, "-c", command)
	cmd.Dir = ws
	cmd.Env = t.sandboxEnv(runCtx, ws)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, limit: sandboxOutputLimit + 1}
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: sandboxOutputLimit + 1}
	start := time.Now()
	runErr := cmd.Run()
	exitCode := 0
	if runErr != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else if runCtx.Err() != nil {
			exitCode = 124
		}
	}
	result := map[string]any{
		"cwd": ws, "exit_code": exitCode,
		"stdout":     clipUTF8(stdout.String(), sandboxOutputLimit),
		"stderr":     clipUTF8(stderr.String(), sandboxOutputLimit),
		"elapsed_ms": time.Since(start).Milliseconds(),
	}
	if runCtx.Err() == context.DeadlineExceeded {
		result["timeout"] = true
	}
	out, _ := json.Marshal(result)
	return string(out), nil
}

type limitedWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	room := w.limit - w.buf.Len()
	if room > 0 {
		if len(p) > room {
			_, _ = w.buf.Write(p[:room])
		} else {
			_, _ = w.buf.Write(p)
		}
	}
	// Report everything consumed so the child does not fail on a short write.
	return len(p), nil
}

func clipUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && cut < len(s) && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "\n…（输出截断）"
}

func sandboxPath(ws, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || filepath.IsAbs(raw) || strings.Contains(raw, "\x00") {
		return "", errors.New("需要沙箱工作区内的相对路径")
	}
	clean := filepath.Clean(raw)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", errors.New("路径不能离开沙箱工作区")
	}
	return filepath.Join(ws, clean), nil
}

func (t *coredChatTools) sandboxFileRead(ctx context.Context, sessionID string, args map[string]any) (string, error) {
	ws, err := t.workspace(sessionID)
	if err != nil {
		return "", err
	}
	path, err := sandboxPath(ws, stringOf(args["path"]))
	if err != nil {
		return jsonErrorText(err.Error()), nil
	}
	limit := chatArgInt(args, "max_bytes", 64<<10)
	if limit <= 0 || limit > sandboxReadLimit {
		limit = sandboxReadLimit
	}
	f, err := os.Open(path)
	if err != nil {
		return jsonErrorText("文件不可读或不存在"), nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return jsonErrorText("文件读取失败"), nil
	}
	truncated := len(data) > limit
	if truncated {
		data = data[:limit]
	}
	out, _ := json.Marshal(map[string]any{"path": stringOf(args["path"]), "content": string(data), "truncated": truncated, "bytes": len(data)})
	return string(out), nil
}

func (t *coredChatTools) sandboxFileWrite(ctx context.Context, sessionID string, args map[string]any) (string, error) {
	ws, err := t.workspace(sessionID)
	if err != nil {
		return "", err
	}
	path, err := sandboxPath(ws, stringOf(args["path"]))
	if err != nil {
		return jsonErrorText(err.Error()), nil
	}
	content := stringOf(args["content"])
	if len(content) > 4<<20 {
		return jsonErrorText("写入内容超过 4 MiB"), nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return jsonErrorText("无法创建目录"), nil
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return jsonErrorText("写入失败"), nil
	}
	out, _ := json.Marshal(map[string]any{"path": stringOf(args["path"]), "bytes": len(content)})
	return string(out), nil
}

func (t *coredChatTools) webFetch(ctx context.Context, sessionID string, args map[string]any) (string, error) {
	raw := strings.TrimSpace(stringOf(args["url"]))
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" || u.User != nil {
		return jsonErrorText("需要有效的 http(s) URL"), nil
	}
	method := strings.ToUpper(strings.TrimSpace(stringOf(args["method"])))
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodPost {
		return jsonErrorText("仅支持 GET 或 POST"), nil
	}
	var body io.Reader
	if s := stringOf(args["body"]); s != "" {
		body = strings.NewReader(s)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, raw, body)
	if err != nil {
		return jsonErrorText("无法构建请求"), nil
	}
	if headers, ok := args["headers"].(map[string]any); ok {
		for k, v := range headers {
			if strings.TrimSpace(k) != "" {
				req.Header.Set(k, stringOf(v))
			}
		}
	}
	transport := &http.Transport{}
	if p := t.networkProxy(ctx); p.HTTPS != "" || p.HTTP != "" {
		proxy := p.HTTPS
		if proxy == "" {
			proxy = p.HTTP
		}
		if pu, perr := url.Parse(proxy); perr == nil {
			transport.Proxy = http.ProxyURL(pu)
		}
	}
	client := &http.Client{Timeout: 60 * time.Second, Transport: transport}
	res, err := client.Do(req)
	if err != nil {
		return jsonErrorText("请求失败: " + err.Error()), nil
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, sandboxFetchLimit+1))
	if err != nil {
		return jsonErrorText("响应读取失败"), nil
	}
	truncated := len(data) > sandboxFetchLimit
	if truncated {
		data = data[:sandboxFetchLimit]
	}
	result := map[string]any{"status": res.StatusCode, "content_type": res.Header.Get("Content-Type"), "bytes": len(data), "truncated": truncated}
	if media := strings.ToLower(res.Header.Get("Content-Type")); strings.Contains(media, "text") || strings.Contains(media, "json") || strings.Contains(media, "xml") {
		result["body"] = clipUTF8(string(data), 32<<10)
	}
	if saved := strings.TrimSpace(stringOf(args["save_to"])); saved != "" {
		if ws, werr := t.workspace(sessionID); werr == nil {
			if path, perr := sandboxPath(ws, saved); perr == nil {
				if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr == nil {
					if writeErr := os.WriteFile(path, data, 0o600); writeErr == nil {
						result["saved_to"] = saved
					}
				}
			}
		}
	}
	out, _ := json.Marshal(result)
	return string(out), nil
}

func jsonErrorText(msg string) string {
	b, _ := json.Marshal(map[string]any{"error": msg})
	return string(b)
}

var _ = sessionchat.ChatToolResultClip

// ensureSandboxDownloaders provides wget/curl shims in deployments whose
// runtime image does not ship them. They use the sandbox proxy environment.
func ensureSandboxDownloaders(bin string) {
	wget := `#!/usr/bin/env python3
import os, sys, urllib.request, urllib.parse
args = sys.argv[1:]
out = None
url = None
i = 0
while i < len(args):
    a = args[i]
    if a in ('-O', '--output-document') and i + 1 < len(args):
        out = args[i + 1]; i += 2
    elif a in ('-q', '--quiet'):
        i += 1
    elif a in ('-P', '--directory-prefix') and i + 1 < len(args):
        i += 2
    elif a.startswith('-'):
        i += 1
    else:
        url = a; i += 1
if not url:
    sys.stderr.write('wget: missing URL\n'); sys.exit(2)
try:
    req = urllib.request.Request(url, headers={'User-Agent': 'Wget/1.0'})
    with urllib.request.urlopen(req, timeout=60) as r:
        data = r.read()
except Exception as e:
    sys.stderr.write('wget: %s\n' % e); sys.exit(1)
if out is None:
    out = os.path.basename(urllib.parse.urlparse(url).path) or 'index.html'
if out == '-':
    sys.stdout.buffer.write(data)
else:
    open(out, 'wb').write(data)
`
	curl := `#!/usr/bin/env python3
import os, sys, urllib.request, urllib.parse
args = sys.argv[1:]
out = None
url = None
method = None
headers = {}
data = None
i = 0
while i < len(args):
    a = args[i]
    if a in ('-o', '--output') and i + 1 < len(args):
        out = args[i + 1]; i += 2
    elif a == '-O':
        out = '__remote__'; i += 1
    elif a in ('-H', '--header') and i + 1 < len(args):
        k, _, v = args[i + 1].partition(':'); headers[k.strip()] = v.strip(); i += 2
    elif a in ('-X', '--request') and i + 1 < len(args):
        method = args[i + 1].upper(); i += 2
    elif a in ('-d', '--data', '--data-raw') and i + 1 < len(args):
        data = args[i + 1].encode(); i += 2
    elif a in ('-s', '-S', '-L', '-f', '-fsSL', '-sS', '-fs', '-sSL'):
        i += 1
    elif a.startswith('-'):
        i += 1
    else:
        url = a; i += 1
if not url:
    sys.stderr.write('curl: missing URL\n'); sys.exit(2)
try:
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    with urllib.request.urlopen(req, timeout=60) as r:
        body = r.read()
except urllib.error.HTTPError as e:
    sys.stderr.write('curl: HTTP %d\n' % e.code); sys.exit(22)
except Exception as e:
    sys.stderr.write('curl: %s\n' % e); sys.exit(1)
if out == '__remote__':
    out = os.path.basename(urllib.parse.urlparse(url).path) or 'index.html'
if out and out != '-':
    open(out, 'wb').write(body)
else:
    sys.stdout.buffer.write(body)
`
	for name, body := range map[string]string{"wget": wget, "curl": curl} {
		path := filepath.Join(bin, name)
		if _, err := os.Stat(path); err == nil {
			continue
		}
		_ = os.WriteFile(path, []byte(body), 0o755)
	}
}
