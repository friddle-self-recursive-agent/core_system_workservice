// Package i18n —— 双语层后端第一段（#36）：Accept-Language → context → 译词。
//
// 词形纪律（与前段 web/src/core/i18n.js 同源）：默认中文源词形（zh 恒等），英文查词典，
// 缺译回退中文键本身（诚实降级不冒充翻译）。词典本体=web/src/core/locales/en.json
// （JSON 单源，前端 bundle/测试/本包对照消费），本包只读不写。
package i18n

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// 支持的语言词形（未注册/不认识的一律回默认 zh——不炸运行态，与 setLocale 同口径）。
const (
	Default  = "zh"
	English  = "en"
	fallback = Default
)

type localeKey struct{}

type dictKey struct{}

// FromContext 取请求语言；无注入/空值=默认中文源词形。
func FromContext(ctx context.Context) string {
	if ctx == nil {
		return Default
	}
	if v, ok := ctx.Value(localeKey{}).(string); ok && v != "" {
		return v
	}
	return Default
}

// WithLocale 把已判定的语言注入 context（中间件/路由钩子统一入口）。
func WithLocale(ctx context.Context, locale string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, localeKey{}, normalize(locale))
}

// ParseAcceptLanguage 解析 Accept-Language 头（RFC 9110 q 值降序，q=0 排除；同 q 按出现次序）：
// en/en-* → en；zh/zh-* → zh；未注册词形（fr/ja/…）或空头 → 默认 zh。头畸形/全排除 → 默认 zh。
func ParseAcceptLanguage(header string) string {
	type candidate struct {
		lang string
		q    float64
	}
	var cs []candidate
	for _, part := range strings.Split(header, ",") {
		tag := strings.TrimSpace(part)
		if tag == "" {
			continue
		}
		q := 1.0
		if semi := strings.IndexByte(tag, ';'); semi >= 0 {
			param := strings.TrimSpace(tag[semi+1:])
			tag = strings.TrimSpace(tag[:semi])
			if strings.HasPrefix(strings.ToLower(param), "q=") {
				v, err := strconv.ParseFloat(strings.TrimSpace(param[2:]), 64)
				if err != nil || v < 0 || v > 1 {
					continue // 畸形 q 值整项丢弃（不猜测）
				}
				q = v
			}
		}
		if q <= 0 {
			continue // q=0=明确拒绝
		}
		base := strings.ToLower(strings.SplitN(tag, "-", 2)[0])
		if base != English && base != Default {
			continue // 未注册词形跳过，让后续 en/zh 候选仍可命中
		}
		cs = append(cs, candidate{lang: base, q: q})
	}
	if len(cs) == 0 {
		return fallback
	}
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].q > cs[j].q })
	return cs[0].lang
}

// Handler 通用中间件：把 Accept-Language 判定结果注入每个请求 context。
// 当前第一段只在 /v1/inbox 路由钩子启用（零全局行为变更）；其余路由可按需套用。
func Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(WithLocale(r.Context(), ParseAcceptLanguage(r.Header.Get("Accept-Language")))))
	})
}

// normalize 词形归一：en-*/zh-* → en/zh；未注册/空 → 默认 zh。
func normalize(locale string) string {
	base := strings.ToLower(strings.TrimSpace(strings.SplitN(locale, "-", 2)[0]))
	if base == English || base == Default {
		return base
	}
	return fallback
}

// T 词形解析：zh 恒等；en 查词典命中即译，缺译回退键本身。
func T(ctx context.Context, s string) string {
	if FromContext(ctx) != English {
		return s
	}
	if v, ok := dictOf(ctx).Lookup(s); ok && v != "" {
		return v
	}
	return s
}

// WithDict 注入词典（测试/降级装配用；不注入=DefaultDict 懒装载本体 JSON）。
func WithDict(ctx context.Context, d *Dict) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if d == nil {
		return ctx
	}
	return context.WithValue(ctx, dictKey{}, d)
}

func dictOf(ctx context.Context) *Dict {
	if ctx != nil {
		if d, ok := ctx.Value(dictKey{}).(*Dict); ok && d != nil {
			return d
		}
	}
	return DefaultDict()
}
