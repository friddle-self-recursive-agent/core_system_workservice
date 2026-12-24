// system_translate.go —— #170 C3 system 安装翻译器（声明面→运行时对象）。
//
// 输入：ServiceDesc（systems/<s>/system.yaml，即安装清单）+ 安装模板目录。
// 翻译：
//  1. spec.domains / scopeRef 指定系统参与的切面。多个系统可以共享切面，
//     只有 Scheme 声明的管理系统才负责该切面。存储键单独用于文档鉴权。
//  2. spec.defaultWorkflows[] → Workflow 对象物化（缺对象才写；模板=<instanceRoot>/
//     examples/workflows/<name>.yaml 或 <instanceRoot>/workflows/<name>.yaml）——#166
//     「builtin-devops-core 缺席」根因=声明面有、翻译器没有；本翻译器把声明面补齐为对象。
//  3. pages/docTypes 已是既有读面投影（ServiceDesc 直读，无需物化）；写面动作全部走
//     apply 引擎同一闸门（无旁路），失败=跳过并报告（不打死启动）。
//
// 幂等：已存在同名 Workflow=跳过（声明面对象权威；不覆盖人工/既有物化结果）。启动与
// system.yaml apply 后均可调用；本 session 接线启动一次（apply 热路径复用同一函数）。
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// translateReport 一次安装翻译的机器可读回执（stderr 摘要/测试断言同源）。
type translateReport struct {
	Systems   int      `json:"systems"`
	Scopes    int      `json:"scopes"`
	Workflows int      `json:"workflows"`
	Skipped   []string `json:"skipped,omitempty"`
}

type serviceInstallSpec struct {
	Spec struct {
		Domains          []string `yaml:"domains"`
		ScopeRef         string   `yaml:"scopeRef"`
		DefaultWorkflows []struct {
			Name string `yaml:"name"`
			Tier string `yaml:"tier"`
		} `yaml:"defaultWorkflows"`
	} `yaml:"spec"`
}

// instanceRootOf 安装模板根：显式 env 优先；缺省取 docsRoot 的同级 core_system_instance
// （部署布局固定；缺席=诚实跳过 workflow 物化，不猜测路径）。
func instanceRootOf(docsRoot string) string {
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_INSTANCE_ROOT")); v != "" {
		return v
	}
	if strings.TrimSpace(docsRoot) == "" {
		return ""
	}
	cand := filepath.Join(filepath.Dir(filepath.Clean(docsRoot)), "core_system_instance")
	if st, err := os.Stat(cand); err == nil && st.IsDir() {
		return cand
	}
	return ""
}

// translateSystemImports 枚举全部 ServiceDesc 并翻译（C3）。repo/applier/instanceRoot 任一
// 缺席=零动作（只读部署/纯测试零翻转）；单 system 失败只记 skipped，不阻塞其余。
func translateSystemImports(ctx context.Context, repo repository.Repository, applier apiserver.Applier, sch *scheme.Scheme, instanceRoot string) translateReport {
	var rep translateReport
	if repo == nil || applier == nil || sch == nil {
		return rep
	}
	docs, err := repo.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil {
		rep.Skipped = append(rep.Skipped, "list ServiceDesc: "+err.Error())
		return rep
	}
	sort.Slice(docs, func(i, j int) bool {
		if docs[i].Name != docs[j].Name {
			return docs[i].Name < docs[j].Name
		}
		return docs[i].Scope < docs[j].Scope
	})
	// Shared workflows are already materialized in their owning scope. Only
	// count names explicitly installed by this Scheme and resolve unique matches.
	installed, _ := sch.InstalledWorkflows()
	shared := make(map[string]int)
	if len(installed) > 0 {
		rows, err := repo.List(ctx, schemelib.KindWorkflow, "")
		if err != nil {
			rep.Skipped = append(rep.Skipped, "list Workflow: "+err.Error())
		} else {
			for _, row := range rows {
				if row != nil && installed[row.Name] {
					shared[row.Name]++
				}
			}
		}
	}
	for _, o := range docs {
		rep.Systems++
		var install serviceInstallSpec
		body := serviceBody(o.Content)
		if err := yaml.Unmarshal(body, &install); err != nil {
			rep.Skipped = append(rep.Skipped, fmt.Sprintf("%s/%s: 解析 spec: %v", o.Scope, o.Name, err))
			continue
		}
		// 存储路径不能创建同名切面，也不能让首个参与者成为管理系统。
		if o.Scope == o.Name {
			sch.RegisterStorageSystem(o.Name)
		}
		for _, domain := range append(install.Spec.Domains, install.Spec.ScopeRef) {
			if name := strings.TrimSpace(domain); name != "" && sch.RegisterScope(scheme.ScopeDecl{Name: name}) {
				rep.Scopes++
			}
		}
		// C3：defaultWorkflows → Workflow 对象物化（缺对象才写）。
		for _, wf := range install.Spec.DefaultWorkflows {
			name := strings.TrimSpace(wf.Name)
			if name == "" {
				continue
			}
			if _, err := repo.Get(ctx, schemelib.KindWorkflow, o.Scope, name); err == nil {
				continue // 已物化
			}
			raw, tplScope, ok := loadWorkflowTemplate(instanceRoot, name)
			if !ok {
				switch shared[name] {
				case 1:
					continue
				case 0:
				default:
					rep.Skipped = append(rep.Skipped, fmt.Sprintf("%s: 共享 Workflow/%s 归属不唯一", o.Name, name))
					continue
				}
				rep.Skipped = append(rep.Skipped, fmt.Sprintf("%s: 模板缺席 %s（examples/workflows）", o.Name, name))
				continue
			}
			if tplScope == "" {
				tplScope = o.Scope
			}
			obj := &repository.Object{Kind: schemelib.KindWorkflow, Scope: tplScope, Name: name, Content: raw}
			if _, err := applier.Apply(ctx, obj, apply.Options{
				FieldManager: "cored:system-translator",
				ReasonRef:    "install:" + o.Name,
			}); err != nil {
				rep.Skipped = append(rep.Skipped, fmt.Sprintf("%s: 物化 Workflow/%s: %v", o.Name, name, err))
				continue
			}
			rep.Workflows++
		}
	}
	return rep
}

// serviceBody 取 ServiceDesc 文档体：frontmatter（--- 围栏）后的 spec 段；普通 YAML 原文。
func serviceBody(raw []byte) []byte {
	text := string(raw)
	if !strings.HasPrefix(strings.TrimSpace(text), "---") {
		return raw
	}
	lines := strings.Split(text, "\n")
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	if start >= len(lines) || strings.TrimSpace(lines[start]) != "---" {
		return raw
	}
	for i := start + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return []byte(strings.Join(lines[i+1:], "\n"))
		}
	}
	return raw
}

// loadWorkflowTemplate 安装模板查找（显式两种布局；返回原文+metadata.scope）。
func loadWorkflowTemplate(instanceRoot, name string) ([]byte, string, bool) {
	if strings.TrimSpace(instanceRoot) == "" {
		return nil, "", false
	}
	for _, rel := range []string{
		filepath.Join("examples", "workflows", name+".yaml"),
		filepath.Join("workflows", name+".yaml"),
	} {
		p := filepath.Join(instanceRoot, rel)
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var head struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Scope string `yaml:"scope"`
			} `yaml:"metadata"`
		}
		_ = yaml.Unmarshal(raw, &head)
		if head.Kind != schemelib.KindWorkflow {
			continue // 非 Workflow 模板（防同名误吃）
		}
		return raw, head.Metadata.Scope, true
	}
	return nil, "", false
}
