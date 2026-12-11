// issue472_envtoken_apply_test.go —— #472 回归：env-token 会话写面同权（读面 #463 投影
// 已生效，写面 apply 准入必须吃到同一 roles——workflow 停用/文档落稿不再拒判）。
//
// 表驱动（HTTP mux 级端到端，真实 apply 引擎 + 真实权限闸）：
//
//	① Bearer env-token → POST /v1/apply（Workflow，scope=global）通过（roles 命中 global/admin）
//	② 匿名（无凭据）→ 统一认证闸 401（无 token 部署=匿名主体照判 403，仍拒）
//	③ 错 token → 401 照拒
//	④ 本地信任面错误 roles 主体 → 权限闸 403 照拒（不搞全开）
//	⑤ /v1/auth/status 口径：tokenAuthed=true ⇒ authenticated=true（#472 前自相矛盾词形）
//	⑥ usersys 会话 roles 缺位 + token 在账 → 投影补齐 global/admin（#472 会话遮蔽补口）
package apiserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

// issue472Server 带 env-token 鉴权 + 真实写管线的测试宿主（global 面 Workflow 对象可写）。
func issue472Server(t *testing.T, token string) *httptest.Server {
	t.Helper()
	fixture472 := `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: Workflow, builtin: true, storage: global/workflows/<name>.yaml}
  eventTypes:
    - {type: DocApplied, source: core, defaultLevel: info, route: owner-workflow}
`
	sch, err := scheme.Load([]byte(fixture472))
	if err != nil {
		t.Fatalf("载入 fixture: %v", err)
	}
	ops, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ops.Close() })
	repo, err := repository.NewGit(t.TempDir(), sch, &repository.Options{Ops: ops})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	drafts := draft.NewStore(nil)
	engine := &apply.Engine{
		Sch: sch, Repo: repo, Bus: eventbus.NewBus(nil), Ops: ops, Drafts: drafts,
		Perm:    permission.NewLoadedSystem(), // 内置 global/admin seed 在册（#455）
		Subject: permission.Subject{User: "test", Roles: []string{permission.DefaultAdmin}},
	}
	ts := httptest.NewServer(New(sch, repo, engine, drafts, nil, nil, nil, nil, nil, WithAuthToken(token)))
	t.Cleanup(ts.Close)
	return ts
}

func issue472Apply(t *testing.T, ts *httptest.Server, token, subjectHeader string, dryRun bool) (int, map[string]any) {
	t.Helper()
	content := "apiVersion: core/v1\nkind: Workflow\nmetadata: {name: wf-472, scope: global}\nspec:\n  enabled: false\n  phases: [Idle]\n  transitions:\n  - {from: Idle, on: advance, to: Idle}\n"
	body := map[string]any{
		"kind": "Workflow", "scope": "global", "name": "wf-472",
		"fieldManager": "console:workflow-page", "content": content,
		"designAck": true, "dryRun": dryRun,
	}
	buf, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/apply", bytes.NewReader(buf))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if subjectHeader != "" {
		req.Header.Set(SubjectHeader, subjectHeader)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// 验收 1 表驱动：token 通道 × 期望结论。
func Test472EnvTokenApplyVerdicts(t *testing.T) {
	const tok = "secret-env-token"
	ts := issue472Server(t, tok)
	for _, tc := range []struct {
		name       string
		token      string
		subjHeader string
		wantStatus int
	}{
		{"bearer 全权会话写 global 面=过", tok, "", http.StatusOK},
		{"匿名（无凭据）=401 闸拒", "", "", http.StatusUnauthorized},
		{"错 token=401 照拒", "nope", "", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := issue472Apply(t, ts, tc.token, tc.subjHeader, false)
			if code != tc.wantStatus {
				t.Fatalf("status=%d body=%v（期望 %d）", code, body, tc.wantStatus)
			}
		})
	}
	// cookie 通道：?token= 命中落 cookie 后免 Bearer 写面同权。
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	// 先带 ?token= 访问豁免读面落 cookie。
	resp, err := client.Get(ts.URL + "/v1/auth/status?token=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	code, body := issue472ApplyWithClient(t, client, ts, "")
	if code != http.StatusOK {
		t.Fatalf("cookie 通道 apply 应过: status=%d body=%v", code, body)
	}
	// 匿名与错 token 照拒。
	for _, tc := range []struct {
		name, token string
		want        int
	}{
		{"匿名", "", http.StatusUnauthorized},
		{"错 token", "nope", http.StatusUnauthorized},
	} {
		code, body := issue472Apply(t, ts, tc.token, "", false)
		if code != tc.want {
			t.Fatalf("%s: status=%d body=%v（期望 %d）", tc.name, code, body, tc.want)
		}
	}
	// 本地信任面（无 token 部署）错误 roles 主体照判拒绝（不搞全开）。
	tsOpen := issue472Server(t, "")
	code2, body2 := issue472Apply(t, tsOpen, "", `{"user":"user/x/anon","roles":["role/unknown"]}`, true)
	if code2 != http.StatusForbidden {
		t.Fatalf("错误 roles 主体应 403 照拒: status=%d body=%v", code2, body2)
	}
}

func issue472ApplyWithClient(t *testing.T, client *http.Client, ts *httptest.Server, _ string) (int, map[string]any) {
	t.Helper()
	content := "apiVersion: core/v1\nkind: Workflow\nmetadata: {name: wf-472c, scope: global}\nspec:\n  enabled: false\n  phases: [Idle]\n  transitions:\n  - {from: Idle, on: advance, to: Idle}\n"
	body := map[string]any{
		"kind": "Workflow", "scope": "global", "name": "wf-472c",
		"fieldManager": "console:workflow-page", "content": content, "designAck": true,
	}
	buf, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/apply", bytes.NewReader(buf))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// 验收 4：/v1/auth/status 口径——tokenAuthed=true ⇒ authenticated=true（#472 前自相矛盾）。
func Test472AuthStatusCoherent(t *testing.T) {
	const tok = "secret-env-token"
	ts := issue472Server(t, tok)
	resp, err := http.Get(ts.URL + "/v1/auth/status?token=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if out["tokenAuthed"] != true || out["authenticated"] != true {
		t.Fatalf("tokenAuthed 应⇒ authenticated=true: %v", out)
	}
	if out["user"] != EnvTokenSubject {
		t.Fatalf("user 应投影 %s: %v", EnvTokenSubject, out)
	}
}

// issue472Store usersys.Store 最小假体（会话签发通路——零落库留痕）。
type issue472Store struct{}

func (issue472Store) UpsertBinding(string, usersys.Binding) error { return nil }
func (issue472Store) ListBindings() ([]usersys.Binding, error)    { return nil, nil }
func (issue472Store) UpsertPrefs(usersys.Prefs) error             { return nil }
func (issue472Store) GetPrefs(string) (usersys.Prefs, bool, error) {
	return usersys.Prefs{}, false, nil
}
func (issue472Store) TouchLastSeen(string, time.Time) error  { return nil }
func (issue472Store) Publish(string, string, string, string) {}

// 验收 6：usersys 会话 roles 缺位 + token 在账 → 投影补齐 global/admin（会话遮蔽补口）。
func Test472SessionRolesFallback(t *testing.T) {
	const tok = "secret-env-token"
	ledger := usersys.New()
	sess, err := ledger.Login(issue472Store{}, "user/global/noop-user", "pw", time.Now(), [][]string{{"", "pw"}})
	if err != nil {
		t.Fatalf("会话签发失败: %v", err)
	}
	var sub *permission.Subject
	h := withSessionSubject(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub = subjectFrom(r, nil)
	}), ledger, nil, tok)
	req := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	req.AddCookie(&http.Cookie{Name: usersSessionCookie, Value: sess.Token})
	req.Header.Set("Authorization", "Bearer "+tok)
	h.ServeHTTP(httptest.NewRecorder(), req)
	if sub == nil || sub.User != "user/global/noop-user" {
		t.Fatalf("会话主体应保持原用户身份: %+v", sub)
	}
	if len(sub.Roles) != 1 || sub.Roles[0] != permission.DefaultAdmin {
		t.Fatalf("会话 roles 缺位 + token 在账应补投影 global/admin: %+v", sub.Roles)
	}
	// 反面：token 缺席（仅会话票）→ roles 仍空=照判拒绝（不静默放行）。
	var sub2 *permission.Subject
	h2 := withSessionSubject(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub2 = subjectFrom(r, nil)
	}), ledger, nil, tok)
	req2 := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	req2.AddCookie(&http.Cookie{Name: usersSessionCookie, Value: sess.Token})
	h2.ServeHTTP(httptest.NewRecorder(), req2)
	if sub2 == nil || len(sub2.Roles) != 0 {
		t.Fatalf("token 缺席时不应补投影（照判拒绝）: %+v", sub2)
	}
}
