// connectops-surface-bridge —— 执行机侧 Host Bridge（SBP v1）。
//
// 两种运行模式：
//
//	--stdio                  Pull：由 cored 经 ConnectOps 通道拉起，stdin/stdout 承载 SBP 帧
//	--connect <cored URL>    Reverse：主动出站注册并连接 cored WebSocket（NAT/无入站）
//
// 宿主只加载本地适配器（pty / web loopback 代理），不做策略裁决；open/close/input 全部
// 由 cored 的 Surface Bridge 下发。日志走 stderr，stdout 只承载 SBP 帧。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfacebridge"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	v = strings.TrimSpace(v)
	if v != "" {
		*s = append(*s, v)
	}
	return nil
}

type targetList map[string]string

func (t targetList) String() string { return fmt.Sprintf("%v", map[string]string(t)) }
func (t targetList) Set(v string) error {
	name, target, ok := strings.Cut(v, "=")
	if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(target) == "" {
		return fmt.Errorf("web-target 需要 name=url 形态")
	}
	t[strings.TrimSpace(name)] = strings.TrimSpace(target)
	return nil
}

func main() {
	fs := flag.NewFlagSet("connectops-surface-bridge", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	stdio := fs.Bool("stdio", false, "Pull 模式：stdio 承载 SBP 帧")
	connect := fs.String("connect", "", "Reverse 模式：cored 基址（如 http://127.0.0.1:36711）")
	token := fs.String("token", os.Getenv("CORE_SYSTEM_SURFACE_HOST_TOKEN"), "宿主机械凭据（缺省 env CORE_SYSTEM_SURFACE_HOST_TOKEN）")
	connector := fs.String("connector", "", "ConnectorOps 名称（如 connectops-agent-codex）")
	provider := fs.String("provider", "", "machine Provider 名称")
	hostID := fs.String("host-id", "", "已登记 hostId（缺省经 /v1/surface-hosts/register 获取）")
	revision := fs.Int64("revision", 0, "ConnectorOps 版本（审计/绑定用）")
	ptyCommand := fs.String("pty-command", "", "PTY 缺省命令（缺省 /bin/sh；空格分隔）")
	cwd := fs.String("cwd", "", "PTY 缺省工作目录")
	var allowCommands stringList
	var artifactRoots stringList
	var webTargets = targetList{}
	maxBrowsers := fs.Int("max-browsers", 2, "browser 页面并发上限（chrome-driverless 式无头 Chrome，宿主缺 chrome 时诚实失败）")
	fs.Var(&allowCommands, "allow-command", "PTY/Screen 允许的命令（可重复；缺省不限）")
	fs.Var(&artifactRoots, "artifact-root", "文档/模型界面允许的本地目录根（可重复；缺省不限）")
	fs.Var(webTargets, "web-target", "Web 目标别名 name=url（可重复；未列出的回环 URL 也可用）")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if strings.TrimSpace(*connector) == "" {
		fmt.Fprintln(os.Stderr, "connectops-surface-bridge: 需要 --connector")
		os.Exit(2)
	}
	adapters := []surfacebridge.Adapter{
		&surfacebridge.PTYAdapter{
			DefaultCommand:  strings.Fields(*ptyCommand),
			AllowedCommands: []string(allowCommands),
			Cwd:             strings.TrimSpace(*cwd),
		},
		&surfacebridge.WebAdapter{Targets: map[string]string(webTargets)},
		&surfacebridge.ScreenAdapter{AllowedCommands: []string(allowCommands)},
		&surfacebridge.BrowserAdapter{MaxBrowsers: *maxBrowsers},
		&surfacebridge.DocumentAdapter{AllowedRoots: []string(artifactRoots)},
		&surfacebridge.ModelAdapter{AllowedRoots: []string(artifactRoots)},
	}
	cfg := surfacebridge.HostConfig{
		HostID: *hostID, Connector: strings.TrimSpace(*connector), Provider: strings.TrimSpace(*provider),
		Revision: *revision, Adapters: adapters,
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	host := surfacebridge.NewHost(cfg)
	if *stdio {
		conn := surfacebridge.NewStdioFrameConn(os.Stdin, os.Stdout, nil)
		if err := host.Run(ctx, conn); err != nil && ctx.Err() == nil {
			log.Printf("surface bridge stdio ended: %v", err)
			os.Exit(1)
		}
		return
	}
	if strings.TrimSpace(*connect) == "" {
		fmt.Fprintln(os.Stderr, "connectops-surface-bridge: 需要 --stdio 或 --connect")
		os.Exit(2)
	}
	if strings.TrimSpace(*token) == "" {
		fmt.Fprintln(os.Stderr, "connectops-surface-bridge: Reverse 模式需要 --token 或 CORE_SYSTEM_SURFACE_HOST_TOKEN")
		os.Exit(2)
	}
	base := strings.TrimRight(strings.TrimSpace(*connect), "/")
	if err := runReverse(ctx, base, *token, *hostID, host, cfg); err != nil && ctx.Err() == nil {
		log.Printf("surface bridge reverse ended: %v", err)
		os.Exit(1)
	}
}

func runReverse(ctx context.Context, base, token, hostID string, host *surfacebridge.Host, cfg surfacebridge.HostConfig) error {
	wait := time.Second
	for {
		if ctx.Err() != nil {
			return nil
		}
		id := strings.TrimSpace(hostID)
		if id == "" {
			var err error
			id, err = registerHost(ctx, base, token, cfg.Connector, cfg.Provider)
			if err != nil {
				log.Printf("surface host register failed: %v", err)
				if !sleepCtx(ctx, wait) {
					return nil
				}
				if wait < 30*time.Second {
					wait *= 2
				}
				continue
			}
			hostID = id
		}
		conn, err := dialHost(ctx, base, id, token)
		if err != nil {
			log.Printf("surface host connect failed: %v", err)
			hostID = ""
			if !sleepCtx(ctx, wait) {
				return nil
			}
			if wait < 30*time.Second {
				wait *= 2
			}
			continue
		}
		wait = time.Second
		if err := host.Run(ctx, conn); err != nil {
			log.Printf("surface host session ended: %v", err)
		}
		hostID = ""
		if !sleepCtx(ctx, time.Second) {
			return nil
		}
	}
}

func registerHost(ctx context.Context, base, token, connector, provider string) (string, error) {
	body, _ := json.Marshal(map[string]string{"connector": connector, "provider": provider})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/surface-hosts/register", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("register HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		HostID string `json:"hostId"`
	}
	if json.Unmarshal(raw, &out) != nil || strings.TrimSpace(out.HostID) == "" {
		return "", fmt.Errorf("register response missing hostId")
	}
	return out.HostID, nil
}

func dialHost(ctx context.Context, base, hostID, token string) (*surfacebridge.WSFrameConn, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/surface-hosts/" + url.PathEscape(hostID) + "/connect"
	ws, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + token}},
	})
	if err != nil {
		return nil, err
	}
	return surfacebridge.NewWSFrameConn(ws), nil
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
