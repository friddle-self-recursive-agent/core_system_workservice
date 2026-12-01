package apiserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConsoleDistDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CORED_WEB_DIST", dir)
	if got := ConsoleDistDir(); got != dir {
		t.Fatalf("env 指向目录应直取：got %q want %q", got, dir)
	}
	t.Setenv("CORED_WEB_DIST", filepath.Join(dir, "missing"))
	if got := ConsoleDistDir(); got != "" {
		t.Fatalf("缺席目录=空串（不冒充可用）：got %q", got)
	}
}

func TestRegisterConsoleRoutes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "console.js"), []byte("window.CoreConsoleWeb={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "console.css"), []byte(".cc-app{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORED_WEB_DIST", dir)
	mux := http.NewServeMux()
	registerConsoleRoutes(&deps{}, mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/console", nil))
	if rec.Code != 200 {
		t.Fatalf("/console 应 200：got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "/static/console.js") || !strings.Contains(body, "data-core-console") {
		t.Fatalf("外壳应挂 console.js 与 #app 容器：%s", body)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/static/console.js", nil))
	if rec.Code != 200 || rec.Body.String() != "window.CoreConsoleWeb={};" {
		t.Fatalf("/static/console.js 应出产物：code=%d body=%q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/static/other.js", nil))
	if rec.Code != 404 {
		t.Fatalf("白名单外产物=404：got %d", rec.Code)
	}
}

func TestRegisterConsoleRoutesAbsentDist(t *testing.T) {
	t.Setenv("CORED_WEB_DIST", filepath.Join(t.TempDir(), "missing"))
	mux := http.NewServeMux()
	registerConsoleRoutes(&deps{}, mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/console", nil))
	if rec.Code != 404 {
		t.Fatalf("dist 缺席=不注册路由（404 诚实）：got %d", rec.Code)
	}
}
