// Package pageaudit —— 页面审计执行面（nodeExecute builtin 动作 page-audit/run 的实现）。
//
// 一条链路：起渲染面（chrome-headless-shell + CDP）→ 逐路由导航 → 量化指标 + 截图
// → 规则判定（确定性，可复现）+ VLM 判定（视觉，看设计符合度）→ VerifyReport 对象落库。
//
// 三条纪律：
//  1. 判定必须有证据：规则命中记实测数值，VLM 命中记截图里可指认的元素；两样都没有=evidence_missing。
//  2. 不编造：VLM 回执解析不了/超时=该页降级 evidence_missing，不写成 ok。
//  3. 产物可复核：截图落盘留路径（report.pages[].screenshot），报告里只放路径不塞二进制。
package pageaudit

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// 缺省参数（params 可覆盖）。
const (
	DefaultWidth    = 1280
	DefaultHeight   = 900
	DefaultWaitMs   = 1500
	DefaultMaxPages = 40
	// DefaultReadyMinNodes 就绪判据：渲染出的控制台页 DOM 节点数远大于此（实测 1000+），
	// 而「静态资源 401/白屏」只有十几个节点——用数量把「没打开」和「打开了但丑」分开。
	DefaultReadyMinNodes = 60
	DefaultTemplate      = "VerifyReport/global/builtin-verify-report"
	DefaultScope         = "global"
	// OriginLabel 报告对象 labels.core/origin（判定产物来源，可据此筛 page-audit 出的报告）。
	OriginLabel = "page-audit"
	// JudgeCallTimeout VLM 单页判定上限（缺省 15m——词形对齐 workflow.innerSuspendTimeout
	// 的 15min 闸：给足网关瞬态重试+长尾推理的合法窗口；调用上限 ctx 取消仍立即中断）。
	JudgeCallTimeout = 15 * time.Minute
)

// Input 单次审计输入（来自 node params）。
type Input struct {
	BaseURL     string   `json:"baseURL"`
	Routes      []string `json:"routes"`
	Crawl       bool     `json:"crawl"`
	MaxPages    int      `json:"maxPages"`
	WaitMs      int      `json:"waitMs"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	FullPage    bool     `json:"fullPage"`
	ReportName  string   `json:"reportName"`
	Template    string   `json:"template"`
	Run         int64    `json:"run"`
	Target      string   `json:"target"`
	EvidenceDir string   `json:"evidenceDir"`
	Checklist   []string `json:"checklist"`
	NoVLM       bool     `json:"noVLM"`
	// AuthCookie 渲染面鉴权 cookie（"name=value"；控制台静态资源在鉴权网关后时必需）。
	// 空=匿名访问（本机直连部署）；非空=SetCookie 注入后再导航。
	AuthCookie string `json:"authCookie"`
	// AuthSecret 鉴权 cookie 的秘密引用（如 secret:page-audit/console-cookie）——
	// 由装配层解析成 AuthCookie，params 里不落明文。
	AuthSecret string `json:"authSecret"`
	// ReadyMinNodes 就绪判据的 DOM 节点下限（缺省 60）：低于此值=页面没渲染出来
	// （白屏/鉴权失效），一律按导航失败处理，绝不把「打不开」记成「设计不合格」。
	ReadyMinNodes int `json:"readyMinNodes"`
}

// Applier 对象落库面（cored 装配层用 repository.Write 实现；nil=只产出不落库）。
type Applier interface {
	Apply(ctx context.Context, kind, name string, content []byte) error
}

// Deps 执行依赖。
type Deps struct {
	Judge  Judger
	Apply  Applier
	Get    ObjectGetter // 汇总读面（page-audit/triage 读 VerifyReport；nil=汇总显式失败）
	Logf   func(string, ...any)
	Chrome string // 显式 chrome 路径（空=FindChrome）
	// Out verify 输出声明投影（#274：cored 装配层把 scheme.VerifyOutput() 解析注入；
	// nil=包内缺省=现行为面零翻转）。
	Out *OutputDecls
}

// Result 执行结果摘要。
type Result struct {
	Name     string         `json:"name"`
	YAML     []byte         `json:"-"`
	Pages    int            `json:"pages"`
	OK       int            `json:"ok"`
	Fail     int            `json:"fail"`
	Missing  int            `json:"missing"`
	P0       int            `json:"p0"`
	P1       int            `json:"p1"`
	P2       int            `json:"p2"`
	Findings []JudgeFinding `json:"findings"`
	// Done/Total 取消时的部分进度（预算到点 ctx 取消 → nodeExecute-error 回执带
	// progress={done,total} 词形的数据源——triage 判断「预算不足」vs「页面真失败」）。
	// 正常完成时 Done==Total==Pages。
	Done  int  `json:"done"`
	Total int  `json:"total"`
	Cancelled bool `json:"cancelled,omitempty"`
}

// ReportPage 报告单页。
type ReportPage struct {
	Route      string         `yaml:"route"`
	Screenshot string         `yaml:"screenshot,omitempty"`
	Verdict    string         `yaml:"verdict"`
	Findings   []JudgeFinding `yaml:"findings,omitempty"`
}

// ReportSummary 报告汇总。
type ReportSummary struct {
	Pages int `yaml:"pages"`
	OK    int `yaml:"ok"`
	Fail  int `yaml:"fail"`
	P0    int `yaml:"p0"`
	P1    int `yaml:"p1"`
	P2    int `yaml:"p2"`
}

// Report VerifyReport 对象形状（与 core/scheme.yaml 的 kind: VerifyReport 对齐）。
type Report struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name   string            `yaml:"name"`
		Scope  string            `yaml:"scope"`
		Labels map[string]string `yaml:"labels,omitempty"`
	} `yaml:"metadata"`
	Spec struct {
		Run      int64         `yaml:"run"`
		Target   string        `yaml:"target"`
		Template string        `yaml:"template,omitempty"`
		Pages    []ReportPage  `yaml:"pages"`
		Summary  ReportSummary `yaml:"summary"`
	} `yaml:"spec"`
}

// metricsJS 页面量化指标（纯 DOM 计算，零网络；返回对象由 CDP returnByValue 取回）。
const metricsJS = `(function(){
  var vw=window.innerWidth, vh=window.innerHeight;
  var de=document.documentElement, bd=document.body;
  function path(el){var parts=[],n=el,i=0;
    while(n&&n.nodeType===1&&i<4){
      var s=n.tagName.toLowerCase();
      if(n.id){s+='#'+n.id;parts.unshift(s);break;}
      var cls=(n.className&&typeof n.className==='string')?n.className.trim().split(/\s+/).slice(0,2).join('.'):'';
      if(cls)s+='.'+cls;
      parts.unshift(s);n=n.parentElement;i++;}
    return parts.join('>');}
  function vis(el){var r=el.getBoundingClientRect();if(r.width<=0||r.height<=0)return false;
    var cs=getComputedStyle(el);return cs.visibility!=='hidden'&&cs.display!=='none';}
  var out={vw:vw,vh:vh,
    docW:Math.max(de?de.scrollWidth:0,bd?bd.scrollWidth:0),
    docH:Math.max(de?de.scrollHeight:0,bd?bd.scrollHeight:0),
    textLen:((bd&&bd.innerText)||'').replace(/\s+/g,' ').trim().length,
    nodes:document.querySelectorAll('*').length,
    overflowX:[],clipped:[],tinyText:0,
    errors:(window.__auditErrors||[]).slice(0,8).map(function(e){return String(e).slice(0,300);})};
  var all=document.querySelectorAll('*');
  for(var i=0;i<all.length;i++){
    var el=all[i];if(!vis(el))continue;
    var r=el.getBoundingClientRect(),cs=getComputedStyle(el);
    if(r.width>40&&r.right>vw+4&&out.overflowX.length<8)
      out.overflowX.push({sel:path(el),right:Math.round(r.right),w:Math.round(r.width)});
    if(el.children.length===0){
      var t=(el.textContent||'').trim();
      if(t.length>0&&cs.overflowY==='hidden'&&el.scrollHeight>el.clientHeight+2&&out.clipped.length<8)
        out.clipped.push({sel:path(el),sh:el.scrollHeight,ch:el.clientHeight});
      var fs=parseFloat(cs.fontSize)||0;
      if(t.length>0&&fs>0&&fs<10)out.tinyText++;
    }
  }
  return out;
})()`

// errorHookJS 导航前注入：把运行时错误收集到 window.__auditErrors（白屏的第一手证据）。
const errorHookJS = `(function(){
  if(window.__auditErrors)return;
  window.__auditErrors=[];
  window.addEventListener('error',function(e){try{window.__auditErrors.push(String((e&&e.message)||e));}catch(_){}});
  window.addEventListener('unhandledrejection',function(e){try{window.__auditErrors.push('unhandledrejection: '+String(e&&e.reason));}catch(_){}});
})();`

// Metrics 一页的量化指标（CDP 取回）。
type Metrics struct {
	VW        int `json:"vw"`
	VH        int `json:"vh"`
	DocW      int `json:"docW"`
	DocH      int `json:"docH"`
	TextLen   int `json:"textLen"`
	Nodes     int `json:"nodes"`
	OverflowX []struct {
		Sel   string `json:"sel"`
		Right int    `json:"right"`
		W     int    `json:"w"`
	} `json:"overflowX"`
	Clipped []struct {
		Sel string `json:"sel"`
		SH  int    `json:"sh"`
		CH  int    `json:"ch"`
	} `json:"clipped"`
	TinyText int      `json:"tinyText"`
	Errors   []string `json:"errors"`
}

// RuleFindings 确定性判定（不看模型：白屏、横向溢出、文字裁切、字体过小——可复现）。
func RuleFindings(m Metrics) []JudgeFinding {
	var out []JudgeFinding
	if m.TextLen < 40 && m.Nodes < 60 {
		out = append(out, JudgeFinding{
			Dimension: "empty-state", Severity: "P0",
			What:       "页面几乎无内容（疑似白屏或渲染失败）",
			Evidence:   fmt.Sprintf("可见文本 %d 字符，DOM 节点 %d，文档尺寸 %dx%d", m.TextLen, m.Nodes, m.DocW, m.DocH),
			DesignRef:  "rule/rule_ux.md#R-UX-4",
			Acceptance: "页面首屏渲染出主内容（可见文本 > 200 字符），无 JS 未捕获错误",
		})
	}
	if m.DocW > m.VW+8 {
		ev := fmt.Sprintf("文档宽 %d > 视口宽 %d（横向溢出 %dpx）", m.DocW, m.VW, m.DocW-m.VW)
		if len(m.OverflowX) > 0 {
			ev += "；最宽元素 " + m.OverflowX[0].Sel + " 右边界 " + fmt.Sprint(m.OverflowX[0].Right)
		}
		out = append(out, JudgeFinding{
			Dimension: "overflow", Severity: "P1",
			What:       "页面横向溢出（出现横向滚动条/内容出屏）",
			Evidence:   ev,
			DesignRef:  "rule/rule_ux.md#R-UX-11",
			Acceptance: "文档宽 ≤ 视口宽（1280 下无横向滚动）",
		})
	}
	if len(m.Clipped) > 0 {
		out = append(out, JudgeFinding{
			Dimension: "clip", Severity: "P2",
			What:       fmt.Sprintf("%d 处文字被容器裁切（内容放不下且不可见溢出）", len(m.Clipped)),
			Evidence:   fmt.Sprintf("首例 %s：scrollHeight %d > clientHeight %d", m.Clipped[0].Sel, m.Clipped[0].SH, m.Clipped[0].CH),
			DesignRef:  "rule/rule_ux.md#R-UX-11",
			Acceptance: "文本节点不被裁切（或折行/可展开）",
		})
	}
	if m.TinyText > 3 {
		out = append(out, JudgeFinding{
			Dimension: "density", Severity: "P2",
			What:       fmt.Sprintf("%d 处文字小于 10px（密度过高，可读性差）", m.TinyText),
			Evidence:   fmt.Sprintf("font-size < 10px 的文本节点 %d 个", m.TinyText),
			DesignRef:  "rule/rule_ux.md#R-UX-11",
			Acceptance: "正文最小字号 ≥ 11px（次级标注 ≥ 10px）",
		})
	}
	if len(m.Errors) > 0 {
		out = append(out, JudgeFinding{
			Dimension: "runtime-error", Severity: "P1",
			What:       fmt.Sprintf("页面运行时报错 %d 条", len(m.Errors)),
			Evidence:   strings.Join(m.Errors[:min(3, len(m.Errors))], " | "),
			DesignRef:  "rule/rule_ux.md#R-UX-4",
			Acceptance: "控制台无未捕获 JS 错误",
		})
	}
	return out
}

// Run 执行一次审计（同步；返回报告对象 + 落盘截图路径）。
func Run(ctx context.Context, in Input, deps Deps) (Result, error) {
	logf := deps.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	// ① 参数归一（缺省值集中在这里，别散落到下游）。
	if in.Width <= 0 {
		in.Width = DefaultWidth
	}
	if in.Height <= 0 {
		in.Height = DefaultHeight
	}
	if in.WaitMs <= 0 {
		in.WaitMs = DefaultWaitMs
	}
	if in.MaxPages <= 0 {
		in.MaxPages = DefaultMaxPages
	}
	if in.ReadyMinNodes <= 0 {
		in.ReadyMinNodes = DefaultReadyMinNodes
	}
	// 报告名/模板：params 显式 > scheme verify 声明（Deps.Out）> 包内缺省（#274 单点优先级）。
	if in.Template == "" {
		if d := deps.Out; d != nil && d.HasTemplate {
			in.Template = d.ReportTemplate // 显式空串=声明不写 template 字段（形状面留白）
		} else {
			in.Template = DefaultTemplate
		}
	}
	if in.ReportName == "" {
		in.ReportName = deps.Out.ReportNameOr("", in.Run)
	}
	if in.EvidenceDir == "" {
		in.EvidenceDir = filepath.Join(os.TempDir(), "page-audit")
	}
	if in.Target == "" {
		in.Target = in.BaseURL
	}
	if strings.TrimSpace(in.BaseURL) == "" && len(in.Routes) == 0 {
		return Result{}, fmt.Errorf("page-audit 缺 baseURL（没有可审计的渲染面）")
	}
	dir := filepath.Join(in.EvidenceDir, in.ReportName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Result{}, fmt.Errorf("截图目录创建失败（%s）: %w", dir, err)
	}

	b, err := Launch(ctx, LaunchOptions{ExecPath: deps.Chrome, Width: in.Width, Height: in.Height, MinNodes: in.ReadyMinNodes})
	if err != nil {
		return Result{}, err
	}
	defer b.Close()
	if in.AuthCookie != "" {
		if err := b.SetCookie(ctx, in.AuthCookie, in.BaseURL); err != nil {
			return Result{}, fmt.Errorf("鉴权 cookie 注入失败: %w", err)
		}
		logf("page-audit 已注入鉴权 cookie（name=%s）", strings.SplitN(in.AuthCookie, "=", 2)[0])
	}
	logf("page-audit 渲染面已起 width=%d height=%d", in.Width, in.Height)

	// ② 注入错误钩子（后续所有导航共享）。
	var added struct {
		Identifier string `json:"identifier"`
	}
	if err := b.conn.call(ctx, b.session, "Page.addScriptToEvaluateOnNewDocument",
		map[string]any{"source": errorHookJS}, &added); err != nil {
		logf("page-audit 错误钩子注入失败（继续——白屏证据缺一路）: %v", err)
	}

	// ③ 路由清单：显式声明优先；空且 crawl=抓控制台自身的站内跳转（[data-go] / #/ 链接）。
	routes := normalizeRoutes(in.Routes)
	if len(routes) == 0 && in.Crawl {
		if err := b.Navigate(ctx, in.BaseURL, time.Duration(in.WaitMs)*time.Millisecond); err != nil {
			return Result{}, err
		}
		var crawled []string
		if err := b.EvalJSON(ctx, crawlRoutesJS, &crawled); err != nil {
			return Result{}, fmt.Errorf("路由抓取失败: %w", err)
		}
		routes = normalizeRoutes(crawled)
	}
	if len(routes) == 0 {
		return Result{}, fmt.Errorf("page-audit 路由清单为空（routes 未声明且 crawl 没抓到站内入口）")
	}
	if len(routes) > in.MaxPages {
		logf("page-audit 路由超出上限（%d > %d）——取前 %d 条", len(routes), in.MaxPages, in.MaxPages)
		routes = routes[:in.MaxPages]
	}
	logf("page-audit 路由清单 %d 条: %s", len(routes), strings.Join(routes, " "))

	// ④ 逐页：导航 → 指标 → 截图 → 规则判定 → VLM 判定。
	report := Report{APIVersion: "core/v1", Kind: "VerifyReport"}
	report.Metadata.Name = in.ReportName
	report.Metadata.Scope = DefaultScope
	report.Metadata.Labels = map[string]string{"core/origin": OriginLabel}
	report.Spec.Run = in.Run
	report.Spec.Target = in.Target
	report.Spec.Template = in.Template
	res := Result{Name: in.ReportName, Total: len(routes)}

	for i, route := range routes {
		if ctx.Err() != nil {
			// 预算到点（调用上限 ctx 取消）：带「已完成 N/M 页」的部分进度失败返回——
			// 截图已在 evidence 目录留档，不浪费；回执词形含 progress={done,total}，
			// 让 run 在预算内自报失败收敛（不等 sweep 兜底粗杀）。
			res.Total = len(routes)
			res.Cancelled = true
			return res, fmt.Errorf("%w——page-audit 预算到点 ctx 取消（progress={done:%d,total:%d}，已完成页截图留档 %s，不等 sweep）",
				ctx.Err(), res.Pages, len(routes), dir)
		}
		url := absURL(in.BaseURL, route)
		page := ReportPage{Route: route}
		if err := b.Navigate(ctx, url, time.Duration(in.WaitMs)*time.Millisecond); err != nil {
			page.Verdict = "evidence_missing"
			page.Findings = []JudgeFinding{{
				Dimension: "navigation", Severity: "P1",
				What: "页面打不开", Evidence: err.Error(),
				DesignRef: "rule/rule_ux.md#R-UX-4", Acceptance: "路由可直达且渲染完成",
			}}
			report.Spec.Pages = append(report.Spec.Pages, page)
			countPage(&res, page) // summary 与 pages 同源：导航失败也占一页（pages=len(pages)）
			logf("page-audit 第 %d 页导航失败 %s: %v", i+1, route, err)
			continue
		}
		var m Metrics
		if err := b.EvalJSON(ctx, metricsJS, &m); err != nil {
			logf("page-audit 第 %d 页指标采集失败 %s: %v", i+1, route, err)
			m = Metrics{VW: in.Width, VH: in.Height, TextLen: -1} // -1=指标缺席，不误判白屏
		}
		png, serr := b.Screenshot(ctx, in.Width, in.Height, in.FullPage)
		if serr == nil && len(png) > 0 {
			name := fmt.Sprintf("%02d-%s.png", i+1, slug(route))
			path := filepath.Join(dir, name)
			if werr := os.WriteFile(path, png, 0o644); werr == nil {
				page.Screenshot = path
			} else {
				logf("page-audit 截图落盘失败（%s）: %v", path, werr)
			}
		} else if serr != nil {
			logf("page-audit 第 %d 页截图失败 %s: %v", i+1, route, serr)
		}

		ruleF := []JudgeFinding{}
		if m.TextLen >= 0 {
			ruleF = RuleFindings(m)
		}
		vlmVerdict := "evidence_missing"
		var vlmF []JudgeFinding
		if !in.NoVLM && deps.Judge != nil && len(png) > 0 {
			sys, user := JudgePrompt(route, metricsJSON(m), in.Checklist)
			// VLM 单页判定用派生 ctx：随调用上限取消立即中断（预算到点不再等一页判完），
			// 但自带独立上限 JudgeCallTimeout——对齐既有 15min 闸词形（workflow.innerSuspendTimeout），
			// 不误杀网关瞬态重试/长尾推理的合法窗口（单页判定不被整场预算缩到秒级）。
			jctx, jcancel := context.WithTimeout(ctx, JudgeCallTimeout)
			out, jerr := deps.Judge.Judge(jctx, sys, user, []string{base64.StdEncoding.EncodeToString(png)})
			jcancel()
			if jerr != nil {
				logf("page-audit 第 %d 页 VLM 判定失败 %s: %v", i+1, route, jerr)
			} else if v, perr := ParseVerdict(out); perr != nil {
				logf("page-audit 第 %d 页 VLM 回执不合规 %s: %v", i+1, route, perr)
			} else {
				vlmVerdict = v.Verdict
				vlmF = v.Findings
			}
		}
		page.Findings = append(ruleF, vlmF...)
		switch {
		case len(page.Findings) > 0:
			page.Verdict = "fail"
		case vlmVerdict == "ok":
			page.Verdict = "ok"
		default:
			page.Verdict = "evidence_missing"
		}
		report.Spec.Pages = append(report.Spec.Pages, page)
		countPage(&res, page)
		res.Done = res.Pages
		logf("page-audit 第 %d/%d 页 %s → %s（规则 %d 条 / VLM %d 条）", i+1, len(routes), route, page.Verdict, len(ruleF), len(vlmF))
	}

	report.Spec.Summary = ReportSummary{Pages: res.Pages, OK: res.OK, Fail: res.Fail, P0: res.P0, P1: res.P1, P2: res.P2}
	buf, err := yaml.Marshal(report)
	if err != nil {
		return res, fmt.Errorf("报告 YAML 组装失败: %w", err)
	}
	res.YAML = buf
	if deps.Out != nil && !deps.Out.ReportWriteFace() {
		// #274 声明面：report.write=false——只产出不落库（产物 YAML 随回执可见，
		// 文档面留痕由声明关断，不报错）。
		logf("page-audit 报告声明不落库（verify.report.write=false）%s（pages=%d）", report.Metadata.Name, res.Pages)
		return res, nil
	}
	if deps.Apply != nil {
		if err := deps.Apply.Apply(ctx, "VerifyReport", report.Metadata.Name, buf); err != nil {
			return res, fmt.Errorf("VerifyReport 落库失败（%s）: %w", report.Metadata.Name, err)
		}
		logf("page-audit 报告已落库 %s（pages=%d ok=%d fail=%d p0=%d p1=%d p2=%d）",
			report.Metadata.Name, res.Pages, res.OK, res.Fail, res.P0, res.P1, res.P2)
	}
	return res, nil
}

// countPage 单页计数（summary 与 pages 同源的唯一入口——成功页与导航失败页共用，
// 防「pages 列表 1 条、summary.pages=0」这类两本账）。
func countPage(res *Result, page ReportPage) {
	res.Pages++
	res.Done = res.Pages // 部分进度账与 pages 同源（取消回执 progress={done,total} 的 done）
	switch page.Verdict {
	case "ok":
		res.OK++
	case "fail":
		res.Fail++
	default:
		res.Missing++
	}
	for _, f := range page.Findings {
		switch f.Severity {
		case "P0":
			res.P0++
		case "P1":
			res.P1++
		default:
			res.P2++
		}
		res.Findings = append(res.Findings, f)
	}
}

// metricsJSON 指标 → 提示词输入（只给判定需要的字段，不去塞全部 DOM 噪声）。
func metricsJSON(m Metrics) string {
	if m.TextLen < 0 {
		return "（指标采集失败——只按截图判）"
	}
	buf, _ := yaml.Marshal(map[string]any{
		"视口":       fmt.Sprintf("%dx%d", m.VW, m.VH),
		"文档尺寸":     fmt.Sprintf("%dx%d", m.DocW, m.DocH),
		"可见文本字符":   m.TextLen,
		"DOM节点":    m.Nodes,
		"横向溢出元素":   m.OverflowX,
		"被裁切文本":    m.Clipped,
		"小于10px文本": m.TinyText,
		"运行时报错":    m.Errors,
	})
	return string(buf)
}

// absURL 路由 → 绝对 URL（hash 路由拼接；绝对 URL 原样）。
func absURL(base, route string) string {
	r := strings.TrimSpace(route)
	if strings.HasPrefix(r, "http://") || strings.HasPrefix(r, "https://") {
		return r
	}
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	switch {
	case strings.HasPrefix(r, "#"):
		if b == "" {
			return r
		}
		return b + "/" + r
	case b == "":
		return r
	default:
		return b + "/#" + r
	}
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// slug 路由 → 文件名（稳定可读；空=root）。
func slug(route string) string {
	s := strings.ToLower(route)
	s = strings.TrimPrefix(s, "#/")
	s = strings.TrimPrefix(s, "/")
	s = slugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return "root"
	}
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

// normalizeRoutes 去空、去重、保序（同一路由只审一次）。
func normalizeRoutes(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, r := range in {
		r = strings.TrimSpace(r)
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	return out // 保序：审计顺序=清单顺序（不排序，报告可对照页面清单逐条读）
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func base64Decode(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }
