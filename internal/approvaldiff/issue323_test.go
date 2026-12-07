// issue323_test.go —— #323 三面验收：
//  1. 外部修复声明→验收绿→回评证据+关闭（不建子 run，从计划剔除）；
//  2. 声明 commit 验证不绿→回评差距，issue 保持 open（可正常下发修复）；
//  3. 无稿收敛禁默：defer 项回评收敛因由；bug 类 defer 无不改码证据=机械转修复稿。
package approvaldiff

import (
	"context"
	"strings"
	"testing"
)

// stubLogf 零外呼 Generator 日志面（缺口可见用）。
func stubLogf323() *Generator {
	return &Generator{Logf: func(string, ...any) {}}
}

// Test323ExtFixDeclaredVerifiedGreenClosed 用例1：issue 评论命中外部修复声明
// （commit hash + 已部署/人工验收词形）→ verify 绿 → 回评证据并关闭，状态 ext-fixed，
// 计划期与已合入项同路剔除（不建子 run）。
func Test323ExtFixDeclaredVerifiedGreenClosed(t *testing.T) {
	var comments, closed []string
	r := &Runner{
		G: stubLogf323(),
		DeclarationLookup: func(_ context.Context, repo, key string) (string, bool) {
			if repo != "core_system_workservice" {
				t.Fatalf("repo 词形应为仓名，得 %q", repo)
			}
			return "d4cd270", true
		},
		VerifyCommit: func(_ context.Context, _ string, sha string) (bool, string, bool) {
			if sha != "d4cd270" {
				t.Fatalf("应对声明 commit 验证，得 %q", sha)
			}
			return true, "audit ok", true
		},
		IssueComment: func(_ context.Context, _ string, key, body string) error {
			comments = append(comments, key+"|"+body)
			return nil
		},
		IssueClose: func(_ context.Context, _ string, key string) error {
			closed = append(closed, key)
			return nil
		},
	}
	states := map[string]*issueHandlingState{"321": {Key: "321"}}
	r.extFixAcceptance(context.Background(), "core_system_workservice", states)
	if len(closed) != 1 || closed[0] != "321" {
		t.Fatalf("验收绿应关闭 issue，得 closed=%v", closed)
	}
	if len(comments) != 1 || !strings.Contains(comments[0], "d4cd270") || !strings.Contains(comments[0], "绿") {
		t.Fatalf("验收绿应回评证据（带 commit 与绿词形），得 %v", comments)
	}
	st := states["321"]
	if !st.ExtFixed || !st.Handled || st.Status != "ext-fixed" {
		t.Fatalf("状态应为 ext-fixed（Handled+ExtFixed），得 %+v", st)
	}
	// 计划期剔除：验收关闭的 issue 不再扇出子 run（与 #259 同路）。
	items := []planItem{{Key: "321", Action: "fix"}}
	out, dropped := dropMergedItems(items, states)
	if dropped != 1 || len(out) != 0 {
		t.Fatalf("ext-fixed 项应从计划剔除，得 dropped=%d out=%v", dropped, out)
	}
}

// Test323ExtFixDeclaredVerifyFailedGap 用例2：声明 commit 验证不绿 → 回评差距说明
// （不关闭不剔除），状态 ext-fix-verify-failed，issue 保持 open 走正常修复稿路径。
func Test323ExtFixDeclaredVerifyFailedGap(t *testing.T) {
	var comments []string
	closed := 0
	r := &Runner{
		G: stubLogf323(),
		DeclarationLookup: func(_ context.Context, _, _ string) (string, bool) {
			return "10c4db8", true
		},
		VerifyCommit: func(_ context.Context, _, _ string) (bool, string, bool) {
			return false, "卡 Verify：error findings=2", true
		},
		IssueComment: func(_ context.Context, _, key, body string) error {
			comments = append(comments, key+"|"+body)
			return nil
		},
		IssueClose: func(_ context.Context, _, _ string) error {
			closed++
			return nil
		},
	}
	states := map[string]*issueHandlingState{"320": {Key: "320"}}
	r.extFixAcceptance(context.Background(), "core_system_workservice", states)
	if closed != 0 {
		t.Fatal("验证不绿不得关闭 issue")
	}
	if len(comments) != 1 || !strings.Contains(comments[0], "10c4db8") ||
		!strings.Contains(comments[0], "不绿") || !strings.Contains(comments[0], "差距") {
		t.Fatalf("验证不绿应回评差距说明（带 commit/不绿/差距词形），得 %v", comments)
	}
	st := states["320"]
	if !st.ExtVerifyFailed || st.Handled || st.Status != "ext-fix-verify-failed" {
		t.Fatalf("状态应为 ext-fix-verify-failed 且保持 open，得 %+v", st)
	}
	// 不剔除：修复稿路径可正常下发。
	items := []planItem{{Key: "320", Action: "fix"}}
	out, dropped := dropMergedItems(items, states)
	if dropped != 0 || len(out) != 1 {
		t.Fatalf("ext-fix-verify-failed 项不得剔除，得 dropped=%d out=%v", dropped, out)
	}
}

// Test323SilentDeferFeedbackAndBugConvert 用例3：无稿收敛禁默——
// ① 非bug defer 带理由：逐 issue 回评收敛因由（判了什么/为何无稿/下一步）；
// ② bug 类 defer 理由无不改码证据词形：机械转 fix（无稿不得吞 bug）。
func Test323SilentDeferFeedbackAndBugConvert(t *testing.T) {
	var comments []string
	r := &Runner{
		G: stubLogf323(),
		IssueComment: func(_ context.Context, _, key, body string) error {
			comments = append(comments, key+"|"+body)
			return nil
		},
	}
	meta := map[string]batchIssueMeta{
		"317": {Key: "317", Title: "docs: README 词形过期", Body: "文档描述与实现不一致"},
		"318": {Key: "318", Title: "bug(gh-issue-trigger): 状态机错位", Body: ""},
	}
	items := []planItem{
		{Key: "317", Action: "defer", Reason: "文档类词形过期，本次不下发修复"},
		{Key: "318", Action: "defer", Reason: "judge 认为不急"},
	}
	n := r.guardSilentDefer(context.Background(), items, meta, "core_system_workservice")
	if n != 1 {
		t.Fatalf("bug 类无证据 defer 应机械转 fix 1 项，得 %d", n)
	}
	if items[0].Action != "defer" {
		t.Fatalf("带理由的非 bug defer 应保持 defer，得 %s", items[0].Action)
	}
	if items[1].Action != "fix" || !strings.Contains(items[1].Reason, "无稿收敛禁默") {
		t.Fatalf("bug 类无证据 defer 应转 fix 并固化禁默理由，得 %+v", items[1])
	}
	// 回评：#317 收敛因由（判了什么/为何无稿/下一步）；转 fix 的 #318 不回评无稿因由。
	if len(comments) != 1 {
		t.Fatalf("应恰 1 条无稿因由回评，得 %v", comments)
	}
	c := comments[0]
	if !strings.HasPrefix(c, "317|") || !strings.Contains(c, "无稿收敛因由") ||
		!strings.Contains(c, "判了什么") || !strings.Contains(c, "为何无稿") || !strings.Contains(c, "下一步") {
		t.Fatalf("无稿回评应带收敛因由三段词形，得 %q", c)
	}
}

// Test323DeclarationWordForms 声明词形回归：commit hash + 声明词同正文才成立；单 hash /
// 单声明词 / 纯日期词形不误报。
func Test323DeclarationWordForms(t *testing.T) {
	yes := []string{
		"已由人工修复并部署实证，commit=d4cd270 已 push main。",
		"fixed in 10c4db8，已部署生产并人工验收关闭",
		"提交  abc1234567 已合并",
	}
	no := []string{
		"疑似 commit d4cd270 引入，待修",
		"请尽快部署修复（无 commit 词形）",
		"参见 #321 的说明",
	}
	for _, b := range yes {
		if sha, ok := ExternalFixDeclaration(b); !ok || sha == "" {
			t.Fatalf("应命中声明：%q（得 %q,%v）", b, sha, ok)
		}
	}
	for _, b := range no {
		if sha, ok := ExternalFixDeclaration(b); ok {
			t.Fatalf("不应命中声明：%q（得 %q）", b, sha)
		}
	}
}
