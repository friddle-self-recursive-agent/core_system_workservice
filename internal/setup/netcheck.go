// netcheck.go —— 安装后的网络自检（issue #249）。
//
// 现象：页面装出来的新实例是干净的，但拿不到宿主侧网络配置（extraHosts/代理 env），
// 配 Provider 时内网/隧道端点必然连不上；安装步骤却全是绿的。
//
// 本文件把「装完能不能连到配置的 baseUrl」变成安装过程的一步：
//   - 新实例暴露 POST /v1/setup/netcheck：只做一次 GET <baseUrl>/models，不读 key；
//     收到任何 HTTP 响应=网络路径通（401/403 也算通），传输失败才标「网络未通」。
//   - 安装器在新实例起来后调它（而不是在自己的进程里调），这样检查真的走新容器的
//     /etc/hosts 与代理环境变量——extraHosts/HTTPS_PROXY 填错会当场红，不会装完才发现。
package setup

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// NetCheckResult 一次网络自检的可审结果（页面/步骤 Detail 共用同一词形）。
type NetCheckResult struct {
	OK        bool   `json:"ok"`
	Target    string `json:"target,omitempty"`
	Status    int    `json:"status,omitempty"`
	LatencyMS int64  `json:"latencyMs,omitempty"`
	Error     string `json:"error,omitempty"`
}

// SelfNetworkChecker 在新实例内部执行网络自检的执行面（DockerExec 实现；测试可注入）。
type SelfNetworkChecker interface {
	SelfNetworkCheck(ctx context.Context, c Component, baseURL string, insecure bool) (string, error)
}

// probeNetwork 从当前进程探测 <baseUrl>/models：传输失败=网络未通；任何 HTTP 响应=路径通。
func (s *Service) probeNetwork(ctx context.Context, baseURL string, insecure bool) NetCheckResult {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return NetCheckResult{Error: "baseUrl 为空——没有可自检的网络端点"}
	}
	target := base + "/models"
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return NetCheckResult{Target: target, Error: "baseUrl 不是合法 URL：" + err.Error()}
	}
	req.Header.Set("Accept", "application/json")
	// 自检必须快：端点不通时最多等 12s，不占着安装步骤的 5 分钟超时。
	cli := &http.Client{Timeout: 12 * time.Second}
	if s.Client != nil && s.Client.Timeout > 0 && s.Client.Timeout < cli.Timeout {
		cli = s.Client
	}
	if insecure {
		cli = &http.Client{Timeout: 12 * time.Second,
			Transport: &http.Transport{
				Proxy:           http.ProxyFromEnvironment,
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			}}
	}
	resp, err := cli.Do(req)
	cost := time.Since(start).Milliseconds()
	if err != nil {
		return NetCheckResult{Target: target, LatencyMS: cost,
			Error: "网络未通：" + err.Error()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return NetCheckResult{OK: true, Target: target, Status: resp.StatusCode, LatencyMS: cost}
}

// SelfNetworkCheck 让新实例自己探测 baseUrl：调它的 /v1/setup/netcheck，而不是在安装器
// 进程里探测（后者看不到新容器的 extraHosts/代理 env，会把错的网络配置判成通过）。
func (d *DockerExec) SelfNetworkCheck(ctx context.Context, c Component, baseURL string, insecure bool) (string, error) {
	port := 0
	if len(c.Ports) > 0 {
		port = c.Ports[0]
	}
	if port <= 0 {
		return "组件没有宿主端口，无法定位新实例（跳过网络自检）", nil
	}
	target := fmt.Sprintf("http://127.0.0.1:%d/v1/setup/netcheck", port)
	body, _ := json.Marshal(map[string]any{"baseUrl": baseURL, "insecure": insecure})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(string(body)))
	if err != nil {
		return "", fmt.Errorf("网络自检请求构造失败——%w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	cli := d.HTTP
	if cli == nil {
		cli = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return "", fmt.Errorf("新实例网络自检不可达（%s）——%w", target, err)
	}
	defer resp.Body.Close()
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound {
		// 兼容旧镜像：没有自检端点时退回安装器进程探测，并明确标注检查位置。
		res := d.fallbackNetworkProbe(ctx, baseURL, insecure)
		if !res.OK {
			return "", fmt.Errorf("%s（旧镜像无 /v1/setup/netcheck，改由安装器进程探测）", res.Error)
		}
		return fmt.Sprintf("网络自检通过（旧镜像改由安装器进程探测）：GET %s → HTTP %d", res.Target, res.Status), nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("新实例网络自检回 %d：%s", resp.StatusCode, clip(string(buf), 300))
	}
	var res NetCheckResult
	if err := json.Unmarshal(buf, &res); err != nil {
		return "", fmt.Errorf("新实例网络自检回包不是 JSON——%s", clip(string(buf), 200))
	}
	if !res.OK {
		msg := strings.TrimSpace(res.Error)
		if msg == "" {
			msg = "未知原因"
		}
		return "", fmt.Errorf("%s", msg)
	}
	return fmt.Sprintf("网络自检通过（新实例内）：GET %s → HTTP %d（%dms）", res.Target, res.Status, res.LatencyMS), nil
}

// fallbackNetworkProbe 旧镜像兼容：在安装器进程里做同一 GET /models 探测。
func (d *DockerExec) fallbackNetworkProbe(ctx context.Context, baseURL string, insecure bool) NetCheckResult {
	s := &Service{}
	if c := d.HTTP; c != nil {
		s.Client = c
	}
	return s.probeNetwork(ctx, baseURL, insecure)
}
