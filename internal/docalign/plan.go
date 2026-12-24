package docalign

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

type Source struct {
	Path    string `json:"path"`
	SHA     string `json:"baseSha"`
	Content string `json:"content"`
}

type Document struct {
	Source
	Type    string   `json:"type,omitempty"`
	Next    string   `json:"next"`
	Fixes   []string `json:"fixes,omitempty"`
	Blocked bool     `json:"blocked,omitempty"`
	Draft   bool     `json:"draft,omitempty"`
	header  *header
	info    bodyInfo
}

type Finding struct {
	Rule    string `json:"rule"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

type Plan struct {
	Documents []*Document `json:"documents"`
	Findings  []Finding   `json:"findings"`
}

func (p *Plan) flag(d *Document, rule, msg string) {
	p.Findings = append(p.Findings, Finding{rule, d.Path, msg})
}

func (p *Plan) block(d *Document, msg string) {
	d.Blocked = true
	p.flag(d, "consistency", msg)
}

func (s Scheme) Plan(system string, sources []Source) Plan {
	p := Plan{Documents: []*Document{}, Findings: []Finding{}}
	prefix := "systems/" + system + "/docs/"
	byPath := map[string]*Document{}
	byType := map[string][]*Document{}
	types := map[string]Requirement{}
	paths := map[string]string{}
	for _, t := range s.Types {
		types[t.Type] = t
		paths[prefix+t.File] = t.Type
	}
	for _, src := range sources {
		if !strings.HasPrefix(src.Path, prefix) {
			continue
		}
		d := &Document{Source: src, Next: src.Content}
		p.Documents = append(p.Documents, d)
		byPath[strings.ToLower(d.Path)] = d
		h, body, err := parseHeader(src.Content)
		if err != nil {
			p.block(d, err.Error())
			continue
		}
		d.header = h
		if owner := h.get("system"); owner != "" && owner != system {
			p.block(d, "文档归属与路径不一致，请核对 "+owner)
			continue
		}
		if scope := h.get("scope"); scope != "" && scope != system && scope != "systems/"+system {
			p.block(d, "请核对文档作用域 "+scope)
			continue
		}
		d.Type = h.get("docType")
		expected := paths[d.Path]
		if d.Type == "" || d.Type == "DesignDoc" && expected != "" {
			d.Type = expected
		}
		if d.Type != "" {
			byType[d.Type] = append(byType[d.Type], d)
		}
		if expected != "" && d.Type != expected {
			p.block(d, "路径对应 "+expected+"，文档声明 "+d.Type)
			continue
		}
		d.info = s.inspect(body)
		if rule := s.excluded(d.info.title); rule != "" {
			d.Blocked = true
			p.flag(d, rule, "独立记录文档，请核对归档位置，不纳入项目正文")
		}
	}
	// Resolve unique targets before generating links. A duplicate is never
	// silently chosen as canonical, even if one file has the conventional name.
	targets := map[string]*Document{}
	for _, t := range s.Types {
		list := byType[t.Type]
		switch len(list) {
		case 0:
			if !t.Required {
				continue
			}
			path := prefix + t.File
			if old := byPath[strings.ToLower(path)]; old != nil {
				p.block(old, "无法补齐 "+t.Title+"，目标文件已占用")
				continue
			}
			if !s.Has("complete") {
				p.Findings = append(p.Findings, Finding{"complete", path, "缺少必需的" + t.Title})
				continue
			}
			h, _, _ := parseHeader("")
			d := &Document{Source: Source{Path: path}, Type: t.Type, header: h}
			p.Documents = append(p.Documents, d)
			targets[t.Type] = d
		case 1:
			if !list[0].Blocked {
				targets[t.Type] = list[0]
			}
		default:
			for _, d := range list {
				p.block(d, "同一主类型存在多份文档，请确认 "+t.Type+" 的职责归属")
			}
		}
	}
	facts := map[string][2]string{}
	for _, d := range p.Documents {
		if d.Blocked {
			continue
		}
		for _, pair := range d.info.facts {
			key, val := pair[0], pair[1]
			if prior, ok := facts[key]; ok && prior[1] != val && prior[0] != d.Path {
				p.flag(d, "consistency", fmt.Sprintf("%s 的取值为 %s，%s 中为 %s，请核对", key, val, prior[0], prior[1]))
			} else if !ok {
				facts[key] = [2]string{d.Path, val}
			}
		}
		t := types[d.Type]
		var related []*Document
		for _, name := range t.Sources {
			if a := byPath[strings.ToLower(prefix+name)]; a != nil && !a.Blocked && a != d {
				related = append(related, a)
			}
		}
		for _, r := range t.Related {
			if a := targets[r]; a != nil && !a.Blocked && !slices.Contains(related, a) {
				related = append(related, a)
			}
		}
		if err := s.repair(system, d, t, related); err != nil {
			p.block(d, err.Error())
			continue
		}
		if slices.Contains(d.Fixes, "complete") && !strings.Contains(d.Next, "## 项目核对项") {
			p.flag(d, "complete", "缺少已编写的项目依据，已生成检查要点，请补充业务事实")
		}
		if !d.info.substantive && t.Type != "" && !s.Has("complete") {
			p.flag(d, "complete", "文档缺少有效正文")
		}
	}
	return p
}

func (s Scheme) repair(system string, d *Document, t Requirement, related []*Document) error {
	h, body := d.header, d.info.body
	d.Fixes = slices.Clone(d.info.fixes)
	if !d.info.substantive && s.Has("complete") && t.Type != "" {
		d.Fixes = append(d.Fixes, "complete")
		if strings.TrimSpace(body) == "" {
			body = "# " + system + " · " + t.Title + "\n"
		}
		body = strings.TrimRight(body, "\r\n") + "\n\n## 检查要点\n\n"
		for _, check := range t.Checks {
			body += "- " + check + "\n"
		}
		body += coverage(system, t, related)
	}
	if !d.info.boundary && s.Has("boundary") && t.Boundary != "" {
		body = addBoundary(body, t.Boundary)
		d.Fixes = append(d.Fixes, "boundary")
	}
	if t.Type != "" && h.get("docType") == "DesignDoc" && s.Has("tags") {
		node := field(field(h.root, "metadata"), "docType")
		if node == nil {
			node = field(h.root, "docType")
		}
		node.Value = t.Type
		h.changed = true
	}
	if s.Has("tags") {
		var refs []string
		for _, ref := range related {
			refs = append(refs, ref.Path)
		}
		if err := h.classify(system, d.Type, t.Tags, refs); err != nil {
			return err
		}
		if h.changed {
			d.Fixes = append(d.Fixes, "tags")
		}
	} else if d.SHA == "" {
		h.set("system", scalar(system))
		h.set("docType", scalar(d.Type))
	}
	if strings.TrimSpace(body) == "" && strings.TrimSpace(d.Content) != "" {
		return fmt.Errorf("清理后无正文，请确认该文档用途")
	}
	next, err := h.render(body)
	if err == nil {
		d.Next = next
	}
	return err
}

// Cite the first available source with authored sections, preserving the
// boundary between a requirement and a report of an actual test run.
func coverage(system string, t Requirement, related []*Document) string {
	if t.Coverage == "" {
		return ""
	}
	var fallback *Document
	for _, d := range related {
		if !d.info.substantive {
			continue
		}
		if len(d.info.headings) > 0 {
			return checksFor(system, t, d, d.info.headings)
		}
		if fallback == nil && d.info.title != "" {
			fallback = d
		}
	}
	if fallback != nil {
		return checksFor(system, t, fallback, []string{fallback.info.title})
	}
	return ""
}

func checksFor(system string, t Requirement, d *Document, headings []string) string {
	file := strings.TrimPrefix(d.Path, "systems/"+system+"/docs/")
	urlPath := strings.ReplaceAll(url.PathEscape(file), "%2F", "/")
	urlPath = strings.NewReplacer("(", "%28", ")", "%29").Replace(urlPath)
	var b strings.Builder
	b.WriteString("\n## 项目核对项\n\n")
	seen := map[string]bool{}
	for _, title := range headings {
		if seen[title] {
			continue
		}
		seen[title] = true
		label := strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]", "<", "&lt;", ">", "&gt;", "\n", " ").Replace(title)
		link := "[" + label + "](" + urlPath + "#" + url.PathEscape(title) + ")"
		b.WriteString("- " + strings.ReplaceAll(t.Coverage, "{topic}", link) + "\n")
	}
	return b.String()
}
