// i18n36_test.go —— #36 后端第一段机械锚：Accept-Language→context→译词、JSON 本体装载、
// digest 短语翻译与缺译诚实账（缺译回退中文键本身，绝不冒充翻译）。
package i18n

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func i36Dict() *Dict {
	return &Dict{entries: map[string]string{
		"任务中心":          "Task Center",
		"派单待批":          "Dispatch pending",
		"（":             " (",
		"）":             ")",
		"（involved 缺席）": "(involved absent)",
	}}
}

func TestI36ParseAcceptLanguage(t *testing.T) {
	cases := []struct {
		header string
		want   string
	}{
		{"", Default},
		{"en", English},
		{"en-US,en;q=0.9,zh;q=0.8", English},
		{"zh-CN,zh;q=0.9,en;q=0.8", Default},
		{"en;q=0.2,zh;q=0.9", Default},   // q 值降序（不能按出现次序抢）
		{"fr-FR,fr;q=0.9", Default},      // 未注册词形→默认
		{"en;q=0,zh;q=0.5", Default},     // q=0 明确拒绝
		{"en;q=bogus,zh;q=0.8", Default}, // 畸形 q 值整项丢弃
		{"*", Default},                   // 通配符不冒充英文
		{"EN-gb", English},               // 大小写归一
	}
	for _, c := range cases {
		if got := ParseAcceptLanguage(c.header); got != c.want {
			t.Errorf("ParseAcceptLanguage(%q)=%q，期望 %q", c.header, got, c.want)
		}
	}
}

func TestI36ContextLocaleAndT(t *testing.T) {
	if got := FromContext(nil); got != Default {
		t.Fatalf("nil context locale=%q", got)
	}
	if got := FromContext(context.Background()); got != Default {
		t.Fatalf("缺省 locale=%q", got)
	}
	ctx := WithDict(WithLocale(context.Background(), "en-US"), i36Dict())
	if got := FromContext(ctx); got != English {
		t.Fatalf("归一 en-US=%q", got)
	}
	if got := T(ctx, "任务中心"); got != "Task Center" {
		t.Fatalf("命中译文=%q", got)
	}
	if got := T(ctx, "没有词条"); got != "没有词条" {
		t.Fatalf("缺译回退=%q（期望中文键本身）", got)
	}
	if got := T(WithLocale(context.Background(), "zh"), "任务中心"); got != "任务中心" {
		t.Fatalf("zh 恒等=%q", got)
	}
}

func TestI36TranslateDigest(t *testing.T) {
	ctx := WithDict(WithLocale(context.Background(), English), i36Dict())
	got, missing := TranslateDigest(ctx, "派单待批（wf-a · autoLevel=ask）")
	if got != "Dispatch pending (wf-a · autoLevel=ask)" || len(missing) != 0 {
		t.Fatalf("复合 digest=%q missing=%v", got, missing)
	}
	got, missing = TranslateDigest(ctx, "NeedsHuman · （involved 缺席）")
	if got != "NeedsHuman · (involved absent)" || len(missing) != 0 {
		t.Fatalf("involved 缺席 digest=%q missing=%v", got, missing)
	}
	// 缺译短语回退中文片段本身并在诚实账中报出（其它已翻短语照常译）。
	got, missing = TranslateDigest(ctx, "提案待批（标题）")
	if got != "提案待批 (标题)" || !reflect.DeepEqual(missing, []string{"提案待批"}) {
		t.Fatalf("缺译 digest=%q missing=%v", got, missing)
	}
	// zh 恒等，零缺译账。
	zhCtx := WithLocale(context.Background(), "zh")
	if got, missing := TranslateDigest(zhCtx, "提案待批（标题）"); got != "提案待批（标题）" || missing != nil {
		t.Fatalf("zh digest=%q missing=%v", got, missing)
	}
}

func TestI36CanonicalDictJSONSingleSource(t *testing.T) {
	p := CanonicalDictPath()
	if p == "" {
		t.Fatalf("词典本体未定位（env %s 或上溯 web/src/core/locales/en.json）", dictEnv)
	}
	d, err := LoadDict(p)
	if err != nil {
		t.Fatal(err)
	}
	if d.Len() < 300 {
		t.Fatalf("词典条目=%d（规模底线 300）", d.Len())
	}
	for _, k := range []string{"文档修改", "提案待批", "派单待批", "稿待审", "（", "）"} {
		if _, ok := d.Lookup(k); !ok {
			t.Errorf("digest/屏内词条 %q 在 en.json 缺席", k)
		}
	}
	if got := d.Missing([]string{"文档修改", "___no_such_key___", "文档修改"}); !reflect.DeepEqual(got, []string{"___no_such_key___"}) {
		t.Fatalf("缺译账=%v", got)
	}
	if err := DefaultDictError(); err != nil {
		t.Fatalf("默认词典装载失败: %v", err)
	}
}

func TestI36HandlerInjectsLocale(t *testing.T) {
	var seen string
	h := Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = FromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/v1/inbox", nil)
	req.Header.Set("Accept-Language", "en-GB,en;q=0.9")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if seen != English {
		t.Fatalf("中间件注入 locale=%q", seen)
	}
}
