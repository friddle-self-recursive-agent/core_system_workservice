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
	"strconv"
	"strings"
	"sync"
	"syscall"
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

	mu     sync.Mutex
	mirror string // #250：registry mirror 前缀（SetRegistryMirror 由安装面注入）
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

// mirrorImage 把 Docker Hub 引用改写到 registry mirror（#250）。
// 只改 Docker Hub（含省略 registry 的官方/用户镜像）；其它 registry 原样保留——
// 不假设第三方 mirror 也代理了 ghcr/quay 的镜像。mirror 可带 scheme/路径（存储形态），
// 返回值必须是合法镜像引用（去 scheme、去尾斜杠）。
func mirrorImage(image, mirror string) string {
	img := strings.TrimSpace(image)
	m := strings.TrimSpace(mirror)
	if img == "" || m == "" {
		return img
	}
	if i := strings.Index(m, "://"); i >= 0 {
		m = m[i+3:]
	}
	m = strings.TrimRight(m, "/")
	if m == "" {
		return img
	}
	// 只有带 "/" 的引用才可能含显式 registry；单段 nginx:1.27 的 ":" 是 tag 不是端口。
	if i := strings.Index(img, "/"); i >= 0 {
		first := img[:i]
		// 首段含 . / : / localhost = 显式 registry（Docker 引用规则）。
		if strings.ContainsAny(first, ".:") || first == "localhost" {
			if first != "docker.io" {
				return img
			}
			return m + "/" + strings.TrimPrefix(img, "docker.io/")
		}
		return m + "/" + img
	}
	return m + "/library/" + img
}

// SetRegistryMirror 注入全局 docker registry mirror（#250；空=不改写镜像地址）。
// 安装面在 pull 前调用；只影响本执行面后续 Pull，不碰宿主 daemon.json。
func (d *DockerExec) SetRegistryMirror(mirror string) {
	d.mu.Lock()
	d.mirror = strings.TrimSpace(mirror)
	d.mu.Unlock()
}

func (d *DockerExec) registryMirror() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.mirror
}

// Pull 拉镜像（POST /images/create；流式 JSON 读到最后一行取状态/错误）。
func (d *DockerExec) Pull(ctx context.Context, image string) (string, error) {
	img := mirrorImage(strings.TrimSpace(image), d.registryMirror())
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

// ImageDigest 读 CI 产物当前 digest（#243：模板里的镜像钉到 digest，避免 latest 漂移）。
// 先问 registry（/distribution），取不到再退回本地镜像的 RepoDigests；都没有=空串。
func (d *DockerExec) ImageDigest(ctx context.Context, image string) (string, error) {
	img := strings.TrimSpace(image)
	if !safeImageRe.MatchString(img) {
		return "", fmt.Errorf("镜像名不合法：%q", image)
	}
	resp, err := d.do(ctx, http.MethodGet, "/distribution/"+url.PathEscape(img)+"/json", nil, 20*time.Second)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var out struct {
				Descriptor struct {
					Digest string `json:"digest"`
				} `json:"Descriptor"`
			}
			if json.NewDecoder(resp.Body).Decode(&out) == nil && strings.TrimSpace(out.Descriptor.Digest) != "" {
				return strings.TrimSpace(out.Descriptor.Digest), nil
			}
		} else {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 500))
		}
	}
	// 本地回退：镜像已存在时 RepoDigests 里有 registry 返回的 digest（不带 tag 也可）。
	lresp, lerr := d.do(ctx, http.MethodGet, "/images/"+url.PathEscape(img)+"/json", nil, 20*time.Second)
	if lerr != nil {
		if err != nil {
			return "", fmt.Errorf("连不上 Docker Engine（socket=%s）——%w", d.Socket, err)
		}
		return "", nil
	}
	defer lresp.Body.Close()
	if lresp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(lresp.Body, 500))
		return "", nil
	}
	var info struct {
		RepoDigests []string `json:"RepoDigests"`
	}
	if json.NewDecoder(lresp.Body).Decode(&info) != nil {
		return "", nil
	}
	for _, rd := range info.RepoDigests {
		if i := strings.LastIndex(rd, "@"); i >= 0 && i+1 < len(rd) {
			return rd[i+1:], nil
		}
	}
	return "", nil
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

// UpgradeExecutor 升级面（#243）：起新容器前把旧容器保留为 -prev，健康通过后清理；
// 失败回滚时恢复上一版本。DockerExec 实现；其它执行面不实现=升级只做模拟标记。
type UpgradeExecutor interface {
	RestorePrevious(ctx context.Context, c Component) (string, error)
	CleanupPrevious(ctx context.Context, c Component) (string, error)
}

// mountsDockerSocket 组件是否把宿主 docker socket 挂进容器（决定要不要补 GroupAdd）。
func mountsDockerSocket(volumes []string) bool {
	for _, v := range volumes {
		parts := strings.Split(v, ":")
		if len(parts) >= 2 && strings.TrimSpace(parts[1]) == "/var/run/docker.sock" {
			return true
		}
	}
	return false
}

// socketGID 运行期读宿主 docker socket 的组 id（issue #248：不能写死 107；不同发行版/
// 用户自定义 docker 组的 gid 都不同）。socket 路径取执行面实际使用的路径。
func (d *DockerExec) socketGID() (int, error) {
	path := d.Socket
	if strings.TrimSpace(path) == "" {
		path = "/var/run/docker.sock"
	}
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("无法读取 socket 属主信息（%s）", path)
	}
	return int(sys.Gid), nil
}

// Up 起容器（create + start）：一次性名字、端口/卷/环境/命令按组件声明，失败即报原文。
// Upgrade=true 时走「先停旧、保留 -prev、起新、健康通过后再清理」的升级路径（#243）。
func (d *DockerExec) Up(ctx context.Context, c Component) (string, error) {
	if c.Upgrade {
		return d.upgradeContainer(ctx, c)
	}
	name := containerName(c)
	// 幂等：同名已存在则删掉重建（只删本前缀的容器——绝不碰其它）。
	if id, _ := d.containerID(ctx, name); id != "" {
		_, _ = d.do(ctx, http.MethodDelete, "/containers/"+id+"?force=1", nil, 30*time.Second)
	}
	return d.createStart(ctx, c, name)
}

// createStart 建容器并启动（不处理同名旧容器；调用方决定幂等/升级语义）。
func (d *DockerExec) createStart(ctx context.Context, c Component, name string) (string, error) {
	id, err := d.createContainer(ctx, c, name)
	if err != nil {
		return "", err
	}
	if err := d.startByID(ctx, id, 60*time.Second); err != nil {
		return "", err
	}
	img := strings.TrimSpace(c.Image)
	if img == "" {
		img = c.Name
	}
	return clip("已启动容器 "+name+"（"+img+"）", 200), nil
}

// createContainer 只建容器不启动（#243 自升级：先建 next，交给一次性助手在停掉本进程后
// 改名并启动；父进程被 stop 后无法再发 start 请求）。
func (d *DockerExec) createContainer(ctx context.Context, c Component, name string) (string, error) {
	img := strings.TrimSpace(c.Image)
	if img == "" {
		img = c.Name
	}
	if !safeImageRe.MatchString(img) {
		return "", fmt.Errorf("镜像名不合法：%q", img)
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
		"RestartPolicy": map[string]any{"Name": "unless-stopped"},
	}
	payload := map[string]any{
		"Image":      img,
		"name":       name,
		"HostConfig": hostCfg,
		"Labels":     map[string]string{"core.system": "setup-install", "core.component": c.Name},
	}
	if len(c.Volumes) > 0 {
		hostCfg["Binds"] = c.Volumes
	}
	// host 网络与端口发布互斥：Docker 会拒绝「host 网络 + PortBindings」的创建请求。
	// 自装模板用 host 网络直接听宿主 36711，健康探查仍按 Ports[0] 打。
	if mode := strings.TrimSpace(c.NetworkMode); mode != "" {
		hostCfg["NetworkMode"] = mode
		if mode != "host" {
			payload["ExposedPorts"] = exposed
			hostCfg["PortBindings"] = binds
		}
	} else {
		payload["ExposedPorts"] = exposed
		hostCfg["PortBindings"] = binds
	}
	if len(c.Env) > 0 {
		payload["Env"] = c.Env
	}
	// #249：内网/隧道端点靠 ExtraHosts 指到宿主可达地址（HostConfig.ExtraHosts）。
	if len(c.ExtraHosts) > 0 {
		hostCfg["ExtraHosts"] = c.ExtraHosts
	}
	// #248：挂 docker.sock 的容器必须带上宿主 socket 的 gid（运行期 stat，不写死 107），
	// 否则容器内 uid 10001 连不上 root:docker 0660 的 socket，装出来的实例不能自管。
	if mountsDockerSocket(c.Volumes) {
		gid, err := d.socketGID()
		if err != nil {
			return "", fmt.Errorf("读取 docker socket 组失败——%w（容器内将无法自管）", err)
		}
		hostCfg["GroupAdd"] = []string{strconv.Itoa(gid)}
	}
	if len(c.Command) > 0 {
		payload["Cmd"] = c.Command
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
	// #249：额外网络在 create 之后、start 之前逐个接入（Docker create 的多网络支持
	// 因版本而异，/networks/{id}/connect 是稳定面）。接入失败=删掉半成品容器再报错，
	// 不把「少接一个网络」的容器留在宿主上。
	if err := d.connectExtraNetworks(ctx, created.ID, c, name); err != nil {
		_, _ = d.do(context.Background(), http.MethodDelete, "/containers/"+created.ID+"?force=1&v=1", nil, 30*time.Second)
		return "", err
	}
	return created.ID, nil
}

// connectExtraNetworks 把组件声明的额外网络接到新容器（host/none/container: 模式跳过）。
func (d *DockerExec) connectExtraNetworks(ctx context.Context, id string, c Component, name string) error {
	if len(c.ExtraNetworks) == 0 {
		return nil
	}
	mode := strings.TrimSpace(c.NetworkMode)
	if mode == "host" || mode == "none" || strings.HasPrefix(mode, "container:") {
		return nil
	}
	for _, network := range c.ExtraNetworks {
		network = strings.TrimSpace(network)
		if network == "" || network == mode {
			continue
		}
		body, _ := json.Marshal(map[string]any{"Container": id})
		resp, err := d.do(ctx, http.MethodPost, "/networks/"+url.PathEscape(network)+"/connect",
			strings.NewReader(string(body)), 60*time.Second)
		if err != nil {
			return fmt.Errorf("容器 %s 接入网络 %s 失败——%w", name, network, err)
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1000))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
			return fmt.Errorf("容器 %s 接入网络 %s 回 %d：%s", name, network, resp.StatusCode, clip(string(b), 300))
		}
	}
	return nil
}

// startByID 启动已创建的容器；错误带 Docker 原文尾部。
func (d *DockerExec) startByID(ctx context.Context, id string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	st, err := d.do(ctx, http.MethodPost, "/containers/"+id+"/start", nil, timeout)
	if err != nil {
		return fmt.Errorf("启动容器失败——%w", err)
	}
	defer st.Body.Close()
	sb, _ := io.ReadAll(io.LimitReader(st.Body, 2000))
	if st.StatusCode != http.StatusNoContent && st.StatusCode != http.StatusNotModified {
		return fmt.Errorf("启动回 %d：%s", st.StatusCode, clip(string(sb), 300))
	}
	return nil
}

// upgradeContainer 升级：停旧 → 旧容器改名保留为 -prev → 起新 canonical。新容器起不来时
// 只删新容器、把旧版本留在 -prev（由回滚步骤恢复），不在失败路径里再冒一次启动风险。
func (d *DockerExec) upgradeContainer(ctx context.Context, c Component) (string, error) {
	name := containerName(c)
	oldID, err := d.containerID(ctx, name)
	if err != nil {
		return "", fmt.Errorf("查现有容器失败——%w", err)
	}
	if oldID == "" {
		return d.createStart(ctx, c, name) // 没有旧容器=首次安装，不走升级分支
	}
	if d.isSelfContainer(oldID) {
		// 页面 API 进程就是待升级容器：直接 stop 自己会让切换请求发不出去。
		// 交给一次性助手容器（同一新镜像 + docker.sock + ops 卷）在父进程停掉后完成切换。
		return d.selfUpgrade(ctx, c, oldID)
	}
	prev := name + "-prev"
	if pid, _ := d.containerID(ctx, prev); pid != "" {
		_, _ = d.do(ctx, http.MethodDelete, "/containers/"+pid+"?force=1", nil, 30*time.Second)
	}
	// 先停旧（stop 幂等：已停止返回 304，不按失败算）。
	if resp, err := d.do(ctx, http.MethodPost, "/containers/"+oldID+"/stop?t=15", nil, 30*time.Second); err == nil {
		_ = resp.Body.Close()
	}
	// 停完再改名，避免 rename 与运行态竞争；改名失败=旧容器仍在原名，直接报错不建新。
	resp, err := d.do(ctx, http.MethodPost, "/containers/"+oldID+"/rename?name="+url.QueryEscape(prev), nil, 30*time.Second)
	if err != nil {
		return "", fmt.Errorf("保留上一版本容器失败——%w", err)
	}
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 800))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
		return "", fmt.Errorf("保留上一版本容器回 %d：%s", resp.StatusCode, clip(string(rb), 300))
	}
	out, err := d.createStart(ctx, c, name)
	if err != nil {
		// 新容器可能已 create 未 start：只删新容器；旧版本留在 -prev 等回滚恢复。
		if id, _ := d.containerID(ctx, name); id != "" {
			_, _ = d.do(ctx, http.MethodDelete, "/containers/"+id+"?force=1", nil, 30*time.Second)
		}
		return "", fmt.Errorf("升级起新容器失败（上一版本已保留，回滚会恢复）：%w", err)
	}
	return clip(out+"；上一版本容器保留到健康通过（"+prev+"）", 260), nil
}

// RestorePrevious 回滚升级：删掉新 canonical，把 -prev 改回原名并启动。
func (d *DockerExec) RestorePrevious(ctx context.Context, c Component) (string, error) {
	name := containerName(c)
	prev := name + "-prev"
	// 先确认 -prev 存在再动 canonical：prev 缺席说明旧容器仍在原名（升级还没开始切换），
	// 此时删 canonical 就是删掉唯一在跑的服务。
	pid, err := d.containerID(ctx, prev)
	if err != nil {
		return "", fmt.Errorf("查上一版本容器失败——%w", err)
	}
	if pid == "" {
		return "没有上一版本容器可恢复（当前容器保持原样）", nil
	}
	if id, err := d.containerID(ctx, name); err != nil {
		return "", fmt.Errorf("查新容器失败——%w", err)
	} else if id != "" {
		if resp, err := d.do(ctx, http.MethodDelete, "/containers/"+id+"?force=1&v=1", nil, 60*time.Second); err == nil {
			_ = resp.Body.Close()
		}
	}
	resp, err := d.do(ctx, http.MethodPost, "/containers/"+pid+"/rename?name="+url.QueryEscape(name), nil, 30*time.Second)
	if err != nil {
		return "", fmt.Errorf("恢复上一版本改名失败——%w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
		return "", fmt.Errorf("恢复上一版本改名回 %d", resp.StatusCode)
	}
	st, err := d.do(ctx, http.MethodPost, "/containers/"+pid+"/start", nil, 60*time.Second)
	if err != nil {
		return "", fmt.Errorf("启动上一版本失败——%w", err)
	}
	defer st.Body.Close()
	sb, _ := io.ReadAll(io.LimitReader(st.Body, 800))
	if st.StatusCode != http.StatusNoContent && st.StatusCode != http.StatusNotModified {
		return "", fmt.Errorf("启动上一版本回 %d：%s", st.StatusCode, clip(string(sb), 300))
	}
	return "已恢复上一版本容器 " + name, nil
}

// CleanupPrevious 健康通过后清理上一版本容器（升级成功的收尾步骤）。
func (d *DockerExec) CleanupPrevious(ctx context.Context, c Component) (string, error) {
	prev := containerName(c) + "-prev"
	pid, err := d.containerID(ctx, prev)
	if err != nil {
		return "", fmt.Errorf("查上一版本容器失败——%w", err)
	}
	if pid == "" {
		return "没有上一版本容器需要清理", nil
	}
	resp, err := d.do(ctx, http.MethodDelete, "/containers/"+pid+"?force=1&v=1", nil, 60*time.Second)
	if err != nil {
		return "", fmt.Errorf("清理上一版本容器失败——%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return "", fmt.Errorf("清理上一版本容器回 %d：%s", resp.StatusCode, clip(string(b), 300))
	}
	return "已清理上一版本容器 " + prev, nil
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
