package repository

import (
	"strings"
	"testing"
)

// #334 验收①：同 lesson 重复注入=0（repeat 计数可见）+ meta-教训分区限额。
func Test334LessonSemanticCollapse(t *testing.T) {
	rows := []SessionWriteback{
		{Resource: "repo/cmd/a.go", Lessons: []string{
			"第 8 次同型 ref:dev-flow 空锚触发（action/surface 全空、仅 issue 散文、diff/approval 未注入真内容），父链应修实体注入",
			"build 前先 go mod tidy",
		}},
		{Resource: "repo/cmd/b.go", Lessons: []string{
			"第 10 次同型 ref:dev-flow 空锚触发（action/surface/risk 全空、仅 issue 散文、plan/diff 未注入真内容），父链应修实体注入",
			"build 前先 go mod tidy",
			"worktree 先补符号链接",
		}},
		{Resource: "repo/cmd/c.go", Lessons: []string{
			"第 9 次同型 ref:dev-flow 空锚触发（action/surface 全空、仅 issue 散文、approval 未注入真内容），父链应修实体注入",
		}},
	}
	stats := AggregateLessonStatsByRepo(rows)["repo"]
	if len(stats) != 3 {
		t.Fatalf("语义去重后应 3 条（1 meta + 2 任务），得 %d: %+v", len(stats), stats)
	}
	metaN, taskN := 0, 0
	for _, s := range stats {
		if s.Meta {
			metaN++
			if s.Repeat != 3 {
				t.Fatalf("meta 近同文 repeat 应 3，得 %d (%s)", s.Repeat, s.Text)
			}
		} else {
			taskN++
			if s.Repeat > 2 {
				t.Fatalf("重复任务教训 repeat 异常: %+v", s)
			}
		}
	}
	if metaN != 1 || taskN != 2 {
		t.Fatalf("meta/任务分区不符 meta=%d task=%d", metaN, taskN)
	}
	if !strings.Contains(stats[0].Text, "ref:dev-flow") {
		t.Fatalf("首见保留=最新教训优先: %+v", stats[0])
	}
}

func Test334MetaLessonCap(t *testing.T) {
	var rows []SessionWriteback
	texts := []string{
		"系统自身消费环缺陷 meta 教训一，空锚复读",
		"系统自身消费环缺陷 meta 教训二，父链未修",
		"系统自身消费环缺陷 meta 教训三，防重缺失",
		"系统自身消费环缺陷 meta 教训四，引擎闸误判",
		"系统自身消费环缺陷 meta 教训五，重复下发",
	}
	for i, tx := range texts {
		rows = append(rows, SessionWriteback{Resource: "repo/x.go", Lessons: []string{tx}, Subject: string(rune('a' + i))})
	}
	stats := AggregateLessonStatsByRepo(rows)["repo"]
	meta := 0
	for _, s := range stats {
		if s.Meta {
			meta++
		}
	}
	if meta != lessonMetaCap {
		t.Fatalf("meta 限额应 %d，得 %d: %+v", lessonMetaCap, meta, stats)
	}
}

func Test334SimilarLessonPure(t *testing.T) {
	if !SimilarLesson("第 8 次同型空锚触发，父链应修 planItem 实体注入",
		"第 10 次同型空锚触发，父链应修 planItem 真实体注入") {
		t.Fatal("近同文应判相似")
	}
	if SimilarLesson("build 前先 go mod tidy", "worktree 先补符号链接") {
		t.Fatal("无关教训不应判相似")
	}
}
