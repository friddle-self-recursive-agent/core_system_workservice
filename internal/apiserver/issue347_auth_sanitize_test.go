// issue347_auth_sanitize_test.go —— #347 统一认证闸（读面 401）+ 错误响应脱敏回归锚测：
// ① 任意认证源在册（env-token / mTLS client-cert / Authentik SSO / usersys 凭据 / authRequired）
//    时，GET /v1/workflows/runs?source=store、GET /v1/objects/...、GET /v1/design-docs/...
//    未认证一律 401（不直达 handler、不泄露业务/存储错误），豁免清单（/healthz、/v1/auth/*）照常放行；
// ② 错误响应脱敏：DB 表名/列名/SQL 错误码（rt_run_records / Error 1054 / Unknown column）、
//    git rev-parse 命令输出与仓路径、宿主绝对路径一律不透出到 HTTP JSON 响应，原始错误落服务端日志。
package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type errRunStore347 struct{ err error }

func (e errRunStore347) ListRuns(limit int, since int64) ([]runtimestore.RunRow, error) {
	return nil, e.err
}

type errObjectSource347 struct{ err error }

func (e errObjectSource347) Get(ctx context.Context, kind, scope, name string) (*repository.Object, error) {
	return nil, e.err
}

func (e errObjectSource347) List(ctx context.Context, kind, scope string) ([]*repository.Object, error) {
	return nil, e.err
}

// initEmptyDesignRepo347 建最小真 git 设计文档仓（只含 README.md，缺 rule/rule_eng.md）。
func initEmptyDesignRepo347(t *testing.T) (string, *docrepo.Set) {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	git("init", "-q")
	git("config", "user.name", "t")
	git("config", "user.email", "t@t")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# core\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md")
	git("commit", "-q", "-m", "seed")
	set, err := docrepo.NewSet("core=" + root)
	if err != nil {
		t.Fatal(err)
	}
	return root, set
}

// Test347UnifiedAuthGateOnSensitiveReadFaces 覆盖 #347 核心根因：
// 即使未设 CORE_SYSTEM_AUTH_TOKEN，只要 mTLS / SSO / usersys 凭据 / authRequired 任一启用，
// runs / objects / design-docs 三个敏感读面匿名请求一律 401（绝不直达 handler）。
func Test347UnifiedAuthGateOnSensitiveReadFaces(t *testing.T) {
	_, dd := initEmptyDesignRepo347(t)
	dbErr := errors.New("runtimestore: rt_run_records 列举: Error 1054 (42S22): Unknown column 'title' in 'SELECT'")
	objErr := fmt.Errorf("%w: DesignDoc/global/rule-inner-agent", repository.ErrNotFound)

	sensitivePaths := []string{
		"/v1/workflows/runs?source=store",
		"/v1/objects/DesignDoc/rule-inner-agent?scope=global",
		"/v1/design-docs/core/rule/rule_eng.md",
	}

	newBaseOpts := func(extra ...Option) []Option {
		opts := []Option{
			WithRunRecordStore(errRunStore347{err: dbErr}),
			WithDesignDocs(dd),
		}
		return append(opts, extra...)
	}

	t.Run("mtls_without_env_token_gates_http_face", func(t *testing.T) {
		ca := mtlsCA(t)
		ts := httptest.NewServer(New(testScheme(t), errObjectSource347{err: objErr}, nil, nil, nil, workflow.NewRunLog(nil), nil, nil, nil,
			newBaseOpts(WithClientCertAuth(ca, nil))...))
		defer ts.Close()
		for _, p := range sensitivePaths {
			resp, err := http.Get(ts.URL + p)
			if err != nil {
				t.Fatalf("GET %s: %v", p, err)
			}
			bodyBytes, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("mTLS 无 env-token 时匿名 %s 应 401，实得 %d: %s", p, resp.StatusCode, bodyBytes)
			}
			for _, leak := range []string{"rt_run_records", "Error 1054", "Unknown column", "rev-parse", "对象不存在"} {
				if strings.Contains(string(bodyBytes), leak) {
					t.Fatalf("401 响应不应含内部词 %q: %s", leak, bodyBytes)
				}
			}
		}
		// 豁免面仍可达且 auth/status 如实声明 certAuth+authGate。
		hz, err := http.Get(ts.URL + "/healthz")
		if err != nil || hz.StatusCode != http.StatusOK {
			t.Fatalf("/healthz 应豁免 200: err=%v resp=%v", err, hz)
		}
		hz.Body.Close()
		stResp, err := http.Get(ts.URL + "/v1/auth/status")
		if err != nil {
			t.Fatal(err)
		}
		defer stResp.Body.Close()
		if stResp.StatusCode != http.StatusOK {
			t.Fatalf("/v1/auth/status 应豁免 200，实得 %d", stResp.StatusCode)
		}
		var st map[string]any
		_ = json.NewDecoder(stResp.Body).Decode(&st)
		if st["certAuth"] != true || st["authGate"] != true {
			t.Fatalf("mTLS 模式下 auth/status 应报 certAuth=true authGate=true，实得 %v", st)
		}
	})

	t.Run("sso_without_env_token_gates_and_cookie_passes", func(t *testing.T) {
		ledger := usersys.New()
		cfg := &usersys.AuthentikConfig{
			Issuer: "https://idp.example", ClientID: "cid", ClientSecretRef: "env:DUMMY",
			RedirectURI: "https://core.example/v1/auth/callback", AppSlug: "core",
		}
		authn := usersys.NewAuthentik(envResolver{}, usersys.AuthentikConfig{})
		ts := httptest.NewServer(New(testScheme(t), errObjectSource347{err: objErr}, nil, nil, nil, workflow.NewRunLog(nil), nil, nil, nil,
			newBaseOpts(
				WithUsers(ledger, newFakeUsersStore(), nil, nil),
				WithAuthentik(authn, func() (*usersys.AuthentikConfig, error) { return cfg, nil }),
			)...))
		defer ts.Close()
		for _, p := range sensitivePaths {
			resp, err := http.Get(ts.URL + p)
			if err != nil {
				t.Fatalf("GET %s: %v", p, err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("SSO 无 env-token 时匿名 %s 应 401，实得 %d", p, resp.StatusCode)
			}
		}
		// 带有效 SSO 会话 cookie 放行到 handler（404=到达 handler 而非 401）。
		sess, err := ledger.LoginExternal(nil, usersys.ExternalIdentity{Subject: "u1", Username: "alice"}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/design-docs/core/rule/rule_eng.md", nil)
		req.AddCookie(&http.Cookie{Name: usersSessionCookie, Value: sess.Token})
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			t.Fatalf("有效 SSO 会话应过 401 闸，实得 401")
		}
	})

	t.Run("usersys_credentials_without_env_token_gates", func(t *testing.T) {
		refs := func(user string) usersys.Expectation {
			if user == "user/global/"+usersys.LoginSubject {
				return usersys.Expectation{Values: [][]string{{"pw-123"}}}
			}
			return usersys.Expectation{}
		}
		ts := httptest.NewServer(New(testScheme(t), errObjectSource347{err: objErr}, nil, nil, nil, workflow.NewRunLog(nil), nil, nil, nil,
			newBaseOpts(WithUsers(usersys.New(), newFakeUsersStore(), refs, nil))...))
		defer ts.Close()
		for _, p := range sensitivePaths {
			resp, err := http.Get(ts.URL + p)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("usersys 凭据在册时匿名 %s 应 401，实得 %d", p, resp.StatusCode)
			}
		}
	})

	t.Run("auth_required_env_and_option_gates", func(t *testing.T) {
		t.Setenv(EnvAuthRequiredName, "true")
		ts := httptest.NewServer(New(testScheme(t), errObjectSource347{err: objErr}, nil, nil, nil, workflow.NewRunLog(nil), nil, nil, nil,
			newBaseOpts()...))
		defer ts.Close()
		for _, p := range sensitivePaths {
			resp, err := http.Get(ts.URL + p)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("CORE_SYSTEM_AUTH_REQUIRED=true 时匿名 %s 应 401，实得 %d", p, resp.StatusCode)
			}
		}
	})
}

// Test347ErrorResponseSanitization 验证即便已过认证到达 handler，DB 表列名/SQL 错误、
// git rev-parse 输出与仓路径、宿主绝对路径亦不会泄露给客户端（原始错误仍落服务端日志）。
func Test347ErrorResponseSanitization(t *testing.T) {
	prevLog := log.Writer()
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(prevLog) })

	repoRoot, dd := initEmptyDesignRepo347(t)
	dbErr := errors.New("runtimestore: rt_run_records 列举: Error 1054 (42S22): Unknown column 'title' in 'SELECT'")
	objDBErr := errors.New("sql: Error 1146 (42S02): Table 'docs.objects' doesn't exist at /var/lib/core/docs.db")

	ts := httptest.NewServer(New(testScheme(t), errObjectSource347{err: objDBErr}, nil, nil, nil, workflow.NewRunLog(nil), nil, nil, nil,
		WithAuthToken("sekrit"),
		WithRunRecordStore(errRunStore347{err: dbErr}),
		WithDesignDocs(dd),
	))
	defer ts.Close()

	authGet := func(path string) (int, map[string]any, string) {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer sekrit")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out, string(raw)
	}

	// ① runs?source=store 500 不透出 DB 表名/列名/SQL 错误码，服务端日志保留完整错误。
	code, _, raw := authGet("/v1/workflows/runs?source=store")
	if code != http.StatusInternalServerError {
		t.Fatalf("runs store 失败应 500，实得 %d: %s", code, raw)
	}
	for _, leak := range []string{"rt_run_records", "Error 1054", "42S22", "Unknown column", "title", "SELECT", "runtimestore"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("runs 500 泄露内部存储细节 %q: %s", leak, raw)
		}
	}
	if !strings.Contains(logBuf.String(), "rt_run_records") {
		t.Fatalf("服务端日志应保留原始 DB 错误以便排障，实得: %s", logBuf.String())
	}

	// ② design-docs 404 不透出 git rev-parse / exit status / fatal: / 仓绝对路径。
	code, out, raw := authGet("/v1/design-docs/core/rule/rule_eng.md")
	if code != http.StatusNotFound {
		t.Fatalf("design-docs 缺席应 404，实得 %d: %s", code, raw)
	}
	for _, leak := range []string{"git rev-parse", "exit status", "fatal:", repoRoot} {
		if strings.Contains(raw, leak) {
			t.Fatalf("design-docs 404 泄露 git/路径细节 %q: %s", leak, raw)
		}
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "文档不存在") {
		t.Fatalf("design-docs 404 应保留可读业务提示，实得: %v", out)
	}

	// ③ objects 500 不透出 SQL/表名/宿主文件路径。
	code, _, raw = authGet("/v1/objects/Agent/demo?scope=global")
	if code != http.StatusInternalServerError {
		t.Fatalf("objects 存储错误应 500，实得 %d: %s", code, raw)
	}
	for _, leak := range []string{"Error 1146", "42S02", "/var/lib/core/docs.db", "docs.objects"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("objects 500 泄露内部存储细节 %q: %s", leak, raw)
		}
	}
}

// Test347SanitizeAPIErrorCases 单测 writeJSON 兜底脱敏函数：命中泄露即脱敏，正常业务错误零误伤。
func Test347SanitizeAPIErrorCases(t *testing.T) {
	for _, detail := range []string{"mongodb://db.example.invalid", "mongodb+srv://db.example.invalid", "E11000 duplicate key error collection: docs.doc", "server selection error: timeout"} {
		if got := sanitizeAPIError(500, "读取失败: "+detail); got != "读取失败" {
			t.Fatalf("MongoDB detail leaked: %s", got)
		}
	}
	// 500 SQL/表名泄露 → 只留安全业务前缀。
	got := sanitizeAPIError(http.StatusInternalServerError,
		"run 持久投影读取失败: runtimestore: rt_run_records 列举: Error 1054 (42S22): Unknown column 'title' in 'SELECT'")
	if got != "run 持久投影读取失败" {
		t.Fatalf("500 SQL 脱敏期望安全前缀，实得 %q", got)
	}
	// 404 括号内 git rev-parse 泄露 → 剥离括号尾，留主句。
	got404 := sanitizeAPIError(http.StatusNotFound,
		"docrepo: 文档不存在（HEAD 无此文件）: core/rule/rule_eng.md（git rev-parse HEAD:rule/rule_eng.md: exit status 128）")
	if strings.Contains(got404, "git rev-parse") || strings.Contains(got404, "exit status") || !strings.Contains(got404, "core/rule/rule_eng.md") {
		t.Fatalf("404 git 脱敏不达预期: %q", got404)
	}
	// 正常业务错误原样保留（零误伤既有契约）。
	safe := []struct {
		code int
		msg  string
	}{
		{http.StatusUnauthorized, "unauthorized"},
		{http.StatusNotFound, "repository: 对象不存在: Agent/global/demo"},
		{http.StatusNotFound, `repository: 对象不存在: Nope/global/absent（kind "Nope" 未注册）`},
		{http.StatusInternalServerError, "context panic: w6ctx boom"},
		{http.StatusBadRequest, "spec.permissions[0].scope 不能为空"},
	}
	for _, c := range safe {
		if out := sanitizeAPIError(c.code, c.msg); out != c.msg {
			t.Errorf("正常业务错误(%d)不应被误脱敏: want %q got %q", c.code, c.msg, out)
		}
	}
}
