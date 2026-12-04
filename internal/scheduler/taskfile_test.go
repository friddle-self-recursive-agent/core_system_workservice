package scheduler

import (
	"os"
	"strings"
	"testing"
)

// 判据（req-ask-answer-ref-conflict-gate）：任务文件=执行体 prompt——"回答≠直接落库"
// 规则必须随任务文件下发（不能只靠代码硬编码），且与 chat prefix/ContextPack 同源。
func TestWriteTaskFileCarriesAnswerRefRule(t *testing.T) {
	path, err := writeTaskFile("global/req-ask-answer-ref-conflict-gate", Spec{
		Title:   "需求：回答先过 ref 冲突判定",
		Summary: "回答≠直接落库：冲突则拦下并给出条款，无冲突才 apply。",
	})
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
}
