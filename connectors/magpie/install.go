// install.go —— connectops-magpie 写面 install（issue #255）：docker 拉起 / http 健康探查。
//
// 标准安装流程（与 #242 同口径）：
//
//	docker 模式：pull → up → health → metric（打一次 metric-query，必须“有数”）
//	http   模式：health → metric（不创建容器；装的是已运行的网关）
//
// 失败即停：已创建的容器删除；本次新拉的镜像删除（拉取前已存在=保留）；结果里逐步
// 记录 done/failed 与回滚动作，页面可重试（重试仍走同一 install op）。
package magpie

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
)

// InstallStep 单步安装记录（status=pending|running|done|failed；detail=人可读证据）。
type InstallStep struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Detail     string `json:"detail,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// ContainerInfo 已拉起容器的只读投影（不暴露 Docker Engine 内部字段）。
type ContainerInfo struct {
	Name  string `json:"name"`
	Image string `json:"image"`
	Port  int    `json:"port"`
}

// InstallResult install 回执（ok=false 时 error 与 failed step 同源可见）。
type InstallResult struct {
	OK         bool           `json:"ok"`
	Mode       string         `json:"mode"` // docker | http
	Image      string         `json:"image,omitempty"`
	Container  *ContainerInfo `json:"container,omitempty"`
	Steps      []InstallStep  `json:"steps"`
	Rollback   []InstallStep  `json:"rollback,omitempty"`
	RolledBack bool           `json:"rolledBack,omitempty"`
	Health     *HealthResult  `json:"health,omitempty"`
	Metric     *MetricResult  `json:"metric,omitempty"`
	Error      string         `json:"error,omitempty"`
	At         string         `json:"at"`
}

// InstallError 携带结构化步骤的安装失败（apiserver 502 回执可带 steps/rollback）。
type InstallError struct {
	Result InstallResult
	Err    error
}

func (e *InstallError) Error() string {
	if e == nil || e.Err == nil {
		return "install 失败"
	}
	return e.Err.Error()
}

// Unwrap 保留 errors.Is/As 链（ErrWriteDisabled 不在此路径，写面闸在 Invoke 前置）。
func (e *InstallError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// install 写面执行（调用方已过 writeEnabled 闸）。
func (c *Connector) install(ctx context.Context, params map[string]string) (InstallResult, error) {
	cfg := c.snapshot()
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode != "docker" && mode != "http" {
		return InstallResult{}, fmt.Errorf("mode=%q 不在词表（docker|http）", cfg.Mode)
	}
	if v := strings.TrimSpace(params["image"]); v != "" {
		cfg.Image = v
	}
	if v := strings.TrimSpace(params["hostPort"]); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 && p <= 65535 {
			cfg.HostPort = p
		}
	}
	if v := strings.TrimSpace(params["containerPort"]); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 && p <= 65535 {
			cfg.ContainerPort = p
			if cfg.HostPort <= 0 {
				cfg.HostPort = p
			}
		}
	}
	window := strings.TrimSpace(params["window"])
	if window == "" {
		window = "1h"
	}

	res := InstallResult{Mode: mode, Image: cfg.Image, At: time.Now().UTC().Format(time.RFC3339)}
	if mode == "docker" {
		if err := c.installDocker(ctx, cfg, window, &res); err != nil {
			res.OK = false
			res.Error = err.Error()
			return res, err
		}
	} else {
		if err := c.installHTTP(ctx, cfg, window, &res); err != nil {
			res.OK = false
			res.Error = err.Error()
			return res, err
		}
	}
	res.OK = true
	return res, nil
}

// installHTTP 已有网关的安装验收：health + metric，不创建容器。
func (c *Connector) installHTTP(ctx context.Context, cfg Config, window string, res *InstallResult) error {
	h, err := runStep(res, "health", "健康探查 "+cfg.BaseURL+cfg.HealthPath, func() (string, error) {
		r, err := c.health(ctx)
		if err != nil {
			return "", err
		}
		res.Health = r
		return fmt.Sprintf("HTTP %d（%dms）", r.Status, r.LatencyMs), nil
	})
	_ = h
	if err != nil {
		return err
	}
	return runMetricStep(ctx, c, cfg, window, res)
}

// installDocker docker 模式：pull → up → health → metric；任一步失败回滚本次创建的容器/镜像。
func (c *Connector) installDocker(ctx context.Context, cfg Config, window string, res *InstallResult) error {
	if !safeImageRe.MatchString(strings.TrimSpace(cfg.Image)) {
		return fmt.Errorf("install 未声明合法镜像（config.image / params.image）：%q", cfg.Image)
	}
	ex := setup.NewDockerExec(cfg.DockerSocket)
	if ok, why := ex.Ready(); !ok {
		return fmt.Errorf("真执行不可用：%s", why)
	}
	comp, err := c.installComponent()
	if err != nil {
		return err
	}
	// params 覆盖（image/hostPort/containerPort）必须同步到执行面组件——否则页面传的端口/镜像
	// 只改了回执，容器仍按启动时声明起，安装后健康探查会打错端口。
	comp.Image = cfg.Image
	comp.Ports = []int{cfg.HostPort}
	comp.ContainerPort = cfg.ContainerPort

	presentBefore, _ := ex.ImagePresent(ctx, cfg.Image)
	created, pulled := false, false

	fail := func(err error) error {
		res.Rollback = c.rollbackInstall(ctx, ex, comp, created, pulled && !presentBefore)
		res.RolledBack = true
		return err
	}

	if _, err := runStep(res, "pull", "拉镜像 "+cfg.Image, func() (string, error) {
		out, err := ex.Pull(ctx, cfg.Image)
		if err != nil {
			return out, err
		}
		pulled = true
		return out, nil
	}); err != nil {
		return fail(err)
	}
	if _, err := runStep(res, "up", "起容器 "+cfg.ContainerName, func() (string, error) {
		// Up 会先删同名 cored-inst-* 再建，失败也可能已留下半成品；先置 created=true，
		// 让失败补偿必尝试 RemoveContainer（不存在=按成功返回，不会误删前缀外容器）。
		created = true
		out, err := ex.Up(ctx, comp)
		if err != nil {
			return out, err
		}
		res.Container = &ContainerInfo{Name: "cored-inst-" + sanitizeName(cfg.ContainerName), Image: cfg.Image, Port: cfg.HostPort}
		return out, nil
	}); err != nil {
		return fail(err)
	}
	if _, err := runStep(res, "health", fmt.Sprintf("健康探查 127.0.0.1:%d%s", cfg.HostPort, cfg.HealthPath), func() (string, error) {
		out, err := ex.Health(ctx, comp)
		if err != nil {
			return "", err
		}
		res.Health = &HealthResult{
			OK: true, State: "ok", BaseURL: fmt.Sprintf("http://127.0.0.1:%d", cfg.HostPort),
			Path: cfg.HealthPath, Status: 200, Source: TypeName,
		}
		return out, nil
	}); err != nil {
		return fail(err)
	}
	// 指标自检打新容器自己的指标面（不是安装器进程的视角）。
	localMetrics := fmt.Sprintf("http://127.0.0.1:%d%s", cfg.HostPort, cfg.MetricsPath)
	if err := runMetricStepAt(ctx, c, cfg, window, localMetrics, res); err != nil {
		return fail(err)
	}
	return nil
}

// runMetricStep metric 自检（打声明源）。
func runMetricStep(ctx context.Context, c *Connector, cfg Config, window string, res *InstallResult) error {
	return runMetricStepAt(ctx, c, cfg, window, "", res)
}

// runMetricStepAt metric 自检（overrideURL 非空=打指定地址）。
func runMetricStepAt(ctx context.Context, c *Connector, cfg Config, window, overrideURL string, res *InstallResult) error {
	_, err := runStep(res, "metric", "指标自检 metric-query?window="+window, func() (string, error) {
		m, err := c.metricQueryAt(ctx, map[string]string{"window": window, "groupBy": "model"}, overrideURL)
		if err != nil {
			return "", err
		}
		res.Metric = m
		if m.Empty || m.Totals.Requests == 0 || m.Samples == 0 {
			return "", fmt.Errorf("metric-query 无数据（samples=0/requests=0）——指标面未就绪，不冒充自检通过")
		}
		return fmt.Sprintf("samples=%d requests=%d totalTokens=%d", m.Samples, m.Totals.Requests, m.Totals.TotalTokens), nil
	})
	return err
}

// rollbackInstall 失败补偿：删本次创建的容器；删本次新拉取的镜像（拉前已存在=保留）。
func (c *Connector) rollbackInstall(ctx context.Context, ex *setup.DockerExec, comp setup.Component, created, removeImage bool) []InstallStep {
	var out []InstallStep
	if created {
		out = append(out, runRollbackStep("rollback/container", "删除本次创建的容器", func() (string, error) {
			return ex.RemoveContainer(ctx, comp)
		}))
	}
	if removeImage {
		out = append(out, runRollbackStep("rollback/image", "删除本次新拉取的镜像 "+comp.Image, func() (string, error) {
			return ex.RemoveImage(ctx, comp.Image)
		}))
	}
	if len(out) == 0 {
		out = append(out, InstallStep{ID: "rollback", Title: "无需回滚", Status: "done", Detail: "失败发生前没有创建容器/拉取镜像"})
	}
	return out
}

func runRollbackStep(id, title string, fn func() (string, error)) InstallStep {
	start := time.Now()
	step := InstallStep{ID: id, Title: title, Status: "running"}
	detail, err := fn()
	step.DurationMs = time.Since(start).Milliseconds()
	if err != nil {
		step.Status = "failed"
		step.Detail = err.Error()
		return step
	}
	step.Status = "done"
	step.Detail = clipText(detail, 300)
	return step
}

// runStep 执行一步并落记录（失败=status failed + 错误词；成功=done + 摘要）。
func runStep(res *InstallResult, id, title string, fn func() (string, error)) (InstallStep, error) {
	step := InstallStep{ID: id, Title: title, Status: "running"}
	start := time.Now()
	detail, err := fn()
	step.DurationMs = time.Since(start).Milliseconds()
	if err != nil {
		step.Status = "failed"
		step.Detail = clipText(err.Error(), 300)
		res.Steps = append(res.Steps, step)
		return step, fmt.Errorf("%s 失败：%w", title, err)
	}
	step.Status = "done"
	step.Detail = clipText(detail, 300)
	res.Steps = append(res.Steps, step)
	return step, nil
}

// sanitizeName 容器名安全化（与 setup.containerName 同口径：小写字母/数字/中划线）。
func sanitizeName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	lastDash := false
	for _, r := range name {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}
