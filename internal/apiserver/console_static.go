// console_static.go —— #181 控制台静态入口（console 前端 HTTP 面）。
//
// 现象（2026-11-30 用户实证）：web/dist 已有构建产物（console.js/console.css，
// 含 workflows/runs/approvals 页面），但 cored 只有 /v1 API 与 /healthz——
// /console 与 /static/console.js 一律 404，dsh web 也不挂载；用户按习惯访问
// #/workflows 等路由只得到 dsh 会话首页（hash 路由静默失效）。
//
// 本文件补最小 serve 面：
//   - GET /console          → 单页外壳（#app 容器 + /static/console.js 自动挂载）；
//   - GET /static/console.{js,css} → web/dist 构建产物（同源 /v1 直连，BASES 缺省）。
//
// dist 目录解析顺序：CORED_WEB_DIST 环境变量 → 可执行文件同级 web/dist → ./web/dist →
// ../web/dist。缺席=路由不注册（/console 仍 404 诚实词形，不冒充空页）。
package apiserver

import (
	"strconv"
	"time"

	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// ConsoleDistDir 解析 console dist 目录（缺席=空串——调用方据实不注册路由）。
func ConsoleDistDir() string {
	if v := strings.TrimSpace(os.Getenv("CORED_WEB_DIST")); v != "" {
		if st, err := os.Stat(v); err == nil && st.IsDir() {
			return v
		}
	}
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "web", "dist")
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			return cand
		}
	}
	for _, cand := range []string{"web/dist", "../web/dist"} {
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			return cand
		}
	}
	return ""
}

// consoleIndexHtml 单页外壳（console.js 自动挂载 [data-core-console]/#app——main.js 约定）。
// consoleAssetStamp 进程启动戳：作为 console.js/css 的查询串，部署重启即换——避免
// 「前端改了用户看不到」（反代给 asset 加了 max-age 长缓存，实测 74845s）。
var consoleAssetStamp = strconv.FormatInt(time.Now().Unix(), 36)

func consoleIndexHtml() string {
	v := "?v=" + consoleAssetStamp
	return "<!doctype html><html lang=\"zh\"><head><meta charset=\"utf-8\">" +
		"<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">" +
		"<title>Fio Console</title>" +
		"<link rel=\"stylesheet\" href=\"/static/console.css" + v + "\"></head>" +
		"<body><div id=\"app\" data-core-console></div>" +
		"<script src=\"/static/console.js" + v + "\"></script></body></html>"
}

// registerConsoleRoutes 注册 /console 与 /static/console.{js,css}（dist 缺席=不注册，404 诚实）。
func registerConsoleRoutes(_ *deps, mux *http.ServeMux) {
	dir := ConsoleDistDir()
	if dir == "" {
		return
	}
	shell := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(consoleIndexHtml()))
	}
	mux.HandleFunc("GET /console", shell)
	// 根路径直出 console 外壳（2026-12-02 用户令「https://core-agent.service.code27.cn/ 直接就是
	// core_console」）：域名根=控制台，不再需要 /console 后缀；后端 API 仍在 /v1/* 与 /static/*。
	mux.HandleFunc("GET /{$}", shell)
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/static/")
		// 白名单：只出 dist 两件产物（零目录穿越面）
		if name != "console.js" && name != "console.css" {
			http.NotFound(w, r)
			return
		}
		p := filepath.Join(dir, name)
		data, err := os.ReadFile(p) // #nosec G304 -- name 白名单收敛
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ct := "application/javascript; charset=utf-8"
		if strings.HasSuffix(name, ".css") {
			ct = "text/css; charset=utf-8"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		_, _ = w.Write(data)
	})
}
