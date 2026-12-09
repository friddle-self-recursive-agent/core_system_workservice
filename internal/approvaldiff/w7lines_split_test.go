package approvaldiff

import (
	"strings"
	"testing"
)

// w7lines_split_test.go —— #100 分行律机械闸：活体样例（concept-visibility 结果注记）
// 一段墙 → 一项一行；幂等；空/单事项零翻转；引用串逐条；长度兜底；NeedsLineSplit 判定。

const w7LiveWall = `V 批 22/22 销项完成：core_system_workservice agent/concept-visibility 三提交（495d366 V 批全量 / b177997 merge 57e71a8 S 批 / f349675 index 清理）; 待合并队列落地：web npm test 70 pass 0 fail；Playwright 活体 16/16 pass 0 pageerror；Verify 通过（R-TYPE-3 code=personal-info+max-file-lines+connectops audit unbound 显式、agent=独立 verifier verdict:pass、human=待用户）；V-18 两条路径实测后端-前端直调 403 fail-closed → 后端新增 GET /v1/code-audit/findings 只读投影（snapshot.codeAudit 不冒充）；落地需合并 agent/concept-visibility→main 并重建 cored 后端只读面才生效`

func TestW7LinesLiveWall(t *testing.T) {
	got := SplitLines(w7LiveWall)
	if !NeedsLineSplit(w7LiveWall) {
		t.Fatal("活体一段墙必须被 NeedsLineSplit 判违规")
	}
	if NeedsLineSplit(got) {
		t.Fatalf("拆分后仍判违规（幂等失败）：\n%s", got)
	}
	lines := strings.Split(got, "\n")
	if len(lines) < 8 {
		t.Fatalf("活体应拆成 ≥8 行，得 %d 行：\n%s", len(lines), got)
	}
	for _, want := range []string{
		"495d366 V 批全量",
		"b177997 merge 57e71a8 S 批",
		"f349675 index 清理",
		"待合并队列落地：web npm test 70 pass 0 fail",
		"Playwright 活体 16/16 pass 0 pageerror",
		"agent=独立 verifier verdict:pass",
		"human=待用户",
		"落地需合并 agent/concept-visibility→main 并重建 cored 后端只读面才生效",
	} {
		found := false
		for _, line := range lines {
			if line == want {
				found = true
			}
		}
		if !found {
			t.Errorf("缺行 %q；实际：\n%s", want, got)
		}
	}
	// 原文信息零丢失（只挪行，不删词）。
	for _, frag := range []string{"22/22", "R-TYPE-3", "403 fail-closed", "snapshot.codeAudit"} {
		if !strings.Contains(got, frag) {
			t.Errorf("拆分丢信息 %q", frag)
		}
	}
}

func TestW7LinesIdempotentAndZeroFlip(t *testing.T) {
	cases := []string{
		"", "   \n\t  ", "只做了一件事。", "待办：合并分支",
		"红、橙、黄", // 单顿号紧密并列=单事项，不拆
		"第一行\n第二行",
		w7LiveWall,
		"1. 提交：三个\n2. 验证：全绿\n3. 待办：合并",
	}
	for _, in := range cases {
		once := SplitLines(in)
		twice := SplitLines(once)
		if once != twice {
			t.Errorf("非幂等：in=%q once=%q twice=%q", in, once, twice)
		}
	}
	for _, single := range []string{"", "只做了一件事。", "红、橙、黄"} {
		if got := SplitLines(single); got != single {
			t.Errorf("单事项零翻转失败：%q → %q", single, got)
		}
	}
}

func TestW7LinesEnumAndSemicolon(t *testing.T) {
	got := SplitLines("做了三件事：1. 提交修复 2. 跑通测试 3. 写回回评")
	want := "做了三件事：\n1. 提交修复\n2. 跑通测试\n3. 写回回评"
	if got != want {
		t.Errorf("枚举序号拆行：want %q got %q", want, got)
	}
	got = SplitLines("提交完成；验证通过；待用户审批")
	if got != "提交完成\n验证通过\n待用户审批" {
		t.Errorf("分号拆行 got %q", got)
	}
	if !NeedsLineSplit("提交完成；验证通过；待用户审批") {
		t.Error("三分号应判违规")
	}
	if NeedsLineSplit("提交完成；验证通过") {
		t.Error("单分号不判违规（规则4=第2个分号）")
	}
}

func TestW7LinesRefsAndBlankParagraphs(t *testing.T) {
	got := SplitLines("提交（abc1234 修了 A / def5678 修了 B / feed123 修了 C）")
	for _, ref := range []string{"abc1234 修了 A", "def5678 修了 B", "feed123 修了 C"} {
		if !strings.Contains(got, ref) {
			t.Errorf("引用串未逐条成行 %q：\n%s", ref, got)
		}
	}
	if !strings.Contains(SplitLines("A\n\nB"), "A\n\nB") {
		t.Error("分类分段空行应保留")
	}
}

func TestW7LinesLongLine(t *testing.T) {
	long := strings.Repeat("这是一个很长的结果注记，", 12) // >120 rune，含句读
	got := SplitLines(long)
	if got == long || strings.Contains(got, "\n") == false {
		t.Errorf("超长行应按句读拆行，got %q", got)
	}
	for _, line := range strings.Split(got, "\n") {
		if len([]rune(line)) > 120 {
			t.Errorf("拆后仍有 >120 rune 行：%d", len([]rune(line)))
		}
	}
}
