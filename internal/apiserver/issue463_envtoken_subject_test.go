// issue463_envtoken_subject_test.go —— #463 回归：env-token 会话主体投影。
//
// 生产面 bug：env-token（core_token cookie / Bearer）请求过统一认证闸却拿不到
// X-Core-Subject 角色投影——审批批准 DesignDoc 落稿（core/design-docs write）与
// workflow 停用（global write）双双被拒。修复后 token 在账=全权会话
// （user/global/env-token + global/admin，与 envTokenMeAccount 口径同源）。
package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
)

// tokenSubjectOf 经 withSessionSubject 后请求解析出的主体。
func tokenSubjectOf(t *testing.T, token, bearer string) *permission.Subject {
	t.Helper()
	var sub *permission.Subject
	h := withSessionSubject(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub = subjectFrom(r, nil)
	}), nil, nil, token)
	req := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	h.ServeHTTP(httptest.NewRecorder(), req)
	return sub
}

func Test463EnvTokenSubjectInjected(t *testing.T) {
	const tok = "secret-env-token"
	sub := tokenSubjectOf(t, tok, tok)
	if sub == nil || sub.User != EnvTokenSubject {
		t.Fatalf("env-token 请求应投影 %s 主体: %+v", EnvTokenSubject, sub)
	}
	if len(sub.Roles) != 1 || sub.Roles[0] != "global/admin" {
		t.Fatalf("env-token 主体应带 global/admin 角色: %+v", sub.Roles)
	}
	if sub.Source != SubjectSourceSession {
		t.Fatalf("来源应标注 session: %q", sub.Source)
	}
}

// 三个受理通道（Bearer / core_token cookie / ?token=）同源投影。
func Test463EnvTokenChannelsSameProjection(t *testing.T) {
	const tok = "secret-env-token"
	channels := []struct {
		name   string
		mutate func(*http.Request)
	}{
		{"bearer", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }},
		{"cookie", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: CoreTokenCookie, Value: tok}) }},
		{"query", func(r *http.Request) { r.URL.RawQuery = "token=" + tok }},
	}
	for _, ch := range channels {
		var sub *permission.Subject
		h := withSessionSubject(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sub = subjectFrom(r, nil)
		}), nil, nil, tok)
		req := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
		ch.mutate(req)
		h.ServeHTTP(httptest.NewRecorder(), req)
		if sub == nil || sub.User != EnvTokenSubject || len(sub.Roles) == 0 {
			t.Fatalf("通道 %s 未投影全权主体: %+v", ch.name, sub)
		}
	}
}

// 错 token / 无 token = 匿名照判拒绝（不静默放行）。
func Test463EnvTokenAnonymousWithoutToken(t *testing.T) {
	for _, tc := range []struct{ name, token, bearer string }{
		{"no-token", "", ""},
		{"wrong-token", "secret-env-token", "nope"},
		{"disabled", "", "anything"},
	} {
		sub := tokenSubjectOf(t, tc.token, tc.bearer)
		if sub != nil && sub.User == EnvTokenSubject {
			t.Fatalf("%s 不应获得 env-token 主体投影: %+v", tc.name, sub)
		}
	}
}

// 权限闸三验收：① core/design-docs write 应过 ② global write 应过
// ③ 无关域 write 仍拒（全权≠全开）。
func Test463EnvTokenPermissionVerdicts(t *testing.T) {
	const tok = "secret-env-token"
	var sub *permission.Subject
	h := withSessionSubject(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub = subjectFrom(r, nil)
	}), nil, nil, tok)
	req := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	h.ServeHTTP(httptest.NewRecorder(), req)

	sys := permission.NewLoadedSystem() // 内置 global/admin seed 在册
	judge := permission.ByRole
	// env-token=全权会话（global/admin 持 */*）——两个被拒面均应放行。
	for _, scope := range []string{"core/design-docs", "global"} {
		if err := sys.Check(*sub, scope, "write", judge); err != nil {
			t.Fatalf("scope %s write 应放行: %v", scope, err)
		}
	}
	// 不搞全开：角色/主体空缺的匿名主体对任何域仍拒（fail-closed 不变）。
	anon := &permission.Subject{User: "user/x/anon"}
	for _, scope := range []string{"core/design-docs", "global", "some/other-domain"} {
		if err := sys.Check(*anon, scope, "write", judge); err == nil {
			t.Fatalf("匿名主体 scope %s write 仍应拒（不搞全开）", scope)
		}
	}
	raw, _ := json.Marshal(sub)
	if !strings.Contains(string(raw), EnvTokenSubject) {
		t.Fatalf("主体序列化异常: %s", raw)
	}
}
