// swap.go —— 自升级的「停掉自己之后谁来完成切换」问题（issue #243）。
//
// Docker 无法在同一个 host 端口上同时跑新旧 cored；而页面的 API 进程本身就是待停的容器。
// 直接 stop 自己 = 切换请求还没发出去服务就没了。本文件用一次性助手容器解决：
//  1. 父进程只建 next 容器（不启动），再起 helper（同一新镜像 + docker.sock + ops 卷）；
//  2. helper 停旧 → 旧改名 -prev → next 改名 canonical → 启动新 → 确认在跑 → 写 ok 标记；
//     任一步失败：删新 → -prev 改回原名并启动 → 写 failed 标记；
//  3. 新 cored 启动时读 /data/ops/setup-upgrade-result 把升级状态收口（ok=Done / failed=Failed）。
package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// UpgradeResultPath 升级助手与 cored 之间的结果标记（与 setup.json 同卷 /data/ops）。
const UpgradeResultPath = "/data/ops/setup-upgrade-result"

// NamedContainerRemover 按名字删容器（助手/上一版本收尾；DockerExec 实现）。
type NamedContainerRemover interface {
	RemoveContainerByName(ctx context.Context, name string) (string, error)
}

func helperContainerName(c Component) string { return containerName(c) + "-swap" }

// isSelfContainer 当前进程是否就是待升级容器（Docker 缺省 hostname=容器短 ID）。
func (d *DockerExec) isSelfContainer(oldID string) bool {
	host, err := os.Hostname()
	if err != nil {
		return false
	}
	host = strings.ToLower(strings.TrimSpace(host))
	id := strings.ToLower(strings.TrimSpace(oldID))
	if host == "" || id == "" {
		return false
	}
	if strings.HasPrefix(id, host) {
		return true
	}
	return len(id) >= 12 && strings.HasPrefix(host, id[:12])
}

// stopByID 停容器（已停止=304 按成功）。
func (d *DockerExec) stopByID(ctx context.Context, id string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	resp, err := d.do(ctx, http.MethodPost, "/containers/"+id+"/stop?t="+fmt.Sprint(int(timeout.Seconds())), nil, timeout+15*time.Second)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified && resp.StatusCode != http.StatusNotFound {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return fmt.Errorf("停容器回 %d：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// renameByID 改容器名（Docker rename 是 query 参数 name）。
func (d *DockerExec) renameByID(ctx context.Context, id, name string) error {
	resp, err := d.do(ctx, http.MethodPost, "/containers/"+id+"/rename?name="+url.QueryEscape(name), nil, 30*time.Second)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return fmt.Errorf("改容器名回 %d：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

func (d *DockerExec) containerRunning(ctx context.Context, id string) (bool, int, error) {
	resp, err := d.do(ctx, http.MethodGet, "/containers/"+id+"/json", nil, 15*time.Second)
	if err != nil {
		return false, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, 0, fmt.Errorf("查容器回 %d", resp.StatusCode)
	}
	var info struct {
		State struct {
			Running  bool   `json:"Running"`
			Status   string `json:"Status"`
			ExitCode int    `json:"ExitCode"`
		} `json:"State"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return false, 0, err
	}
	return info.State.Running, info.State.ExitCode, nil
}

func (d *DockerExec) containerLogs(ctx context.Context, id string) string {
	resp, err := d.do(ctx, http.MethodGet, "/containers/"+id+"/logs?stdout=1&stderr=1&tail=30", nil, 15*time.Second)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8000))
	// Docker logs 是 8 字节头 + 载荷的复用流；这里只取可打印尾段，给失败原因用。
	return clip(printableDockerLog(b), 800)
}

func printableDockerLog(b []byte) string {
	var out []rune
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == '\n' || c == '\t':
			out = append(out, rune(c))
		case c >= 32 && c < 127:
			out = append(out, rune(c))
		case c >= 0x80:
			// 保留 UTF-8 多字节（中文错误），跳过 Docker 复用流头里的控制字节。
			out = append(out, rune(c))
		}
	}
	return strings.TrimSpace(string(out))
}

// RemoveContainerByName 按精确名字删容器（助手/上一版本收尾；不存在按成功）。
func (d *DockerExec) RemoveContainerByName(ctx context.Context, name string) (string, error) {
	id, err := d.containerID(ctx, name)
	if err != nil {
		return "", err
	}
	if id == "" {
		return "容器 " + name + " 已不存在", nil
	}
	resp, err := d.do(ctx, http.MethodDelete, "/containers/"+id+"?force=1&v=1", nil, 60*time.Second)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return "", fmt.Errorf("删容器回 %d：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return "已删除容器 " + name, nil
}

// selfUpgrade 自升级：建 next（不启动）→ 起 helper（新镜像 + docker.sock + ops 卷）→
// helper 在父进程被停后完成切换。父进程成功路径上会被 stop，因此本函数不返回成功；
// helper 失败退出时父进程仍在，返回可读错误（服务不受影响）。
func (d *DockerExec) selfUpgrade(ctx context.Context, c Component, oldID string) (string, error) {
	name := containerName(c)
	next := name + "-next"
	prev := name + "-prev"
	helper := helperContainerName(c)
	for _, n := range []string{next, helper} {
		if id, _ := d.containerID(ctx, n); id != "" {
			_, _ = d.do(ctx, http.MethodDelete, "/containers/"+id+"?force=1", nil, 30*time.Second)
		}
	}
	_ = os.Remove(UpgradeResultPath) // 清掉上一轮标记（父进程与 /data/ops 同卷）

	if _, err := d.createContainer(ctx, c, next); err != nil {
		return "", fmt.Errorf("建升级候选容器失败——%w", err)
	}
	// 失败返回时清掉未接管的候选/助手；成功路径上父进程会被 helper 停掉，defer 不会执行。
	defer func() {
		_, _ = d.RemoveContainerByName(ctx, next)
		_, _ = d.RemoveContainerByName(ctx, helper)
	}()
	opsVolume := volumeSourceFor(c.Volumes, "/data/ops")
	if opsVolume == "" {
		opsVolume = "cored-ops"
	}
	img := strings.TrimSpace(c.Image)
	if img == "" {
		img = c.Name
	}
	payload := map[string]any{
		"Image": img,
		"name":  helper,
		"Cmd": []string{
			"setup-swap",
			"--socket", "/var/run/docker.sock",
			"--old", oldID,
			"--next", next,
			"--prev", prev,
			"--canonical", name,
			"--result", UpgradeResultPath,
		},
		"HostConfig": map[string]any{
			"Binds": []string{
				"/var/run/docker.sock:/var/run/docker.sock",
				opsVolume + ":/data/ops",
			},
			"NetworkMode": "none",
			"AutoRemove":  false,
			"User":        "0:0",
		},
		"Labels": map[string]string{"core.system": "setup-upgrade-helper", "core.component": c.Name},
	}
	buf, _ := json.Marshal(payload)
	resp, err := d.do(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(helper), strings.NewReader(string(buf)), 60*time.Second)
	if err != nil {
		return "", fmt.Errorf("建升级助手失败——%w", err)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("建升级助手回 %d：%s", resp.StatusCode, clip(string(body), 300))
	}
	var created struct {
		ID string `json:"Id"`
	}
	_ = json.Unmarshal(body, &created)
	if created.ID == "" {
		return "", fmt.Errorf("升级助手回包没有 Id：%s", clip(string(body), 200))
	}
	if err := d.startByID(ctx, created.ID, 30*time.Second); err != nil {
		_ = writeUpgradeResult(UpgradeResultPath, "failed: 启动升级助手失败："+err.Error())
		return "", fmt.Errorf("启动升级助手失败——%w", err)
	}

	// 成功时 helper 会停掉本进程（这里不会返回）；能走到下面的只有 helper 失败/卡住。
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		running, exit, err := d.containerRunning(ctx, created.ID)
		if err != nil {
			return "", fmt.Errorf("查升级助手状态失败——%w", err)
		}
		if !running {
			logs := d.containerLogs(ctx, created.ID)
			_ = writeUpgradeResult(UpgradeResultPath, "failed: 升级助手退出（exit="+fmt.Sprint(exit)+"）："+logs)
			return "", fmt.Errorf("升级助手退出（exit=%d）：%s", exit, logs)
		}
		time.Sleep(500 * time.Millisecond)
	}
	_ = d.stopByID(ctx, created.ID, 5*time.Second)
	_ = writeUpgradeResult(UpgradeResultPath, "failed: 升级助手 60s 未完成切换")
	return "", fmt.Errorf("升级助手 60s 未完成切换（已停掉助手；当前服务未受影响）")
}

// volumeSourceFor 从 bind 串里找容器路径对应的源（helper 要挂同一个 ops 卷写结果标记）。
func volumeSourceFor(volumes []string, containerPath string) string {
	for _, v := range volumes {
		parts := strings.Split(v, ":")
		if len(parts) >= 2 && parts[1] == containerPath {
			return parts[0]
		}
	}
	return ""
}

// RunSwap 一次性助手入口（cmd/cored 的 setup-swap 子命令调用）。顺序即安全契约：
// 停旧 → 改名保留 → next 改名 canonical → 启动 → 等在跑 → 写 ok；失败恢复上一版本。
func RunSwap(ctx context.Context, socket, oldID, next, prev, canonical, result string) error {
	d := NewDockerExec(socket)
	if err := writeUpgradeResult(result, "pending"); err != nil {
		return fmt.Errorf("写升级标记失败（未动现有容器）——%w", err)
	}
	oldID = strings.TrimSpace(oldID)
	// 先清掉上一轮遗留的 -prev：失败恢复只认本轮保留的旧容器，不能把陈旧副本当回滚点。
	if pid, _ := d.containerID(ctx, prev); pid != "" {
		if _, err := d.RemoveContainerByName(ctx, prev); err != nil {
			return fmt.Errorf("清理上一轮遗留容器失败（未动现有容器）——%w", err)
		}
	}
	fail := func(stage string, cause error) error {
		err := fmt.Errorf("%s：%w", stage, cause)
		_ = restorePrevious(d, ctx, oldID, prev, canonical)
		_ = writeUpgradeResult(result, "failed: "+err.Error())
		return err
	}
	if err := d.stopByID(ctx, oldID, 20*time.Second); err != nil {
		return fail("停旧容器失败", err)
	}
	if err := d.renameByID(ctx, oldID, prev); err != nil {
		return fail("保留旧容器失败", err)
	}
	nextID, err := d.containerID(ctx, next)
	if err != nil || nextID == "" {
		return fail("找不到升级候选容器", fmt.Errorf("next=%s err=%v", next, err))
	}
	if err := d.renameByID(ctx, nextID, canonical); err != nil {
		return fail("候选容器改名失败", err)
	}
	if err := d.startByID(ctx, nextID, 60*time.Second); err != nil {
		return fail("启动新版本失败", err)
	}
	// 给新 cored 一点启动时间；容器在跑=视为切换成功（健康由页面/版本读面复核）。
	for i := 0; i < 10; i++ {
		time.Sleep(500 * time.Millisecond)
		running, _, err := d.containerRunning(ctx, nextID)
		if err == nil && !running {
			return fail("新版本启动后退出了", fmt.Errorf("容器已不在运行"))
		}
	}
	if err := writeUpgradeResult(result, "ok"); err != nil {
		return err
	}
	return nil
}

// restorePrevious 助手失败路径：删掉新 canonical，把 -prev 改回原名并启动。
func restorePrevious(d *DockerExec, ctx context.Context, oldID, prev, canonical string) error {
	if id, _ := d.containerID(ctx, canonical); id != "" && id != oldID {
		_, _ = d.RemoveContainerByName(ctx, canonical)
	}
	pid, _ := d.containerID(ctx, prev)
	if pid == "" {
		pid = oldID
	}
	if pid == "" {
		return fmt.Errorf("没有上一版本容器可恢复")
	}
	if err := d.renameByID(ctx, pid, canonical); err != nil {
		return err
	}
	return d.startByID(ctx, pid, 60*time.Second)
}

func writeUpgradeResult(path, text string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(text+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
