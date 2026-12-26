// chat_search.go —— 会话联网搜索工具 web.search 的执行面。
//
// 解析顺序：环境变量 BRAVE_SEARCH_API_KEY / BRAVE_API_KEY → 秘密库 brave-search-api-key /
// brave-search-key（控制台「秘密管理」可录入）。配置了 Brave 时调用 Brave Search API；
// 未配置时回退免费的 Bing 结果页抓取。两者都不可用时返回 needsKey 提示，让会话向用户
// 索要 Brave Search API Key（免费档），不编造搜索结果。密钥永不进入回执。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	searchDefaultCount = 5
	searchMaxCount     = 10
	searchTimeout      = 25 * time.Second
	searchBodyLimit    = 2 << 20
)

// 测试替换点（包内变量，不在 API/日志暴露）。
var (
	braveSearchURL = "https://api.search.brave.com/res/v1/web/search"
	bingSearchURL  = "https://www.bing.com/search"
)

type webSearchHit struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
	Age     string `json:"age,omitempty"`
}

func (t *coredChatTools) braveSearchKey() string {
	for _, env := range []string{"BRAVE_SEARCH_API_KEY", "BRAVE_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v
		}
	}
	if t.secrets != nil {
		for _, name := range []string{"brave-search-api-key", "brave-search-key", "BRAVE_SEARCH_API_KEY", "BRAVE_API_KEY"} {
			if v, err := t.secrets.Secret(name); err == nil && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

func (t *coredChatTools) searchHTTPClient(ctx context.Context) *http.Client {
	transport := &http.Transport{}
	if p := t.networkProxy(ctx); p.HTTPS != "" || p.HTTP != "" {
		proxy := p.HTTPS
		if proxy == "" {
			proxy = p.HTTP
		}
		if u, err := url.Parse(proxy); err == nil {
			transport.Proxy = http.ProxyURL(u)
		}
	}
	return &http.Client{Timeout: searchTimeout, Transport: transport}
}

func (t *coredChatTools) webSearch(ctx context.Context, args map[string]any) (string, error) {
	query := strings.TrimSpace(stringOf(args["q"]))
	if query == "" {
		return jsonErrorText("缺少 q 搜索词"), nil
	}
	if utf8.RuneCountInString(query) > 400 {
		query = string([]rune(query)[:400])
	}
	count := chatArgInt(args, "count", searchDefaultCount)
	if count < 1 {
		count = searchDefaultCount
	}
	if count > searchMaxCount {
		count = searchMaxCount
	}
	runCtx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	client := t.searchHTTPClient(runCtx)

	if key := t.braveSearchKey(); key != "" {
		hits, err := braveWebSearch(runCtx, client, key, query, count)
		if err != nil {
			out, _ := json.Marshal(map[string]any{
				"error":    "Brave 搜索失败：" + err.Error(),
				"provider": "brave",
				"query":    query,
				"hint":     "检查控制台秘密 brave-search-api-key（或环境变量 BRAVE_SEARCH_API_KEY）是否为有效的 Brave Search API Key（免费档即可）；不要编造搜索结果。",
			})
			return string(out), nil
		}
		return marshalWebSearch(query, "brave", hits, false, ""), nil
	}

	hits, err := bingWebSearch(runCtx, client, query, count)
	if err == nil && len(hits) > 0 {
		return marshalWebSearch(query, "bing", hits, true, "未配置 Brave Search API Key，本次使用免费 Bing 网页搜索回退；可在控制台秘密管理添加 brave-search-api-key 提升稳定性"), nil
	}
	reason := "免费网页搜索未返回结果"
	if err != nil {
		reason = err.Error()
	}
	out, _ := json.Marshal(map[string]any{
		"error":    "网页搜索不可用：" + reason + "（未配置 Brave Search API Key）",
		"provider": "bing",
		"query":    query,
		"needsKey": true,
		"hint":     "请向用户索要 Brave Search API Key（Brave Search API 免费档即可），在控制台「秘密管理」保存为 brave-search-api-key（或设置环境变量 BRAVE_SEARCH_API_KEY）；未获得密钥前不得编造搜索结果。",
	})
	return string(out), nil
}

func marshalWebSearch(query, provider string, hits []webSearchHit, freeFallback bool, note string) string {
	out := map[string]any{
		"query":    query,
		"provider": provider,
		"results":  hits,
		"count":    len(hits),
	}
	if freeFallback {
		out["freeFallback"] = true
	}
	if note != "" {
		out["note"] = note
	}
	raw, _ := json.Marshal(out)
	return string(raw)
}

func braveWebSearch(ctx context.Context, client *http.Client, key, query string, count int) ([]webSearchHit, error) {
	u, err := url.Parse(braveSearchURL)
	if err != nil {
		return nil, fmt.Errorf("Brave 地址无效")
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("count", strconv.Itoa(count))
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("无法构建请求")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", key)
	req.Header.Set("User-Agent", "cored-web-search/1")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, searchBodyLimit))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var data struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
				Age         string `json:"age"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("响应不可解析")
	}
	out := make([]webSearchHit, 0, min(len(data.Web.Results), count))
	for _, row := range data.Web.Results {
		if len(out) >= count {
			break
		}
		title := strings.TrimSpace(cleanSearchText(row.Title))
		link := strings.TrimSpace(row.URL)
		if title == "" || link == "" {
			continue
		}
		out = append(out, webSearchHit{
			Title:   clipSearchText(title, 300),
			URL:     link,
			Snippet: clipSearchText(cleanSearchText(row.Description), 600),
			Age:     strings.TrimSpace(row.Age),
		})
	}
	return out, nil
}

var (
	bingAlgoRe  = regexp.MustCompile(`(?s)<li class="b_algo".*?</li>`)
	bingTitleRe = regexp.MustCompile(`(?s)<h2[^>]*>.*?<a[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	bingSnipRe  = regexp.MustCompile(`(?s)<p[^>]*>(.*?)</p>`)
	htmlTagRe   = regexp.MustCompile(`(?s)<[^>]+>`)
)

func bingWebSearch(ctx context.Context, client *http.Client, query string, count int) ([]webSearchHit, error) {
	u, err := url.Parse(bingSearchURL)
	if err != nil {
		return nil, fmt.Errorf("Bing 地址无效")
	}
	q := u.Query()
	q.Set("setlang", "zh-CN")
	q.Set("q", query)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("无法构建请求")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, searchBodyLimit))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	page := string(body)
	var out []webSearchHit
	for _, block := range bingAlgoRe.FindAllString(page, 16) {
		m := bingTitleRe.FindStringSubmatch(block)
		if len(m) < 3 {
			continue
		}
		title := strings.TrimSpace(cleanSearchText(m[2]))
		link := strings.TrimSpace(html.UnescapeString(m[1]))
		if title == "" || link == "" {
			continue
		}
		snippet := ""
		if sm := bingSnipRe.FindStringSubmatch(block); len(sm) >= 2 {
			snippet = cleanSearchText(sm[1])
		}
		out = append(out, webSearchHit{
			Title:   clipSearchText(title, 300),
			URL:     link,
			Snippet: clipSearchText(strings.TrimSpace(snippet), 600),
		})
		if len(out) >= count {
			break
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("免费网页搜索无结果")
	}
	return out, nil
}

func cleanSearchText(s string) string {
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

func clipSearchText(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit]) + "…"
}
