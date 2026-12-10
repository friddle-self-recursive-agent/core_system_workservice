package scheduler

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// 判据（req-ask-answer-ref-conflict-gate）：任务文件=执行体 prompt——"回答≠直接落库"
// 规则必须随任务文件下发（不能只靠代码硬编码），且与 chat prefix/ContextPack 同源。
func TestWriteTaskFileCarriesAnswerRefRule(t *testing.T) {
	path, err := writeTaskFile("global/req-ask-answer-ref-conflict-gate", Spec{
		Title:   "需求：回答先过 ref 冲突判定",
		Summary: "回答≠直接落库：冲突则拦下并给出条款，无冲突才 apply。",
	}, 0)
	if err != nil {
		t.Fatalf("writeTaskFile: %v", err)
	}
	defer os.Remove(path)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read task file: %v", err)
	}
	text := string(b)
	for _, want := range []string{"answerRefRule", "回答≠直接落库", "ref 冲突判定", "冲突条款", "不得产 draft、不得 apply"} {
		if !strings.Contains(text, want) {
			t.Fatalf("任务文件缺提示词要素 %q:\n%s", want, text)
		}
	}
	// bug 处置文档先行同随任务文件下发（#448，R-DOC-12——领单第一步核对文档，
	// 核对注记先于代码 commit；权威词形与 rule_doc.md 三处一致）。
	for _, want := range []string{"bugDocFirstRule", "R-DOC-12", "先文档、后代码", "设计文档核对结果", "文档已核/已修"} {
		if !strings.Contains(text, want) {
			t.Fatalf("任务文件缺文档先行规则要素 %q:\n%s", want, text)
		}
	}
}

// #457 审批有效期三态随任务文件下发（Task 覆写 > scheme 缺省合成后的秒数）。
func TestWriteTaskFileCarriesGrantTtl(t *testing.T) {
	for _, ttl := range []int64{-1, 0, 86400} {
		path, err := writeTaskFile("global/grant-ttl-probe", Spec{Title: "probe"}, ttl)
		if err != nil {
			t.Fatalf("writeTaskFile: %v", err)
		}
		b, _ := os.ReadFile(path)
		os.Remove(path)
		want := "grantTtl: " + strconv.FormatInt(ttl, 10)
		if !strings.Contains(string(b), want) {
			t.Fatalf("任务文件缺 grantTtl=%d（%s）:\n%s", ttl, want, string(b))
		}
	}
}
