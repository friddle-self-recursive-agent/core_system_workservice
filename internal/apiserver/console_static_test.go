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

// writeConsoleDist 造一份最小 #260 分块产物：boot/entry/chunk/css + version.json。
func writeConsoleDist(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"console.A1B2C3D4.js":        "export{};\n",
		"console.A1B2C3D4.css":       ".cc-app{}\n",
		"boot.B2C3D4E5.js":           "import('./console.A1B2C3D4.js');\n",
		"chunk-home.C3D4E5F6.js":     "export const home=1;\n",
		"chunk-shared.D4E5F6A7.js":   "export const shared=1;\n",
		"chunk-home.C3D4E5F6.js.map": `{"version":3,"sources":["home.js"]}`,
		"console.js":                 "/* compat alias */\n",
		"console.css":                "/* compat alias */\n",
		"version.json":               `{"version":"0.1.0","assets":{"js":"boot.B2C3D4E5.js","entry":"console.A1B2C3D4.js","boot":"boot.B2C3D4E5.js","css":"console.A1B2C3D4.css","chunks":{"home":"chunk-home.C3D4E5F6.js"}}}`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestConsoleShellUsesManifestHashedAssets(t *testing.T) {
	dir := writeConsoleDist(t)
	t.Setenv("CORED_WEB_DIST", dir)
	mux := http.NewServeMux()
	registerConsoleRoutes(&deps{}, mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/console", nil))
	if rec.Code != 200 {
		t.Fatalf("/console 应 200：got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "/static/boot.B2C3D4E5.js") {
		t.Fatalf("壳页应引用 manifest 的 boot 指纹名：%s", body)
	}
	if !strings.Contains(body, "/static/console.A1B2C3D4.css") {
		t.Fatalf("壳页应引用 manifest 的 css 指纹名：%s", body)
	}
	if strings.Contains(body, "?v=") {
		t.Fatalf("指纹名不应再拼 ?v=：%s", body)
	}
	if !strings.Contains(body, "data-core-console") {
		t.Fatalf("壳页应有挂载容器：%s", body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("壳页 Cache-Control=no-store：got %q", got)
	}
}

func TestConsoleStaticAssetsCacheAndWhitelist(t *testing.T) {
	dir := writeConsoleDist(t)
	t.Setenv("CORED_WEB_DIST", dir)
	mux := http.NewServeMux()
	registerConsoleRoutes(&deps{}, mux)

	cases := []struct {
		name      string
		code      int
		cache     string
		body      string
		ctypePart string
	}{
		{"boot.B2C3D4E5.js", 200, "public, max-age=31536000, immutable", "import('./console.A1B2C3D4.js')", "application/javascript"},
		/* 验收原文就是 curl 入口 console.<hash>.js：入口本身也必须 immutable。 */
		{"console.A1B2C3D4.js", 200, "public, max-age=31536000, immutable", "export{}", "application/javascript"},
		{"console.A1B2C3D4.css", 200, "public, max-age=31536000, immutable", ".cc-app", "text/css"},
		{"chunk-home.C3D4E5F6.js", 200, "public, max-age=31536000, immutable", "export const home", "application/javascript"},
		{"chunk-shared.D4E5F6A7.js", 200, "public, max-age=31536000, immutable", "export const shared", "application/javascript"},
		/* #260 排障面：sourcemap 保留且随指纹产物吃 immutable（URL 变即内容变）。 */
		{"chunk-home.C3D4E5F6.js.map", 200, "public, max-age=31536000, immutable", `"sources"`, "application/json"},
		{"version.json", 200, "no-store", `"assets"`, "application/json"},
		{"console.js", 200, "no-store", "compat alias", "application/javascript"},
		/* 白名单外/路径遍历/未知扩展一律 404。 */
		{"other.js", 404, "", "", ""},
		{"..%2Fconsole.js", 404, "", "", ""},
		{"sub/chunk-home.C3D4E5F6.js", 404, "", "", ""},
		{"secret.txt", 404, "", "", ""},
		{".hidden.js", 404, "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest("GET", "/static/"+tc.name, nil))
			if rec.Code != tc.code {
				t.Fatalf("%s code=%d want %d body=%q", tc.name, rec.Code, tc.code, rec.Body.String())
			}
			if tc.code != 200 {
				return
			}
			if got := rec.Header().Get("Cache-Control"); got != tc.cache {
				t.Fatalf("%s Cache-Control=%q want %q", tc.name, got, tc.cache)
			}
			if !strings.Contains(rec.Body.String(), tc.body) {
				t.Fatalf("%s body=%q 应含 %q", tc.name, rec.Body.String(), tc.body)
			}
			if !strings.Contains(rec.Header().Get("Content-Type"), tc.ctypePart) {
				t.Fatalf("%s Content-Type=%q 应含 %q", tc.name, rec.Header().Get("Content-Type"), tc.ctypePart)
			}
		})
	}
}

func TestConsoleShellFallsBackToCompatAliases(t *testing.T) {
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
	if body := rec.Body.String(); !strings.Contains(body, "/static/console.js?v=") || !strings.Contains(body, "data-core-console") {
		t.Fatalf("无 manifest 时回退兼容别名并带 v=：%s", body)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/static/console.js", nil))
	if rec.Code != 200 || rec.Body.String() != "window.CoreConsoleWeb={};" {
		t.Fatalf("/static/console.js 应出产物：code=%d body=%q", rec.Code, rec.Body.String())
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
