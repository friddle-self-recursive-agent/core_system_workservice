// options_render.go —— issue #394 渲染面装配 Option（惯例：With* 与域文件同处）。
package apiserver

import "github.com/friddle-self-recursive-agent/core_system_workservice/internal/render"

// WithRenderRegistry 显式注入渲染注册表（issue #394；缺席=objects 非 nil 时 builtin 缺省装配）。
func WithRenderRegistry(reg *render.Registry) Option {
	return func(o *options) { o.renderReg = reg }
}

// WithAssetRoots 注入受控文件服务白名单根（issue #394 /v1/assets；缺席=出厂根
// /home/friddle/core-ops/page-audit；相对路径由 render.AssetRoots 闸拒绝）。
func WithAssetRoots(roots []string) Option {
	return func(o *options) { o.assetRoots = roots }
}
