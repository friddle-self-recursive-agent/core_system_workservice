// selfcheck.go —— 装完自检新实例能否自管（issue #248）。
//
// 现象：自安装模板（#243）起来的容器能跑、健康检查过，但它自己不能再做真安装：
// /v1/setup/state 回 execMode=docker, execReady=false（容器里没有 docker 组，连不上
// root:docker 0660 的 /var/run/docker.sock）。安装步骤却全绿——「装好」是假绿。
//
// 本文件把「新实例可自管」变成安装过程的一步：新实例起来后由安装器读它的
// /v1/setup/state，execReady=true 才算过；否则该步 failed → 走既有回滚路径。
package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// selfManageCheck 读新实例的 /v1/setup/state，确认 execReady=true；启动初期最多重试 6 次。
func (s *Service) selfManageCheck(ctx context.Context, c Component) (string, error) {
	port := 0
	if len(c.Ports) > 0 {
		port = c.Ports[0]
	}
	if port <= 0 {
		return "", fmt.Errorf("组件没有宿主端口，无法定位新实例")
	}
	target := fmt.Sprintf("http://127.0.0.1:%d/v1/setup/state", port)
	cli := &http.Client{Timeout: 5 * time.Second}
	if s.Client != nil && s.Client.Timeout > 0 && s.Client.Timeout < cli.Timeout {
		cli = s.Client
	}
	var lastErr error
	for i := 0; i < 6; i++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return "", fmt.Errorf("新实例自管自检请求构造失败——%w", err)
		}
		resp, err := cli.Do(req)
		if err == nil {
			buf, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				lastErr = fmt.Errorf("/v1/setup/state 回 %d：%s", resp.StatusCode, clip(string(buf), 200))
			} else {
				var st struct {
					ExecMode  string `json:"execMode"`
					ExecReady bool   `json:"execReady"`
					ExecWhy   string `json:"execWhy"`
				}
				if err := json.Unmarshal(buf, &st); err != nil {
					lastErr = fmt.Errorf("/v1/setup/state 回包不是 JSON——%s", clip(string(buf), 200))
				} else if !st.ExecReady {
					why := strings.TrimSpace(st.ExecWhy)
					if why == "" {
						why = "execReady=false（新实例没有可用的真执行面）"
					}
					return "", fmt.Errorf("新实例可自管：否——execMode=%s，%s", st.ExecMode, why)
				} else {
					return fmt.Sprintf("新实例可自管：是（%s execReady=true）", target), nil
				}
			}
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return "", fmt.Errorf("新实例可自管：否——读不到 %s：%v", target, lastErr)
}
