// Package pageaudit —— 页面审计执行面（nodeExecute builtin 动作 page-audit/run 的实现）。
//
// 一条链路：起渲染面（chrome-headless-shell + CDP）→ 逐路由导航 → 量化指标 + 截图
// → 规则判定（确定性，可复现）+ VLM 判定（视觉，看设计符合度）→ VerifyReport 对象入库。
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

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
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
	// JudgeCallTimeout VLM 单页判定上限（缺省 15m——形态对齐 workflow.innerSuspendTimeout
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
	// AuditAuth 审计会话认证声明位（#390）：{tokenRef: secret:...} 引用式——装配层解析成
	// AuthCookie；整体缺席=取运行实例自身 bootstrap token（本机审计本机，天然有权）。
	AuditAuth *AuditAuthSpec `json:"auditAuth,omitempty"`
	// AuthCookie 渲染面鉴权 cookie（"name=value"；控制台静态资源在鉴权网关后时必需）。
	// 空=匿名访问（本机直连部署）；非空=SetCookie 注入后再导航。
	AuthCookie string `json:"authCookie"`
	// AuthSecret 鉴权 cookie 的秘密引用（如 secret:page-audit/console-cookie）——
	// 由装配层解析成 AuthCookie，params 里不落明文。
	AuthSecret string `json:"authSecret"`
	// ReadyMinNodes 就绪判据的 DOM 节点下限（缺省 60）：低于此值=页面没渲染出来
	// （白屏/鉴权失效），一律按导航失败处理，绝不把「打不开」记成「设计不合格」。
	ReadyMinNodes int `json:"readyMinNodes"`
	// Flows 流程级多屏审计动线清单（#327 盲区 2：按导航序列多屏截图+每屏指标送判定面）。
	Flows []FlowSpec `json:"flows,omitempty"`
	// ServerStates 显式按路由注入的服务端引擎状态（#327 盲区 3：优先于 Deps.State 实时查询；
	// 便于测试与回放指定 run 快照，生产运行时可由 Deps.State 实时读取）。
	ServerStates map[string]*ServerState `json:"serverStates,omitempty"`
	// AuditKind 审计面形态（#328）：visual|functional|both，缺省 both。
	// visual=仅视觉判据；functional=状态一致性/动线可达/空态密度三判据 + 动线多屏；
	// both=两类全跑（既有调用方不传此参数→行为与 #327 一致，visual 审计零回归）。
	AuditKind string `json:"auditKind,omitempty"`
	// NavSequence 功能审计动线脚本（#328）：{route, expectState, expectActions} 逐屏序列。
	// 归一后映射为 Flows（expectState→FlowStep.Expect，expectActions 并入期望文案），
	// 供 functional/both 审计按序多屏截图。
	NavSequence []NavStep `json:"navSequence,omitempty"`
	// StateProbe 要注入 metrics 的引擎侧状态键（#328）：suspendWhy/grantEvents/
	// pendingApprovals/nodeReached 等。空=注入全部（#327 既有口径）。
	StateProbe []string `json:"stateProbe,omitempty"`
}

// Applier 对象入库面（cored 装配层用 repository.Write 实现；nil=只产出不入库）。
type Applier interface {
	Apply(ctx context.Context, kind, name string, content []byte) error
}

// Deps 执行依赖。
type Deps struct {
	Judge  Judger
	Apply  Applier
	Get    ObjectGetter        // 汇总读面（page-audit/triage 读 VerifyReport；nil=汇总显式失败）
	State  ServerStateProvider // 引擎侧状态查询面（#327 盲区 3：run 挂起原因/放行事件/待审批数/节点到达数）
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
	// progress={done,total} 形态的数据源——triage 判断「预算不足」vs「页面真失败」）。
	// 正常完成时 Done==Total==Pages。
	Done      int  `json:"done"`
	Total     int  `json:"total"`
	Cancelled bool `json:"cancelled,omitempty"`
}

// ReportPage 报告单页（或流程级多屏动线条目——单页省略 flow/steps/screenshots 零翻转）。
type ReportPage struct {
	Route       string         `yaml:"route"`
	Screenshot  string         `yaml:"screenshot,omitempty"`
	Screenshots []string       `yaml:"screenshots,omitempty"`
	Flow        string         `yaml:"flow,omitempty"`
	Steps       []string       `yaml:"steps,omitempty"`
	Verdict     string         `yaml:"verdict"`
	Findings    []JudgeFinding `yaml:"findings,omitempty"`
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
// #327 扩展：采 UI 挂起态展示形态、审批/处理入口可达性、可见未折叠空态区块数与面积占比。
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
    uiSuspended:false,uiStatusLabel:'',hasApprovalEntry:false,emptyBlocks:0,emptyAreaRatio:0,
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
  var suspRe=/(^|\b)(suspended|awaitingapproval)(\b|$)|已挂起|挂起中|^挂起$|待审批|等待审批/i;
  var negRe=/已批准|已放行|不挂起|无需审批/;
  var stEls=document.querySelectorAll('[data-status],.chip,.pill,.badge,.status,.wf-status,.run-status,.hero-status,.dh-sub,h1,h2');
  for(var j=0;j<stEls.length;j++){
    var se=stEls[j];if(!vis(se))continue;
    var ds=(se.getAttribute('data-status')||'').trim();
    var stxt=(se.innerText||se.textContent||'').replace(/\s+/g,' ').trim();
    if(ds&&suspRe.test(ds)&&!negRe.test(stxt)){out.uiSuspended=true;out.uiStatusLabel=ds;break;}
    if(stxt.length>0&&stxt.length<=48&&suspRe.test(stxt)&&!negRe.test(stxt)){out.uiSuspended=true;out.uiStatusLabel=stxt;break;}
  }
  var actRe=/去审批|去处理这条审批|去处理审批|处理审批|批准|人工介入|\bapprove\b/i;
  var actEls=document.querySelectorAll('[data-go],a[href],button,[role="button"],.ref-chip,.click');
  for(var k=0;k<actEls.length;k++){
    var ae=actEls[k];if(!vis(ae)||ae.disabled)continue;
    var go=(ae.getAttribute('data-go')||'').toLowerCase();
    var href=(ae.getAttribute('href')||'').toLowerCase();
    var atxt=(ae.innerText||ae.textContent||'').replace(/\s+/g,' ').trim();
    if(go.indexOf('approvals')>=0||go.indexOf('approval/')>=0||href.indexOf('approvals')>=0||href.indexOf('approval/')>=0||actRe.test(atxt)){
      out.hasApprovalEntry=true;break;
    }
  }
  var empSeen=[], empArea=0;
  var empSel='.empty,.tl-empty,.empty-box,.empty-state,[data-empty]';
  var empEls=document.querySelectorAll(empSel);
  for(var m=0;m<empEls.length;m++){
    var ee=empEls[m];if(!vis(ee))continue;
    if(ee.parentElement&&ee.parentElement.closest&&ee.parentElement.closest(empSel))continue;
    empSeen.push(ee);
  }
  var cardBs=document.querySelectorAll('.card-b');
  var emptyTxtRe=/^(暂无|尚无|无相关|没有|空态|no data|empty)/i;
  for(var c=0;c<cardBs.length;c++){
    var cb=cardBs[c];if(!vis(cb))continue;
    if(cb.querySelector(empSel))continue;
    var ct=(cb.innerText||cb.textContent||'').replace(/\s+/g,' ').trim();
    if(ct.length>0&&ct.length<=60&&emptyTxtRe.test(ct))empSeen.push(cb);
  }
  out.emptyBlocks=empSeen.length;
  for(var e=0;e<empSeen.length;e++){
    var er=empSeen[e].getBoundingClientRect();
    var iw=Math.max(0,Math.min(er.right,vw)-Math.max(er.left,0));
    var ih=Math.max(0,Math.min(er.bottom,vh)-Math.max(er.top,0));
    empArea+=iw*ih;
  }
  if(vw>0&&vh>0)out.emptyAreaRatio=Math.min(1,Math.round((empArea/(vw*vh))*1000)/1000);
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
	TinyText         int          `json:"tinyText"`
	Errors           []string     `json:"errors"`
	UISuspended      bool         `json:"uiSuspended,omitempty"`
	UIStatusLabel    string       `json:"uiStatusLabel,omitempty"`
	HasApprovalEntry bool         `json:"hasApprovalEntry,omitempty"`
	EmptyBlocks      int          `json:"emptyBlocks,omitempty"`
	EmptyAreaRatio   float64      `json:"emptyAreaRatio,omitempty"`
	Server           *ServerState `json:"server,omitempty"`
}

// RuleFindings 确定性判定（不看模型：白屏、横向溢出、文字裁切、字体过小、运行时报错、
// 以及 #327 状态一致性/审批动线可达性/空态洪水——全可复现）。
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
	// #328 R-UX-15 状态一致性：服务端已发生放行事件（如 grant-memory/ApprovalGranted）且无待审批项，
	// 但 UI 仍显示挂起（suspended）→ 报 state-consistency（P0，与 R-UX-16 并列两条 P0）。
	if m.Server != nil && m.UISuspended && m.Server.HasReleaseEvent() &&
		(m.Server.PendingApprovals == 0 || (m.Server.Status != "" && !strings.EqualFold(m.Server.Status, "suspended"))) {
		uiLbl := strings.TrimSpace(m.UIStatusLabel)
		if uiLbl == "" {
			uiLbl = "suspended"
		}
		out = append(out, JudgeFinding{
			Dimension:  "state-consistency",
			Severity:   "P0", // #328 判据权威：R-UX-15 违反=P0（与「已放行仍显示挂起」并列 28368 两条 P0）
			What:       "UI 状态与服务端事实不一致：已放行仍显示挂起（suspended）",
			Evidence:   fmt.Sprintf("页面展示状态 %q，但服务端 %s", uiLbl, formatServerStateEvidence(m.Server)),
			DesignRef:  "rule/rule_ux.md#R-UX-15",
			Acceptance: "已通过 grant-memory 或审批放行的 run 页面状态与服务端实时事实一致，不再显示可人工介入的 suspended 挂起态",
		})
	}
	// #327 R-UX-16 审批/操作动线可达性：挂起态/待人工处理页无审批入口 → 主操作不可达，强制 P0。
	needApprovalEntry := (m.UISuspended && !m.Server.IsAutoWorkerSuspend()) || (m.Server != nil && m.Server.NeedsHumanAction())
	if needApprovalEntry && !m.HasApprovalEntry {
		ev := "页面处于挂起/待处理态，但未检测到可见审批处理入口或深链（如「去审批 →」/#/approvals/<run>）"
		if m.Server != nil {
			ev += "；服务端 " + formatServerStateEvidence(m.Server)
		}
		out = append(out, JudgeFinding{
			Dimension:  "action-reachability",
			Severity:   "P0",
			What:       "主操作不可达：挂起态页面无审批入口",
			Evidence:   ev,
			DesignRef:  "rule/rule_ux.md#R-UX-16",
			Acceptance: "挂起态页面首屏提供直接可达的审批/处理入口或深链（#/approvals/<run>），点击可进入处理闭环",
		})
	}
	// #327 R-UX-17 空态密度与折叠：空态洪水类至少 P1，不得降级为 P2。
	if m.EmptyBlocks >= 3 || (m.EmptyBlocks >= 2 && m.EmptyAreaRatio >= 0.35) {
		out = append(out, JudgeFinding{
			Dimension:  "empty-state",
			Severity:   "P1",
			What:       fmt.Sprintf("页面出现空态洪水（%d 个未折叠空态区块挤压主信息）", m.EmptyBlocks),
			Evidence:   fmt.Sprintf("可见未折叠空态区块 %d 个，空态视口占比 %.0f%%（视口 %dx%d）", m.EmptyBlocks, m.EmptyAreaRatio*100, m.VW, m.VH),
			DesignRef:  "rule/rule_ux.md#R-UX-17",
			Acceptance: "次级空区块折叠为紧凑计数摘要或内联弱化，首屏未折叠空态区块 ≤ 2 且空态占比 < 35%",
		})
	}
	return out
}

// saveScreenshot captures the current viewport/page and persists it before any
// verdict is reported. A UI acceptance page without a persisted screenshot is
// incomplete evidence, even if the rules and VLM would otherwise pass.
func saveScreenshot(ctx context.Context, b *Browser, dir, name string, in Input) ([]byte, string, error) {
	png, err := b.Screenshot(ctx, in.Width, in.Height, in.FullPage)
	if err != nil {
		return nil, "", err
	}
	if len(png) == 0 {
		return nil, "", fmt.Errorf("浏览器页面截图为空")
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, png, 0o644); err != nil {
		return png, "", fmt.Errorf("浏览器页面截图落盘失败: %w", err)
	}
	return png, path, nil
}

func missingScreenshotFinding(route string, err error) JudgeFinding {
	detail := "浏览器未产生可保存的页面截图"
	if err != nil {
		detail += "：" + err.Error()
	}
	if route != "" {
		detail = "页面 " + route + "：" + detail
	}
	return JudgeFinding{
		Dimension:  "evidence",
		Severity:   "P1",
		What:       "缺少浏览器页面截图",
		Evidence:   detail,
		DesignRef:  "rule/rule_ux.md#R-UX-4",
		Acceptance: "UI 验收每个已打开的页面必须留存浏览器页面截图，作为可复核的视觉与功能证据",
	}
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
	// #328 功能性审计：auditKind 缺省 both（既有调用零回归）；navSequence 仅 functional/both 生效。
	in.AuditKind = normalizeAuditKind(in.AuditKind)
	if in.AuditKind != "visual" {
		in.Flows = navSequenceToFlows(in)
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
	// 2026-12-17：声明面（scheme runtime.pageAudit.evidenceDir）支持 ~ 前缀——展开为用户
	// 家目录（与 ghIssueWatch.seenPath 同口径；R-PUB-1 lint 拦 /home/ 形态，声明面用 ~ 表达）。
	if strings.HasPrefix(in.EvidenceDir, "~") {
		if home, herr := os.UserHomeDir(); herr == nil {
			in.EvidenceDir = filepath.Join(home, strings.TrimPrefix(in.EvidenceDir, "~"))
		}
	}
	if in.Target == "" {
		in.Target = in.BaseURL
	}
	if strings.TrimSpace(in.BaseURL) == "" && len(in.Routes) == 0 && len(in.Flows) == 0 {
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
	// auditKind=functional 且已声明 navSequence/flows 时跳过站内视觉路由抓取，聚焦功能动线。
	routes := normalizeRoutes(in.Routes)
	if len(routes) == 0 && in.Crawl && !(in.AuditKind == AuditKindFunctional && len(in.Flows) > 0) {
		if err := b.Navigate(ctx, in.BaseURL, time.Duration(in.WaitMs)*time.Millisecond); err != nil {
			return Result{}, err
		}
		var crawled []string
		if err := b.EvalJSON(ctx, crawlRoutesJS, &crawled); err != nil {
			return Result{}, fmt.Errorf("路由抓取失败: %w", err)
		}
		routes = normalizeRoutes(crawled)
	}
	if len(routes) == 0 && len(in.Flows) == 0 {
		return Result{}, fmt.Errorf("page-audit 路由清单为空（routes 未声明且 crawl 没抓到站内入口）")
	}
	if len(routes) > in.MaxPages {
		logf("page-audit 路由超出上限（%d > %d）——取前 %d 条", len(routes), in.MaxPages, in.MaxPages)
		routes = routes[:in.MaxPages]
	}
	logf("page-audit 路由清单 %d 条 + 动线 %d 条: %s", len(routes), len(in.Flows), strings.Join(routes, " "))

	// ④ 逐页：导航 → 指标+服务端状态注入 → 截图 → 规则判定 → VLM 判定。
	report := Report{APIVersion: "core/v1", Kind: schemelib.KindVerifyReport}
	report.Metadata.Name = in.ReportName
	report.Metadata.Scope = DefaultScope
	report.Metadata.Labels = map[string]string{"core/origin": OriginLabel}
	report.Spec.Run = in.Run
	report.Spec.Target = in.Target
	report.Spec.Template = in.Template
	totalTargets := len(routes) + len(in.Flows)
	res := Result{Name: in.ReportName, Total: totalTargets}

	for i, route := range routes {
		if ctx.Err() != nil {
			// 预算到点（调用上限 ctx 取消）：带「已完成 N/M 页」的部分进度失败返回——
			// 截图已在 evidence 目录留档，不浪费；回执形态含 progress={done,total}，
			// 让 run 在预算内自报失败收敛（不等 sweep 兜底粗杀）。
			res.Total = totalTargets
			res.Cancelled = true
			return res, fmt.Errorf("%w——page-audit 预算到点 ctx 取消（progress={done:%d,total:%d}，已完成页截图留档 %s，不等 sweep）",
				ctx.Err(), res.Pages, totalTargets, dir)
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
		// #390 登录页探测：认证闸拦下匿名渲染面 → 显式「缺认证凭据（401）」形态，
		// 不落「页面几乎无内容」的白屏歧义判负。
		if lp := b.ProbeLogin(ctx); lp.Login {
			page.Verdict = "fail"
			page.Findings = []JudgeFinding{AuthMissingFinding(route, lp.LoginEvidence())}
			_, shotPath, shotErr := saveScreenshot(ctx, b, dir, fmt.Sprintf("%02d-%s.png", i+1, slug(route)), in)
			if shotErr == nil {
				page.Screenshot = shotPath
			} else {
				logf("page-audit 登录页截图失败 %s: %v", route, shotErr)
				page.Findings = append(page.Findings, missingScreenshotFinding(route, shotErr))
			}
			report.Spec.Pages = append(report.Spec.Pages, page)
			countPage(&res, page)
			logf("page-audit 第 %d 页 %s → 认证失败（登录页命中）", i+1, route)
			continue
		}
		var m Metrics
		if err := b.EvalJSON(ctx, metricsJS, &m); err != nil {
			logf("page-audit 第 %d 页指标采集失败 %s: %v", i+1, route, err)
			m = Metrics{VW: in.Width, VH: in.Height, TextLen: -1} // -1=指标缺席，不误判白屏
		}
		if in.AuditKind != AuditKindVisual {
			m.Server = resolveServerState(ctx, route, in, deps, logf)
		}
		name := fmt.Sprintf("%02d-%s.png", i+1, slug(route))
		png, shotPath, shotErr := saveScreenshot(ctx, b, dir, name, in)
		if shotErr == nil {
			page.Screenshot = shotPath
		} else {
			logf("page-audit 第 %d 页截图失败 %s: %v", i+1, route, shotErr)
		}

		ruleF := []JudgeFinding{}
		if page.Screenshot == "" {
			ruleF = append(ruleF, missingScreenshotFinding(route, shotErr))
		}
		if m.TextLen >= 0 {
			ruleF = append(ruleF, RuleFindingsForKind(m, in.AuditKind)...)
		}
		vlmVerdict := "evidence_missing"
		var vlmF []JudgeFinding
		if !in.NoVLM && deps.Judge != nil && len(png) > 0 {
			sys, user := JudgePrompt(route, metricsJSONForProbe(m, in.StateProbe), ChecklistForKind(in.AuditKind, in.Checklist))
			// VLM 单页判定用派生 ctx：随调用上限取消立即中断（预算到点不再等一页判完），
			// 但自带独立上限 JudgeCallTimeout——对齐既有 15min 闸形态（workflow.innerSuspendTimeout），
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

	// ⑤ 流程级多屏连续审计（#327 盲区 2：按导航序列多屏截图+每屏指标与服务端状态送判定面）。
	for idx, flow := range in.Flows {
		if ctx.Err() != nil {
			res.Total = totalTargets
			res.Cancelled = true
			return res, fmt.Errorf("%w——page-audit 预算到点 ctx 取消（progress={done:%d,total:%d}，已完成页截图留档 %s，不等 sweep）",
				ctx.Err(), res.Pages, totalTargets, dir)
		}
		page := runFlow(ctx, b, flow, idx, dir, in, deps, logf)
		report.Spec.Pages = append(report.Spec.Pages, page)
		countPage(&res, page)
		res.Done = res.Pages
	}

	report.Spec.Summary = ReportSummary{Pages: res.Pages, OK: res.OK, Fail: res.Fail, P0: res.P0, P1: res.P1, P2: res.P2}
	buf, err := yaml.Marshal(report)
	if err != nil {
		return res, fmt.Errorf("报告 YAML 组装失败: %w", err)
	}
	res.YAML = buf
	if deps.Out != nil && !deps.Out.ReportWriteFace() {
		// #274 声明面：report.write=false——只产出不入库（产物 YAML 随回执可见，
		// 文档面留痕由声明关断，不报错）。
		logf("page-audit 报告声明不入库（verify.report.write=false）%s（pages=%d）", report.Metadata.Name, res.Pages)
		return res, nil
	}
	if deps.Apply != nil {
		if err := deps.Apply.Apply(ctx, schemelib.KindVerifyReport, report.Metadata.Name, buf); err != nil {
			return res, fmt.Errorf("VerifyReport 入库失败（%s）: %w", report.Metadata.Name, err)
		}
		logf("page-audit 报告已入库 %s（pages=%d ok=%d fail=%d p0=%d p1=%d p2=%d）",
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

// metricsJSON 指标 → 提示词输入（浏览器量化指标 + #327 服务端引擎状态事实，不去塞全部 DOM 噪声）。
func metricsJSON(m Metrics) string {
	data := map[string]any{}
	if m.TextLen < 0 {
		if m.Server == nil {
			return "（指标采集失败——只按截图判）"
		}
		data["浏览器指标"] = "采集失败（仅按截图与服务端状态判）"
	} else {
		data["视口"] = fmt.Sprintf("%dx%d", m.VW, m.VH)
		data["文档尺寸"] = fmt.Sprintf("%dx%d", m.DocW, m.DocH)
		data["可见文本字符"] = m.TextLen
		data["DOM节点"] = m.Nodes
		data["横向溢出元素"] = m.OverflowX
		data["被裁切文本"] = m.Clipped
		data["小于10px文本"] = m.TinyText
		data["运行时报错"] = m.Errors
		data["UI展示挂起态"] = m.UISuspended
		if m.UIStatusLabel != "" {
			data["UI状态标签"] = m.UIStatusLabel
		}
		data["页面含审批入口"] = m.HasApprovalEntry
		data["可见空态区块数"] = m.EmptyBlocks
		if m.EmptyBlocks > 0 {
			data["空态视口占比"] = fmt.Sprintf("%.1f%%", m.EmptyAreaRatio*100)
		}
	}
	if m.Server != nil {
		data["服务端引擎状态"] = m.Server.ToPromptMap()
	}
	buf, _ := yaml.Marshal(data)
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
