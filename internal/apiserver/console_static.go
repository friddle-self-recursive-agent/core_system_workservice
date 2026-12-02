// console_static.go —— #181 控制台静态入口（console 前端 HTTP 面）。
//
// 现象（2026-11-30 用户实证）：web/dist 已有构建产物（console.js/console.css，
// 含 workflows/runs/approvals 页面），但 cored 只有 /v1 API 与 /healthz——
// /console 与 /static/console.js 一律 404，dsh web 也不挂载；用户按习惯访问
// #/workflows 等路由只得到 dsh 会话首页（hash 路由静默失效）。
//
// 本文件补最小 serve 面：
//   - GET /console          → 单页外壳（#app 容器 + boot.<hash>.js 自动挂载）；
//   - GET /static/<asset>   → web/dist 构建产物（同源 /v1 直连，BASES 缺省）。
//
// #260（2026-12-02 用户令「dist 分文件 + 内容哈希 + 长缓存」）：
//   - 壳页只 no-store；版本文件/兼容别名 no-store；
//   - 内容哈希产物（console.<hash8>.js|css、chunk-<name>.<hash8>.js、boot.<hash8>.js、
//     *.map）一律 `public, max-age=31536000, immutable`——URL 变即内容变；
//   - 静态白名单从「硬编码 console.js/css」放宽到「目录 + 扩展名白名单 + 路径遍历拒绝」，
//     否则新 chunk/boot 一律 404；
//   - 壳页按 dist/version.json manifest 取 boot/css 指纹名；manifest 缺席回退兼容别名。
//
// dist 目录解析顺序：CORED_WEB_DIST 环境变量 → 可执行文件同级 web/dist → ./web/dist →
// ../web/dist。缺席=路由不注册（/console 仍 404 诚实词形，不冒充空页）。
package apiserver

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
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

// consoleAssetStamp 进程启动戳：无 manifest 的旧 dist 仍用 ?v= 打破反代缓存。
var consoleAssetStamp = strconv.FormatInt(time.Now().Unix(), 36)

/* 内容哈希产物：esbuild [hash] 为 8 位 base32（大写字母+数字），不是 sha 十六进制。
 * 只认「.<8位>.js|css」及其 .map——与构建器命名一一对应，别名/版本文件不匹配。 */
var consoleHashAssetRe = regexp.MustCompile(`\.[0-9A-Za-z]{8}\.(?:js|css)(?:\.map)?$`)

/* 静态名白名单：单段文件名、字母数字开头、不含路径分隔符；防止 ../ 与绝对路径。 */
var consoleAssetNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// consoleManifest 是 dist/version.json 的最小读面（#258 版本自证 + #260 资产清单）。
type consoleManifest struct {
	Assets struct {
		JS     string            `json:"js"`
		Entry  string            `json:"entry"`
		Boot   string            `json:"boot"`
		CSS    string            `json:"css"`
		Chunks map[string]string `json:"chunks"`
	} `json:"assets"`
}

// consoleShellAssets 取壳页要引用的 boot/css（manifest 优先，缺席回退兼容别名）。
func consoleShellAssets(dir string) (boot, css string, hashed bool) {
	boot, css = "console.js", "console.css"
	data, err := os.ReadFile(filepath.Join(dir, "version.json")) // #nosec G304 -- dir 来自 ConsoleDistDir，文件名固定
	if err != nil {
		return boot, css, false
	}
	var m consoleManifest
	if json.Unmarshal(data, &m) != nil {
		return boot, css, false
	}
	if b := strings.TrimSpace(m.Assets.Boot); b != "" {
		boot = b
	} else if j := strings.TrimSpace(m.Assets.JS); j != "" {
		boot = j
	}
	if c := strings.TrimSpace(m.Assets.CSS); c != "" {
		css = c
	}
	return boot, css, consoleHashAssetRe.MatchString(boot) && consoleHashAssetRe.MatchString(css)
}

func consoleIndexHtml(dir string) string {
	boot, css, hashed := consoleShellAssets(dir)
	v := "?v=" + consoleAssetStamp
	if !hashed {
		boot += v
		css += v
	}
	// 壳页只留结构：bases 由部署以 data-cc-* 注入（boot.<hash>.js 读取）；同源直连缺省空。
	return "<!doctype html><html lang=\"zh\"><head><meta charset=\"utf-8\">" +
		"<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">" +
		"<title>Fio Console</title>" +
		"<link rel=\"stylesheet\" href=\"/static/" + css + "\"></head>" +
		"<body><div id=\"app\" data-core-console></div>" +
		"<script src=\"/static/" + boot + "\"></script></body></html>"
}

// consoleCacheControl：内容哈希产物=immutable 长缓存；版本文件/兼容别名=no-store。
func consoleCacheControl(name string) string {
	if name == "version.json" || name == "console.js" || name == "console.css" {
		return "no-store"
	}
	if consoleHashAssetRe.MatchString(name) {
		return "public, max-age=31536000, immutable"
	}
	return "no-store"
}

// consoleContentType 扩展名白名单内的 MIME（未知=拒绝，不猜）。
func consoleContentType(name string) (string, bool) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".js":
		return "application/javascript; charset=utf-8", true
	case ".css":
		return "text/css; charset=utf-8", true
	case ".json", ".map":
		return "application/json; charset=utf-8", true
	default:
		return "", false
	}
}

// registerConsoleRoutes 注册 /console 与 /static/<asset>（dist 缺席=不注册，404 诚实）。
func registerConsoleRoutes(_ *deps, mux *http.ServeMux) {
	dir := ConsoleDistDir()
	if dir == "" {
		return
	}
	shell := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(consoleIndexHtml(dir)))
	}
	mux.HandleFunc("GET /console", shell)
	// 根路径直出 console 外壳（2026-12-02 用户令「https://core-agent.service.code27.cn/ 直接就是
	// core_console」）：域名根=控制台，不再需要 /console 后缀；后端 API 仍在 /v1/* 与 /static/*。
	mux.HandleFunc("GET /{$}", shell)
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/static/")
		// 目录 + 扩展名白名单 + 路径遍历拒绝（#260：分文件名带 hash 后不再硬编码三名）。
		if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) ||
			!consoleAssetNameRe.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		ct, ok := consoleContentType(name)
		if !ok {
			http.NotFound(w, r)
			return
		}
		p := filepath.Join(dir, name)
		data, err := os.ReadFile(p) // #nosec G304 -- name 已收敛为单段文件名+扩展名白名单
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", consoleCacheControl(name))
		_, _ = w.Write(data)
	})
}
