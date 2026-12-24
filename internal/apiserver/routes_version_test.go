package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// versionTestServer 最小装配（fixture scheme 恒在；版本面零依赖其他 face）。
func versionTestServer(t *testing.T, opts ...Option) *httptest.Server {
	t.Helper()
	sch, err := scheme.Load([]byte(fixture))
	if err != nil {
		t.Fatalf("load scheme: %v", err)
	}
	return httptest.NewServer(New(sch, nil, nil, nil, nil, nil, nil, nil, nil, opts...))
}

// TestVersionFaceReadInjected /v1/version 投影构建注入（与 cored version 同一真值，经 Option 装配）。
func TestVersionFaceReadInjected(t *testing.T) {
	ts := versionTestServer(t, WithVersion("v0.7.3", "abcdef1234567890", "2026-11-29T00:00:00Z"))
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/v1/version")
	if err != nil {
		t.Fatalf("GET /v1/version: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d want 200", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := body["verifyGate"]; ok {
		t.Fatal("version must not expose local audit configuration")
	}
	for k, want := range map[string]any{
		"version": "v0.7.3", "commit": "abcdef1", "shortCommit": "abcdef1",
		"buildTime": "2026-11-29T00:00:00Z", "built": "2026-11-29T00:00:00Z", "injected": true, "note": "",
	} {
		if got := body[k]; got != want {
			t.Fatalf("%s=%v want %v", k, got, want)
		}
	}
}

// TestVersionFaceHonestAbsence 未注入/unknown 一律空串 + injected=false（诚实降级，不编造 commit）。
func TestVersionFaceHonestAbsence(t *testing.T) {
	for _, info := range [][3]string{
		{"", "", ""},
		{"", "unknown", "unknown"},
	} {
		ts := versionTestServer(t, WithVersion(info[0], info[1], info[2]))
		resp, err := http.Get(ts.URL + "/v1/version")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		resp.Body.Close()
		ts.Close()
		for _, k := range []string{"version", "commit", "buildTime"} {
			if got := body[k]; got != "" {
				t.Fatalf("%s=%v want empty (info=%+v)", k, got, info)
			}
		}
		if body["injected"] != false {
			t.Fatalf("injected=%v want false", body["injected"])
		}
		if body["note"] != "版本未注入" {
			t.Fatalf("note=%v want 版本未注入", body["note"])
		}
	}
}

// TestVersionFaceRegisteredWithoutOption 零 Option 也恒注册（旧装配/测试零迁移）。
func TestVersionFaceRegisteredWithoutOption(t *testing.T) {
	ts := versionTestServer(t)
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/v1/version")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d want 200", resp.StatusCode)
	}
}
