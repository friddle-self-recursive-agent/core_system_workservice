// code.go —— #218 代码索引扩源 v2（2026-12-01 用户令「有针对代码模块以及 ref 到代码文件
// 的建议系统吗」——现状源码 0 条，agent 靠冷探索）。
//
// 设计：
//   - 热点白名单：git 近 30 天 touched 文件（近期修复真实接触面）∪ 上限 300 文件防拖库；
//     超大文件（>800 行，R-ENG-7 红线形态）跳过——索引期零正文入索引红线不变；
//   - 条目=Doc/code/<repo>，name=仓内路径；keywords=路径段+顶层符号（func/type/class）+包名；
//     title=路径；digest=包声明+文件头 doc 注释首行（简要描述）；
//   - find 形态直查：find?q=<符号名> 命中 keywords；装配 packCache 可给 code ref
//     （id=code:<repo>/<path>——详情走对象读面看文件头部注释+符号清单）。
//
// 诚实纪律：repo 缺席/git 不可用=0 条（不编造）；单文件失败跳过不阻断。
package contextidx

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// codeExts 代码扩展名白名单（薄层覆盖主力语言——扩展位：py/java 随需加）。
var codeExts = map[string]bool{
	".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".py": true,
}

// codeSymbolRe 顶层符号抽取（go func/type + ts/js/py function/class/def 形态）。
var codeSymbolRe = regexp.MustCompile(`(?m)^(?:func|type|function|class|def)\s+([A-Za-z_][A-Za-z0-9_]*)`)

// codeHotFiles 热点文件清单（git 近 30 天 touched 优先序；git 不可用=目录遍历 .go 兜底，
// 上限 cap——防拖库）。
func codeHotFiles(repoPath string, cap int) []string {
	if out, err := exec.Command("git", "-C", repoPath, "log", "--since=30.days", "--name-only", "--pretty=format:").Output(); err == nil {
		seen := map[string]bool{}
		var out2 []string
		for _, ln := range strings.Split(string(out), "\n") {
			ln = strings.TrimSpace(ln)
			if ln == "" || seen[ln] || !codeExts[strings.ToLower(filepath.Ext(ln))] {
				continue
			}
			seen[ln] = true
			out2 = append(out2, ln)
			if len(out2) >= cap {
				return out2
			}
		}
		if len(out2) > 0 {
			return out2
		}
	}
	// 兜底：目录遍历（git 缺席/零提交仓）
	var out []string
	_ = filepath.Walk(repoPath, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || len(out) >= cap {
			return nil
		}
		rel, _ := filepath.Rel(repoPath, p)
		if strings.Contains(rel, "worktrees/") || strings.HasPrefix(rel, ".git") || strings.Contains(rel, "node_modules") || strings.Contains(rel, "dist/") {
			return filepath.SkipDir
		}
		if codeExts[strings.ToLower(filepath.Ext(p))] {
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	if len(out) > cap {
		out = out[:cap]
	}
	return out
}

// ParseCodeFile 源码文件 → 索引条目（kind=Doc，scope=code/<repo>，name=仓内路径）。
func ParseCodeFile(repo, path string, content []byte) *Doc {
	if len(content) == 0 {
		return nil
	}
	lines := strings.Split(string(content), "\n")
	if len(lines) > 800 {
		return nil // R-ENG-7 红线形态：超限文件不进索引（索引面跳过，非判定）
	}
	// 顶层符号（前 400 行窗口——大文件尾部测试桩不计）
	syms := map[string]bool{}
	for i, ln := range lines {
		if i >= 400 {
			break
		}
		for _, m := range codeSymbolRe.FindAllStringSubmatch(ln, 1) {
			syms[strings.ToLower(m[1])] = true
		}
	}
	// digest=包声明 + 头部 doc 注释首行（简要描述）
	digest := ""
	for _, ln := range lines[:min(20, len(lines))] {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "package ") {
			digest = t
			break
		}
	}
	for _, ln := range lines[:min(30, len(lines))] {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "//") && len(t) > 4 {
			digest += " — " + strings.TrimPrefix(t, "// ")
			break
		}
	}
	segs := strings.Split(path, "/")
	kw := Tokenize(path + " " + strings.Join(segs, " ") + " " + strings.Join(mapKeys(syms), " ") + " " + digest)
	return &Doc{
		Kind: schemelib.KindDoc, Scope: "code/" + repo, Name: path,
		Title: path, Digest: briefOf(digest),
		Keywords: kw,
		Tags:     []Tag{{Tag: "code", TagType: "area"}, {Tag: repo, TagType: "domain"}},
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// BuildCodeDocs 启动期全量并入代码索引（热点白名单；返回并入条数）。
func (ix *Index) BuildCodeDocs(repo, repoPath string, cap int) (int, error) {
	if _, err := os.Stat(repoPath); err != nil {
		return 0, err
	}
	n := 0
	for _, rel := range codeHotFiles(repoPath, cap) {
		b, err := os.ReadFile(filepath.Join(repoPath, rel))
		if err != nil {
			continue
		}
		if d := ParseCodeFile(repo, rel, b); d != nil {
			ix.putDesignDoc(d)
			n++
		}
	}
	return n, nil
}
