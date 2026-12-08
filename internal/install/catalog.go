// catalog.go —— ConnectOps 安装清单（官方 official + 第三方 third-party；issue #346）。
//
// 用户裁决（2026-12-08）：
//   - 第三方 connectops[ldap] 不在官方镜像中——默认打进我方镜像与安装面，不再依赖官方镜像清单；
//   - connectors 清单显式分 official / thirdParty 两段，每项标 source: official | third-party；
//   - ldap 默认 enabled=true，新装环境默认在册可用。
package install

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

//go:embed connectors.yaml
var defaultConnectorsManifestBytes []byte

// 连接器来源词形（issue #346 实现要点：official | third-party 闭集）。
const (
	SourceOfficial   = "official"
	SourceThirdParty = "third-party"
)

// ConnectorsManifest deploy/install 连接器清单（含 official 与 thirdParty 两段）。
type ConnectorsManifest struct {
	APIVersion string `yaml:"apiVersion" json:"apiVersion"`
	Kind       string `yaml:"kind" json:"kind"`
	Metadata   struct {
		Name string `yaml:"name" json:"name"`
	} `yaml:"metadata" json:"metadata"`
	Spec struct {
		Official   []ConnectorEntry `yaml:"official" json:"official"`
		ThirdParty []ConnectorEntry `yaml:"thirdParty" json:"thirdParty"`
	} `yaml:"spec" json:"spec"`
}

// ConnectorEntry 清单内单个连接器条目。
type ConnectorEntry struct {
	Name           string   `yaml:"name" json:"name"`
	Source         string   `yaml:"source" json:"source"` // official | third-party
	Enabled        bool     `yaml:"enabled" json:"enabled"`
	BundledInImage bool     `yaml:"bundledInImage,omitempty" json:"bundledInImage,omitempty"`
	Repo           string   `yaml:"repo,omitempty" json:"repo,omitempty"`
	Channel        string   `yaml:"channel,omitempty" json:"channel,omitempty"` // interface | cli | http
	Binary         string   `yaml:"binary,omitempty" json:"binary,omitempty"`
	BinaryPath     string   `yaml:"binaryPath,omitempty" json:"binaryPath,omitempty"`
	BuildPackage   string   `yaml:"buildPackage,omitempty" json:"buildPackage,omitempty"`
	Scope          string   `yaml:"scope,omitempty" json:"scope,omitempty"`
	Workservice    string   `yaml:"workservice,omitempty" json:"workservice,omitempty"`
	Provider       string   `yaml:"provider,omitempty" json:"provider,omitempty"`
	Ops            []string `yaml:"ops,omitempty" json:"ops,omitempty"`
	InstallMethod  string   `yaml:"installMethod,omitempty" json:"installMethod,omitempty"` // bundled | dual-path
	Description    string   `yaml:"description,omitempty" json:"description,omitempty"`
}

// InstalledVersion 同构产物目录中的 version.json（gh-release 与 clone-build 产出同一结构，下游无感）。
type InstalledVersion struct {
	Name        string `json:"name"`
	Repo        string `json:"repo,omitempty"`
	Source      string `json:"source,omitempty"` // official | third-party
	Binary      string `json:"binary"`
	BinaryPath  string `json:"binaryPath"`
	Version     string `json:"version"`
	SHA256      string `json:"sha256"`
	OS          string `json:"os,omitempty"`
	Arch        string `json:"arch,omitempty"`
	WhichPath   string `json:"whichPath"` // gh-release | clone-build | bundled-image
	InstalledAt string `json:"installedAt"`
}

// InstallTrace 一次 ConnectOps 安装的可审计留痕（which-path 词形与降级/失败因由）。
type InstallTrace struct {
	Connector      string `json:"connector"`
	Repo           string `json:"repo,omitempty"`
	Source         string `json:"source,omitempty"`         // official | third-party
	WhichPath      string `json:"whichPath"`                // gh-release | clone-build | bundled-image | failed
	FallbackReason string `json:"fallbackReason,omitempty"` // 降级至 clone-build 时的明确原因
	TaskWorkflow   string `json:"taskWorkflow,omitempty"`   // clone-build 走 develop default-task 时的 workflow 词形
	TaskRef        string `json:"taskRef,omitempty"`        // develop default-task 任务引用
	Version        string `json:"version,omitempty"`        // tag / commit 版本锚
	Checksum       string `json:"checksum,omitempty"`       // sha256:<hex>
	ChecksumOK     bool   `json:"checksumOk"`               // 校验是否通过
	ArtifactDir    string `json:"artifactDir,omitempty"`    // 同构产物根目录
	BinaryPath     string `json:"binaryPath,omitempty"`     // 可执行文件实际路径
	VersionFile    string `json:"versionFile,omitempty"`    // version.json 路径
	TraceFile      string `json:"traceFile,omitempty"`      // install-trace.json 路径
	ReleaseError   string `json:"releaseError,omitempty"`   // gh-release 路失败原因（两路均败时必显）
	BuildError     string `json:"buildError,omitempty"`     // clone-build 路失败原因（两路均败时必显）
	At             string `json:"at"`
}

// CatalogViewItem 控制台 / API 只读投影条目。
type CatalogViewItem struct {
	ConnectorEntry
	Registered     bool   `json:"registered"`
	Installed      bool   `json:"installed"`
	WhichPath      string `json:"whichPath,omitempty"`
	Version        string `json:"version,omitempty"`
	FallbackReason string `json:"fallbackReason,omitempty"`
	TaskWorkflow   string `json:"taskWorkflow,omitempty"`
	ArtifactDir    string `json:"artifactDir,omitempty"`
}

// DefaultConnectorsManifestBytes 返回内嵌默认连接器清单原文字节（副本）。
func DefaultConnectorsManifestBytes() []byte {
	return append([]byte(nil), defaultConnectorsManifestBytes...)
}

// DefaultConnectorsManifest 解析并校验内嵌默认连接器清单。
func DefaultConnectorsManifest() (ConnectorsManifest, error) {
	return ParseConnectorsManifest(defaultConnectorsManifestBytes)
}

// LoadConnectorsManifest 从文件路径读取并校验连接器清单（空路径=内嵌默认清单）。
func LoadConnectorsManifest(path string) (ConnectorsManifest, error) {
	if strings.TrimSpace(path) == "" {
		return DefaultConnectorsManifest()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ConnectorsManifest{}, fmt.Errorf("读连接器清单 %s 失败: %w", path, err)
	}
	return ParseConnectorsManifest(raw)
}

// ParseConnectorsManifest 解析并校验连接器清单 YAML。
func ParseConnectorsManifest(raw []byte) (ConnectorsManifest, error) {
	var m ConnectorsManifest
	if err := yaml.Unmarshal(raw, &m); err != nil {
		return ConnectorsManifest{}, fmt.Errorf("连接器清单不是合法 YAML: %w", err)
	}
	if err := ValidateConnectorsManifest(m); err != nil {
		return ConnectorsManifest{}, err
	}
	return m, nil
}

// ValidateConnectorsManifest 校验清单完整性与来源词形闭集（official | third-party）。
func ValidateConnectorsManifest(m ConnectorsManifest) error {
	if strings.TrimSpace(m.Kind) != "" && strings.TrimSpace(m.Kind) != "ConnectorsManifest" {
		return fmt.Errorf("连接器清单 kind=%q 非法（期望 ConnectorsManifest）", m.Kind)
	}
	if len(m.Spec.Official) == 0 && len(m.Spec.ThirdParty) == 0 {
		return fmt.Errorf("连接器清单为空（official 与 thirdParty 均缺席）")
	}
	seen := map[string]bool{}
	checkSection := func(section, wantSource string, entries []ConnectorEntry) error {
		for i, e := range entries {
			name := strings.TrimSpace(e.Name)
			if name == "" {
				return fmt.Errorf("%s[%d] 缺 name", section, i)
			}
			if seen[name] {
				return fmt.Errorf("连接器清单重复声明 %q", name)
			}
			seen[name] = true
			src := strings.TrimSpace(e.Source)
			if src != SourceOfficial && src != SourceThirdParty {
				return fmt.Errorf("%s[%d] (%s) source=%q 不在词集 [official|third-party]", section, i, name, e.Source)
			}
			if src != wantSource {
				return fmt.Errorf("%s[%d] (%s) source=%q 与所在段不符（期望 %s）", section, i, name, src, wantSource)
			}
			if repo := strings.TrimSpace(e.Repo); repo != "" && scheme.NormalizeGithubRepo(repo) == "" {
				return fmt.Errorf("%s[%d] (%s) repo=%q 不是 github.<owner>/<repo> 词形", section, i, name, repo)
			}
		}
		return nil
	}
	if err := checkSection("spec.official", SourceOfficial, m.Spec.Official); err != nil {
		return err
	}
	if err := checkSection("spec.thirdParty", SourceThirdParty, m.Spec.ThirdParty); err != nil {
		return err
	}
	return nil
}

// AllEntries 返回 official + thirdParty 合并后的有序列表。
func (m ConnectorsManifest) AllEntries() []ConnectorEntry {
	out := make([]ConnectorEntry, 0, len(m.Spec.Official)+len(m.Spec.ThirdParty))
	out = append(out, m.Spec.Official...)
	out = append(out, m.Spec.ThirdParty...)
	return out
}

// EnabledThirdParty 返回已启用的第三方连接器清单（例如 connectops-ldap）。
func (m ConnectorsManifest) EnabledThirdParty() []ConnectorEntry {
	var out []ConnectorEntry
	for _, e := range m.Spec.ThirdParty {
		if e.Enabled {
			out = append(out, e)
		}
	}
	return out
}

// EnabledAll 返回全部已启用连接器（official + thirdParty）。
func (m ConnectorsManifest) EnabledAll() []ConnectorEntry {
	var out []ConnectorEntry
	for _, e := range m.AllEntries() {
		if e.Enabled {
			out = append(out, e)
		}
	}
	return out
}

// FindByRepoOrName 按连接器名或归一 github 仓地址匹配条目。
func (m ConnectorsManifest) FindByRepoOrName(target string) (ConnectorEntry, bool) {
	t := strings.TrimSpace(target)
	if t == "" {
		return ConnectorEntry{}, false
	}
	normTarget := scheme.NormalizeGithubRepo(t)
	for _, e := range m.AllEntries() {
		if strings.EqualFold(strings.TrimSpace(e.Name), t) {
			return e, true
		}
		if normTarget != "" && e.Repo != "" && scheme.NormalizeGithubRepo(e.Repo) == normTarget {
			return e, true
		}
	}
	return ConnectorEntry{}, false
}

// ConnectorOpsObjectYAML 生成某条连接器的 ConnectorOps 声明对象 YAML（用于新装环境默认注册，如 connectops-ldap）。
func ConnectorOpsObjectYAML(e ConnectorEntry, resolvedBinary string) string {
	scope := strings.TrimSpace(e.Scope)
	if scope == "" {
		scope = "global"
	}
	ws := strings.TrimSpace(e.Workservice)
	if ws == "" {
		ws = e.Name
	}
	ch := strings.TrimSpace(e.Channel)
	if ch == "" {
		ch = "cli"
	}
	bin := strings.TrimSpace(resolvedBinary)
	if bin == "" {
		bin = strings.TrimSpace(e.BinaryPath)
	}
	if bin == "" && strings.TrimSpace(e.Binary) != "" {
		bin = "/usr/local/bin/" + strings.TrimSpace(e.Binary)
	}
	var b strings.Builder
	b.WriteString("apiVersion: core/v1\n")
	b.WriteString("kind: ConnectorOps\n")
	b.WriteString("metadata:\n")
	b.WriteString("  name: " + e.Name + "\n")
	b.WriteString("  scope: " + scope + "\n")
	b.WriteString("  labels:\n")
	b.WriteString("    source: " + e.Source + "\n")
	b.WriteString("spec:\n")
	b.WriteString("  workservice: " + ws + "\n")
	b.WriteString("  workflow: " + DevelopWorkflow + "\n")
	b.WriteString("  mode: " + ch + "\n")
	b.WriteString("  trustLevel: trusted\n")
	b.WriteString("  source: " + e.Source + "\n")
	if strings.TrimSpace(e.Provider) != "" {
		b.WriteString("  provider: " + strings.TrimSpace(e.Provider) + "\n")
	}
	if strings.TrimSpace(e.Repo) != "" {
		b.WriteString("  repo: " + strings.TrimSpace(e.Repo) + "\n")
	}
	if len(e.Ops) > 0 {
		b.WriteString("  ops: [" + strings.Join(e.Ops, ", ") + "]\n")
	}
	b.WriteString("  config:\n")
	b.WriteString("    mode: " + ch + "\n")
	if bin != "" {
		b.WriteString("    binary: " + bin + "\n")
	}
	return b.String()
}

// ReadInstalledArtifact 从同构产物目录读取 version.json 与 install-trace.json（缺席返回 nil，不报错）。
func ReadInstalledArtifact(artifactsDir, connectorName string) (*InstalledVersion, *InstallTrace) {
	if strings.TrimSpace(artifactsDir) == "" || strings.TrimSpace(connectorName) == "" {
		return nil, nil
	}
	dir := filepath.Join(artifactsDir, connectorName)
	var ver *InstalledVersion
	if raw, err := os.ReadFile(filepath.Join(dir, "version.json")); err == nil {
		var v InstalledVersion
		if json.Unmarshal(raw, &v) == nil && v.Binary != "" {
			ver = &v
		}
	}
	var tr *InstallTrace
	if raw, err := os.ReadFile(filepath.Join(dir, "install-trace.json")); err == nil {
		var t InstallTrace
		if json.Unmarshal(raw, &t) == nil && t.WhichPath != "" {
			tr = &t
		}
	}
	return ver, tr
}

// VerifyIsomorphicLayout 校验同构产物目录布局与版本/校验和一致性（gh-release 与 clone-build 同口径）。
func VerifyIsomorphicLayout(artifactsDir, connectorName string) (*InstalledVersion, *InstallTrace, error) {
	dir := filepath.Join(artifactsDir, connectorName)
	verPath := filepath.Join(dir, "version.json")
	tracePath := filepath.Join(dir, "install-trace.json")
	rawVer, err := os.ReadFile(verPath)
	if err != nil {
		return nil, nil, fmt.Errorf("缺版本文件 %s: %w", verPath, err)
	}
	var ver InstalledVersion
	if err := json.Unmarshal(rawVer, &ver); err != nil {
		return nil, nil, fmt.Errorf("version.json 不可解析: %w", err)
	}
	if strings.TrimSpace(ver.Binary) == "" || strings.TrimSpace(ver.Version) == "" || strings.TrimSpace(ver.WhichPath) == "" {
		return nil, nil, fmt.Errorf("version.json 必填字段缺席（binary/version/whichPath）")
	}
	binPath := filepath.Join(dir, "bin", ver.Binary)
	binBytes, err := os.ReadFile(binPath)
	if err != nil {
		return nil, nil, fmt.Errorf("缺二进制产物 %s: %w", binPath, err)
	}
	sum := sha256.Sum256(binBytes)
	gotHex := hex.EncodeToString(sum[:])
	if ver.SHA256 != "" && !strings.EqualFold(ver.SHA256, gotHex) {
		return nil, nil, fmt.Errorf("产物 sha256 漂移: version.json=%s 实际=%s", ver.SHA256, gotHex)
	}
	rawTr, err := os.ReadFile(tracePath)
	if err != nil {
		return nil, nil, fmt.Errorf("缺安装留痕 %s: %w", tracePath, err)
	}
	var tr InstallTrace
	if err := json.Unmarshal(rawTr, &tr); err != nil {
		return nil, nil, fmt.Errorf("install-trace.json 不可解析: %w", err)
	}
	if strings.TrimSpace(tr.WhichPath) == "" {
		return nil, nil, fmt.Errorf("install-trace.json 缺 whichPath")
	}
	return &ver, &tr, nil
}

// BuildCatalogView 生成可读清单视图（API/CLI/控制台共用单一投影）。
func BuildCatalogView(m ConnectorsManifest, artifactsDir string, isRuntimeRegistered func(string) bool, isObjectRegistered func(string) bool) map[string]any {
	buildList := func(entries []ConnectorEntry) []CatalogViewItem {
		items := make([]CatalogViewItem, 0, len(entries))
		for _, e := range entries {
			item := CatalogViewItem{ConnectorEntry: e}
			if isRuntimeRegistered != nil && isRuntimeRegistered(e.Name) {
				item.Registered = true
			}
			if !item.Registered && isObjectRegistered != nil && isObjectRegistered(e.Name) {
				item.Registered = true
			}
			ver, tr := ReadInstalledArtifact(artifactsDir, e.Name)
			if ver != nil {
				item.Installed = true
				item.Version = ver.Version
				item.WhichPath = ver.WhichPath
				item.ArtifactDir = filepath.Join(artifactsDir, e.Name)
			}
			if tr != nil {
				if item.WhichPath == "" {
					item.WhichPath = tr.WhichPath
				}
				if item.Version == "" {
					item.Version = tr.Version
				}
				item.FallbackReason = tr.FallbackReason
				item.TaskWorkflow = tr.TaskWorkflow
				if item.ArtifactDir == "" {
					item.ArtifactDir = tr.ArtifactDir
				}
			}
			// 若为随镜像内建/编译且尚未落外部 version.json，则探测可执行或运行期注册状态。
			if !item.Installed {
				if e.Channel == "interface" && item.Registered {
					item.Installed = true
					if item.WhichPath == "" {
						item.WhichPath = PathBundledImage
					}
				} else if e.BinaryPath != "" {
					if st, err := os.Stat(e.BinaryPath); err == nil && !st.IsDir() {
						item.Installed = true
						if item.WhichPath == "" && e.BundledInImage {
							item.WhichPath = PathBundledImage
						}
					}
				}
			}
			items = append(items, item)
		}
		return items
	}
	official := buildList(m.Spec.Official)
	thirdParty := buildList(m.Spec.ThirdParty)
	all := make([]CatalogViewItem, 0, len(official)+len(thirdParty))
	all = append(all, official...)
	all = append(all, thirdParty...)

	enabledCount, bundledCount := 0, 0
	for _, it := range all {
		if it.Enabled {
			enabledCount++
		}
		if it.BundledInImage {
			bundledCount++
		}
	}
	return map[string]any{
		"manifest":   m.Metadata.Name,
		"official":   official,
		"thirdParty": thirdParty,
		"items":      all,
		"summary": map[string]any{
			"total":          len(all),
			"official":       len(official),
			"thirdParty":     len(thirdParty),
			"enabled":        enabledCount,
			"bundledInImage": bundledCount,
		},
	}
}
