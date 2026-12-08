// Package install —— require 依赖安装器（cli / connectOps），apply 闸的姊妹面。
//
// 口径（2026-12-03 用户裁决）：require 未满足不是「报个错让人自己猜」，而是给出可执行
// 安装计划并（显式 --execute 时）真装：
//
//   - cli 缺       → 平台安装命令（apt/dnf/apk/brew/winget…），--execute 才跑；
//   - connectOps 缺 → clone github.<owner>/<repo> → 按仓内 service.yaml 构建 CLI 二进制
//     → 起 docker 容器（restart=unless-stopped，端口只绑 127.0.0.1）
//     → 把 objects/*.yaml 经 cored POST /v1/apply 注册；
//   - 每一步都落 Step 回执（done/skipped/failed + 命令/原因），失败不静默。
//
// 依赖方向：本包 → internal/scheme（词形/探活）+ 标准库；不 import cored/apiserver。
// 测试可注入 Runner（命令）与 HTTP client（cored/健康检查），不真跑 docker/git。
package install

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// Options 安装器装配参数（缺省=干跑：只出计划不落动作）。
type Options struct {
	Execute         bool               // 真执行（缺省 false=只列命令）
	SkipRuntime     bool               // 不拉起 docker 容器
	SkipObjects     bool               // 不 apply 声明对象
	Offline         bool               // 离线模式：跳过 gh-release，直接走 clone-build（develop default-task）
	RequireChecksum bool               // 强制要求 gh-release 带 checksum 校验锚（缺席则降级 clone-build）
	CloneRoot       string             // connectOps clone 根（缺省 ~/Project/self-recursive-agent）
	BinDir          string             // CLI 二进制安装目录（缺省 ~/bin）
	ArtifactsDir    string             // 同构产物根目录（缺省 env CORED_CONNECTORS_DIR 或 <BinDir>/../connectors）
	ManifestPath    string             // 可选自定义 connectors 清单路径（空=内嵌默认清单）
	GitHubAPIBase   string             // GitHub Releases API 基址（空=https://api.github.com；测试可注入 httptest）
	GitHubToken     string             // GitHub API Token（空=env GITHUB_TOKEN）
	TargetOS        string             // release 匹配目标 OS（空=runtime.GOOS）
	TargetArch      string             // release 匹配目标 ARCH（空=runtime.GOARCH）
	CoredURL        string             // cored 基址（缺省 env CORED_ADDR / CORE_SYSTEM_CORED）
	FieldManager    string             // apply 归因键（缺省 task:global/req-chrome-driverless-ops）
	SubjectUser     string             // apply 主体（缺省 connector-install）
	HealthWait      time.Duration      // 容器/HTTP 健康等待（缺省 30s）
	Runner          Runner             // 命令执行（nil=exec.CommandContext）
	HTTP            *http.Client       // HTTP client（nil=10s 超时）
	ReleaseFetcher  ReleaseFetcher     // 可注入 release 获取器（nil=默认 GitHub API）
	DevelopBuilder  DevelopTaskBuilder // 可注入 develop default-task 构建器（nil=内置实现）
	LookPath        func(string) (string, error)
	Now             func() time.Time
}

// Runner 命令执行注入面（dir=工作目录）。
type Runner func(ctx context.Context, dir, name string, args ...string) ([]byte, error)

// Step 一步安装动作（机器可读回执）。
type Step struct {
	Kind         string `json:"kind"`                   // require-cli|release-download|clone|build|runtime|objects|health|connectops-install
	Target       string `json:"target"`                 // docker.io / github.com/... / 容器名 / 对象键
	Action       string `json:"action"`                 // 计划执行的命令或动作说明
	Status       string `json:"status"`                 // planned|done|skipped|failed
	WhichPath    string `json:"whichPath,omitempty"`    // gh-release | clone-build | bundled-image | failed
	TaskWorkflow string `json:"taskWorkflow,omitempty"` // default-task（clone-build 走 develop default-task 时标注）
	Detail       string `json:"detail,omitempty"`
}

// Report 一次安装的完整回执。
type Report struct {
	Steps     []Step         `json:"steps"`
	Traces    []InstallTrace `json:"traces,omitempty"` // ConnectOps 安装留痕（含 which-path/版本/校验和/降级与失败因由）
	Warnings  []string       `json:"warnings,omitempty"`
	Satisfied bool           `json:"satisfied"` // 全量 require 最终是否满足（干跑=未验证）
}

// Installer 安装器。
type Installer struct {
	opt Options
}

// New 构建安装器（缺省填平；Execute=false 即干跑）。
func New(opt Options) *Installer {
	if strings.TrimSpace(opt.CloneRoot) == "" {
		opt.CloneRoot = defaultCloneRoot()
	}
	if strings.TrimSpace(opt.BinDir) == "" {
		opt.BinDir = defaultBinDir()
	}
	if strings.TrimSpace(opt.ArtifactsDir) == "" {
		if envDir := strings.TrimSpace(os.Getenv("CORED_CONNECTORS_DIR")); envDir != "" {
			opt.ArtifactsDir = envDir
		} else {
			opt.ArtifactsDir = filepath.Join(filepath.Dir(filepath.Clean(opt.BinDir)), "connectors")
		}
	}
	if strings.TrimSpace(opt.FieldManager) == "" {
		opt.FieldManager = "task:global/req-chrome-driverless-ops"
	}
	if strings.TrimSpace(opt.SubjectUser) == "" {
		opt.SubjectUser = "connector-install"
	}
	if opt.HealthWait <= 0 {
		opt.HealthWait = 30 * time.Second
	}
	if opt.Runner == nil {
		opt.Runner = runCommand
	}
	if opt.HTTP == nil {
		opt.HTTP = &http.Client{Timeout: 10 * time.Second}
	}
	if opt.LookPath == nil {
		opt.LookPath = exec.LookPath
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if strings.TrimSpace(opt.CoredURL) == "" {
		opt.CoredURL = firstNonEmpty(os.Getenv("CORED_ADDR"), os.Getenv("CORE_SYSTEM_CORED"))
	}
	return &Installer{opt: opt}
}

func defaultCloneRoot() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Project", "self-recursive-agent")
	}
	return "."
}

func defaultBinDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "bin")
	}
	return "."
}

// Run 按 requires 逐条安装（cli → 平台命令；connectOps → 双路安装 gh-release/clone-build + runtime/apply）。
func (in *Installer) Run(ctx context.Context, rs []scheme.RequireDecl) (*Report, error) {
	if err := scheme.ValidateRequires(rs); err != nil {
		return nil, err
	}
	rep := &Report{}
	blocking, advisory := scheme.ProbeRequires(rs, scheme.HostProbe{LookPath: in.opt.LookPath})
	rep.Warnings = append(rep.Warnings, advisory...)
	var connErrs []string
	for _, r := range rs {
		switch r.Type {
		case scheme.RequireTypeCLI:
			in.installCLI(ctx, rep, r)
		case scheme.RequireTypeConnectOps:
			if err := in.installConnectOps(ctx, rep, r); err != nil {
				lv := strings.TrimSpace(r.Level)
				if lv == "" || lv == scheme.RequireLevelMust {
					connErrs = append(connErrs, err.Error())
				} else {
					rep.Warnings = append(rep.Warnings, err.Error())
				}
			}
		}
	}
	// 终局复探（真执行后）：所有 must cli 仍缺或 must connectOps 双路均败=显式失败，不静默。
	if in.opt.Execute {
		var unmet []string
		for _, r := range rs {
			if r.Type != scheme.RequireTypeCLI {
				continue
			}
			// 只有 must（含缺省）才是阻塞判据；optional/disable 只记录不判失败。
			lv := strings.TrimSpace(r.Level)
			if lv == "" {
				lv = scheme.RequireLevelMust
			}
			if lv != scheme.RequireLevelMust {
				continue
			}
			b, _ := scheme.ProbeRequires([]scheme.RequireDecl{r}, scheme.HostProbe{LookPath: in.opt.LookPath})
			unmet = append(unmet, b...)
		}
		unmet = append(unmet, connErrs...)
		rep.Satisfied = len(unmet) == 0
		if len(unmet) > 0 {
			rep.Warnings = append(rep.Warnings, unmet...)
		}
	} else {
		rep.Satisfied = len(blocking) == 0
	}
	if in.opt.Execute && !rep.Satisfied {
		if len(connErrs) > 0 {
			return rep, fmt.Errorf("connectOps 双路安装存在未满足缺口：%s", strings.Join(connErrs, "；"))
		}
		return rep, fmt.Errorf("安装后仍有 require 未满足（见 report.warnings）")
	}
	return rep, nil
}

// installCLI 缺 → 安装命令（--execute 才跑）。
func (in *Installer) installCLI(ctx context.Context, rep *Report, r scheme.RequireDecl) {
	// 非 must 项不装（optional=诚实缺席降级，disable=显式关闭）——但要说清「在位/缺席」，
	// 不能拿 ProbeRequires 的空阻塞列表冒充「已在位」。
	lv := strings.TrimSpace(r.Level)
	if lv != "" && lv != scheme.RequireLevelMust {
		probe := r
		probe.Level = scheme.RequireLevelMust
		blocking, _ := scheme.ProbeRequires([]scheme.RequireDecl{probe}, scheme.HostProbe{LookPath: in.opt.LookPath})
		detail := "已在位"
		if len(blocking) > 0 {
			detail = "level=" + lv + "，未满足不安装（不阻塞）"
		}
		rep.Steps = append(rep.Steps, Step{Kind: "require-cli", Target: r.Name, Status: "skipped", Detail: detail})
		return
	}
	blocking, _ := scheme.ProbeRequires([]scheme.RequireDecl{r}, scheme.HostProbe{LookPath: in.opt.LookPath})
	if len(blocking) == 0 {
		rep.Steps = append(rep.Steps, Step{Kind: "require-cli", Target: r.Name, Status: "skipped", Detail: "已在位"})
		return
	}
	hint := scheme.InstallHint(r.Name, "", in.opt.LookPath)
	step := Step{Kind: "require-cli", Target: r.Name, Action: hint, Status: "planned"}
	if !in.opt.Execute {
		step.Detail = "干跑：未执行（加 --execute 真装）"
		rep.Steps = append(rep.Steps, step)
		return
	}
	out, err := in.opt.Runner(ctx, "", "sh", "-c", hint)
	if err != nil {
		step.Status = "failed"
		step.Detail = fmt.Sprintf("%v: %s", err, truncate(string(out), 240))
	} else {
		step.Status = "done"
		step.Detail = truncate(string(out), 240)
	}
	rep.Steps = append(rep.Steps, step)
}

// installConnectOps 双路获取（gh-release 直下 / 降级 clone-build 走 develop default-task）→ runtime → objects。
func (in *Installer) installConnectOps(ctx context.Context, rep *Report, r scheme.RequireDecl) error {
	repo := scheme.NormalizeGithubRepo(r.Name)
	if repo == "" {
		err := fmt.Errorf("connectOps %q 不是 github.<owner>/<repo> 词形", r.Name)
		rep.Steps = append(rep.Steps, Step{Kind: "connectops-install", Target: r.Name, Status: "failed", WhichPath: PathFailed, Detail: err.Error()})
		return err
	}
	var entryPtr *ConnectorEntry
	if m, err := LoadConnectorsManifest(in.opt.ManifestPath); err == nil {
		if e, ok := m.FindByRepoOrName(repo); ok {
			eCopy := e
			entryPtr = &eCopy
		}
	}
	dir := filepath.Join(in.opt.CloneRoot, lastSeg(repo))
	mfPtr, trace, err := in.installConnectOpsDualPath(ctx, rep, repo, entryPtr, r.Version)
	if err != nil {
		return err
	}
	if mfPtr != nil {
		if !in.opt.SkipRuntime {
			in.runtime(ctx, rep, dir, *mfPtr)
		}
		if !in.opt.SkipObjects {
			in.applyObjects(ctx, rep, dir, *mfPtr)
		}
		return nil
	}
	// 无 service.yaml 但命中清单条目（如第三方 connectops-ldap）且已配置 cored：按清单声明自动注册在册。
	if entryPtr != nil && !in.opt.SkipObjects && in.opt.Execute && strings.TrimSpace(in.opt.CoredURL) != "" {
		objYAML := ConnectorOpsObjectYAML(*entryPtr, trace.BinaryPath)
		step := Step{
			Kind:   "objects",
			Target: "ConnectorOps/" + firstNonEmpty(entryPtr.Scope, "global") + "/" + entryPtr.Name,
			Action: "POST " + in.opt.CoredURL + "/v1/apply",
			Status: "planned",
		}
		if key, kErr := parseObjectKey([]byte(objYAML)); kErr != nil {
			step.Status = "failed"
			step.Detail = kErr.Error()
		} else if aErr := in.apply(ctx, key, []byte(objYAML)); aErr != nil {
			step.Status = "failed"
			step.Detail = aErr.Error()
		} else {
			step.Status = "done"
			step.Detail = "which-path=" + trace.WhichPath
		}
		rep.Steps = append(rep.Steps, step)
	}
	return nil
}

func (in *Installer) ensureClone(ctx context.Context, dir, repo string) ([]byte, error) {
	if st, err := os.Stat(filepath.Join(dir, ".git")); err == nil && st.IsDir() {
		if out, err := in.opt.Runner(ctx, dir, "git", "fetch", "--all", "--prune"); err != nil {
			return out, err
		}
		return in.opt.Runner(ctx, dir, "git", "pull", "--ff-only")
	}
	if err := os.MkdirAll(in.opt.CloneRoot, 0o755); err != nil {
		return nil, err
	}
	return in.opt.Runner(ctx, in.opt.CloneRoot, "git", "clone", "git@"+repo+".git", dir)
}

// build 按 service.yaml spec.build 编 CLI 二进制（go build；无 build 段=跳过）。
func (in *Installer) build(ctx context.Context, rep *Report, dir string, mf ServiceManifest) {
	pkg := strings.TrimSpace(mf.Spec.Build.Package)
	if pkg == "" {
		rep.Steps = append(rep.Steps, Step{Kind: "build", Target: dir, Status: "skipped", Detail: "service.yaml 无 spec.build（纯容器组件）"})
		return
	}
	name := strings.TrimSpace(mf.Spec.Build.Binary)
	if name == "" {
		name = lastSeg(pkg)
	}
	outPath := filepath.Join(in.opt.BinDir, name)
	step := Step{Kind: "build", Target: name, Action: "go build -o " + outPath + " " + pkg, Status: "planned"}
	if !in.opt.Execute {
		step.Detail = "干跑：未构建"
		rep.Steps = append(rep.Steps, step)
		return
	}
	if err := os.MkdirAll(in.opt.BinDir, 0o755); err != nil {
		step.Status = "failed"
		step.Detail = err.Error()
		rep.Steps = append(rep.Steps, step)
		return
	}
	out, err := in.opt.Runner(ctx, dir, "go", "build", "-o", outPath, pkg)
	if err != nil {
		step.Status = "failed"
		step.Detail = fmt.Sprintf("%v: %s", err, truncate(string(out), 240))
	} else {
		step.Status = "done"
		step.Detail = outPath
	}
	rep.Steps = append(rep.Steps, step)
}

// runtime 按 service.yaml spec.runtime 拉起容器（幂等：存在→start；缺席→run）。
func (in *Installer) runtime(ctx context.Context, rep *Report, dir string, mf ServiceManifest) {
	rt := mf.Spec.Runtime
	if !strings.EqualFold(strings.TrimSpace(rt.Kind), "docker") {
		rep.Steps = append(rep.Steps, Step{Kind: "runtime", Target: rt.Kind, Status: "skipped", Detail: "非 docker 运行时（本安装器只拉起 docker）"})
		return
	}
	name := strings.TrimSpace(rt.Container)
	if name == "" {
		name = lastSeg(mf.Spec.Repo)
	}
	step := Step{Kind: "runtime", Target: name, Status: "planned"}
	if !in.opt.Execute {
		step.Action = dockerRunCommand(name, rt)
		step.Detail = "干跑：未拉起容器"
		rep.Steps = append(rep.Steps, step)
		return
	}
	// 容器已在跑=幂等跳过；存在但停=start；缺席=run。
	if out, err := in.opt.Runner(ctx, "", "docker", "inspect", "-f", "{{.State.Running}}", name); err == nil {
		if strings.TrimSpace(string(out)) == "true" {
			step.Status = "skipped"
			step.Detail = "容器已在运行"
			rep.Steps = append(rep.Steps, step)
			in.health(ctx, rep, rt)
			return
		}
		if out, err := in.opt.Runner(ctx, "", "docker", "start", name); err != nil {
			step.Status = "failed"
			step.Detail = truncate(string(out), 240)
			rep.Steps = append(rep.Steps, step)
			return
		}
		step.Status = "done"
		step.Action = "docker start " + name
		rep.Steps = append(rep.Steps, step)
		in.health(ctx, rep, rt)
		return
	}
	args := dockerRunArgs(name, rt)
	step.Action = "docker " + strings.Join(args, " ")
	if out, err := in.opt.Runner(ctx, "", "docker", args...); err != nil {
		step.Status = "failed"
		step.Detail = fmt.Sprintf("%v: %s", err, truncate(string(out), 240))
		rep.Steps = append(rep.Steps, step)
		return
	}
	step.Status = "done"
	rep.Steps = append(rep.Steps, step)
	in.health(ctx, rep, rt)
}

// health 容器起来后等 /health 200（失败=显式 Step，不让「容器在跑」冒充「服务可用」）。
func (in *Installer) health(ctx context.Context, rep *Report, rt RuntimeSpec) {
	url := strings.TrimSpace(rt.Health.URL)
	if url == "" {
		return
	}
	step := Step{Kind: "health", Target: url, Action: "GET " + url, Status: "planned"}
	if !in.opt.Execute {
		step.Detail = "干跑：未探测"
		rep.Steps = append(rep.Steps, step)
		return
	}
	deadline := in.opt.Now().Add(in.opt.HealthWait)
	var last string
	for {
		if err := in.getHealth(ctx, url); err == nil {
			step.Status = "done"
			step.Detail = "200"
			rep.Steps = append(rep.Steps, step)
			return
		} else {
			last = err.Error()
		}
		if in.opt.Now().After(deadline) {
			step.Status = "failed"
			step.Detail = "超时未 200: " + truncate(last, 240)
			rep.Steps = append(rep.Steps, step)
			return
		}
		select {
		case <-ctx.Done():
			step.Status = "failed"
			step.Detail = ctx.Err().Error()
			rep.Steps = append(rep.Steps, step)
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (in *Installer) getHealth(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := in.opt.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// applyObjects 把 service.yaml spec.objects 列出的声明经 cored Apply 注册（唯一写路径）。
func (in *Installer) applyObjects(ctx context.Context, rep *Report, dir string, mf ServiceManifest) {
	for _, rel := range mf.Spec.Objects {
		path := filepath.Join(dir, rel)
		step := Step{Kind: "objects", Target: rel, Action: "POST " + in.opt.CoredURL + "/v1/apply", Status: "planned"}
		if !in.opt.Execute {
			step.Detail = "干跑：未 apply"
			rep.Steps = append(rep.Steps, step)
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			step.Status = "failed"
			step.Detail = err.Error()
			rep.Steps = append(rep.Steps, step)
			continue
		}
		key, err := parseObjectKey(raw)
		if err != nil {
			step.Status = "failed"
			step.Detail = "声明对象键不可解析: " + err.Error()
			rep.Steps = append(rep.Steps, step)
			continue
		}
		if err := in.apply(ctx, key, raw); err != nil {
			step.Status = "failed"
			step.Target = key.Kind + "/" + key.Scope + "/" + key.Name
			step.Detail = err.Error()
		} else {
			step.Status = "done"
			step.Target = key.Kind + "/" + key.Scope + "/" + key.Name
		}
		rep.Steps = append(rep.Steps, step)
	}
}

type objectKey struct{ Kind, Scope, Name string }

func (in *Installer) apply(ctx context.Context, key objectKey, raw []byte) error {
	if strings.TrimSpace(in.opt.CoredURL) == "" {
		return fmt.Errorf("cored 地址缺席（--cored / CORED_ADDR）")
	}
	body, _ := json.Marshal(map[string]any{
		"kind": key.Kind, "scope": key.Scope, "name": key.Name,
		"content": string(raw), "fieldManager": in.opt.FieldManager,
		"reasonRef": "connector-install:" + key.Name,
		"subject":   map[string]any{"user": in.opt.SubjectUser, "roles": []string{"role/global/admin"}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(in.opt.CoredURL, "/")+"/v1/apply", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := in.opt.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("apply HTTP %d: %s", resp.StatusCode, truncate(string(data), 300))
	}
	return nil
}

func dockerRunCommand(name string, rt RuntimeSpec) string {
	return "docker " + strings.Join(dockerRunArgs(name, rt), " ")
}

func dockerRunArgs(name string, rt RuntimeSpec) []string {
	args := []string{"run", "-d", "--name", name}
	if r := strings.TrimSpace(rt.Restart); r != "" {
		args = append(args, "--restart", r)
	}
	for _, p := range rt.Ports {
		args = append(args, "-p", p)
	}
	for _, v := range rt.Volumes {
		args = append(args, "-v", v)
	}
	for _, e := range rt.Env {
		args = append(args, "-e", e)
	}
	args = append(args, rt.Image)
	return args
}

// ServiceManifest service.yaml 安装清单投影（只取安装器消费的字段）。
type ServiceManifest struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Connector string   `yaml:"connector"`
		Repo      string   `yaml:"repo"`
		Ops       []string `yaml:"ops"`
		Build     struct {
			Package   string `yaml:"package"`
			Binary    string `yaml:"binary"`
			InstallTo string `yaml:"installTo"`
		} `yaml:"build"`
		Runtime RuntimeSpec `yaml:"runtime"`
		Objects []string    `yaml:"objects"`
	} `yaml:"spec"`
}

// RuntimeSpec 容器运行时声明（缺省 spec.runtime）。
type RuntimeSpec struct {
	Kind      string   `yaml:"kind"`
	Image     string   `yaml:"image"`
	Container string   `yaml:"container"`
	Restart   string   `yaml:"restart"`
	Ports     []string `yaml:"ports"`
	Volumes   []string `yaml:"volumes"`
	Env       []string `yaml:"env"`
	Health    struct {
		URL        string `yaml:"url"`
		TimeoutSec int    `yaml:"timeoutSec"`
	} `yaml:"health"`
}

// ReadServiceManifest 读 service.yaml（文件缺席=显式错误，不拿空清单冒充）。
func ReadServiceManifest(path string) (ServiceManifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ServiceManifest{}, fmt.Errorf("读 %s 失败: %w", path, err)
	}
	var mf ServiceManifest
	if err := yaml.Unmarshal(raw, &mf); err != nil {
		return ServiceManifest{}, fmt.Errorf("%s 不是合法 YAML: %w", path, err)
	}
	if strings.TrimSpace(mf.Spec.Repo) == "" && strings.TrimSpace(mf.Spec.Runtime.Image) == "" {
		return ServiceManifest{}, fmt.Errorf("%s 缺 spec.repo/spec.runtime.image（不是连接器安装清单）", path)
	}
	return mf, nil
}

// parseObjectKey 从声明原文取 (kind, scope, name)——纯 YAML 或 frontmatter 两形态。
func parseObjectKey(raw []byte) (objectKey, error) {
	text := string(raw)
	if strings.HasPrefix(strings.TrimLeft(text, " \t\r\n"), "---") {
		lines := strings.Split(text, "\n")
		start, end := -1, -1
		for i := range lines {
			if strings.TrimSpace(lines[i]) == "---" {
				if start < 0 {
					start = i
					continue
				}
				end = i
				break
			}
		}
		if start >= 0 && end > start {
			text = strings.Join(lines[start+1:end], "\n")
		}
	}
	var doc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name  string `yaml:"name"`
			Scope string `yaml:"scope"`
		} `yaml:"metadata"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return objectKey{}, err
	}
	if doc.Kind == "" || doc.Metadata.Name == "" {
		return objectKey{}, fmt.Errorf("kind/metadata.name 不全")
	}
	return objectKey{Kind: doc.Kind, Scope: doc.Metadata.Scope, Name: doc.Metadata.Name}, nil
}

// RequiresFromDoc 从含 requires 的 YAML 文档提取依赖（纯 YAML/frontmatter；缺=空）。
func RequiresFromDoc(raw []byte) []scheme.RequireDecl {
	text := string(raw)
	if strings.HasPrefix(strings.TrimLeft(text, " \t\r\n"), "---") {
		lines := strings.Split(text, "\n")
		start, end := -1, -1
		for i := range lines {
			if strings.TrimSpace(lines[i]) == "---" {
				if start < 0 {
					start = i
					continue
				}
				end = i
				break
			}
		}
		if start >= 0 && end > start {
			text = strings.Join(lines[start+1:end], "\n")
		}
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil
	}
	spec, _ := doc["spec"].(map[string]any)
	return scheme.RequiresOfSpec(spec)
}

// runCommand 缺省命令执行（捕获合并输出，失败有原因）。
func runCommand(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out, nil
}

func lastSeg(s string) string {
	s = strings.TrimRight(s, "/")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[i+1:]
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
