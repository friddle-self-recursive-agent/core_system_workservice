package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/ghcred"
)

// issue329SecretStore 部署侧秘密库替身（零真实 secrets-db 依赖）。
type issue329SecretStore struct{ vals map[string]string }

func (s issue329SecretStore) Secret(name string) (string, error) {
	v, ok := s.vals[name]
	if !ok {
		return "", errors.New("secret 不存在: " + name)
	}
	return v, nil
}

// TestGHIssueTextRESTDirectViaSecretRef 用例③：REST 直连 + secretRef 凭据——
// mode=cli 无 gh CLI 环境（本进程零 gh CLI 调用，纯 REST），移除进程 env GH_TOKEN 后
// 仅保留 secret 声明，issue 原文获取成功（硬验收：去 env 化）。
func TestGHIssueTextRESTDirectViaSecretRef(t *testing.T) {
	const token = "secret-store-token-329"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 硬验收：认证头必须来自 secrets-db 解析值，不是 env（env 已清空）。
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			http.Error(w, "unauthorized: "+got, http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.URL.Path, "/repos/test-org/core_system_workservice/issues/42") {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"title": "REST 直连成功", "body": "secretRef 凭据面生效"})
	}))
	defer srv.Close()

	oldBase, oldResolver := ghAPIBase, ghTokenResolver
	defer func() { ghAPIBase, ghTokenResolver = oldBase, oldResolver }()
	ghAPIBase = srv.URL
	ghTokenResolver = ghcred.Resolver{
		SecretRef: "secret:cored-gh-token",
		Secrets:   issue329SecretStore{vals: map[string]string{"cored-gh-token": token}},
		Getenv:    func(string) string { return "" }, // env 恒缺席——去 env 化硬验收
	}
	t.Setenv("GH_TOKEN", "") // 进程 env 清空（即便生产 resolver 走真实 os.Getenv 也取不到）

	text, reason := issueBodyRead(nil, "test-org/core_system_workservice", 42)
	if text == "" {
		t.Fatalf("REST 直连应拿到 issue 原文（secretRef 凭据，env 缺席），reason=%s", reason)
	}
	for _, word := range []string{"#42", "REST 直连成功", "secretRef 凭据面生效"} {
		if !strings.Contains(text, word) {
			t.Fatalf("原文缺 %q: %q", word, text)
		}
	}
}

// TestGHIssueTextEnvDegradeNoteREST env 降级注记仍可走 REST（兼容期：声明面缺 ref → env GH_TOKEN）。
func TestGHIssueTextEnvDegradeNoteREST(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer legacy-env-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"title": "env 降级", "body": "兼容期"})
	}))
	defer srv.Close()

	oldBase, oldResolver := ghAPIBase, ghTokenResolver
	defer func() { ghAPIBase, ghTokenResolver = oldBase, oldResolver }()
	ghAPIBase = srv.URL
	ghTokenResolver = ghcred.Resolver{SecretRef: "", Secrets: nil, Getenv: func(k string) string {
		if k == ghcred.EnvFallbackVar {
			return "legacy-env-token"
		}
		return ""
	}}
	text, reason := issueBodyRead(nil, "test-org/repo", 7)
	if text == "" || !strings.Contains(text, "env 降级") {
		t.Fatalf("env 降级 REST 应成功，text=%q reason=%s", text, reason)
	}
}
