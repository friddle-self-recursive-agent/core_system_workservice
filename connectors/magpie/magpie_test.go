package magpie

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthGreenAndVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Fatalf("健康路径=%s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Fatalf("凭据未透传: %q", got)
		}
		w.Header().Set("X-Magpie-Version", "1.2.3")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	t.Setenv("MAGPIE_GATEWAY_KEY", "test-key")

	c := New(Config{BaseURL: srv.URL, HealthPath: "/health"})
	if err := c.Probe(context.Background()); err != nil {
		t.Fatalf("Probe 失败: %v", err)
	}
	raw, err := c.Invoke(context.Background(), "health", nil)
	if err != nil {
		t.Fatalf("health 失败: %v", err)
	}
	var res HealthResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.State != "ok" || res.Version != "1.2.3" || res.Status != 200 {
		t.Fatalf("健康回执不符: %+v", res)
	}
	if res.Source != TypeName {
		t.Fatalf("source=%q", res.Source)
	}
}

func TestHealthErrorIsExplicit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"no API key"}}`))
	}))
	defer srv.Close()
	t.Setenv("MAGPIE_GATEWAY_KEY", "")
	c := New(Config{BaseURL: srv.URL})
	_, err := c.health(context.Background())
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "no API key") {
		t.Fatalf("健康失败词形不符: %v", err)
	}
}

func TestWriteDisabledInstallReturnsSentinel(t *testing.T) {
	c := New(Config{})
	_, err := c.Invoke(context.Background(), "install", []byte(`{}`))
	if !errors.Is(err, ErrWriteDisabled) {
		t.Fatalf("写面关闭须返回 ErrWriteDisabled，得 %v", err)
	}
}

func TestSessionOpWithoutPathFailsExplicitly(t *testing.T) {
	c := New(Config{})
	_, err := c.Invoke(context.Background(), "session-usage", []byte(`{"sessionId":"s1"}`))
	if err == nil || !strings.Contains(err.Error(), "config.sessionPaths.session-usage") {
		t.Fatalf("未声明路径须显式失败，得 %v", err)
	}
}

func TestSessionOpUsesDeclaredPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/s1/usage" {
			t.Fatalf("路径=%s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"promptTokens":1,"completionTokens":2}`))
	}))
	defer srv.Close()
	t.Setenv("MAGPIE_GATEWAY_KEY", "k")
	c := New(Config{BaseURL: srv.URL, SessionPaths: map[string]string{
		"session-usage": "/v1/sessions/{sessionId}/usage",
	}})
	raw, err := c.Invoke(context.Background(), "session-usage", []byte(`{"sessionId":"s1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "promptTokens") {
		t.Fatalf("回执未透传: %s", raw)
	}
}

func TestUnknownWindowAndGroupByRejected(t *testing.T) {
	c := New(Config{})
	if _, err := c.metricQuery(context.Background(), map[string]string{"window": "2h"}); err == nil {
		t.Fatal("window=2h 应显式拒绝")
	}
	if _, err := c.metricQuery(context.Background(), map[string]string{"groupBy": "session"}); err == nil {
		t.Fatal("groupBy=session 应显式拒绝")
	}
}

func TestHTTPInstallRunsHealthAndMetric(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.Header().Set("X-Magpie-Version", "9.9.9")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/metrics":
			_, _ = w.Write([]byte(`{"samples":[{"provider":"p1","model":"m1","status":"200","promptTokens":10,"completionTokens":5,"elapsedMs":100}]}`))
		default:
			t.Fatalf("未知路径 %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	t.Setenv("MAGPIE_GATEWAY_KEY", "k")

	c := New(Config{Mode: "http", BaseURL: srv.URL, WriteEnabled: true})
	raw, err := c.Invoke(context.Background(), "install", []byte(`{"window":"1h"}`))
	if err != nil {
		t.Fatalf("http install 失败: %v", err)
	}
	var res InstallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Mode != "http" || len(res.Steps) != 2 {
		t.Fatalf("安装回执不符: %+v", res)
	}
	if res.Steps[0].ID != "health" || res.Steps[0].Status != "done" || res.Steps[1].ID != "metric" || res.Steps[1].Status != "done" {
		t.Fatalf("步骤序列不符: %+v", res.Steps)
	}
	if res.Metric == nil || res.Metric.Totals.TotalTokens != 15 || res.Metric.Samples != 1 {
		t.Fatalf("指标自检未取到数: %+v", res.Metric)
	}
}

func TestHTTPInstallFailsWhenMetricEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/metrics":
			_, _ = w.Write([]byte(`{"samples":[]}`))
		}
	}))
	defer srv.Close()
	t.Setenv("MAGPIE_GATEWAY_KEY", "k")
	c := New(Config{Mode: "http", BaseURL: srv.URL, WriteEnabled: true})
	_, err := c.Invoke(context.Background(), "install", []byte(`{}`))
	if err == nil {
		t.Fatal("指标为空时 install 应失败")
	}
	var ie *InstallError
	if !errors.As(err, &ie) {
		t.Fatalf("应返回 InstallError，得 %T", err)
	}
	if ie.Result.Steps[len(ie.Result.Steps)-1].Status != "failed" {
		t.Fatalf("失败步未标记 failed: %+v", ie.Result.Steps)
	}
}

func TestDockerInstallRequiresImage(t *testing.T) {
	t.Setenv("MAGPIE_GATEWAY_KEY", "k")
	c := New(Config{Mode: "docker", WriteEnabled: true})
	_, err := c.Invoke(context.Background(), "install", []byte(`{}`))
	if err == nil || !strings.Contains(err.Error(), "镜像") {
		t.Fatalf("docker 缺镜像须显式失败，得 %v", err)
	}
}

func TestInstallComponentMapsConfig(t *testing.T) {
	c := New(Config{
		ContainerName: "magpie", Image: "magpie:test", HostPort: 3425, ContainerPort: 3425,
		Volumes: []string{"magpie-data:/data"}, Env: []string{"K=V"}, HealthPath: "/health",
	})
	comp, err := c.installComponent()
	if err != nil {
		t.Fatal(err)
	}
	if comp.Name != "magpie" || comp.Image != "magpie:test" || comp.Ports[0] != 3425 ||
		comp.ContainerPort != 3425 || comp.Volumes[0] != "magpie-data:/data" || comp.Env[0] != "K=V" {
		t.Fatalf("组件投影不符: %+v", comp)
	}
}

type fakeSecrets map[string]string

func (f fakeSecrets) Secret(name string) (string, error) {
	if v, ok := f[name]; ok {
		return v, nil
	}
	return "", errors.New("secret not found: " + name)
}

func TestInstallComponentResolvesSecretRefs(t *testing.T) {
	SetSecretStore(fakeSecrets{"magpie-gateway-key": "gw-key", "magpie-web-key": "web-key"})
	t.Cleanup(func() { SetSecretStore(nil) })
	t.Setenv("MAGPIE_ENV_KEY", "env-key")
	c := New(Config{Image: "magpie:test", Env: []string{
		"MAGPIE_GATEWAY_KEY=secret:magpie-gateway-key",
		"MAGPIE_WEB_KEY=env:MAGPIE_ENV_KEY",
		"PLAIN=value",
	}})
	comp, err := c.installComponent()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"MAGPIE_GATEWAY_KEY=gw-key", "MAGPIE_WEB_KEY=env-key", "PLAIN=value"}
	if strings.Join(comp.Env, "|") != strings.Join(want, "|") {
		t.Fatalf("env 解析不符: %v", comp.Env)
	}
}

func TestInstallComponentSecretMissingIsExplicit(t *testing.T) {
	SetSecretStore(nil)
	t.Cleanup(func() { SetSecretStore(nil) })
	c := New(Config{Image: "magpie:test", Env: []string{"MAGPIE_GATEWAY_KEY=secret:magpie-gateway-key"}})
	if _, err := c.installComponent(); err == nil || !strings.Contains(err.Error(), "MAGPIE_GATEWAY_KEY") {
		t.Fatalf("秘密库缺席须显式失败，得 %v", err)
	}
}

func TestSanitizeName(t *testing.T) {
	if got := sanitizeName("Magpie Metric/Instance"); got != "magpie-metric-instance" {
		t.Fatalf("sanitize=%q", got)
	}
}
