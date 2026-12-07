package approvaldiff

// #342：judge 验收差距回评路径 issue-comment params number 类型错——ghParams.number
// 声明是 int，调用点传字符串（"336"）必致 params 不可解析，回评发不出、issue 关不了。
// 本文件锁定：number 归一三案（字符串数字/合法 int/非法值）+ 装配点（issue-comment/
// issue-close）实发 params 的 number 必须是 int 词形。
import (
	"context"
	"strings"
	"testing"
)

func TestGhOpsNumberNormalize342(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want int
		ok   bool
	}{
		{"字符串数字（实证词形）", "336", 336, true},
		{"#前缀字符串词形", "#336", 336, true},
		{"int 直传", 336, 336, true},
		{"int64 直传", int64(336), 336, true},
		{"float64（JSON 解码词形）", float64(336), 336, true},
		{"空串=显式缺口", "", 0, false},
		{"非数值词形=显式缺口", "issue-336", 0, false},
		{"nil=显式缺口", nil, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ghOpsNumber(c.in)
			if c.ok && err != nil {
				t.Fatalf("应归一成功，got err=%v", err)
			}
			if !c.ok {
				if err == nil {
					t.Fatalf("应显式缺口报错，got %d", got)
				}
				if !strings.Contains(err.Error(), "不猜测") {
					t.Fatalf("缺口词形应含「不猜测」纪律词: %v", err)
				}
				return
			}
			if got != c.want {
				t.Fatalf("want %d got %d", c.want, got)
			}
		})
	}
}

// 回评装配点实发 number 必须是 int（实证回归：字符串直传 → 连接器 unmarshal 失败）。
func TestCommentIssueViaOpsNumberIsInt342(t *testing.T) {
	f := &fakeGHOps{ops: []string{"issue-comment"}, out: []byte("{}")}
	withGHConnector(t, f)
	if err := CommentIssueViaOps(context.Background(), "owner/repo", "336", "差距说明"); err != nil {
		t.Fatalf("字符串 issue 号应归一后回评成功: %v", err)
	}
	if f.lastOp != "issue-comment" {
		t.Fatalf("op=%s", f.lastOp)
	}
	if n, ok := f.lastP["number"].(float64); !ok || int(n) != 336 { // JSON 解码后 int 词形=float64
		t.Fatalf("实发 params.number 应为数值词形 336，got %v(%T)", f.lastP["number"], f.lastP["number"])
	}
}

// 非法 issue 号=显式缺口错误，不 Invoke 不猜测。
func TestCommentIssueViaOpsBadNumberExplicitGap342(t *testing.T) {
	f := &fakeGHOps{ops: []string{"issue-comment"}}
	withGHConnector(t, f)
	err := CommentIssueViaOps(context.Background(), "owner/repo", "issue-336", "差距说明")
	if err == nil || !strings.Contains(err.Error(), "不猜测") {
		t.Fatalf("应显式缺口报错（含不猜测纪律词），got %v", err)
	}
	if f.lastOp != "" {
		t.Fatalf("非法号不得触达连接器，got op=%s", f.lastOp)
	}
}

// issue-close 装配点同型归一（同文件顺查：CloseIssueViaOps 同以字符串 key 直传）。
func TestCloseIssueViaOpsNumberIsInt342(t *testing.T) {
	f := &fakeGHOps{ops: []string{"issue-close"}, out: []byte("{}")}
	withGHConnector(t, f)
	if err := CloseIssueViaOps(context.Background(), "owner/repo", "336"); err != nil {
		t.Fatalf("字符串 issue 号应归一后关闭成功: %v", err)
	}
	if n, ok := f.lastP["number"].(float64); !ok || int(n) != 336 {
		t.Fatalf("实发 params.number 应为数值词形 336，got %v(%T)", f.lastP["number"], f.lastP["number"])
	}
}
