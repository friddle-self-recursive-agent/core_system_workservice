package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const Manager = "cored.system-sync/v1"

type Batch interface {
	ImportDocuments(context.Context, []*Object, string) error
}
type Page struct {
	Ref      string `json:"ref"`
	System   string `json:"system"`
	Topic    string `json:"topic"`
	Revision int64  `json:"revision"`
	Action   string `json:"action"`
	Digest   string `json:"digest"`
	object   *Object
}
type SyncPlan struct {
	Pages     []Page   `json:"pages"`
	Systems   []System `json:"systems"`
	Digest    string   `json:"digest"`
	Create    int      `json:"create"`
	Update    int      `json:"update"`
	Same      int      `json:"same"`
	Conflicts []string `json:"conflicts,omitempty"`
	Warnings  []string `json:"warnings,omitempty"`
}

func (p SyncPlan) Apply(ctx context.Context, repo Batch, digest string) error {
	if digest == "" || digest != p.Digest || digest != Hash(p.Pages) {
		return errors.New("同步预览已过期，请重新预览")
	}
	if len(p.Warnings) > 0 {
		return errors.New("来源解析不完整，未写入文档")
	}
	if len(p.Conflicts) > 0 {
		return errors.New("存在手工修改或名称冲突，未写入任何文档")
	}
	var batch []*Object
	for _, page := range p.Pages {
		if page.Action != "same" {
			batch = append(batch, page.object)
		}
	}
	if len(batch) == 0 {
		return nil
	}
	return repo.ImportDocuments(ctx, batch, Manager+":"+repository.DocumentActor(ctx))
}
func (g *Graph) PlanSync(name string) (SyncPlan, error) {
	p := SyncPlan{Warnings: g.Warnings}
	for _, sys := range g.Systems {
		if name != "*" && name != sys.Name {
			continue
		}
		p.Systems = append(p.Systems, sys)
		docs := g.pages(sys)
		topics := []string{}
		for t := range docs {
			topics = append(topics, t)
		}
		sort.Strings(topics)
		for _, t := range topics {
			body := docs[t]
			target := &Object{Kind: schemelib.KindDoc, Name: docName(sys.Name, t), Scope: sys.Scope}
			ref := ID(target)
			page := Page{Ref: ref, System: sys.Name, Topic: t, Action: "create", Digest: Hash(body), object: target}
			title := sys.Name + " · " + topicName(t)
			header := Map{"docType": schemelib.KindDoc, "kindType": t, "system": sys.Name, "name": target.Name, "scope": sys.Scope, "title": title, schemelib.EnvelopeFieldSpec: schemelib.DocSpec{ManagedBy: Manager, System: sys.Name, Topic: t, BodyDigest: page.Digest}}
			raw, err := yaml.Marshal(header)
			if err != nil {
				return SyncPlan{}, err
			}
			target.Content = []byte("---\n" + string(raw) + "---\n" + body)
			if old := g.objects[ref]; old != nil {
				target.ResourceVersion = old.ResourceVersion
				page.Revision = old.ResourceVersion
				head, prior, ok := bytes.Cut(old.Content, []byte("\n---\n"))
				var meta Map
				if !ok || yaml.Unmarshal(head, &meta) != nil || g.managed[ref] != sys.Name || text(g.specs[ref][schemelib.DocFieldTopic]) != t || text(g.specs[ref][schemelib.DocFieldBodyDigest]) != Hash(string(prior)) || text(meta["title"]) != title {
					page.Action = "conflict"
					p.Conflicts = append(p.Conflicts, ref)
				} else if string(prior) == body {
					page.Action = "same"
					p.Same++
				} else {
					// Preserve annotations added by editors outside the generated body.
					mapping(meta[schemelib.EnvelopeFieldSpec])[schemelib.DocFieldBodyDigest] = page.Digest
					raw, err = yaml.Marshal(meta)
					if err != nil {
						return SyncPlan{}, err
					}
					target.Content = []byte("---\n" + string(raw) + "---\n" + body)
					page.Action = "update"
					p.Update++
				}
			} else {
				p.Create++
			}
			p.Pages = append(p.Pages, page)
		}
	}
	if len(p.Systems) == 0 {
		return SyncPlan{}, errors.New("未找到目标系统")
	}
	p.Digest = Hash(p.Pages)
	return p, nil
}
func docName(system, t string) string {
	return "sync-" + system + "-" + strings.ToLower(t) + "-" + Hash([]string{system, t})[:8]
}
func topicName(t string) string {
	switch t {
	case "Overview":
		return "系统概览"
	case "Dependencies":
		return "依赖关系与影响范围"
	case "Consistency":
		return "文档、代码与部署核对"
	case schemelib.KindCapability:
		return "能力声明与绑定"
	case schemelib.KindSystemScheme:
		return "系统运行方案"
	case schemelib.KindWorkflow:
		return "工作流与变更入口"
	case schemelib.KindProvider:
		return "资源与服务提供方"
	case schemelib.KindServiceInstance:
		return "服务实例"
	case schemelib.KindServiceDesc:
		return "系统声明"
	case schemelib.KindDoc:
		return "原始资料"
	case "Events":
		return "事件与路由"
	}
	return t
}
func docLink(id string) string {
	if id == "" {
		return "未登记"
	}
	return "[\u0060" + id + "\u0060](#/obj/" + id + ")"
}
func (g *Graph) pages(sys System) map[string]string {
	nodes := g.Manifest(sys.Name)
	topics := map[string][]*Node{}
	for _, t := range strings.Fields("Overview SystemScheme Capability Provider Workflow Events Dependencies Consistency Doc ServiceInstance") {
		topics[t] = nil
	}
	dependencies := map[string]bool{}
	inverse := map[string]bool{}
	missing := map[string]bool{}
	for _, n := range nodes {
		topics[n.Kind] = append(topics[n.Kind], n)
		if n.Kind == schemelib.KindDoc {
			if sub := text(g.specs[n.ID][schemelib.DocFieldDocumentType]); sub != "" && sub != schemelib.KindDoc && slug.MatchString(strings.ToLower(sub)) && len(sub) < 80 {
				topics[sub] = append(topics[sub], n)
			}
		}
		for _, edge := range n.Links {
			dependencies[edge.To] = true
			if g.Index[edge.To] == nil {
				missing[edge.To] = true
			}
		}
		for _, id := range g.Impact(n.ID) {
			if g.Index[id].Owner != sys.Name {
				inverse[id] = true
			}
		}
	}
	spec := g.specs[sys.Root]
	for _, field := range []string{"kinds", "docTypes", "metrics"} {
		for _, t := range stringsOf(mapping(spec[schemelib.ServiceDescFieldConcepts])[field]) {
			if slug.MatchString(strings.ToLower(t)) && len(t) < 80 {
				if _, ok := topics[t]; !ok {
					topics[t] = nil
				}
			}
		}
	}
	for ref := range dependencies {
		if n := g.Index[ref]; n != nil && n.Owner != sys.Name && !n.Managed {
			topics[n.Kind] = append(topics[n.Kind], n)
		}
	}
	list := []string{}
	for k := range topics {
		list = append(list, k)
	}
	sort.Strings(list)
	var lines []string
	for _, n := range nodes {
		for _, edge := range n.Links {
			status := ""
			if missing[edge.To] {
				status = " · 未解析"
			}
			lines = append(lines, fmt.Sprintf("- %s → %s · \u0060%s\u0060 %s%s", docLink(n.ID), docLink(edge.To), edge.Field, edge.Level, status))
		}
	}
	var back []string
	for id := range inverse {
		back = append(back, "- "+docLink(id))
	}
	sort.Strings(back)
	out := map[string]string{}
	for _, t := range list {
		var b strings.Builder
		write := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
		write("# %s · %s\n", sys.Name, topicName(t))
		write("来源为 %s，存储作用域为 \u0060%s\u0060。", docLink(sys.Root), sys.Scope)
		if sys.Source == "SourceIndex" {
			write("当前仅有导入索引，尚未登记独立 ServiceDesc，不能据此判断已部署。")
		}
		if sys.Source == schemelib.KindScope {
			write("按现有共享资源作用域归档，未找到系统声明。")
		}
		if root := g.Index[sys.Root]; root != nil {
			write("来源版本为 r%d。", root.Revision)
		}
		write("")
		switch t {
		case "Overview":
			write("## 已登记的系统内容\n")
			for _, v := range facts(spec) {
				write("- \u0060%s\u0060", v)
			}
			for _, n := range topics[schemelib.KindDoc] {
				if n.Owner == sys.Name && len(n.Facts) > 0 {
					write("- %s · %s", docLink(n.ID), strings.Join(n.Facts[:min(len(n.Facts), 3)], " · "))
				}
			}
			write("\n本系统直接管理 %d 个对象，声明 %d 个引用目标，%d 个目标待核实。\n", len(nodes), len(dependencies), len(missing))
			for _, topic := range list {
				if topic != "Overview" {
					write("- [%s](#/obj/Doc/%s/%s)", topicName(topic), sys.Scope, docName(sys.Name, topic))
				}
			}
		case "Dependencies":
			write("## 直接依赖\n")
			if len(lines) == 0 {
				write("尚未声明显式引用，需核对代码与运行配置。")
			} else {
				write("%s", strings.Join(unique(lines), "\n"))
			}
			write("\n## 跨系统反向影响（含间接依赖）\n")
			if len(back) == 0 {
				write("现有引用中未找到，不能据此认定可删除。")
			} else {
				write("%s", strings.Join(back, "\n"))
			}
		case "Events":
			write("## 关联的事件与处理入口\n")
			count := 0
			for _, r := range g.Routes {
				for _, n := range topics[schemelib.KindWorkflow] {
					if r.Dispatch == "workflows/"+n.Name {
						write("- \u0060%s\u0060 → %s", r.On, docLink(n.ID))
						count++
					}
				}
			}
			if count == 0 {
				write("未查到显式事件绑定。工作流存在不代表已触发。")
			}
			for _, n := range topics[schemelib.KindChangeScheme] {
				for _, e := range stringsOf(g.specs[n.ID][schemelib.ChangeSchemeFieldTriggers]) {
					if word.MatchString(e) {
						write("- \u0060%s\u0060 → %s", e, docLink(n.ID))
					}
				}
			}
		case "Consistency":
			write("## 当前证据\n")
			write("- 本次从对象库读取 %d 个现行对象，%d 个目标引用未解析。", len(nodes), len(missing))
			for _, n := range nodes {
				write("- %s · r%d", docLink(n.ID), n.Revision)
			}
			write("\n## 代码与运行状态\n")
			write("%s", g.Consistency(sys.Name))
			write("\n反向同步只更新受管文档，不改源文件和运行配置，不产生部署成功结论。")
		default:
			rows := topics[t]
			sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
			if len(rows) == 0 {
				if help := missingHint[t]; help != "" {
					write("%s\n", help)
				}
				write("当前没有可核实的 %s 对象。", t)
				for _, v := range facts(spec) {
					if strings.HasPrefix(v, "instances") || strings.HasPrefix(v, "externalRefs") || strings.HasPrefix(v, "provides") || strings.HasPrefix(v, "defaultWorkflows") || strings.HasPrefix(v, "domains") {
						write("- 系统声明 · \u0060%s\u0060", v)
					}
				}
			}
			for _, n := range rows {
				write("## %s · r%d\n", docLink(n.ID), n.Revision)
				for _, v := range n.Facts {
					write("- \u0060%s\u0060", v)
				}
				for _, edge := range n.Links {
					write("- \u0060%s\u0060 → %s", edge.Field, docLink(edge.To))
				}
				if len(n.Facts)+len(n.Links) == 0 {
					write("正文与私有配置保留在来源对象中。")
				}
				write("")
			}
			for _, k := range g.Kinds {
				if k.Name == t {
					keys := []string{}
					for key := range k.Spec {
						if !sysref.Protected(key) {
							keys = append(keys, key)
						}
					}
					sort.Strings(keys)
					if len(keys) > 0 {
						write("可核对的声明字段包括 \u0060%s\u0060。", strings.Join(keys, "\u0060、\u0060"))
					}
					break
				}
			}
		}
		out[t] = b.String() + "\n> 本页由 cored 反向同步。人工修改后会暂停自动覆盖。\n"
	}
	return out
}

var commitRE = regexp.MustCompile("^[0-9a-f]{7,64}$")

func (g *Graph) Consistency(name string) string {
	var rows []string
	for _, n := range g.Manifest(name) {
		if n.Kind != schemelib.KindSystemScheme {
			continue
		}
		e := mapping(g.specs[n.ID][schemelib.SystemSchemeFieldEvidence])
		desired, code, live := text(e["desired"]), text(e["commit"]), text(e["deployed"])
		if !commitRE.MatchString(desired) || !commitRE.MatchString(code) || !commitRE.MatchString(live) {
			continue
		}
		phase := "声明的三个版本相同，仍需验收回执"
		if desired != code {
			phase = "设计与代码有差异"
		} else if code != live {
			phase = "代码与运行版本有差异"
		}
		rows = append(rows, fmt.Sprintf("- %s · 目标 %s · 代码 %s · 部署 %s · %s", docLink(n.ID), desired, code, live, phase))
	}
	if len(rows) == 0 {
		return "缺少可比对的目标版本、代码提交或部署版本，状态为待验证。"
	}
	return strings.Join(rows, "\n")
}
