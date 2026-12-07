// issue343_test.go —— #343：无稿收敛因由回评路径 issue 号归一。
// #342 把 ghOpsNumber 归一落在 CommentIssueViaOps/CloseIssueViaOps/ghIssueGetViaOps
// 三个装配点，但 guardSilentDefer 回评前仍以字符串 key 直传——连接器 ghParams.number
// 声明 int，字符串直传必致 params 不可解析、缺口留痕发不出。本文件锁定：
//   - 归一三案：字符串数字（含 #n 词形）/int 直传/非法词形显式缺口；
//   - 调用点：合法 key 归一化后回评，非法 key 跳过回评并留「不猜测」缺口日志。
package approvaldiff

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestSilentDeferIssueNumberString343 字符串数字（含 #n 词形）归一。
func TestSilentDeferIssueNumberString343(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int
	}{
		{"336", 336},
		{"#336", 336},
		{"  336  ", 336},
		{"#337", 337},
	} {
		got, err := silentDeferIssueNumber(c.in)
		if err != nil {
			t.Fatalf("字符串 %q 应归一成功，got err=%v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("字符串 %q：want %d got %d", c.in, c.want, got)
		}
	}
}

// TestSilentDeferIssueNumberInt343 int/int64/float64 数值词形直传归一。
func TestSilentDeferIssueNumberInt343(t *testing.T) {
	for _, c := range []struct {
		in   any
		want int
	}{
		{336, 336},
		{int64(336), 336},
		{float64(336), 336},
	} {
		got, err := silentDeferIssueNumber(c.in)
		if err != nil {
			t.Fatalf("数值 %v 应归一成功，got err=%v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("数值 %v：want %d got %d", c.in, c.want, got)
		}
	}
}

// TestSilentDeferIssueNumberInvalid343 非法词形=显式缺口（含「不猜测」纪律词），不编造 issue 号。
func TestSilentDeferIssueNumberInvalid343(t *testing.T) {
	for _, in := range []any{"issue-336", "", "#", nil, struct{}{}} {
		got, err := silentDeferIssueNumber(in)
		if err == nil {
			t.Fatalf("非法词形 %v 应显式缺口报错，got %d", in, got)
		}
		if !strings.Contains(err.Error(), "不猜测") {
			t.Fatalf("非法词形 %v 缺口词形应含「不猜测」纪律词: %v", in, err)
		}
	}
}

// TestGuardSilentDeferCommentNormalizesNumber343 调用点回归：#n 词形 key 归一化后回评；
// 非法 key 跳过回评并留显式缺口日志（不触达 IssueComment）。
func TestGuardSilentDeferCommentNormalizesNumber343(t *testing.T) {
	var comments []string
	var logs []string
	r := &Runner{
		G: newLogf343(&logs),
		IssueComment: func(_ context.Context, _, key, body string) error {
			comments = append(comments, key+"|"+body)
			return nil
		},
	}
	meta := map[string]batchIssueMeta{
		"#336": {Key: "#336", Title: "docs: 词形过期", Body: "文档描述与实现不一致"},
		"bad":  {Key: "bad", Title: "docs: 非法号", Body: "无数值词形"},
	}
	items := []planItem{
		{Key: "#336", Action: "defer", Reason: "文档类，本次不下发"},
		{Key: "bad", Action: "defer", Reason: "非法号，不应回评"},
	}
	if n := r.guardSilentDefer(context.Background(), items, meta, "core_system_workservice"); n != 0 {
		t.Fatalf("非 bug defer 不应转 fix，得 %d", n)
	}
	if len(comments) != 1 || !strings.HasPrefix(comments[0], "336|") {
		t.Fatalf("#n 词形 key 应归一为 336 后回评，非法 key 不回评，得 %v", comments)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "不猜测") || !strings.Contains(joined, "bad") {
		t.Fatalf("非法 key 应留显式缺口日志（含不猜测纪律词），得 %q", joined)
	}
}

func newLogf343(logs *[]string) *Generator {
	return &Generator{Logf: func(format string, args ...any) {
		*logs = append(*logs, fmt.Sprintf(format, args...))
	}}
}
