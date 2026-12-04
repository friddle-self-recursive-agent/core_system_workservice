// client.go —— 飞书 OpenAPI 最小客户端（connectops-feishu 的 cli/http 两通道共用）。
//
// 职责边界：只做「凭据 → 令牌 → 通讯录/消息」三段 HTTP 调用，不含任何文档面/对象面
// 逻辑。凭据只在进程内解析（provider.md 规则 2/6：声明面只写 secret:/env: 引用，
// 值永不进信封、日志、聚合结果）。
//
// 凭据来源由调用方解析后传入（AppID/AppSecret 字符串）——本包不读 secret 库、不读
// 环境变量：cli 通道由 lark-cli 解析，http 通道由 connectors/feishu 解析，两通道同源。
package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL 飞书 OpenAPI 入口（可被部署侧网关覆盖）。
const DefaultBaseURL = "https://open.feishu.cn"

// bodyMax 单次响应体上限（1MiB：通讯录分页/错误体有界，异常大响应不占内存）。
const bodyMax = 1 << 20

// tokenSkew 令牌提前过期窗口（避免临界时刻拿旧令牌打请求）。
const tokenSkew = 60 * time.Second

// Account 飞书账号投影（contact-resolve 结果；字段词形=声明面/控制台共用）。
// AccountType 恒为解析出的账号类型（本实现统一用 open_id：接收方/绑定写入都按 open_id 口径，
// 不把 email/user_id 等查询词形冒充为账号类型）。
type Account struct {
	OpenID      string `json:"openId"`
	UserID      string `json:"userId,omitempty"`
	UnionID     string `json:"unionId,omitempty"`
	AccountType string `json:"accountType,omitempty"`
	Name        string `json:"name,omitempty"`
	EnName      string `json:"enName,omitempty"`
	Email       string `json:"email,omitempty"`
	Mobile      string `json:"mobile,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
	TenantID    string `json:"tenantId,omitempty"`
}

// ContactQuery 通讯录解析入参（三选一；多字段同时给出时按 email→mobile→name→userID 顺序）。
type ContactQuery struct {
	Email  string `json:"email,omitempty"`
	Mobile string `json:"mobile,omitempty"`
	Name   string `json:"name,omitempty"`
	UserID string `json:"userId,omitempty"`
}

// String 查询词形（错误文本只写词形，不落具体值——值可能是个人账号）。
func (q ContactQuery) String() string {
	switch {
	case strings.TrimSpace(q.Email) != "":
		return "email"
	case strings.TrimSpace(q.Mobile) != "":
		return "mobile"
	case strings.TrimSpace(q.Name) != "":
		return "name"
	case strings.TrimSpace(q.UserID) != "":
		return "userId"
	default:
		return "empty"
	}
}

// Target 消息接收方（type=open_id|user_id|union_id|email|chat_id）。
type Target struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// SendResult 一次发送的回执（message_id 为审计回指键）。
type SendResult struct {
	MessageID     string    `json:"messageId"`
	ReceiveIDType string    `json:"receiveIdType"`
	ReceiveID     string    `json:"receiveId"`
	At            time.Time `json:"at"`
}

// APIError 飞书业务错误（code!=0；HTTP 状态另记，排障时两者都要）。
type APIError struct {
	Code   int    `json:"code"`
	Msg    string `json:"msg"`
	Status int    `json:"status,omitempty"`
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"`
}

func (e *APIError) Error() string {
	if e == nil {
		return "feishu: <nil>"
	}
	return fmt.Sprintf("feishu api %s %s: code=%d msg=%s（http=%d）", e.Method, e.Path, e.Code, e.Msg, e.Status)
}

// Client 最小飞书客户端（并发安全；令牌带过期缓存）。
type Client struct {
	AppID     string
	AppSecret string
	BaseURL   string
	HTTP      *http.Client

	mu       sync.Mutex
	token    string
	tokenExp time.Time
}

// NewClient 构建客户端（AppID/AppSecret 为空=调用时显式失败；BaseURL 空=官方入口）。
func NewClient(appID, appSecret string) *Client {
	return &Client{AppID: strings.TrimSpace(appID), AppSecret: strings.TrimSpace(appSecret),
		BaseURL: DefaultBaseURL, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// TenantToken 取 tenant_access_token（带过期缓存；并发只允许一个刷新在途）。
func (c *Client) TenantToken(ctx context.Context) (string, error) {
	if c == nil {
		return "", fmt.Errorf("feishu: client 为 nil")
	}
	if c.AppID == "" || c.AppSecret == "" {
		return "", fmt.Errorf("feishu: 应用凭据缺席（app_id/app_secret 未解析——检查 secret:feishu/app-id|app-secret 或部署侧 env）")
	}
	c.mu.Lock()
	if c.token != "" && time.Now().Before(c.tokenExp) {
		tok := c.token
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()

	body := map[string]string{"app_id": c.AppID, "app_secret": c.AppSecret}
	var out struct {
		Code              int    `json:"code"`
		Msg               string `json:"msg"`
		TenantAccessToken string `json:"tenant_access_token"`
		Expire            int    `json:"expire"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/open-apis/auth/v3/tenant_access_token/internal", body, &out, false); err != nil {
		return "", err
	}
	if out.Code != 0 || out.TenantAccessToken == "" {
		return "", &APIError{Code: out.Code, Msg: out.Msg, Status: http.StatusOK,
			Method: http.MethodPost, Path: "/open-apis/auth/v3/tenant_access_token/internal"}
	}
	exp := time.Duration(out.Expire) * time.Second
	if exp <= 0 {
		exp = 2 * time.Hour
	}
	if exp > tokenSkew {
		exp -= tokenSkew
	}
	c.mu.Lock()
	c.token, c.tokenExp = out.TenantAccessToken, time.Now().Add(exp)
	c.mu.Unlock()
	return out.TenantAccessToken, nil
}

// ContactResolve 解析飞书账号（batch_get_id 直查 + 目录兜底；未命中=显式错误不猜）。
func (c *Client) ContactResolve(ctx context.Context, q ContactQuery) (Account, error) {
	if strings.TrimSpace(q.Email) != "" || strings.TrimSpace(q.Mobile) != "" {
		if acc, ok, err := c.batchGetID(ctx, q); err != nil {
			return Account{}, err
		} else if ok {
			return acc, nil
		}
	}
	return c.directoryFind(ctx, q)
}

// batchGetID 邮箱/手机号直查（contact/v3/users/batch_get_id）。
func (c *Client) batchGetID(ctx context.Context, q ContactQuery) (Account, bool, error) {
	body := map[string][]string{}
	if v := strings.TrimSpace(q.Email); v != "" {
		body["emails"] = []string{v}
	}
	if v := strings.TrimSpace(q.Mobile); v != "" {
		body["mobiles"] = []string{v}
	}
	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			UserList []struct {
				Email  string `json:"email"`
				Mobile string `json:"mobile"`
				UserID string `json:"user_id"`
			} `json:"user_list"`
		} `json:"data"`
	}
	const path = "/open-apis/contact/v3/users/batch_get_id?user_id_type=open_id"
	if err := c.doJSON(ctx, http.MethodPost, path, body, &out, true); err != nil {
		return Account{}, false, err
	}
	if out.Code != 0 {
		return Account{}, false, &APIError{Code: out.Code, Msg: out.Msg, Status: http.StatusOK,
			Method: http.MethodPost, Path: path}
	}
	for _, u := range out.Data.UserList {
		if strings.TrimSpace(u.UserID) == "" {
			continue // user_list 回显未命中项=无 user_id（不把空值当账号）
		}
		// 请求带 user_id_type=open_id，飞书回填的 user_id 字段即 open_id 口径。
		return Account{OpenID: u.UserID, AccountType: "open_id", Email: u.Email, Mobile: u.Mobile}, true, nil
	}
	return Account{}, false, nil
}

// directoryFind 目录扫描兜底（tenant 内用户少时足够；命中 email/mobile/name/userId 任一）。
func (c *Client) directoryFind(ctx context.Context, q ContactQuery) (Account, error) {
	users, err := c.listUsers(ctx)
	if err != nil {
		return Account{}, err
	}
	email := strings.ToLower(strings.TrimSpace(q.Email))
	mobile := strings.TrimSpace(q.Mobile)
	name := strings.TrimSpace(q.Name)
	uid := strings.TrimSpace(q.UserID)
	for _, u := range users {
		switch {
		case email != "" && strings.EqualFold(u.Email, email):
			return u, nil
		case mobile != "" && strings.TrimSpace(u.Mobile) == mobile:
			return u, nil
		case name != "" && (u.Name == name || strings.EqualFold(u.EnName, name)):
			return u, nil
		case uid != "" && (u.OpenID == uid || u.UserID == uid):
			return u, nil
		}
	}
	return Account{}, fmt.Errorf("feishu: 通讯录未找到账号（查询词形=%s；不猜、不回退到其他账号）", q.String())
}

// listUsers 拉取 tenant 目录（department_id=0 根部门，分页有界）。
func (c *Client) listUsers(ctx context.Context) ([]Account, error) {
	const maxPages = 20
	out := make([]Account, 0, 50)
	pageToken := ""
	for i := 0; i < maxPages; i++ {
		path := "/open-apis/contact/v3/users?department_id=0&page_size=100&user_id_type=open_id"
		if pageToken != "" {
			path += "&page_token=" + pageToken
		}
		var page struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
			Data struct {
				HasMore   bool   `json:"has_more"`
				PageToken string `json:"page_token"`
				Items     []struct {
					OpenID string `json:"open_id"`
					UserID string `json:"user_id"`
					Union  string `json:"union_id"`
					Name   string `json:"name"`
					EnName string `json:"en_name"`
					Email  string `json:"email"`
					Mobile string `json:"mobile"`
					Avatar struct {
						Avatar72 string `json:"avatar_72"`
					} `json:"avatar"`
				} `json:"items"`
			} `json:"data"`
		}
		if err := c.doJSON(ctx, http.MethodGet, path, nil, &page, true); err != nil {
			return nil, err
		}
		if page.Code != 0 {
			return nil, &APIError{Code: page.Code, Msg: page.Msg, Status: http.StatusOK,
				Method: http.MethodGet, Path: path}
		}
		for _, it := range page.Data.Items {
			out = append(out, Account{OpenID: it.OpenID, UserID: it.UserID, UnionID: it.Union,
				AccountType: "open_id",
				Name:        it.Name, EnName: it.EnName, Email: it.Email, Mobile: it.Mobile, Avatar: it.Avatar.Avatar72})
		}
		if !page.Data.HasMore || page.Data.PageToken == "" {
			break
		}
		pageToken = page.Data.PageToken
	}
	return out, nil
}

// SendText 发送文本消息（msg_type=text；超长按字节上限截断并注明，不静默丢）。
func (c *Client) SendText(ctx context.Context, to Target, text string) (SendResult, error) {
	to.Type = strings.TrimSpace(to.Type)
	to.ID = strings.TrimSpace(to.ID)
	if to.ID == "" {
		return SendResult{}, fmt.Errorf("feishu: 接收方 id 为空（显式失败，不猜目标）")
	}
	if to.Type == "" {
		to.Type = "open_id"
	}
	switch to.Type {
	case "open_id", "user_id", "union_id", "email", "chat_id":
	default:
		return SendResult{}, fmt.Errorf("feishu: receive_id_type=%q 不合法（open_id|user_id|union_id|email|chat_id）", to.Type)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return SendResult{}, fmt.Errorf("feishu: 消息正文为空")
	}
	const maxTextBytes = 28000
	if len(text) > maxTextBytes {
		text = truncateRunes(text, maxTextBytes-64) + "\n…（超长截断）"
	}
	content, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return SendResult{}, err
	}
	body := map[string]string{"receive_id": to.ID, "msg_type": "text", "content": string(content)}
	path := "/open-apis/im/v1/messages?receive_id_type=" + to.Type
	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			MessageID string `json:"message_id"`
		} `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodPost, path, body, &out, true); err != nil {
		return SendResult{}, err
	}
	if out.Code != 0 {
		return SendResult{}, &APIError{Code: out.Code, Msg: out.Msg, Status: http.StatusOK,
			Method: http.MethodPost, Path: path}
	}
	return SendResult{MessageID: out.Data.MessageID, ReceiveIDType: to.Type, ReceiveID: to.ID,
		At: time.Now().UTC()}, nil
}

// doJSON 一次 JSON HTTP（auth=true 注入 tenant token；非 2xx/业务 code!=0 统一转错误）。
func (c *Client) doJSON(ctx context.Context, method, path string, body, out any, auth bool) error {
	if c == nil {
		return fmt.Errorf("feishu: client 为 nil")
	}
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("feishu: 请求体编码失败: %w", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		return fmt.Errorf("feishu: 请求构建失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if auth {
		tok, err := c.TenantToken(ctx)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("feishu: %s %s 网络失败: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, bodyMax+1))
	if err != nil {
		return fmt.Errorf("feishu: 响应读取失败: %w", err)
	}
	if len(raw) > bodyMax {
		return fmt.Errorf("feishu: 响应超上限（1MiB）")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &APIError{Code: -1, Msg: tail(string(raw), 240), Status: resp.StatusCode, Method: method, Path: path}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("feishu: 响应非 JSON（%s %s）: %s", method, path, tail(string(raw), 200))
	}
	return nil
}

// truncateRunes 按 rune 安全截断至 n 字节内（不撕裂多字节字符）。
func truncateRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	for len(string(r)) > n && len(r) > 0 {
		r = r[:len(r)-1]
	}
	return string(r)
}

// tail 有界错误尾（不吞整段响应）。
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) > n {
		r = r[len(r)-n:]
	}
	return string(r)
}
