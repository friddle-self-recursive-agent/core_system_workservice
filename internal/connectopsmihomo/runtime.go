package connectopsmihomo

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Digests cover the upstream compressed release artifacts, including the
// administrator-populated offline cache. Provider data never selects a binary.
var digests = map[string]string{
	"linux-amd64-compatible":  "798912cbd19709af3851cfa774870c60750f6475d78dbf3379b56c68cd81ed6f",
	"linux-arm64":             "c905e5b269be631c0b0335ea23e26693d168f01ffc6bedcd818f6e7fa86fcf94",
	"darwin-arm64":            "82964a173f0c8741e22cf361dd9b78da1e8840c02ec0a1af6b5aa849a684aed7",
	"darwin-amd64-compatible": "59d6ff6d2e9d38ea5716e430edb400c3492eafb4e9e3eda6b3d933dd5f6f6147",
}

func atomicFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".stage-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Chmod(f.Name(), mode); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func install(ctx context.Context, root string) (string, error) {
	arch := runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOARCH == "amd64" {
		arch += "-compatible"
	}
	digest, ok := digests[arch]
	if !ok {
		return "", errors.New("当前系统没有可验证的 Mihomo CLI 版本")
	}
	file := "mihomo-" + arch + "-" + Release + ".gz"
	dst := filepath.Join(root, "mihomo-"+Release)
	cache := filepath.Join(root, file)
	blob, e := os.ReadFile(cache)
	if os.IsNotExist(e) {
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://github.com/MetaCubeX/mihomo/releases/download/"+Release+"/"+file, nil)
		client := http.Client{Timeout: 90 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return "", errors.New("Mihomo 安装包下载失败")
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return "", fmt.Errorf("Mihomo 安装包返回 HTTP %d", resp.StatusCode)
		}
		blob, e = io.ReadAll(io.LimitReader(resp.Body, 48<<20))
	}
	if e != nil || hash(blob) != digest {
		return "", errors.New("Mihomo 安装包校验失败")
	}
	if _, err := os.Stat(cache); os.IsNotExist(err) {
		if err = atomicFile(cache, blob, 0600); err != nil {
			return "", err
		}
	}
	reader, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return "", err
	}
	defer reader.Close()
	binary, err := io.ReadAll(io.LimitReader(reader, 160<<20))
	if err != nil {
		return "", err
	}
	if b, e := os.ReadFile(dst); e == nil && bytes.Equal(b, binary) {
		return dst, nil
	}
	return dst, atomicFile(dst, binary, 0700)
}

const image = "metacubex/mihomo:" + Release + "@sha256:7f176a7a6d3f7b6a96aef3c3c811962c58e95e2508f30f6d5fc4a1d9f5936c40"

func dockerArgs(s Source, dir string, check bool) []string {
	args := []string{"run", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "-v", dir + ":/etc/mihomo"}
	if check {
		args = append(args, "--rm")
	} else {
		args = append(args, "-d", "--restart", "unless-stopped", "--name", "cored-mihomo-"+s.Name, "--label", "cored.mihomo="+dir)
	}
	if check {
		args = append(args, "--network", "none")
	} else if s.Bind == "127.0.0.1" {
		args = append(args, "--publish", fmt.Sprintf("127.0.0.1:%d:%d", s.Port, s.Port))
	} else {
		args = append(args, "--network", "host")
	}
	args = append(args, image, "-d", "/etc/mihomo")
	if check {
		args = append(args, "-t")
	}
	return args
}

func command(ctx context.Context, exe string, args ...string) error {
	return exec.CommandContext(ctx, exe, args...).Run()
}

type managed struct {
	start, stop, validate func() error
	alive                 func() bool
}

func manager(ctx context.Context, s Source, root, dir string) (managed, error) {
	name := "cored-mihomo-" + s.Name
	if s.Mode == "docker" {
		if _, e := exec.LookPath("docker"); e != nil {
			return managed{}, errors.New("本机未安装 Docker")
		}
		if s.Bind != "127.0.0.1" && runtime.GOOS != "linux" {
			return managed{}, errors.New("内网监听需要 Linux host 网络")
		}
		owned := func() bool {
			b, e := exec.CommandContext(ctx, "docker", "inspect", "--format", `{{index .Config.Labels "cored.mihomo"}}`, name).Output()
			return e == nil && strings.TrimSpace(string(b)) == dir
		}
		return managed{
			validate: func() error { return command(ctx, "docker", dockerArgs(s, dir, true)...) },
			start: func() error {
				if owned() {
					if err := command(ctx, "docker", "rm", "-f", name); err != nil {
						return err
					}
				}
				return command(ctx, "docker", dockerArgs(s, dir, false)...)
			},
			stop: func() error {
				if !owned() {
					return nil
				}
				return command(ctx, "docker", "rm", "-f", name)
			},
			alive: func() bool {
				if !owned() {
					return false
				}
				b, e := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{.State.Running}}", name).Output()
				return e == nil && strings.TrimSpace(string(b)) == "true"
			},
		}, nil
	}
	if runtime.GOOS != "linux" {
		return managed{}, errors.New("CLI 常驻服务需要 Linux systemd 用户环境，其他平台请选择 Docker")
	}
	bin, e := install(ctx, root)
	if e != nil {
		return managed{}, e
	}
	if strings.ContainsAny(bin, "\r\n$%\"\\") {
		return managed{}, errors.New("安装目录包含不支持的字符")
	}
	cfg, e := os.UserConfigDir()
	if e != nil {
		return managed{}, e
	}
	unitDir := filepath.Join(cfg, "systemd", "user")
	if e = os.MkdirAll(unitDir, 0700); e != nil {
		return managed{}, e
	}
	unit := name + ".service"
	path := filepath.Join(unitDir, unit)
	body := []byte(fmt.Sprintf("[Unit]\nDescription=Core managed Mihomo %s\nAfter=network-online.target\n[Service]\nExecStart=\"%s\" -d \"%s\"\nRestart=on-failure\nRestartSec=5\nUMask=0077\nNoNewPrivileges=yes\nStandardOutput=null\nStandardError=null\n[Install]\nWantedBy=default.target\n", s.Name, bin, dir))
	if b, err := os.ReadFile(path); err == nil && !bytes.Equal(b, body) {
		return managed{}, errors.New("同名服务不属于此连接器")
	}
	ctl := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...)
		if os.Getenv("XDG_RUNTIME_DIR") == "" {
			cmd.Env = append(os.Environ(), fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", os.Getuid()))
		}
		return cmd.Run()
	}
	return managed{
		validate: func() error { return command(ctx, bin, "-t", "-d", dir) },
		start: func() error {
			if err := atomicFile(path, body, 0600); err != nil {
				return err
			}
			if err := ctl("daemon-reload"); err != nil {
				return err
			}
			return ctl("enable", "--now", unit)
		},
		stop:  func() error { return ctl("disable", "--now", unit) },
		alive: func() bool { _, err := os.Stat(path); return err == nil && ctl("is-active", "--quiet", unit) == nil },
	}, nil
}

var mutex sync.Mutex

type Result struct {
	Endpoint string `json:"endpoint"`
	Count    int    `json:"count"`
	Reused   bool   `json:"reused"`
}

func ready(ctx context.Context, endpoint string) bool {
	// A TCP listener alone is not evidence of a working proxy. Require an
	// authenticated TLS connection with a public HTTPS origin through this port.
	u, _ := url.Parse(endpoint)
	tr := &http.Transport{Proxy: http.ProxyURL(u), DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 6 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://www.gstatic.com/generate_204", nil)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 204
}

// Ensure validates and starts the service, and publishes only a verified
// endpoint. A failed refresh restores the last working configuration.
func Ensure(ctx context.Context, s Source, rawURL string, publish func(Result) error) (Result, error) {
	var r Result
	if err := s.Validate(); err != nil {
		return r, err
	}
	if !mutex.TryLock() {
		return r, errors.New("另一次代理初始化尚未完成")
	}
	defer mutex.Unlock()
	raw, err := download(ctx, rawURL)
	if err != nil {
		return r, err
	}
	nodes, count, err := nodesOnly(raw)
	if err != nil {
		return r, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return r, err
	}
	root := filepath.Join(home, ".local", "share", "cored", "mihomo")
	dir := filepath.Join(root, s.Name)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return r, err
	}
	// Keep recovery independent of a disconnected HTTP client.
	control, cancel := context.WithTimeout(context.WithoutCancel(ctx), 225*time.Second)
	defer cancel()
	mgr, err := manager(control, s, root, dir)
	if err != nil {
		return r, err
	}
	filename := "nodes-" + hash(nodes)[:20] + ".yaml"
	conf, err := config(s, filename)
	if err != nil {
		return r, err
	}
	path := filepath.Join(dir, "config.yaml")
	old, _ := os.ReadFile(path)
	active := mgr.alive()
	r = Result{Endpoint: s.Endpoint(), Count: count}
	if active && bytes.Equal(old, conf) && ready(ctx, r.Endpoint) {
		r.Reused = true
		return r, publish(r)
	}
	if !active {
		test, err := net.Listen("tcp4", net.JoinHostPort(s.Bind, strconv.Itoa(s.Port)))
		if err != nil {
			return r, errors.New("监听地址不可用或端口已被占用")
		}
		test.Close()
	}
	if err = atomicFile(filepath.Join(dir, filename), nodes, 0600); err != nil {
		return r, err
	}
	if err = atomicFile(path, conf, 0600); err != nil {
		return r, err
	}
	restore := func() {
		if !bytes.Contains(old, []byte(filename)) {
			_ = os.Remove(filepath.Join(dir, filename))
		}
		if len(old) > 0 {
			_ = atomicFile(path, old, 0600)
		} else {
			_ = os.Remove(path)
		}
	}
	if mgr.validate() != nil {
		restore()
		return r, errors.New("Mihomo 配置检查失败，请核对订阅格式和运行环境")
	}
	if active && mgr.stop() != nil {
		restore()
		return r, errors.New("无法停止当前实例")
	}
	rollback := func() {
		_ = mgr.stop()
		restore()
		if active {
			_ = mgr.start()
		}
	}
	if mgr.start() != nil {
		rollback()
		return r, errors.New("Mihomo 未能启动，请检查用户服务或 Docker")
	}
	for i := 0; i < 10; i++ {
		select {
		case <-ctx.Done():
			rollback()
			return r, errors.New("初始化超时")
		case <-time.After(time.Second):
		}
		if mgr.alive() && ready(ctx, r.Endpoint) {
			if err = publish(r); err != nil {
				rollback()
				return r, err
			}
			obsolete, _ := filepath.Glob(filepath.Join(dir, "nodes-*.yaml"))
			for _, p := range obsolete {
				if filepath.Base(p) != filename {
					_ = os.Remove(p)
				}
			}
			return r, nil
		}
	}
	rollback()
	return r, errors.New("代理未通过 HTTPS 连通性检查，未发布新地址")
}
