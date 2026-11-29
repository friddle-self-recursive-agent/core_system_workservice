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
	decision string // unchanged | create | update | skip-secret | skip-runtime | error
}

type publishResult struct {
	Repo      string        `json:"repo"`
	Branch    string        `json:"branch"`
	Scanned   int           `json:"scanned"`
	Unchanged int           `json:"unchanged"`
	Created   int           `json:"created"`
	Updated   int           `json:"updated"`
	Skipped   int           `json:"skipped"`
	Verified  int           `json:"verified"`
	Mismatch  []string      `json:"mismatch,omitempty"`
	Files     []publishFile `json:"files,omitempty"`
}

func (a *app) cmdPublish(args []string) int {
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	fs.SetOutput(a.err)
	var o publishOptions
	fs.StringVar(&o.dir, "dir", ".", "本地检出目录（缺省当前目录）")
	fs.StringVar(&o.owner, "owner", "friddle-self-recursive-agent", "GitHub org")
	fs.StringVar(&o.repo, "repo", "", "GitHub 仓库名（缺省从 origin 推导）")
	fs.StringVar(&o.branch, "branch", publishDefaultBranch, "目标分支")
	fs.BoolVar(&o.dryRun, "dry-run", false, "只扫描对比，不写 GitHub")
	fs.BoolVar(&o.strict, "strict", false, "有差异即非零退出（CI 门）")
	fs.BoolVar(&o.includeRt, "include-runtime", false, "包含运行时文档（缺省排除 category=runtime/exportDefault=false）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if o.repo == "" {
		owner, repo, err := publishRepoFromRemote(o.dir)
		if err != nil {
			fmt.Fprintf(a.err, "错误：%v（请用 --repo 显式指定）\n", err)
			return 2
		}
		o.repo = repo
		if o.owner == "friddle-self-recursive-agent" && owner != "" {
			o.owner = owner
		}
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
			if f.decision == "skip-secret" || f.decision == "skip-runtime" || f.decision == "error" {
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
		return true
	case ".metadatainfo":
		return strings.HasSuffix(rel, ".md.metadatainfo")
	}
	return false
}

// publishRuntimeDocTypes 从 scheme.yaml 的 docTypes 段提取运行时类型名（声明面唯一真相源）。
func publishRuntimeDocTypes(scheme string) map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(scheme, "\n") {
		if !strings.Contains(line, "name:") {
			continue
		}
		if !(strings.Contains(line, "category: runtime") || strings.Contains(line, "exportDefault: false")) {
			continue
		}
		m := regexp.MustCompile(`name:\s*([A-Za-z0-9_-]+)`).FindStringSubmatch(line)
		if len(m) == 2 {
			out[m[1]] = true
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
