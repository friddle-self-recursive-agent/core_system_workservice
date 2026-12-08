package setup

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// installGuide 内置安装指南（向导「通过 LLM 解析 install 指南」的输入真值）。
// 只写本系统真实存在的落地事实（镜像/端口/卷/后端/首启缺口），不写营销话术。
const installGuide = `# Fio core_system 安装指南（v0.1，随镜像内置）

## 1. 运行形态
- 单进程 cored（Go 静态二进制），容器基础镜像 debian:bookworm-slim。
- 默认端口 36711（环境变量 CORE_SYSTEM_ADDR=0.0.0.0:36711；缺省只听 127.0.0.1 随机端口）。
- 三个数据卷：/data/docs（文档库）、/data/ops（ops/sqlite 库）、/data/scheme（类型注册表 scheme.yaml）。

## 2. 依赖
- 容器内：git、ca-certificates、nodejs+npm（ConnectorOps 脚本型驱动用）、ldap-utils 与默认内置的第三方 connectops-ldap（/usr/local/bin/ldap-cli）及 connector-install 双路安装器。
- 外部：一个 OpenAI 兼容的大模型端点（baseUrl + apiKey + model 三项），用于会话、审批判决、安装指南解析。

## 3. 首次启动
- 无 --scheme 时进程拒绝启动（历史行为）；初始化向导会写入内置默认 scheme 到 /data/scheme/scheme.yaml。
- 无 Provider 对象时会话/工作流没有模型账号，页面能开但对话不可用——所以首启必须先配 key。

## 4. 组件（按目标与规模取舍）
- cored（必需）：核心进程与 API。
- 文档后端：sqlite（单机，缺省）或 git（多机协作、可审计）。
- 反向代理：nginx/caddy（要公网域名或 TLS 时）。
- 可观测：metrics 端口（--metrics-source）+ 外部 Prometheus（多机时才需要）。
- 外部依赖组件视规模而定：redis（并发会话缓存）、postgres（多实例共享库）。

## 5. 验收
- GET /v1/version 有版本；GET /v1/setup/state 的 initialized=true；页面 #/home 无「未初始化」提示。
- GET /v1/scheme 返回 kinds 数>0；POST /v1/secrets 能列出 provider-default-key（值不回显）。
`

// GuideResult 安装指南解析结果（目标/规模追问 + 步骤骨架）。
type GuideResult struct {
	Summary   string     `json:"summary"`
	Questions []Question `json:"questions"`
	Steps     []string   `json:"steps"`
	Model     string     `json:"model"`
}

// Question 向导追问项（field/question/options/default——前端据此渲染选择卡）。
type Question struct {
	Field    string   `json:"field"`
	Question string   `json:"question"`
	Options  []string `json:"options,omitempty"`
	Default  string   `json:"default,omitempty"`
}

// guide 让 LLM 解析内置安装指南，产出「目标/规模」两问 + 落地步骤骨架。
func (s *Service) guide(ctx context.Context, cfg ProviderCfg) (GuideResult, error) {
	sys := "你是安装向导。读安装指南，输出严格 JSON：{\"summary\": 一句话人话总结, " +
		"\"questions\": [{\"field\":\"target\",\"question\":\"这套要装在哪、给谁用？\",\"options\":[...],\"default\":\"...\"}," +
		"{\"field\":\"scale\",\"question\":\"多大规模？\",\"options\":[\"个人/单机\",\"小团队\",\"部门\",\"全公司\"],\"default\":\"小团队\"}], " +
		"\"steps\": [\"步骤一\",\"步骤二\"]}。只问目标与规模两问，选项要具体可点；步骤 4-8 条，动词开头。不要输出 JSON 以外的字。"
	raw, err := s.chat(ctx, cfg, sys, "安装指南：\n"+installGuide, 4000)
	if err != nil {
		return GuideResult{}, err
	}
	var out struct {
		Summary   string     `json:"summary"`
		Questions []Question `json:"questions"`
		Steps     []string   `json:"steps"`
	}
	if err := parseJSONBlock(raw, &out); err != nil {
		return GuideResult{}, err
	}
	if len(out.Questions) == 0 {
		out.Questions = DefaultQuestions()
	}
	return GuideResult{Summary: out.Summary, Questions: out.Questions, Steps: out.Steps, Model: cfg.Model}, nil
}

// DefaultQuestions 指南解析失败时的兜底两问（与指南第 4/5 节同源，不臆造）。
func DefaultQuestions() []Question {
	return []Question{
		{Field: "target", Question: "这套要装在哪、给谁用？",
			Options: []string{"单机自用", "团队内部", "对客户交付"}, Default: "单机自用"},
		{Field: "scale", Question: "多大规模？",
			Options: []string{"个人/单机", "小团队", "部门", "全公司"}, Default: "小团队"},
	}
}

// SearchHit 联网搜索结果（title/snippet/url）。
type SearchHit struct {
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
	URL     string `json:"url"`
}

// RecommendResult 推荐结果（组件 + 搜索来源诚实标注）。
type RecommendResult struct {
	Components []Component `json:"components"`
	Source     string      `json:"source"` // web|llm|default
	Note       string      `json:"note,omitempty"`
	Hits       []SearchHit `json:"hits,omitempty"`
}

// recommend 目标+规模 → （联网搜索）→ LLM 归纳组件清单；搜索不可用=诚实降级 llm。
func (s *Service) recommend(ctx context.Context, cfg ProviderCfg, target, scale string, extra map[string]string) (RecommendResult, error) {
	query := strings.TrimSpace("Fio core_system 自托管 agent 部署 " + target + " " + scale +
		" 需要 redis postgres nginx 反向代理 还是 单机 sqlite")
	hits := s.searchBing(ctx, query)

	var ctxText strings.Builder
	for i, h := range hits {
		if i >= 6 {
			break
		}
		ctxText.WriteString(fmt.Sprintf("- %s | %s | %s\n", h.Title, h.Snippet, h.URL))
	}
	sys := "你是 Fio core_system（Go 单进程 cored + sqlite/git 文档库 + OpenAI 兼容模型账号）的安装选型助手。" +
		"只推荐这套系统真正需要的周边组件，候选：cored（必需，已在跑）、docs（文档后端 sqlite|git）、nginx 或 caddy（要域名/TLS 时）、" +
		"redis（多实例会话缓存）、postgres（多实例共享库）、prometheus（多机观测）。" +
		"严禁推荐与本系统无关的通用软件（gitea/nextcloud/wikijs/vaultwarden 等一律不选）。" +
		"按目标与规模取舍：单机自用=只有 cored+docs；小团队=+反向代理；部门=+redis；全公司=+postgres+prometheus。" +
		"输出严格 JSON：{\"components\":[{\"name\":\"cored\",\"why\":\"一句话为什么需要它\",\"image\":\"镜像地址\",\"ports\":[36711],\"size\":\"<1G\"}]}。" +
		"2-6 个；name 用短英文标识；why 用人话中文；不要输出 JSON 以外的字。"
	user := fmt.Sprintf("目标：%s\n规模：%s\n补充：%v\n联网搜索结果：\n%s", target, scale, extra, ctxText.String())
	if ctxText.Len() == 0 {
		user = fmt.Sprintf("目标：%s\n规模：%s\n补充：%v\n（本次没有联网搜索结果，按你的知识给保守推荐）", target, scale, extra)
	}
	raw, err := s.chat(ctx, cfg, sys, user, 4000)
	if err != nil {
		comps, _ := s.normalizeComponents(ctx, DefaultComponents())
		return RecommendResult{Components: comps, Source: "default",
			Note: "模型不可用，给保守缺省清单：" + err.Error()}, nil
	}
	var out struct {
		Components []Component `json:"components"`
	}
	if err := parseJSONBlock(raw, &out); err != nil {
		comps, _ := s.normalizeComponents(ctx, DefaultComponents())
		return RecommendResult{Components: comps, Source: "default",
			Note: "模型回文解析失败，给保守缺省清单：" + err.Error()}, nil
	}
	res := RecommendResult{Components: out.Components, Hits: hits, Source: "web"}
	if len(hits) == 0 {
		res.Source = "llm"
		res.Note = "联网搜索不可用（Bing 不可达），本条推荐来自模型知识"
	}
	if len(res.Components) == 0 {
		res.Components = DefaultComponents()
		res.Source = "default"
	}
	// #243：内置自装模板置顶，替换模型现编的 cored/docs（fio/cored:latest 等不存在的镜像）。
	self := s.selfTemplate(ctx)
	var replaced bool
	res.Components, replaced = withSelfTemplate(res.Components, self)
	if replaced {
		if res.Note != "" {
			res.Note += "；"
		}
		res.Note += "已用内置 self-install 模板替换模型给的 cored/docs 条目"
	}
	// #240：LLM 只给文案，落地前必须规范成可执行规格（容器端口/卷/健康路径/镜像可探测性）。
	comps, problems := s.normalizeComponents(ctx, res.Components)
	res.Components = comps
	if len(problems) > 0 {
		if res.Note != "" {
			res.Note += "；"
		}
		res.Note += "提交前需修正：" + strings.Join(problems, "；")
	}
	return res, nil
}

var (
	bingAlgoRe  = regexp.MustCompile(`(?s)<li class="b_algo".*?</li>`)
	bingTitleRe = regexp.MustCompile(`(?s)<h2>.*?<a[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	tagRe       = regexp.MustCompile(`(?s)<[^>]+>`)
)

// searchBing 抓 Bing 结果页（无搜索 API key 时的联网通路；失败=空集，调用方诚实降级）。
func (s *Service) searchBing(ctx context.Context, query string) []SearchHit {
	u := "https://www.bing.com/search?setlang=zh-CN&q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36")
	cli := s.Client
	if cli == nil {
		cli = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	html := string(body)
	var out []SearchHit
	for _, block := range bingAlgoRe.FindAllString(html, 8) {
		m := bingTitleRe.FindStringSubmatch(block)
		if len(m) < 3 {
			continue
		}
		title := strings.TrimSpace(stripTags(m[2]))
		if title == "" {
			continue
		}
		snippet := strings.TrimSpace(stripTags(block))
		out = append(out, SearchHit{Title: title, Snippet: clip(snippet, 220), URL: m[1]})
	}
	return out
}

func stripTags(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(s), " ")
}
