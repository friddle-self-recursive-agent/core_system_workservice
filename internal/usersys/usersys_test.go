// usersys_test.go —— #169 builtin-user-system 基础协议三面机械回归：
// 登录（命中/失败/无凭据/会话过期/注销/恒时比较）、绑定（词形闸/冲突显式拒绝/撤销/幂等）、
// 通知偏好（词形闸/缺省词形/静默窗跨午夜/路由裁剪）、事件发布零旁路账面翻转。
package usersys

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// memStore 假写通路（事件与落库行留痕可断言）。
type memStore struct {
	bindings []Binding
	prefs    map[string]Prefs
	events   [][3]string // typ / user / dedupKey
	lastSeen map[string]time.Time
}

func newMemStore() *memStore {
	return &memStore{prefs: map[string]Prefs{}, lastSeen: map[string]time.Time{}}
}

func (m *memStore) UpsertBinding(name string, b Binding) error {
	for i := range m.bindings {
		if m.bindings[i].Name == name {
			m.bindings[i] = b
			return nil
		}
	}
	m.bindings = append(m.bindings, b)
	return nil
}

func (m *memStore) ListBindings() ([]Binding, error) { return m.bindings, nil }

func (m *memStore) UpsertPrefs(p Prefs) error { m.prefs[p.User] = p; return nil }

func (m *memStore) GetPrefs(user string) (Prefs, bool, error) {
	p, ok := m.prefs[user]
	return p, ok, nil
}

func (m *memStore) TouchLastSeen(user string, at time.Time) error {
	m.lastSeen[user] = at
	return nil
}

func (m *memStore) Publish(typ, user, dedupKey, level string) {
	m.events = append(m.events, [3]string{typ, user, dedupKey})
}

// res 假凭据解析（secret:X→val-X；env:Y→val-Y；其它=错误）。
type res struct{}

func (res) Resolve(source string) (string, error) {
	switch {
	case strings.HasPrefix(source, RefSecret):
		return "val-" + strings.TrimPrefix(source, RefSecret), nil
	case strings.HasPrefix(source, RefEnv):
		return "val-" + strings.TrimPrefix(source, RefEnv), nil
	}
	return "", errors.New("不支持的引用")
}

func TestLoginHitAndMiss(t *testing.T) {
	st := newMemStore()
	l := New()
	now := time.Now()
	expected := ParseRefs(res{}, []string{RefSecret + "console", RefEnv + "BAK"})
	// 命中其一
	s, err := l.Login(st, "user/global/builtin-user", "val-console", now, expected)
	if err != nil || s == nil || s.Token == "" {
		t.Fatalf("命中登录应签发会话: s=%v err=%v", s, err)
	}
	if s.User != "user/global/builtin-user" {
		t.Fatalf("会话主体=%q", s.User)
	}
	if _, ok := l.Touch(s.Token, now.Add(time.Minute)); !ok {
		t.Fatal("有效票应通过 Touch")
	}
	// 失败
	if _, err := l.Login(st, "user/global/builtin-user", "wrong", now, expected); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("错误凭据应 ErrUnauthorized: %v", err)
	}
	// 失败留痕（UserLoginFailed）且不泄漏原因细节（账面只有粗粒度事件）
	found := false
	for _, e := range st.events {
		if e[0] == "UserLoginFailed" {
			found = true
		}
		if e[0] == "UserLoginFailed" && strings.Contains(strings.Join(e[:], ","), "wrong") {
			t.Fatal("失败事件不得携带凭据成分")
		}
	}
	if !found {
		t.Fatal("失败事件未落（UserLoginFailed）")
	}
	// 成功事件在册 + lastSeen 回写
	if st.lastSeen["user/global/builtin-user"].IsZero() {
		t.Fatal("成功登录应回写 lastSeen")
	}
	okLogin := false
	for _, e := range st.events {
		if e[0] == "UserLogin" {
			okLogin = true
		}
	}
	if !okLogin {
		t.Fatal("成功事件未落（UserLogin）")
	}
}

func TestLoginNoCredentials(t *testing.T) {
	st := newMemStore()
	l := New()
	if _, err := l.Login(st, "user/global/builtin-user", "x", time.Now(), nil); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("无凭据声明应 ErrNoCredentials: %v", err)
	}
	if _, err := l.Login(st, "user/global/builtin-user", "x", time.Now(), [][]string{{"", ""}}); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("全空引用应 ErrNoCredentials: %v", err)
	}
	// 解析失败的引用条目=空值（不命中；缺口可见）
	got := ParseRefs(res{}, []string{"plain-token"})
	if len(got) != 1 || got[0][0] != "" {
		t.Fatalf("解析失败条目应空值: %v", got)
	}
}

func TestSessionExpiryAndLogout(t *testing.T) {
	st := newMemStore()
	l := New(WithSessionTTL(time.Hour))
	now := time.Now()
	s, err := l.Login(st, "user/global/builtin-user", "val-console", now, ParseRefs(res{}, []string{RefSecret + "console"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.Touch(s.Token, now.Add(2*time.Hour)); ok {
		t.Fatal("过 TTL 票应过期")
	}
	// 续期后再注销
	s2, _ := l.Login(st, "user/global/builtin-user", "val-console", now, ParseRefs(res{}, []string{RefSecret + "console"}))
	l.Touch(s2.Token, now.Add(time.Minute))
	l.Logout(s2.Token)
	if _, ok := l.Touch(s2.Token, now.Add(2*time.Minute)); ok {
		t.Fatal("注销后票应失效")
	}
	// 会话投影零票据回显
	for _, row := range l.Sessions(now) {
		if row.Token != "" {
			t.Fatal("会话投影不得携带票据")
		}
	}
}

func TestBindingLifecycle(t *testing.T) {
	st := newMemStore()
	l := New()
	now := time.Now()
	user := "user/global/builtin-user"
	b, err := l.CreateBinding(st, user, "dsh-token", "secret:dsh-console-token", "igniter", now)
	if err != nil {
		t.Fatalf("建绑定应成功: %v", err)
	}
	if b.Name != "ub-builtin-user-dsh-token" || !b.Active {
		t.Fatalf("绑定行=%+v", b)
	}
	// 同渠道再建=冲突显式拒绝
	if _, err := l.CreateBinding(st, user, "dsh-token", "secret:other", "console", now); !errors.Is(err, ErrBindingConflict) {
		t.Fatalf("同渠道再建应 ErrBindingConflict: %v", err)
	}
	// 词形闸
	if _, err := l.CreateBinding(st, user, "pigeon", "", "console", now); !errors.Is(err, ErrBadBinding) {
		t.Fatalf("kind 枚举外应 ErrBadBinding: %v", err)
	}
	if _, err := l.CreateBinding(st, "", "ldap", "", "console", now); !errors.Is(err, ErrBadBinding) {
		t.Fatalf("user 锚缺失应 ErrBadBinding: %v", err)
	}
	// 撤销 + 幂等
	if _, err := l.RevokeBinding(st, user, "dsh-token", now); err != nil {
		t.Fatalf("撤销应成功: %v", err)
	}
	if _, err := l.RevokeBinding(st, user, "dsh-token", now); !errors.Is(err, ErrNoUser) {
		t.Fatalf("重复撤销应 ErrNoUser 词形: %v", err)
	}
	// 撤销后可重建（冲突闸只看活跃行）
	if _, err := l.CreateBinding(st, user, "dsh-token", "secret:dsh-console-token", "console", now); err != nil {
		t.Fatalf("撤销后重建应成功: %v", err)
	}
	// 绑定变化事件在册
	n := 0
	for _, e := range st.events {
		if e[0] == "UserBindingChanged" {
			n++
		}
	}
	if n < 3 {
		t.Fatalf("绑定变化事件数=%d", n)
	}
}

func TestPrefsValidationAndRouting(t *testing.T) {
	st := newMemStore()
	l := New()
	now := time.Now()
	user := "user/global/builtin-user"
	p, err := l.SetPrefs(st, user, Prefs{Channels: []PrefsChannelRow{{Kind: "im"}, {Kind: "email", Route: "ops@x"}}, MinLevel: "warn", QuietFrom: "22:00", QuietTo: "08:00"}, now)
	if err != nil {
		t.Fatalf("好偏好应放行: %v", err)
	}
	if p.MinLevel != "warn" || p.UpdatedAt == "" {
		t.Fatalf("偏好投影=%+v", p)
	}
	// 词形闸
	if _, err := l.SetPrefs(st, user, Prefs{Channels: []PrefsChannelRow{{Kind: "fax"}}}, now); !errors.Is(err, ErrBadPrefs) {
		t.Fatalf("渠道枚举外应拦: %v", err)
	}
	if _, err := l.SetPrefs(st, user, Prefs{Channels: []PrefsChannelRow{{Kind: "im"}}, MinLevel: "loud"}, now); !errors.Is(err, ErrBadPrefs) {
		t.Fatalf("等级枚举外应拦: %v", err)
	}
	if _, err := l.SetPrefs(st, user, Prefs{Channels: nil}, now); !errors.Is(err, ErrBadPrefs) {
		t.Fatalf("空渠道应拦: %v", err)
	}
	if _, err := l.SetPrefs(st, user, Prefs{Channels: []PrefsChannelRow{{Kind: "im"}}, QuietFrom: "22:00"}, now); !errors.Is(err, ErrBadPrefs) {
		t.Fatalf("静默窗单端应拦: %v", err)
	}
	// minLevel 缺省词形=info（单发校验后恢复 warn 偏好继续路由判定）。
	p2, err := l.SetPrefs(st, user, Prefs{Channels: []PrefsChannelRow{{Kind: "webhook"}}}, now)
	if err != nil || p2.MinLevel != "info" {
		t.Fatalf("缺省 minLevel 应=info: %+v %v", p2, err)
	}
	if _, err := l.SetPrefs(st, user, Prefs{Channels: []PrefsChannelRow{{Kind: "im"}, {Kind: "email", Route: "ops@x"}}, MinLevel: "warn", QuietFrom: "22:00", QuietTo: "08:00"}, now); err != nil {
		t.Fatalf("恢复 warn 偏好: %v", err)
	}
	// 路由裁剪：warn 级 im 命中（minLevel=warn）；debug 级被裁——取窗外时刻（静默窗
	// 22:00–08:00 之外），时间相关判定固定锚不随跑测时刻漂移。
	day := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)
	if !l.RouteAllowed(user, "im", "warn", day) {
		t.Fatal("warn 级 im 应放行")
	}
	if l.RouteAllowed(user, "im", "debug", day) {
		t.Fatal("debug 级低于 minLevel 应裁剪")
	}
	if l.RouteAllowed(user, "webhook", "warn", day) {
		t.Fatal("未启用渠道应裁剪")
	}
	// 静默窗：minLevel=warn 时 info 本就被裁——降回 minLevel=info 后判静默窗
	// （14:00 不在 22:00–08:00 → info 放行；23:00 在窗内 → info 裁、fatal 放）。
	if _, err := l.SetPrefs(st, user, Prefs{Channels: []PrefsChannelRow{{Kind: "im"}}, MinLevel: "info", QuietFrom: "22:00", QuietTo: "08:00"}, now); err != nil {
		t.Fatalf("降级偏好: %v", err)
	}
	night := time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC)
	if !l.RouteAllowed(user, "im", "info", day) {
		t.Fatal("窗外 info 应放行")
	}
	if l.RouteAllowed(user, "im", "info", night) {
		t.Fatal("窗内 info 应裁剪")
	}
	if !l.RouteAllowed(user, "im", "fatal", night) {
		t.Fatal("窗内 fatal 应放行（静默只压 error 以下）")
	}
	// 偏好缺席=缺省放行（不吞通知）
	if !l.RouteAllowed("user/global/nobody", "im", "debug", now) {
		t.Fatal("无偏好应缺省放行")
	}
	// 偏好变化事件在册（只对成功落库发——4 次有效 SetPrefs；词形闸拒绝不发不冒充变更）。
	n := 0
	for _, e := range st.events {
		if e[0] == "NotificationPrefsChanged" {
			n++
		}
	}
	if n < 4 {
		t.Fatalf("偏好变化事件数=%d", n)
	}
}

func TestQuietHoursCrossMidnight(t *testing.T) {
	if !inQuietHours("22:00", "08:00", time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC)) {
		t.Fatal("跨午夜窗内（03:00）应判静默")
	}
	if inQuietHours("22:00", "08:00", time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("窗外应判非静默")
	}
	if inQuietHours("10:00", "10:00", time.Now()) {
		t.Fatal("零长窗应判非静默")
	}
	if inQuietHours("bad", "08:00", time.Now()) {
		t.Fatal("坏词形应判非静默（不裁剪不冒充）")
	}
}

func TestSecretEqual(t *testing.T) {
	if !secretEqual("abc", "abc") {
		t.Fatal("同值应等")
	}
	if secretEqual("abc", "abd") {
		t.Fatal("异值不等")
	}
	if secretEqual("abc", "abcd") || secretEqual("abcd", "abc") {
		t.Fatal("异长不等")
	}
	if secretEqual("", "x") || secretEqual("x", "") {
		t.Fatal(`空串不判命中（登录侧 got=="" 已另拦）`)
	}
}

func TestReloadAndProject(t *testing.T) {
	st := newMemStore()
	l := New()
	l.ReloadBindings([]Binding{{Name: "ub-x-ldap", User: "user/global/x", Kind: "ldap", Active: true}})
	l.ReloadPrefs([]Prefs{{Name: "np-x", User: "user/global/x", Channels: []PrefsChannelRow{{Kind: "email"}}, MinLevel: "error"}})
	rows := l.Bindings()
	if len(rows) != 1 || rows[0].Kind != "ldap" {
		t.Fatalf("绑定投影=%v", rows)
	}
	if _, ok := l.PrefsOf("user/global/x"); !ok {
		t.Fatal("偏好投影应命中")
	}
	_ = st
}
