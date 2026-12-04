/* routes_version.go —— #107 GET /v1/version 读面：console 首页左下角 Fio 版本/commit 的权威读源。
 * 真值只有一份：cmd/cored 的 buildCommit/buildTime/buildVersion（deploy 侧 -ldflags 注入），
 * 装配期经 WithVersion 传入本包——本文件只做投影与诚实降级，不另立版本账。
 * 缺省 "" / "unknown" 一律归一成缺席：version=""、commit=""、injected=false、
 * note="版本未注入"，前端照此诚实显示，绝不编造版本号或 SHA。 */
package apiserver

import (
	"net/http"
	"strings"
)

// VersionInfo 构建注入的版本/进程启动时刻（issue #107）；零值=未注入。
type VersionInfo struct {
	Version   string
	Commit    string
	BuildTime string
}

// WithVersion 注入构建版本面。未调用=零值=未注入（/v1/version 恒 200，诚实缺席）。
func WithVersion(version, commit, buildTime string) Option {
	return func(o *options) {
		o.version = VersionInfo{Version: version, Commit: commit, BuildTime: buildTime}
	}
}

// present 把「空串/unknown」归一成缺席（空串）——与 cmd/cored parseBuildCommit 同口径：
// unknown=视为缺口，绝不当作已对齐的版本值上屏。
func present(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" || strings.EqualFold(v, "unknown") {
		return ""
	}
	return v
}

// shortCommit 截取短 SHA（≤7 字符原样；缺注入=空串，前端据此显示「版本未注入」）。
func shortCommit(raw string) string {
	v := present(raw)
	if len(v) > 7 {
		return v[:7]
	}
	return v
}

// Verify 硬 gate 状态（opt-39）：gate 关着时「跑完」并不等于「被验证过」，
// 这个事实必须可由读面查到，而不是只在启动日志里出现一次。
var verifyGateState = struct {
	on     bool
	target string
}{}

// SetVerifyGateState 由 cored 装配处回填（--verify-target 命中=on）。
func SetVerifyGateState(on bool, target string) { verifyGateState.on, verifyGateState.target = on, target }

// registerVersionRoute GET /v1/version —— 只读零副作用，恒注册（旧装配零迁移）。
func registerVersionRoute(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, _ *http.Request) {
		v := d.o.version
		version, commit, built := present(v.Version), shortCommit(v.Commit), present(v.BuildTime)
		ok := version != "" || commit != ""
		note := ""
		if !ok {
			note = "版本未注入"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"version": version, "commit": commit, "shortCommit": commit,
			"buildTime": built, "built": built,
			"injected": ok, "note": note,
			"verifyGate": map[string]any{"on": verifyGateState.on, "target": verifyGateState.target},
		})
	})
}
