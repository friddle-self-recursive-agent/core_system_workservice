// market.go —— #416 component-install 执行面：market 条目→下载→落位→入库。
//
// 形态（requires）：
//
//	requires:
//	  - {type: component, from: market, key: connectops-codex}
//
// 全链四步（每步落 Step 回执，失败不静默——与 cli/connectOps 安装同口径）：
//  1. market-lookup：GET fio_market index.json（缺省 raw.githubusercontent 主分支），
//     按 key 查条目（name 精确匹配）；查无=显式 failed（不猜来源）。
//  2. download：git clone 条目 package（github.<owner>/<repo> 形态）到 CloneRoot；
//     查无本地仓=clone、已有=.git fetch+pull --ff-only（幂等，ensureClone 同面）。
//  3. 落位：
//     - scheme/声明对象：组件仓 service.yaml spec.objects 逐份经 cored POST /v1/apply
//     进 scheme 装配面（复用 connectOps install 的 applyObjects 形态）；
//     - CLI 依赖树：组件 scheme requires 里的 cli/auth 依赖树逐项安装——复用 #406
//     install-cli 形态（Installer.Run 递归），树形展开逐项回执（connectops-codex 的
//     codex→gotty→tmux 树是首个实弹样例）。
//  4. 入库：安装登记表（LedgerRecord：何时/装了什么/哪来的）追加写 JSONL
//     （缺省 ~/.dsh/install-ledger.jsonl）——幂等审计面，装配层 HasComponent 探活消费。
package install

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"gopkg.in/yaml.v3"
)

// DefaultMarketIndexURL fio_market 索引缺省地址（#416 验收锚）。
const DefaultMarketIndexURL = "https://raw.githubusercontent.com/friddle-self-recursive-agent/fio_market/main/index.json"

// MarketItem index.json 条目投影（index.schema.md 同形态；serves=#416 新增意图标签）。
type MarketItem struct {
	Name        string   `json:"name" yaml:"name"`
	Category    string   `json:"category" yaml:"category"`
	Type        string   `json:"type" yaml:"type"`
	Origin      string   `json:"origin" yaml:"origin"`
	Package     string   `json:"package" yaml:"package"`
	Version     string   `json:"version" yaml:"version"`
	Digest      string   `json:"digest" yaml:"digest"`
	Entry       string   `json:"entry" yaml:"entry"`
	Description string   `json:"description" yaml:"description"`
	SubmittedBy string   `json:"submittedBy" yaml:"submittedBy"`
	Serves      []string `json:"serves,omitempty" yaml:"serves,omitempty"` // 意图标签（安装器按意图定位的扩展面）
}

// MarketIndex index.json 全量投影。
type MarketIndex struct {
	SchemaVersion int          `json:"schemaVersion" yaml:"schemaVersion"`
	UpdatedAt     string       `json:"updatedAt" yaml:"updatedAt"`
	Items         []MarketItem `json:"items" yaml:"items"`
}

// FetchMarketIndex 拉 market 索引（http 注入面——测试可用本地 httptest）。
func FetchMarketIndex(ctx context.Context, indexURL string, client *http.Client) (*MarketIndex, error) {
	if strings.TrimSpace(indexURL) == "" {
		indexURL = DefaultMarketIndexURL
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, indexURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("market index 拉取失败（%s）: %w", indexURL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("market index HTTP %d（%s）", resp.StatusCode, indexURL)
	}
	var idx MarketIndex
	if err := yaml.Unmarshal(data, &idx); err != nil {
		return nil, fmt.Errorf("market index 不是合法 YAML/JSON: %w", err)
	}
	return &idx, nil
}

// LookupComponent 按 key 精确查条目（查无=显式 nil——不猜来源不前缀匹配）。
func LookupComponent(idx *MarketIndex, key string) *MarketItem {
	if idx == nil {
		return nil
	}
	for i := range idx.Items {
		if idx.Items[i].Name == strings.TrimSpace(key) {
			return &idx.Items[i]
		}
	}
	return nil
}

// OptionsComponent component-install 装配参数（零值可用；IndexURL 缺省=官方 raw 地址）。
type OptionsComponent struct {
	IndexURL   string       // market index.json 地址（缺省 DefaultMarketIndexURL）
	HTTP       *http.Client // 索引拉取 client（nil=15s 超时）
	LedgerPath string       // 安装登记表 JSONL 路径（缺省 ~/.dsh/install-ledger.jsonl）
	Now        func() time.Time
}

// marketInstallerOf 从通用 Installer 取 component 面（Options 复用 CloneRoot/Runner/Cored 等）。
func (in *Installer) componentOpts() OptionsComponent {
	return OptionsComponent{IndexURL: in.opt.IndexURL, HTTP: in.opt.HTTP, LedgerPath: in.opt.LedgerPath, Now: in.opt.Now}
}

// MarketLedgerRecord 安装登记表一行（何时/装了什么/哪来的——审计面）。#430 machine 维度：
// Provider/Machine 字段——remote 型安装/探活留痕时记下目标 machine Provider 名与端点
// （缺席=非 machine 维度安装，零翻转）。
type MarketLedgerRecord struct {
	At       string   `json:"at"`                 // RFC3339
	Key      string   `json:"key"`                // market 条目名
	Kind     string   `json:"kind"`               // component-install（执行面形态）
	Package  string   `json:"package"`            // 来源仓（github.<owner>/<repo>）
	Version  string   `json:"version"`            // 条目版本
	Digest   string   `json:"digest,omitempty"`   // 条目 digest（在账即存）
	Source   string   `json:"source"`             // market 索引地址
	Steps    []string `json:"steps"`              // 步回执词（kind:target:status 序列——回执可追溯）
	Provider string   `json:"provider,omitempty"` // #430：目标 machine Provider 名（machine 维度）
	Machine  string   `json:"machine,omitempty"`  // #430：machine 端点（ssh://…——对账探活面）
}

// LedgerAppend 追加一条登记表（路径缺省 ~/.dsh/install-ledger.jsonl；目录自动创建）。
func LedgerAppend(path string, rec MarketLedgerRecord) (string, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultLedgerPath()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return "", err
	}
	return path, nil
}

// DefaultLedgerPath 登记表缺省路径（~/.dsh/install-ledger.jsonl）。
func DefaultLedgerPath() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".dsh", "install-ledger.jsonl")
	}
	return "install-ledger.jsonl"
}

// LedgerContains 登记表在账判定（#416 HasComponent 探活的缺省实现——key+package 命中即在账）。
func LedgerContains(path, key string) bool {
	if strings.TrimSpace(path) == "" {
		path = DefaultLedgerPath()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		var rec MarketLedgerRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		if rec.Key == strings.TrimSpace(key) {
			return true
		}
	}
	return false
}

// installComponent #416 component 型执行面：market-lookup→download→落位→入库。
func (in *Installer) installComponent(ctx context.Context, rep *Report, r scheme.RequireDecl) {
	key := strings.TrimSpace(r.Key)
	if key == "" {
		rep.Steps = append(rep.Steps, Step{Kind: "market-lookup", Target: r.Name, Status: "failed",
			Detail: "type=component 缺 key（market index.json 条目名）"})
		return
	}
	co := in.componentOpts()
	indexURL := co.IndexURL
	if indexURL == "" {
		indexURL = DefaultMarketIndexURL
	}
	sourceLabel := indexURL

	// ① market-lookup
	lookup := Step{Kind: "market-lookup", Target: key, Action: "GET " + indexURL, Status: "planned"}
	if !in.opt.Execute {
		lookup.Status = "skipped"
		lookup.Detail = "干跑：未拉索引"
		rep.Steps = append(rep.Steps, lookup)
		return
	}
	item := in.opt.MarketItem
	var err error
	if item == nil || item.Name != key {
		item, err = in.lookupMarket(ctx, indexURL, key)
	}
	if err != nil || item == nil {
		lookup.Status = "failed"
		if err != nil {
			lookup.Detail = err.Error()
		} else {
			lookup.Detail = "market index 无条目 " + key + "（查无对象不猜来源）"
		}
		rep.Steps = append(rep.Steps, lookup)
		return
	}
	lookup.Status = "done"
	lookup.Detail = item.Package + " " + item.Version
	rep.Steps = append(rep.Steps, lookup)

	// ② download（git clone；release tar 形态=条目 digest 在账后的后续扩展，现期 clone 为主通路）
	repo := scheme.NormalizeGithubRepo(item.Package)
	if repo == "" {
		rep.Steps = append(rep.Steps, Step{Kind: "clone", Target: item.Package, Status: "failed",
			Detail: "条目 package 不是 github.<owner>/<repo> 形态——下载无从落位"})
		return
	}
	dir := filepath.Join(in.opt.CloneRoot, lastSeg(repo))
	clone := Step{Kind: "clone", Target: repo, Action: fmt.Sprintf("git clone https://%s.git %s", repo, dir), Status: "planned"}
	out, err := in.ensureCloneHTTPS(ctx, dir, repo)
	if err != nil {
		clone.Status = "failed"
		clone.Detail = fmt.Sprintf("%v: %s", err, truncate(string(out), 240))
		rep.Steps = append(rep.Steps, clone)
		return
	}
	clone.Status = "done"
	clone.Detail = truncate(string(out), 240)
	rep.Steps = append(rep.Steps, clone)

	// ③a 落位：scheme/声明对象 → 装配面（cored apply——复用 connectOps install 形态）
	if mf, mfErr := ReadServiceManifest(filepath.Join(dir, "service.yaml")); mfErr == nil {
		if in.opt.MarketItem != nil {
			in.build(ctx, rep, dir, mf)
			if !in.opt.SkipRuntime {
				in.runtime(ctx, rep, dir, mf)
			}
		}
		in.applyObjects(ctx, rep, dir, mf)
	} else if in.opt.MarketItem != nil {
		var manifest ServiceManifest
		entries, _ := os.ReadDir(filepath.Join(dir, "objects"))
		for _, entry := range entries {
			if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".yaml") {
				manifest.Spec.Objects = append(manifest.Spec.Objects, filepath.Join("objects", entry.Name()))
			}
		}
		if len(manifest.Spec.Objects) == 0 {
			rep.Steps = append(rep.Steps, Step{Kind: "objects", Target: key, Status: "failed", Detail: "plugin has no installable object declarations"})
			return
		}
		in.applyObjects(ctx, rep, dir, manifest)
	} else {
		rep.Steps = append(rep.Steps, Step{Kind: "objects", Target: "service.yaml", Status: "skipped",
			Detail: "组件仓无 service.yaml（" + mfErr.Error() + "）——对象落位跳过"})
	}

	// ③b 落位：CLI 依赖树逐项安装（#406 install-cli 形态递归——codex→gotty→tmux 树逐项回执）
	if deps := RequiresFromDir(dir); len(deps) > 0 {
		rep.Steps = append(rep.Steps, Step{Kind: "requires-tree", Target: key,
			Action: fmt.Sprintf("依赖树 %d 项逐项安装（install-cli 同形态）", len(deps)), Status: "done",
			Detail: depsWord(deps)})
		depRep, err := in.Run(ctx, deps)
		if depRep != nil {
			rep.Steps = append(rep.Steps, depRep.Steps...)
			rep.Warnings = append(rep.Warnings, depRep.Warnings...)
		}
		if err != nil {
			rep.Steps = append(rep.Steps, Step{Kind: "requires-tree", Target: key, Status: "failed",
				Detail: "依赖树安装未全过：" + err.Error()})
		}
	}

	// ④ 入库（安装登记表：何时/装了什么/哪来的）
	now := co.Now
	if now == nil {
		now = time.Now
	}
	rec := MarketLedgerRecord{At: now().UTC().Format(time.RFC3339), Key: key,
		Kind: "component-install", Package: repo, Version: item.Version, Digest: item.Digest,
		Source: sourceLabel}
	for _, s := range rep.Steps {
		rec.Steps = append(rec.Steps, s.Kind+":"+s.Target+":"+s.Status)
	}
	path, err := LedgerAppend(co.LedgerPath, rec)
	if err != nil {
		rep.Steps = append(rep.Steps, Step{Kind: "ledger", Target: path, Status: "failed", Detail: err.Error()})
		return
	}
	rep.Steps = append(rep.Steps, Step{Kind: "ledger", Target: path, Status: "done",
		Detail: key + "@" + item.Version})
}

// lookupMarket 拉索引并精确查 key。
func (in *Installer) lookupMarket(ctx context.Context, indexURL, key string) (*MarketItem, error) {
	idx, err := FetchMarketIndex(ctx, indexURL, in.opt.HTTP)
	if err != nil {
		return nil, err
	}
	return LookupComponent(idx, key), nil
}

// ensureCloneHTTPS https 形态 clone（市场条目走 https 公库；ensureClone 的 ssh 形态保留给
// connectOps 私仓通路——两形态不混用）。
func (in *Installer) ensureCloneHTTPS(ctx context.Context, dir, repo string) ([]byte, error) {
	if st, err := os.Stat(filepath.Join(dir, ".git")); err == nil && st.IsDir() {
		if out, err := in.opt.Runner(ctx, dir, "git", "fetch", "--all", "--prune"); err != nil {
			return out, err
		}
		return in.opt.Runner(ctx, dir, "git", "pull", "--ff-only")
	}
	if err := os.MkdirAll(in.opt.CloneRoot, 0o755); err != nil {
		return nil, err
	}
	return in.opt.Runner(ctx, in.opt.CloneRoot, "git", "clone", "https://"+repo+".git", dir)
}

// RequiresFromDir 组件仓依赖树读取（scheme.yaml / service.yaml / scheme/*.yaml 的
// requires 段聚合——缺=空集零依赖）。
func RequiresFromDir(dir string) []scheme.RequireDecl {
	cands := []string{filepath.Join(dir, "scheme.yaml"), filepath.Join(dir, "service.yaml")}
	if ents, err := os.ReadDir(filepath.Join(dir, "scheme")); err == nil {
		for _, e := range ents {
			if !e.IsDir() && (strings.HasSuffix(e.Name(), ".yaml") || strings.HasSuffix(e.Name(), ".yml")) {
				cands = append(cands, filepath.Join(dir, "scheme", e.Name()))
			}
		}
	}
	var out []scheme.RequireDecl
	for _, p := range cands {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		out = append(out, RequiresFromDoc(raw)...)
	}
	return out
}

// depsWord 依赖树人读词（逐项 type name key——回执可读）。
func depsWord(rs []scheme.RequireDecl) string {
	parts := make([]string, 0, len(rs))
	for _, r := range rs {
		n := r.Name
		if r.Type == scheme.RequireTypeComponent {
			n = r.Key
		}
		parts = append(parts, string(r.Type)+":"+n)
	}
	return strings.Join(parts, " ")
}
