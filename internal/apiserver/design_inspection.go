// design_inspection.go —— #280 设计文档功能巡检核对面（异常/优化/失效三分类 + scope 标注）。
//
// 一条链路：读设计文档 HEAD 正文 → 分 scope 机械核对（全部确定性检查，零臆造）→
// 产出 findings（category ∈ 异常|优化|失效，scope ∈ engine|ui|docs|connector，每条带证据）
// + sectionMarkdown（「功能巡检」节形态——形态对齐 page-audit 审计面）。
//
// 三条纪律（与 internal/pageaudit 同源）：
//  1. 判定必须有证据：每条 finding 记实测形态（链接目标/对象键/报告名）；拿不出证据=不产 finding。
//  2. 不编造：VerifyReport 读不了=跳过该报告（不计入），绝不把「读不到」写成「无异常」。
//  3. 写入走既有草稿闸：sectionMarkdown 由 console 侧 POST /v1/design-docs/draft 落草稿、
//     人审 apply——本面只产稿，不直写 HEAD。
package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// 巡检形态（对齐既有 audit 面：三分类×四 scope）。
const (
	inspCatAbnormal  = "异常" // 功能有异常（审计 fail / 证据缺席）
	inspCatSuggest   = "优化" // 可优化（低严重度发现 / 结构建议）
	inspCatInvalid   = "失效" // 引用失效（文档链接/对象键解析不到）
	inspScopeEngine  = "engine"
	inspScopeUI      = "ui"
	inspScopeDocs    = "docs"
	inspScopeConn    = "connector"
	inspSectionTitle = "功能巡检"
)

// inspFinding 单条巡检发现（JSON 展示 + 写入形态同源）。
type inspFinding struct {
	Category   string `json:"category"`            // 异常|优化|失效
	Scope      string `json:"scope"`               // engine|ui|docs|connector
	Evidence   string `json:"evidence"`            // 实测证据（形态/计数/报告名）
	Suggestion string `json:"suggestion"`          // 建议（写入正文用）
	RefReport  string `json:"refReport,omitempty"` // VerifyReport 对象键（可复核）
}

// inspOrder 分类展示序：异常→优化→失效（形态与 issue #280 验收口径一致）。
var inspOrder = map[string]int{inspCatAbnormal: 0, inspCatSuggest: 1, inspCatInvalid: 2}

// inspLinkRe markdown 链接形态 [text](target)。
var inspLinkRe = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)\)`)

// inspRefRe 显式对象键形态 Kind/scope/name（形态明确的才核对——不猜自然语言）。
var inspRefRe = regexp.MustCompile(`\b(Workflow|ConnectorOps)/[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)?\b`)

// inspMaxReports 单文档巡检搬运的 VerifyReport 上限（低频核对面，防止大清单拖屏）。
const inspMaxReports = 8

// inspDocRefRepo 设计文档跨仓链接识别仓根形态（"repo/path.md"）——文件清单按全路径+文件名双口径解析。
func inspLinkResolves(target string, files []docrepo.File, docRepo, docPath string) bool {
	t := strings.TrimSpace(target)
	if t == "" || strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://") ||
		strings.HasPrefix(t, "#") || strings.HasPrefix(t, "mailto:") {
		return true // 外链/锚点不在核对范围（零臆造：只核文档库内引用）
	}
	t = strings.Split(t, "#")[0]
	if t == "" {
		return true
	}
	// 相对引用（./ ../ 无前缀同名）统一走同目录 Clean 对账；其余按仓根形态。
	if strings.HasPrefix(t, "./") || strings.HasPrefix(t, "../") || !strings.Contains(t, "/") {
		dir := ""
		if i := strings.LastIndex(docPath, "/"); i >= 0 {
			dir = docPath[:i+1]
		}
		resolved := path.Clean(dir + t)
		if strings.HasPrefix(resolved, "..") {
			return true // 目录越界引用不判失效（可能指向仓外挂点——零臆造）
		}
		for _, f := range files {
			if f.Repo == docRepo && (f.Path == resolved || f.Path == t || strings.HasSuffix(f.Path, "/"+t)) {
				return true
			}
		}
		return false
	}
	candidates := map[string]bool{t: true}
	// 仓根形态：首段=仓名
	if parts := strings.SplitN(t, "/", 2); len(parts) == 2 && parts[0] == docRepo {
		candidates[parts[1]] = true
	}
	for c := range candidates {
		for _, f := range files {
			if f.Repo == docRepo && f.Path == c {
				return true
			}
			if f.Repo+"/"+f.Path == c {
				return true
			}
		}
	}
	return false
}

// inspObjectNames 当前对象键集合（"scope/name" 与裸 "name" 双口径；读失败=空集=不判失效）。
func inspObjectNames(ctx context.Context, objects ObjectSource, kind string) map[string]bool {
	if objects == nil {
		return nil
	}
	objs, err := objects.List(ctx, kind, "")
	if err != nil {
		return nil
	}
	set := map[string]bool{}
	for _, o := range objs {
		if o == nil || o.Name == "" {
			continue
		}
		set[o.Name] = true
		set[o.Scope+"/"+o.Name] = true
	}
	return set
}

// inspVerifyReport 单报告搬运投影（spec.summary + spec.pages[].findings 计数）。
type inspVerifyReport struct {
	Name    string `json:"name"`
	Scope   string `json:"scope"`
	Fail    int    `json:"fail"`
	Missing int    `json:"missing"`
	P2      int    `json:"p2"`
	OK      int    `json:"ok"`
}

// inspReadVerifyReports 读 VerifyReport 清单并解 spec。
func inspReadVerifyReports(ctx context.Context, objects ObjectSource) []inspVerifyReport {
	if objects == nil {
		return nil
	}
	objs, err := objects.List(ctx, schemelib.KindVerifyReport, "")
	if err != nil {
		return nil
	}
	sort.Slice(objs, func(i, j int) bool { return objs[i].ResourceVersion > objs[j].ResourceVersion })
	if len(objs) > inspMaxReports {
		objs = objs[:inspMaxReports]
	}
	out := make([]inspVerifyReport, 0, len(objs))
	for _, o := range objs {
		if o == nil {
			continue
		}
		var raw struct {
			Metadata struct {
				Name  string `yaml:"name"`
				Scope string `yaml:"scope"`
			} `yaml:"metadata"`
			Spec struct {
				Summary struct {
					Pages int `yaml:"pages"`
					OK    int `yaml:"ok"`
					Fail  int `yaml:"fail"`
					Miss  int `yaml:"missing"`
					P2    int `yaml:"p2"`
				} `yaml:"summary"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(o.Content, &raw); err != nil {
			continue // 解析不了=跳过（纪律 2：不编造）
		}
		out = append(out, inspVerifyReport{
			Name: raw.Metadata.Name, Scope: raw.Metadata.Scope,
			OK: raw.Spec.Summary.OK, Fail: raw.Spec.Summary.Fail,
			Missing: raw.Spec.Summary.Miss, P2: raw.Spec.Summary.P2,
		})
	}
	return out
}

// designInspectionPayload 巡检核对主投影（纯读——零写面）。
func designInspectionPayload(ctx context.Context, designDocs DesignDocs, objects ObjectSource, repo, path string) (map[string]any, error) {
	doc, err := designDocs.Read(repo, path)
	if err != nil {
		return nil, err
	}
	files, _ := designDocs.List()
	content := ""
	if doc != nil {
		content = doc.ContentStr // docrepo.Doc：正文在 ContentStr（Content 为 json "-" 的落盘字段）
	}
	findings := make([]inspFinding, 0, 8)

	// docs/失效：文档库内链接逐条解析，解析不到=失效（证据=链接目标）。
	seen := map[string]bool{}
	for _, m := range inspLinkRe.FindAllStringSubmatch(content, -1) {
		target := m[2]
		if seen[target] || !strings.Contains(target, ".md") {
			continue
		}
		seen[target] = true
		if !inspLinkResolves(target, files, repo, path) {
			findings = append(findings, inspFinding{
				Category: inspCatInvalid, Scope: inspScopeDocs, Evidence: "链接目标解析不到: " + target,
				Suggestion: "修正或移除失效引用 " + target + "（文档库内在册文件之外）",
			})
		}
	}

	// engine|connector/失效：显式对象键形态 vs 当前对象清点（在册口径双验）。
	for _, ref := range inspRefRe.FindAllString(content, -1) {
		kind := strings.SplitN(ref, "/", 2)[0]
		var set map[string]bool
		scope := inspScopeEngine
		if kind == schemelib.KindConnectorOps {
			scope = inspScopeConn
		}
		set = inspObjectNames(ctx, objects, kind)
		if set == nil {
			continue // 读面缺席/失败=不判失效（纪律 2）
		}
		key := ref[len(kind)+1:] // 去掉 kind 前缀后 = scope/name 或裸 name
		bare := key
		if i := strings.Index(key, "/"); i >= 0 {
			bare = key[i+1:]
		}
		if !set[key] && !set[bare] && !set["global/"+bare] {
			findings = append(findings, inspFinding{
				Category: inspCatInvalid, Scope: scope, Evidence: "对象键当前清点解析不到: " + ref,
				Suggestion: "核对 " + ref + " 是否已更名/下线——设计文档声明与当前对象对账不一致",
			})
		}
	}

	// ui/异常+优化：最新 VerifyReport 搬运（page-audit 面形态同源——fail/missing→异常，P2→优化）。
	reports := inspReadVerifyReports(ctx, objects)
	for _, r := range reports {
		key := "VerifyReport/" + strings.TrimPrefix(r.Scope+"/", "/") + r.Name
		if r.Fail > 0 {
			findings = append(findings, inspFinding{
				Category: inspCatAbnormal, Scope: inspScopeUI,
				Evidence: r.Name + " 审计 fail=" + itoa(r.Fail), RefReport: key,
				Suggestion: "按 " + key + " 的 fail 页逐项修复后重跑 page-audit 复核",
			})
		}
		if r.Missing > 0 {
			findings = append(findings, inspFinding{
				Category: inspCatAbnormal, Scope: inspScopeUI,
				Evidence: r.Name + " 审计 evidence_missing=" + itoa(r.Missing), RefReport: key,
				Suggestion: "证据缺席页不判合格——补渲染面/判定证据后重跑",
			})
		}
		if r.P2 > 0 {
			findings = append(findings, inspFinding{
				Category: inspCatSuggest, Scope: inspScopeUI,
				Evidence: r.Name + " 审计 P2=" + itoa(r.P2), RefReport: key,
				Suggestion: "P2 低严重度发现纳入优化批（不阻塞合入）",
			})
		}
	}

	// docs/优化：功能巡检节缺席=建议写入（本面产出的 sectionMarkdown 即写入形态）。
	if !strings.Contains(content, inspSectionTitle) {
		findings = append(findings, inspFinding{
			Category: inspCatSuggest, Scope: inspScopeDocs,
			Evidence:   "文档正文无「" + inspSectionTitle + "」节",
			Suggestion: "按本面生成的「" + inspSectionTitle + "」节写入（异常/优化/失效三分类 + scope 标注 + 建议）",
		})
	}

	sort.SliceStable(findings, func(i, j int) bool {
		if inspOrder[findings[i].Category] != inspOrder[findings[j].Category] {
			return inspOrder[findings[i].Category] < inspOrder[findings[j].Category]
		}
		return findings[i].Scope < findings[j].Scope
	})

	summary := map[string]int{inspCatAbnormal: 0, inspCatSuggest: 0, inspCatInvalid: 0}
	scopes := map[string]int{inspScopeEngine: 0, inspScopeUI: 0, inspScopeDocs: 0, inspScopeConn: 0}
	for _, f := range findings {
		summary[f.Category]++
		scopes[f.Scope]++
	}
	return map[string]any{
		"repo": repo, "path": path, "sha": doc.Sha,
		"summary":  map[string]any{"counts": summary, "scopes": scopes, "total": len(findings)},
		"findings": findings, "sectionMarkdown": inspectionSectionMarkdown(findings),
		"reports": reports,
	}, nil
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// inspectionSectionMarkdown 「功能巡检」节写入形态（异常/优化/失效三分类 + scope 标注 + 建议）。
// 纯函数——console 测试直投；零发现=「巡检核对未见异常」。
func inspectionSectionMarkdown(findings []inspFinding) string {
	var b strings.Builder
	b.WriteString("## " + inspSectionTitle + "\n\n")
	b.WriteString("巡检口径：异常/优化/失效三分类 × scope 核对（engine/ui/docs/connector）；每条带证据与建议，来源可复核。\n\n")
	if len(findings) == 0 {
		b.WriteString("本轮巡检核对未见异常/失效（引擎在册口径内零命中）；下次功能改动后重跑核对。\n")
		return b.String()
	}
	cur := ""
	for _, f := range findings {
		if f.Category != cur {
			if cur != "" {
				b.WriteString("\n")
			}
			b.WriteString("### " + f.Category + "\n\n")
			cur = f.Category
		}
		b.WriteString("- [" + f.Scope + "] " + f.Suggestion)
		if f.Evidence != "" {
			b.WriteString("（证据：" + f.Evidence + "）")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// registerDesignInspectionRoutes 巡检路由（registerDesignDocRoutes 内调用——同门同闸）。
func registerDesignInspectionRoutes(mux *http.ServeMux, designDocs DesignDocs, objects ObjectSource) {
	mux.HandleFunc("GET /v1/design-docs/inspection/{repo}/{path...}", func(w http.ResponseWriter, r *http.Request) {
		if designDocs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设计文档面未装配（cored 缺 --design-repo）"})
			return
		}
		repo, path := r.PathValue("repo"), r.PathValue("path")
		payload, err := designInspectionPayload(r.Context(), designDocs, objects, repo, path)
		if err != nil {
			writeDesignDocErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, payload)
	})
}
