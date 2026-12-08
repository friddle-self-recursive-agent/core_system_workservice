// enumerate.go —— 页面枚举执行面（nodeExecute builtin page-audit/enumerate 的实现）。
//
// 为什么单独一个动作：daily-page-audit 的 enumerate-pages 节点原本是 unit=agent+executor=dsh，
// 引擎没有 dsh 执行面——节点落点即空转，页面清单永远只有声明里手写的那几条。本动作把
// 「枚举」变成真执行：起渲染面 → 打开控制台 → 从侧栏 [data-go] 与站内 #/ 链接抓路由，
// 并把声明 routes 与抓取结果并集去重（声明=必须审计项，抓取=新页自动纳入）。
//
// 纪律：抓不到就显式失败（缺 baseURL/没抓到任何站内入口），不返回伪造清单；本动作只枚举，
// 不截图不判定（截图与判定归 page-audit/run）。
package pageaudit

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// crawlRoutesJS 站内路由抓取（与 Run 的内联版同源；抽成常量防两处漂移）。
// 取侧栏 [data-go] 与 a[href^="#/"]，统一归一为 "#/..." 词形（控制台 data-go 存的是
// 路由词不带斜杠，如 "home"/"workflows"——旧实现按「必须含 /」过滤，结果全被丢掉），
// 去重保序，上限 80 条防单页炸量；外链（http(s)://）不纳入审计清单。
const crawlRoutesJS = `(function(){var s={},out=[];
	function add(v){if(!v)return;v=String(v).trim();if(!v)return;
		if(v.indexOf('http://')===0||v.indexOf('https://')===0)return;
		if(v.charAt(0)==='#'){}
		else if(v.charAt(0)==='/')v='#'+v;
		else v='#/'+v.replace(/^\/+/,'');
		if(v==='#/'||v==='#')return;
		if(!s[v]){s[v]=1;out.push(v);}}
	var els=document.querySelectorAll('[data-go]');
	for(var i=0;i<els.length;i++)add(els[i].getAttribute('data-go'));
	var as=document.querySelectorAll('a[href^="#/"]');
	for(var i=0;i<as.length;i++)add(as[i].getAttribute('href'));
	return out.slice(0,80);})()`

// Enumerate 枚举待审计路由（声明 ∪ 渲染面抓取；声明优先保序）。
// 返回的每一项都是可直接交给 page-audit/run 的 routes 词形（"#/..." 或绝对 URL）。
func Enumerate(ctx context.Context, in Input, deps Deps) ([]string, error) {
	logf := deps.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	declared := normalizeRoutes(in.Routes)
	if !in.Crawl {
		if len(declared) == 0 {
			return nil, fmt.Errorf("page-audit enumerate: routes 未声明且 crawl=false（没有可枚举的页面来源）")
		}
		return declared, nil
	}
	if strings.TrimSpace(in.BaseURL) == "" {
		return nil, fmt.Errorf("page-audit enumerate: 缺 baseURL（没有可打开的控制台）")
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
	if in.Width <= 0 {
		in.Width = DefaultWidth
	}
	if in.Height <= 0 {
		in.Height = DefaultHeight
	}

	b, err := Launch(ctx, LaunchOptions{ExecPath: deps.Chrome, Width: in.Width, Height: in.Height, MinNodes: in.ReadyMinNodes})
	if err != nil {
		return nil, err
	}
	defer b.Close()
	if in.AuthCookie != "" {
		if err := b.SetCookie(ctx, in.AuthCookie, in.BaseURL); err != nil {
			return nil, fmt.Errorf("page-audit enumerate 鉴权 cookie 注入失败: %w", err)
		}
	}
	if err := b.Navigate(ctx, in.BaseURL, time.Duration(in.WaitMs)*time.Millisecond); err != nil {
		return nil, fmt.Errorf("page-audit enumerate 打开控制台失败（%s）: %w", in.BaseURL, err)
	}
	// #390 登录页探测：渲染面被 #325/#347 认证闸拦在门外（匿名/凭据失效）→ 显式 401 词形，
	// 不落到「路由清单为空」的下游歧义失败。
	if lp := b.ProbeLogin(ctx); lp.Login {
		return nil, fmt.Errorf("page-audit enumerate %w（%s）", ErrAuditAuthMissing, lp.LoginEvidence())
	}
	var crawled []string
	if err := b.EvalJSON(ctx, crawlRoutesJS, &crawled); err != nil {
		return nil, fmt.Errorf("page-audit enumerate 路由抓取失败: %w", err)
	}
	routes := mergeRoutes(declared, normalizeRoutes(crawled), in.MaxPages)
	if len(routes) == 0 {
		return nil, fmt.Errorf("page-audit enumerate 路由清单为空（声明无 routes 且控制台没抓到站内入口——页面清单来源不可用）")
	}
	logf("page-audit enumerate 路由清单 %d 条（声明 %d + 抓取 %d）: %s",
		len(routes), len(declared), len(crawled), strings.Join(routes, " "))
	return routes, nil
}

// mergeRoutes 声明优先、抓取补充，去重保序，按 maxPages 截断（<=0 不截）。
func mergeRoutes(declared, crawled []string, maxPages int) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(declared)+len(crawled))
	for _, list := range [][]string{declared, crawled} {
		for _, r := range list {
			r = strings.TrimSpace(r)
			if r == "" || seen[r] {
				continue
			}
			seen[r] = true
			out = append(out, r)
		}
	}
	if maxPages > 0 && len(out) > maxPages {
		out = out[:maxPages]
	}
	return out
}

// EvidenceDirFromEnv 审计证据目录（env 优先，缺省临时目录）。
func EvidenceDirFromEnv() string {
	return strings.TrimSpace(os.Getenv("CORE_SYSTEM_PAGE_AUDIT_DIR"))
}
