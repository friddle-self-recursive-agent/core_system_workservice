package pageaudit

import (
	"errors"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseVerdict(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantN   int
		wantErr bool
	}{
		{name: "ok", raw: `{"verdict":"ok","findings":[]}`, want: "ok"},
		{name: "fenced", raw: "```json\n{\"verdict\":\"fail\",\"findings\":[{\"dimension\":\"layout\",\"severity\":\"P1\",\"what\":\"x\",\"evidence\":\"y\"}]}\n```", want: "fail", wantN: 1},
		{name: "fail-no-findings", raw: `{"verdict":"fail","findings":[]}`, wantErr: true},
		{name: "bad-verdict", raw: `{"verdict":"bad","findings":[]}`, wantErr: true},
		{name: "no-json", raw: `页面看起来还行`, wantErr: true},
		{name: "severity-coerce", raw: `{"verdict":"fail","findings":[{"dimension":"clip","severity":"P9","what":"a","evidence":"b"}]}`, want: "fail", wantN: 1},
		{name: "evidence-missing", raw: `{"verdict":"evidence_missing","findings":[]}`, want: "evidence_missing"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, err := ParseVerdict(c.raw)
			if c.wantErr {
				if err == nil {
					t.Fatalf("期望错误，实得 %+v", v)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外错误: %v", err)
			}
			if v.Verdict != c.want {
				t.Fatalf("verdict=%q 期望 %q", v.Verdict, c.want)
			}
			if len(v.Findings) != c.wantN {
				t.Fatalf("findings=%d 期望 %d", len(v.Findings), c.wantN)
			}
			for _, f := range v.Findings {
				if f.Severity != "P2" && c.name == "severity-coerce" {
					t.Fatalf("严重度未降到 P2: %q", f.Severity)
				}
			}
		})
	}
}

func TestRuleFindings(t *testing.T) {
	// 白屏：文本极少且节点极少 → P0。
	blank := Metrics{VW: 1280, VH: 900, DocW: 1280, DocH: 900, TextLen: 3, Nodes: 8}
	fs := RuleFindings(blank)
	if len(fs) == 0 || fs[0].Severity != "P0" || fs[0].Dimension != "empty-state" {
		t.Fatalf("白屏应报 P0/empty-state，实得 %+v", fs)
	}
	// 横向溢出 → P1/overflow，且证据里带实测宽度。
	over := Metrics{VW: 1280, VH: 900, DocW: 1600, DocH: 900, TextLen: 900, Nodes: 400}
	over.OverflowX = append(over.OverflowX, struct {
		Sel   string `json:"sel"`
		Right int    `json:"right"`
		W     int    `json:"w"`
	}{Sel: "div.table", Right: 1600, W: 900})
	fs = RuleFindings(over)
	if len(fs) != 1 || fs[0].Dimension != "overflow" || fs[0].Severity != "P1" {
		t.Fatalf("溢出应报 P1/overflow，实得 %+v", fs)
	}
	if !strings.Contains(fs[0].Evidence, "1600") {
		t.Fatalf("证据应含实测宽度: %s", fs[0].Evidence)
	}
	// 裁切 + 小字 → P2 两条。
	clip := Metrics{VW: 1280, VH: 900, DocW: 1280, DocH: 900, TextLen: 900, Nodes: 400, TinyText: 9}
	clip.Clipped = append(clip.Clipped, struct {
		Sel string `json:"sel"`
		SH  int    `json:"sh"`
		CH  int    `json:"ch"`
	}{Sel: "td", SH: 60, CH: 20})
	fs = RuleFindings(clip)
	if len(fs) != 2 {
		t.Fatalf("裁切+小字应两条，实得 %d: %+v", len(fs), fs)
	}
	for _, f := range fs {
		if f.Severity != "P2" {
			t.Fatalf("应为 P2: %+v", f)
		}
	}
	// 运行时报错 → P1/runtime-error。
	errs := Metrics{VW: 1280, VH: 900, DocW: 1280, DocH: 900, TextLen: 900, Nodes: 400, Errors: []string{"TypeError: x is undefined"}}
	fs = RuleFindings(errs)
	if len(fs) != 1 || fs[0].Dimension != "runtime-error" {
		t.Fatalf("报错应报 runtime-error，实得 %+v", fs)
	}
}

func TestAbsURLAndSlug(t *testing.T) {
	base := "https://<core-agent-host>/core-console/"
	if got := absURL(base, "#/task/global/req-x"); got != "https://<core-agent-host>/core-console/#/task/global/req-x" {
		t.Fatalf("hash 路由拼接错: %s", got)
	}
	if got := absURL(base, "/events"); got != "https://<core-agent-host>/core-console/#/events" {
		t.Fatalf("裸路由拼接错: %s", got)
	}
	if got := absURL(base, "https://example.com/x"); got != "https://example.com/x" {
		t.Fatalf("绝对 URL 应原样: %s", got)
	}
	if got := slug("#/"); got != "root" {
		t.Fatalf("根路由 slug=%q", got)
	}
	if got := slug("#/task/global/req-approval-bind-user-feishu"); got != "task-global-req-approval-bind-user-feishu" {
		t.Fatalf("slug 不稳: %q", got)
	}
	if got := normalizeRoutes([]string{"#/a", " #/a ", "", "#/b"}); len(got) != 2 || got[0] != "#/a" || got[1] != "#/b" {
		t.Fatalf("去重保序错: %v", got)
	}
}

// TestRunE2E 真浏览器端到端（PAGE_AUDIT_E2E=1 才跑：需要 chrome + 可达的 baseURL）。
func TestRunE2E(t *testing.T) {
	if os.Getenv("PAGE_AUDIT_E2E") != "1" {
		t.Skip("未设 PAGE_AUDIT_E2E=1")
	}
	base := os.Getenv("PAGE_AUDIT_BASE")
	if base == "" {
		t.Fatal("PAGE_AUDIT_BASE 必填（例 https://<core-agent-host>/core-console/）")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cookie := os.Getenv("PAGE_AUDIT_COOKIE")
	if f := os.Getenv("PAGE_AUDIT_COOKIE_FILE"); cookie == "" && f != "" {
		if raw, rerr := os.ReadFile(f); rerr == nil {
			cookie = strings.TrimSpace(string(raw))
		}
	}
	deps := Deps{Logf: t.Logf}
	if os.Getenv("PAGE_AUDIT_NOVLM") != "1" {
		deps.Judge = rawJudger{}
	}
	res, err := Run(ctx, Input{
		BaseURL:    base,
		Routes:     []string{"#/"},
		WaitMs:     2500,
		Run:        1,
		AuthCookie: cookie,
		FullPage:   false,
	}, deps) // 不挂 Judge/Apply：只验渲染+规则+报告形状（VLM 在活体上验）
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if res.Pages != 1 {
		t.Fatalf("pages=%d", res.Pages)
	}
	if len(res.YAML) == 0 {
		t.Fatal("报告为空")
	}
	if !strings.Contains(string(res.YAML), "kind: VerifyReport") {
		t.Fatalf("报告 kind 不对: %s", string(res.YAML)[:200])
	}
	t.Logf("报告:\n%s", string(res.YAML))
}

// TestDebugDOM 渲染面自检（PAGE_AUDIT_DEBUG=1）：导航后打印 DOM 实况，用于排查
// 「就绪判定不过」到底是白屏、报错还是 CDP 上下文问题。
func TestDebugDOM(t *testing.T) {
	if os.Getenv("PAGE_AUDIT_DEBUG") != "1" {
		t.Skip("未设 PAGE_AUDIT_DEBUG=1")
	}
	base := os.Getenv("PAGE_AUDIT_BASE")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	b, err := Launch(ctx, LaunchOptions{})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	defer b.Close()
	t.Logf("chrome launched")
	if err := b.conn.call(ctx, b.session, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": errorHookJS}, nil); err != nil {
		t.Logf("hook: %v", err)
	}
	if err := b.conn.call(ctx, b.session, "Page.navigate", map[string]any{"url": base}, nil); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	for i := 0; i < 20; i++ {
		time.Sleep(1 * time.Second)
		v, evErr := b.eval(ctx, `JSON.stringify({ready:document.readyState,nodes:document.querySelectorAll('*').length,html:(document.body?document.body.innerHTML:'').slice(0,300),errs:(window.__auditErrors||[]).slice(0,5)})`)
		t.Logf("t=%ds eval=%v err=%v", i+1, v, evErr)
	}
}

// rawJudger 测试用多模态判定面：直接打网关（验 vision 通路是否真的收 image_url）。
type rawJudger struct{}

func (rawJudger) Judge(ctx context.Context, system, user string, images []string) (string, error) {
	key := os.Getenv("MAGPIE_GATEWAY_KEY")
	if key == "" {
		return "", fmt.Errorf("MAGPIE_GATEWAY_KEY 缺席")
	}
	parts := []map[string]any{{"type": "text", "text": user}}
	for _, b := range images {
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:image/png;base64," + b}})
	}
	payload := map[string]any{
		"model": os.Getenv("PAGE_AUDIT_MODEL"),
		"messages": []map[string]any{
			{"role": "system", "content": system},
			{"role": "user", "content": parts},
		},
		"temperature": 0.1,
	}
	if payload["model"] == "" {
		payload["model"] = "auto/deepseek-v4.1-flash"
	}
	buf, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://magpie.tools.<yicoson-domain>/v1/chat/completions", bytes.NewReader(buf))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := (&http.Client{Timeout: 180 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Choices) == 0 {
		return "", fmt.Errorf("网关回执不可解析（status=%d）: %s", resp.StatusCode, string(body)[:min(300, len(body))])
	}
	return out.Choices[0].Message.Content, nil
}

// TestRunBudgetCancelInterruptsAndReportsProgress #272：调用上限 ctx 取消 → 主循环立即
// 中断（不再吃满 45m 预算等 sweep 粗杀），失败回执带 progress={done,total} 词形 +
// 已完成页计数 + errors.Is(原因 ctx)——triage 据此判「预算不足」vs「页面真失败」。
// 需要可起的 chrome（FindChrome 命中 playwright 缓存即可；没有=跳过，不假绿）。
func TestRunBudgetCancelInterruptsAndReportsProgress(t *testing.T) {
	if _, err := FindChrome(); err != nil {
		t.Skip("本机无 chrome（FindChrome 未命中）:", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps := Deps{Logf: func(format string, args ...any) {
		// 每页迭代 logf 一条「第 N 页」——第 3 页时模拟预算到点取消。
		if strings.Contains(fmt.Sprintf(format, args...), "第 3 页导航失败") {
			cancel() // 逐页收官 logf 只打一条——直接取消
		}
	}}
	start := time.Now()
	res, err := Run(ctx, Input{
		BaseURL:    "http://127.0.0.1:1", // 不可达：每页导航即时失败，循环快进
		Routes:     []string{"#/a", "#/b", "#/c", "#/d", "#/e", "#/f", "#/g", "#/h"},
		NoVLM:      true,
		Run:        272,
		ReportName: "verify-report-272-cancel",
	}, deps)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("取消后应失败返回，实得 nil")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("错误应包着 ctx 取消因由: %v", err)
	}
	if !strings.Contains(err.Error(), "预算到点") || !strings.Contains(err.Error(), "progress={done:3,total:8}") {
		t.Fatalf("回执缺预算到点/progress 词形: %v", err)
	}
	if !res.Cancelled || res.Done != 3 || res.Total != 8 || res.Pages != 3 {
		t.Fatalf("部分进度账不对: cancelled=%v done=%d total=%d pages=%d", res.Cancelled, res.Done, res.Total, res.Pages)
	}
	// 前 3 页各占 ~45s（不可达 baseURL 的就绪轮询上限）=取消前合法耗时；取消发生在
	// 第 3 页收官——若执行面不响应 ctx，8 页要跑满 ~360s。上限卡在 4 页预算：取消后
	// 第 4 页循环顶即中断返回，多一页都不该跑。
	if elapsed > 4*50*time.Second {
		t.Fatalf("取消后未及时中断（耗时 %s > 4 页预算）——仍在吃满预算不响应 ctx", elapsed)
	}
}
