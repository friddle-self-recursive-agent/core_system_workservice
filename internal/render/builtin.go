// builtin.go —— issue #394 首批三个内置 renderer：
//
//  1. yaml-tree          —— 全注册 kind 兜底（structured-tree：yaml→JSON 结构树）
//  2. pageaudit-report   —— VerifyReport pages[].findings → markdown/html + 截图 gallery
//     （assets 列 01-*.png…）；diff=verdict：与同 target 上一版逐页对比
//  3. document-diff-reader —— DocumentDiff 判决文档 → markdown 人读稿
//
// 形态权威：issue #394 裁决评论「内置三个 renderer」。渲染器只读对象原文（Getter 注入），
// 零写路径、零网络；asset 只产 URI 形态引用，文件本体由 apiserver 受控文件服务出（--asset-root 白名单）。
package render

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// RegisterBuiltin 注册三个内置 renderer（apiserver New 装配缺省调用；测试可复用）。
func RegisterBuiltin(reg *Registry, g Getter) error {
	if g == nil {
		return fmt.Errorf("render: RegisterBuiltin 需非 nil Getter")
	}
	pairs := []struct {
		entry string
		ren   Renderer
	}{
		{"yaml-tree", &yamlTreeRenderer{g: g}},
		{"pageaudit-report", &pageAuditRenderer{g: g}},
		{"document-diff-reader", &documentDiffRenderer{g: g}},
	}
	for _, p := range pairs {
		if err := reg.Register(p.entry, p.ren); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- yaml-tree

// yamlTreeRenderer 全 kind 兜底：yaml 原文 → structured-tree（JSON 形态的结构树投影）。
type yamlTreeRenderer struct {
	g Getter
}

func (y *yamlTreeRenderer) Capabilities() Caps {
	return Caps{
		Entry:   "yaml-tree",
		Kinds:   []string{"*"},
		Formats: []string{"structured-tree"},
		Diff:    "none",
		Inputs:  []string{"object-yaml"},
	}
}

func (y *yamlTreeRenderer) Render(ctx context.Context, ref Ref, format string, _ DiffOpts) (*Rendered, error) {
	if format != "structured-tree" {
		return nil, fmt.Errorf("render: yaml-tree 不支持 format %q（支持 structured-tree）", format)
	}
	obj, err := y.g.GetRenderObject(ctx, ref.Kind, ref.Scope, ref.Name)
	if err != nil {
		return nil, err
	}
	doc, err := unmarshalYAML(obj.Content)
	if err != nil {
		return nil, err
	}
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return &Rendered{Mime: "application/json; charset=utf-8", Body: body}, nil
}

// ---------------------------------------------------------------- pageaudit-report

// paReport VerifyReport 对象形态（与 internal/pageaudit.Report 对齐的局部投影——
// 不 import pageaudit：渲染面只认 yaml 形态，不背引擎依赖）。
type paReport struct {
	Metadata struct {
		Name   string            `yaml:"name"`
		Scope  string            `yaml:"scope"`
		Labels map[string]string `yaml:"labels"`
	} `yaml:"metadata"`
	Spec struct {
		Run     int64    `yaml:"run"`
		Target  string   `yaml:"target"`
		Pages   []paPage `yaml:"pages"`
		Summary struct {
			Pages int `yaml:"pages"`
			OK    int `yaml:"ok"`
			Fail  int `yaml:"fail"`
			P0    int `yaml:"p0"`
			P1    int `yaml:"p1"`
			P2    int `yaml:"p2"`
		} `yaml:"summary"`
	} `yaml:"spec"`
}

type paPage struct {
	Route       string           `yaml:"route"`
	Screenshot  string           `yaml:"screenshot"`
	Screenshots []string         `yaml:"screenshots"`
	Verdict     string           `yaml:"verdict"`
	Findings    []map[string]any `yaml:"findings"`
}

// pageAuditRenderer VerifyReport 渲染器（markdown/html + 截图 gallery + verdict-diff）。
type pageAuditRenderer struct {
	g Getter
}

func (p *pageAuditRenderer) Capabilities() Caps {
	return Caps{
		Entry:   "pageaudit-report",
		Kinds:   []string{schemelib.KindVerifyReport},
		Formats: []string{"markdown", "html"},
		Diff:    "verdict",
		Inputs:  []string{"object-yaml"},
		Assets:  "file://",
	}
}

func (p *pageAuditRenderer) Render(ctx context.Context, ref Ref, format string, opts DiffOpts) (*Rendered, error) {
	if format != "markdown" && format != "html" {
		return nil, fmt.Errorf("render: pageaudit-report 不支持 format %q（支持 markdown|html）", format)
	}
	obj, err := p.g.GetRenderObject(ctx, ref.Kind, ref.Scope, ref.Name)
	if err != nil {
		return nil, err
	}
	rep, err := parsePAReport(obj.Content)
	if err != nil {
		return nil, err
	}

	// 截图 gallery：assets 只列 URI 形态（file://<abs>），文件本体走 /v1/assets 受控服务。
	assets := screenshotAssets(rep)

	var prev *paReport
	if opts.Diff == "prev" {
		prev, err = p.prevReport(ctx, rep, ref)
		if err != nil {
			return nil, err
		}
	}

	body := reportMarkdown(rep, prev)
	mime := "text/markdown; charset=utf-8"
	if format == "html" {
		body, mime = mdToSimpleHTML(body), "text/html; charset=utf-8"
	}
	out := &Rendered{Mime: mime, Body: []byte(body), Assets: assets}
	if prev != nil {
		out.DiffFrom = verdictDiff(rep, prev, ref)
	}
	return out, nil
}

// prevReport 同 target 上一版 VerifyReport（spec.run 严格小于当前的最大者；缺席=nil 不算错误——诚实缺席）。
func (p *pageAuditRenderer) prevReport(ctx context.Context, cur *paReport, ref Ref) (*paReport, error) {
	if p.g == nil {
		return nil, nil
	}
	rows, err := p.g.ListRenderObjects(ctx, schemelib.KindVerifyReport, "")
	if err != nil {
		return nil, nil // 清单缺席=diff 诚实缺席，不致命
	}
	bestRun := int64(-1)
	var best *paReport
	for _, o := range rows {
		if o == nil || (o.Scope == ref.Scope && o.Name == ref.Name) {
			continue
		}
		r, perr := parsePAReport(o.Content)
		if perr != nil || cur.Spec.Target == "" || r.Spec.Target != cur.Spec.Target {
			continue
		}
		if r.Spec.Run < cur.Spec.Run && r.Spec.Run > bestRun {
			bestRun, best = r.Spec.Run, r
		}
	}
	return best, nil
}

func parsePAReport(content []byte) (*paReport, error) {
	doc, err := unmarshalYAML(content)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	var rep paReport
	if err := json.Unmarshal(b, &rep); err != nil {
		return nil, fmt.Errorf("render: VerifyReport 形态解析失败: %w", err)
	}
	return &rep, nil
}

func screenshotAssets(rep *paReport) []Asset {
	seen := map[string]bool{}
	var out []Asset
	add := func(path, name string) {
		path = strings.TrimSpace(path)
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		out = append(out, Asset{URI: "file://" + path, Mime: "image/png", Name: name})
	}
	for i, pg := range rep.Spec.Pages {
		add(pg.Screenshot, fmt.Sprintf("%02d-%s", i+1, pg.Route))
		for j, s := range pg.Screenshots {
			add(s, fmt.Sprintf("%02d-%s-%d", i+1, pg.Route, j))
		}
	}
	return out
}

func findingWord(f map[string]any) string {
	sev, _ := f["severity"].(string)
	msg, _ := f["message"].(string)
	title, _ := f["title"].(string)
	if msg == "" {
		msg = title
	}
	return strings.TrimSpace(sev + " " + msg)
}

func reportMarkdown(rep *paReport, prev *paReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Page Audit： %s\n\n", rep.Metadata.Name)
	if rep.Spec.Target != "" {
		fmt.Fprintf(&b, "- 目标： `%s`\n", rep.Spec.Target)
	}
	if rep.Spec.Run > 0 {
		fmt.Fprintf(&b, "- Run： #%d\n", rep.Spec.Run)
	}
	s := rep.Spec.Summary
	fmt.Fprintf(&b, "- 汇总： %d 页（ok=%d fail=%d）P0=%d P1=%d P2=%d\n", s.Pages, s.OK, s.Fail, s.P0, s.P1, s.P2)
	if prev != nil {
		p := prev.Spec.Summary
		fmt.Fprintf(&b, "- 对比上一版 #%d： P0 %d→%d，fail %d→%d\n", prev.Spec.Run, p.P0, s.P0, p.Fail, s.Fail)
	}
	b.WriteString("\n| 页面 | 判定 | findings | 对比 |\n|---|---|---|---|\n")
	prevByRoute := map[string]paPage{}
	if prev != nil {
		for _, pg := range prev.Spec.Pages {
			prevByRoute[pg.Route] = pg
		}
	}
	for _, pg := range rep.Spec.Pages {
		delta := "—"
		if prev != nil {
			if op, ok := prevByRoute[pg.Route]; ok {
				switch {
				case op.Verdict != pg.Verdict:
					delta = fmt.Sprintf("verdict %s→%s", op.Verdict, pg.Verdict)
				case len(op.Findings) != len(pg.Findings):
					delta = fmt.Sprintf("findings %d→%d", len(op.Findings), len(pg.Findings))
				}
			} else {
				delta = "新增页"
			}
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %s |\n", pg.Route, pg.Verdict, len(pg.Findings), delta)
	}
	for _, pg := range rep.Spec.Pages {
		if len(pg.Findings) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n### %s\n\n", pg.Route)
		for _, f := range pg.Findings {
			fmt.Fprintf(&b, "- %s\n", findingWord(f))
		}
	}
	return b.String()
}

func verdictDiff(cur, prev *paReport, ref Ref) map[string]any {
	prevByRoute := map[string]paPage{}
	for _, pg := range prev.Spec.Pages {
		prevByRoute[pg.Route] = pg
	}
	pages := []map[string]any{}
	changed := 0
	for _, pg := range cur.Spec.Pages {
		row := map[string]any{"route": pg.Route, "verdict": pg.Verdict, "findings": len(pg.Findings)}
		if op, ok := prevByRoute[pg.Route]; ok {
			if op.Verdict != pg.Verdict || len(op.Findings) != len(pg.Findings) {
				changed++
				row["prevVerdict"] = op.Verdict
				row["prevFindings"] = len(op.Findings)
			}
		} else {
			changed++
			row["new"] = true
		}
		pages = append(pages, row)
	}
	return map[string]any{
		"mode":    "verdict",
		"against": map[string]any{schemelib.EnvelopeFieldKind: schemelib.KindVerifyReport, "scope": ref.Scope, "run": prev.Spec.Run},
		"changed": changed,
		"pages":   pages,
		"summary": map[string]any{
			"p0":   []int{prev.Spec.Summary.P0, cur.Spec.Summary.P0},
			"fail": []int{prev.Spec.Summary.Fail, cur.Spec.Summary.Fail},
		},
	}
}

// mdToSimpleHTML 极简 markdown→html（标题/表格/列表行的直投影——骨架版不上重渲染器）。
func mdToSimpleHTML(md string) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html><body>\n")
	for _, line := range strings.Split(md, "\n") {
		l := htmlEscape(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(l, "### "):
			b.WriteString("<h3>" + strings.TrimPrefix(l, "### ") + "</h3>\n")
		case strings.HasPrefix(l, "## "):
			b.WriteString("<h2>" + strings.TrimPrefix(l, "## ") + "</h2>\n")
		case strings.HasPrefix(l, "- "):
			b.WriteString("<li>" + strings.TrimPrefix(l, "- ") + "</li>\n")
		case strings.HasPrefix(l, "|"):
			b.WriteString("<div class=\"row\">" + l + "</div>\n")
		case l == "":
			b.WriteString("\n")
		default:
			b.WriteString("<p>" + l + "</p>\n")
		}
	}
	b.WriteString("</body></html>\n")
	return b.String()
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;")
	return r.Replace(s)
}

// ---------------------------------------------------------------- document-diff-reader

// documentDiffRenderer DocumentDiff 判决文档 → markdown 人读稿（spec 字段直投影）。
type documentDiffRenderer struct {
	g Getter
}

func (d *documentDiffRenderer) Capabilities() Caps {
	return Caps{
		Entry:   "document-diff-reader",
		Kinds:   []string{schemelib.KindDocumentDiff},
		Formats: []string{"markdown"},
		Diff:    "none",
		Inputs:  []string{"object-yaml"},
	}
}

func (d *documentDiffRenderer) Render(ctx context.Context, ref Ref, format string, _ DiffOpts) (*Rendered, error) {
	if format != "markdown" {
		return nil, fmt.Errorf("render: document-diff-reader 不支持 format %q（支持 markdown）", format)
	}
	obj, err := d.g.GetRenderObject(ctx, ref.Kind, ref.Scope, ref.Name)
	if err != nil {
		return nil, err
	}
	body, err := renderDocumentDiffMarkdown(obj.Content)
	if err != nil {
		return nil, err
	}
	return &Rendered{Mime: "text/markdown; charset=utf-8", Body: body}, nil
}

func renderDocumentDiffMarkdown(content []byte) ([]byte, error) {
	doc, err := unmarshalYAML(content)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	spec, _ := doc[schemelib.EnvelopeFieldSpec].(map[string]any)
	md, _ := doc[schemelib.EnvelopeFieldMetadata].(map[string]any)
	if name, _ := md["name"].(string); name != "" {
		fmt.Fprintf(&b, "## 改动判决： %s\n\n", name)
	}
	if len(spec) == 0 {
		b.WriteString("（spec 缺席——诚实空投影）\n")
		return []byte(b.String()), nil
	}
	keys := make([]string, 0, len(spec))
	for k := range spec {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := spec[k]
		switch t := v.(type) {
		case string:
			if strings.TrimSpace(t) == "" {
				continue
			}
			fmt.Fprintf(&b, "### %s\n\n%s\n\n", k, strings.TrimRight(t, "\n"))
		case []any:
			if len(t) == 0 {
				continue
			}
			fmt.Fprintf(&b, "### %s\n\n", k)
			for _, item := range t {
				fmt.Fprintf(&b, "- %v\n", item)
			}
			b.WriteString("\n")
		default:
			if t == nil {
				continue
			}
			fmt.Fprintf(&b, "### %s\n\n%v\n\n", k, t)
		}
	}
	return []byte(b.String()), nil
}
