// requires_resolver.go —— connectOps 依赖在册解析（apply 闸 ③c 的装配半边）。
//
// 为什么需要它：require 的 name 是**来源仓**（github.<owner>/<repo>），不是 ConnectorOps
// 对象名（chrome-driverless-ops）。apply 阶段要判「这个仓提供的 ConnectorOps 是否已在册、
// 是否声明了这次依赖的 op」，只能查声明面：ConnectorOps.spec.repo（或 spec.source.repo）
// 对上归一后的仓地址，ops 覆盖 require.op。
//
// 口径：
//   - 在册 ∧ ops 覆盖（op 空=只要连接器在册）→ 满足；
//   - 在册但 op 缺 → 拒绝并指出缺哪个 op（不让 workflow 跑到节点才 500）；
//   - 未在册 → 拒绝并给 connector-install 指引；
//   - 文档库不可达 → 拒绝。
package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// connectorRequireDoc ConnectorOps 声明面的来源/op 投影（只取依赖判定用到的字段）。
type connectorRequireDoc struct {
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Repo   string `yaml:"repo"` // 显式来源仓（服务端安装器写入）
		Source struct {
			Repo string `yaml:"repo"`
		} `yaml:"source"`
		Ops []string `yaml:"ops"`
	} `yaml:"spec"`
}

// connectOpsRequireResolver 构造 connectOps 依赖解析器（repo 现读，零缓存——apply 入库即生效）。
func connectOpsRequireResolver(repo repository.Repository) func(name, op string) (bool, string) {
	return func(name, op string) (bool, string) {
		op = strings.TrimSpace(op)
		target := scheme.NormalizeGithubRepo(name)
		if target == "" {
			target = strings.TrimSpace(name)
		}
		// 进程内注册的 interface 通道连接器优先（name 直接是 Type() 时）。
		if c, ok := connectors.LookupOpsConnector(target); ok {
			if op == "" || connectors.HasOp(c, op) {
				return true, ""
			}
			return false, fmt.Sprintf("连接器 %q 已注册但未声明 op %q", target, op)
		}
		if repo == nil {
			return false, "文档库不可达（无法核对 ConnectorOps 声明）"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		objs, err := repo.List(ctx, schemelib.KindConnectorOps, "")
		if err != nil {
			return false, "ConnectorOps 声明枚举失败: " + err.Error()
		}
		for _, o := range objs {
			if o == nil {
				continue
			}
			doc, ok := parseConnectorRequireDoc(o.Content)
			if !ok {
				continue
			}
			if !connectorRepoMatches(doc, o.Name, target) {
				continue
			}
			if op == "" || len(doc.Spec.Ops) == 0 {
				return true, ""
			}
			for _, declared := range doc.Spec.Ops {
				if strings.TrimSpace(declared) == op {
					return true, ""
				}
			}
			return false, fmt.Sprintf("ConnectorOps/%s/%s 已声明 ops=%v，但缺 op %q",
				o.Scope, o.Name, doc.Spec.Ops, op)
		}
		return false, fmt.Sprintf("ConnectorOps 声明未在册（未找到 repo=%s 的挂载）", target)
	}
}

// connectorRepoMatches 来源仓或对象名任一命中即可（对象名命中兼容手工声明的直连连接器）。
func connectorRepoMatches(doc connectorRequireDoc, objName, target string) bool {
	for _, r := range []string{doc.Spec.Repo, doc.Spec.Source.Repo} {
		if scheme.NormalizeGithubRepo(r) == target {
			return true
		}
	}
	name := strings.TrimSpace(doc.Metadata.Name)
	if name == "" {
		name = objName
	}
	return name == target || name == lastPathSegment(target)
}

func lastPathSegment(s string) string {
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[i+1:]
	}
	return s
}

// parseConnectorRequireDoc 解析 ConnectorOps 原文（纯 YAML 或 frontmatter 围栏两形态）。
func parseConnectorRequireDoc(raw []byte) (connectorRequireDoc, bool) {
	var d connectorRequireDoc
	if err := yaml.Unmarshal(raw, &d); err == nil && (d.Spec.Repo != "" || d.Spec.Source.Repo != "" || len(d.Spec.Ops) > 0) {
		return d, true
	}
	text := strings.TrimLeft(string(raw), " \t\r\n")
	if !strings.HasPrefix(text, "---") {
		return connectorRequireDoc{}, false
	}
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
	if start < 0 || end <= start {
		return connectorRequireDoc{}, false
	}
	var fm connectorRequireDoc
	if err := yaml.Unmarshal([]byte(strings.Join(lines[start+1:end], "\n")), &fm); err != nil {
		return connectorRequireDoc{}, false
	}
	return fm, true
}
