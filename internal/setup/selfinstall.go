// selfinstall.go —— 内置「装本系统自身」模板与升级语义（issue #243）。
//
// 现象：向导推荐的组件里从来没有本系统自身（cored + 文档库），正式安装只能手工写
// /srv/cored/docker-compose.yml。页面装出来的是 nginx 之类周边件，而且模型现编的
// cored 镜像名（fio/cored:latest）根本拉不到。
//
// 本文件落三件事，全部内置、可测、不靠模型现编：
//  1. SelfInstallTemplate：镜像（CI 产物 ghcr.io/.../cored，digest 可解析）、36711 端口、
//     /data/{docs,ops,scheme} 三个卷、必需旗标、GET /v1/version 健康检查；
//  2. 推荐面置顶：模型给的 cored/docs 条目一律被内置模板替换（不再出现编造镜像）；
//  3. 升级面：已装机器再提交=拉新镜像 → 停旧保留 -prev → 起新 → 健康通过 → 清理旧容器；
//     失败回滚恢复上一版本，不硬删数据卷。
package setup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SelfImageRepo CI 构建的公开镜像（.github/workflows/build-image.yml push 的同一仓库）。
const SelfImageRepo = "ghcr.io/friddle-self-recursive-agent/cored"

// DigestResolver 镜像 digest 读面（DockerExec 实现；nil=无真执行面，模板只能用 tag）。
type DigestResolver interface {
	ImageDigest(ctx context.Context, image string) (string, error)
}

// SelfInstallTemplate 内置自装模板（不是让模型现编）。digest 非空时把镜像钉到
// repo@sha256:...（避免 latest 漂移）；为空时保留 :latest 并由调用方标注未固定。
func SelfInstallTemplate(digest string) Component {
	digest = strings.TrimSpace(digest)
	image := SelfImageRepo + ":latest"
	why := "本系统自身（cored + sqlite 文档库）：镜像来自 CI 产物，latest 可能漂移——真执行面会解析 digest"
	if digest != "" {
		image = SelfImageRepo + "@" + digest
		why = "本系统自身（cored + sqlite 文档库）：镜像已固定到 CI 产物 digest " + shortDigest(digest)
	}
	return Component{
		Name:  "cored",
		Why:   why,
		Image: image,
		// 宿主端口 36711（CORE_SYSTEM_ADDR=0.0.0.0:36711）；容器内同端口。
		Ports:         []int{36711},
		ContainerPort: 36711,
		// 三个数据卷（容器路径 /data/{docs,ops,scheme}）+ Docker socket（真执行面）。
		// 命名卷跨升级保留；不把数据放在容器可写层里。
		Volumes: []string{
			"cored-docs:/data/docs",
			"cored-ops:/data/ops",
			"cored-scheme:/data/scheme",
			"/var/run/docker.sock:/var/run/docker.sock",
		},
		Env: []string{
			"TZ=Asia/Shanghai",
			"CORE_SYSTEM_ADDR=0.0.0.0:36711",
		},
		// 必需旗标与手工 compose 同源（#243 issue 原文）：文档库/ops/秘密库/真执行/scheme。
		Command: []string{
			"--docs", "/data/docs",
			"--docs-backend", "sqlite",
			"--docs-db", "/data/ops/docs.db",
			"--ops-db", "/data/ops/ops.db",
			"--allow-apply",
			"--metrics-source",
			"--secrets-db", "/data/ops/secrets.db",
			"--install-exec", "docker",
			"--scheme", "/data/scheme/scheme.yaml",
		},
		HealthPath:  "/v1/version",
		NetworkMode: "host", // 与手工 compose 一致：cored 直接听宿主 36711，健康探查打 127.0.0.1:36711
		ImageDigest: digest,
		SelfInstall: true,
		Builtin:     true,
	}
}

func shortDigest(d string) string {
	if len(d) <= 19 {
		return d
	}
	return d[:19] + "…"
}

// withSelfTemplate 内置模板置顶，并移除模型给的 cored/docs 条目（自装模板已含 sqlite
// 文档库；模型常给 fio/cored:latest / fio/docs-sqlite:latest 这类不存在的镜像）。
func withSelfTemplate(comps []Component, self Component) ([]Component, bool) {
	out := make([]Component, 0, len(comps)+1)
	out = append(out, self)
	replaced := false
	for _, c := range comps {
		if c.Name == "cored" || c.Name == "docs" {
			replaced = true
			continue
		}
		out = append(out, c)
	}
	return out, replaced
}

// selfTemplate 解析 CI 产物的当前 digest 并生成模板（取不到=保留 latest，Why 里诚实标注）。
func (s *Service) selfTemplate(ctx context.Context) Component {
	resolver, ok := s.Exec.(DigestResolver)
	if !ok {
		return SelfInstallTemplate("")
	}
	digest, err := resolver.ImageDigest(ctx, SelfImageRepo+":latest")
	if err != nil || strings.TrimSpace(digest) == "" {
		return SelfInstallTemplate("")
	}
	return SelfInstallTemplate(digest)
}

// Upgrade 已装机器上再装本系统自身：不重写 scheme / Provider，只拉新镜像并按升级路径
// 替换 cored 容器（旧容器保留到健康通过；失败回滚恢复）。
func (s *Service) Upgrade(ctx context.Context) (State, error) {
	s.mu.Lock()
	if !s.State.Initialized {
		st := cloneState(s.State)
		s.mu.Unlock()
		return st, fmt.Errorf("还没有完成首次安装——先走完向导再升级")
	}
	if s.installing || s.State.Running {
		st := cloneState(s.State)
		s.mu.Unlock()
		return st, fmt.Errorf("安装/升级仍在执行，等当前步骤收口后再试")
	}
	target, scale := s.State.Target, s.State.Scale
	s.mu.Unlock()

	self := s.selfTemplate(ctx)
	self.Upgrade = true
	comps, problems := s.normalizeComponents(ctx, []Component{self})
	if len(problems) > 0 {
		return s.failState(fmt.Errorf("升级不可用：%s", strings.Join(problems, "；")))
	}
	comps[0].Upgrade = true
	network := s.resolveNetwork(ctx)
	comps = applyNetworkToComponents(comps, network)

	taskName := "upgrade-" + s.now().Format("20060102-150405")
	if s.Applier != nil {
		if err := s.applyTask(ctx, taskName, target, scale, comps); err != nil {
			return s.failState(fmt.Errorf("升级 Task 对象落库失败——%w", err))
		}
	}
	runID := int64(0)
	if s.Runs != nil {
		if id, err := s.Runs.Start(taskName, target, scale); err == nil {
			runID = id
		} else {
			fmt.Fprintf(os.Stderr, "cored: 升级 run 未起（%v）——升级照跑，run 记录缺席\n", err)
		}
	}

	s.mu.Lock()
	s.State.Components = comps
	s.State.Steps = BuildSteps(comps)
	s.State.Task = taskName
	s.State.Run = runID
	s.State.Phase = "Analyzing"
	s.State.StartedAt = s.stamp()
	s.State.FinishedAt = ""
	s.State.LastError = ""
	s.State.Rollback = nil
	s.State.OwnedImages = map[string]bool{}
	s.State.Network = network
	s.State.Upgrade = true
	s.State.Running = true
	s.installing = true
	s.save()
	st := cloneState(s.State)
	s.mu.Unlock()

	go s.runInstall()
	return st, nil
}

// RecoverUpgrade 新 cored 启动时收口升级状态（#243）：助手容器在父进程被停后完成切换并
// 写 /data/ops/setup-upgrade-result。ok=全部步骤 Done；failed=Phase Failed 留原文；
// pending=助手还在等新容器起来，后台轮询到终态。标记缺席=升级中断，如实标 Failed。
func (s *Service) RecoverUpgrade() {
	s.mu.Lock()
	if !s.State.Upgrade || s.State.Phase == "Done" || s.State.Phase == "Failed" {
		s.mu.Unlock()
		return
	}
	path := UpgradeResultPath
	if s.Path != "" {
		path = filepath.Join(filepath.Dir(s.Path), "setup-upgrade-result")
	}
	buf, err := os.ReadFile(path)
	if err != nil {
		s.State.Phase = "Failed"
		s.State.LastError = "升级中断：找不到助手结果标记（" + path + "）——请检查新版容器是否起来，或重试升级"
		s.State.FinishedAt = s.stamp()
		s.State.Running = false
		s.installing = false
		s.save()
		s.mu.Unlock()
		return
	}
	text := strings.TrimSpace(string(buf))
	if text == "pending" {
		s.mu.Unlock()
		go s.waitUpgradeResult(path, 90*time.Second)
		return
	}
	s.applyUpgradeResultLocked(text, path)
	s.mu.Unlock()
}

// waitUpgradeResult 助手切换期间新 cored 已起来：轮询结果标记，超时如实标 Failed。
func (s *Service) waitUpgradeResult(path string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		buf, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		text := strings.TrimSpace(string(buf))
		if text == "pending" || text == "" {
			continue
		}
		s.mu.Lock()
		s.applyUpgradeResultLocked(text, path)
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	s.State.Phase = "Failed"
	s.State.LastError = "升级结果标记超时（助手未在 90s 内写 ok/failed）——请检查容器状态"
	s.State.FinishedAt = s.stamp()
	s.State.Running = false
	s.installing = false
	s.save()
	s.mu.Unlock()
}

func (s *Service) applyUpgradeResultLocked(text, path string) {
	_ = os.Remove(path)
	s.State.Running = false
	s.installing = false
	s.State.FinishedAt = s.stamp()
	if text == "ok" {
		for i := range s.State.Steps {
			if s.State.Steps[i].Status == "failed" {
				continue
			}
			s.State.Steps[i].Status = "done"
			s.State.Steps[i].At = s.stamp()
			if s.State.Steps[i].Detail == "" {
				s.State.Steps[i].Detail = "升级助手已切换容器并通过运行检查"
			}
		}
		s.State.Phase = "Done"
		s.State.LastError = ""
		s.save()
		go s.cleanupUpgradeArtifacts()
		return
	}
	s.State.Phase = "Failed"
	s.State.LastError = strings.TrimPrefix(text, "failed: ")
	for i := range s.State.Steps {
		if s.State.Steps[i].Status == "running" {
			s.State.Steps[i].Status = "failed"
			s.State.Steps[i].Detail = s.State.LastError
		}
	}
	s.save()
}

// cleanupUpgradeArtifacts 升级成功后清掉 -prev 与一次性助手容器（失败只留日志，不翻转 Done）。
func (s *Service) cleanupUpgradeArtifacts() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	comp := SelfInstallTemplate("")
	if ue, ok := s.Exec.(UpgradeExecutor); ok {
		if out, err := ue.CleanupPrevious(ctx, comp); err != nil {
			fmt.Fprintf(os.Stderr, "cored: 升级后清理上一版本失败（%v）——%s\n", err, out)
		}
	}
	if nr, ok := s.Exec.(NamedContainerRemover); ok {
		if out, err := nr.RemoveContainerByName(ctx, helperContainerName(comp)); err != nil {
			fmt.Fprintf(os.Stderr, "cored: 升级后清理助手容器失败（%v）——%s\n", err, out)
		}
	}
}

// upgradeResultText 读助手结果标记（ok/failed:/pending）；缺席=空串（helper 尚未写或非自升级）。
func (s *Service) upgradeResultText() (string, string) {
	path := UpgradeResultPath
	if s.Path != "" {
		path = filepath.Join(filepath.Dir(s.Path), "setup-upgrade-result")
	}
	buf, err := os.ReadFile(path)
	if err != nil {
		return "", path
	}
	return strings.TrimSpace(string(buf)), path
}
