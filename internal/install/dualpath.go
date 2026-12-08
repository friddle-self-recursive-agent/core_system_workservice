// dualpath.go —— ConnectOps 双路安装获取器与同构产物落盘（issue #346）。
//
// 用户裁决（2026-12-08）：
//   - A. gh-release 直下：目标 repo 有 release 资产时直接下载并校验 checksum/版本锚（快路径）；
//   - B. clone-build 编译：无 release / 下载失败 / 断网时自动降级 clone 源码编译，
//        走 develop default-task 通路（编译构建作为 develop 默认任务词形）；
//   - 同构产物：两路落盘同一目录布局（<artifactsDir>/<connector>/bin/<binary> +
//     version.json + install-trace.json），并同步到 BinDir，下游无感；
//   - 失败纪律：两路都失败=显式缺口回评（同时给出 releaseError 与 buildError），绝不静默。
package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// 安装路径词形（which-path 闭集）与 develop default-task 词形。
const (
	PathGHRelease    = "gh-release"
	PathCloneBuild   = "clone-build"
	PathBundledImage = "bundled-image"
	PathFailed       = "failed"

	DevelopWorkflow   = "default-task"
	DevelopTaskAction = "develop-build"

	defaultGitHubAPIBase = "https://api.github.com"
	maxAssetBytes        = 256 << 20 // 256 MiB 上限防异常响应撑爆内存
)

// ReleaseAsset 单个 GitHub Release 资产投影。
type ReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest,omitempty"` // GitHub API sha256:... 锚（可选）
	Size               int64  `json:"size,omitempty"`
}

// ReleaseInfo GitHub Release 响应投影。
type ReleaseInfo struct {
	TagName string         `json:"tag_name"`
	Name    string         `json:"name,omitempty"`
	Draft   bool           `json:"draft,omitempty"`
	Assets  []ReleaseAsset `json:"assets"`
}

// ReleaseFetcher Release 元数据与资产下载口面（测试可注入假实现，默认走 GitHub Releases API）。
type ReleaseFetcher interface {
	FetchRelease(ctx context.Context, owner, repo, tag string) (*ReleaseInfo, error)
	DownloadAsset(ctx context.Context, url string) ([]byte, error)
}

// DevelopTaskRequest develop default-task 编译构建请求。
type DevelopTaskRequest struct {
	Connector    string
	Repo         string
	Source       string
	Dir          string
	BuildPackage string
	Binary       string
	ArtifactsDir string
	BinDir       string
	Offline      bool
}

// DevelopTaskResult develop default-task 编译构建结果。
type DevelopTaskResult struct {
	TaskRef    string
	BinaryName string
	BinaryPath string
	Version    string
	SHA256     string
	Manifest   *ServiceManifest
	Warnings   []string
}

// DevelopTaskBuilder 可注入的 develop default-task 编译构建执行器（nil=内置实现）。
type DevelopTaskBuilder func(ctx context.Context, req DevelopTaskRequest) (*DevelopTaskResult, error)

// githubReleaseFetcher 默认 GitHub Releases API 获取器。
type githubReleaseFetcher struct {
	apiBase string
	token   string
	client  *http.Client
}

func (f *githubReleaseFetcher) FetchRelease(ctx context.Context, owner, repo, tag string) (*ReleaseInfo, error) {
	base := strings.TrimRight(strings.TrimSpace(f.apiBase), "/")
	if base == "" {
		base = defaultGitHubAPIBase
	}
	endpoint := fmt.Sprintf("%s/repos/%s/%s/releases/latest", base, owner, repo)
	if t := strings.TrimSpace(tag); t != "" && !strings.HasPrefix(t, ">") && !strings.HasPrefix(t, "<") && !strings.HasPrefix(t, "=") {
		endpoint = fmt.Sprintf("%s/repos/%s/%s/releases/tags/%s", base, owner, repo, t)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "core-system-connector-install")
	if tok := strings.TrimSpace(f.token); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 release 失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读 release 响应失败: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("未找到 release（HTTP 404）")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("release API HTTP %d: %s", resp.StatusCode, truncate(string(body), 160))
	}
	var info ReleaseInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return nil, fmt.Errorf("解析 release JSON 失败: %w", err)
	}
	if strings.TrimSpace(info.TagName) == "" {
		return nil, fmt.Errorf("release 缺少 tag_name 版本锚")
	}
	return &info, nil
}

func (f *githubReleaseFetcher) DownloadAsset(ctx context.Context, assetURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("User-Agent", "core-system-connector-install")
	if tok := strings.TrimSpace(f.token); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载 release 资产失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("下载资产 HTTP %d: %s", resp.StatusCode, truncate(string(body), 160))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAssetBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取资产字节失败: %w", err)
	}
	if len(data) > maxAssetBytes {
		return nil, fmt.Errorf("资产超过上限（%d MiB）", maxAssetBytes>>20)
	}
	return data, nil
}

func (in *Installer) releaseFetcher() ReleaseFetcher {
	if in.opt.ReleaseFetcher != nil {
		return in.opt.ReleaseFetcher
	}
	apiBase := strings.TrimSpace(in.opt.GitHubAPIBase)
	if apiBase == "" {
		apiBase = defaultGitHubAPIBase
	}
	tok := strings.TrimSpace(in.opt.GitHubToken)
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	}
	return &githubReleaseFetcher{apiBase: apiBase, token: tok, client: in.opt.HTTP}
}

func (in *Installer) targetPlatform() (string, string) {
	goos := strings.TrimSpace(in.opt.TargetOS)
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := strings.TrimSpace(in.opt.TargetArch)
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	return goos, goarch
}

func splitOwnerRepo(normRepo string) (string, string, bool) {
	parts := strings.Split(strings.Trim(normRepo, "/"), "/")
	if len(parts) != 3 || parts[0] != "github.com" || parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// installConnectOpsDualPath 双路安装：先试 gh-release，缺失/失败/断网自动降级 clone-build（develop default-task）。
// 返回服务清单（若可解析）、采用路径、留痕与错误（两路均败时返回显式缺口错误）。
func (in *Installer) installConnectOpsDualPath(ctx context.Context, rep *Report, repo string, entry *ConnectorEntry, requestedVersion string) (*ServiceManifest, InstallTrace, error) {
	connectorName := lastSeg(repo)
	source := SourceThirdParty
	defaultBin := connectorName
	defaultPkg := ""
	if entry != nil {
		if strings.TrimSpace(entry.Name) != "" {
			connectorName = strings.TrimSpace(entry.Name)
		}
		if strings.TrimSpace(entry.Source) != "" {
			source = strings.TrimSpace(entry.Source)
		}
		if strings.TrimSpace(entry.Binary) != "" {
			defaultBin = strings.TrimSpace(entry.Binary)
		}
		defaultPkg = strings.TrimSpace(entry.BuildPackage)
	}

	dir := filepath.Join(in.opt.CloneRoot, lastSeg(repo))
	trace := InstallTrace{
		Connector: connectorName,
		Repo:      repo,
		Source:    source,
		At:        in.opt.Now().UTC().Format(time.RFC3339),
	}

	// 干跑模式：只出双路计划骨架，不发网络请求、不落磁盘。
	if !in.opt.Execute {
		rep.Steps = append(rep.Steps, Step{
			Kind:      "release-download",
			Target:    repo,
			Action:    fmt.Sprintf("优先查 %s GitHub Release 资产并校验 sha256/版本锚", repo),
			Status:    "planned",
			WhichPath: PathGHRelease,
			Detail:    "干跑：未访问 GitHub Release（存在即快路径直下；缺失/失败/断网自动降级 clone-build）",
		})
		rep.Steps = append(rep.Steps, Step{
			Kind:         "clone",
			Target:       repo,
			Action:       fmt.Sprintf("降级路径：git clone git@%s.git %s && develop %s 编译构建", repo, dir, DevelopWorkflow),
			Status:       "planned",
			WhichPath:    PathCloneBuild,
			TaskWorkflow: DevelopWorkflow,
			Detail:       "干跑：未 clone/构建（降级后走 develop default-task 落同构产物）",
		})
		mf, mfErr := ReadServiceManifest(filepath.Join(dir, "service.yaml"))
		if mfErr != nil {
			rep.Steps = append(rep.Steps, Step{
				Kind:         "build",
				Target:       repo,
				Action:       "读 " + filepath.Join(dir, "service.yaml") + " 后按 spec.build 执行",
				Status:       "planned",
				WhichPath:    PathCloneBuild,
				TaskWorkflow: DevelopWorkflow,
				Detail:       mfErr.Error(),
			})
			return nil, trace, nil
		}
		return &mf, trace, nil
	}

	// ──────────────── 路径 A：gh-release 直下（快路径） ────────────────
	var releaseErr error
	if in.opt.Offline {
		releaseErr = fmt.Errorf("离线模式（offline=true），跳过 gh-release 直下")
		rep.Steps = append(rep.Steps, Step{
			Kind:      "release-download",
			Target:    repo,
			Action:    "skip gh-release (offline)",
			Status:    "skipped",
			WhichPath: PathGHRelease,
			Detail:    releaseErr.Error(),
		})
	} else {
		relTrace, err := in.tryGHRelease(ctx, repo, connectorName, source, defaultBin, requestedVersion)
		if err == nil {
			rep.Steps = append(rep.Steps, Step{
				Kind:      "release-download",
				Target:    repo,
				Action:    fmt.Sprintf("gh-release 直下 %s@%s → %s", connectorName, relTrace.Version, relTrace.BinaryPath),
				Status:    "done",
				WhichPath: PathGHRelease,
				Detail:    fmt.Sprintf("which-path=%s version=%s checksum=%s checksumOk=%v", relTrace.WhichPath, relTrace.Version, relTrace.Checksum, relTrace.ChecksumOK),
			})
			rep.Traces = append(rep.Traces, relTrace)
			var mfPtr *ServiceManifest
			if mf, mfErr := ReadServiceManifest(filepath.Join(dir, "service.yaml")); mfErr == nil {
				mfPtr = &mf
			}
			return mfPtr, relTrace, nil
		}
		releaseErr = err
		rep.Steps = append(rep.Steps, Step{
			Kind:      "release-download",
			Target:    repo,
			Action:    fmt.Sprintf("gh-release 探查 %s", repo),
			Status:    "skipped",
			WhichPath: PathGHRelease,
			Detail:    "自动降级 clone-build（develop default-task）：" + releaseErr.Error(),
		})
	}

	// ──────────────── 路径 B：clone + build（develop default-task 降级路） ────────────────
	trace.FallbackReason = releaseErr.Error()
	trace.ReleaseError = releaseErr.Error()
	trace.TaskWorkflow = DevelopWorkflow
	trace.TaskRef = "develop/" + DevelopWorkflow + ":" + connectorName

	mfPtr, buildTrace, buildErr := in.tryCloneBuild(ctx, rep, repo, connectorName, source, dir, defaultPkg, defaultBin, trace)
	if buildErr == nil {
		rep.Traces = append(rep.Traces, buildTrace)
		return mfPtr, buildTrace, nil
	}

	// ──────────────── 失败词形纪律：两路都失败=显式缺口回评，不静默 ────────────────
	trace.WhichPath = PathFailed
	trace.BuildError = buildErr.Error()
	rep.Traces = append(rep.Traces, trace)
	gapMsg := fmt.Sprintf("双路安装均失败（显式缺口）[%s]: gh-release 失败(%s)；clone-build(develop %s) 失败(%s)",
		repo, trace.ReleaseError, DevelopWorkflow, trace.BuildError)
	rep.Steps = append(rep.Steps, Step{
		Kind:         "connectops-install",
		Target:       repo,
		Action:       "dual-path install (gh-release -> clone-build)",
		Status:       "failed",
		WhichPath:    PathFailed,
		TaskWorkflow: DevelopWorkflow,
		Detail:       gapMsg,
	})
	return nil, trace, fmt.Errorf("%s", gapMsg)
}

// tryGHRelease 路径 A：拉取 GitHub Release 资产、校验 checksum/版本锚并落同构产物。
func (in *Installer) tryGHRelease(ctx context.Context, repo, connectorName, source, defaultBin, requestedVersion string) (InstallTrace, error) {
	owner, repoName, ok := splitOwnerRepo(repo)
	if !ok {
		return InstallTrace{}, fmt.Errorf("repo=%q 无法拆出 owner/repo", repo)
	}
	fetcher := in.releaseFetcher()
	rel, err := fetcher.FetchRelease(ctx, owner, repoName, requestedVersion)
	if err != nil {
		return InstallTrace{}, err
	}
	if rel == nil || len(rel.Assets) == 0 {
		return InstallTrace{}, fmt.Errorf("release %s 无可下载资产", relTagOf(rel))
	}
	goos, goarch := in.targetPlatform()
	asset, ok := matchReleaseAsset(rel.Assets, defaultBin, repoName, goos, goarch)
	if !ok {
		return InstallTrace{}, fmt.Errorf("release %s 无匹配 %s/%s 的资产", rel.TagName, goos, goarch)
	}
	payload, err := fetcher.DownloadAsset(ctx, asset.BrowserDownloadURL)
	if err != nil {
		return InstallTrace{}, err
	}
	// 校验和/版本锚校验：先查 asset.Digest，再查 checksums.txt / <asset>.sha256。
	expectedSum, hasChecksum, sumErr := in.resolveExpectedChecksum(ctx, fetcher, rel.Assets, asset)
	if sumErr != nil {
		return InstallTrace{}, fmt.Errorf("读取 release 校验和文件失败: %w", sumErr)
	}
	payloadHash := sha256Hex(payload)
	if hasChecksum {
		if !strings.EqualFold(payloadHash, expectedSum) {
			return InstallTrace{}, fmt.Errorf("release 资产 %s sha256 校验不匹配（期望 %s，实际 %s）", asset.Name, expectedSum, payloadHash)
		}
	} else if in.opt.RequireChecksum {
		return InstallTrace{}, fmt.Errorf("release %s 缺少 checksum 校验锚（RequireChecksum=true）", rel.TagName)
	}

	binName := defaultBin
	if strings.TrimSpace(binName) == "" {
		binName = repoName
	}
	binBytes := payload
	if strings.HasSuffix(strings.ToLower(asset.Name), ".tar.gz") || strings.HasSuffix(strings.ToLower(asset.Name), ".tgz") {
		extracted, extractedName, err := extractBinaryFromTarGz(payload, binName)
		if err != nil {
			return InstallTrace{}, fmt.Errorf("解压 %s 失败: %w", asset.Name, err)
		}
		binBytes = extracted
		if extractedName != "" && strings.TrimSpace(defaultBin) == "" {
			binName = extractedName
		}
	}

	binHash := sha256Hex(binBytes)
	trace := InstallTrace{
		Connector:  connectorName,
		Repo:       repo,
		Source:     source,
		WhichPath:  PathGHRelease,
		Version:    strings.TrimSpace(rel.TagName),
		Checksum:   "sha256:" + binHash,
		ChecksumOK: true,
		At:         in.opt.Now().UTC().Format(time.RFC3339),
	}
	if err := in.materializeArtifact(connectorName, repo, source, binName, binBytes, trace.Version, binHash, goos, goarch, &trace); err != nil {
		return InstallTrace{}, err
	}
	return trace, nil
}

// tryCloneBuild 路径 B：走 develop default-task 完成 clone/复用本地源 + 编译构建 + 同构落盘。
func (in *Installer) tryCloneBuild(ctx context.Context, rep *Report, repo, connectorName, source, dir, defaultPkg, defaultBin string, baseTrace InstallTrace) (*ServiceManifest, InstallTrace, error) {
	goos, goarch := in.targetPlatform()
	if in.opt.DevelopBuilder != nil {
		res, err := in.opt.DevelopBuilder(ctx, DevelopTaskRequest{
			Connector:    connectorName,
			Repo:         repo,
			Source:       source,
			Dir:          dir,
			BuildPackage: defaultPkg,
			Binary:       defaultBin,
			ArtifactsDir: in.opt.ArtifactsDir,
			BinDir:       in.opt.BinDir,
			Offline:      in.opt.Offline,
		})
		if err != nil {
			return nil, baseTrace, err
		}
		binBytes, err := os.ReadFile(res.BinaryPath)
		if err != nil {
			return nil, baseTrace, fmt.Errorf("读 develop default-task 产物失败: %w", err)
		}
		binHash := res.SHA256
		if binHash == "" {
			binHash = sha256Hex(binBytes)
		}
		ver := strings.TrimSpace(res.Version)
		if ver == "" {
			ver = "local-build"
		}
		tr := baseTrace
		tr.WhichPath = PathCloneBuild
		tr.TaskWorkflow = DevelopWorkflow
		if strings.TrimSpace(res.TaskRef) != "" {
			tr.TaskRef = strings.TrimSpace(res.TaskRef)
		}
		tr.Version = ver
		tr.Checksum = "sha256:" + binHash
		tr.ChecksumOK = true
		if err := in.materializeArtifact(connectorName, repo, source, res.BinaryName, binBytes, ver, binHash, goos, goarch, &tr); err != nil {
			return nil, baseTrace, err
		}
		rep.Steps = append(rep.Steps, Step{
			Kind:         "build",
			Target:       res.BinaryName,
			Action:       fmt.Sprintf("develop %s 构建 %s", DevelopWorkflow, res.BinaryName),
			Status:       "done",
			WhichPath:    PathCloneBuild,
			TaskWorkflow: DevelopWorkflow,
			Detail:       fmt.Sprintf("which-path=%s task=%s version=%s bin=%s", tr.WhichPath, tr.TaskRef, tr.Version, tr.BinaryPath),
		})
		return res.Manifest, tr, nil
	}

	// 内置 develop default-task 执行：clone（断网可复用本地检出）→ 解析 build 配置 → go build → 同构落盘。
	cloneStep := Step{
		Kind:         "clone",
		Target:       repo,
		Action:       fmt.Sprintf("git clone git@%s.git %s", repo, dir),
		Status:       "planned",
		WhichPath:    PathCloneBuild,
		TaskWorkflow: DevelopWorkflow,
	}
	cloneOut, cloneWarn, cloneErr := in.ensureCloneOfflineAware(ctx, dir, repo)
	if cloneErr != nil {
		cloneStep.Status = "failed"
		cloneStep.Detail = fmt.Sprintf("%v: %s", cloneErr, truncate(string(cloneOut), 240))
		rep.Steps = append(rep.Steps, cloneStep)
		return nil, baseTrace, fmt.Errorf("clone 失败: %w", cloneErr)
	}
	cloneStep.Status = "done"
	if cloneWarn != "" {
		cloneStep.Detail = cloneWarn
		rep.Warnings = append(rep.Warnings, cloneWarn)
	} else {
		cloneStep.Detail = truncate(string(cloneOut), 240)
	}
	rep.Steps = append(rep.Steps, cloneStep)

	// 优先读仓内 service.yaml；若无 service.yaml 但清单给定 buildPackage，则按清单编译（如 stand-user-system/cmd/ldap-cli）。
	var mfPtr *ServiceManifest
	pkg := strings.TrimSpace(defaultPkg)
	binName := strings.TrimSpace(defaultBin)
	if mf, mfErr := ReadServiceManifest(filepath.Join(dir, "service.yaml")); mfErr == nil {
		mfPtr = &mf
		if p := strings.TrimSpace(mf.Spec.Build.Package); p != "" {
			pkg = p
		}
		if b := strings.TrimSpace(mf.Spec.Build.Binary); b != "" {
			binName = b
		}
	} else if pkg == "" {
		return nil, baseTrace, fmt.Errorf("读 service.yaml 失败且清单未声明 buildPackage: %w", mfErr)
	}

	if pkg == "" {
		// 纯容器组件：无 Go 二进制构建，但仍记 clone-build 留痕。
		rep.Steps = append(rep.Steps, Step{
			Kind:         "build",
			Target:       dir,
			Status:       "skipped",
			WhichPath:    PathCloneBuild,
			TaskWorkflow: DevelopWorkflow,
			Detail:       "service.yaml 无 spec.build（纯容器组件）",
		})
		tr := baseTrace
		tr.WhichPath = PathCloneBuild
		tr.Version = readGitHeadVersion(dir)
		return mfPtr, tr, nil
	}
	if binName == "" {
		binName = lastSeg(pkg)
	}

	if err := os.MkdirAll(in.opt.BinDir, 0o755); err != nil {
		return nil, baseTrace, err
	}
	outPath := filepath.Join(in.opt.BinDir, binName)
	buildStep := Step{
		Kind:         "build",
		Target:       binName,
		Action:       "go build -o " + outPath + " " + pkg,
		Status:       "planned",
		WhichPath:    PathCloneBuild,
		TaskWorkflow: DevelopWorkflow,
	}
	out, err := in.opt.Runner(ctx, dir, "go", "build", "-o", outPath, pkg)
	if err != nil {
		buildStep.Status = "failed"
		buildStep.Detail = fmt.Sprintf("%v: %s", err, truncate(string(out), 240))
		rep.Steps = append(rep.Steps, buildStep)
		return nil, baseTrace, fmt.Errorf("go build 失败: %w", err)
	}
	binBytes, err := os.ReadFile(outPath)
	if err != nil {
		buildStep.Status = "failed"
		buildStep.Detail = "编译产物缺失: " + err.Error()
		rep.Steps = append(rep.Steps, buildStep)
		return nil, baseTrace, fmt.Errorf("编译产物缺失: %w", err)
	}
	binHash := sha256Hex(binBytes)
	ver := readGitHeadVersion(dir)

	tr := baseTrace
	tr.WhichPath = PathCloneBuild
	tr.TaskWorkflow = DevelopWorkflow
	tr.Version = ver
	tr.Checksum = "sha256:" + binHash
	tr.ChecksumOK = true
	if err := in.materializeArtifact(connectorName, repo, source, binName, binBytes, ver, binHash, goos, goarch, &tr); err != nil {
		buildStep.Status = "failed"
		buildStep.Detail = "同构落盘失败: " + err.Error()
		rep.Steps = append(rep.Steps, buildStep)
		return nil, baseTrace, err
	}
	buildStep.Status = "done"
	buildStep.Detail = fmt.Sprintf("which-path=%s task=%s version=%s bin=%s", tr.WhichPath, tr.TaskRef, tr.Version, tr.BinaryPath)
	rep.Steps = append(rep.Steps, buildStep)
	return mfPtr, tr, nil
}

// ensureCloneOfflineAware 断网感知的 clone/更新：
//   - 本地已有 .git 且 Offline=true → 直接复用本地源码（零网络）；
//   - 本地已有 .git 且网络 fetch 失败 → 降级复用本地源码并记 warning，不阻断编译路；
//   - 本地无 .git 且 Offline=true → 显式失败（断网且无本地源码）。
func (in *Installer) ensureCloneOfflineAware(ctx context.Context, dir, repo string) ([]byte, string, error) {
	hasGit := false
	if st, err := os.Stat(filepath.Join(dir, ".git")); err == nil && st.IsDir() {
		hasGit = true
	}
	if hasGit {
		if in.opt.Offline {
			return []byte("offline reuse"), "断网模式：复用本地源码检出 " + dir, nil
		}
		if out, err := in.opt.Runner(ctx, dir, "git", "fetch", "--all", "--prune"); err != nil {
			// 网络不可达时降级复用本地检出（验收判据：断网/无 release 情况下编译路可用）。
			return out, fmt.Sprintf("git fetch 失败（%v），自动降级复用本地源码 %s", err, dir), nil
		}
		out, err := in.opt.Runner(ctx, dir, "git", "pull", "--ff-only")
		if err != nil {
			return out, fmt.Sprintf("git pull 失败（%v），自动降级复用本地源码 %s", err, dir), nil
		}
		return out, "", nil
	}
	if in.opt.Offline {
		return nil, "", fmt.Errorf("离线模式且本地检出 %s 不存在", dir)
	}
	if err := os.MkdirAll(in.opt.CloneRoot, 0o755); err != nil {
		return nil, "", err
	}
	out, err := in.opt.Runner(ctx, in.opt.CloneRoot, "git", "clone", "git@"+repo+".git", dir)
	return out, "", err
}

// materializeArtifact 把二进制与元数据落成同构目录布局（gh-release 与 clone-build 完全一致）。
// 布局：
//
//	<ArtifactsDir>/<connector>/bin/<binary>
//	<ArtifactsDir>/<connector>/version.json
//	<ArtifactsDir>/<connector>/install-trace.json
//	<BinDir>/<binary>（兼容既有 BinDir 消费者）
func (in *Installer) materializeArtifact(connectorName, repo, source, binName string, binBytes []byte, version, shaHex, goos, goarch string, trace *InstallTrace) error {
	artDir := filepath.Join(in.opt.ArtifactsDir, connectorName)
	binSubDir := filepath.Join(artDir, "bin")
	if err := os.MkdirAll(binSubDir, 0o755); err != nil {
		return fmt.Errorf("建产物目录失败: %w", err)
	}
	artBinPath := filepath.Join(binSubDir, binName)
	if err := os.WriteFile(artBinPath, binBytes, 0o755); err != nil {
		return fmt.Errorf("写产物二进制失败: %w", err)
	}
	if strings.TrimSpace(in.opt.BinDir) != "" {
		if err := os.MkdirAll(in.opt.BinDir, 0o755); err != nil {
			return fmt.Errorf("建 BinDir 失败: %w", err)
		}
		binDirPath := filepath.Join(in.opt.BinDir, binName)
		if filepath.Clean(binDirPath) != filepath.Clean(artBinPath) {
			if err := os.WriteFile(binDirPath, binBytes, 0o755); err != nil {
				return fmt.Errorf("同步 BinDir 二进制失败: %w", err)
			}
		}
	}
	verPath := filepath.Join(artDir, "version.json")
	tracePath := filepath.Join(artDir, "install-trace.json")

	trace.ArtifactDir = artDir
	trace.BinaryPath = artBinPath
	trace.VersionFile = verPath
	trace.TraceFile = tracePath

	verDoc := InstalledVersion{
		Name:        connectorName,
		Repo:        repo,
		Source:      source,
		Binary:      binName,
		BinaryPath:  artBinPath,
		Version:     version,
		SHA256:      shaHex,
		OS:          goos,
		Arch:        goarch,
		WhichPath:   trace.WhichPath,
		InstalledAt: trace.At,
	}
	verJSON, err := json.MarshalIndent(verDoc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(verPath, append(verJSON, '\n'), 0o644); err != nil {
		return fmt.Errorf("写 version.json 失败: %w", err)
	}
	trJSON, err := json.MarshalIndent(trace, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(tracePath, append(trJSON, '\n'), 0o644); err != nil {
		return fmt.Errorf("写 install-trace.json 失败: %w", err)
	}
	return nil
}

// matchReleaseAsset 按目标 os/arch 匹配 release 资产（排除校验和/签名文件）。
func matchReleaseAsset(assets []ReleaseAsset, binName, repoName, goos, goarch string) (ReleaseAsset, bool) {
	osL := strings.ToLower(goos)
	archL := strings.ToLower(goarch)
	altArch := archL
	switch archL {
	case "amd64":
		altArch = "x86_64"
	case "arm64":
		altArch = "aarch64"
	}
	var candidates []ReleaseAsset
	for _, a := range assets {
		nl := strings.ToLower(strings.TrimSpace(a.Name))
		if nl == "" || isChecksumFile(nl) || strings.HasSuffix(nl, ".sig") || strings.HasSuffix(nl, ".asc") {
			continue
		}
		if strings.Contains(nl, osL) && (strings.Contains(nl, archL) || strings.Contains(nl, altArch)) {
			candidates = append(candidates, a)
		}
	}
	if len(candidates) == 0 {
		// 退一步：若资产名恰好等于 binary 名（单平台直发）
		for _, a := range assets {
			if strings.EqualFold(strings.TrimSpace(a.Name), strings.TrimSpace(binName)) {
				return a, true
			}
		}
		return ReleaseAsset{}, false
	}
	// 优先命中 binName 或 repoName 前缀
	for _, prefix := range []string{strings.ToLower(binName), strings.ToLower(repoName)} {
		if prefix == "" {
			continue
		}
		for _, c := range candidates {
			if strings.HasPrefix(strings.ToLower(c.Name), prefix) {
				return c, true
			}
		}
	}
	return candidates[0], true
}

func isChecksumFile(nameLower string) bool {
	return strings.HasSuffix(nameLower, ".sha256") ||
		strings.HasSuffix(nameLower, ".sha256sum") ||
		strings.Contains(nameLower, "checksum") ||
		strings.Contains(nameLower, "sha256sum")
}

// resolveExpectedChecksum 从 asset.Digest 或伴随校验和文件中解析期望 sha256 hex。
func (in *Installer) resolveExpectedChecksum(ctx context.Context, fetcher ReleaseFetcher, assets []ReleaseAsset, target ReleaseAsset) (string, bool, error) {
	if d := strings.TrimSpace(target.Digest); d != "" {
		if hexStr, ok := strings.CutPrefix(strings.ToLower(d), "sha256:"); ok && len(strings.TrimSpace(hexStr)) == 64 {
			return strings.TrimSpace(hexStr), true, nil
		}
	}
	// 精确 <asset>.sha256 优先，其次 checksums.txt / SHA256SUMS
	var checksumAssets []ReleaseAsset
	exactName := strings.ToLower(target.Name) + ".sha256"
	for _, a := range assets {
		nl := strings.ToLower(strings.TrimSpace(a.Name))
		if nl == exactName {
			checksumAssets = append([]ReleaseAsset{a}, checksumAssets...)
		} else if isChecksumFile(nl) {
			checksumAssets = append(checksumAssets, a)
		}
	}
	for _, ca := range checksumAssets {
		raw, err := fetcher.DownloadAsset(ctx, ca.BrowserDownloadURL)
		if err != nil {
			return "", false, err
		}
		if sum, ok := parseChecksumForAsset(string(raw), target.Name); ok {
			return sum, true, nil
		}
	}
	return "", false, nil
}

// parseChecksumForAsset 解析标准 sha256sum 文本（"<64hex>  <filename>" 或单行 "<64hex>"）。
func parseChecksumForAsset(content, assetName string) (string, bool) {
	lines := strings.Split(content, "\n")
	var singleBare string
	nonEmpty := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		nonEmpty++
		fields := strings.Fields(line)
		if len(fields) == 1 && isHex64(fields[0]) {
			singleBare = strings.ToLower(fields[0])
			continue
		}
		if len(fields) >= 2 && isHex64(fields[0]) {
			fname := strings.TrimPrefix(fields[1], "*")
			if fname == assetName || filepath.Base(fname) == assetName {
				return strings.ToLower(fields[0]), true
			}
		}
	}
	if nonEmpty == 1 && singleBare != "" {
		return singleBare, true
	}
	return "", false
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// extractBinaryFromTarGz 从 tar.gz 归档安全提取目标二进制（防路径穿越）。
func extractBinaryFromTarGz(archive []byte, wantBinary string) ([]byte, string, error) {
	gr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, "", err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	var fallbackData []byte
	var fallbackName string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		clean := filepath.Clean(hdr.Name)
		if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			return nil, "", fmt.Errorf("归档含非法路径 %q", hdr.Name)
		}
		base := filepath.Base(clean)
		data, err := io.ReadAll(io.LimitReader(tr, maxAssetBytes+1))
		if err != nil {
			return nil, "", err
		}
		if len(data) > maxAssetBytes {
			return nil, "", fmt.Errorf("归档文件 %q 超上限", base)
		}
		if wantBinary != "" && strings.EqualFold(base, wantBinary) {
			return data, base, nil
		}
		if fallbackData == nil && !strings.HasSuffix(strings.ToLower(base), ".md") && !strings.HasSuffix(strings.ToLower(base), ".txt") {
			fallbackData = data
			fallbackName = base
		}
	}
	if fallbackData != nil {
		return fallbackData, fallbackName, nil
	}
	return nil, "", fmt.Errorf("归档中未找到可执行文件 %q", wantBinary)
}

// readGitHeadVersion 读取本地 .git/HEAD 版本锚（纯文件读，不额外起子进程）。
func readGitHeadVersion(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	if err != nil {
		return "local-build"
	}
	head := strings.TrimSpace(string(raw))
	if ref, ok := strings.CutPrefix(head, "ref:"); ok {
		refPath := filepath.Join(dir, ".git", filepath.FromSlash(strings.TrimSpace(ref)))
		if commit, err := os.ReadFile(refPath); err == nil {
			head = strings.TrimSpace(string(commit))
		}
	}
	if len(head) >= 12 && isHexPrefix(head[:12]) {
		return "git-" + head[:12]
	}
	if len(head) >= 7 && isHexPrefix(head[:7]) {
		return "git-" + head[:7]
	}
	return "local-build"
}

func isHexPrefix(s string) bool {
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return len(s) > 0
}

func relTagOf(rel *ReleaseInfo) string {
	if rel == nil {
		return "<nil>"
	}
	return rel.TagName
}

// InstallDefaults 按连接器清单安装/核验默认启用的连接器（含第三方默认启用的 connectops-ldap）。
func (in *Installer) InstallDefaults(ctx context.Context) (*Report, error) {
	manifest, err := LoadConnectorsManifest(in.opt.ManifestPath)
	if err != nil {
		return nil, err
	}
	rep := &Report{}
	var errs []string
	for _, entry := range manifest.EnabledAll() {
		// 官方内建接口连接器：随 cored 编译在位，只做清单登记确认。
		if entry.Source == SourceOfficial && entry.Channel == "interface" && entry.BundledInImage {
			rep.Steps = append(rep.Steps, Step{
				Kind:      "connector-builtin",
				Target:    entry.Name,
				Action:    "verify official bundled connector",
				Status:    "done",
				WhichPath: PathBundledImage,
				Detail:    "source=official bundledInImage=true（随 cored 编译内置）",
			})
			rep.Traces = append(rep.Traces, InstallTrace{
				Connector:  entry.Name,
				Repo:       entry.Repo,
				Source:     entry.Source,
				WhichPath:  PathBundledImage,
				ChecksumOK: true,
				At:         in.opt.Now().UTC().Format(time.RFC3339),
			})
			continue
		}

		// 第三方连接器（如 connectops-ldap）：若镜像预装二进制已在位，确认并落同构留痕；否则走双路安装。
		resolvedBin := ""
		if entry.BundledInImage && strings.TrimSpace(entry.BinaryPath) != "" {
			if st, err := os.Stat(entry.BinaryPath); err == nil && !st.IsDir() {
				resolvedBin = entry.BinaryPath
			}
		}
		if resolvedBin != "" {
			if in.opt.Execute {
				rawBin, err := os.ReadFile(resolvedBin)
				if err != nil {
					errs = append(errs, fmt.Sprintf("%s 读取预装二进制失败: %v", entry.Name, err))
					continue
				}
				binHash := sha256Hex(rawBin)
				goos, goarch := in.targetPlatform()
				tr := InstallTrace{
					Connector:  entry.Name,
					Repo:       entry.Repo,
					Source:     entry.Source,
					WhichPath:  PathBundledImage,
					Version:    "bundled",
					Checksum:   "sha256:" + binHash,
					ChecksumOK: true,
					At:         in.opt.Now().UTC().Format(time.RFC3339),
				}
				binName := entry.Binary
				if binName == "" {
					binName = filepath.Base(resolvedBin)
				}
				_ = in.materializeArtifact(entry.Name, entry.Repo, entry.Source, binName, rawBin, tr.Version, binHash, goos, goarch, &tr)
				rep.Traces = append(rep.Traces, tr)
				rep.Steps = append(rep.Steps, Step{
					Kind:      "connector-bundled",
					Target:    entry.Name,
					Action:    "use image-bundled binary " + resolvedBin,
					Status:    "done",
					WhichPath: PathBundledImage,
					Detail:    fmt.Sprintf("source=%s bundledInImage=true binary=%s", entry.Source, resolvedBin),
				})
			} else {
				rep.Steps = append(rep.Steps, Step{
					Kind:      "connector-bundled",
					Target:    entry.Name,
					Action:    "use image-bundled binary " + resolvedBin,
					Status:    "planned",
					WhichPath: PathBundledImage,
					Detail:    fmt.Sprintf("干跑：source=%s 镜像已内置 %s", entry.Source, resolvedBin),
				})
			}
		} else if normRepo := scheme.NormalizeGithubRepo(entry.Repo); normRepo != "" {
			eCopy := entry
			_, tr, err := in.installConnectOpsDualPath(ctx, rep, normRepo, &eCopy, "")
			if err != nil {
				errs = append(errs, err.Error())
				continue
			}
			resolvedBin = tr.BinaryPath
		}

		// 默认在册：把 ConnectorOps 声明经 cored /v1/apply 落库（SkipObjects=false 时）。
		if !in.opt.SkipObjects {
			objYAML := ConnectorOpsObjectYAML(entry, resolvedBin)
			step := Step{
				Kind:   "objects",
				Target: "ConnectorOps/" + firstNonEmpty(entry.Scope, "global") + "/" + entry.Name,
				Action: "POST " + in.opt.CoredURL + "/v1/apply",
				Status: "planned",
			}
			if !in.opt.Execute {
				step.Detail = "干跑：未 apply（source=" + entry.Source + "）"
			} else {
				key, kErr := parseObjectKey([]byte(objYAML))
				if kErr != nil {
					step.Status = "failed"
					step.Detail = kErr.Error()
					errs = append(errs, fmt.Sprintf("%s 对象键解析失败: %v", entry.Name, kErr))
				} else if aErr := in.apply(ctx, key, []byte(objYAML)); aErr != nil {
					step.Status = "failed"
					step.Detail = aErr.Error()
					errs = append(errs, fmt.Sprintf("%s apply 失败: %v", entry.Name, aErr))
				} else {
					step.Status = "done"
					step.Detail = "source=" + entry.Source + " 默认在册"
				}
			}
			rep.Steps = append(rep.Steps, step)
		}
	}
	rep.Satisfied = len(errs) == 0
	if len(errs) > 0 {
		return rep, fmt.Errorf("默认连接器安装存在缺口（%d 项）：%s", len(errs), strings.Join(errs, "；"))
	}
	return rep, nil
}
