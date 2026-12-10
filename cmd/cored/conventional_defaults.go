// conventional_defaults.go —— 约定优于配置默认面（2026-12-10 用户裁定「默认值搞定的默认值
// 搞定，启动项越少越好」）：旗标/env 未给时按宿主约定路径自动推导，推导失败=维持空值走
// 既有零翻转口径（不在启动面静默发明路径）。推导结果逐条 stderr 可见（缺口可审计）。
//
//	目录约定：cored --docs 指向 <root>/core-docs 时，运维资产在兄弟目录 <root>/core-ops/。
//	仓库约定：声明/实例/代码/连接器四仓在 ~/Project/self-recursive-agent/<name>（回退
//	./<name>、../<name>、~/Project/agent/core_system/<name>）——首个存在者生效。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// conventionalRepoNames 仓库自动发现词表（顺序=语义优先级；verify-target 取 workservice）。
var conventionalRepoNames = []string{"core_design", "core_system_instance", "core_system_workservice", "connectops-gh"}

// firstExisting 返回候选中第一个存在者（目录或文件——出站可执行/地址文件是文件词形）；
// 全缺席=空串。
func firstExisting(cands ...string) string {
	for _, c := range cands {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// expandHome ~ 展开（部署词形常见 ~/.dsh/...）。
func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

// applyConventionalDefaults 启动面缺省推导（调用方=run() 解析旗标后立即调用；只补空值，
// 显式旗标/env 永不被覆盖）。返回推导注记（stderr 汇总用）。
func (fl *coredFlags) applyConventionalDefaults() []string {
	notes := []string{}
	set := func(what string, p *string, v string) {
		if v == "" || strings.TrimSpace(*p) != "" {
			return
		}
		*p = v
		notes = append(notes, fmt.Sprintf("%s=%s（约定缺省）", what, v))
	}
	// ① docs 根：约定 <home>/core-docs。
	docs := firstExisting(expandHome("~/core-docs"), "./core-docs")
	set("docs", fl.DocsRoot, docs)
	docsRoot := strings.TrimSpace(*fl.DocsRoot)
	// ② 运维资产目录：docs 根的兄弟 core-ops/。
	var coreOps string
	if docsRoot != "" {
		coreOps = filepath.Join(filepath.Dir(docsRoot), "core-ops")
		if fi, err := os.Stat(coreOps); err != nil || !fi.IsDir() {
			coreOps = ""
		}
	}
	if coreOps == "" {
		coreOps = firstExisting(expandHome("~/core-ops"))
	}
	// ③ 库与 scheme：约定文件名（存在才补——文件缺席不发明）。
	if coreOps != "" {
		for path, what := range map[string]*string{
			filepath.Join(coreOps, "core-system-docs.db"): fl.DocsDB,
			filepath.Join(coreOps, "core-system.db"):      fl.OpsDB,
			filepath.Join(coreOps, "core-secrets.db"):     fl.SecretsDB,
			filepath.Join(coreOps, "scheme-runtime.yaml"): fl.SchemePath,
		} {
			if _, err := os.Stat(path); err == nil {
				whatP := what
				set(filepath.Base(path), whatP, path)
			}
		}
	}
	// ④ 出站执行面：约定 ~/bin/lark-cli（固定子命令词形 outbound --envelope——部署实证值升缺省；
	// 旗标出厂缺省词形 "mock" 视同未配置——真实执行面可推导时升真桥，零部署=回 mock 诚实标注）。
	if exec := firstExisting(expandHome("~/bin/lark-cli")); exec != "" {
		if strings.TrimSpace(*fl.OutboundExec) == "" || strings.TrimSpace(*fl.OutboundExec) == "mock" {
			*fl.OutboundExec = exec + " outbound --envelope"
			notes = append(notes, fmt.Sprintf("outbound-exec=%s（约定缺省，原出厂词形 mock）", *fl.OutboundExec))
		}
	}
	// ⑤ 四仓自动发现：显式旗标已声明的 name 跳过（显式优先）。
	declared := map[string]bool{}
	for _, r := range append(append([]string{}, fl.DesignRepos...), fl.CodeRepos...) {
		if i := strings.IndexByte(r, '='); i > 0 {
			declared[r[:i]] = true
		}
	}
	home, _ := os.UserHomeDir()
	for _, name := range conventionalRepoNames {
		if declared[name] {
			continue
		}
		root := firstExisting(
			filepath.Join(home, "Project", "self-recursive-agent", name),
			filepath.Join(home, "Project", "agent", "core_system", name),
			filepath.Join(".", name),
			filepath.Join("..", name),
			filepath.Join(home, name),
		)
		if root == "" {
			continue
		}
		spec := name + "=" + root
		notes = append(notes, fmt.Sprintf("repo %s（约定发现）", spec))
		if name == "core_design" || name == "core_system_instance" {
			fl.DesignRepos = append(fl.DesignRepos, spec)
		} else {
			fl.CodeRepos = append(fl.CodeRepos, spec)
		}
	}
	// ⑥ verify-target：约定=代码主仓 workservice 根。
	for _, r := range fl.CodeRepos {
		if strings.HasPrefix(r, "core_system_workservice=") {
			set("verify-target", fl.VerifyTarget, strings.TrimPrefix(r, "core_system_workservice="))
			break
		}
	}
	return notes
}
