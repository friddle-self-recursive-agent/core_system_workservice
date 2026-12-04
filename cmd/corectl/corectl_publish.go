// corectl_publish.go —— `corectl publish`：把非涉密、非运行时的文档与 GitHub 仓库对齐。
//
// 设计依据：core_design concepts/docs.md / rule/rule_doc.md R-DOC-11（D/R/A 分类——
// 导出/发布只取 declared 类）、R-DOC-7（git=导出/公开格式）、R-PUB（声明/运行时分离）。
// 本命令是发布通路，不写 cored 权威库、不走 apply：只读本地检出 + GitHub contents API
// （经 gh CLI，与 ghOps 的 http 通道同源 token），写后回读校验，确保仓库文档与本地一致。
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"gopkg.in/yaml.v3"
)

const publishDefaultBranch = "main"

type publishOptions struct {
	dir       string
	owner     string
	repo      string
	branch    string
	dryRun    bool
	strict    bool
	includeRt bool
}

type publishFile struct {
	path     string
	local    []byte
	remote   []byte
	sha      string
	decision string // unchanged | create | update | skip-secret | skip-runtime | skip-unsanitized | error
	reason   string // 跳过原因（脱敏闸命中摘要）
}

type publishResult struct {
	Repo               string        `json:"repo"`
	Branch             string        `json:"branch"`
	Scanned            int           `json:"scanned"`
	Unchanged          int           `json:"unchanged"`
	Created            int           `json:"created"`
	Updated            int           `json:"updated"`
	Skipped            int           `json:"skipped"`
	SkippedUnsanitized int           `json:"skippedUnsanitized"`
	Verified           int           `json:"verified"`
	Mismatch           []string      `json:"mismatch,omitempty"`
	Files              []publishFile `json:"files,omitempty"`
}

func (a *app) cmdPublish(args []string) int {
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	fs.SetOutput(a.err)
	var o publishOptions
	fs.StringVar(&o.dir, "dir", ".", "本地检出目录（缺省当前目录）")
	fs.StringVar(&o.owner, "owner", "", "GitHub org（缺省从 origin remote 推导；推导失败须显式指定，无硬编码默认——R-PUB 部署侧归属不入仓）")
	fs.StringVar(&o.repo, "repo", "", "GitHub 仓库名（缺省从 origin 推导）")
	fs.StringVar(&o.branch, "branch", publishDefaultBranch, "目标分支")
	fs.BoolVar(&o.dryRun, "dry-run", false, "只扫描对比，不写 GitHub")
	fs.BoolVar(&o.strict, "strict", false, "有差异即非零退出（CI 门）")
	fs.BoolVar(&o.includeRt, "include-runtime", false, "包含运行时文档（缺省排除 category=runtime/exportDefault=false）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	// owner 归属推导（无硬编码默认——T-PUB-02：owner 必须来自 origin remote 或显式 --owner；
	// 推导不出=明确报错退出，绝不回落任何内置默认值）。
	remoteOwner, remoteRepo, remoteErr := publishRepoFromRemote(o.dir)
	if o.repo == "" {
		if remoteErr != nil {
			fmt.Fprintf(a.err, "错误：%v（请用 --repo 显式指定）\n", remoteErr)
			return 2
		}
		o.repo = remoteRepo
	}
	if o.owner == "" {
		if remoteErr != nil || remoteOwner == "" {
			fmt.Fprintf(a.err, "错误：owner 无法从 origin remote 推导（%v），请用 --owner 显式指定\n", remoteErr)
			return 2
		}
		o.owner = remoteOwner
	}
	docs, err := publishCollect(o.dir, o.includeRt)
	if err != nil {
		fmt.Fprintf(a.err, "错误：%v\n", err)
		return 2
	}
	res := publishResult{Repo: o.owner + "/" + o.repo, Branch: o.branch, Scanned: len(docs)}
	base := fmt.Sprintf("repos/%s/%s/contents", o.owner, o.repo)
	for i := range docs {
		f := &docs[i]
		remote, sha, err := publishRemoteContent(base, f.path, o.branch)
		if err != nil {
			if !strings.Contains(err.Error(), "404") {
				fmt.Fprintf(a.err, "警告：%s 远端读取失败：%v（按新增处理）\n", f.path, err)
			}
		}
		f.remote, f.sha = remote, sha
		// 内容脱敏闸（R-PUB-1，T-PUB-02）：上传前扫描本地字节；命中即 skip-unsanitized
		// 并计数，不写远端（dry-run 同样打印 would-be 跳过——决策随结果 JSON 与 stderr 可见）。
		if f.decision == "" {
			if findings := repository.SanitizeContent(f.local); len(findings) > 0 {
				f.decision = "skip-unsanitized"
				f.reason = sanitizeReason(findings)
				res.SkippedUnsanitized++
				res.Skipped++
				repository.LogSanitizationFindings(f.path, findings)
				continue
			}
		}
		switch {
		case f.decision != "":
			res.Skipped++
		case remote != nil && bytes.Equal(remote, f.local):
			f.decision, res.Unchanged = "unchanged", res.Unchanged+1
		case remote == nil:
			f.decision, res.Created = "create", res.Created+1
		default:
			f.decision, res.Updated = "update", res.Updated+1
		}
		if o.dryRun || (f.decision != "create" && f.decision != "update") {
			continue
		}
		if err := publishWrite(base, f, o.branch); err != nil {
			f.decision = "error"
			res.Mismatch = append(res.Mismatch, f.path+": "+err.Error())
			fmt.Fprintf(a.err, "错误：写 %s 失败：%v\n", f.path, err)
		}
	}
	// 写后回读校验（dry-run 只对比，不标 verified）。
	if !o.dryRun {
		for i := range docs {
			f := &docs[i]
			if f.decision == "skip-secret" || f.decision == "skip-runtime" || f.decision == "skip-unsanitized" || f.decision == "error" {
				continue
			}
			remote, _, err := publishRemoteContent(base, f.path, o.branch)
			if err != nil {
				res.Mismatch = append(res.Mismatch, f.path+": 回读失败 "+err.Error())
				continue
			}
			if !bytes.Equal(remote, f.local) {
				res.Mismatch = append(res.Mismatch, f.path+": 回读内容不一致")
				continue
			}
			res.Verified++
		}
	}
	res.Files = docs
	raw, _ := json.MarshalIndent(res, "", "  ")
	fmt.Fprintln(a.out, string(raw))
	if len(res.Mismatch) > 0 || (o.strict && (res.Created > 0 || res.Updated > 0)) {
		return 1
	}
	return 0
}

// publishRepoFromRemote 从 origin URL 解析 owner/repo（https 与 ssh 两种形态）。
func publishRepoFromRemote(dir string) (string, string, error) {
	cmd := exec.Command("git", "remote", "get-url", "origin")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", "", fmt.Errorf("读 origin 失败：%w", err)
	}
	s := strings.TrimSpace(string(out))
	re := regexp.MustCompile(`(?:github\.com[/:])?([^/:]+)/([^/]+?)(?:\.git)?$`)
	m := re.FindStringSubmatch(s)
	if len(m) != 3 {
		return "", "", fmt.Errorf("无法从 origin 解析 owner/repo：%s", s)
	}
	return m[1], m[2], nil
}

// publishCollect 扫描检出目录中的文档：md + 侧车 + 注册表/系统声明 yaml；排除 git/构建/临时
// 与涉密文件；运行时 docType（scheme 声明 category=runtime / exportDefault=false）缺省排除。
func publishCollect(dir string, includeRuntime bool) ([]publishFile, error) {
	runtimeTypes := map[string]bool{}
	if !includeRuntime {
		if b, err := os.ReadFile(filepath.Join(dir, "core", "scheme.yaml")); err == nil {
			runtimeTypes = publishRuntimeDocTypes(string(b))
		}
	}
	var out []publishFile
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "tmp", ".playwright-mcp", "shots", "worktrees":
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !publishDocPath(rel) {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !includeRuntime && publishIsRuntimeDoc(string(b), runtimeTypes) {
			out = append(out, publishFile{path: rel, decision: "skip-runtime"})
			return nil
		}
		out = append(out, publishFile{path: rel, local: b})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

var publishSecretNames = regexp.MustCompile(`(?i)(friddle_decision|secret|credential|\.env|token|password)`)

func publishDocPath(rel string) bool {
	if strings.HasPrefix(rel, ".") && !strings.HasSuffix(rel, ".md") {
		return false
	}
	if publishSecretNames.MatchString(rel) {
		return false
	}
	switch filepath.Ext(rel) {
	case ".md", ".yaml", ".yml":
	case ".metadatainfo":
		if !strings.HasSuffix(rel, ".md.metadatainfo") {
			return false
		}
	default:
		return false
	}
	// T-PUB-02：core/scheme.yaml 是运行态实例配置，公开仓只发脱敏模板
	// （core/scheme-template*.yaml / 任意 scheme-template 命名放行）——默认排除。
	if rel == "core/scheme.yaml" {
		return false
	}
	if strings.Contains(filepath.Base(rel), "scheme-template") {
		return true
	}
	// deploy/ 目录（含路径中段 /deploy/）= 部署侧运行态物化，yaml 一律不入公开面。
	if (filepath.Ext(rel) == ".yaml" || filepath.Ext(rel) == ".yml") &&
		(strings.HasPrefix(rel, "deploy/") || strings.Contains(rel, "/deploy/")) {
		return false
	}
	return true
}

// sanitizeReason 脱敏命中摘要（决策行 reason 字段）。
func sanitizeReason(findings []repository.SanitizationFinding) string {
	parts := make([]string, 0, len(findings))
	for _, f := range findings {
		parts = append(parts, f.Rule)
	}
	return "脱敏闸命中：" + strings.Join(parts, ",")
}

// publishRuntimeDocTypes 从 scheme.yaml 的 docTypes 段提取运行时类型名（声明面唯一真相源；
// T-PUB-02：正规 YAML 解析走 docTypes 条目——category=runtime 或 exportDefault=false，
// 替代旧行级正则的脆弱匹配）。
func publishRuntimeDocTypes(scheme string) map[string]bool {
	out := map[string]bool{}
	var doc struct {
		Spec struct {
			DocTypes []struct {
				Name          string `yaml:"name"`
				Category      string `yaml:"category"`
				ExportDefault *bool  `yaml:"exportDefault"`
			} `yaml:"docTypes"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(scheme), &doc); err != nil {
		return out // 解析失败=空集（宽松放行，不阻断发布面——scheme 形状由 scheme 准入闸把关）
	}
	for _, dt := range doc.Spec.DocTypes {
		if dt.Category == "runtime" || (dt.ExportDefault != nil && !*dt.ExportDefault) {
			out[dt.Name] = true
		}
	}
	return out
}

func publishIsRuntimeDoc(content string, runtimeTypes map[string]bool) bool {
	if len(runtimeTypes) == 0 {
		return false
	}
	head := content
	if i := strings.Index(head, "---"); i == 0 {
		if j := strings.Index(head[4:], "---"); j >= 0 {
			head = head[4 : 4+j]
		}
	}
	if len(head) > 4096 {
		head = head[:4096]
	}
	for _, line := range strings.Split(head, "\n") {
		m := regexp.MustCompile(`(?:docType|kind):\s*([A-Za-z0-9_-]+)`).FindStringSubmatch(line)
		if len(m) == 2 && runtimeTypes[m[1]] {
			return true
		}
	}
	return false
}

// publishRemoteContent 读远端文件内容（gh api contents；404=新增）。
func publishRemoteContent(base, path, branch string) ([]byte, string, error) {
	u := base + "/" + path + "?ref=" + branch
	out, err := exec.Command("gh", "api", "-e", u).CombinedOutput()
	if err != nil {
		return nil, "", fmt.Errorf("gh api GET %s: %w (%s)", path, err, strings.TrimSpace(string(out)))
	}
	var obj struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
		SHA      string `json:"sha"`
	}
	if err := json.Unmarshal(out, &obj); err != nil {
		return nil, "", err
	}
	if obj.Encoding != "base64" {
		return nil, "", fmt.Errorf("不支持的编码 %s", obj.Encoding)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(obj.Content, "\n", ""))
	if err != nil {
		return nil, "", err
	}
	return decoded, obj.SHA, nil
}

// publishWrite 创建/更新远端文件（contents API，分支显式；幂等=内容相同跳过由调用方判定）。
func publishWrite(base string, f *publishFile, branch string) error {
	body := map[string]any{
		"message": "docs publish: " + f.path,
		"content": base64.StdEncoding.EncodeToString(f.local),
		"branch":  branch,
	}
	if f.sha != "" {
		body["sha"] = f.sha
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	cmd := exec.Command("gh", "api", "-X", "PUT", base+"/"+f.path, "--input", "-")
	cmd.Stdin = bytes.NewReader(b)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("gh api PUT %s: %w (%s)", f.path, err, strings.TrimSpace(string(out)))
	}
	return nil
}
