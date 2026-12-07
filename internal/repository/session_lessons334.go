// session_lessons334.go —— #334 记忆插入面去重：仓级 lessons 语义指纹 collapse（同义保首条
// + repeat 计数可见）+ meta-教训分区（系统自身缺陷类降权限额）。
//
// 设计纪律：零账=零段（不编造）；首见保留=新教训优先；近同文按 token Jaccard 收敛，
// 不靠字串全等（「第 8 次/第 10 次同型」须 collapse 为一条）。纯函数，无 I/O。
package repository

import (
	"sort"
	"strings"
	"unicode"
)

// LessonStat #334 语义去重后的单条仓级教训（Text=首见的原文；Repeat=同义出现次数）。
type LessonStat struct {
	Text   string          `json:"text"`
	Repeat int             `json:"repeat,omitempty"`
	Meta   bool            `json:"meta,omitempty"`
	fp     string          `json:"-"`
	tokens map[string]bool `json:"-"`
}

const (
	lessonTaskCap    = 10 // 任务教训上限（沿用 #217 原额）
	lessonMetaCap    = 3  // meta 教训降权限额（系统自身缺陷类）
	lessonSimilarity = 0.72
)

// metaLessonMarkers meta-教训判定词形（系统自身消费环缺陷/引擎闸产生的教训——与任务教训分区）。
var metaLessonMarkers = []string{
	"系统自身", "引擎闸", "消费环", "空锚", "ref:dev-flow", "父链",
	"重复触发", "重复下发", "防重", "自造", "planitem",
}

// lessonTokens 归一化 token 集：字母/数字/汉字连续段成词，纯数字词丢弃（「第 8 次」与
// 「第 10 次」同文），汉字词补相邻二字 bigram（近同文抗切词差异）。
func lessonTokens(s string) map[string]bool {
	out := map[string]bool{}
	var buf []rune
	flush := func() {
		if len(buf) == 0 {
			return
		}
		tok := string(buf)
		buf = nil
		allDigit := true
		for _, r := range tok {
			if !unicode.IsDigit(r) {
				allDigit = false
				break
			}
		}
		if allDigit {
			return
		}
		out[tok] = true
		rs := []rune(tok)
		for i := 0; i+1 < len(rs); i++ {
			if unicode.Is(unicode.Han, rs[i]) && unicode.Is(unicode.Han, rs[i+1]) {
				out[string([]rune{rs[i], rs[i+1]})] = true
			}
		}
	}
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			buf = append(buf, r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

// lessonFingerprint 稳定语义指纹（token 集排序拼串——全等即近同文）。
func lessonFingerprint(toks map[string]bool) string {
	keys := make([]string, 0, len(toks))
	for k := range toks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, "\x1f")
}

// jaccard token 集交并比。
func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	inter := 0
	union := map[string]bool{}
	for k := range a {
		union[k] = true
	}
	for k := range b {
		union[k] = true
		if a[k] {
			inter++
		}
	}
	if len(union) == 0 {
		return 0
	}
	return float64(inter) / float64(len(union))
}

// SimilarLesson 近同文判定（导出供装配面跨行去重同口径：指纹全等或 Jaccard ≥ 阈值）。
func SimilarLesson(a, b string) bool {
	ta, tb := lessonTokens(a), lessonTokens(b)
	if lessonFingerprint(ta) == lessonFingerprint(tb) {
		return true
	}
	return jaccard(ta, tb) >= lessonSimilarity
}

// isMetaLesson meta-教训判定（内容词形命中即降权——不靠 verdict，blocked 会话也有任务教训）。
func isMetaLesson(text string) bool {
	t := strings.ToLower(text)
	for _, m := range metaLessonMarkers {
		if strings.Contains(t, m) {
			return true
		}
	}
	return false
}

// AggregateLessonStatsByRepo 仓级教训语义聚合（新→旧保序，首见保留，repeat 累加；meta 分区限额）。
func AggregateLessonStatsByRepo(rows []SessionWriteback) map[string][]LessonStat {
	out := map[string][]LessonStat{}
	for _, wb := range rows {
		repo := wb.RepoOf()
		if repo == "" || len(wb.Lessons) == 0 {
			continue
		}
		for _, raw := range wb.Lessons {
			l := strings.TrimSpace(raw)
			if l == "" {
				continue
			}
			meta := isMetaLesson(l)
			toks := lessonTokens(l)
			fp := lessonFingerprint(toks)
			stats := out[repo]
			merged := false
			for i := range stats {
				if stats[i].Meta != meta {
					continue
				}
				if stats[i].fp == fp || jaccard(stats[i].tokens, toks) >= lessonSimilarity {
					stats[i].Repeat++
					merged = true
					break
				}
			}
			if merged {
				out[repo] = stats
				continue
			}
			capN := lessonTaskCap
			if meta {
				capN = lessonMetaCap
			}
			count := 0
			for _, s := range stats {
				if s.Meta == meta {
					count++
				}
			}
			if count >= capN {
				continue
			}
			stats = append(stats, LessonStat{Text: l, Repeat: 1, Meta: meta, fp: fp, tokens: toks})
			out[repo] = stats
		}
	}
	return out
}
