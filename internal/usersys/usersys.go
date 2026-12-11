// Package usersys —— builtin-user-system 基础协议运行面（#169 用户提报：登录/绑定/
// 通知管理三面落成对象、API 与 scheme）。
//
// 设计依据（声明面）：core_design/concepts/user-system.md（builtin=单用户+token 授权）+
// core_design/core/scheme.yaml（User.auth.tokenRefs / UserBinding / NotificationPreference
// 三个 kind 注册 + UserLogin/UserLoginFailed/UserBindingChanged/NotificationPrefsChanged
// 四个事件类型注册）。本包=三面的进程内账本与判定，HTTP 投影在 apiserver/routes_users.go。
//
// 凭据红线：token 只以引用词形（secret:/env: 或 connector:<name>:<op> 实时认证）声明在
// User.auth.tokenRefs，secret:/env: 登录校验经 SecretFace.Resolve 取值比对、connector: 词形
// 登录时实时调 connector op（stand-user-system#3）——值永不回显、永不入日志/事件（失败事件只记
// unauthorized 粗粒度词，原因细节零泄漏）。会话可经 ops DB 保存，原始票据只交给客户端。
// 账面事实（登录/绑定/偏好）继续落文档面/事件归档。
package usersys

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// 凭据引用前缀（与 repository credential 闸同源词形；provider.md 规则 2）。
const (
	RefSecret   = "secret:"
	RefEnv      = "env:"
	RefVault    = "vault:"
	RefKeychain = "keychain:"
	// RefConnector 实时认证引用词形前缀（connector:<name>:<op>，如 connector:connectops-ldap:user-auth
	// ——stand-user-system#3）：登录时不取值比对，而是携带候选凭据实时调该 connector op，
	// 非 error=认证通过。缺席/报错=fail-closed 一律不命中（绝不 fallback 放行）。
	RefConnector = "connector:"
	LoginSubject = "builtin-user" // builtin v0 唯一主体（User.builtinSet 同款锚）
)

// SecretResolver 凭据引用取值口面（secretstore.Store 满足）。
type SecretResolver interface {
	Resolve(source string) (string, error)
}

// TokenRefSource 登录凭据引用清单口面：返回 User.spec.auth.tokenRefs 声明（引用词形）。
// 实现侧从文档面 User 对象现读——声明面是唯一权威，本包不缓存。
type TokenRefSource interface {
	TokenRefs(ctx interface{ Done() <-chan struct{} }, user string) ([]string, error)
}

// ConnectorAuthFace connector: 词形实时认证口面（cored 装配侧实现——cli 通道调 connector
// op；stand-user-system#3）。user=登录主体尾名（LDAP 侧即 uid），password=候选凭据（即弃，
// 零日志零回显）。nil error=认证通过；任何 error=不通过（缺口由登录失败粗粒度词承担）。
type ConnectorAuthFace interface {
	Auth(ctx context.Context, connector, op, user, password string) error
}

// Expectation 登录凭据期望集（refs 装配口面产物）：Values=secret:/env: 词形解析后的值集
// （Login 原口径）；ConnectorRefs=connector: 词形原始引用（实时认证——不解析成值）。
type Expectation struct {
	Values        [][]string
	ConnectorRefs []string
	// NoCredReason 期望集为空时的缺口成因（issue #436：登录面 ErrNoCredentials 只报
	// 「tokenRefs 缺席」把「主体不在册」与「声明未落库」混为一词——装配侧据此字段透传
	// 具体缺口词，排障一眼可辨；空串=维持原词形）。仅修饰 ErrNoCredentials 文本，
	// errors.Is 判定与 env-token 直通零翻转。
	NoCredReason string
}

// 哨兵错误（HTTP 投影：ErrUnauthorized→401、ErrNoCredentials→503、ErrBadBinding→400、
// ErrBindingConflict→409、ErrBadPrefs→400、ErrNoUser→404）。
var (
	ErrSessionUnavailable = errors.New("usersys: 会话存储暂不可用")
	// ErrUnauthorized 凭据不匹配/缺失校验失败（粗粒度词——原因细节零泄漏）。
	ErrUnauthorized = errors.New("usersys: 登录凭据不匹配")
	// ErrNoCredentials 部署未声明任何 tokenRefs。
	ErrNoCredentials = errors.New("usersys: 部署未声明登录凭据（User.auth.tokenRefs 缺席）")
	// ErrNoUser 目标用户不在文档面。
	ErrNoUser = errors.New("usersys: 用户不在册")
	// ErrBadBinding 绑定请求词形越界（kind 枚举外/user 锚不符）。
	ErrBadBinding = errors.New("usersys: 绑定词形不合声明")
	// ErrBindingConflict 一个渠道一种绑定（同 user+kind 在册=冲突显式拒绝，scheme rules 同词）。
	ErrBindingConflict = errors.New("usersys: 该渠道绑定已在册（一个渠道一种绑定——冲突显式拒绝）")
	// ErrBadPrefs 偏好词形越界（渠道枚举外/minLevel 枚举外/时段格式错）。
	ErrBadPrefs = errors.New("usersys: 通知偏好词形不合声明")
)

// BindingKind 绑定渠道词汇（scheme.yaml UserBinding spec.kind 同源枚举）。
var BindingKind = map[string]bool{
	"dsh-token":   true,
	"ldap":        true,
	"sso":         true,
	"web-session": true,
}

// PrefsChannel 通知渠道词汇（NotificationPreference channels[].kind 同源枚举）。
var PrefsChannel = map[string]bool{"im": true, "email": true, "webhook": true}

// PrefsLevel 等级词汇（event.md log 式等级；minLevel 用户级下限同词汇）。
var PrefsLevel = map[string]bool{"debug": true, "info": true, "warn": true, "error": true, "fatal": true}

// LevelRank 等级序（debug<info<warn<error<fatal；workflow.LevelAtLeast 同序）。
var LevelRank = map[string]int{"debug": 1, "info": 2, "warn": 3, "error": 4, "fatal": 5}

// LoginSession 一次成功登录的会话票据。
type LoginSession struct {
	Token      string    // 会话票据（http.Cookie 值；随机 256bit，零用户凭据成分）
	User       string    // 登录主体（builtin v0 恒 builtin-user；SSO=user/global/<name>）
	Display    string    // 展示名（SSO userinfo；builtin 缺省=空=主体名兜底）
	Email      string    // 邮箱（SSO userinfo；builtin 缺省空）
	Groups     []string  // 主体组（SSO groups 声明；builtin 恒空）
	Roles      []string  // 映射角色（SSO group→role；builtin 恒空）
	AuthSource string    // 主体来源（builtin-token | authentik；空=builtin 兼容）
	LoginAt    time.Time // 登录时刻（status.lastSeen 回写依据）
	ExpiresAt  time.Time // 过期时刻（Idle 后过期=重新登录）
}

// Binding 一条绑定账行（UserBinding 对象的进程投影；权威=文档面对象）。
type Binding struct {
	Name    string `json:"name"`    // 对象名（ub-<user>-<kind>）
	User    string `json:"user"`    // 被绑用户锚（global/users/<name>）
	Kind    string `json:"kind"`    // 渠道词形
	Ref     string `json:"ref"`     // 渠道引用（凭据零明文——引用词或目录条目词）
	BoundBy string `json:"boundBy"` // 绑定主体留痕
	Active  bool   `json:"active"`
	BoundAt string `json:"boundAt,omitempty"`
}

// Prefs 一份通知偏好投影（NotificationPreference 对象的进程投影）。
type Prefs struct {
	Name      string            `json:"name"`
	User      string            `json:"user"`
	Channels  []PrefsChannelRow `json:"channels"`
	MinLevel  string            `json:"minLevel"`
	QuietFrom string            `json:"quietFrom,omitempty"`
	QuietTo   string            `json:"quietTo,omitempty"`
	UpdatedAt string            `json:"updatedAt,omitempty"`
}

// PrefsChannelRow 一条启用渠道（kind + 可选路由词）。
type PrefsChannelRow struct {
	Kind  string `json:"kind"`
	Route string `json:"route,omitempty"`
}

// Account 登录面回执投影（现登录主体：user/roles/lastSeen——user-system.md §3 同形）。
type Account struct {
	User       string   `json:"user"`                 // 主体名（builtin-user / SSO 用户名）
	Display    string   `json:"display"`              // spec.display（缺席=主体名兜底，不编造）
	Roles      []string `json:"roles"`                // spec.roles 引用清单
	Groups     []string `json:"groups,omitempty"`     // SSO 组（group→role 映射输入；builtin 空）
	AuthSource string   `json:"authSource,omitempty"` // 主体来源（builtin-token|authentik）
	LastSeen   string   `json:"lastSeen"`             // 最近登录时刻
}

// Ledger 三面账本（进程内投影+判定；权威=文档面/事件归档）。
// 写路径经各自的 Store 口面落文档面/事件，落成即投影翻转；失败=账面不翻转（显式报错）。
type Ledger struct {
	mu          sync.Mutex
	sessions    map[string]*LoginSession // 未配置持久库时的会话
	persistence SessionPersistence
	idleTTL     time.Duration
	bindings    map[string]*Binding // name → 绑定投影
	prefs       map[string]*Prefs   // name → 偏好投影
	connector   ConnectorAuthFace   // connector: 词形实时认证面（nil=词形一律不命中，fail-closed）
}

// Store 三面写通路口面（apiserver 侧装配：绑定为 UserBinding 对象 Apply、偏好为
// NotificationPreference 对象 Apply、lastSeen 为 User 对象读改写、事件经发布面）。
// 实现不得旁路 apply 管线（写路径唯一入口=Apply 三步闸门）。
type Store interface {
	// UpsertBinding 落一条 UserBinding 对象（rv=0 创建；在册=撤销/恢复翻转 active）。
	UpsertBinding(name string, b Binding) error
	// ListBindings 文档面在册绑定行（读面投影）。
	ListBindings() ([]Binding, error)
	// UpsertPrefs 落一份 NotificationPreference 对象。
	UpsertPrefs(p Prefs) error
	// GetPrefs 读一份偏好。
	GetPrefs(user string) (Prefs, bool, error)
	// TouchLastSeen 回写 User.status.lastSeen（登录事实——文档面 status 投影）。
	TouchLastSeen(user string, at time.Time) error
	// Publish 登录/绑定/偏好事件（类型注册校验+归档走既有发布面；失败不翻转账面）。
	Publish(typ, user, dedupKey string, level string)
}

// SessionPersistence stores login tickets separately from directory authentication.
type SessionPersistence interface {
	CreateLoginSession(session LoginSession) error
	ReadLoginSession(token string, now time.Time, ttl time.Duration) (*LoginSession, error)
	RemoveLoginSession(token string) error
	ActiveLoginSessions(now time.Time) ([]LoginSession, error)
}

func WithSessionPersistence(store SessionPersistence) Option {
	return func(l *Ledger) { l.persistence = store }
}

func (l *Ledger) recordSession(session *LoginSession) error {
	if l.persistence != nil {
		if err := l.persistence.CreateLoginSession(*session); err != nil {
			return ErrSessionUnavailable
		}
		return nil
	}
	l.sessions[session.Token] = session
	l.reapLocked(session.LoginAt)
	return nil
}

// Option Ledger 可调项。
type Option func(*Ledger)

// WithSessionTTL 会话空闲时长（缺省 24h）。
func WithSessionTTL(d time.Duration) Option {
	return func(l *Ledger) {
		if d > 0 {
			l.idleTTL = d
		}
	}
}

// WithConnectorAuth 注入 connector: 词形实时认证面（nil=零动作——该词形一律不命中，
// fail-closed 不 fallback 放行）。
func WithConnectorAuth(f ConnectorAuthFace) Option {
	return func(l *Ledger) { l.connector = f }
}

// New 构建三面账本（零值可用；绑定/偏好投影由装配侧 Reload 注入）。
func New(opts ...Option) *Ledger {
	l := &Ledger{
		sessions: map[string]*LoginSession{},
		bindings: map[string]*Binding{},
		prefs:    map[string]*Prefs{},
		idleTTL:  24 * time.Hour,
	}
	for _, o := range opts {
		o(l)
	}
	return l
}

func newSessionToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Login 登录判定（token 校验→会话）：expected=文档面 tokenRefs 逐条 Resolve 后的值集；
// got=请求凭据。命中其一=会话签发+lastSeen 回写+UserLogin 事件；全不命中=ErrUnauthorized
// +UserLoginFailed 事件（粗粒度词，原因细节零泄漏）。expected 空=ErrNoCredentials（诚实缺席）。
func (l *Ledger) Login(st Store, user string, got string, now time.Time, expected [][]string) (*LoginSession, error) {
	return l.LoginRefs(st, user, got, now, expected, nil)
}

// LoginRefs 登录判定（stand-user-system#3 扩展）：Values 同 Login 原口径（解析值比对）；
// ConnectorRefs=connector:<name>:<op> 词形——got 为空不外呼；逐条实时调 ConnectorAuthFace，
// 任一 nil error=命中。face 缺席/op 词形不合规/调用报错=该条不命中（fail-closed，绝不
// fallback 放行）；凭据零日志零回显——失败事件只记粗粒度词，connector 报错细节不进事件。
func (l *Ledger) LoginRefs(st Store, user string, got string, now time.Time, expected [][]string, connectorRefs []string) (*LoginSession, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if (len(expected) == 0 || allRefsEmpty(expected)) && len(connectorRefs) == 0 {
		publishNoBlock(st, "UserLoginFailed", user, fmt.Sprintf("user-login-failed:%s", user), "warn")
		return nil, ErrNoCredentials
	}
	hit := false
	for _, refs := range expected {
		for _, v := range refs {
			if v != "" && secretEqual(v, got) {
				hit = true
				break
			}
		}
		if hit {
			break
		}
	}
	if !hit && got != "" && l.connector != nil {
		for _, ref := range connectorRefs {
			name, op, ok := SplitConnectorRef(ref)
			if !ok {
				continue // 词形不合规=该条不命中
			}
			ctx, cancel := context.WithTimeout(context.Background(), connectorAuthTimeout)
			err := l.connector.Auth(ctx, name, op, subjectTail(user), got)
			cancel() // 凭据即弃——超时不重试（重试只会重放凭据）
			if err == nil {
				hit = true
				break
			}
		}
	}
	if !hit || got == "" {
		publishNoBlock(st, "UserLoginFailed", user, fmt.Sprintf("user-login-failed:%s", user), "warn")
		return nil, ErrUnauthorized
	}
	tok := newSessionToken()
	sess := &LoginSession{Token: tok, User: user, LoginAt: now, ExpiresAt: now.Add(l.idleTTL)}
	if err := l.recordSession(sess); err != nil {
		return nil, err
	}
	publishNoBlock(st, "UserLogin", user, fmt.Sprintf("user-login:%s", user), "info")
	if st != nil {
		_ = st.TouchLastSeen(user, now) // 非权威回写：失败只丢投影，登录已成立
	}
	return sess, nil
}

// connectorAuthTimeout 单条 connector 实时认证上限（LDAP bind 常规秒级；超时=不命中不重试）。
const connectorAuthTimeout = 15 * time.Second

// SplitConnectorRef 解析 connector:<name>:<op> 词形（stand-user-system#3）；name/op 均非空
// 才合规（不合规=不命中，fail-closed）。
func SplitConnectorRef(ref string) (name, op string, ok bool) {
	if !strings.HasPrefix(ref, RefConnector) {
		return "", "", false
	}
	rest := strings.TrimPrefix(ref, RefConnector)
	parts := strings.Split(rest, ":")
	if len(parts) != 2 {
		return "", "", false
	}
	name, op = parts[0], parts[1]
	if name == "" || op == "" {
		return "", "", false
	}
	return name, op, true
}

// subjectTail user 锚尾名（user/global/builtin-user → builtin-user——connector 侧主体词）。
func subjectTail(user string) string {
	if i := strings.LastIndexByte(user, '/'); i >= 0 {
		return user[i+1:]
	}
	return user
}

// Touch 会话续期（每次带票请求刷新空闲窗）。
func (l *Ledger) Touch(token string, now time.Time) (*LoginSession, bool) {
	if token == "" {
		return nil, false
	}
	if l.persistence != nil {
		session, err := l.persistence.ReadLoginSession(token, now, l.idleTTL)
		return session, err == nil && session != nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.sessions[token]
	if !ok || now.After(s.ExpiresAt) {
		if ok {
			delete(l.sessions, token) // 过期票回收
		}
		return nil, false
	}
	s.ExpiresAt = now.Add(l.idleTTL)
	return s, true
}

// Logout 注销（票即失效；幂等——不在册票照常成功）。
func (l *Ledger) Logout(token string) error {
	if token == "" {
		return nil
	}
	if l.persistence != nil {
		if err := l.persistence.RemoveLoginSession(token); err != nil {
			return ErrSessionUnavailable
		}
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.sessions, token)
	return nil
}

func (l *Ledger) reapLocked(now time.Time) {
	for k, s := range l.sessions {
		if now.After(s.ExpiresAt) {
			delete(l.sessions, k)
		}
	}
}

// Sessions 会话清单投影（只出元数据——票据零回显；诊断面用）。
func (l *Ledger) Sessions(now time.Time) []LoginSession {
	if l.persistence != nil {
		sessions, err := l.persistence.ActiveLoginSessions(now)
		if err != nil {
			return nil
		}
		sort.Slice(sessions, func(i, j int) bool { return sessions[i].LoginAt.After(sessions[j].LoginAt) })
		return sessions
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reapLocked(now)
	out := make([]LoginSession, 0, len(l.sessions))
	for _, s := range l.sessions {
		out = append(out, LoginSession{
			User: s.User, Display: s.Display, Email: s.Email,
			Groups: append([]string{}, s.Groups...), Roles: append([]string{}, s.Roles...),
			AuthSource: s.AuthSource, LoginAt: s.LoginAt, ExpiresAt: s.ExpiresAt,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LoginAt.After(out[j].LoginAt) })
	return out
}

func allRefsEmpty(expected [][]string) bool {
	for _, refs := range expected {
		for _, v := range refs {
			if v != "" {
				return false
			}
		}
	}
	return true
}

// secretEqual 恒时比较（凭据比对不泄漏长度/前缀信息）。
func secretEqual(a, b string) bool {
	if len(a) != len(b) {
		// 恒时路径仍需跑完——退化比较长度差时也走全字节扫描（简单实现取 max 长度扫描）。
		n := len(a)
		if len(b) > n {
			n = len(b)
		}
		var acc byte
		for i := 0; i < n; i++ {
			var ca, cb byte
			if i < len(a) {
				ca = a[i]
			}
			if i < len(b) {
				cb = b[i]
			}
			acc |= ca ^ cb
		}
		return acc == 0 && len(a) == len(b)
	}
	var acc byte
	for i := 0; i < len(a); i++ {
		acc |= a[i] ^ b[i]
	}
	return acc == 0
}

// ───────────────────────── 绑定面 ─────────────────────────

// CreateBinding 建绑定（一个渠道一种绑定：同 user+kind 在册=ErrBindingConflict）。
// 词形闸：kind 枚举外=ErrBadBinding；user 锚须与登录主体一致（builtin v0 只能绑自己）。
func (l *Ledger) CreateBinding(st Store, user, kind, ref, boundBy string, now time.Time) (*Binding, error) {
	if !BindingKind[kind] {
		return nil, fmt.Errorf("%w: kind=%q 不在词汇（dsh-token|ldap|sso|web-session）", ErrBadBinding, kind)
	}
	if user == "" || !strings.HasPrefix(user, "user/") {
		return nil, fmt.Errorf("%w: user 锚须为 user/<scope>/<name> 词形（实得 %q）", ErrBadBinding, user)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range l.bindings {
		if b.User == user && b.Kind == kind && b.Active {
			return nil, ErrBindingConflict
		}
	}
	name := bindingName(user, kind)
	b := Binding{Name: name, User: user, Kind: kind, Ref: ref, BoundBy: boundBy, Active: true,
		BoundAt: now.UTC().Format(time.RFC3339)}
	if st != nil {
		if err := st.UpsertBinding(name, b); err != nil {
			return nil, err
		}
	}
	l.bindings[name] = &b
	publishNoBlock(st, "UserBindingChanged", user, fmt.Sprintf("user-binding:%s:%s", user, kind), "info")
	return &b, nil
}

// RevokeBinding 撤销绑定。
func (l *Ledger) RevokeBinding(st Store, user, kind string, now time.Time) (*Binding, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	name := bindingName(user, kind)
	b, ok := l.bindings[name]
	if !ok || !b.Active {
		return nil, fmt.Errorf("%w: 绑定不在册（%s × %s）", ErrNoUser, user, kind)
	}
	b.Active = false
	if st != nil {
		if err := st.UpsertBinding(name, *b); err != nil {
			return nil, err
		}
	}
	publishNoBlock(st, "UserBindingChanged", user, fmt.Sprintf("user-binding:%s:%s", user, kind), "info")
	return b, nil
}

// Bindings 绑定清单投影（活跃优先；诊断/控制台列表数据源）。
func (l *Ledger) Bindings() []Binding {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Binding, 0, len(l.bindings))
	for _, b := range l.bindings {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// ReloadBindings 文档面绑定行注入（装配侧/测试装载；投影整体替换）。
func (l *Ledger) ReloadBindings(rows []Binding) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.bindings = map[string]*Binding{}
	for i := range rows {
		b := rows[i]
		l.bindings[b.Name] = &b
	}
}

func bindingName(user, kind string) string {
	// user 锚 user/<scope>/<name> → 对象名 ub-<name>-<kind>（同渠道一行）。
	parts := strings.Split(user, "/")
	uname := parts[len(parts)-1]
	return fmt.Sprintf("ub-%s-%s", uname, kind)
}

// ───────────────────────── 通知偏好面 ─────────────────────────

// SetPrefs 落/改通知偏好（渠道/等级词形闸；对齐 NotificationPreference 声明）。
func (l *Ledger) SetPrefs(st Store, user string, p Prefs, now time.Time) (*Prefs, error) {
	if len(p.Channels) == 0 {
		return nil, fmt.Errorf("%w: channels 空（至少启用一个渠道）", ErrBadPrefs)
	}
	for _, c := range p.Channels {
		if !PrefsChannel[c.Kind] {
			return nil, fmt.Errorf("%w: channel kind=%q 不在词汇（im|email|webhook）", ErrBadPrefs, c.Kind)
		}
	}
	if p.MinLevel == "" {
		p.MinLevel = "info" // 声明缺省词形（=info）
	}
	if !PrefsLevel[p.MinLevel] {
		return nil, fmt.Errorf("%w: minLevel=%q 不在词汇（debug|info|warn|error|fatal）", ErrBadPrefs, p.MinLevel)
	}
	if err := validateQuietHours(p.QuietFrom, p.QuietTo); err != nil {
		return nil, err
	}
	p.User = user
	p.UpdatedAt = now.UTC().Format(time.RFC3339)
	name := prefsName(user)
	if st != nil {
		if err := st.UpsertPrefs(p); err != nil {
			return nil, err
		}
	}
	l.mu.Lock()
	p.Name = name
	l.prefs[name] = &p
	l.mu.Unlock()
	publishNoBlock(st, "NotificationPrefsChanged", user, fmt.Sprintf("notify-prefs:%s", user), "info")
	return &p, nil
}

// PrefsOf 偏好读投影（缺席=零值+false；路由裁剪侧用 RouteAllowed）。
func (l *Ledger) PrefsOf(user string) (Prefs, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.prefs[prefsName(user)]
	if !ok {
		return Prefs{}, false
	}
	return *p, true
}

// ReloadPrefs 文档面偏好注入。
func (l *Ledger) ReloadPrefs(rows []Prefs) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prefs = map[string]*Prefs{}
	for i := range rows {
		p := rows[i]
		l.prefs[prefsName(p.User)] = &p
	}
}

// RouteAllowed 用户级路由裁剪判定（notification.md route.to 解析到人后按偏好裁剪）：
// 偏好缺席=缺省放行（builtin 单用户零偏好不吞通知——诚实缺省词形）；在册=渠道须启用
// 且等级达 minLevel；静默窗内只放 error|fatal。
func (l *Ledger) RouteAllowed(user, channel, level string, now time.Time) bool {
	p, ok := l.PrefsOf(user)
	if !ok {
		return true
	}
	enabled := false
	for _, c := range p.Channels {
		if c.Kind == channel {
			enabled = true
			break
		}
	}
	if !enabled {
		return false
	}
	if LevelRank[level] < LevelRank[p.MinLevel] {
		return false
	}
	if inQuietHours(p.QuietFrom, p.QuietTo, now) && LevelRank[level] < LevelRank["error"] {
		return false
	}
	return true
}

func prefsName(user string) string {
	parts := strings.Split(user, "/")
	return fmt.Sprintf("np-%s", parts[len(parts)-1])
}

// validateQuietHours 静默窗词形（HH:MM 两个；都空=不静默；只给一端=词形错）。
func validateQuietHours(from, to string) error {
	if from == "" && to == "" {
		return nil
	}
	if !isHHMM(from) || !isHHMM(to) {
		return fmt.Errorf("%w: quietHours 须为 HH:MM–HH:MM 两端（实得 %q–%q）", ErrBadPrefs, from, to)
	}
	return nil
}

func isHHMM(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	h, m := s[0:2], s[3:5]
	for _, seg := range []string{h, m} {
		for _, c := range seg {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

// inQuietHours 是否落在静默窗（支持跨午夜窗；解析不了=false 不裁剪）。
func inQuietHours(from, to string, now time.Time) bool {
	if !isHHMM(from) || !isHHMM(to) {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	f := hhmmMin(from)
	t := hhmmMin(to)
	if f == t {
		return false // 零长窗=不静默
	}
	if f < t {
		return cur >= f && cur < t
	}
	return cur >= f || cur < t // 跨午夜窗
}

func hhmmMin(s string) int {
	return int(s[0]-'0')*600 + int(s[1]-'0')*60 + int(s[3]-'0')*10 + int(s[4]-'0')
}

// publishNoBlock 事件发布（best-effort——事件是通知不是账面权威；失败不翻转判定结果）。
func publishNoBlock(st Store, typ, user, dedupKey, level string) {
	if st == nil {
		return
	}
	st.Publish(typ, user, dedupKey, level)
}

// ParseRefs 解析 tokenRefs 声明为值集（引用式取值；解析失败=该条空值跳过并随错误返回——
// 调用方把失败条目并入 expected 空集=该引用不参与判定）。
func ParseRefs(res SecretResolver, refs []string) [][]string {
	out := make([][]string, 0, len(refs))
	for _, r := range refs {
		v, err := res.Resolve(r)
		if err != nil {
			out = append(out, []string{""}) // 解析失败条目=空值（不命中；缺口经 ErrNoCredentials/失败事件可见）
			continue
		}
		out = append(out, []string{v})
	}
	return out
}

// SplitRefs tokenRefs 声明分拣（stand-user-system#3）：connector: 词形→实时引用清单，
// 其余→secretstore 解析路径（secret:/env: 既有词形零翻转）。
func SplitRefs(refs []string) (plain, connectorRefs []string) {
	for _, r := range refs {
		if strings.HasPrefix(r, RefConnector) {
			connectorRefs = append(connectorRefs, r)
			continue
		}
		plain = append(plain, r)
	}
	return plain, connectorRefs
}
