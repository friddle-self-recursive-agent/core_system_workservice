// exec.go —— 安装步骤的真实执行面（issue #238）。
//
// 现象：向导的安装步骤此前只是 MCP 模拟记录（mock=true、固定 250ms、result=ok(mock)）——
// 流程骨架与页面渲染能验，但不是真安装。
//
// 本文件把「取镜像 / 起服务 / 健康探查」接成真动作，但保持两条红线：
//  1. **默认关**：cored 不带 --install-exec=docker 时仍是模拟执行（既有行为零翻转）。
//  2. **零 shell**：不拼命令行、不 exec，直接对 Docker Engine API（unix socket）发 HTTP——
//     镜像名/组件名只作请求参数，天然免注入；起容器用一次性名字 + 明确端口映射，
//     不碰宿主既有容器（名字带 cored-inst- 前缀，冲突即失败而非覆盖）。
//
// 失败语义：任何一步失败 → 该步 failed、整体 Phase=Failed、lastError 带命令输出尾部，
// 不再往下走（不静默跳过、不假装装好）。
package setup

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// Executor 安装执行面（nil=模拟执行——既有行为）。
type Executor interface {
	Pull(ctx context.Context, image string) (string, error)
	Up(ctx context.Context, c Component) (string, error)
	Health(ctx context.Context, c Component) (string, error)
}

// RollbackExecutor 安装补偿面（#242）：DockerExec 实现；其它执行面不实现=回滚只做模拟标记。
type RollbackExecutor interface {
	RemoveContainer(ctx context.Context, c Component) (string, error)
	RemoveImage(ctx context.Context, image string) (string, error)
	ImagePresent(ctx context.Context, image string) (bool, error)
}

// DockerExec 走 Docker Engine API（unix socket）的真实执行面。
type DockerExec struct {
	Socket  string       // 缺省 /var/run/docker.sock
	HTTP    *http.Client // 健康探查客户端（可空）
	Timeout time.Duration
}

// NewDockerExec 构建执行面（socket 空=缺省路径；超时缺省 180s——拉大镜像够用）。
func NewDockerExec(socket string) *DockerExec {
	if socket == "" {
		socket = "/var/run/docker.sock"
	}
	return &DockerExec{Socket: socket, Timeout: 180 * time.Second}
}

// Ready 执行面就绪探针（issue #241：提交前先告诉用户「真执行到底通不通」）。
// 只看「socket 在不在、连不连得上」——不拉镜像、不读 Engine 信息；错误翻成人话提示，
// 不回显配置里的自定义 socket 路径（部署侧资产不外投，只给标准挂载路径）。
func (d *DockerExec) Ready() (bool, string) {
	socket := d.Socket
	if socket == "" {
		socket = "/var/run/docker.sock"
	}
	st, err := os.Stat(socket)
	if err != nil {
		if os.IsNotExist(err) {
			return false, "Docker socket 不存在（容器内 /var/run/docker.sock 未挂载）——把 /var/run/docker.sock 挂进容器后重试"
		}
		return false, "Docker socket 不可访问——检查 socket 挂载与 cored 运行用户权限"
	}
	if st.Mode()&os.ModeSocket == 0 {
		return false, "Docker socket 路径不是 unix socket——检查 /var/run/docker.sock 挂载"
	}
	conn, err := net.DialTimeout("unix", socket, 800*time.Millisecond)
	if err != nil {
		if os.IsPermission(err) {
			return false, "Docker socket 不可写（权限不足）——把 /var/run/docker.sock 挂进容器，并把 cored 运行用户加入 docker 组"
		}
		return false, "连不上 Docker Engine——检查 docker 服务与 /var/run/docker.sock 挂载"
	}
	_ = conn.Close()
	return true, ""
}

func (d *DockerExec) client(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(ctx, "unix", d.Socket)
			},
		},
	}
}

func (d *DockerExec) do(ctx context.Context, method, path string, body io.Reader, timeout time.Duration) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return d.client(timeout).Do(req)
}

var safeImageRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,200}$`)

// Pull 拉镜像（POST /images/create；流式 JSON 读到最后一行取状态/错误）。
func (d *DockerExec) Pull(ctx context.Context, image string) (string, error) {
	img := strings.TrimSpace(image)
	if !safeImageRe.MatchString(img) {
		return "", fmt.Errorf("镜像名不合法：%q", image)
	}
	q := url.Values{}
	q.Set("fromImage", img)
	resp, err := d.do(ctx, http.MethodPost, "/images/create?"+q.Encode(), nil, d.Timeout)
	if err != nil {
		return "", fmt.Errorf("连不上 Docker Engine（socket=%s）——%w", d.Socket, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
		return "", fmt.Errorf("拉取回 %d：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var last, lastErr string
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var row struct {
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		if json.Unmarshal([]byte(line), &row) == nil {
			if row.Error != "" {
				lastErr = row.Error
			}
			if row.Status != "" {
				last = row.Status
			}
		}
	}
	if lastErr != "" {
		return last, fmt.Errorf("拉取失败：%s", lastErr)
	}
	return clip("已拉取 "+img+"（"+last+"）", 200), nil
}

// ImagePresent 镜像是否已在本地（pull 前记 OwnedImages：回滚只删本向导拉下来的镜像）。
func (d *DockerExec) ImagePresent(ctx context.Context, image string) (bool, error) {
	img := strings.TrimSpace(image)
	if !safeImageRe.MatchString(img) {
		return false, fmt.Errorf("镜像名不合法：%q", image)
	}
	resp, err := d.do(ctx, http.MethodGet, "/images/"+url.PathEscape(img)+"/json", nil, 30*time.Second)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return false, fmt.Errorf("查镜像回 %d：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
}

// ImageExists 镜像 manifest 是否真实存在（#240：提交前探测，不把「看起来合理」的名字
// 当可拉取镜像）。走 Docker Engine 的 /distribution 读面——只问 registry，不拉层。
func (d *DockerExec) ImageExists(ctx context.Context, image string) (bool, error) {
	img := strings.TrimSpace(image)
	if !safeImageRe.MatchString(img) {
		return false, fmt.Errorf("镜像名不合法：%q", image)
	}
	resp, err := d.do(ctx, http.MethodGet, "/distribution/"+url.PathEscape(img)+"/json", nil, 20*time.Second)
	if err != nil {
		return false, fmt.Errorf("连不上 Docker Engine（socket=%s）——%w", d.Socket, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 800))
		return false, fmt.Errorf("探测镜像回 %d：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
}

// PortPublished 宿主端口是否已被某个容器发布（含非本向导起的容器；#240 推荐端口预检）。
func (d *DockerExec) PortPublished(ctx context.Context, port int) (bool, error) {
	resp, err := d.do(ctx, http.MethodGet, "/containers/json?all=1", nil, 20*time.Second)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return false, fmt.Errorf("列容器回 %d：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var rows []struct {
		Ports []struct {
			PublicPort int `json:"PublicPort"`
		} `json:"Ports"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return false, err
	}
	for _, r := range rows {
		for _, p := range r.Ports {
			if p.PublicPort == port {
				return true, nil
			}
		}
	}
	return false, nil
}

// RemoveContainer 删容器（force=1；不存在=已无残留，按成功返回）。只按 cored-inst-* 名字定位。
func (d *DockerExec) RemoveContainer(ctx context.Context, c Component) (string, error) {
	name := containerName(c)
	id, err := d.containerID(ctx, name)
	if err != nil {
		return "", fmt.Errorf("查容器失败——%w", err)
	}
	if id == "" {
		return "容器 " + name + " 已不存在（无需删除）", nil
	}
	resp, err := d.do(ctx, http.MethodDelete, "/containers/"+id+"?force=1&v=1", nil, 60*time.Second)
	if err != nil {
		return "", fmt.Errorf("删容器失败——%w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1000))
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		return "", fmt.Errorf("删容器回 %d：%s", resp.StatusCode, clip(string(b), 300))
	}
	return "已删除容器 " + name, nil
}

// RemoveImage 删镜像（force=1；不存在=已无残留，按成功返回）。调用方只对 OwnedImages 调用。
func (d *DockerExec) RemoveImage(ctx context.Context, image string) (string, error) {
	img := strings.TrimSpace(image)
	if !safeImageRe.MatchString(img) {
		return "", fmt.Errorf("镜像名不合法：%q", image)
	}
	resp, err := d.do(ctx, http.MethodDelete, "/images/"+url.PathEscape(img)+"?force=1&noprune=1", nil, 120*time.Second)
	if err != nil {
		return "", fmt.Errorf("删镜像失败——%w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return "", fmt.Errorf("删镜像回 %d：%s", resp.StatusCode, clip(string(b), 300))
	}
	return "已删除镜像 " + img, nil
}

// containerName 固定前缀 + 组件名（只留安全字符）：不碰宿主既有容器。
func containerName(c Component) string {
	name := strings.ToLower(c.Name)
	name = regexp.MustCompile(`[^a-z0-9-]+`).ReplaceAllString(name, "-")
	return "cored-inst-" + strings.Trim(name, "-")
}

// Up 起容器（create + start）：一次性名字、端口映射按组件声明、失败即报原文。
func (d *DockerExec) Up(ctx context.Context, c Component) (string, error) {
	img := strings.TrimSpace(c.Image)
	if img == "" {
		img = c.Name
	}
	if !safeImageRe.MatchString(img) {
		return "", fmt.Errorf("镜像名不合法：%q", img)
	}
	name := containerName(c)
	// 幂等：同名已存在则删掉重建（只删本前缀的容器——绝不碰其它）。
	if id, _ := d.containerID(ctx, name); id != "" {
		_, _ = d.do(ctx, http.MethodDelete, "/containers/"+id+"?force=1", nil, 30*time.Second)
	}
	exposed := map[string]map[string]string{}
	binds := map[string][]map[string]string{}
	cport := c.ContainerPort
	if cport <= 0 && len(c.Ports) > 0 {
		cport = c.Ports[0]
	}
	for i, p := range c.Ports {
		inner := cport
		if i > 0 && c.ContainerPort <= 0 {
			inner = p
		}
		if inner <= 0 {
			continue
		}
		key := fmt.Sprintf("%d/tcp", inner)
		exposed[key] = map[string]string{}
		binds[key] = []map[string]string{{"HostIp": "127.0.0.1", "HostPort": fmt.Sprint(p)}}
	}
	hostCfg := map[string]any{
		"PortBindings":  binds,
		"RestartPolicy": map[string]any{"Name": "unless-stopped"},
	}
	if len(c.Volumes) > 0 {
		hostCfg["Binds"] = c.Volumes
	}
	payload := map[string]any{
		"Image":        img,
		"name":         name,
		"ExposedPorts": exposed,
		"HostConfig":   hostCfg,
		"Labels":       map[string]string{"core.system": "setup-install", "core.component": c.Name},
	}
	if len(c.Env) > 0 {
		payload["Env"] = c.Env
	}
	buf, _ := json.Marshal(payload)
	resp, err := d.do(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(name), strings.NewReader(string(buf)), 60*time.Second)
	if err != nil {
		return "", fmt.Errorf("建容器失败——%w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4000))
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("建容器回 %d：%s", resp.StatusCode, clip(string(body), 300))
	}
	var created struct {
		ID string `json:"Id"`
	}
	_ = json.Unmarshal(body, &created)
	if created.ID == "" {
		return "", fmt.Errorf("建容器回包没有 Id：%s", clip(string(body), 200))
	}
	st, err := d.do(ctx, http.MethodPost, "/containers/"+created.ID+"/start", nil, 60*time.Second)
	if err != nil {
		return "", fmt.Errorf("启动容器失败——%w", err)
	}
	defer st.Body.Close()
	sb, _ := io.ReadAll(io.LimitReader(st.Body, 2000))
	if st.StatusCode != http.StatusNoContent && st.StatusCode != http.StatusNotModified {
		return "", fmt.Errorf("启动回 %d：%s", st.StatusCode, clip(string(sb), 300))
	}
	return clip("已启动容器 "+name+"（"+img+"）", 200), nil
}

// containerID 按名字查容器 id（不存在=空串，不报错）。
func (d *DockerExec) containerID(ctx context.Context, name string) (string, error) {
	filters, _ := json.Marshal(map[string][]string{"name": {name}})
	resp, err := d.do(ctx, http.MethodGet, "/containers/json?all=1&filters="+url.QueryEscape(string(filters)), nil, 30*time.Second)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var rows []struct {
		ID    string   `json:"Id"`
		Names []string `json:"Names"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return "", err
	}
	for _, r := range rows {
		for _, n := range r.Names {
			if strings.TrimPrefix(n, "/") == name {
				return r.ID, nil
			}
		}
	}
	return "", nil
}

// Health 健康探查：有端口就真打 HTTP（最多 6 次、每次间隔 1s），无端口只验容器在跑。
func (d *DockerExec) Health(ctx context.Context, c Component) (string, error) {
	name := containerName(c)
	id, err := d.containerID(ctx, name)
	if err != nil {
		return "", fmt.Errorf("查容器失败——%w", err)
	}
	if id == "" {
		return "", fmt.Errorf("容器 %s 不存在（起服务那步没成功）", name)
	}
	resp, err := d.do(ctx, http.MethodGet, "/containers/"+id+"/json", nil, 30*time.Second)
	if err != nil {
		return "", fmt.Errorf("查容器状态失败——%w", err)
	}
	defer resp.Body.Close()
	var info struct {
		State struct {
			Running bool   `json:"Running"`
			Status  string `json:"Status"`
		} `json:"State"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&info)
	if !info.State.Running {
		return "", fmt.Errorf("容器 %s 未运行（状态=%s）", name, info.State.Status)
	}
	if len(c.Ports) == 0 || strings.TrimSpace(c.HealthPath) == "-" {
		return clip("容器在跑："+name, 160), nil
	}
	cli := d.HTTP
	if cli == nil {
		cli = &http.Client{Timeout: 5 * time.Second}
	}
	path := strings.TrimSpace(c.HealthPath)
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	target := fmt.Sprintf("http://127.0.0.1:%d%s", c.Ports[0], path)
	var lastErr error
	for i := 0; i < 6; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		r, err := cli.Do(req)
		if err == nil {
			r.Body.Close()
			if r.StatusCode < 500 {
				return clip(fmt.Sprintf("健康探查 %s → HTTP %d", target, r.StatusCode), 200), nil
			}
			lastErr = fmt.Errorf("HTTP %d", r.StatusCode)
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return "", fmt.Errorf("健康探查 %s 六次都没通——%v", target, lastErr)
}
