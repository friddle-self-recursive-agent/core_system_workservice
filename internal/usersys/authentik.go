// authentik.go —— #254 connect-ops-user-system-sso：外部 IdP（authentik）认证源。
//
// 设计依据（声明面）：concepts/user-system.md（ldap/sso 演进带完整用户结构与缓存）+
// 本 issue 验收（#/login 账号密码跳转、回跳登录态、GET /v1/users/me、退出后写面重新被拒）。
//
// 边界（与 builtin token 面的关系）：builtin 单用户 + token 授权路径原样保留（单机自用不强制
// 登录）；本文件只新增一条主体来源——外部 IdP 证明身份后写**现有** usersys 会话账本
// （Ledger.LoginExternal，零新会话存储）。凭据口径沿用 tokenRefs：client_secret 只以
// secret:/env: 引用词形出现在声明面，运行时经 SecretResolver 取值，值永不回显/入日志/事件。
//
// 协议：OIDC 授权码 + PKCE(S256) + state + nonce（state/nonce/verifier 只落服务端进程内存，
// 一次性消费、10 分钟过期）。authorize / token / userinfo 端点按 authentik 词形派生：
//
//	{issuer}/application/o/authorize/
//	{issuer}/application/o/token/
//	{issuer}/application/o/userinfo/
//	{issuer}/application/o/<appSlug>/end-session/
//
// issuer 若已带 /application/o/<slug>/ 前缀，自动剥离再派生（部署两种写法都可用）。
package usersys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Authentik 认证源错误（HTTP/连接器投影：ErrAuthConfig→503、ErrAuthState→400、
// ErrAuthExchange→502——错误词形可见，不静默降级本地信任）。
var (
	ErrAuthConfig   = errors.New("usersys: authentik 配置缺席或不完整")
	ErrAuthState    = errors.New("usersys: authentik state 无效/过期（重新发起登录）")
	ErrAuthExchange = errors.New("usersys: authentik 授权码兑换失败")
)

// DefaultAuthScopes authentik 最小 scope 集（issue #254 §二；groups 供 group→role 映射，
// authentik 需在 Provider 侧把 groups 放进 userinfo——缺席=roles 空）。
var DefaultAuthScopes = []string{"openid", "profile", "email", "groups"}

// AuthentikConfig 认证源声明（User.spec.auth.idp 或 ConnectorOps spec.config 同形）。
// 凭据字段一律引用词形（secret:/env:）——明文出现在声明面=拒绝执行。
type AuthentikConfig struct {
	Issuer            string            `json:"issuer"`                      // authentik 基址（http://203.0.113.x:9000 或 .../application/o/<slug>/）
	ClientID          string            `json:"clientId,omitempty"`          // OIDC client id（非秘密；与 clientIdRef 二选一）
	ClientIDRef       string            `json:"clientIdRef,omitempty"`       // secret:authentik-client-id / env:AUTHENTIK_CLIENT_ID（issue #254 凭据口径）
	ClientSecretRef   string            `json:"clientSecretRef"`             // secret:authentik-client-secret / env:AUTHENTIK_CLIENT_SECRET
	RedirectURI       string            `json:"redirectUri"`                 // https://<fio 域名>/v1/auth/callback
	AppSlug           string            `json:"appSlug,omitempty"`           // end-session 应用 slug（缺省从 issuer 路径解析）
	Scopes            []string          `json:"scopes,omitempty"`            // 缺省 openid profile email groups
	GroupRoles        map[string]string `json:"groupRoles,omitempty"`        // authentik group → role 引用（放 scheme）
	PostLoginRedirect string            `json:"postLoginRedirect,omitempty"` // 回跳控制台路径（缺省 /#/home）
	GroupClaim        string            `json:"groupClaim,omitempty"`        // groups 声明键（缺省 groups；兼容 ak_groups）
	TimeoutSeconds    int               `json:"timeoutSeconds,omitempty"`
}

// normalizeAuthConfig 缺省填平（New/Configure 共用单点；不改写声明原文）。
func normalizeAuthConfig(cfg AuthentikConfig) AuthentikConfig {
	cfg.Issuer = strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/")
	cfg.ClientID = strings.TrimSpace(cfg.ClientID)
	cfg.ClientIDRef = strings.TrimSpace(cfg.ClientIDRef)
	cfg.ClientSecretRef = strings.TrimSpace(cfg.ClientSecretRef)
	cfg.RedirectURI = strings.TrimSpace(cfg.RedirectURI)
	cfg.AppSlug = strings.TrimSpace(cfg.AppSlug)
	cfg.GroupClaim = strings.TrimSpace(cfg.GroupClaim)
	if cfg.GroupClaim == "" {
		cfg.GroupClaim = "groups"
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = append([]string{}, DefaultAuthScopes...)
	}
	if cfg.PostLoginRedirect == "" {
		cfg.PostLoginRedirect = "/#/home"
	}
	if cfg.TimeoutSeconds <= 0 {
		cfg.TimeoutSeconds = 15
	}
	return cfg
}

// Validate 配置完整性（登录发起前显式校验——缺口不猜测、不降级成本地信任）。
func (c AuthentikConfig) Validate() error {
	missing := []string{}
	if c.Issuer == "" {
		missing = append(missing, "issuer")
	}
	if c.ClientID == "" && c.ClientIDRef == "" {
		missing = append(missing, "clientId/clientIdRef")
	}
	if c.ClientSecretRef == "" {
		missing = append(missing, "clientSecretRef（引用式 secret:/env:）")
	}
	if c.RedirectURI == "" {
		missing = append(missing, "redirectUri")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: %s 缺席", ErrAuthConfig, strings.Join(missing, "、"))
	}
	if !strings.HasPrefix(c.ClientSecretRef, RefSecret) && !strings.HasPrefix(c.ClientSecretRef, RefEnv) {
		return fmt.Errorf("%w: clientSecretRef=%q 必须为 secret:/env: 引用（声明面零明文）", ErrAuthConfig, c.ClientSecretRef)
	}
	if c.ClientIDRef != "" && !strings.HasPrefix(c.ClientIDRef, RefSecret) && !strings.HasPrefix(c.ClientIDRef, RefEnv) {
		return fmt.Errorf("%w: clientIdRef=%q 必须为 secret:/env: 引用（声明面零明文）", ErrAuthConfig, c.ClientIDRef)
	}
	return nil
}

// Authentik 认证源（一个实例=一份声明配置 + 进程内一次性 state 账）。
type Authentik struct {
	mu       sync.Mutex
	cfg      AuthentikConfig
	resolver SecretResolver
	hc       *http.Client
	states   map[string]*authFlow
	now      func() time.Time
}

// authFlow 一次登录发起的服务端账（state→nonce/verifier/回跳；10 分钟一次性）。
type authFlow struct {
	ClientID      string
	Nonce         string
	Verifier      string
	RedirectAfter string
	ExpiresAt     time.Time
}

// ExternalIdentity 外部 IdP 证明的主体（groups→roles 已按声明映射）。
type ExternalIdentity struct {
	Subject  string   `json:"subject"`
	Username string   `json:"username"`
	Email    string   `json:"email"`
	Groups   []string `json:"groups"`
	Roles    []string `json:"roles"`
}

// NewAuthentik 构建认证源（无凭证安全：client secret 只在发起/兑换时解析）。
func NewAuthentik(resolver SecretResolver, cfg AuthentikConfig) *Authentik {
	cfg = normalizeAuthConfig(cfg)
	return &Authentik{
		cfg:      cfg,
		resolver: resolver,
		hc:       &http.Client{Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second},
		states:   map[string]*authFlow{},
		now:      time.Now,
	}
}

// Configure 声明面热注入（User/ConnectorOps 对象现读时调用；并发安全原子换装）。
func (a *Authentik) Configure(cfg AuthentikConfig) {
	cfg = normalizeAuthConfig(cfg)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = cfg
	a.hc = &http.Client{Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second}
}

// Config 当前声明快照（只出引用词，值不在内）。
func (a *Authentik) Config() AuthentikConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RolesForGroups 按 GroupRoles 映射组→角色引用（稳定排序去重；未声明的组不编造角色）。
func RolesForGroups(m map[string]string, groups []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, g := range groups {
		r := strings.TrimSpace(m[g])
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// authBase 从 issuer 派生 authentik 服务基址（剥离已带的 /application/o/... 路径）。
func authBase(issuer string) string {
	s := strings.TrimRight(issuer, "/")
	if i := strings.Index(s, "/application/o/"); i >= 0 {
		return s[:i]
	}
	return s
}

// appSlugOf 解析 end-session 所需应用 slug（配置优先；issuer 路径 .../o/<slug>/ 次之）。
func appSlugOf(cfg AuthentikConfig) string {
	if cfg.AppSlug != "" {
		return cfg.AppSlug
	}
	s := strings.TrimRight(cfg.Issuer, "/")
	marker := "/application/o/"
	i := strings.Index(s, marker)
	if i < 0 {
		return ""
	}
	rest := strings.Trim(s[i+len(marker):], "/")
	if strings.Contains(rest, "/") {
		return ""
	}
	return rest
}

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Begin 发起登录：生成 state/nonce/PKCE verifier 落服务端账，返回 authentik authorize URL。
// redirectAfter 只接受站内路径（/#/... 或 /...）——防开放重定向；非法值回落声明缺省。
func (a *Authentik) Begin(redirectAfter string) (loginURL, state string, err error) {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	if err := cfg.Validate(); err != nil {
		return "", "", err
	}
	if a.resolver == nil {
		return "", "", fmt.Errorf("%w: SecretResolver 未装配（secret:/env: 引用无法解析）", ErrAuthConfig)
	}
	if !strings.HasPrefix(redirectAfter, "/") || strings.HasPrefix(redirectAfter, "//") {
		redirectAfter = cfg.PostLoginRedirect
	}
	clientID := cfg.ClientID
	if cfg.ClientIDRef != "" {
		v, err := a.resolver.Resolve(cfg.ClientIDRef)
		if err != nil || v == "" {
			return "", "", fmt.Errorf("%w: client id 引用不可解析（%s）", ErrAuthConfig, cfg.ClientIDRef)
		}
		clientID = v
	}
	if clientID == "" {
		return "", "", fmt.Errorf("%w: client id 缺席", ErrAuthConfig)
	}
	state = randomToken()
	nonce := randomToken()
	verifier := randomToken()

	a.mu.Lock()
	now := a.now()
	for k, f := range a.states { // 过账回收（state 账只增不减会漂）
		if now.After(f.ExpiresAt) {
			delete(a.states, k)
		}
	}
	a.states[state] = &authFlow{ClientID: clientID, Nonce: nonce, Verifier: verifier, RedirectAfter: redirectAfter, ExpiresAt: now.Add(10 * time.Minute)}
	a.mu.Unlock()

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", cfg.RedirectURI)
	q.Set("scope", strings.Join(cfg.Scopes, " "))
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", pkceChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	base := authBase(cfg.Issuer)
	return strings.TrimRight(base, "/") + "/application/o/authorize/?" + q.Encode(), state, nil
}

// takeFlow 一次性消费 state（不存在/过期/已用=ErrAuthState）。
func (a *Authentik) takeFlow(state string) (*authFlow, error) {
	if state == "" {
		return nil, ErrAuthState
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	f, ok := a.states[state]
	if !ok {
		return nil, ErrAuthState
	}
	delete(a.states, state)
	if a.now().After(f.ExpiresAt) {
		return nil, ErrAuthState
	}
	return f, nil
}

// Exchange 授权码兑换：code+PKCE→token（client_secret 引用式取值）→userinfo→主体映射。
// 失败错误不携带 client_secret/code（响应体只保留 error 字段摘要——原因词可见但不泄漏凭据）。
func (a *Authentik) Exchange(ctx context.Context, code, state string) (*ExternalIdentity, string, error) {
	flow, err := a.takeFlow(state)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(code) == "" {
		return nil, "", ErrAuthState
	}
	a.mu.Lock()
	cfg := a.cfg
	hc := a.hc
	resolver := a.resolver
	a.mu.Unlock()
	if err := cfg.Validate(); err != nil {
		return nil, "", err
	}
	secret, err := resolver.Resolve(cfg.ClientSecretRef)
	if err != nil || secret == "" {
		return nil, "", fmt.Errorf("%w: client secret 引用不可解析（%s）", ErrAuthConfig, cfg.ClientSecretRef)
	}
	base := authBase(cfg.Issuer)
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", cfg.RedirectURI)
	form.Set("client_id", flow.ClientID)
	form.Set("client_secret", secret)
	form.Set("code_verifier", flow.Verifier)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/application/o/token/", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%w: token 端点不可达: %v", ErrAuthExchange, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("%w: token 端点 HTTP %d（%s）", ErrAuthExchange, resp.StatusCode, authErrorWord(body))
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
	}
	if err := json.Unmarshal(body, &tok); err != nil || tok.AccessToken == "" {
		return nil, "", fmt.Errorf("%w: token 响应缺 access_token", ErrAuthExchange)
	}
	ident, err := a.userinfo(ctx, hc, base, tok.AccessToken, cfg, flow.Nonce)
	if err != nil {
		return nil, "", err
	}
	return ident, flow.RedirectAfter, nil
}

// Whoami 按 access token 解析主体（userinfo 半边的独立入口——连接器 whoami op 同源）。
func (a *Authentik) Whoami(ctx context.Context, accessToken string) (*ExternalIdentity, error) {
	a.mu.Lock()
	cfg := a.cfg
	hc := a.hc
	a.mu.Unlock()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(accessToken) == "" {
		return nil, fmt.Errorf("%w: access token 缺席", ErrAuthExchange)
	}
	return a.userinfo(ctx, hc, authBase(cfg.Issuer), accessToken, cfg, "")
}

// userinfo 调 authentik userinfo 端点并映射主体（groups→roles 只在声明表命中时出角色）。
func (a *Authentik) userinfo(ctx context.Context, hc *http.Client, base, accessToken string, cfg AuthentikConfig, nonce string) (*ExternalIdentity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/application/o/userinfo/", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: userinfo 端点不可达: %v", ErrAuthExchange, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: userinfo HTTP %d（%s）", ErrAuthExchange, resp.StatusCode, authErrorWord(body))
	}
	var info map[string]any
	if err := json.Unmarshal(body, &info); err != nil {
		return nil, fmt.Errorf("%w: userinfo 响应不可解析", ErrAuthExchange)
	}
	// nonce 回声校验。
	if nonce != "" {
		if got, _ := info["nonce"].(string); got != "" && got != nonce {
			return nil, ErrAuthState
		}
	}
	ident := &ExternalIdentity{
		Subject:  strClaim(info, "sub"),
		Username: firstClaim(info, "preferred_username", "nickname", "name", "email", "sub"),
		Email:    strClaim(info, "email"),
		Groups:   groupsClaim(info, cfg.GroupClaim),
	}
	if ident.Subject == "" && ident.Username == "" {
		return nil, fmt.Errorf("%w: userinfo 缺 sub/preferred_username（无法确定主体）", ErrAuthExchange)
	}
	ident.Roles = RolesForGroups(cfg.GroupRoles, ident.Groups)
	return ident, nil
}

// LogoutURL authentik end-session 跳转地址（idTokenHint 可空；postLogout 只接受声明缺省/站内路径）。
func (a *Authentik) LogoutURL(idTokenHint, postLogout string) string {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	base := authBase(cfg.Issuer)
	slug := appSlugOf(cfg)
	end := strings.TrimRight(base, "/") + "/application/o/"
	if slug != "" {
		end += url.PathEscape(slug) + "/"
	}
	end += "end-session/"
	q := url.Values{}
	if idTokenHint != "" {
		q.Set("id_token_hint", idTokenHint)
	}
	if postLogout == "" || !strings.HasPrefix(postLogout, "/") || strings.HasPrefix(postLogout, "//") {
		postLogout = cfg.PostLoginRedirect
	}
	// OIDC post_logout_redirect_uri 须为绝对 URI：站内路径按 redirectUri 的 origin 补全。
	if strings.HasPrefix(postLogout, "/") && !strings.HasPrefix(postLogout, "//") && cfg.RedirectURI != "" {
		if u, err := url.Parse(cfg.RedirectURI); err == nil && u.Scheme != "" && u.Host != "" {
			postLogout = u.Scheme + "://" + u.Host + postLogout
		}
	}
	if postLogout != "" {
		q.Set("post_logout_redirect_uri", postLogout)
	}
	if len(q) == 0 {
		return end
	}
	return end + "?" + q.Encode()
}

// strClaim 字符串声明取值（非字符串/缺席=空）。
func strClaim(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

// firstClaim 按序取首个非空声明。
func firstClaim(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := strClaim(m, k); v != "" {
			return v
		}
	}
	return ""
}

// groupsClaim 组声明解析（[]string/[]any；缺省兼容 ak_groups——authentik 两种映射习惯）。
func groupsClaim(m map[string]any, claim string) []string {
	out := []string{}
	appendFrom := func(key string) {
		raw, ok := m[key]
		if !ok {
			return
		}
		switch v := raw.(type) {
		case []any:
			for _, it := range v {
				if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
		case []string:
			for _, s := range v {
				if strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
		case string:
			for _, s := range strings.Split(v, ",") {
				if strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
		}
	}
	appendFrom(claim)
	if claim != "ak_groups" {
		appendFrom("ak_groups")
	}
	sort.Strings(out)
	return out
}

// authErrorWord token/userinfo 错误体摘要（只出 error/error_description 词形，绝不回显请求
// 表单或凭据；解析不了=HTTP 状态词兜底）。
func authErrorWord(body []byte) string {
	var e struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &e); err == nil && (e.Error != "" || e.Description != "") {
		word := strings.TrimSpace(e.Error + " " + e.Description)
		if len(word) > 200 {
			word = word[:200] + "…"
		}
		return word
	}
	return "响应体不可解析"
}

// LoginExternal 外部 IdP 证明身份后写现有会话账本（零新会话存储；票据随机 256bit，
// 零上游 token 成分）。Username 落 user/global/<name>（已是 user/ 锚则原样）。
func (l *Ledger) LoginExternal(st Store, ident ExternalIdentity, now time.Time) (*LoginSession, error) {
	name := strings.TrimSpace(ident.Username)
	if name == "" {
		name = strings.TrimSpace(ident.Subject)
	}
	if name == "" {
		return nil, ErrUnauthorized
	}
	user := name
	if !strings.HasPrefix(user, "user/") {
		user = "user/global/" + user
	}
	display := strings.TrimSpace(ident.Username)
	if display == "" {
		display = ident.Subject
	}
	if d := strings.TrimSpace(ident.Email); display == "" {
		display = d
	}
	groups := append([]string{}, ident.Groups...)
	roles := append([]string{}, ident.Roles...)
	l.mu.Lock()
	tok := newSessionToken()
	sess := &LoginSession{
		Token: tok, User: user, Display: display, Email: ident.Email,
		Groups: groups, Roles: roles, AuthSource: "authentik",
		LoginAt: now, ExpiresAt: now.Add(l.idleTTL),
	}
	err := l.recordSession(sess)
	l.mu.Unlock()
	if err != nil {
		return nil, err
	}
	publishNoBlock(st, "UserLogin", user, fmt.Sprintf("user-login:%s", user), "info")
	if st != nil {
		_ = st.TouchLastSeen(user, now) // 非权威：SSO 主体可能不在文档面，失败只丢投影
	}
	return sess, nil
}

// SessionOf 按票取会话（只读诊断；不续期——续期走 Touch）。
func (l *Ledger) SessionOf(token string) (*LoginSession, bool) {
	if l.persistence != nil {
		session, err := l.persistence.ReadLoginSession(token, time.Now(), 0)
		return session, err == nil && session != nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.sessions[token]
	if !ok {
		return nil, false
	}
	c := *s
	return &c, true
}
