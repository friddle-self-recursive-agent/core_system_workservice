package i18n

import (
	"context"
	"sort"
	"strings"
)

// DigestPhrases 收件箱 digest 可译短语清单（逻辑：哪些片段参与短语级翻译；
// 译文数据一律取 en.json——每条短语须在词典内有对应键，缺译回退中文片段本身）。
// 复合 digest 含对象名/事件锚等动态串，整串查词典恒不命中，故按已知短语逐段替换。
var DigestPhrases = []string{
	"（involved 缺席）",
	"派单待批",
	"提案待批",
	"稿待审",
	"（", // 全角括号→半角（词典键；译文带前导空格）
	"）",
}

func init() {
	// 长短语先替换，避免 "（" 先把 "（involved 缺席）" 拆碎。
	sort.Slice(DigestPhrases, func(i, j int) bool {
		if len([]rune(DigestPhrases[i])) == len([]rune(DigestPhrases[j])) {
			return DigestPhrases[i] < DigestPhrases[j]
		}
		return len([]rune(DigestPhrases[i])) > len([]rune(DigestPhrases[j]))
	})
}

// TranslateDigest 收件箱 digest 翻译：zh 原样；en 先整串查词典，未命中再按
// DigestPhrases 逐段替换（动态串原样保留）。返回 (译文, 缺译短语清单)——
// 缺译片段保持中文源形，清单供诚实账/测试消费，不冒充已翻译。
func TranslateDigest(ctx context.Context, s string) (string, []string) {
	if FromContext(ctx) != English {
		return s, nil
	}
	d := dictOf(ctx)
	if v, ok := d.Lookup(s); ok && v != "" {
		return v, nil
	}
	out := s
	missing := make([]string, 0)
	seen := make(map[string]bool)
	for _, phrase := range DigestPhrases {
		if !strings.Contains(out, phrase) {
			continue
		}
		v, ok := d.Lookup(phrase)
		if !ok || v == "" {
			if !seen[phrase] {
				seen[phrase] = true
				missing = append(missing, phrase)
			}
			continue // 缺译回退中文片段本身
		}
		out = strings.ReplaceAll(out, phrase, v)
	}
	return out, missing
}
